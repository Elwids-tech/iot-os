package feature_test

import (
	"slices"
	"testing"

	"go.laravel.com/db"

	"app/database/platform"
	"app/tests"
)

// The permissions of reports go to the built-in roles as those of dashboards did (spec 046,
// FR-035). A custom role gets nothing, and a restricted organization what its ceiling holds.
func Test_report_permissions_go_to_the_built_in_roles(t *testing.T) {
	client := tests.New(t)
	// The migration has run over the recorded organizations, which are not restricted.
	granted := func(slugs ...string) string {
		return value[string](t, client, `select coalesce(string_agg(granted, '; ' order by granted), '') from (
			select o.slug || ' ' || r.name || ': ' || string_agg(substr(p.name, 8), ' ' order by p.id) as granted
			  from public.role_has_permissions h
			  join public.permissions p on p.id = h.permission_id and p.name like 'Report.%' and p.guard_name = 'web'
			  join public.roles r on r.id = h.role_id
			  join public.organizations o on o.id = r.organization_id
			 where o.slug = any(?) group by o.slug, r.id, r.name) as every`, slugs)
	}
	if got, want := granted("acme-manufacturing"), "acme-manufacturing member: view; acme-manufacturing moderator: view create; acme-manufacturing organization-admin: view create manage"; got != want {
		t.Errorf("built-in roles: %s", got)
	}

	exec(t, client, `do $$
		declare
			account bigint := (select billing_account_id from public.organizations where slug = 'acme-manufacturing');
			viewed bigint := (select id from public.permissions where name = 'Report.view' and guard_name = 'web');
			acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
			restricted bigint; opened bigint; made bigint;
		begin
			insert into public.organizations (uuid, name, slug, billing_account_id, permissions_restricted, created_at, updated_at)
				values (gen_random_uuid(), 'Restricted', 'restricted', account, true, now(), now()) returning id into restricted;
			insert into public.organizations (uuid, name, slug, billing_account_id, permissions_restricted, created_at, updated_at)
				values (gen_random_uuid(), 'Opened', 'opened', account, true, now(), now()) returning id into opened;
			insert into public.organization_permission (organization_id, permission_id) values (opened, viewed);
			insert into public.roles (name, guard_name, organization_id, is_default, created_at, updated_at)
				select role, 'web', organization, true, now(), now() from unnest(array['organization-admin', 'moderator', 'member']) role, unnest(array[restricted, opened]) organization;
			-- A role of their own, with more than a moderator has.
			insert into public.roles (name, guard_name, organization_id, is_default, created_at, updated_at) values ('analyst', 'web', acme, false, now(), now()) returning id into made;
			insert into public.role_has_permissions (permission_id, role_id) select id, made from public.permissions where name like 'Dashboard.%' and guard_name = 'web';
		end $$`)
	index := slices.IndexFunc(platform.All, func(m db.Migration) bool { return m.Name == "2026_12_30_000200_report_permissions" })
	if index < 0 {
		t.Fatal("the grant is not among the migrations")
	}
	if err := platform.All[index].Run(client.Context()); err != nil {
		t.Fatal(err)
	}
	if got, want := granted("restricted", "opened"), "opened member: view; opened moderator: view; opened organization-admin: view"; got != want {
		t.Errorf("restricted organizations: %s", got)
	}
	if got := value[int](t, client, `select count(*) from public.role_has_permissions h join public.permissions p on p.id = h.permission_id and p.name like 'Report.%'
		join public.roles r on r.id = h.role_id and r.name = 'analyst'`); got != 0 {
		t.Errorf("a role of their own got %d", got)
	}
}
