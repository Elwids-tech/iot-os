package feature_test

import (
	"net/http"
	"testing"

	"app/tests"
)

// The platform's roles (spec 041, T051), replayed against what the PHP application
// answered: Mona reads every organization's roles and changes what some of them grant,
// with Vault Works' ceiling narrowed and a role of no organization beside them.
func Test_v1_admin_roles(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `insert into public.roles (id, name, display_name, guard_name, organization_id, created_at, updated_at)
		values (900, 'recorded-platform-role', 'Recorded platform role', 'web', null, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`)
	exec(t, client, `update public.organizations set permissions_restricted = true where slug = 'vault-works'`)
	exec(t, client, `insert into public.organization_permission (organization_id, permission_id)
		select organization.id, permission.id from public.organizations organization, public.permissions permission
		where organization.slug = 'vault-works' and permission.guard_name = 'web' and permission.name in ('Device.view', 'Dashboard.view', 'User.view-any')`)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	for _, name := range []string{"platform-roles.index.guest", "platform-roles.show.guest", "platform-roles.update.guest"} {
		guest.Replay(name)
	}

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("platform-roles.login.admin.csrf-cookie")
	asha.Replay("platform-roles.login.admin")
	for _, name := range []string{
		"platform-roles.index.admin", "platform-roles.show.admin", "platform-roles.show.admin.unknown",
		"platform-roles.update.admin", "platform-roles.update.admin.invalid",
	} {
		asha.Replay(name)
	}

	mona := tests.NewBrowser(t, client.Client)
	mona.Replay("platform-roles.login.manager.csrf-cookie")
	mona.Replay("platform-roles.login.manager")
	tests.Matches(t, "platform-roles.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	for _, name := range []string{
		"platform-roles.index", "platform-roles.index.search", "platform-roles.index.search.key", "platform-roles.index.search.case",
		"platform-roles.index.search.blank", "platform-roles.index.page-2", "platform-roles.index.organization", "platform-roles.index.organization.search",
		"platform-roles.index.organization.unknown", "platform-roles.index.organization.not-a-uuid", "platform-roles.index.per-page.big",
		"platform-roles.index.per-page.zero", "platform-roles.index.per-page.text",
		"platform-roles.show", "platform-roles.show.administrator", "platform-roles.show.narrowed",
		"platform-roles.show.unknown", "platform-roles.show.not-a-number", "platform-roles.show.platform",
		"platform-roles.update.check.empty", "platform-roles.update.check.text", "platform-roles.update.check.null",
		"platform-roles.update.check.items", "platform-roles.update.check.keyed",
		"platform-roles.update.unknown", "platform-roles.update.not-a-number", "platform-roles.update.platform",
		"platform-roles.update.unavailable", "platform-roles.update.unknown-permission", "platform-roles.update.platform-permission",
		"platform-roles.update.administrator", "platform-roles.update.administrator.same",
		"platform-roles.update", "platform-roles.update.same", "platform-roles.update.narrowed", "platform-roles.update.none", "platform-roles.update.back",
	} {
		mona.Replay(name)
	}
	organizationEffects(t, client, "platform-roles.effects")

	cara := tests.NewBrowser(t, client.Client)
	cara.Replay("platform-roles.login.chief.csrf-cookie")
	cara.Replay("platform-roles.login.chief")
	tests.Matches(t, "platform-roles.login.chief.two-step", cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil))
	cara.Replay("platform-roles.index.chief")
	cara.Replay("platform-roles.show.chief")
}
