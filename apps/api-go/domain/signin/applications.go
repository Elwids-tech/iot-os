package signin

import (
	"context"
	"time"

	"go.laravel.com/db"
)

// EndOrganization revokes the clients of an organization's applications, and every token
// they were given, before the organization is deleted and takes the applications with it:
// a client that outlived its application would count as an agent's (KindOf).
func EndOrganization(ctx context.Context, organization int64, at time.Time) error {
	for _, statement := range []string{
		`update public.oauth_refresh_tokens set revoked = true where access_token_id in (select t.id from public.oauth_access_tokens t
			join public.sign_in_applications a on a.oauth_client_id = t.client_id where a.organization_id = ?)`,
		`update public.oauth_auth_codes set revoked = true where client_id in (select oauth_client_id from public.sign_in_applications where organization_id = ?)`,
		`update public.oauth_access_tokens set revoked = true where client_id in (select oauth_client_id from public.sign_in_applications where organization_id = ?)`,
	} {
		if _, err := db.Exec(ctx, statement, organization); err != nil {
			return err
		}
	}
	_, err := db.Exec(ctx, `update public.oauth_clients set revoked = true, updated_at = ?
		where id in (select oauth_client_id from public.sign_in_applications where organization_id = ?)`, at.Format(time.DateTime), organization)

	return err
}
