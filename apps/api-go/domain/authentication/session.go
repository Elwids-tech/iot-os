package authentication

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/web"

	"app/domain/authorization"
	"app/support/api"
	"app/support/stateful"
)

const badCredentials = "These credentials do not match our records."

// LoginLimiter is the PHP application's `login` limiter: five tries a minute for one
// account from one address, thirty a minute from one address.
var LoginLimiter = api.Throttle{
	Name: "login",
	Rules: []api.Rule{
		api.PerMinute(5, "email", func(r *web.Request) string {
			account := "invalid"
			// The second step counts against the account its pending sign-in is for.
			if email, typed := input(r)["email"].(string); typed {
				account = strings.ToLower(strings.TrimSpace(email))
			} else if stateful.Is(r.Context()) {
				if email, typed := r.Session().Value[string](pendingKey + ".email"); typed {
					account = strings.ToLower(strings.TrimSpace(email))
				}
			}
			sum := sha256.Sum256([]byte(account + "|" + r.IP()))

			return hex.EncodeToString(sum[:])
		}),
		api.PerMinute(30, "ip", func(r *web.Request) string { return r.IP() }),
	},
	TooMany: TooManySignIns,
}

// TooManySignIns answers a refused try.
func TooManySignIns(retryAfter int) *web.Response {
	return api.Message(http.StatusTooManyRequests, fmt.Sprintf("Too many sign-in attempts. Try again in %d seconds.", retryAfter))
}

// input is the request's fields: a JSON object, or a form.
func input(r *web.Request) map[string]any {
	fields := map[string]any{}
	if r.IsJSON() {
		// An empty or broken body is no input (api.BrokenJSON).
		_ = r.JSONInto(&fields)

		return fields
	}
	if r.Request.ParseForm() == nil {
		for name, values := range r.Request.PostForm {
			if len(values) > 0 {
				fields[name] = values[len(values)-1]
			}
		}
	}

	return fields
}

