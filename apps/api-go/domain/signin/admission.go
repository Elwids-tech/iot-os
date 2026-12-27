package signin

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// The identity scopes an application may ask for. Any other is ignored, as the standard
// asks; `offline_access` is one of those, because renewal is always given.
const (
	OpenID  = "openid"
	Profile = "profile"
	Email   = "email"
)

// Scopes keeps the identity scopes of a request, each once, in the order asked.
func Scopes(asked []string) []string {
	kept := []string{}
	for _, scope := range asked {
		if (scope == OpenID || scope == Profile || scope == Email) && !slices.Contains(kept, scope) {
			kept = append(kept, scope)
		}
	}

	return kept
}

// App is a sign-in application as signing in reads it.
type App struct {
	ID             int64
	UUID           string
	Name           string
	OrganizationID *int64
	// Organization is the name of who registered it; nil for the platform's own.
	Organization *string
	Trusted      bool
	Off          bool
}

// ByClient is the application a client belongs to, or nil when it is another kind's.
func ByClient(ctx context.Context, client string) (*App, error) {
	found, err := db.Select[App](ctx, `select a.id, a.uuid::text as uuid, a.name, a.organization_id, o.name as organization, a.trusted,
			(a.disabled_at is not null or c.revoked) as off
		from public.sign_in_applications a
		join public.oauth_clients c on c.id = a.oauth_client_id
		left join public.organizations o on o.id = a.organization_id
		where a.oauth_client_id = ?`, client)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// Why a person is not let in to an application.
const (
	ApplicationOff = "application_off"
	NotMember      = "not_member"
)

// Refusal says why the application does not admit the person, or is empty. It is read
// afresh at sign-in, at every renewal and at every identity request, never from a token.
// A super administrator has no way in to an organization they do not belong to.
func Refusal(ctx context.Context, app *App, user int64) (string, error) {
	if app.Off {
		return ApplicationOff, nil
	}
	admitted, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.users u where u.id = ? and (?::bigint is null or exists (
		select 1 from public.organization_user m join public.organizations o on o.id = m.organization_id
		where m.user_id = u.id and m.organization_id = ?::bigint and o.deleted_at is null)))`, user, app.OrganizationID, app.OrganizationID)
	if err != nil || admitted {
		return "", err
	}

	return NotMember, nil
}

// approvalIdle is how long an unused approval lasts.
const approvalIdle = 90 * 24 * time.Hour

func now(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }

// Approved is whether the person agreed, and still does, that the application may learn
// all of this.
func Approved(ctx context.Context, app *App, user int64, scopes []string) (bool, error) {
	asked, err := json.Marshal(scopes)
	if err != nil {
		return false, err
	}

	return db.SelectOne[bool](ctx, `select exists (select 1 from public.sign_in_approvals
		where user_id = ? and sign_in_application_id = ? and revoked_at is null and last_used_at > ? and scopes @> ?::jsonb)`,
		user, app.ID, now(ctx).Add(-approvalIdle), string(asked))
}

// Approve writes down the person's agreement. One that is still live gains what is new;
// a lapsed one ends and another begins.
func Approve(ctx context.Context, app *App, user int64, scopes []string) error {
	at := now(ctx)
	if _, err := db.Exec(ctx, `update public.sign_in_approvals set revoked_at = ?, revoked_reason = 'lapsed'
		where user_id = ? and sign_in_application_id = ? and revoked_at is null and last_used_at <= ?`, at, user, app.ID, at.Add(-approvalIdle)); err != nil {
		return err
	}
	agreed, err := json.Marshal(scopes)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `insert into public.sign_in_approvals as held (uuid, user_id, sign_in_application_id, scopes, approved_at, last_used_at)
		values (gen_random_uuid(), ?, ?, ?::jsonb, ?, ?)
		on conflict (user_id, sign_in_application_id) where revoked_at is null do update set approved_at = excluded.approved_at, last_used_at = excluded.last_used_at,
			scopes = (select jsonb_agg(distinct scope) from jsonb_array_elements(held.scopes || excluded.scopes) scope)`,
		user, app.ID, string(agreed), at, at)

	return err
}

// used keeps the person's approval alive.
func used(ctx context.Context, app *App, user int64) error {
	_, err := db.Exec(ctx, `update public.sign_in_approvals set last_used_at = ? where user_id = ? and sign_in_application_id = ? and revoked_at is null`,
		now(ctx), user, app.ID)

	return err
}

// Session is one person in one application from one browser session.
type Session struct {
	SID string
	// AuthTime is when they signed in here; nil when their session does not say.
	AuthTime *time.Time
}

// unknown stands for a sign-in from before its time was kept.
var unknown = time.Unix(0, 0).UTC()

// Begin is the sign-in a new code is for: the one this browser session already has with
// the application, if the person has not signed in here again since, or a new one. held
// are the sign-ins the browser session made.
func Begin(ctx context.Context, app *App, user int64, held []string, signedIn time.Time, kept *int64) (session Session, begun bool, err error) {
	at := signedIn.UTC().Truncate(time.Second)
	if signedIn.IsZero() {
		at = unknown
	}
	list, err := json.Marshal(append([]string{}, held...))
	if err != nil {
		return Session{}, false, err
	}
	if err := used(ctx, app, user); err != nil {
		return Session{}, false, err
	}
	live, err := db.Select[string](ctx, `select sid::text from public.sign_in_sessions where user_id = ? and sign_in_application_id = ? and ended_at is null
		and auth_time = ? and ?::jsonb @> to_jsonb(sid::text) order by created_at desc limit 1`, user, app.ID, at, string(list))
	if err != nil {
		return Session{}, false, err
	}
	if len(live) == 0 {
		begun = true
		if live, err = db.Select[string](ctx, `insert into public.sign_in_sessions (sid, user_id, sign_in_application_id, kept_sign_in_id, auth_time, created_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?) returning sid::text`, user, app.ID, kept, at, now(ctx)); err != nil {
			return Session{}, false, err
		}
	}

	return Session{SID: live[0], AuthTime: known(at)}, begun, nil
}

func known(at time.Time) *time.Time {
	if at.Equal(unknown) {
		return nil
	}

	return &at
}

// Continue is the sign-in a code or refresh token was issued in, or nil when the person
// may no longer have an identity in the application: it ended, they are not admitted any
// more, or their approval is gone.
func Continue(ctx context.Context, app *App, user int64, sid string, scopes []string) (*Session, error) {
	found, err := db.Select[time.Time](ctx, `select auth_time from public.sign_in_sessions
		where sid::text = ? and user_id = ? and sign_in_application_id = ? and ended_at is null`, sid, user, app.ID)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	good, err := Good(ctx, app, user, scopes)
	if err != nil || !good {
		return nil, err
	}
	if err := used(ctx, app, user); err != nil {
		return nil, err
	}

	return &Session{SID: sid, AuthTime: known(found[0])}, nil
}

// Good is whether the application may learn this of the person now.
func Good(ctx context.Context, app *App, user int64, scopes []string) (bool, error) {
	if refusal, err := Refusal(ctx, app, user); err != nil || refusal != "" {
		return false, err
	}

	return Approved(ctx, app, user, scopes)
}

// person is what an application may learn of someone.
type person struct {
	Name            string
	Email           string
	EmailVerifiedAt *time.Time
}

// about are the claims the scopes allow, `sub` first.
func about(ctx context.Context, user int64, scopes []string) (*claims, error) {
	found, err := db.Select[person](ctx, `select name, email, email_verified_at from public.users where id = ?`, user)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	said := &claims{Subject: strconv.FormatInt(user, 10)}
	if slices.Contains(scopes, Profile) {
		said.Name = &found[0].Name
	}
	if slices.Contains(scopes, Email) {
		verified := found[0].EmailVerifiedAt != nil
		said.Email, said.EmailVerified = &found[0].Email, &verified
	}

	return said, nil
}

// claims are what an ID token and the identity endpoint say of a person.
type claims struct {
	Subject       string  `json:"sub"`
	Name          *string `json:"name,omitempty"`
	Email         *string `json:"email,omitempty"`
	EmailVerified *bool   `json:"email_verified,omitempty"`
}
