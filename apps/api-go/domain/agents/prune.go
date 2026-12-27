package agents

import (
	"context"
	"database/sql"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/support/settings"
)

// unusedClientHours is how long an agent's client may wait for a connection before
// `agents:prune` removes it (config/agents.php unused_client_hours).
const unusedClientHours = 24

// unmetDays is how long the assistant's counts of requests no panel meets are kept.
const unmetDays = 400

// Prune is `agents:prune` (PruneAgents): agents register a new Passport client for
// every connection, so an authorization-code client nobody connected is removed after a
// day, unless a partner application (ADR-033) or a sign-in application (ADR-079) has it; activity older than the
// deployment keeps (IOT_AGENTS_ACTIVITY_DAYS) goes, the portal assistant's too; an open proposal past its time
// expires.
func Prune(ctx context.Context) (clients, activity, proposals int64, err error) {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if clients, err = affected(db.Exec(ctx, `delete from public.oauth_clients where created_at < ?
		and id not in (select oauth_client_id from public.agent_connections)
		and id not in (select oauth_client_id from public.integration_applications where oauth_client_id is not null)
		and id not in (select oauth_client_id from public.sign_in_applications)
		and (grant_types)::jsonb @> '["authorization_code"]'`, now.Add(-unusedClientHours*time.Hour))); err != nil {
		return
	}
	if activity, err = affected(db.Exec(ctx, `delete from public.agent_activity where created_at < ?`,
		now.AddDate(0, 0, -settings.From(ctx).AgentActivityDays))); err != nil {
		return
	}
	// What the portal's assistant did is kept as long.
	assistant, err := affected(db.Exec(ctx, `delete from public.assistant_activity where created_at < ?`,
		now.AddDate(0, 0, -settings.From(ctx).AgentActivityDays)))
	if err != nil {
		return
	}
	activity += assistant
	// Counts by day and category, of nobody.
	if _, err = db.Exec(ctx, `delete from public.assistant_unmet_requests where day < ?::date`, now.AddDate(0, 0, -unmetDays).Format(time.DateOnly)); err != nil {
		return
	}
	proposals, err = affected(db.Exec(ctx, `update public.agent_proposals set status = 'expired', updated_at = ?
		where status = 'open' and expires_at < ?`, now, now))

	return
}

// Purge is laravel/passport's `passport:purge`: revoked access tokens, authorization
// codes and refresh tokens go, and those that expired longer ago than keep; an access
// token whose refresh token still works stays. revoked or keep > 0 says which.
func Purge(ctx context.Context, revoked bool, keep time.Duration) error {
	now := date.Now(ctx).UTC()
	where, args := `false`, []any{}
	if revoked {
		where += ` or revoked = true`
	}
	if keep > 0 {
		where += ` or expires_at < ?`
		args = append(args, now.Add(-keep))
	}
	if _, err := db.Exec(ctx, `delete from public.oauth_access_tokens t where (`+where+`)
		and not exists (select 1 from public.oauth_refresh_tokens r where r.access_token_id = t.id and r.revoked = false
			and (r.expires_at is null or r.expires_at > ?))`, append(args, now)...); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `delete from public.oauth_auth_codes where (`+where+`)`, args...); err != nil {
		return err
	}
	// The device code grant is off (Passport::$deviceCodeGrantEnabled), so its codes
	// are left alone, as PHP leaves them.
	_, err := db.Exec(ctx, `delete from public.oauth_refresh_tokens where (`+where+`)`, args...)

	return err
}

func affected(result sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}

	return result.RowsAffected()
}
