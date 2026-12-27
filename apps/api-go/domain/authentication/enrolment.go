package authentication

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"
	"rsc.io/qr"

	"app/domain/authorization"
	"app/domain/signin/ending"
	"app/support/api"
	"app/support/settings"
)

// A person's own two-step sign-in (spec 034, FR-001 to FR-006, FR-013), as the PHP
// application's TwoStepController and the Fortify actions behind it do: set up,
// confirm, new recovery codes, turn off. Recovery codes appear only in the answer that
// issues them.
const (
	secretLength       = 16
	recoveryCodeCount  = 8
	keptTwoStepChanged = "two_step_changed"
	codeInvalid        = "The provided two factor authentication code was invalid."
)

// EnrolmentLimiter is the confirmation's own `throttle:10,1`: ten a minute for one person.
var EnrolmentLimiter = api.Throttle{
	Rules: []api.Rule{api.PerMinute(10, "user", func(r *web.Request) string {
		if user := Current(r); user != nil {
			return user.Email
		}

		return r.IP()
	})},
}

func twoStepOn(user *User) bool {
	return user.TwoFactorSecret != nil && user.TwoFactorConfirmedAt != nil
}

func conflict(code, message string) *web.Response {
	return web.JSON(map[string]string{"code": code, "message": message}).WithStatus(http.StatusConflict)
}

// StartTwoStep starts, or starts again, a setup (`v1.me.two-step.store`): a new secret
// replaces any unconfirmed one (FR-002).
func StartTwoStep(r *web.Request) *web.Response {
	user := Current(r)
	if twoStepOn(user) {
		return conflict("two_step_already_on", "Two-step sign-in is already on.")
	}

	secret, err := base32Secret(secretLength)
	if err != nil {
		return web.Fail(err)
	}
	sealed, err := SealSecret(r, secret)
	if err != nil {
		return web.Fail(err)
	}
	if err := setRecoveryCodes(r, user, "two_factor_secret = ?, ", sealed); err != nil {
		return web.Fail(err)
	}

	address := otpauthURL(settings.From(r).AppName, user.Email, secret)
	svg, err := qrSVG(address)
	if err != nil {
		return web.Fail(err)
	}
	var key []string
	for i := 0; i < len(secret); i += 4 {
		key = append(key, secret[i:min(i+4, len(secret))])
	}

	return web.JSON(map[string]string{
		"qr_svg":      svg,
		"setup_key":   strings.Join(key, " "),
		"otpauth_url": address,
	})
}

// ConfirmTwoStep confirms a setup with a code (`v1.me.two-step.confirm`). Two-step is
// on from here, and every other sign-in of the person ends (FR-013).
func ConfirmTwoStep(r *web.Request) *web.Response {
	fields := trimmed(input(r))
	value := fields["code"]
	if !filled(value) {
		return api.Refused("code", "The code field is required.")
	}
	invalid := &api.Invalid{}
	if _, isText := value.(string); !isText {
		invalid.Add("code", "The code field must be a string.")
	}
	if !sixDigits(phpString(value)) {
		invalid.Add("code", "The code field must be 6 digits.")
	}
	if invalid.Any() {
		return invalid.Response()
	}
	code := value.(string)

	user := Current(r)
	if twoStepOn(user) {
		return conflict("two_step_already_on", "Two-step sign-in is already on.")
	}
	if user.TwoFactorSecret == nil {
		return api.Refused("code", codeInvalid)
	}

	accepted := false
	var codes []string
	err := db.Transaction(r, func(ctx context.Context) error {
		secret, err := OpenSecret(ctx, *user.TwoFactorSecret)
		if err != nil {
			return err
		}
		if accepted, err = verifyCode(ctx, secret, code); err != nil || !accepted {
			return err
		}
		if _, err := db.Exec(ctx, `update public.users set two_factor_confirmed_at = ?, updated_at = ? where id = ?`,
			now(ctx), now(ctx), user.ID); err != nil {
			return err
		}
		if err := endSignInsElsewhere(r, ctx, user, keptTwoStepChanged); err != nil {
			return err
		}
		if err := RecordSecurityChange(ctx, user, TwoStepEnabled, &user.ID, SecurityDetails{}); err != nil {
			return err
		}
		stored, err := db.Select[*string](ctx, `select two_factor_recovery_codes from public.users where id = ?`, user.ID)
		if err == nil && len(stored) > 0 && stored[0] != nil {
			codes, err = OpenRecoveryCodes(ctx, *stored[0])
		}

		return err
	})
	if err != nil {
		return web.Fail(err)
	}
	if !accepted {
		return api.Refused("code", codeInvalid)
	}

	return recoveryCodes(codes)
}

