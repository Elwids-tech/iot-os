package administration

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/organizations"
	"app/support/api"
	"app/support/php"
)

// administratorBaseline is OrganizationRoleManager::ADMINISTRATOR_BASELINE_MESSAGE.
const administratorBaseline = "Organization Admin always has every permission available to this organization. Create a custom role for a different permission bundle."

// roleInput is UpsertOrganizationRoleRequest's fields once valid.
type roleInput struct {
	DisplayName string
	Permissions []string
}

// roleInputOf validates the body as UpsertOrganizationRoleRequest does: display_name
// required, string, max:255; permission_names present, array; each a string of at most
// 255 characters.
func roleInputOf(r *web.Request) (roleInput, *api.Invalid) {
	fields := authentication.Fields(r)
	invalid := &api.Invalid{}
	var input roleInput

	value := fields["display_name"]
	name, isText := value.(string)
	switch {
	case !authentication.Filled(value):
		invalid.Add("display_name", "The display name field is required.")
	case !isText:
		invalid.Add("display_name", "The display name field must be a string.")
	case utf8.RuneCountInString(name) > 255:
		invalid.Add("display_name", "The display name field must not be greater than 255 characters.")
	default:
		input.DisplayName = name
	}

	listed, present := fields["permission_names"]
	var items []any
	switch list := listed.(type) {
	case []any:
		items = list
	case map[string]any:
		// A JSON object is a PHP array too; its keys name the fields.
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
	for i, item := range items {
		permissionName(invalid, "permission_names."+strconv.Itoa(i), deepTrimmed(item), &input)
	}
	if input.Permissions == nil {
		input.Permissions = []string{}
	}
	if invalid.Any() {
		return roleInput{}, invalid
	}

	return input, nil
}

func permissionName(invalid *api.Invalid, field string, item any, input *roleInput) {
	text, isText := item.(string)
	switch {
	case !isText:
		invalid.Add(field, "The "+field+" field must be a string.")
	case utf8.RuneCountInString(text) > 255:
		invalid.Add(field, "The "+field+" field must not be greater than 255 characters.")
	default:
		input.Permissions = append(input.Permissions, text)
	}
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	return keys
}

// deepTrimmed is TrimStrings and ConvertEmptyStringsToNull below the top level of the
// body, which they reach as well.
func deepTrimmed(value any) any {
	switch v := value.(type) {
	case string:
		if v = strings.Trim(v, " \t\n\r\x00\x0B"); v == "" {
			return nil
		}

		return v
	case []any:
		trimmed := make([]any, len(v))
		for i, item := range v {
			trimmed[i] = deepTrimmed(item)
		}

		return trimmed
	}

	return value
}

// boundRole is the role the path names, as the route binds it: a role nobody has is
// not found, before the body is looked at.
func boundRole(r *web.Request) (*roleRow, *int64, *web.Response) {
	named := r.PathValue("role")
	id, err := strconv.ParseInt(named, 10, 64)
	if err != nil {
		return nil, nil, web.Fail(err)
	}
	found, err := db.Select[struct {
		ID             int64
		Name           string
		DisplayName    string
		IsDefault      bool
		OrganizationID *int64
	}](r, `select `+roleColumns+`, role.organization_id from public.roles role where role.id = ?`, id)
	if err != nil {
		return nil, nil, web.Fail(err)
	}
	if len(found) == 0 {
		return nil, nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Role+"] "+named))
	}
	row := found[0]

	return &roleRow{ID: row.ID, Name: row.Name, DisplayName: row.DisplayName, IsDefault: row.IsDefault}, row.OrganizationID, nil
}

// StoreRole makes a role of the organization's own (`v1.organizations.roles.store`) of
// permissions the organization allows and the person holds.
func StoreRole(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	input, invalid := roleInputOf(r)
	if invalid != nil {
		return invalid.Response()
	}
	user, actor, refused := roleActor(r, *organization, RoleCreate)
	if refused != nil {
		return refused
	}
	permissions, err := tenantPermissions(r, *organization, input.Permissions)
	if err != nil {
		return answered(err)
	}
	if err := ensurePermissions(r, actor, *organization, permissions); err != nil {
		return answered(err)
	}

	var created int64
	err = db.Transaction(r, func(ctx context.Context) error {
		name, err := roleDisplayName(ctx, organization.ID, input.DisplayName, nil)
		if err != nil {
			return err
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if created, err = db.SelectOne[int64](ctx, `insert into public.roles (name, guard_name, created_at, updated_at, organization_id, display_name, is_default)
			values (?, 'web', ?, ?, ?, ?, false) returning id`, "custom-"+strings.ToLower(ulid(now)), now, now, organization.ID, name); err != nil {
			return err
		}
		if err := syncRolePermissions(ctx, created, permissions); err != nil {
			return err
		}
		names, err := rolePermissionNames(ctx, created)
		if err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{
			Action: "organization.role.created", Organization: &organization.ID, Actor: &user.ID,
			Subject: &audit.Subject{Type: php.Role, ID: created, Name: name}, Details: map[string]any{"permissions": names},
		})
	})
	if err != nil {
		return answered(err)
	}

	response := roleAnswer(r, user, *organization, created)
	if response.Status == http.StatusOK {
		response.Status = http.StatusCreated
	}

	return response
}

