package signin

import (
	"context"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/support/platformsettings"
)

// Connected is whether the person has a live connection with a partner application
// (ADR-033), which may then also learn who they are: the same rules as acting for them.
func Connected(ctx context.Context, client string, user int64) (bool, error) {
	if on := platformsettings.Effective(ctx); !on.SignInApps || !on.Partners {
		return false, nil
	}

	return db.SelectOne[bool](ctx, `select exists (select 1 from public.agent_connections c
		join public.integration_applications a on a.id = c.integration_application_id and a.oauth_client_id = c.oauth_client_id and a.revoked_at is null
		join public.organizations o on o.id = c.organization_id and o.deleted_at is null and o.partner_connections_enabled
		join public.organization_user m on m.organization_id = o.id and m.user_id = c.user_id
		where c.user_id = ? and c.oauth_client_id = ? and c.access_level = 'operate' and c.revoked_at is null and c.expires_at >= ?)`,
		user, client, date.Now(ctx).UTC())
}
