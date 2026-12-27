package authentication

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// A super administrator signs in as someone else to see the portal as they do, and
// leaves to become themself again on the admin page they started from (the PHP
// application's Impersonation). The admin and the portal share one session, so
// impersonation lives in it: the session's person becomes the one impersonated, and
// the session remembers who started it and where to go back to. Nothing is stored
// beyond the session. The person's two-step sign-in is not asked for, and a password
// the super administrator confirmed earlier does not carry over.

const impersonationKey = "impersonation"

// impersonation is what the session keeps while a super administrator acts as someone.
type impersonation struct {
	ImpersonatorID int64   `json:"impersonator_id"`
	ReturnURL      *string `json:"return_url"`
	StartedAt      string  `json:"started_at"`
}

// impersonationOf is the session's impersonation, or nil.
func impersonationOf(r *web.Request) *impersonation {
	if Current(r) == nil {
		return nil
	}
	state, ok := r.Session().Value[impersonation](impersonationKey)
	if !ok || state.ImpersonatorID == 0 {
		return nil
	}

	return &state
}

// Personal refuses a super administrator acting as someone (spec 034): that person's own
// sign-in security stays theirs, and so does connecting an AI agent in their name.
type Personal struct{}

func (Personal) Handle(r *web.Request, next web.Next) *web.Response {
	if impersonationOf(r) != nil {
		return api.Early(web.JSON(map[string]string{
			"code":    "impersonating",
			"message": "Leave impersonation to do this. It belongs to the person you are acting as.",
		}).WithStatus(http.StatusForbidden))
	}

	return next(r)
}

// impersonationView is the `impersonation` of AuthenticatedUserResource.
type impersonationView struct {
	Impersonator struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"impersonator"`
	StartedAt string `json:"started_at"`
}

// impersonationViewOf is the super administrator acting as the signed-in person, or nil.
func impersonationViewOf(r *web.Request, user *User) (*impersonationView, error) {
	state := impersonationOf(r)
	if state == nil || Current(r).ID != user.ID {
		return nil, nil
	}
	impersonator, err := Users{}.Find(r, strconv.FormatInt(state.ImpersonatorID, 10))
	if err != nil || impersonator == nil {
		return nil, err
	}
	view := &impersonationView{StartedAt: state.StartedAt}
	view.Impersonator.ID, view.Impersonator.Name, view.Impersonator.Email = impersonator.ID, impersonator.Name, impersonator.Email

	return view, nil
}

// actingAs marks the request when a super administrator acts as the signed-in person,
// so what they are recorded doing carries `impersonated_by`.
func actingAs(r *web.Request, user *User) *web.Request {
	if state := impersonationOf(r); state != nil {
		return r.WithContext(audit.ActingAs(r.Context(), user.ID, state.ImpersonatorID))
	}

	return r
}

// Impersonate starts acting as someone (`v1.admin.users.impersonation.store`): super
// administrators only, never as themself or another super administrator, and not
// while already acting as someone.
func Impersonate(r *web.Request) *web.Response {
	named := r.PathValue("user")
	person, err := Users{}.Find(r, named)
	if err != nil {
		return web.Fail(err)
	}
	if person == nil {
		return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.User+"] "+named))
	}

	fields := trimmed(input(r))
	var returnURL *string
	if value := fields["return_url"]; value != nil {
		text, isText := value.(string)
		switch {
		case !isText:
			return api.Refused("return_url", "The return url field must be a string.")
		case utf8.RuneCountInString(text) > 2048:
			return api.Refused("return_url", "The return url field must not be greater than 2048 characters.")
		}
		returnURL = &text
	}

	impersonator := Current(r)
	switch {
	case !impersonator.IsSuperAdmin:
		return api.Message(http.StatusForbidden, "")
	case impersonationOf(r) != nil:
		return api.Refused("user", "Leave the current impersonation first.")
	case impersonator.ID == person.ID:
		return api.Refused("user", "You cannot impersonate yourself.")
	case person.IsSuperAdmin:
		return api.Refused("user", "Super administrators cannot be impersonated.")
	}

	// Recorded first: the session is kept whatever this answers, so one that could not be
	// recorded must not have become the person yet.
	if err := audit.Record(r, audit.Entry{
		Action:  "user.impersonation_started",
		Actor:   &impersonator.ID,
		Details: map[string]any{"user_id": person.ID, "email": person.Email},
	}); err != nil {
		return web.Fail(err)
	}
	if err := auth.Login(r, person, false); err != nil {
		return web.Fail(err)
	}
	session := r.Session()
	session.Forget(confirmedAtKey)
	session.Put(impersonationKey, impersonation{
		ImpersonatorID: impersonator.ID,
		ReturnURL:      safeReturnURL(settings.From(r), returnURL),
		StartedAt:      date.Now(r).UTC().Format("2006-01-02T15:04:05-07:00"),
	})

	return web.NoContent()
}

// LeaveImpersonation becomes the super administrator again (`v1.auth.impersonation.destroy`)
// and answers where to send them: the admin page they started from, or the admin's
// home. One whose super administrator access went while they were away is signed out.
func LeaveImpersonation(r *web.Request) *web.Response {
	state := impersonationOf(r)
	if state == nil {
		return api.Refused("impersonation", "You are not impersonating anyone.")
	}
	person := Current(r)
	impersonator, err := Users{}.Find(r, strconv.FormatInt(state.ImpersonatorID, 10))
	if err != nil {
		return web.Fail(err)
	}
	session := r.Session()
	session.Forget(impersonationKey, confirmedAtKey)
	admin := settings.From(r).Admin
	answer := func(to string) *web.Response {
		return web.JSON(map[string]any{"data": map[string]string{"return_url": to}})
	}

	if impersonator == nil || !impersonator.IsSuperAdmin {
		if err := auth.Logout(r); err != nil {
			return web.Fail(err)
		}

		return answer(admin)
	}
	if err := auth.Login(r, impersonator, false); err != nil {
		return web.Fail(err)
	}
	if err := audit.Record(r, audit.Entry{
		Action:  "user.impersonation_ended",
		Actor:   &impersonator.ID,
		Details: map[string]any{"user_id": person.ID, "email": person.Email},
	}); err != nil {
		return web.Fail(err)
	}
	if state.ReturnURL != nil {
		return answer(*state.ReturnURL)
	}

	return answer(admin)
}

// safeReturnURL keeps only an address on the platform's own apps: one of the hosts
// whose pages are the application's, or the admin app's.
func safeReturnURL(deployment *settings.Settings, address *string) *string {
	if address == nil || *address == "" {
		return nil
	}
	parsed, err := url.Parse(*address)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil
	}
	trusted := []string{}
	for _, origin := range deployment.Stateful {
		if origin = strings.TrimSpace(origin); origin != "" {
			trusted = append(trusted, origin)
		}
	}
	if admin, err := url.Parse(deployment.Admin); err == nil && admin.Host != "" {
		trusted = append(trusted, admin.Host)
	}
	if !slices.Contains(trusted, parsed.Host) {
		return nil
	}

	return address
}
