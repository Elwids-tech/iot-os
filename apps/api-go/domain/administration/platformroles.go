package administration

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/organizations"
	"app/support/api"
	"app/support/php"
)

// platformRoleMessage is what PlatformRolePermissionResource says of the administrator role.
const platformRoleMessage = "Organization Admin always has every permission available to this organization. Change the organization's available permissions instead."

// PlatformRoleResource is PlatformRoleResource: an organization's role in the platform's
// directory, with how many permissions it grants.
type PlatformRoleResource struct {
	ID               int64                   `json:"id"`
	Key              string                  `json:"key"`
	DisplayName      string                  `json:"display_name"`
	IsDefault        bool                    `json:"is_default"`
	PermissionsCount int                     `json:"permissions_count"`
	Organization     *InvitationOrganization `json:"organization"`
}

// PlatformRolePermission is one permission of the organization's ceiling, and whether
// the role grants it.
type PlatformRolePermission struct {
	Name     string  `json:"name"`
	Group    *string `json:"group"`
	Assigned bool    `json:"assigned"`
}

// PlatformRolePermissionResource is PlatformRolePermissionResource: a role with every
// permission its organization allows.
type PlatformRolePermissionResource struct {
	ID                      int64                    `json:"id"`
	Key                     string                   `json:"key"`
	DisplayName             string                   `json:"display_name"`
	IsDefault               bool                     `json:"is_default"`
	PermissionsEditable     bool                     `json:"permissions_editable"`
	PermissionUpdateMessage *string                  `json:"permission_update_message"`
	Organization            InvitationOrganization   `json:"organization"`
	Permissions             []PlatformRolePermission `json:"permissions"`
}