// UpdateRole renames a role and replaces what it grants (`v1.organizations.roles.update`).
// Nobody changes a role that grants more than they hold, and Organization Admin always
// grants everything the organization allows.
func UpdateRole(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	role, owner, refused := boundRole(r)
	if refused != nil {
		return refused
	}
	input, invalid := roleInputOf(r)
	if invalid != nil {
		return invalid.Response()
	}
	user, actor, refused := roleActor(r, *organization, RoleUpdate)
	if refused != nil {
		return refused
	}
	if owner == nil || *owner != organization.ID {
		return api.Message(http.StatusNotFound, "")
	}
	if err := ensureManageable(r, actor, *organization, role.ID); err != nil {
		return answered(err)
	}
	if role.Name == administratorRole {
		current, err := rolePermissionNames(r, role.ID)
		if err != nil {
			return web.Fail(err)
		}
		// PHP sorts both by byte, whatever order the database keeps.
		current = slices.Clone(current)
		slices.Sort(current)
		asked := slices.Clone(input.Permissions)
		slices.Sort(asked)
		if !slices.Equal(current, slices.Compact(asked)) {
			return api.Refused("permission_names", administratorBaseline)
		}
	}
	permissions, err := tenantPermissions(r, *organization, input.Permissions)
	if err != nil {
		return answered(err)
	}
	if err := ensurePermissions(r, actor, *organization, permissions); err != nil {
		return answered(err)
	}

	err = db.Transaction(r, func(ctx context.Context) error {
		before, err := rolePermissionNames(ctx, role.ID)
		if err != nil {
			return err
		}
		name, err := roleDisplayName(ctx, organization.ID, input.DisplayName, &role.ID)
		if err != nil {
			return err
		}
		if name != role.DisplayName {
			if _, err := db.Exec(ctx, `update public.roles set display_name = ?, updated_at = ? where id = ?`,
				name, date.Now(ctx).UTC().Truncate(time.Second), role.ID); err != nil {
				return err
			}
		}
		if err := syncRolePermissions(ctx, role.ID, permissions); err != nil {
			return err
		}
		after, err := rolePermissionNames(ctx, role.ID)
		if err != nil {
			return err
		}
		changed, old := map[string]any{}, map[string]any{}
		if name != role.DisplayName {
			changed["display_name"], old["display_name"] = name, role.DisplayName
		}
		if !slices.Equal(before, after) {
			changed["permissions"], old["permissions"] = after, before
		}
		if len(changed) == 0 {
			return nil
		}

		return audit.Record(ctx, audit.Entry{
			Action: "organization.role.updated", Organization: &organization.ID, Actor: &user.ID,
			Subject: &audit.Subject{Type: php.Role, ID: role.ID, Name: name}, Changed: changed, Old: old,
		})
	})
	if err != nil {
		return answered(err)
	}

	return roleAnswer(r, user, *organization, role.ID)
}

// DestroyRole deletes a role of the organization's own (`v1.organizations.roles.destroy`)
// once nobody holds it and no open invitation offers it. The default roles stay.
func DestroyRole(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	role, owner, refused := boundRole(r)
	if refused != nil {
		return refused
	}
	user, actor, refused := roleActor(r, *organization, RoleDelete)
	if refused != nil {
		return refused
	}
	if owner == nil || *owner != organization.ID {
		return api.Message(http.StatusNotFound, "")
	}
	if role.IsDefault {
		return api.Refused("role", "Default organization roles cannot be deleted.")
	}
	if err := ensureManageable(r, actor, *organization, role.ID); err != nil {
		return answered(err)
	}
	// A change to the role, or a dashboard shared with it, holds the role before its audit
	// entry waits for the organization: PostgreSQL then ends one of the two, to be asked again.
	err := db.TransactionWithAttempts(r, 3, func(ctx context.Context) error {
		// As a change to a member's roles does, so nobody is given the role meanwhile.
		if err := lockOrganization(ctx, organization.ID); err != nil {
			return err
		}
		held, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.model_has_roles where role_id = ?)`, role.ID)
		if err != nil {
			return err
		}
		if held {
			return refuse("role", "Remove this role from members before deleting it.")
		}
		offered, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.organization_invitations
			where accepted_at is null and revoked_at is null and (role_ids)::jsonb @> to_jsonb(?::bigint))`, role.ID)
		if err != nil {
			return err
		}
		if offered {
			return refuse("role", "Revoke pending invitations that use this role before deleting it.")
		}
		if _, err := db.Exec(ctx, `delete from public.roles where id = ?`, role.ID); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{
			Action: "organization.role.deleted", Organization: owner, Actor: &user.ID,
			Subject: &audit.Subject{Type: php.Role, ID: role.ID, Name: role.DisplayName}, Details: map[string]any{"name": role.DisplayName},
		})
	})
	if err != nil {
		return answered(err)
	}

	return web.NoContent()
}

