package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"

	"app/domain/administration"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/organizations"
	"app/support/php"
	"app/support/settings"
)

// The demo people's password. It is in the documentation, so `demo:seed` never runs in
// production.
const demoPassword = "password"

type demoPerson struct{ name, email, role string }

var demoOrganizations = []struct {
	slug, name string
	people     []demoPerson
}{
	{"acme-manufacturing", "Acme Manufacturing", []demoPerson{
		{"Shared Operations Admin", "shared.operator@example.test", "organization-admin"},
		{"Acme Moderator", "acme.moderator@example.test", "moderator"},
		{"Acme Member", "acme.member@example.test", "member"},
	}},
	{"northstar-utilities", "Northstar Utilities", []demoPerson{
		{"Shared Operations Admin", "shared.operator@example.test", "moderator"},
		{"Northstar Admin", "northstar.admin@example.test", "organization-admin"},
		{"Northstar Member", "northstar.member@example.test", "member"},
	}},
}

// SeedDemo is `demo:seed`: two organizations with people in each built-in role, a super
// administrator and a platform administrator, for a development stack and for browser
// tests. Running it again puts the names, passwords and roles back.
type SeedDemo struct{ studio bool }

func (*SeedDemo) Name() string { return "demo:seed" }
func (*SeedDemo) Description() string {
	return "Create the demo organizations and people of a development stack"
}

func (s *SeedDemo) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&s.studio, "studio", false, "Also create what tooling/test-profile-studio.mjs looks for, in its disposable database")
}

func (s *SeedDemo) Run(ctx context.Context, c *console.Console) error {
	if settings.From(ctx).AppEnv == "production" {
		return refuse(c, "The demo data cannot be created in production.")
	}
	if s.studio {
		database, err := db.SelectOne[string](ctx, "select current_database()::text")
		if err != nil {
			return err
		}
		if !strings.HasSuffix(database, "studio_test") {
			return refuse(c, "The Studio's browser fixtures go only into its disposable database, whose name ends in studio_test.")
		}
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := seedDemoOrganizations(ctx); err != nil {
			return err
		}
		if _, err := demoUser(ctx, "Platform Super Admin", "super-admin@example.test", true); err != nil {
			return err
		}
		if err := seedPlatformAdministrator(ctx); err != nil {
			return err
		}
		if s.studio {
			return seedStudio(ctx)
		}

		return nil
	})
	if err != nil {
		return err
	}
	c.Line("The demo organizations and people are ready.")

	return nil
}

func seedDemoOrganizations(ctx context.Context) error {
	for _, made := range demoOrganizations {
		found, err := db.Select[organizations.Organization](ctx,
			`update public.organizations set name = ?, deleted_at = null where slug = ? returning id, uuid::text as uuid, name, slug, billing_account_id`,
			made.name, made.slug)
		if err != nil {
			return err
		}
		var organization organizations.Organization
		if len(found) > 0 {
			organization = found[0]
		} else if organization, err = createOrganization(ctx, made.slug, made.name); err != nil {
			return err
		}
		if err := administration.EnsureDefaultRoles(ctx, organization); err != nil {
			return err
		}
		for _, person := range made.people {
			id, err := demoUser(ctx, person.name, person.email, false)
			if err != nil {
				return err
			}
			if err := join(ctx, organization.ID, id, person.role); err != nil {
				return err
			}
		}
	}

	return nil
}

