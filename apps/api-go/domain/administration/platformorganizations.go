package administration

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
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

// PlatformOrganizationResource is OrganizationResource as the platform's directory loads
// it: with its members and devices counted and its billing account.
type PlatformOrganizationResource struct {
	organizations.Resource
	UsersCount     int                `json:"users_count"`
	DevicesCount   int                `json:"devices_count"`
	BillingAccount *BillingAccountRef `json:"billing_account"`
}

// BillingAccountRef names a billing account.
type BillingAccountRef struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// PlatformOrganizations lists every organization by name (`v1.admin.organizations.index`)
// for staff who manage organizations, searched by name or slug.
func PlatformOrganizations(r *web.Request) *web.Response {
	_, member, refused := platformStaff(r)
	if refused != nil {
		return refused
	}
	condition, args := `true`, []any{}
	if search := queryText(r, "search"); search != "" {
		condition, args = `organization.name like ? or organization.slug like ?`, []any{"%" + search + "%", "%" + search + "%"}
	}
	perPage := min(max(perPageOf(r), 1), 100)
	page := api.PageNumber(r)
	total, err := db.SelectOne[int](r, `select count(*) from public.organizations organization
		where organization.deleted_at is null and (`+condition+`)`, args...)
	if err != nil {
		return web.Fail(err)
	}
	list, err := organizations.Select(r, condition, `order by organization.name, organization.id limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := organizations.Resources(r, r.Root(), list, member)
	if err != nil {
		return web.Fail(err)
	}
	ids := make([]int64, len(list))
	for i, organization := range list {
		ids[i] = organization.ID
	}
	counts := map[int64]struct {
		Users, Devices int
		Account        *BillingAccountRef
	}{}
	if len(ids) > 0 {
		rows, err := db.Select[struct {
			ID          int64
			Users       int
			Devices     int
			AccountUUID *string
			AccountName *string
		}](r, `select organization.id,
				(select count(*) from public.organization_user membership join public.users person on person.id = membership.user_id
					where membership.organization_id = organization.id) as users,
				(select count(*) from public.devices device where device.organization_id = organization.id) as devices,
				account.uuid::text as account_uuid, account.name as account_name
			from public.organizations organization left join public.billing_accounts account on account.id = organization.billing_account_id
			where organization.id in (?)`, db.In(ids))
		if err != nil {
			return web.Fail(err)
		}
		for _, row := range rows {
			entry := counts[row.ID]
			entry.Users, entry.Devices = row.Users, row.Devices
			if row.AccountUUID != nil {
				entry.Account = &BillingAccountRef{UUID: *row.AccountUUID, Name: *row.AccountName}
			}
			counts[row.ID] = entry
		}
	}
	listed := make([]PlatformOrganizationResource, len(resources))
	for i, resource := range resources {
		found := counts[list[i].ID]
		listed[i] = PlatformOrganizationResource{Resource: resource, UsersCount: found.Users, DevicesCount: found.Devices, BillingAccount: found.Account}
	}

	return web.JSON(api.Paginate(r, listed, total, page, perPage))
}

// alphaDash is Laravel's alpha_dash: letters, marks and numbers of any script, dashes
// and underscores.
var alphaDash = regexp.MustCompile(`^[\pL\pM\pN_-]+$`)

// NameAndSlug is an organization's `name` (required, text, at most 255) and `slug`
// (required, text, at most 255, alpha_dash, unique among every organization but
// except, deleted ones included), as the platform's organization requests check them.
func NameAndSlug(ctx context.Context, nameValue, slugValue any, except *int64, invalid *api.Invalid) error {
	return nameAndSlug(ctx, nameValue, slugValue, except, true, invalid)
}

// NameAndNullableSlug is the same with the slug optional, as an owner's new organization
// checks them: left out, a free one is made from the name.
func NameAndNullableSlug(ctx context.Context, nameValue, slugValue any, invalid *api.Invalid) error {
	return nameAndSlug(ctx, nameValue, slugValue, nil, false, invalid)
}

func nameAndSlug(ctx context.Context, nameValue, slugValue any, except *int64, slugRequired bool, invalid *api.Invalid) error {
	name, isText := nameValue.(string)
	switch {
	case !authentication.Filled(nameValue):
		invalid.Add("name", "The name field is required.")
	case !isText:
		invalid.Add("name", "The name field must be a string.")
	case utf8.RuneCountInString(name) > 255:
		invalid.Add("name", "The name field must not be greater than 255 characters.")
	}
	slug, isText := slugValue.(string)
	switch {
	case !authentication.Filled(slugValue):
		if slugRequired {
			invalid.Add("slug", "The slug field is required.")
		}
	case !isText:
		invalid.Add("slug", "The slug field must be a string.")
	default:
		if utf8.RuneCountInString(slug) > 255 {
			invalid.Add("slug", "The slug field must not be greater than 255 characters.")
		}
		if !alphaDash.MatchString(slug) {
			invalid.Add("slug", "The slug field must only contain letters, numbers, dashes, and underscores.")
		}
		// Rule::unique counts deleted organizations too.
		taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.organizations where slug = ? and id is distinct from ?)`, slug, except)
		if err != nil {
			return err
		}
		if taken {
			invalid.Add("slug", "The slug has already been taken.")
		}
	}

	return nil
}