// roleActor is the signed-in person, refused unless they hold the permission in the
// organization.
func roleActor(r *web.Request, organization organizations.Organization, permission string) (*authentication.User, organizations.Member, *web.Response) {
	user := authentication.Current(r)
	actor, err := person(r, user)
	if err != nil {
		return nil, actor, web.Fail(err)
	}
	if allowed, err := allows(r, actor, user.ID, organization.ID, permission); err != nil {
		return nil, actor, web.Fail(err)
	} else if !allowed {
		return nil, actor, api.Message(http.StatusForbidden, "")
	}

	return user, actor, nil
}

// roleAnswer is OrganizationRoleResource for the role, with what the person may grant
// once the change is made.
func roleAnswer(r *web.Request, user *authentication.User, organization organizations.Organization, id int64) *web.Response {
	actor, err := person(r, user)
	if err != nil {
		return web.Fail(err)
	}
	may, err := grantable(r, actor, organization)
	if err != nil {
		return web.Fail(err)
	}
	roles, err := db.Select[roleRow](r, `select `+roleColumns+` from public.roles role where role.id = ?`, id)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := roleResources(r, roles, nonNil(may))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": resources[0]})
}

// tenantPermissions is OrganizationRoleManager::tenantPermissions: every permission asked
// for must be within the organization's ceiling.
func tenantPermissions(ctx context.Context, organization organizations.Organization, names []string) ([]Permission, error) {
	var asked []string
	for _, name := range names {
		if !slices.Contains(asked, name) {
			asked = append(asked, name)
		}
	}
	ceiling, err := Ceiling(ctx, organization)
	if err != nil {
		return nil, err
	}
	var permissions []Permission
	for _, permission := range ceiling {
		if slices.Contains(asked, permission.Name) {
			permissions = append(permissions, permission)
		}
	}
	if len(permissions) != len(asked) {
		return nil, refuse("permission_names", "A selected permission is not available to this organization.")
	}

	return permissions, nil
}

// ensurePermissions is OrganizationGrants::ensurePermissions.
func ensurePermissions(ctx context.Context, actor organizations.Member, organization organizations.Organization, permissions []Permission) error {
	may, err := grantable(ctx, actor, organization)
	if err != nil {
		return err
	}
	for _, permission := range permissions {
		if !slices.Contains(may, permission.Name) {
			return refuse("permission_names", "You can only grant permissions that this organization allows and that you hold yourself.")
		}
	}

	return nil
}

// ensureManageable: nobody changes or deletes a role that grants what they could not.
func ensureManageable(ctx context.Context, actor organizations.Member, organization organizations.Organization, role int64) error {
	may, err := grantable(ctx, actor, organization)
	if err != nil {
		return err
	}
	names, err := rolePermissionNames(ctx, role)
	if err != nil {
		return err
	}
	if !covers(may, names) {
		return refuse("role", "This role has permissions you do not hold, so you cannot change it.")
	}

	return nil
}

// roleDisplayName is the name trimmed, refused when another role of the organization
// has it.
func roleDisplayName(ctx context.Context, organization int64, name string, except *int64) (string, error) {
	name = strings.Trim(name, " \t\n\r\x00\x0B")
	taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.roles
		where organization_id = ? and display_name = ? and (?::bigint is null or id <> ?::bigint))`, organization, name, except, except)
	if err != nil {
		return "", err
	}
	if taken {
		return "", refuse("display_name", "A role with this name already exists in the organization.")
	}

	return name, nil
}

// syncRolePermissions makes the role grant exactly these permissions.
func syncRolePermissions(ctx context.Context, role int64, permissions []Permission) error {
	ids := make([]int64, len(permissions))
	for i, permission := range permissions {
		ids[i] = permission.ID
	}
	if _, err := db.Exec(ctx, `delete from public.role_has_permissions where role_id = ? and not (permission_id = any(?))`, role, ids); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := db.Exec(ctx, `insert into public.role_has_permissions (permission_id, role_id) values (?, ?) on conflict do nothing`, id, role); err != nil {
			return err
		}
	}

	return nil
}

// rolePermissionNames is what the role grants by name, in order.
func rolePermissionNames(ctx context.Context, role int64) ([]string, error) {
	names, err := db.Select[string](ctx, `select permission.name from public.role_has_permissions granted
		join public.permissions permission on permission.id = granted.permission_id
		where granted.role_id = ? order by permission.name`, role)
	if names == nil {
		names = []string{}
	}

	return names, err
}

// crockford is the alphabet of a ULID.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// ulid is a ULID for the moment, as Str::ulid makes one: 48 bits of milliseconds and 80
// random bits, in Crockford's base 32.
func ulid(at time.Time) string {
	var bits [16]byte
	binary.BigEndian.PutUint64(bits[:8], uint64(at.UnixMilli())<<16)
	if _, err := rand.Read(bits[6:]); err != nil {
		panic(err)
	}
	high := binary.BigEndian.Uint64(bits[:8])
	low := binary.BigEndian.Uint64(bits[8:])
	out := make([]byte, 26)
	for i := 25; i >= 0; i-- {
		out[i] = crockford[low&31]
		low = low>>5 | high<<59
		high >>= 5
	}

	return string(out)
}
