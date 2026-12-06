package authentication

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/settings"
)

// The second step of sign-in (spec 034, FR-007 to FR-011), as the PHP application's
// TwoStepChallengeController: a right password for a person with two-step on leaves
// only a pending sign-in in the session, and no one is signed in until a valid code or
// an unused recovery code arrives at `v1.auth.two-step`.
const (
	pendingKey       = "two_step.pending"
	pendingExpiresIn = 300
	pendingAttempts  = 5
	startAgain       = "Start again with your password."
)

type pendingSignIn struct {
	UserID int64 `json:"user_id"`
	// Email: the sign-in limiter counts code attempts against the same account.
	Email     string   `json:"email"`
	Remember  bool     `json:"remember"`
	Methods   []string `json:"methods"`
	ExpiresAt int64    `json:"expires_at"`
	Attempts  int      `json:"attempts"`
}

// beginSecondStep starts a pending sign-in, replacing any earlier one in this browser.
func beginSecondStep(r *web.Request, user *User, step secondStep, remember bool) *web.Response {
	// Codes only for a person with the authenticator app; a required person with only a
	// passkey is asked for the passkey alone (FR-022).
	var methods []string
	if step.enabled {
		methods = []string{"code", "recovery_code"}
	}
	// A passkey made on this domain also finishes the sign-in (FR-017, spec 036 FR-026).
	if passkeysAvailable(settings.From(r)) {
		here, err := db.Select[int](r, `select 1 from public.passkeys where user_id = ? and relying_party_id = ? limit 1`,
			user.ID, strings.ToLower(settings.From(r).PasskeyRelyingParty))
		if err != nil {
			return web.Fail(err)
		}
		if len(here) > 0 {
			methods = append(methods, "passkey")
		}
	}
	// Their only second step is a passkey from another domain: the password alone never
	// starts their session (FR-027), so there is nothing to offer here.
	if len(methods) == 0 {
		return web.JSON(map[string]string{
			"code":    "second_step_elsewhere",
			"message": "Your passkey belongs to another address, so it cannot finish signing in here. Sign in where you made it and add an authenticator app, or ask an administrator to reset your two-step sign-in.",
		}).WithStatus(http.StatusForbidden)
	}

	r.Session().Put(pendingKey, pendingSignIn{
		UserID:    user.ID,
		Email:     user.Email,
		Remember:  remember,
		Methods:   methods,
		ExpiresAt: date.Now(r).Add(pendingExpiresIn * time.Second).Unix(),
	})

	return web.JSON(map[string]any{
		"two_step_required": true,
		"expires_in":        pendingExpiresIn,
		"methods":           methods,
	}).WithStatus(http.StatusAccepted)
}

// errNotARecoveryCode is a recovery code the person does not hold.
var errNotARecoveryCode = errors.New("not one of the person's recovery codes")