// UpdatePlatformOrganization changes an organization's name and slug for the platform
// (`v1.admin.organizations.update`).
func UpdatePlatformOrganization(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user, member, refused := platformStaff(r)
	if refused != nil {
		return refused
	}
	fields := authentication.Fields(r)
	invalid := &api.Invalid{}
	if err := NameAndSlug(r, fields["name"], fields["slug"], &organization.ID, invalid); err != nil {
		return web.Fail(err)
	}
	name, _ := fields["name"].(string)
	slug, _ := fields["slug"].(string)
	if invalid.Any() {
		return invalid.Response()
	}

	if name != organization.Name || slug != organization.Slug {
		changed, old := map[string]any{}, map[string]any{}
		if name != organization.Name {
			changed["name"], old["name"] = name, organization.Name
		}
		if slug != organization.Slug {
			changed["slug"], old["slug"] = slug, organization.Slug
		}
		err := db.Transaction(r, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, `update public.organizations set name = ?, slug = ?, updated_at = ? where id = ?`,
				name, slug, date.Now(ctx).UTC().Truncate(time.Second), organization.ID); err != nil {
				return err
			}

			return audit.Record(ctx, audit.Entry{
				Action: "organization.updated", Organization: &organization.ID, Actor: &user.ID,
				Subject: &audit.Subject{Type: php.Organization, ID: organization.ID, UUID: organization.UUID, Name: name},
				Changed: changed, Old: old,
			})
		})
		if err != nil {
			return web.Fail(err)
		}
	}
	fresh, err := organizations.ByID(r, organization.ID)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := organizations.Resources(r, r.Root(), []organizations.Organization{*fresh}, member)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": resources[0]})
}

