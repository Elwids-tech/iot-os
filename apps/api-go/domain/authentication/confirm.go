package authentication

import (
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/hash"
	"go.laravel.com/web"

	"app/support/api"
)

// Confirming the signed-in person's password before a security change (spec 034,
// research R8), as the PHP application's ConfirmationController and Laravel's
// `password.confirm` middleware do: the time of the last confirmation is kept in the
// session, and a change needs one in the last 15 minutes (`auth.password_timeout`).
const (
	confirmedAtKey  = "auth.password_confirmed_at"
	passwordTimeout = 900 * time.Second
)

// ConfirmLimiter is the route's own `throttle:6,1`: six a minute for one person.
var ConfirmLimiter = api.Throttle{
	Rules: []api.Rule{api.PerMinute(6, "user", func(r *web.Request) string {
		if user := Current(r); user != nil {
			return user.Email
		}

		return r.IP()
	})},
}

// ConfirmPassword confirms the signed-in person's password (`v1.auth.confirm-password`).
func ConfirmPassword(r *web.Request) *web.Response {
	fields := trimmed(input(r))
	value := fields["password"]
	password, isText := value.(string)
	switch {
	case !filled(value):
		return api.Refused("password", "The password field is required.")
	case !isText:
		return api.Refused("password", "The password field must be a string.")
	}

	if !checkPassword(r, password, Current(r).Password) {
		return api.Refused("password", "The provided password is incorrect.")
	}
	r.Session().Put(confirmedAtKey, date.Now(r).Unix())

	return web.NoContent()
}

// PasswordConfirmed is `password.confirm`: a security change waits for a password or
// passkey confirmed within the timeout.
type PasswordConfirmed struct{}

func (PasswordConfirmed) Handle(r *web.Request, next web.Next) *web.Response {
	at, _ := r.Session().Value[int64](confirmedAtKey)
	if date.Now(r).Unix()-at > int64(passwordTimeout/time.Second) {
		return api.Message(http.StatusLocked, "Password confirmation required.")
	}

	return next(r)
}

// checkPassword is PHP's bcrypt check: it reads only the first 72 bytes of a password,
// where Go's refuses a longer one.
func checkPassword(r *web.Request, password, hashed string) bool {
	return hash.From(r).CheckLogin(bcryptInput(password), hashed)
}
