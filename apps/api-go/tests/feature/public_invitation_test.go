package feature_test

import (
	"testing"

	"app/tests"
)

// The page an invitation link opens (spec 041, T051), replayed against what the PHP
// application answered. The recorder's two extra invitations are put back here: Sam's
// for a new super administrator, and Vik's into Beacon.

func Test_v1_invitations_show(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, invited_by_user_id, expires_at, grants_super_admin, created_at, updated_at)
		select '0b0e0000-0000-4000-8000-000000000013', null, 'new.super@example.test', '[]'::json, encode(sha256('invitation-13'), 'hex'), id,
			'2099-01-01 00:00:00', true, '2026-01-11 09:00:00', '2026-01-11 09:00:00'
		from public.users where email = 'super@example.test'`)
	exec(t, client, `insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, invited_by_user_id, expires_at, grants_super_admin, created_at, updated_at)
		select '0b0e0000-0000-4000-8000-000000000014', organization.id, 'viewer@example.test', json_build_array(moderator.id), encode(sha256('invitation-14'), 'hex'), person.id,
			'2099-01-01 00:00:00', false, '2026-01-11 09:00:00', '2026-01-11 09:00:00'
		from public.organizations organization join public.roles moderator on moderator.organization_id = organization.id and moderator.name = 'moderator', public.users person
		where organization.slug = 'beacon-labs' and person.email = 'admin@example.test'`)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	for _, name := range []string{
		"invitation.show", "invitation.show.super", "invitation.show.account", "invitation.show.beacon", "invitation.show.expired",
		"invitation.show.accepted", "invitation.show.revoked", "invitation.show.orphaned", "invitation.show.unknown", "invitation.show.empty-hash",
	} {
		guest.Replay(name)
	}

	admin := tests.NewBrowser(t, client.Client)
	admin.Replay("invitation.show.login.admin.csrf-cookie")
	admin.Replay("invitation.show.login.admin")
	admin.Replay("invitation.show.signed-in")
}
