package authentication

import (
	"context"
	"net/http"

	"go.laravel.com/web"

	"app/domain/authorization"
)

// What self sign-up (spec 035) needs of signing in: the browser that submitted a
// sign-up is signed in once it completes, as any sign-in is.

// signUpPendingKey ties a browser to the sign-up it submitted (SignUps::SESSION_KEY).
const signUpPendingKey = "sign_up.pending"

// CompleteSignIn is CompleteSignIn without "keep me signed in": the one place a session
// starts, for a person signed in by something other than the password step.
func CompleteSignIn(r *web.Request, user *User, res func() *web.Response) *web.Response {
	return completeSignIn(r, user, false, res)
}

// PasswordAlone reports whether nothing more than the password would be asked of the
// person: no second step set up and none required of them (`hasEnabledTwoFactor`,
// `twoStepSatisfied`, `twoStepRequired`).
func PasswordAlone(ctx context.Context, user *User) (bool, error) {
	platform, err := authorization.Platform(ctx, user.ID)
	if err != nil {
		return false, err
	}
	step, err := secondStepOf(ctx, user, platform)

	return !step.enabled && !step.satisfied && !step.required, err
}

// unconfirmedSignUp answers a sign-in with the password of a sign-up nobody confirmed
// yet: the browser takes it over, so the page can send the link again.
func unconfirmedSignUp(r *web.Request, uuid string) *web.Response {
	r.Session().Put(signUpPendingKey, uuid)

	return web.JSON(map[string]string{
		"code":    "sign_up_unconfirmed",
		"message": "Confirm your email first. We can send the link again.",
	}).WithStatus(http.StatusForbidden)
}
