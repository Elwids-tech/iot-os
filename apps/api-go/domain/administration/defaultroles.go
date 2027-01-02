package administration

import (
	"context"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/organizations"
)

// defaultRoles are OrganizationRoleName's cases: the built-in roles every organization
// has, with what each grants inside the ceiling. Organization Admin grants the whole
// ceiling.
var defaultRoles = []struct {
	name, display string
	permissions   []string
}{
	{administratorRole, "Organization Admin", nil},
	{"moderator", "Moderator", []string{"Device.view", "Entity.view", "Dashboard.view", "Dashboard.create", "Report.view", "Report.create", "Workflow.view",
		"Organization.view", "User.view-any", "User.view", "DeviceProfile.view-any", "DeviceProfile.view", "DeviceProfile.validate"}},
	{"member", "Member", []string{"Device.view", "Entity.view", "Dashboard.view", "Report.view", "Workflow.view", "Organization.view",
		"DeviceProfile.view-any", "DeviceProfile.view"}},
}

// EnsureDefaultRoles is OrganizationDefaultRoles::ensure: it creates the built-in roles
// the organization lacks, inside its ceiling; roles it has keep what they grant.
func EnsureDefaultRoles(ctx context.Context, organization organizations.Organization) error {
	ceiling, err := Ceiling(ctx, organization)
	if err != nil {
		return err
	}
	for _, role := range defaultRoles {
		existing, err := db.Select[int64](ctx, `select id from public.roles where organization_id = ? and name = ? and guard_name = 'web' limit 1`,
			organization.ID, role.name)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			continue
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		created, err := db.SelectOne[int64](ctx, `insert into public.roles (name, guard_name, created_at, updated_at, organization_id, display_name, is_default)
			values (?, 'web', ?, ?, ?, ?, true) returning id`, role.name, now, now, organization.ID, role.display)
		if err != nil {
			return err
		}
		var granted []Permission
		for _, permission := range ceiling {
			if role.permissions == nil || slices.Contains(role.permissions, permission.Name) {
				granted = append(granted, permission)
			}
		}
		if err := syncRolePermissions(ctx, created, granted); err != nil {
			return err
		}
	}

	return nil
}

// PlatformStaff is the signed-in person and what they hold when they manage
// organizations for the platform (`can:Platform.manage-organizations`), else the
// refusal to send.
func PlatformStaff(r *web.Request) (*authentication.User, organizations.Member, *web.Response) {
	return platformStaff(r)
}

// Bound is the organization the path names, as the route binds it: a missing one is
// not found before anything else is looked at.
func Bound(r *web.Request) (*organizations.Organization, *web.Response) {
	return bound(r)
}