// NewRecoveryCodes replaces the person's recovery codes (`v1.me.two-step.recovery-codes`).
func NewRecoveryCodes(r *web.Request) *web.Response {
	user := Current(r)
	if !twoStepOn(user) {
		return conflict("two_step_off", "Turn on two-step sign-in first.")
	}

	var codes []string
	err := db.Transaction(r, func(ctx context.Context) error {
		var err error
		if codes, err = newRecoveryCodes(); err != nil {
			return err
		}
		sealed, err := SealRecoveryCodes(ctx, codes)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.users set two_factor_recovery_codes = ?, updated_at = ? where id = ?`,
			sealed, now(ctx), user.ID); err != nil {
			return err
		}
		if err := endSignInsElsewhere(r, ctx, user, keptTwoStepChanged); err != nil {
			return err
		}

		return RecordSecurityChange(ctx, user, RecoveryCodesRegenerated, &user.ID, SecurityDetails{})
	})
	if err != nil {
		return web.Fail(err)
	}

	return recoveryCodes(codes)
}

// StopTwoStep turns two-step off, or discards an unconfirmed setup
// (`v1.me.two-step.destroy`). Someone required to keep it cannot (FR-023).
func StopTwoStep(r *web.Request) *web.Response {
	user := Current(r)
	wasOn := twoStepOn(user)
	if wasOn {
		platform, err := authorization.Platform(r, user.ID)
		if err != nil {
			return web.Fail(err)
		}
		step, err := secondStepOf(r, user, platform)
		if err != nil {
			return web.Fail(err)
		}
		if step.required {
			return conflict("two_step_required", "Two-step sign-in is required for your account, so it cannot be turned off.")
		}
	}

	err := db.Transaction(r, func(ctx context.Context) error {
		// Fortify writes only when something is set.
		changed, err := db.Exec(ctx, `update public.users set two_factor_secret = null, two_factor_recovery_codes = null,
			two_factor_confirmed_at = null, updated_at = ? where id = ?
			and (two_factor_secret is not null or two_factor_recovery_codes is not null or two_factor_confirmed_at is not null)`, now(ctx), user.ID)
		if err != nil {
			return err
		}
		if rows, err := changed.RowsAffected(); err != nil || rows == 0 {
			return err
		}
		// An unconfirmed setup is simply discarded; only turning off what was on is news.
		if !wasOn {
			return nil
		}
		if err := endSignInsElsewhere(r, ctx, user, keptTwoStepChanged); err != nil {
			return err
		}

		return RecordSecurityChange(ctx, user, TwoStepDisabled, &user.ID, SecurityDetails{})
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// endSignInsElsewhere is EndSignIns::elsewhere: every sign-in of the person except the
// browser asking. Its session, its kept sign-in and its push stay; the person's other
// kept sign-ins end, their other push devices go, and so do their other sessions, the
// PHP application's and this build's.
func endSignInsElsewhere(r *web.Request, ctx context.Context, user *User, reason string) error {
	var kept *int64
	if id, ok := r.Session().Value[int64](keptSessionKey); ok && id != 0 {
		kept = &id
	}
	at := now(ctx)
	if _, err := db.Exec(ctx, `update public.kept_sign_ins set ended_at = ?, end_reason = ?
		where user_id = ? and ended_at is null and expires_at > ? and id is distinct from ?`, at, reason, user.ID, at, kept); err != nil {
		return err
	}
	var keptID int64
	if kept != nil {
		keptID = *kept
	}
	if err := ending.Person(ctx, user.ID, SignInsOf(r), keptID); err != nil {
		return err
	}
	if err := deletePushDevices(ctx, user.ID, func(device browserDevice) bool { return !device.of(r.Session().ID(), keptID) }); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `delete from public.sessions where user_id = ?`, user.ID); err != nil {
		return err
	}
	r.Session().DestroyOtherSessions(strconv.FormatInt(user.ID, 10))

	return nil
}

// setRecoveryCodes writes eight new recovery codes, with whatever else the update sets
// first (Fortify's EnableTwoFactorAuthentication writes the secret with them).
func setRecoveryCodes(ctx context.Context, user *User, also string, args ...any) error {
	codes, err := newRecoveryCodes()
	if err != nil {
		return err
	}
	sealed, err := SealRecoveryCodes(ctx, codes)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `update public.users set `+also+`two_factor_recovery_codes = ?, updated_at = ? where id = ?`,
		append(args, sealed, now(ctx), user.ID)...)

	return err
}

func recoveryCodes(codes []string) *web.Response {
	if codes == nil {
		codes = []string{}
	}

	return web.JSON(map[string][]string{"recovery_codes": codes})
}

// newRecoveryCodes are Fortify's: eight of `Str::random(10).'-'.Str::random(10)`.
func newRecoveryCodes() ([]string, error) {
	codes := make([]string, recoveryCodeCount)
	for i := range codes {
		first, err := randomString(10)
		if err != nil {
			return nil, err
		}
		second, err := randomString(10)
		if err != nil {
			return nil, err
		}
		codes[i] = first + "-" + second
	}

	return codes, nil
}

func now(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }

// base32Secret is Google2FA's generateSecretKey: random letters of the base32 alphabet.
func base32Secret(length int) (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	random := make([]byte, length)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	for i, b := range random {
		random[i] = alphabet[int(b)%len(alphabet)]
	}

	return string(random), nil
}

// otpauthURL is Google2FA's getQRCodeUrl, with the application's name as the issuer.
func otpauthURL(issuer, holder, secret string) string {
	return "otpauth://totp/" + rawurlencode(issuer) + ":" + rawurlencode(holder) + "?secret=" + secret +
		"&issuer=" + rawurlencode(issuer) + "&algorithm=SHA1&digits=6&period=30"
}

// rawurlencode is PHP's: urlencode, but a space is %20 and `~` stays.
func rawurlencode(value string) string {
	return strings.NewReplacer("+", "%20", "%7E", "~").Replace(urlencode(value))
}

// qrSVG draws the address as Fortify's twoFactorQrCodeSvg does: 192 pixels square, no
// margin, dark modules on white.
func qrSVG(text string) (string, error) {
	code, err := qr.Encode(text, qr.L)
	if err != nil {
		return "", err
	}
	var path strings.Builder
	for y := 0; y < code.Size; y++ {
		for x := 0; x < code.Size; x++ {
			if code.Black(x, y) {
				fmt.Fprintf(&path, "M%d %dh1v1h-1z", x, y)
			}
		}
	}
	scale := strconv.FormatFloat(192/float64(code.Size), 'f', 3, 64)

	return `<svg xmlns="http://www.w3.org/2000/svg" version="1.1" width="192" height="192" viewBox="0 0 192 192">` +
		`<rect x="0" y="0" width="192" height="192" fill="#ffffff"/>` +
		`<g transform="scale(` + scale + `)"><g transform="translate(0,0)">` +
		`<path fill-rule="evenodd" d="` + path.String() + `" fill="#2d3748"/></g></g></svg>`, nil
}