// PlatformOrganizationRoles lists an organization's roles by name for the platform
// (`v1.admin.organizations.roles.index`).
func PlatformOrganizationRoles(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	resources, err := platformRoleList(r, ` where role.organization_id = ? order by role.display_name, role.id`, organization.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": resources})
}

// CataloguePermission is a permission of the catalogue as the ceiling page names it.
type CataloguePermission struct {
	Name  string  `json:"name"`
	Group *string `json:"group"`
}

// ceilingAnswer is the ceiling page: which permissions the organization's roles may
// hold, out of the whole catalogue.
func ceilingAnswer(r *web.Request, organization organizations.Organization) *web.Response {
	catalogue, err := Ceiling(r, organizations.Organization{})
	if err != nil {
		return web.Fail(err)
	}
	allowed, err := Ceiling(r, organization)
	if err != nil {
		return web.Fail(err)
	}
	names := make([]string, len(allowed))
	for i, permission := range allowed {
		names[i] = permission.Name
	}
	listed := make([]CataloguePermission, len(catalogue))
	for i, permission := range catalogue {
		listed[i] = CataloguePermission{Name: permission.Name, Group: permission.Group}
	}

	return web.JSON(map[string]any{"data": map[string]any{
		"organization":     InvitationOrganization{UUID: organization.UUID, Name: organization.Name, Slug: organization.Slug},
		"restricted":       organization.PermissionsRestricted,
		"permission_names": names,
		"catalogue":        listed,
	}})
}

// PlatformCeiling is an organization's permission ceiling (`v1.admin.organizations.permissions.show`).
func PlatformCeiling(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}

	return ceilingAnswer(r, *organization)
}

// looselyTrue is PHP's `$value == true`.
func looselyTrue(value any) bool {
	switch value := value.(type) {
	case bool:
		return value
	case float64:
		return value != 0
	case string:
		return value != "" && value != "0"
	case []any:
		return len(value) > 0
	case map[string]any:
		return len(value) > 0
	}

	return false
}

// displayable is how Laravel names another field's value in a message.
func displayable(value any) string {
	switch value := value.(type) {
	case bool:
		if value {
			return "true"
		}

		return "false"
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case string:
		return value
	}

	return fmt.Sprint(value)
}

// phpBoolean is Laravel's boolean rule: true, false, 0, 1, "0" or "1"; and what
// `$request->boolean()` reads of it.
func phpBoolean(value any) (truth, valid bool) {
	switch value := value.(type) {
	case bool:
		return value, true
	case float64:
		return value == 1, value == 0 || value == 1
	case string:
		return value == "1", value == "0" || value == "1"
	}

	return false, false
}

