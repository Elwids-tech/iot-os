package administration

import (
	"context"
	"net/http"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/support/api"
)

// RoleResource is OrganizationRoleResource: a role of an organization's own. The count of
// people holding it, and whether the person may assign or change it, are written only
// where the PHP application works them out.
type RoleResource struct {
	ID              int64            `json:"id"`
	Key             string           `json:"key"`
	DisplayName     string           `json:"display_name"`
	IsDefault       bool             `json:"is_default"`
	IsAdministrator bool             `json:"is_administrator"`
	MembersCount    *int             `json:"members_count,omitempty"`
	Assignable      *bool            `json:"assignable,omitempty"`
	Manageable      *bool            `json:"manageable,omitempty"`
	Permissions     []RolePermission `json:"permissions"`
}

// RolePermission is a permission a role grants.
type RolePermission struct {
	Name  string  `json:"name"`
	Group *string `json:"group"`
}

func (r RoleResource) names() []string {
	names := make([]string, len(r.Permissions))
	for i, permission := range r.Permissions {
		names[i] = permission.Name
	}

	return names
}

// roleRow is a row of `roles`.
type roleRow struct {
	ID           int64
	Name         string
	DisplayName  string
	IsDefault    bool
	MembersCount *int
}

const roleColumns = `role.id, role.name, role.display_name, coalesce(role.is_default, false) as is_default`

// roleResources writes roles with their permissions, by group and name. With what the
// person may grant (not nil), each says whether they may assign it and change it.
func roleResources(ctx context.Context, roles []roleRow, may []string) ([]RoleResource, error) {
	var ids []int64
	for _, role := range roles {
		if !slices.Contains(ids, role.ID) {
			ids = append(ids, role.ID)
		}
	}
	granted := map[int64][]RolePermission{}
	if len(ids) > 0 {
		rows, err := db.Select[struct {
			RoleID int64
			Name   string
			Group  *string
		}](ctx, `select granted.role_id, permission.name, permission."group"
			from public.role_has_permissions granted join public.permissions permission on permission.id = granted.permission_id
			where granted.role_id in (?) order by permission."group", permission.name`, db.In(ids))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			granted[row.RoleID] = append(granted[row.RoleID], RolePermission{Name: row.Name, Group: row.Group})
		}
	}

	resources := make([]RoleResource, len(roles))
	for i, role := range roles {
		permissions := granted[role.ID]
		if permissions == nil {
			permissions = []RolePermission{}
		}
		resource := RoleResource{ID: role.ID, Key: role.Name, DisplayName: role.DisplayName, IsDefault: role.IsDefault,
			IsAdministrator: role.Name == administratorRole, MembersCount: role.MembersCount, Permissions: permissions}
		if may != nil {
			assignable := covers(may, resource.names())
			manageable := assignable && !resource.IsAdministrator
			resource.Assignable, resource.Manageable = &assignable, &manageable
		}
		resources[i] = resource
	}

	return resources, nil
}

// Roles lists an organization's roles (`v1.organizations.roles.index`), the default
// ones first: those who invite people or change their roles choose from it too.
func Roles(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	member, err := person(r, user)
	if err != nil {
		return web.Fail(err)
	}
	allowed := false
	for _, permission := range []string{RoleViewAny, UserCreate, UserUpdate} {
		if allowed, err = allows(r, member, user.ID, organization.ID, permission); err != nil {
			return web.Fail(err)
		} else if allowed {
			break
		}
	}
	if !allowed {
		return api.Message(http.StatusForbidden, "")
	}
	may, err := grantable(r, member, *organization)
	if err != nil {
		return web.Fail(err)
	}
	roles, err := db.Select[roleRow](r, `select `+roleColumns+`,
		(select count(*) from public.model_has_roles assignment where assignment.role_id = role.id) as members_count
		from public.roles role where role.organization_id = ?
		order by role.is_default desc, role.display_name, role.id`, organization.ID)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := roleResources(r, roles, nonNil(may))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": resources})
}

// CeilingPermission is TenantPermissionResource: a permission the organization may grant,
// and whether the person may.
type CeilingPermission struct {
	Name      string  `json:"name"`
	Group     *string `json:"group"`
	Grantable bool    `json:"grantable"`
}

// RolePermissions lists the permissions the organization's roles may hold
// (`v1.organizations.roles.permissions`), each saying whether the person may grant it.
func RolePermissions(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	member, err := person(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if allowed, err := allows(r, member, user.ID, organization.ID, RoleViewAny); err != nil {
		return web.Fail(err)
	} else if !allowed {
		return api.Message(http.StatusForbidden, "")
	}
	ceiling, err := Ceiling(r, *organization)
	if err != nil {
		return web.Fail(err)
	}
	may, err := grantable(r, member, *organization)
	if err != nil {
		return web.Fail(err)
	}
	resources := make([]CeilingPermission, len(ceiling))
	for i, permission := range ceiling {
		resources[i] = CeilingPermission{Name: permission.Name, Group: permission.Group, Grantable: slices.Contains(may, permission.Name)}
	}

	return web.JSON(map[string]any{"data": resources})
}

// nonNil keeps "may grant nothing" apart from "not worked out".
func nonNil(names []string) []string {
	if names == nil {
		return []string{}
	}

	return names
}
