// Package authorization reads what a person may do from the tables the PHP
// application's permission package keeps (spec 041, research R12): grants made to the
// person directly or through a role, each within one organization, and the platform
// roles of staff. Nothing here is cached: a grant taken away is gone at the next
// request.
package authorization

import (
	"context"

	"go.laravel.com/db"

	"app/support/php"
)

// The platform permissions, held through a platform role.
const (
	PlatformAccess              = "PlatformAdministration.access"
	PlatformManageOrganizations = "PlatformAdministration.manage-organizations"
	PlatformManageRetention     = "PlatformAdministration.manage-retention"
	PlatformResetTwoStep        = "PlatformAdministration.reset-two-step"
)

// guard is the guard every permission of the application belongs to.
// What a person may do with an organization's devices (the PHP application's
// DevicePermission). A test compares every name here with the seeded `permissions`.
const (
	DeviceView            = "Device.view"
	DeviceManage          = "Device.manage"
	DeviceConnections     = "Device.manage-connections"
	DeviceActivate        = "Device.activate"
	DeviceCommand         = "Device.command"
	DeviceMove            = "Device.move"
	DeviceWriteAccess     = "Adapter.write-access"
	DeviceReleaseOverride = "Device.release-override"
)

// ThresholdManage is setting a parameter's thresholds (spec 048): its own permission, so
// that editing a dashboard never changes who is alerted. Reading them needs Device.view.
const ThresholdManage = "Threshold.manage"

// SignInManage is registering and changing the applications an organization's members sign
// in to with their account here (spec 052).
const SignInManage = "SignInApplication.manage"

// What a person may do with an organization's dashboards (the PHP application's
// DashboardPermission).
const (
	DashboardView   = "Dashboard.view"
	DashboardCreate = "Dashboard.create"
	DashboardManage = "Dashboard.manage"
)

// What a person may do with an organization's management reports (spec 046, FR-035): open
// those shared with them, make their own, and work on everybody's.
const (
	ReportView   = "Report.view"
	ReportCreate = "Report.create"
	ReportManage = "Report.manage"
)

// What a person may do with an organization's automations (the PHP application's
// WorkflowPermission).
const (
	WorkflowView     = "Workflow.view"
	WorkflowManage   = "Workflow.manage"
	WorkflowActivate = "Workflow.activate"
)

const guard = "web"

// Held is the permissions a person holds, by organization id.
type Held map[int64]map[string]bool

// In reports whether the person holds a permission in an organization.
func (h Held) In(organization int64, permission string) bool {
	return h[organization][permission]
}

// HeldBy reads every permission a person holds in every organization: granted
// directly, or through a role assigned in that organization. A role belongs to the
// organization it is assigned in, or to none.
func HeldBy(ctx context.Context, user int64) (Held, error) {
	rows, err := db.Select[struct {
		OrganizationID int64
		Name           string
	}](ctx, `
		select direct.organization_id, permission.name
		  from public.model_has_permissions direct
		  join public.permissions permission on permission.id = direct.permission_id
		 where direct.model_type = ? and direct.model_id = ? and permission.guard_name = ?
		union
		select assignment.organization_id, permission.name
		  from public.model_has_roles assignment
		  join public.roles role on role.id = assignment.role_id
		  join public.role_has_permissions granted on granted.role_id = assignment.role_id
		  join public.permissions permission on permission.id = granted.permission_id
		 where assignment.model_type = ? and assignment.model_id = ? and permission.guard_name = ?
		   and (role.organization_id is null or role.organization_id = assignment.organization_id)`,
		php.User, user, guard, php.User, user, guard)
	if err != nil {
		return nil, err
	}

	held := Held{}
	for _, row := range rows {
		if held[row.OrganizationID] == nil {
			held[row.OrganizationID] = map[string]bool{}
		}
		held[row.OrganizationID][row.Name] = true
	}

	return held, nil
}

// Holders are the members of an organization who hold a permission there, directly or through a role.
func Holders(ctx context.Context, organization int64, permission string) ([]int64, error) {
	return db.Select[int64](ctx, `
		select member.user_id from public.organization_user member
		 where member.organization_id = ? and (
			exists (select 1 from public.model_has_permissions direct join public.permissions permission on permission.id = direct.permission_id
				 where direct.model_type = ? and direct.model_id = member.user_id and direct.organization_id = member.organization_id
				   and permission.name = ? and permission.guard_name = ?)
			or exists (select 1 from public.model_has_roles assignment join public.roles role on role.id = assignment.role_id
				  join public.role_has_permissions granted on granted.role_id = assignment.role_id
				  join public.permissions permission on permission.id = granted.permission_id
				 where assignment.model_type = ? and assignment.model_id = member.user_id and assignment.organization_id = member.organization_id
				   and (role.organization_id is null or role.organization_id = assignment.organization_id)
				   and permission.name = ? and permission.guard_name = ?))
		 order by member.user_id`,
		organization, php.User, permission, guard, php.User, permission, guard)
}

// Platform reads the platform permissions a person holds through their platform
// roles. A super administrator holds all of them without a role; the caller checks.
func Platform(ctx context.Context, user int64) (map[string]bool, error) {
	names, err := db.Select[string](ctx, `
		select permission.name
		  from public.platform_role_user held
		  join public.platform_role_permission granted on granted.platform_role_id = held.platform_role_id
		  join public.permissions permission on permission.id = granted.permission_id
		 where held.user_id = ?`, user)
	if err != nil {
		return nil, err
	}

	permissions := make(map[string]bool, len(names))
	for _, name := range names {
		permissions[name] = true
	}

	return permissions, nil
}
