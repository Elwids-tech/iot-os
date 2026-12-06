package feature_test

import (
	"encoding/json"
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

func Test_v1_organizations_members_update_and_destroy(t *testing.T) {
	client := tests.New(t)
	// Where the recorded answers stood: Vik leads people in Acme, and Tess has an agent
	// connection in Acme and in Harbour Shop.
	// The role keeps the id the recorder gave it: Vik's own role change names it.
	var asked struct {
		RoleIDs []int64 `json:"role_ids"`
	}
	if err := json.Unmarshal(tests.Recorded(t, "member.update.lead").Request.Body, &asked); err != nil {
		t.Fatal(err)
	}
	exec(t, client, `insert into public.roles (id, organization_id, name, display_name, is_default, guard_name, created_at, updated_at)
		select ?, id, 'custom-people-lead', 'People Lead', false, 'web', now(), now() from public.organizations where slug = 'acme-manufacturing'`, asked.RoleIDs[1])
	exec(t, client, `insert into public.role_has_permissions (role_id, permission_id)
		select role.id, permission.id from public.roles role, public.permissions permission
		where role.name = 'custom-people-lead' and permission.guard_name = 'web'
		  and permission.name in ('Organization.view', 'Device.view', 'User.view-any', 'User.create', 'User.update', 'User.delete', 'Role.view-any')`)
	exec(t, client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select role.id, 'App\Domain\Shared\Models\User', person.id, role.organization_id
		from public.roles role, public.users person where role.name = 'custom-people-lead' and person.email = 'viewer@example.test'`)
	for token, organization := range map[string]string{"m": "acme-manufacturing", "o": "harbour-shop"} {
		exec(t, client, `insert into public.oauth_clients (id, name, redirect_uris, grant_types, revoked, created_at, updated_at)
			values (gen_random_uuid(), 'Member agent '||?, '[]', '[]', false, '2026-01-10 09:00:00', '2026-01-10 09:00:00')`, token)
		exec(t, client, `insert into public.agent_connections (uuid, user_id, organization_id, oauth_client_id, access_level, expires_at, created_at, updated_at)
			select gen_random_uuid(), person.id, organization.id, client.id, 'read', '2099-01-01 00:00:00', '2026-01-10 09:00:00', '2026-01-10 09:00:00'
			from public.users person, public.organizations organization, public.oauth_clients client
			where person.email = 'twostep@example.test' and organization.slug = ? and client.name = 'Member agent '||?`, organization, token)
		exec(t, client, `insert into public.oauth_access_tokens (id, user_id, client_id, revoked, created_at, updated_at)
			select repeat(?, 80), person.id, client.id, false, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
			from public.users person, public.oauth_clients client where person.email = 'twostep@example.test' and client.name = 'Member agent '||?`, token, token)
		exec(t, client, `insert into public.oauth_refresh_tokens (id, access_token_id, revoked) values (repeat(upper(?), 80), repeat(?, 80), false)`, token, token)
	}
	exec(t, client, `update public.oauth_clients set name = 'Member agent' where name like 'Member agent %'`)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("member.update.guest")
	guest.Replay("member.destroy.guest")

	admin := tests.NewBrowser(t, client.Client)
	admin.Replay("member.login.admin.csrf-cookie")
	admin.Replay("member.login.admin")
	for _, name := range []string{
		"member.update.check.empty", "member.update.check.text", "member.update.check.none", "member.update.check.word",
		"member.update.check.fraction", "member.update.check.twice", "member.update.check.null", "member.update.check.mixed",
		"member.update.keyed", "member.update.unknown-person", "member.update.not-a-number", "member.update.unknown-organization",
		"member.update.unknown-person.invalid", "member.update.outsider", "member.update.foreign-role", "member.update.missing-role",
		"member.update.other", "member.update", "member.update.same", "member.update.last-admin", "member.update.self",
	} {
		admin.Replay(name)
	}
	organizationEffects(t, client, "member.update.effects")

	lead := tests.NewBrowser(t, client.Client)
	lead.Replay("member.login.lead.csrf-cookie")
	lead.Replay("member.login.lead")
	for _, name := range []string{"member.update.lead.escalate", "member.update.lead.above", "member.destroy.lead.above", "member.update.lead", "member.update.lead.moderator"} {
		lead.Replay(name)
	}
	nobody := tests.NewBrowser(t, client.Client)
	nobody.Replay("member.login.nobody.csrf-cookie")
	nobody.Replay("member.login.nobody")
	nobody.Replay("member.update.no-role")
	nobody.Replay("member.update.no-role.invalid")
	nobody.Replay("member.destroy.no-role")

	for _, name := range []string{"member.destroy.last-admin", "member.destroy.outsider", "member.destroy.unknown-person", "member.destroy.other", "member.destroy", "member.destroy.again"} {
		admin.Replay(name)
	}
	organizationEffects(t, client, "member.destroy.effects")

	manager := tests.NewBrowser(t, client.Client)
	manager.Replay("member.login.manager.csrf-cookie")
	manager.Replay("member.login.manager")
	tests.Matches(t, "member.login.manager.two-step", manager.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	manager.Replay("member.update.manager")
	organizationEffects(t, client, "member.manager.effects")
}