// TwoStep is the second step (`v1.auth.two-step`).
func TwoStep(r *web.Request) *web.Response {
	code, recoveryCode, invalid := secondStepInput(input(r))
	if invalid.Any() {
		return invalid.Response()
	}

	session := r.Session()
	pending, ok := session.Value[pendingSignIn](pendingKey)
	if !ok || pending.ExpiresAt < date.Now(r).Unix() {
		return restart(r)
	}
	user, err := Users{}.Find(r, strconv.FormatInt(pending.UserID, 10))
	if err != nil {
		return web.Fail(err)
	}
	if user == nil || user.TwoFactorSecret == nil || user.TwoFactorConfirmedAt == nil {
		return restart(r)
	}

	// One check at a time per person, so a code or recovery code sent twice at once
	// still signs in only once (SC-007).
	remaining, accepted := -1, false
	err = cache.Lock(r, "two_step.challenge."+strconv.FormatInt(user.ID, 10), 10*time.Second).BlockRun(r, 5*time.Second, func(ctx context.Context) error {
		if recoveryCode != nil {
			left, err := useRecoveryCode(ctx, user, *recoveryCode)
			if errors.Is(err, errNotARecoveryCode) {
				return nil
			}
			remaining, accepted = left, err == nil

			return err
		}
		secret, err := OpenSecret(ctx, *user.TwoFactorSecret)
		if err != nil {
			return err
		}
		accepted, err = verifyCode(ctx, secret, *code)

		return err
	})
	if err != nil {
		return web.Fail(err)
	}

	if !accepted {
		pending.Attempts++
		left := pendingAttempts - pending.Attempts
		if left <= 0 {
			return restart(r)
		}
		session.Put(pendingKey+".attempts", pending.Attempts)
		field, message := "code", "That code is not valid."
		if recoveryCode != nil {
			field, message = "recovery_code", "That recovery code is not valid."
		}

		return web.JSON(map[string]any{
			"message":       message,
			"errors":        map[string][]string{field: {message}},
			"attempts_left": left,
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	session.Forget(pendingKey)
	if err := auth.Login(r, user, false); err != nil {
		return web.Fail(err)
	}
	// A used recovery code also says how many are left.
	var more map[string]any
	if remaining >= 0 {
		more = map[string]any{"recovery_codes_remaining": remaining}
	}
	res, err := endKept(r, accountOf(r, user, more))
	if err != nil {
		return web.Fail(err)
	}

	return res
}

// restart forgets the pending sign-in and asks for the password again.
func restart(r *web.Request) *web.Response {
	r.Session().Forget(pendingKey)

	return api.Refused("pending", startAgain)
}

// useRecoveryCode uses up one of the person's recovery codes and returns how many are
// left, recording the use and mailing the person.
func useRecoveryCode(ctx context.Context, user *User, given string) (int, error) {
	remaining := 0
	err := db.Transaction(ctx, func(ctx context.Context) error {
		sealed, err := db.Select[*string](ctx, `select two_factor_recovery_codes from public.users where id = ? for update`, user.ID)
		if err != nil {
			return err
		}
		if len(sealed) == 0 || sealed[0] == nil {
			return errNotARecoveryCode
		}
		codes, err := OpenRecoveryCodes(ctx, *sealed[0])
		if err != nil {
			return err
		}
		given = strings.Trim(given, " \t\n\r\x00\x0B")
		at := slices.IndexFunc(codes, func(code string) bool { return subtle.ConstantTimeCompare([]byte(code), []byte(given)) == 1 })
		if at < 0 {
			return errNotARecoveryCode
		}
		codes = slices.Delete(codes, at, at+1)
		resealed, err := SealRecoveryCodes(ctx, codes)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.users set two_factor_recovery_codes = ?, updated_at = ? where id = ?`,
			resealed, date.Now(ctx).UTC().Truncate(time.Second), user.ID); err != nil {
			return err
		}
		remaining = len(codes)

		return RecordSecurityChange(ctx, user, RecoveryCodeUsed, &user.ID, SecurityDetails{Remaining: &remaining})
	})

	return remaining, err
}

// secondStepInput is TwoStepChallengeRequest, rule by rule as Laravel runs them
// (it goes on after a rule fails):
//
//	code:          nullable, required_without:recovery_code, prohibits:recovery_code, string, digits:6
//	recovery_code: nullable, required_without:code, string, max:64
//
// An empty string is no value, as Laravel's ConvertEmptyStringsToNull makes it.
func secondStepInput(fields map[string]any) (code, recoveryCode *string, invalid *api.Invalid) {
	invalid = &api.Invalid{}
	present := func(name string) bool {
		value, ok := fields[name]

		return ok && value != nil && value != ""
	}
	hasCode, hasRecovery := present("code"), present("recovery_code")

	if !hasCode && !hasRecovery {
		invalid.Add("code", "The code field is required when recovery code is not present.")
	}
	if hasCode {
		if hasRecovery {
			invalid.Add("code", "The code field prohibits recovery code from being present.")
		}
		text, isText := fields["code"].(string)
		if !isText {
			invalid.Add("code", "The code field must be a string.")
		}
		if !sixDigits(phpString(fields["code"])) {
			invalid.Add("code", "The code field must be 6 digits.")
		}
		if isText && !hasRecovery && sixDigits(text) {
			code = &text
		}
	}

	if !hasCode && !hasRecovery {
		invalid.Add("recovery_code", "The recovery code field is required when code is not present.")
	}
	if hasRecovery {
		text, isText := fields["recovery_code"].(string)
		if !isText {
			invalid.Add("recovery_code", "The recovery code field must be a string.")
		}
		// Without a numeric rule, max counts the characters of the value as text.
		if utf8.RuneCountInString(phpString(fields["recovery_code"])) > 64 {
			invalid.Add("recovery_code", "The recovery code field must not be greater than 64 characters.")
		} else if isText && !hasCode {
			recoveryCode = &text
		}
	}
	if invalid.Any() {
		code, recoveryCode = nil, nil
	}

	return code, recoveryCode, invalid
}

// phpString is a JSON value as PHP's (string) cast writes it, for the rules that read
// a value as text: a whole number without a decimal point, true as "1", false as "".
func phpString(value any) string {
	switch value := value.(type) {
	case string:
		return value
	case float64:
		if value == float64(int64(value)) {
			return strconv.FormatInt(int64(value), 10)
		}

		return strconv.FormatFloat(value, 'f', -1, 64)
	case bool:
		if value {
			return "1"
		}
	}

	return ""
}

func sixDigits(value string) bool {
	if len(value) != codeDigits {
		return false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
	}

	return true
}
