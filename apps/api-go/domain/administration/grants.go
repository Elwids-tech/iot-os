package administration

import (
	"context"
	"slices"

	"go.laravel.com/db"

	"app/domain/authorization"
	"app/domain/organizations"
)

// What a person may do with an organization's members and roles (the PHP application's
// UserPermission and RolePermission).
const (
	UserViewAny = "User.view-any"
	UserCreate  = "User.create"
	UserUpdate  = "User.update"
	UserDelete  = "User.delete"
	RoleViewAny = "Role.view-any"
	RoleCreate  = "Role.create"
	RoleUpdate  = "Role.update"
	// WorkflowManage is WorkflowPermission::MANAGE, which the welcome mail asks about.
	WorkflowManage = "Workflow.manage"
	RoleDelete     = "Role.delete"
)

// administratorRole is the role every organization has that holds exactly its ceiling.
const administratorRole = "organization-admin"

// Permission is a permission an organization role could hold.
type Permission struct {
	ID    int64
	Name  string
	Group *string
}

// platformPermissions are the permissions no organization role may hold.
var platformPermissions = []string{
	authorization.PlatformAccess, authorization.PlatformManageOrganizations,
	authorization.PlatformManageRetention, authorization.PlatformResetTwoStep,
}

// Ceiling is OrganizationPermissionCeiling::permissionsFor: the permissions the
// organization may grant, by group and name. An unrestricted organization may grant the
// whole catalogue: every web permission but the platform's.
func Ceiling(ctx context.Context, organization organizations.Organization) ([]Permission, error) {
	query := `select permission.id, permission.name, permission."group"
		from public.permissions permission
		where permission.guard_name = 'web' and permission.name not in (?)`
	args := []any{db.In(platformPermissions)}
	if organization.PermissionsRestricted {
		query += ` and permission.id in (select allowed.permission_id from public.organization_permission allowed
			where allowed.organization_id = ?)`
		args = append(args, organization.ID)
	}

	return db.Select[Permission](ctx, query+` order by permission."group", permission.name`, args...)
}

// grantable is OrganizationGrants::grantable: what the person may hand out in the
// organization without raising anyone above themselves. Platform staff who manage
// organizations may grant the whole ceiling; anyone else what they hold of it.
func grantable(ctx context.Context, member organizations.Member, organization organizations.Organization) ([]string, error) {
	ceiling, err := Ceiling(ctx, organization)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, permission := range ceiling {
		if member.ManageOrganizations || member.Held.In(organization.ID, permission.Name) {
			names = append(names, permission.Name)
		}
	}

	return names, nil
}

// covers reports whether every name is among those the person may grant.
func covers(grantable []string, names []string) bool {
	for _, name := range names {
		if !slices.Contains(grantable, name) {
			return false
		}
	}

	return true
}
