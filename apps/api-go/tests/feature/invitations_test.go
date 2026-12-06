package feature_test

import (
	"net/http"
	"testing"

	"app/tests"
)

// An organization's open invitations, listed and revoked (spec 041, T051), replayed
// against what the PHP application answered. The recorder's invitations stay in the
// template; Vik's Inviter role in Acme is put back here.

func Test_v1_organizations_invitations_index_and_destroy(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `insert into public.roles (organization_id, name, display_name, is_default, guard_name, created_at, updated_at)
		select id, 'custom-inviter', 'Inviter', false, 'web', now(), now() from public.organizations where slug = 'acme-manufacturing'`)
	exec(t, client, `insert into public.role_has_permissions (role_id, permission_id)
		select role.id, permission.id from public.roles role, public.permissions permission
		where role.name = 'custom-inviter' and permission.guard_name = 'web'
		  and permission.name in ('Organization.view', 'Device.view', 'User.view-any', 'User.create')`)
	exec(t, client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select role.id, 'App\Domain\Shared\Models\User', person.id, role.organization_id
		from public.roles role, public.users person where role.name = 'custom-inviter' and person.email = 'viewer@example.test'`)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("invitation.index.guest")
	guest.Replay("invitation.destroy.guest")

	admin := tests.NewBrowser(t, client.Client)
	admin.Replay("invitation.login.admin.csrf-cookie")
	admin.Replay("invitation.login.admin")
	for _, name := range []string{
		"invitation.index", "invitation.index.expired", "invitation.index.pending", "invitation.index.per-page",
		"invitation.index.check.bogus", "invitation.index.check.empty", "invitation.index.check.list",
		"invitation.index.other", "invitation.index.other.invalid", "invitation.index.unknown",
		"invitation.destroy.unknown", "invitation.destroy.not-a-uuid", "invitation.destroy.foreign", "invitation.destroy.super",
		"invitation.destroy.other", "invitation.destroy.expired", "invitation.destroy.accepted", "invitation.destroy.revoked",
		"invitation.destroy", "invitation.destroy.again",
	} {
		admin.Replay(name)
	}
	organizationEffects(t, client, "invitation.admin.effects")

	lead := tests.NewBrowser(t, client.Client)
	lead.Replay("invitation.login.lead.csrf-cookie")
	lead.Replay("invitation.login.lead")
	for _, name := range []string{"invitation.index.lead", "invitation.index.lead.moderator", "invitation.destroy.lead.above", "invitation.destroy.lead.moderator", "invitation.destroy.lead"} {
		lead.Replay(name)
	}
	nobody := tests.NewBrowser(t, client.Client)
	nobody.Replay("invitation.login.nobody.csrf-cookie")
	nobody.Replay("invitation.login.nobody")
	nobody.Replay("invitation.index.no-role")
	nobody.Replay("invitation.destroy.no-role")

	manager := tests.NewBrowser(t, client.Client)
	manager.Replay("invitation.login.manager.csrf-cookie")
	manager.Replay("invitation.login.manager")
	tests.Matches(t, "invitation.login.manager.two-step", manager.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	manager.Replay("invitation.index.manager")
	manager.Replay("invitation.destroy.manager")
	organizationEffects(t, client, "invitation.effects")
}