// UpdatePlatformCeiling narrows or opens an organization's permission ceiling
// (`v1.admin.organizations.permissions.update`). Narrowing strips what falls outside it
// from every role, and Organization Admin always holds all of it.
func UpdatePlatformCeiling(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user, _, refused := platformStaff(r)
	if refused != nil {
		return refused
	}
	fields := authentication.Fields(r)
	invalid := &api.Invalid{}
	restrictedValue, restrictedPresent := fields["restricted"]
	restricted, isBoolean := phpBoolean(restrictedValue)
	switch {
	case !authentication.Filled(restrictedValue):
		invalid.Add("restricted", "The restricted field is required.")
	case !isBoolean:
		invalid.Add("restricted", "The restricted field must be true or false.")
	}
	var asked []string
	listed, present := fields["permission_names"]
	required := restrictedPresent && looselyTrue(restrictedValue)
	switch {
	case required && !authentication.Filled(listed):
		invalid.Add("permission_names", "The permission names field is required when restricted is "+displayable(restrictedValue)+".")
	case present:
		var items []any
		var keys []string
		switch list := listed.(type) {
		case []any:
			items = list
			for i := range list {
				keys = append(keys, strconv.Itoa(i))
			}
		case map[string]any:
			keys = sortedKeys(list)
			for _, key := range keys {
				items = append(items, list[key])
			}
		default:
			invalid.Add("permission_names", "The permission names field must be an array.")
		}
		for i := range items {
			items[i] = deepTrimmed(items[i])
		}
		for i, item := range items {
			field := "permission_names." + keys[i]
			text, isText := item.(string)
			if !isText {
				invalid.Add(field, "The "+field+" field must be a string.")
			} else if utf8.RuneCountInString(text) > 255 {
				invalid.Add(field, "The "+field+" field must not be greater than 255 characters.")
			}
			for j, other := range items {
				if j != i && looselyEqual(item, other) {
					invalid.Add(field, "The "+field+" field has a duplicate value.")
					break
				}
			}
			if isText {
				asked = append(asked, text)
			}
		}
	}
	if invalid.Any() {
		return invalid.Response()
	}

	catalogue, err := Ceiling(r, organizations.Organization{})
	if err != nil {
		return web.Fail(err)
	}
	var chosen []Permission
	if restricted {
		asked = slices.Compact(slices.Clone(asked))
		for _, permission := range catalogue {
			if slices.Contains(asked, permission.Name) {
				chosen = append(chosen, permission)
			}
		}
		if len(chosen) != len(asked) {
			return api.Refused("permission_names", "A selected permission is not available to organizations.")
		}
	}

	err = db.Transaction(r, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.organizations where id = ? for update`, organization.ID); err != nil {
			return err
		}
		ceilingOf := func() (map[string]any, error) {
			now, err := db.SelectOne[bool](ctx, `select permissions_restricted from public.organizations where id = ?`, organization.ID)
			if err != nil {
				return nil, err
			}
			names, err := db.Select[string](ctx, `select permission.name from public.organization_permission allowed
				join public.permissions permission on permission.id = allowed.permission_id
				where allowed.organization_id = ? order by permission.name`, organization.ID)
			if names == nil {
				names = []string{}
			}

			return map[string]any{"restricted": now, "permissions": names}, err
		}
		before, err := ceilingOf()
		if err != nil {
			return err
		}
		if before["restricted"] != restricted {
			if _, err := db.Exec(ctx, `update public.organizations set permissions_restricted = ?, updated_at = ? where id = ?`,
				restricted, date.Now(ctx).UTC().Truncate(time.Second), organization.ID); err != nil {
				return err
			}
		}
		ids := make([]int64, len(chosen))
		for i, permission := range chosen {
			ids[i] = permission.ID
		}
		if _, err := db.Exec(ctx, `delete from public.organization_permission where organization_id = ? and not (permission_id = any(?))`, organization.ID, ids); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := db.Exec(ctx, `insert into public.organization_permission (organization_id, permission_id) values (?, ?) on conflict do nothing`, organization.ID, id); err != nil {
				return err
			}
		}
		// Keep every role inside the ceiling and Organization Admin equal to it.
		updated := *organization
		updated.PermissionsRestricted = restricted
		allowed, err := Ceiling(ctx, updated)
		if err != nil {
			return err
		}
		allowedIDs := make([]int64, len(allowed))
		for i, permission := range allowed {
			allowedIDs[i] = permission.ID
		}
		if _, err := db.Exec(ctx, `delete from public.role_has_permissions where role_id in (select id from public.roles where organization_id = ?)
			and not (permission_id = any(?))`, organization.ID, allowedIDs); err != nil {
			return err
		}
		administrators, err := db.Select[int64](ctx, `select id from public.roles where organization_id = ? and name = ? order by id limit 1`, organization.ID, administratorRole)
		if err != nil {
			return err
		}
		if len(administrators) > 0 {
			if err := syncRolePermissions(ctx, administrators[0], allowed); err != nil {
				return err
			}
		}
		after, err := ceilingOf()
		if err != nil {
			return err
		}
		changed, old := map[string]any{}, map[string]any{}
		for _, key := range []string{"restricted", "permissions"} {
			if fmt.Sprint(before[key]) != fmt.Sprint(after[key]) {
				changed[key], old[key] = after[key], before[key]
			}
		}
		if len(changed) == 0 {
			return nil
		}

		return audit.Record(ctx, audit.Entry{
			Action: "organization.permissions_updated", Organization: &organization.ID, Actor: &user.ID,
			Subject: &audit.Subject{Type: php.Organization, ID: organization.ID, UUID: organization.UUID, Name: organization.Name},
			Changed: changed, Old: old,
		})
	})
	if err != nil {
		return web.Fail(err)
	}
	fresh, err := organizations.ByID(r, organization.ID)
	if err != nil {
		return web.Fail(err)
	}

	return ceilingAnswer(r, *fresh)
}
