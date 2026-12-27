package feature_test

import (
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/database/platform"
	"app/tests"
)

// Threshold.manage goes to every role and person with Device.manage, within their
// organization's ceiling (spec 048, research R9).
func Test_threshold_permission_follows_device_management(t *testing.T) {
	// The recorded data already grants Vik Device.manage directly at Beacon Labs.
	permissionFollows(t, "Threshold.manage", "Device.manage", "2026_12_25_000200_threshold_permission", "acme-manufacturing beacon-labs")
}

// SignInApplication.manage goes to every role and person with Organization.update, within
// their organization's ceiling (spec 052, research R11).
func Test_sign_in_permission_follows_organization_update(t *testing.T) {
	permissionFollows(t, "SignInApplication.manage", "Organization.update", "2026_12_27_000200_sign_in_permission", "acme-manufacturing")
}

// permissionFollows checks a migration that gives a new permission to whoever holds
// another one; people are the organizations where a direct grant follows.
func permissionFollows(t *testing.T, added, held, migration, people string) {
	t.Helper()
	naming := func(query string) string { return strings.NewReplacer("{added}", added, "{held}", held).Replace(query) }
	client := tests.New(t)
	// The migration has run over the recorded organizations' roles.
	if wrong := value[int](t, client, naming(`select count(*) from public.roles r
		where (exists (select 1 from public.role_has_permissions h join public.permissions p on p.id = h.permission_id where h.role_id = r.id and p.name = '{held}' and p.guard_name = 'web'))
		  <> (exists (select 1 from public.role_has_permissions h join public.permissions p on p.id = h.permission_id where h.role_id = r.id and p.name = '{added}' and p.guard_name = 'web'))`)); wrong != 0 {
		t.Errorf("%d roles hold one of %s and %s without the other", wrong, held, added)
	}
	if granted := value[int](t, client, naming(`select count(*) from public.role_has_permissions h join public.permissions p on p.id = h.permission_id where p.name = '{added}'`)); granted == 0 {
		t.Fatalf("no role got %s", added)
	}

	// Run again over an organization whose ceiling holds the older one, one whose
	// ceiling does not, a custom role and a direct grant.
	exec(t, client, naming(`do $$
		declare
			account bigint := (select billing_account_id from public.organizations where slug = 'acme-manufacturing');
			acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
			vik bigint := (select id from public.users where email = 'viewer@example.test');
			managed bigint; watched bigint; role bigint;
			view bigint := (select id from public.permissions where name = 'Device.view' and guard_name = 'web');
			manage bigint := (select id from public.permissions where name = '{held}' and guard_name = 'web');
		begin
			insert into public.organizations (uuid, name, slug, billing_account_id, permissions_restricted, created_at, updated_at)
				values (gen_random_uuid(), 'Managed', 'managed', account, true, now(), now()) returning id into managed;
			insert into public.organizations (uuid, name, slug, billing_account_id, permissions_restricted, created_at, updated_at)
				values (gen_random_uuid(), 'Watched', 'watched', account, true, now(), now()) returning id into watched;
			insert into public.organization_permission (organization_id, permission_id) values (managed, view), (managed, manage), (watched, view);
			insert into public.roles (name, guard_name, organization_id, created_at, updated_at) values ('technician', 'web', managed, now(), now()) returning id into role;
			insert into public.role_has_permissions (permission_id, role_id) values (manage, role), (view, role);
			-- Past its organization's ceiling, which a role should never be.
			insert into public.roles (name, guard_name, organization_id, created_at, updated_at) values ('stray', 'web', watched, now(), now()) returning id into role;
			insert into public.role_has_permissions (permission_id, role_id) values (manage, role);
			insert into public.roles (name, guard_name, organization_id, created_at, updated_at) values ('fitter', 'web', acme, now(), now()) returning id into role;
			insert into public.role_has_permissions (permission_id, role_id) values (manage, role);
			insert into public.roles (name, guard_name, organization_id, created_at, updated_at) values ('reader', 'web', acme, now(), now()) returning id into role;
			insert into public.role_has_permissions (permission_id, role_id) values (view, role);
			insert into public.model_has_permissions (permission_id, model_type, model_id, organization_id) values
				(manage, 'App\Domain\Shared\Models\User', vik, acme), (manage, 'App\Domain\Shared\Models\User', vik, watched);
		end $$`))
	index := slices.IndexFunc(platform.All, func(m db.Migration) bool { return m.Name == migration })
	if index < 0 {
		t.Fatal("the grant is not among the migrations")
	}
	if err := platform.All[index].Run(client.Context()); err != nil {
		t.Fatal(err)
	}

	got := value[string](t, client, naming(`select concat_ws('; ',
		(select 'ceilings ' || string_agg(o.slug, ' ' order by o.slug) from public.organization_permission c
			join public.permissions p on p.id = c.permission_id and p.name = '{added}' and p.guard_name = 'web'
			join public.organizations o on o.id = c.organization_id),
		(select 'roles ' || string_agg(r.name, ' ' order by r.name) from public.role_has_permissions h
			join public.permissions p on p.id = h.permission_id and p.name = '{added}' and p.guard_name = 'web'
			join public.roles r on r.id = h.role_id where r.name in ('technician', 'stray', 'fitter', 'reader')),
		(select 'people ' || string_agg(o.slug, ' ' order by o.slug) from public.model_has_permissions h
			join public.permissions p on p.id = h.permission_id and p.name = '{added}' and p.guard_name = 'web'
			join public.organizations o on o.id = h.organization_id))`))
	if want := "ceilings managed; roles fitter technician; people " + people; got != want {
		t.Errorf("granted: %s; want %s", got, want)
	}
}
