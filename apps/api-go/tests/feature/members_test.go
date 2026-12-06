package feature_test

import (
	"fmt"
	"net/http"
	"testing"

	"app/tests"
)

// An organization's members, its roles and what its roles may grant (spec 041, T051),
// replayed against what the PHP application answered. The crowd the recorder put in
// Zenith Depot stays in the template; Vault Works' narrowed ceiling is put back here.

func Test_v1_organizations_members_and_roles(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `update public.organizations set permissions_restricted = true where slug = 'vault-works'`)
	exec(t, client, `insert into public.organization_permission (organization_id, permission_id)
		select organization.id, permission.id from public.organizations organization, public.permissions permission
		where organization.slug = 'vault-works' and permission.name in ('Device.view', 'Dashboard.view', 'User.view-any')`)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("members.guest")
	guest.Replay("roles.guest")
	guest.Replay("role-permissions.guest")

	admin := tests.NewBrowser(t, client.Client)
	admin.Replay("members.login.admin.csrf-cookie")
	admin.Replay("members.login.admin")
	for _, name := range []string{
		"members", "members.search", "members.search.email", "members.search.case", "members.search.like", "members.search.blank",
		"members.page-2", "members.page-beyond", "members.page.text", "members.page.zero", "members.page.padded",
		"members.per-page.text", "members.per-page.zero", "members.per-page.large", "members.per-page.fraction",
		"members.per-page.prefix", "members.per-page.empty", "members.carried",
		"members.moderator", "members.other", "members.unknown", "members.not-a-uuid",
		"roles", "roles.moderator", "roles.other", "roles.unknown",
		"role-permissions", "role-permissions.moderator", "role-permissions.other", "role-permissions.unknown",
	} {
		admin.Replay(name)
	}

	viewer := tests.NewBrowser(t, client.Client)
	viewer.Replay("members.login.viewer.csrf-cookie")
	viewer.Replay("members.login.viewer")
	for _, name := range []string{"members.member", "roles.member", "role-permissions.member", "members.direct", "roles.direct"} {
		viewer.Replay(name)
	}
	nobody := tests.NewBrowser(t, client.Client)
	nobody.Replay("members.login.nobody.csrf-cookie")
	nobody.Replay("members.login.nobody")
	nobody.Replay("members.no-role")
	nobody.Replay("roles.no-role")
	nobody.Replay("role-permissions.no-role")

	manager := tests.NewBrowser(t, client.Client)
	manager.Replay("members.login.manager.csrf-cookie")
	manager.Replay("members.login.manager")
	tests.Matches(t, "members.login.manager.two-step", manager.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	for _, page := range []int{1, 2, 7, 8, 9, 12, 13, 14, 20} {
		manager.Replay(fmt.Sprintf("members.crowd.%d", page))
	}
	manager.Replay("members.crowd.short")
	manager.Replay("roles.manager")
	manager.Replay("role-permissions.manager")
	manager.Replay("members.manager")
}