// join makes a person a member of an organization with one built-in role and no other.
func join(ctx context.Context, organization, user int64, role string) error {
	if _, err := db.Exec(ctx, `insert into public.organization_user (organization_id, user_id) values (?, ?) on conflict do nothing`,
		organization, user); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `delete from public.model_has_roles where organization_id = ? and model_type = ? and model_id = ?`,
		organization, php.User, user); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select id, ?, ?, organization_id from public.roles where organization_id = ? and name = ? and guard_name = 'web'`,
		php.User, user, organization, role)

	return err
}

// demoUser makes a person, or gives the one with that address their name and password back.
func demoUser(ctx context.Context, name, email string, super bool) (int64, error) {
	existing, err := db.Select[int64](ctx, `select id from public.users where email = ?`, email)
	if err != nil {
		return 0, err
	}
	if len(existing) == 0 {
		return createUser(ctx, name, email, demoPassword, super)
	}
	hashed, err := authentication.HashPassword(ctx, demoPassword)
	if err != nil {
		return 0, err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	_, err = db.Exec(ctx, `update public.users set name = ?, password = ?, is_super_admin = is_super_admin or ?, email_verified_at = ?, updated_at = ?
		where id = ?`, name, hashed, super, now, now, existing[0])

	return existing[0], err
}

// seedPlatformAdministrator makes the built-in platform role, with every platform
// permission, and a person who holds it.
func seedPlatformAdministrator(ctx context.Context) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `insert into public.platform_roles (key, display_name, is_system, created_at, updated_at)
		values ('platform-administrator', 'Platform Administrator', true, ?, ?) on conflict (key) do nothing`, now, now); err != nil {
		return err
	}
	role, err := db.SelectOne[int64](ctx, `select id from public.platform_roles where key = 'platform-administrator'`)
	if err != nil {
		return err
	}
	var held []string
	for _, permission := range authorization.All {
		if permission.Group == "PlatformAdministration" {
			held = append(held, permission.Name)
		}
	}
	if _, err := db.Exec(ctx, `insert into public.platform_role_permission (platform_role_id, permission_id)
		select ?, id from public.permissions where name in (?) on conflict do nothing`, role, db.In(held)); err != nil {
		return err
	}
	person, err := demoUser(ctx, "Platform Administrator", "platform-admin@example.test", false)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `insert into public.platform_role_user (platform_role_id, user_id) values (?, ?) on conflict do nothing`, role, person)

	return err
}

// seedStudio is what the portal's browser tests against a real API expect: two open
// invitations whose tokens they know, and a profile with 500 parameters.
func seedStudio(ctx context.Context) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	for _, invitation := range []struct{ token, slug, email, role string }{
		{"a", "acme-manufacturing", "studio.new@example.test", "organization-admin"},
		{"b", "northstar-utilities", "acme.member@example.test", "member"},
	} {
		hash := sha256.Sum256([]byte(strings.Repeat(invitation.token, 64)))
		if _, err := db.Exec(ctx, `insert into public.organization_invitations
			(uuid, organization_id, email, role_ids, token_hash, invited_by_user_id, expires_at, created_at, updated_at)
			select ?, organizations.id, ?, json_build_array(roles.id), ?, users.id, ?, ?, ?
			from public.organizations join public.roles on roles.organization_id = organizations.id and roles.name = ? and roles.guard_name = 'web',
			public.users where organizations.slug = ? and users.email = 'shared.operator@example.test'`,
			str.UUID(), invitation.email, hex.EncodeToString(hash[:]), now.Add(24*time.Hour), now, now, invitation.role, invitation.slug); err != nil {
			return err
		}
	}
	profile, err := db.SelectOne[int64](ctx, `insert into public.device_profiles (uuid, organization_id, code, name, category, created_at, updated_at)
		select ?, id, 'large-test-profile', 'Large device profile', 'Scale test', ?, ? from public.organizations where slug = 'acme-manufacturing' returning id`,
		str.UUID(), now, now)
	if err != nil {
		return err
	}
	for index := 1; index <= 500; index++ {
		if _, err := db.Exec(ctx, `insert into public.profile_parameters
			(uuid, device_profile_id, key, label, kind, data_type, reports_state, sort_order, created_at, updated_at)
			values (?, ?, ?, ?, 'measurement', 'number', true, ?, ?, ?)`,
			str.UUID(), profile, fmt.Sprintf("sensor.%d", index), fmt.Sprintf("Sensor %04d", index), index, now, now); err != nil {
			return err
		}
	}

	return nil
}
