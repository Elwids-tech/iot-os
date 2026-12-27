package agents

import (
	"net/http"
	"strconv"

	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/signin"
	"app/support/php"
)

// SignOut answers `GET /oauth/logout`: OpenID Connect's RP-Initiated Logout. An
// application that shows whose sign-in it is ends the person's session here at once;
// anyone else's link only leads to a page that asks. Afterwards the person goes back to
// the application, at an address it registered for that, or to the portal.
func SignOut(r *web.Request) *web.Response {
	ctx := r.Context()
	query := inputOf(r).query
	text := func(name string) string {
		value, _ := query.Values[name].(string)

		return value
	}
	hint := signin.ReadHint(ctx, text("id_token_hint"))
	// An application that names itself must be the one the token is for.
	if client := text("client_id"); hint != nil && client != "" && client != hint.Client {
		hint = nil
	}
	back := portalPage(r, "/")
	if hint != nil {
		after, err := signin.AfterSignOut(ctx, hint.Client)
		if err != nil {
			return web.Fail(err)
		}
		if address := text("post_logout_redirect_uri"); address != "" && returnAllowed(address, after) {
			back = address
			if state := text("state"); state != "" {
				back = makeRedirect(address, ordered("state", state))
			}
		}
	}
	leave := func() *web.Response {
		return redirectPage(back, false).WithHeader("Cache-Control", "no-store, private")
	}
	user := authentication.Current(r)
	if user == nil {
		return leave()
	}
	if hint != nil && hint.User == strconv.FormatInt(user.ID, 10) {
		return authentication.SignOut(r, leave)
	}

	return redirectPage(portalPage(r, "/sign-out")+"?"+buildQuery(ordered("return", fullURL(r)), false), true)
}

// SignOutPosted answers `POST /oauth/logout`.
func SignOutPosted(r *web.Request) *web.Response {
	return askAgain(r, "id_token_hint", "client_id", "post_logout_redirect_uri", "state")
}

// askAgain sends the browser to the same address with what a form said, as a request of
// its own. A form sent from another site carries no session cookie. Only what is named is
// repeated: an address is kept in histories and logs.
func askAgain(r *web.Request, names ...string) *web.Response {
	given := inputOf(r)
	asked := php.NewObject()
	for _, name := range names {
		if value, isText := given.value(name).(string); isText && value != "" {
			asked.Set(name, value)
		}
	}
	to := address(r, r.URL.Path)
	if len(asked.Keys) > 0 {
		to = makeRedirect(to, asked)
	}

	return redirectPage(to, false).WithStatus(http.StatusSeeOther).WithHeader("Cache-Control", "no-store, private")
}
