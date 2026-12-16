package authentication

import (
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/web"

	"app/domain/authorization"
	"app/domain/branding"
	"app/support/api"
	"app/support/settings"
)

// Who may be signed in at a billing account's portal address, and where a session
// works (spec 036 US4, research R6 and R8), as the PHP application's PortalAccess and
// EnsurePortalAccess decide it. On the platform's own hosts nothing here changes
// anything.

// admits reports whether the person may be signed in at the request's address
// (PortalAccess::admits, FR-020): they belong to an organization of its account, or
// may open administration.
func admits(r *web.Request, user *User) (bool, error) {
	if branding.AddressOf(r.Context()) == nil || user.IsSuperAdmin {
		return true, nil
	}
	platform, err := authorization.Platform(r, user.ID)
	if err != nil || platform[authorization.PlatformAccess] {
		return err == nil, err
	}

	return branding.BelongsHere(r.Context(), user.ID)
}

// bind ties the session just started to the request's address (PortalAccess::bind).
func bind(r *web.Request) {
	session := r.Session()
	if mark := branding.SessionMark(r.Context()); mark != "" {
		session.Put(branding.SessionKey, mark)
	} else {
		session.Forget(branding.SessionKey)
	}
}

// BindSession ties a session another package started to the request's address, as any
// sign-in does: accepting an invitation signs the person in.
func BindSession(r *web.Request) { bind(r) }

// keptMarkAt is what a kept sign-in started at the request's address carries: this
// build's mark, and after it the custom domain's, so it resumes only there and only
// on this build.
func keptMarkAt(r *web.Request) string {
	if mark := branding.SessionMark(r.Context()); mark != "" {
		return keptMark + ":" + mark
	}

	return keptMark
}

// SessionBelongs ends a session used anywhere but where it was started (the first half
// of EnsurePortalAccess, research R6): one from a custom domain is refused on the
// platform's hosts and on any other domain, and the reverse. Browsers never send the
// cookie across hosts; this covers a copied one, and a domain removed and claimed
// again. It runs in the session stack, once a kept sign-in has been resumed.
type SessionBelongs struct{}

func (SessionBelongs) Handle(r *web.Request, next web.Next) *web.Response {
	if !settings.From(r).AddressesEnabled || r.Is("api/v1/portal/*") || Current(r) == nil {
		return next(r)
	}
	started, _ := r.Session().Value[string](branding.SessionKey)
	if started == branding.SessionMark(r.Context()) {
		return next(r)
	}
	if err := auth.Logout(r); err != nil {
		return web.Fail(err)
	}

	return api.Unauthenticated()
}

// notHere keeps a signed-in person out of an address they may not use (the second half
// of EnsurePortalAccess, FR-020 and FR-023), on every request and not only at sign-in:
// a name under the platform's domain shares the platform's session, and a person can
// lose their last organization under an account while signed in. Nil lets them on.
//
// A session that belongs to the address's own host is ended; one shared with the
// platform's address is left alone, so opening someone else's portal does not sign a
// person out of their own. Signing out is always allowed.
func notHere(r *web.Request, user *User) *web.Response {
	if branding.AddressOf(r.Context()) == nil || r.Is("api/v1/auth/logout") {
		return nil
	}
	admitted, err := admits(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if admitted {
		return nil
	}
	if branding.OwnsSession(r.Context()) {
		if err := auth.Logout(r); err != nil {
			return web.Fail(err)
		}
	}

	// EnsurePortalAccess answers before the no-store rule is reached.
	return api.Early(web.JSON(struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{branding.NotAvailableHere, "This account cannot sign in at this address."}).WithStatus(http.StatusForbidden))
}