// PlatformRoles lists every organization's roles by name (`v1.admin.roles.index`), for
// staff who manage organizations: searched by name or key, filtered by organization.
func PlatformRoles(r *web.Request) *web.Response {
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	where, args := []string{`role.organization_id is not null`}, []any{}
	if search := queryText(r, "search"); search != "" {
		where, args = append(where, `(role.display_name like ? or role.name like ?)`), append(args, "%"+search+"%", "%"+search+"%")
	}
	if organization := queryText(r, "organization"); organization != "" {
		// An organization named by anything but a UUID matches no role.
		if api.IsUUID(organization) {
			where, args = append(where, `exists (select 1 from public.organizations owner
				where owner.id = role.organization_id and owner.uuid = ?::uuid and owner.deleted_at is null)`), append(args, organization)
		} else {
			where = append(where, `false`)
		}
	}
	clause := ` where ` + strings.Join(where, ` and `)
	perPage := min(max(perPageOf(r), 1), 100)
	page := api.PageNumber(r)
	total, err := db.SelectOne[int](r, `select count(*) from public.roles role`+clause, args...)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := platformRoleList(r, clause+` order by role.display_name, role.id limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(api.Paginate(r, resources, total, page, perPage))
}

// platformRoleList reads roles as the platform's directory writes them; rest is the
// query's condition, order and window.
func platformRoleList(ctx context.Context, rest string, args ...any) ([]PlatformRoleResource, error) {
	rows, err := db.Select[struct {
		ID               int64
		Name             string
		DisplayName      string
		IsDefault        bool
		PermissionsCount int
		UUID             *string
		OrganizationName *string
		Slug             *string
	}](ctx, `select role.id, role.name, role.display_name, coalesce(role.is_default, false) as is_default,
			(select count(*) from public.role_has_permissions granted where granted.role_id = role.id) as permissions_count,
			owner.uuid::text as uuid, owner.name as organization_name, owner.slug
		from public.roles role left join public.organizations owner on owner.id = role.organization_id and owner.deleted_at is null`+rest, args...)
	if err != nil {
		return nil, err
	}
	resources := make([]PlatformRoleResource, len(rows))
	for i, row := range rows {
		resources[i] = PlatformRoleResource{ID: row.ID, Key: row.Name, DisplayName: row.DisplayName, IsDefault: row.IsDefault, PermissionsCount: row.PermissionsCount}
		if row.UUID != nil {
			resources[i].Organization = &InvitationOrganization{UUID: *row.UUID, Name: *row.OrganizationName, Slug: *row.Slug}
		}
	}

	return resources, nil
}

// platformRole is the role the path names once the platform may see it: bound, then
// authorized, then only a role of an organization.
func platformRole(r *web.Request) (*roleRow, *organizations.Organization, *web.Response) {
	role, owner, refused := boundRole(r)
	if refused != nil {
		return nil, nil, refused
	}
	if _, _, refused := platformStaff(r); refused != nil {
		return nil, nil, refused
	}
	organization, refused := organizationOfRole(r, owner)
	if refused != nil {
		return nil, nil, refused
	}

	return role, organization, nil
}

// organizationOfRole is the organization a role belongs to; a role of none is not found.
func organizationOfRole(r *web.Request, owner *int64) (*organizations.Organization, *web.Response) {
	var organization *organizations.Organization
	if owner != nil {
		found, err := organizations.ByID(r, *owner)
		if err != nil {
			return nil, web.Fail(err)
		}
		organization = found
	}
	if organization == nil {
		return nil, api.Message(http.StatusNotFound, "No query results for model ["+php.Role+"].")
	}

	return organization, nil
}

// platformRoleAnswer writes the role with its organization's ceiling.
func platformRoleAnswer(r *web.Request, role roleRow, organization organizations.Organization) *web.Response {
	ceiling, err := Ceiling(r, organization)
	if err != nil {
		return web.Fail(err)
	}
	granted, err := rolePermissionNames(r, role.ID)
	if err != nil {
		return web.Fail(err)
	}
	resource := PlatformRolePermissionResource{ID: role.ID, Key: role.Name, DisplayName: role.DisplayName, IsDefault: role.IsDefault,
		PermissionsEditable: role.Name != administratorRole,
		Organization:        InvitationOrganization{UUID: organization.UUID, Name: organization.Name, Slug: organization.Slug},
		Permissions:         make([]PlatformRolePermission, len(ceiling))}
	if !resource.PermissionsEditable {
		message := platformRoleMessage
		resource.PermissionUpdateMessage = &message
	}
	for i, permission := range ceiling {
		resource.Permissions[i] = PlatformRolePermission{Name: permission.Name, Group: permission.Group, Assigned: slices.Contains(granted, permission.Name)}
	}

	return web.JSON(map[string]any{"data": resource})
}

// PlatformRole is one organization role with every permission its organization allows
// (`v1.admin.roles.show`).
func PlatformRole(r *web.Request) *web.Response {
	role, organization, refused := platformRole(r)
	if refused != nil {
		return refused
	}

	return platformRoleAnswer(r, *role, *organization)
}

// UpdatePlatformRole sets what an organization role grants, for the platform
// (`v1.admin.roles.permissions.update`): anything within the organization's ceiling;
// the administrator role keeps all of it.
func UpdatePlatformRole(r *web.Request) *web.Response {
	role, owner, refused := boundRole(r)
	if refused != nil {
		return refused
	}
	// The route's `can:` runs before the request is validated.
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	asked, invalid := permissionNamesOf(r)
	if invalid != nil {
		return invalid.Response()
	}
	organization, refused := organizationOfRole(r, owner)
	if refused != nil {
		return refused
	}
	if role.Name == administratorRole {
		current, err := rolePermissionNames(r, role.ID)
		if err != nil {
			return web.Fail(err)
		}
		// PHP sorts both by byte, whatever order the database keeps.
		current = slices.Clone(current)
		slices.Sort(current)
		sorted := slices.Clone(asked)
		slices.Sort(sorted)
		if !slices.Equal(current, slices.Compact(sorted)) {
			return api.Refused("permission_names", administratorBaseline)
		}
	}
	user := authentication.Current(r)
	err := db.Transaction(r, func(ctx context.Context) error {
		before, err := rolePermissionNames(ctx, role.ID)
		if err != nil {
			return err
		}
		permissions, err := tenantPermissions(ctx, *organization, asked)
		if err != nil {
			return err
		}
		if err := syncRolePermissions(ctx, role.ID, permissions); err != nil {
			return err
		}
		after, err := rolePermissionNames(ctx, role.ID)
		if err != nil || slices.Equal(before, after) {
			return err
		}
		return audit.Record(ctx, audit.Entry{
			Action: "organization.role.updated", Organization: &organization.ID, Actor: &user.ID,
			Subject: &audit.Subject{Type: php.Role, ID: role.ID, Name: role.DisplayName},
			Changed: map[string]any{"permissions": after}, Old: map[string]any{"permissions": before},
		})
	})
	if err != nil {
		return answered(err)
	}

	return platformRoleAnswer(r, *role, *organization)
}

// permissionNamesOf validates `permission_names` as SyncPlatformRolePermissionsRequest
// does: present, an array, each a string of at most 255 characters.
func permissionNamesOf(r *web.Request) ([]string, *api.Invalid) {
	fields := authentication.Fields(r)
	invalid := &api.Invalid{}
	var input roleInput
	listed, present := fields["permission_names"]
	switch list := listed.(type) {
	case []any:
		for i, item := range list {
			permissionName(invalid, "permission_names."+strconv.Itoa(i), deepTrimmed(item), &input)
		}
	case map[string]any:
		for _, key := range sortedKeys(list) {
			permissionName(invalid, "permission_names."+key, deepTrimmed(list[key]), &input)
		}
	default:
		if !present {
			invalid.Add("permission_names", "The permission names field must be present.")
		} else {
			invalid.Add("permission_names", "The permission names field must be an array.")
		}
	}
	if invalid.Any() {
		return nil, invalid
	}
	if input.Permissions == nil {
		input.Permissions = []string{}
	}

	return input.Permissions, nil
}
