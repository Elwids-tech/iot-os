package authentication

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/mail"
	"go.laravel.com/notification"
	"go.laravel.com/web"

	"app/domain/branding"
	"app/domain/signin/ending"
	"app/support/api"
	"app/support/mailmessage"
	"app/support/settings"
)

// Password recovery (spec 041, T046), as the PHP application's PasswordRecoveryController
// on Laravel's password broker: the reset tokens are the broker's rows in
// `password_reset_tokens` (the email, a bcrypt hash of the token, when it was made), so
// a link mailed by either build works on the other.
const (
	// resetExpires and resetThrottle are `auth.passwords.users`: a link works for an
	// hour, and a second one is not made within a minute of the first.
	resetExpires  = 60 * time.Minute
	resetThrottle = 60 * time.Second

	recoveryAnswer = "If an account exists for that email address, we will send a password reset link."
	resetDone      = "Your password has been reset. Sign in with your new password."
	resetInvalid   = "This reset link is invalid or expired. Please request a new link."

	// keptPasswordReset is the reason a kept sign-in ends when its password is reset.
	keptPasswordReset = "password_reset"
)

// timebox is the broker's: asking for a link, and a reset that fails, take at least this
// long, so the time an answer takes does not tell whether an address has an account.
// Hashing or checking a token can take longer, so that is done for every address.
var timebox = 200 * time.Millisecond

// PasswordRecoveryLimiter is the PHP application's `password-recovery` limiter: ten a
// minute from one address, five an hour for one email address.
var PasswordRecoveryLimiter = api.Throttle{
	Name: "password-recovery",
	Rules: []api.Rule{
		api.PerMinute(10, "ip", func(r *web.Request) string { return r.IP() }),
		{Max: 5, Every: time.Hour, By: "email", Key: func(r *web.Request) string {
			account := "invalid"
			if email, typed := input(r)["email"].(string); typed {
				account = strings.ToLower(strings.TrimSpace(email))
			}
			sum := sha256.Sum256([]byte(account))

			return hex.EncodeToString(sum[:])
		}},
	},
}

// PasswordResetLimiter is the PHP application's `password-reset` limiter: ten a minute
// from one address.
var PasswordResetLimiter = api.Throttle{
	Name:  "password-reset",
	Rules: []api.Rule{api.PerMinute(10, "ip", func(r *web.Request) string { return r.IP() })},
}

// ForgotPassword mails a reset link to the address, when someone has it
// (`v1.auth.forgot-password`). The answer is the same either way.
func ForgotPassword(r *web.Request) *web.Response {
	fields := trimmed(input(r))
	invalid := &api.Invalid{}
	email := emailInput(fields, invalid)
	if invalid.Any() {
		return invalid.Response()
	}

	token, err := resetToken()
	if err != nil {
		return web.Fail(err)
	}
	hashed, err := hash.From(r).Make(token)
	if err != nil {
		return web.Fail(err)
	}
	defer boxed(time.Now())
	user, err := Users{}.FindForLogin(r, email)
	if err != nil {
		return web.Fail(err)
	}
	if user != nil {
		if err := sendResetLink(r, user, token, hashed); err != nil {
			return web.Fail(err)
		}
	}

	return web.JSON(map[string]string{"message": recoveryAnswer})
}

// sendResetLink keeps the token for the person, unless one was made within the last
// minute, and queues the mail with it.
func sendResetLink(r *web.Request, user *User, token, hashed string) error {
	created, err := db.Select[*time.Time](r, `select created_at from public.password_reset_tokens where email = ?`, user.Email)
	if err != nil {
		return err
	}
	now := date.Now(r).UTC().Truncate(time.Second)
	if len(created) > 0 && madeAt(r, created[0]).Add(resetThrottle).After(now) {
		return nil
	}

	if err := db.Transaction(r, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `delete from public.password_reset_tokens where email = ?`, user.Email); err != nil {
			return err
		}
		_, err := db.Exec(ctx, `insert into public.password_reset_tokens (email, token, created_at) values (?, ?, ?)`,
			user.Email, hashed, now.Format(time.DateTime))

		return err
	}); err != nil {
		return err
	}

	// A reset asked for at a portal address links there, in its brand (spec 036, FR-029).
	deployment := settings.From(r)
	brand, err := branding.MailBrandAt(r.Context())
	if err != nil {
		return err
	}
	app := mailmessage.App{Name: deployment.AppName, URL: deployment.AppURL, Year: date.Now(r).Year(), Brand: brand}
	reset := ResetMail(branding.PortalAt(r.Context()), app, token, user)
	reset.From = branding.MailSender(r, brand)

	return notification.OnQueue("alerts").Queue(r, reset, user)
}

