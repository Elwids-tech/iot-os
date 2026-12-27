package authentication

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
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
	// Credentials is the super administrator's credentialsOf when it started.
	Credentials string `json:"credentials"`
	// session is the id of the session it was read from, before that one is replaced.
	session string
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
	state.session = r.Session().ID()

	return &state
}

// credentialsOf is a fingerprint of what the person's sign-ins depend on: their password,
// and the last change to their two-step sign-in that ended the others. The framework and
// EndSignIns end the sessions of the person who changed them, but this one is the
// impersonated person's.
func credentialsOf(ctx context.Context, user *User) (string, error) {
	change, err := db.SelectOne[int64](ctx, `select coalesce(max(id), 0) from public.activity_log where subject_type = ? and subject_id = ? and event in (?, ?, ?, ?)`,
		php.User, user.ID, TwoStepEnabled, TwoStepDisabled, TwoStepReset, RecoveryCodesRegenerated)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(user.Password + "|" + strconv.FormatInt(change, 10)))

	return hex.EncodeToString(sum[:]), nil
}

// stands is whether the super administrator who is acting may still be signed in here:
// they exist, have the role, and no password reset or change to their two-step sign-in
// ended their sign-ins since it started.
func (i impersonation) stands(ctx context.Context) (bool, error) {
	impersonator, err := Users{}.Find(ctx, strconv.FormatInt(i.ImpersonatorID, 10))
	if err != nil || impersonator == nil || !impersonator.IsSuperAdmin {
		return false, err
	}
	credentials, err := credentialsOf(ctx, impersonator)

	return err == nil && subtle.ConstantTimeCompare([]byte(credentials), []byte(i.Credentials)) == 1, err
}

// endActing signs the browser out of an impersonation that no longer stands, with what it
// kept of the super administrator's and their push here. It answers whether the browser
// is to drop its cookie.
func endActing(r *web.Request, acting *impersonation) (forget bool, err error) {
	person := Current(r)
	kept, forget, err := endKept(r)
	if err != nil {
		return false, err
	}
	if err := acting.forgetPush(r, kept); err != nil {
		return false, err
	}
	if err := auth.Logout(r); err != nil {
		return false, err
	}

	return forget, acting.ended(r, person)
}

// forgetPush deletes the super administrator's push devices of the browser with that kept
// sign-in.
func (i impersonation) forgetPush(ctx context.Context, kept int64) error {
	return deletePushDevices(ctx, i.ImpersonatorID, func(device browserDevice) bool { return device.of("", kept) })
}

// ended records that the super administrator stopped acting as the person.
func (i impersonation) ended(ctx context.Context, person *User) error {
	// Requests of the same moment each come here: the first records it.
	first, err := cache.Add(ctx, "impersonation.ended:"+i.session, true, time.Minute)
	if err != nil || !first {
		return err
	}

	return audit.Record(ctx, audit.Entry{
		Action:  "user.impersonation_ended",
		Actor:   &i.ImpersonatorID,
		Details: map[string]any{"user_id": person.ID, "email": person.Email},
	})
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

	credentials, err := credentialsOf(r, impersonator)
	if err != nil {
		return web.Fail(err)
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
		Credentials:    credentials,
	})

	return web.NoContent()
}

// LeaveImpersonation becomes the super administrator again (`v1.auth.impersonation.destroy`)
// and answers where to send them: the admin page they started from, or the admin's
// home. One who may no longer act as anyone is signed out instead.
func LeaveImpersonation(r *web.Request) *web.Response {
	state := impersonationOf(r)
	if state == nil {
		return api.Refused("impersonation", "You are not impersonating anyone.")
	}
	person := Current(r)
	admin := settings.From(r).Admin
	answer := func(to string) *web.Response {
		return web.JSON(map[string]any{"data": map[string]string{"return_url": to}})
	}
	holds, err := signInHolds(r)
	if err != nil {
		return web.Fail(err)
	}
	impersonator, err := Users{}.Find(r, strconv.FormatInt(state.ImpersonatorID, 10))
	if err != nil {
		return web.Fail(err)
	}
	if !holds || impersonator == nil {
		forget, err := endActing(r, state)
		if err != nil {
			return web.Fail(err)
		}
		if forget {
			return answer(admin).WithCookie(forgetKept())
		}

		return answer(admin)
	}
	r.Session().Forget(impersonationKey, confirmedAtKey)
	if err := auth.Login(r, impersonator, false); err != nil {
		return web.Fail(err)
	}
	if err := state.ended(r, person); err != nil {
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