// Login is the password step (`v1.auth.login`). It signs in a person for whom the
// password is the whole sign-in; anyone else gets the not-available response.
func Login(r *web.Request) *web.Response {
	fields := input(r)
	invalid := &api.Invalid{}

	// Space around a value is dropped and an empty one counts as missing, except in the
	// password, which is taken as typed.
	email, _ := fields["email"].(string)
	email = strings.TrimSpace(email)
	switch {
	case email == "":
		if value, present := fields["email"]; present && value != nil && value != "" {
			if _, text := value.(string); !text {
				invalid.Add("email", "The email field must be a valid email address.")

				break
			}
		}
		invalid.Add("email", "The email field is required.")
	case !validEmail(email):
		invalid.Add("email", "The email field must be a valid email address.")
	}

	password, text := fields["password"].(string)
	switch value := fields["password"]; {
	case value == nil || value == "":
		invalid.Add("password", "The password field is required.")
	case !text:
		invalid.Add("password", "The password field must be a string.")
	}

	remember, known := boolean(fields["remember"])
	if _, present := fields["remember"]; present && !known {
		invalid.Add("remember", "The remember field must be true or false.")
	}
	if invalid.Any() {
		return invalid.Response()
	}

	user, err := Users{}.FindForLogin(r, email)
	if err != nil {
		return web.Fail(err)
	}
	hashed := ""
	if user != nil {
		hashed = user.Password
	}
	// The check takes as long for an address nobody has as for a wrong password.
	if !checkPassword(r, password, hashed) {
		return failedLogin(r, email, password)
	}

	// A request that names no page of ours has no session to sign in to.
	if !stateful.Is(r.Context()) {
		return api.ServerError()
	}

	platform, err := authorization.Platform(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	step, err := secondStepOf(r, user, platform)
	if err != nil {
		return web.Fail(err)
	}
	if step.pending() {
		return beginSecondStep(r, user, step, remember)
	}

	return completeSignIn(r, user, remember, func() *web.Response { return accountOf(r, user) })
}

// failedLogin answers a wrong address or password. A sign-up nobody confirmed yet has
// no account; with its own password the browser takes it over (spec 035).
func failedLogin(r *web.Request, email, password string) *web.Response {
	address := strings.ToLower(email)
	rows, err := db.Select[struct {
		Account bool
		UUID    *string
		SignUp  *string
	}](r, `select exists (select 1 from public.users where email = ?) as account,
		(select uuid::text from public.sign_ups where email = ? and state = 'waiting' order by id limit 1) as uuid,
		(select password from public.sign_ups where email = ? and state = 'waiting' order by id limit 1) as sign_up`,
		address, address, address)
	if err != nil {
		return web.Fail(err)
	}
	if found := rows[0]; !found.Account && found.SignUp != nil && hash.Check(password, *found.SignUp) {
		return unconfirmedSignUp(r, *found.UUID)
	}

	return api.Refused("email", badCredentials)
}

// Required turns away a request nobody is signed in for. It is the session sign-in
// the contract's `session` security names.
type Required struct{}

func (Required) Handle(r *web.Request, next web.Next) *web.Response {
	user := Current(r)
	if user == nil {
		return api.Unauthenticated()
	}
	if refused := notHere(r, user); refused != nil {
		return refused
	}

	return next(actingAs(r, user))
}

// Logout signs the person out of this browser (`v1.auth.logout`), and ends the kept
// sign-in it holds; the person's other devices stay signed in.
func Logout(r *web.Request) *web.Response {
	return SignOut(r, func() *web.Response { return web.JSON(map[string]string{"message": "Logged out."}) })
}

// SignOut signs the person out of this browser and answers: the session, its kept
// sign-in and its push go, and so do the sign-ins to other applications made in it.
func SignOut(r *web.Request, res func() *web.Response) *web.Response {
	user, acting := Current(r), impersonationOf(r)
	sessionID := r.Session().ID()
	if err := endSignIns(r); err != nil {
		return web.Fail(err)
	}
	sessionKept, forget, err := endKept(r)
	if err != nil {
		return web.Fail(err)
	}

	// This browser stops getting pushes (spec 033, FR-028); the person's other devices
	// keep them.
	if err := deletePushDevices(r, user.ID, func(device browserDevice) bool { return device.of(sessionID, sessionKept) }); err != nil {
		return web.Fail(err)
	}
	if acting != nil {
		if err := acting.forgetPush(r, sessionKept); err != nil {
			return web.Fail(err)
		}
	}
	if err := auth.Logout(r); err != nil {
		return web.Fail(err)
	}
	if acting != nil {
		if err := acting.ended(r, user); err != nil {
			return web.Fail(err)
		}
	}
	answer := res()
	if forget {
		answer.WithCookie(forgetKept())
	}

	return answer
}

// browserDevice is a push device and the browser it was turned on in.
type browserDevice struct {
	ID           int64
	KeptSignInID *int64
	Session      *string `db:"session_id"`
}

// of tells whether the device is the browser with that session or kept sign-in.
func (d browserDevice) of(session string, kept int64) bool {
	return session != "" && d.Session != nil && *d.Session == session || kept != 0 && d.KeptSignInID != nil && *d.KeptSignInID == kept
}

// deletePushDevices deletes the person's push devices that gone picks. session_id is
// encrypted, so they are picked out here and not in the query.
func deletePushDevices(ctx context.Context, user int64, gone func(browserDevice) bool) error {
	held, err := db.Select[browserDevice](ctx, `select id, kept_sign_in_id, session_id from public.push_devices where user_id = ?`, user)
	if err != nil {
		return err
	}
	for _, device := range held {
		if device.Session != nil {
			// One that no longer decrypts is no browser's.
			session, err := crypt.DecryptString(ctx, *device.Session)
			if err != nil {
				session = ""
			}
			device.Session = &session
		}
		if !gone(device) {
			continue
		}
		if _, err := db.Exec(ctx, `delete from public.push_devices where id = ?`, device.ID); err != nil {
			return err
		}
	}

	return nil
}

// Me answers who is signed in (`v1.me`).
func Me(r *web.Request) *web.Response {
	return accountOf(r, Current(r))
}

// validEmail is Laravel's `email` rule at its default strictness, as far as a sign-in
// needs it: one address, a local part and a domain, no display name.
func validEmail(value string) bool {
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Name != "" || parsed.Address != value {
		return false
	}
	at := strings.LastIndex(value, "@")

	return at > 0 && at < len(value)-1 && !strings.ContainsAny(value, " \t\r\n")
}

// boolean is Laravel's `boolean` rule: true, false, 1, 0, "1" and "0".
func boolean(value any) (is, known bool) {
	switch value := value.(type) {
	case bool:
		return value, true
	case float64:
		return value == 1, value == 0 || value == 1
	case string:
		return value == "1", value == "0" || value == "1"
	}

	return false, false
}

// Fields is the request's fields as the PHP application's middleware leaves them:
// strings trimmed, and blank ones null (TrimStrings, ConvertEmptyStringsToNull).
func Fields(r *web.Request) map[string]any { return trimmed(input(r)) }

// Filled is Laravel's `filled`: present, and not null, a blank string or an empty list.
func Filled(value any) bool { return filled(value) }

// ValidEmail is Laravel's `email:rfc` rule on text.
func ValidEmail(value string) bool { return validEmail(value) }

// Size is what Laravel's `max` rule measures of a value with no `numeric` rule: a
// list's length, else the characters of the value as PHP writes it.
func Size(value any) int { return size(value) }

// RandomString is Laravel's Str::random: letters and digits.
func RandomString(length int) (string, error) { return randomString(length) }

// SignInAs signs this browser in as the person, as `Auth::login` followed by a new
// session id: what accepting an invitation does. A kept sign-in is left as it is.
// Without a session (a request from no page of ours) nothing is signed in.
func SignInAs(r *web.Request, user *User) error {
	if !stateful.Is(r.Context()) {
		return nil
	}
	if current := Current(r); current == nil || current.ID != user.ID {
		if err := auth.Login(r, user, false); err != nil {
			return err
		}
	}
	r.Session().Put(signedInAtKey, date.Now(r).Unix())
	r.Session().Regenerate()

	return nil
}

// signedInAtKey is when the person last proved who they are by signing in.
const signedInAtKey = "auth.signed_in_at"

// ProvedAt is when the person at this browser last proved who they are: by signing in, or
// by confirming their password or passkey since. Zero when the session began before that
// was kept.
func ProvedAt(r *web.Request) time.Time {
	signedIn, _ := r.Session().Value[int64](signedInAtKey)
	confirmed, _ := r.Session().Value[int64](confirmedAtKey)
	if last := max(signedIn, confirmed); last > 0 {
		return time.Unix(last, 0)
	}

	return time.Time{}
}

// Account answers AuthenticatedUserResource for the person, as `v1.me` does.
func Account(r *web.Request, user *User) *web.Response { return accountOf(r, user) }

// HashPassword is the `hashed` cast: bcrypt of what PHP's bcrypt reads of it.
func HashPassword(ctx context.Context, password string) (string, error) {
	return hash.From(ctx).Make(bcryptInput(password))
}