// ResetMail is the mail with the person's reset link on the portal.
func ResetMail(portal string, app mailmessage.App, token string, person *User) PasswordReset {
	return PasswordReset{
		URL: portal + "/reset-password#" + buildQuery([][2]string{{"token", token}, {"email", person.Email}}),
		App: app,
	}
}

// ResetPassword sets a new password with a token from the mail
// (`v1.auth.reset-password`), and ends every sign-in the person has.
func ResetPassword(r *web.Request) *web.Response {
	fields := trimmed(input(r))
	invalid := &api.Invalid{}
	email := emailInput(fields, invalid)
	token := textInput(fields, invalid, "token", "token", 0)
	password := textInput(fields, invalid, "password", "password", 12)
	if value := fields["password"]; filled(value) && !same(value, fields["password_confirmation"]) {
		invalid.Add("password", "The password field confirmation does not match.")
	}
	textInput(fields, invalid, "password_confirmation", "password confirmation", 0)
	if invalid.Any() {
		return invalid.Response()
	}

	started := time.Now()
	done, checked := false, false
	err := db.Transaction(r, func(ctx context.Context) error {
		// One use of a token at a time, as PHP takes the row first.
		if _, err := db.Select[int](ctx, `select 1 from public.password_reset_tokens where email = ? for update`, email); err != nil {
			return err
		}
		user, err := Users{}.FindForLogin(ctx, email)
		if err != nil || user == nil {
			return err
		}
		record, err := db.Select[struct {
			Token     string
			CreatedAt *time.Time
		}](ctx, `select token, created_at from public.password_reset_tokens where email = ?`, email)
		if err != nil || len(record) == 0 {
			return err
		}
		if !madeAt(ctx, record[0].CreatedAt).Add(resetExpires).After(date.Now(ctx)) {
			return nil
		}
		checked = true
		if !hash.Check(token, record[0].Token) {
			return nil
		}

		if err := setPassword(r, ctx, user, password); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `delete from public.password_reset_tokens where email = ?`, email); err != nil {
			return err
		}
		done = true

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	if !done {
		// The check takes as long where there is no token to check.
		if !checked {
			hash.From(r).CheckLogin(token, "")
		}
		boxed(started)

		return api.Refused("token", resetInvalid)
	}

	return web.JSON(map[string]string{"message": resetDone})
}

// setPassword is the broker's callback in PHP: the new password and remember token, the
// person's agent access revoked, and every sign-in of theirs ended.
func setPassword(r *web.Request, ctx context.Context, user *User, password string) error {
	hashed, err := hash.From(ctx).Make(bcryptInput(password))
	if err != nil {
		return err
	}
	remember, err := randomString(60)
	if err != nil {
		return err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.users set password = ?, remember_token = ?, updated_at = ? where id = ?`,
		hashed, remember, now, user.ID); err != nil {
		return err
	}
	if err := revokeAgentAccess(ctx, user.ID, "password_reset"); err != nil {
		return err
	}

	return endSignInsEverywhere(r, ctx, user, keptPasswordReset)
}

// revokeAgentAccess is ConnectionRevoker::person: the person's agent connections end,
// and every OAuth token they hold, refresh tokens included.
func revokeAgentAccess(ctx context.Context, userID int64, reason string) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.agent_connections set revoked_at = ?, revoked_reason = ?, revoked_by_user_id = null, updated_at = ?
		where user_id = ? and revoked_at is null`, now, reason, now, userID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.oauth_refresh_tokens set revoked = true
		where access_token_id in (select id from public.oauth_access_tokens where user_id = ?)`, userID); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.oauth_access_tokens set revoked = true where user_id = ?`, userID)

	return err
}

// endSignInsEverywhere is EndSignIns::everywhere: the person's live kept sign-ins end,
// their push devices go, and so do the sessions the PHP application kept for them. The
// sessions of this build end by themselves: each holds a fingerprint of the password it
// was signed in with. The request itself is signed out only when it is the person's.
func endSignInsEverywhere(r *web.Request, ctx context.Context, user *User, reason string) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.kept_sign_ins set ended_at = ?, end_reason = ?
		where user_id = ? and ended_at is null and expires_at > ?`, now, reason, user.ID, now); err != nil {
		return err
	}
	if err := ending.Person(ctx, user.ID, nil, 0); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `delete from public.push_devices where user_id = ?`, user.ID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `delete from public.sessions where user_id = ?`, user.ID); err != nil {
		return err
	}
	if r == nil {
		// The console has no session of its own: every one of theirs on this build ends.
		return endGoSessions(ctx, user.ID)
	}
	if current := Current(r); current != nil && current.ID == user.ID {
		return auth.Logout(r)
	}
	// This build's sessions of theirs end too. A password change also ends them by
	// itself (each holds a fingerprint of the password); an administrator's reset does
	// not change the password.
	if r.HasSession() {
		r.Session().DestroyOtherSessions(strconv.FormatInt(user.ID, 10))
	}

	return nil
}

// endGoSessions deletes a person's sessions on this build, kept in its own schema
// (database/migrations) when SESSION_DRIVER is database, as in a deployment.
func endGoSessions(ctx context.Context, user int64) error {
	_, err := db.Exec(ctx, `delete from api_go.sessions where user_id = ?`, user)

	return err
}

// PasswordReset is the PHP application's PasswordResetNotification: the reset page on
// the platform's portal, or on the portal address the reset was asked for at, in that
// address's brand (App.Brand, and From for who it is from).
type PasswordReset struct {
	// URL is the reset page, the token and address in its fragment, so they stay out of
	// the access logs of anything in between.
	URL  string
	App  mailmessage.App
	From mail.Address
}

// Messages renders the mail.
func (n PasswordReset) Messages(_ context.Context, _ *User) (notification.Messages, error) {
	subject := "Reset your " + branding.MailProduct(n.App.Brand, "ELWIDS") + " password"
	message := mailmessage.Message{
		Subject:    subject,
		Intro:      []string{"We received a request to reset your account password."},
		ActionText: "Reset password",
		ActionURL:  n.URL,
		Outro: []string{
			"This link expires in 60 minutes and can only be used once.",
			"If you did not request this, you can ignore this email.",
		},
	}
	html, text, err := message.Render(n.App)
	if err != nil {
		return notification.Messages{}, err
	}

	return notification.Messages{Mail: mail.Message{From: n.From, Subject: subject, HTML: html, Text: text}}, nil
}

// boxed waits out the rest of the timebox that started at started.
func boxed(started time.Time) {
	if left := timebox - time.Since(started); left > 0 {
		time.Sleep(left)
	}
}

// madeAt is when a token was made, read from a column without a time zone, which the
// PHP application writes in UTC. A row with no time counts as made now, as
// Carbon::parse(null) reads it.
func madeAt(ctx context.Context, at *time.Time) time.Time {
	if at == nil {
		return date.Now(ctx)
	}

	return time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), at.Second(), at.Nanosecond(), time.UTC)
}

// resetToken is a token of the broker's shape: 64 hexadecimal digits. PHP makes it as
// an HMAC of random text; only its randomness matters.
func resetToken() (string, error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}

	return hex.EncodeToString(random), nil
}

// randomString is Str::random: letters and digits.
func randomString(length int) (string, error) {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	random := make([]byte, length)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	for i, b := range random {
		random[i] = alphabet[int(b)%len(alphabet)]
	}

	return string(random), nil
}

// bcryptInput is what bcrypt reads of a password: PHP's hashes only the first 72 bytes,
// and Go's refuses a longer one, so both hash the same bytes.
func bcryptInput(password string) string {
	if len(password) > 72 {
		return password[:72]
	}

	return password
}

// buildQuery is PHP's http_build_query of text values.
func buildQuery(pairs [][2]string) string {
	parts := make([]string, len(pairs))
	for i, pair := range pairs {
		parts[i] = urlencode(pair[0]) + "=" + urlencode(pair[1])
	}

	return strings.Join(parts, "&")
}

// urlencode is PHP's: letters, digits and `-_.` stay, a space is `+`, anything else is
// `%XX` in capitals.
func urlencode(value string) string {
	const upper = "0123456789ABCDEF"
	var out strings.Builder
	for i := range len(value) {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			out.WriteByte(c)
		case c == ' ':
			out.WriteByte('+')
		default:
			out.WriteByte('%')
			out.WriteByte(upper[c>>4])
			out.WriteByte(upper[c&15])
		}
	}

	return out.String()
}

// trimmed is the input after Laravel's TrimStrings and ConvertEmptyStringsToNull: text
// loses the space around it, but a password is kept as typed, and empty text is null.
func trimmed(fields map[string]any) map[string]any {
	for name, value := range fields {
		text, isText := value.(string)
		if !isText {
			continue
		}
		switch name {
		case "password", "password_confirmation", "current_password":
		default:
			text = strings.Trim(text, " \t\n\r\x00\x0B")
		}
		if text == "" {
			fields[name] = nil
		} else {
			fields[name] = text
		}
	}

	return fields
}

// emailInput is ForgotPasswordRequest's email: lower-cased, then required, string,
// email, max:254.
func emailInput(fields map[string]any, invalid *api.Invalid) string {
	value := fields["email"]
	if !filled(value) {
		invalid.Add("email", "The email field is required.")

		return ""
	}
	text, isText := value.(string)
	if isText {
		text = strings.ToLower(text)
	} else {
		invalid.Add("email", "The email field must be a string.")
	}
	if !isText || !validEmail(text) {
		invalid.Add("email", "The email field must be a valid email address.")
	}
	if size(value) > 254 {
		invalid.Add("email", "The email field must not be greater than 254 characters.")
	}

	return text
}

// textInput is `required, string, [min:least,] max:256` on a field; label is how its
// messages name it.
func textInput(fields map[string]any, invalid *api.Invalid, field, label string, least int) string {
	value := fields[field]
	if !filled(value) {
		invalid.Add(field, "The "+label+" field is required.")

		return ""
	}
	text, isText := value.(string)
	if !isText {
		invalid.Add(field, "The "+label+" field must be a string.")
	}
	length := size(value)
	if least > 0 && length < least {
		invalid.Add(field, "The "+label+" field must be at least "+strconv.Itoa(least)+" characters.")
	}
	if length > 256 {
		invalid.Add(field, "The "+label+" field must not be greater than 256 characters.")
	}

	return text
}

// filled is Laravel's `required`: not null, not empty text, not an empty list.
func filled(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(value) != ""
	case []any:
		return len(value) > 0
	case map[string]any:
		return len(value) > 0
	}

	return true
}

// size is what Laravel's size rules measure of a value with no numeric rule: a list's
// count, else the characters of the value as text.
func size(value any) int {
	switch value := value.(type) {
	case []any:
		return len(value)
	case map[string]any:
		return len(value)
	}

	return utf8.RuneCountInString(phpString(value))
}

// same is PHP's `===` for two JSON values, as `confirmed` compares them.
func same(a, b any) bool {
	switch a := a.(type) {
	case string:
		b, ok := b.(string)

		return ok && a == b
	case float64:
		b, ok := b.(float64)

		return ok && a == b
	case bool:
		b, ok := b.(bool)

		return ok && a == b
	}

	return false
}
