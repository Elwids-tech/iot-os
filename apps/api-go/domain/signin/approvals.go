package signin

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/support/api"
	"app/support/settings"
)

// approval is an application a person signs in to, as they read it.
type approval struct {
	UUID         string
	Application  string
	Organization *string
	Off          bool
	Scopes       string
	ApprovedAt   time.Time
	LastUsedAt   time.Time
}

// Mine answers `GET /v1/me/sign-in-approvals`: the applications the person signs in to,
// the last used first. One that lapsed is not there: it asks again.
func Mine(r *web.Request) *web.Response {
	ctx := r.Context()
	if !settings.From(ctx).SignInApps {
		return NotOffered()
	}
	found, err := db.Select[approval](ctx, `select p.uuid::text as uuid, a.name as application, o.name as organization, a.disabled_at is not null as off,
			p.scopes::text as scopes, p.approved_at, p.last_used_at
		from public.sign_in_approvals p join public.sign_in_applications a on a.id = p.sign_in_application_id
		left join public.organizations o on o.id = a.organization_id
		where p.user_id = ? and p.revoked_at is null and p.last_used_at > ? order by p.last_used_at desc, p.id desc`,
		authentication.Current(r).ID, now(ctx).Add(-approvalIdle))
	if err != nil {
		return web.Fail(err)
	}
	shown := make([]map[string]any, len(found))
	for i, each := range found {
		shown[i] = map[string]any{"uuid": each.UUID, "application": map[string]any{"name": each.Application, "organization": each.Organization, "enabled": !each.Off},
			"scopes": json.RawMessage(each.Scopes), "approved_at": api.Time(each.ApprovedAt), "last_used_at": api.Time(each.LastUsedAt)}
	}

	return web.JSON(map[string]any{"data": shown})
}

// Disconnect answers `DELETE /v1/me/sign-in-approvals/{approval}`: the application can
// renew nothing and learns nothing more, and the next sign-in asks again.
func Disconnect(r *web.Request) *web.Response {
	ctx := r.Context()
	if !settings.From(ctx).SignInApps {
		return NotOffered()
	}
	user := authentication.Current(r)
	uuid := r.PathValue("approval")
	if !api.IsUUID(uuid) {
		return api.Message(http.StatusNotFound, "You do not sign in to this app.")
	}
	gone := false
	err := db.Transaction(ctx, func(ctx context.Context) error {
		client, err := db.Select[string](ctx, `update public.sign_in_approvals p set revoked_at = ?, revoked_reason = 'disconnected' from public.sign_in_applications a
			where a.id = p.sign_in_application_id and p.uuid = ? and p.user_id = ? and p.revoked_at is null returning a.oauth_client_id::text`, now(ctx), uuid, user.ID)
		if err != nil || len(client) == 0 {
			gone = err == nil

			return err
		}
		app, err := ByClient(ctx, client[0])
		if err != nil || app == nil {
			return err
		}
		if err := end(ctx, app.ID, client[0], &user.ID, "disconnected"); err != nil {
			return err
		}

		return app.Record(ctx, "sign_in.disconnected", user.ID, nil)
	})
	switch {
	case err != nil:
		return web.Fail(err)
	case gone:
		return api.Message(http.StatusNotFound, "You do not sign in to this app.")
	}

	return web.NoContent()
}

// EndMember ends what a person has in an organization's applications when they leave it.
func EndMember(ctx context.Context, user, organization int64) error {
	applications, err := db.Select[struct {
		ID     int64
		Client string
	}](ctx, `select a.id, a.oauth_client_id::text as client from public.sign_in_applications a where a.organization_id = ? and (
		exists (select 1 from public.sign_in_approvals p where p.sign_in_application_id = a.id and p.user_id = ? and p.revoked_at is null)
		or exists (select 1 from public.sign_in_sessions s where s.sign_in_application_id = a.id and s.user_id = ? and s.ended_at is null)) order by a.id`, organization, user, user)
	if err != nil {
		return err
	}
	for _, app := range applications {
		if _, err := db.Exec(ctx, `update public.sign_in_approvals set revoked_at = ?, revoked_reason = 'member_removed'
			where sign_in_application_id = ? and user_id = ? and revoked_at is null`, now(ctx), app.ID, user); err != nil {
			return err
		}
		if err := end(ctx, app.ID, app.Client, &user, "member_removed"); err != nil {
			return err
		}
	}

	return nil
}

// end stops the sign-ins to an application, of one person or everybody: each is marked
// with why, and no code, token or renewal given in it works any more.
func end(ctx context.Context, application int64, client string, user *int64, why string) error {
	if _, err := db.Exec(ctx, `update public.sign_in_sessions set ended_at = ?, ended_reason = ?
		where sign_in_application_id = ? and ended_at is null and (?::bigint is null or user_id = ?::bigint)`, now(ctx), why, application, user, user); err != nil {
		return err
	}
	for _, statement := range []string{
		`update public.oauth_refresh_tokens set revoked = true where revoked = false and access_token_id in
			(select id from public.oauth_access_tokens where client_id = ? and (?::bigint is null or user_id = ?::bigint))`,
		`update public.oauth_access_tokens set revoked = true where revoked = false and client_id = ? and (?::bigint is null or user_id = ?::bigint)`,
		`update public.oauth_auth_codes set revoked = true where revoked = false and client_id = ? and (?::bigint is null or user_id = ?::bigint)`,
	} {
		if _, err := db.Exec(ctx, statement, client, user, user); err != nil {
			return err
		}
	}

	return nil
}

// Prune removes the sign-ins that ended over 90 days ago, and those as old that no
// application can renew any more.
func Prune(ctx context.Context) (int64, error) {
	at := now(ctx)
	removed, err := db.Exec(ctx, `delete from public.sign_in_sessions s using public.sign_in_applications a where a.id = s.sign_in_application_id and (s.ended_at < ?
		or s.ended_at is null and s.created_at < ? and not exists (select 1 from public.oauth_access_tokens t join public.oauth_refresh_tokens f on f.access_token_id = t.id
			where t.client_id = a.oauth_client_id and t.user_id = s.user_id and f.revoked = false and f.expires_at > ?))`,
		at.Add(-approvalIdle), at.Add(-approvalIdle), at)
	if err != nil {
		return 0, err
	}

	return removed.RowsAffected()
}
