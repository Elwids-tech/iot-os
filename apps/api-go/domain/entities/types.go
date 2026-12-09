package entities

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// The permissions of the hierarchy (EntityPermission, EntityTypePermission).
const (
	PermissionView       = "Entity.view"
	PermissionManage     = "Entity.manage"
	PermissionTypeManage = "EntityType.manage"
)

// SiteKey is EntityType::SITE: the reserved type whose entities are the sites.
const SiteKey = "site"

// typeClass is the class the activity log names a type by.
const typeClass = `App\Domain\Entities\Models\EntityType`

// typeFields are EntityTypes::FIELDS, the rules people edit.
var typeFields = []string{"name", "top_level", "parent_type_keys", "member_type_keys", "accepts_devices", "carries_timezone", "carries_location", "naming_template", "naming_example", "naming_description"}

// Type is a row of `entity_types`.
type Type struct {
	ID                int64   `db:"id"`
	UUID              string  `db:"uuid"`
	OrganizationID    int64   `db:"organization_id"`
	Key               string  `db:"key"`
	Name              string  `db:"name"`
	TopLevel          bool    `db:"top_level"`
	ParentTypeKeys    string  `db:"parent_type_keys"`
	MemberTypeKeys    string  `db:"member_type_keys"`
	AcceptsDevices    bool    `db:"accepts_devices"`
	CarriesTimezone   bool    `db:"carries_timezone"`
	CarriesLocation   bool    `db:"carries_location"`
	NamingTemplate    *string `db:"naming_template"`
	NamingExample     *string `db:"naming_example"`
	NamingDescription *string `db:"naming_description"`
	PresetKeys        string  `db:"preset_keys"`
}

const typeColumns = `id, uuid::text as uuid, organization_id, key, name, top_level, parent_type_keys::text as parent_type_keys,
	member_type_keys::text as member_type_keys, accepts_devices, carries_timezone, carries_location, naming_template, naming_example,
	naming_description, preset_keys::text as preset_keys`

// keysOf is a stored list of type keys.
func keysOf(stored string) []string {
	keys := []string{}
	_ = json.Unmarshal([]byte(stored), &keys)

	return keys
}

// Parents are the keys of the types this type may sit under.
func (t *Type) Parents() []string { return keysOf(t.ParentTypeKeys) }

// Members are the keys of the types this type may hold as members.
func (t *Type) Members() []string { return keysOf(t.MemberTypeKeys) }

// IsSite is EntityType::isSite.
func (t *Type) IsSite() bool { return t.Key == SiteKey }

// allowsParent is EntityType::allowsParent: nil is the top level.
func (t *Type) allowsParent(parent *Type) bool {
	if parent == nil {
		return t.TopLevel
	}

	return slices.Contains(t.Parents(), parent.Key)
}

func typeWhere(ctx context.Context, where string, args ...any) (*Type, error) {
	found, err := db.Select[Type](ctx, `select `+typeColumns+` from public.entity_types where `+where+` limit 1`, args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// lockTree is EntityTree::lock: structural changes of one organization one at a time.
func lockTree(ctx context.Context, organization int64) error {
	_, err := db.Exec(ctx, `select pg_advisory_xact_lock(hashtext('entity_tree'), ?::int)`, organization)

	return err
}

// now is Laravel's `now()` as a timestamp column keeps it: to the second.
func now(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }

// storedTime writes a time as a `timestamp` column takes it.
func storedTime(at time.Time) string { return at.Format(time.DateTime) }

// freeTypeName is EntityTypes::freeName: the name, or one with the suffix in brackets
// when it is taken, or a numbered one when that is taken too.
func freeTypeName(ctx context.Context, organization int64, name string, suffix ...string) (string, error) {
	taken := func(candidate string) (bool, error) {
		found, err := db.Select[int](ctx, `select 1 from public.entity_types where organization_id = ? and lower(name) = ? limit 1`, organization, strings.ToLower(candidate))

		return len(found) > 0, err
	}
	if used, err := taken(name); err != nil || !used {
		return name, err
	}
	candidate := name
	if len(suffix) > 0 && suffix[0] != "" {
		candidate = name + " (" + suffix[0] + ")"
	}
	for n := 2; ; n++ {
		used, err := taken(candidate)
		if err != nil || !used {
			return candidate, err
		}
		candidate = name + " " + itoa(n)
	}
}

func itoa(n int) string { return string(php.Encode(php.Int(int64(n)))) }

// EnsureSite is EntityTypes::ensureSite: the organization's Site type, made the first
// time anything uses the hierarchy.
func EnsureSite(ctx context.Context, organization int64) (*Type, error) {
	if existing, err := typeWhere(ctx, `organization_id = ? and key = ?`, organization, SiteKey); err != nil || existing != nil {
		return existing, err
	}
	name, err := freeTypeName(ctx, organization, "Site")
	if err != nil {
		return nil, err
	}
	at := storedTime(now(ctx))
	if _, err := db.Exec(ctx, `insert into public.entity_types (uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys,
		accepts_devices, carries_timezone, carries_location, preset_keys, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, true, '[]', '[]', true, true, true, '[]', ?, ?) on conflict (organization_id, key) do nothing`,
		organization, SiteKey, name, at, at); err != nil {
		return nil, err
	}

	return typeWhere(ctx, `organization_id = ? and key = ?`, organization, SiteKey)
}

// typeView is EntityTypeResource.
func typeView(ctx context.Context, t *Type) (*php.Object, error) {
	count, err := db.SelectOne[int64](ctx, `select count(*) from public.entities where entity_type_id = ?`, t.ID)
	if err != nil {
		return nil, err
	}
	view := php.NewObject()
	view.Set("uuid", t.UUID)
	view.Set("key", t.Key)
	view.Set("name", t.Name)
	view.Set("top_level", t.TopLevel)
	view.Set("parent_type_keys", textList(t.Parents()))
	view.Set("member_type_keys", textList(t.Members()))
	view.Set("accepts_devices", t.AcceptsDevices)
	view.Set("carries_timezone", t.CarriesTimezone)
	view.Set("carries_location", t.CarriesLocation)
	if t.NamingTemplate == nil {
		view.Set("naming", nil)
	} else {
		naming := php.NewObject()
		naming.Set("template", *t.NamingTemplate)
		naming.Set("example", textOrNull(t.NamingExample))
		naming.Set("description", textOrNull(t.NamingDescription))
		view.Set("naming", naming)
	}
	view.Set("preset_keys", textList(keysOf(t.PresetKeys)))
	view.Set("entities_count", php.Int(count))

	return view, nil
}

func textList(values []string) php.List {
	list := php.List{}
	for _, value := range values {
		list = append(list, value)
	}

	return list
}

func textOrNull(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

func dataOf(value php.Value) *php.Object {
	out := php.NewObject()
	out.Set("data", value)

	return out
}

// TypeIndex answers `GET /v1/organizations/{organization}/entity-types`: every type of
// the organization, the Site type included, by name.
func TypeIndex(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, PermissionView); refused != nil {
		return refused
	}
	in := access.In(ctx)
	if _, err := EnsureSite(ctx, in.OrganizationID); err != nil {
		return web.Fail(err)
	}
	types, err := db.Select[Type](ctx, `select `+typeColumns+` from public.entity_types where organization_id = ? order by name`, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	list := php.List{}
	for i := range types {
		view, err := typeView(ctx, &types[i])
		if err != nil {
			return web.Fail(err)
		}
		list = append(list, view)
	}

	return runtime.JSON(dataOf(list))
}

// typeRules are EntityTypeController::rules.
func typeRules(creating bool) [][2]string {
	present := "sometimes"
	if creating {
		present = "required"
	}

	return [][2]string{
		{"name", present + "|string|max:80"},
		{"top_level", "sometimes|boolean"},
		{"parent_type_keys", "sometimes|array|max:50"},
		{"parent_type_keys.*", "string|max:40"},
		{"member_type_keys", "sometimes|array|max:50"},
		{"member_type_keys.*", "string|max:40"},
		{"accepts_devices", "sometimes|boolean"},
		{"carries_timezone", "sometimes|boolean"},
		{"carries_location", "sometimes|boolean"},
		{"naming_template", "sometimes|nullable|string|max:120"},
		{"naming_example", "sometimes|nullable|string|max:64"},
		{"naming_description", "sometimes|nullable|string|max:240"},
	}
}

// typeValues are the rules a request sends, as validated() leaves them.
type typeValues map[string]php.Value

func valuesOf(fields *php.Object, names []string) typeValues {
	values := typeValues{}
	for _, name := range names {
		if value, sent := fields.Get(name); sent {
			values[name] = value
		}
	}

	return values
}

// checkedType is what EntityTypes::checked stores.
type checkedType struct {
	name                                                 string
	topLevel, acceptsDevices, carriesTZ, carriesLocation bool
	parents, members                                     []string
	template, example, description                       *string
}

func refused(field, message string) error { return input.Refuse(api.Refused(field, message)) }

// trimmedOrNil is `isset($v) && trim((string) $v) !== ” ? trim((string) $v) : null`.
func trimmedOrNil(value php.Value, present bool) *string {
	if !present || value == nil {
		return nil
	}
	text := strings.TrimSpace(rules.String(value))
	if text == "" {
		return nil
	}

	return &text
}

// checkType is EntityTypes::checked.
func checkType(ctx context.Context, organization int64, self *Type, key string, values typeValues) (*checkedType, error) {
	name := ""
	if value, sent := values["name"]; sent && value != nil {
		name = strings.TrimSpace(rules.String(value))
	}
	if name == "" || utf8.RuneCountInString(name) > 80 {
		return nil, refused("name", "Names are 1 to 80 characters.")
	}
	query, args := `select 1 from public.entity_types where organization_id = ? and lower(name) = ?`, []any{organization, strings.ToLower(name)}
	if self != nil {
		query, args = query+` and id <> ?`, append(args, self.ID)
	}
	taken, err := db.Select[int](ctx, query+` limit 1`, args...)
	if err != nil {
		return nil, err
	}
	if len(taken) > 0 {
		return nil, refused("name", "Another type is already called "+name+".")
	}
	known, err := db.Select[string](ctx, `select key from public.entity_types where organization_id = ?`, organization)
	if err != nil {
		return nil, err
	}
	known = append(known, key)
	checked := &checkedType{name: name}
	for _, field := range []string{"parent_type_keys", "member_type_keys"} {
		keys := []string{}
		if listed, isList := php.ObjectOf(values[field]); isList {
			for _, k := range listed.Keys {
				text := rules.String(listed.Values[k])
				if !slices.Contains(keys, text) {
					keys = append(keys, text)
				}
			}
		}
		unknown := []string{}
		for _, k := range keys {
			if !slices.Contains(known, k) {
				unknown = append(unknown, k)
			}
		}
		if len(unknown) > 0 {
			return nil, refused(field, "Unknown type "+strings.Join(unknown, ", ")+".")
		}
		if field == "parent_type_keys" {
			checked.parents = keys
		} else {
			checked.members = keys
		}
	}
	template := trimmedOrNil(values["naming_template"], true)
	example := trimmedOrNil(values["naming_example"], true)
	description := trimmedOrNil(values["naming_description"], true)
	if template != nil {
		if compileTemplate(*template) == nil {
			return nil, refused("naming_template", NamingHelp)
		}
		if example == nil || !templateMatches(*template, *example) {
			return nil, refused("naming_example", "Give an example that follows "+*template+".")
		}
		if description != nil && utf8.RuneCountInString(*description) > 240 {
			return nil, refused("naming_description", "Descriptions are up to 240 characters.")
		}
	} else {
		example, description = nil, nil
	}
	checked.template, checked.example, checked.description = template, example, description
	truthy := func(field string) bool { value, sent := values[field]; return sent && rules.Truthy(value) }
	checked.topLevel, checked.acceptsDevices = truthy("top_level"), truthy("accepts_devices")
	checked.carriesTZ, checked.carriesLocation = truthy("carries_timezone"), truthy("carries_location")

	return checked, nil
}

// stored is a list of keys as the `array` cast writes it.
func stored(keys []string) string { return php.EncodeStored(textList(keys), false) }

func (c *checkedType) arguments() []any {
	return []any{c.name, c.topLevel, stored(c.parents), stored(c.members), c.acceptsDevices, c.carriesTZ, c.carriesLocation, c.template, c.example, c.description}
}

// fieldsOf is `$type->only(FIELDS)` as the activity log compares them.
func (t *Type) fieldsOf() map[string]any {
	return map[string]any{
		"name": t.Name, "top_level": t.TopLevel, "parent_type_keys": t.Parents(), "member_type_keys": t.Members(), "accepts_devices": t.AcceptsDevices,
		"carries_timezone": t.CarriesTimezone, "carries_location": t.CarriesLocation, "naming_template": t.NamingTemplate,
		"naming_example": t.NamingExample, "naming_description": t.NamingDescription,
	}
}

// valuesFromType is `$type->only(FIELDS)` as values a request could have sent.
func valuesFromType(t *Type) typeValues {
	values := typeValues{"name": t.Name, "top_level": t.TopLevel, "parent_type_keys": textList(t.Parents()), "member_type_keys": textList(t.Members()),
		"accepts_devices": t.AcceptsDevices, "carries_timezone": t.CarriesTimezone, "carries_location": t.CarriesLocation}
	values["naming_template"] = textOrNull(t.NamingTemplate)
	values["naming_example"] = textOrNull(t.NamingExample)
	values["naming_description"] = textOrNull(t.NamingDescription)

	return values
}

func typeSubject(t *Type) *audit.Subject {
	return &audit.Subject{Type: typeClass, ID: t.ID, UUID: t.UUID, Name: t.Name}
}

// changesBetween is ActivityChanges::between for two sets of the same fields.
func changesBetween(before, after map[string]any) (map[string]any, map[string]any) {
	changed, old := map[string]any{}, map[string]any{}
	for field, value := range after {
		was := before[field]
		if !sameValue(was, value) {
			changed[field], old[field] = value, was
		}
	}

	return changed, old
}

// sameValue is PHP's `===` between what was and what is, as JSON tells them apart.
func sameValue(a, b any) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)

	return string(left) == string(right)
}

// TypeStore answers `POST .../entity-types`: a new type with its rules.
func TypeStore(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, PermissionTypeManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, append([][2]string{{"key", "required|string|max:40"}}, typeRules(true)...)); invalid.Any() {
		return invalid.Response()
	}
	in := access.In(ctx)
	keyValue, _ := fields.Get("key")
	key := rules.String(keyValue)
	var made *Type
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockTree(ctx, in.OrganizationID); err != nil {
			return err
		}
		if _, err := EnsureSite(ctx, in.OrganizationID); err != nil {
			return err
		}
		if !typeKeyShape.MatchString(key) {
			return refused("key", "Keys start with a lowercase letter and use lowercase letters, digits and underscores, up to 40 characters.")
		}
		if existing, err := typeWhere(ctx, `organization_id = ? and key = ?`, in.OrganizationID, key); err != nil {
			return err
		} else if existing != nil {
			return refused("key", "The key "+key+" is already used by another type.")
		}
		checked, err := checkType(ctx, in.OrganizationID, nil, key, valuesOf(fields, typeFields))
		if err != nil {
			return err
		}
		at := storedTime(now(ctx))
		id, err := db.SelectOne[int64](ctx, `insert into public.entity_types (name, top_level, parent_type_keys, member_type_keys, accepts_devices, carries_timezone,
			carries_location, naming_template, naming_example, naming_description, organization_id, key, preset_keys, created_by, updated_by, uuid, created_at, updated_at)
			values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '[]', ?, ?, gen_random_uuid(), ?, ?) returning id`,
			append(checked.arguments(), in.OrganizationID, key, in.User.ID, in.User.ID, at, at)...)
		if err != nil {
			return err
		}
		if made, err = typeWhere(ctx, `id = ?`, id); err != nil {
			return err
		}
		organization, actor := in.OrganizationID, in.User.ID

		return audit.Record(ctx, audit.Entry{Action: "entity_type.created", Organization: &organization, Actor: &actor, Subject: typeSubject(made),
			Details: map[string]any{"key": key}})
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}
	view, err := typeView(ctx, made)
	if err != nil {
		return web.Fail(err)
	}
	answer := runtime.JSON(dataOf(view))
	answer.Status = http.StatusCreated

	return answer
}

// boundType is the type the path names: another organization's is not found.
func boundType(r *web.Request) (*Type, *web.Response) {
	in := access.In(r.Context())
	bound := in.BoundAt("type")
	if bound.OrganizationID != in.OrganizationID {
		return nil, api.Message(http.StatusNotFound, "")
	}
	found, err := typeWhere(r.Context(), `id = ?`, bound.ID)
	if err != nil {
		return nil, web.Fail(err)
	}

	return found, nil
}

// TypeUpdate answers `PATCH .../entity-types/{type}`: the type's rules changed. No
// entity changes with them: those that break a rule now are reported as outside it.
func TypeUpdate(r *web.Request) *web.Response {
	ctx := r.Context()
	t, answer := boundType(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, PermissionTypeManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, typeRules(false)); invalid.Any() {
		return invalid.Response()
	}
	in := access.In(ctx)
	sent := valuesOf(fields, typeFields)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockTree(ctx, in.OrganizationID); err != nil {
			return err
		}
		fresh, err := typeWhere(ctx, `id = ?`, t.ID)
		if err != nil {
			return err
		}
		t = fresh
		if t.IsSite() {
			for _, field := range []string{"top_level", "accepts_devices", "carries_timezone", "carries_location"} {
				if value, present := sent[field]; present && !rules.Truthy(value) {
					return refused(field, "The Site type always sits at the top level, accepts devices and carries a time zone and a location, because sites need them.")
				}
			}
		}
		values := valuesFromType(t)
		for field, value := range sent {
			values[field] = value
		}
		checked, err := checkType(ctx, in.OrganizationID, t, t.Key, values)
		if err != nil {
			return err
		}
		before := t.fieldsOf()
		after := map[string]any{
			"name": checked.name, "top_level": checked.topLevel, "parent_type_keys": checked.parents, "member_type_keys": checked.members,
			"accepts_devices": checked.acceptsDevices, "carries_timezone": checked.carriesTZ, "carries_location": checked.carriesLocation,
			"naming_template": checked.template, "naming_example": checked.example, "naming_description": checked.description,
		}
		changed, old := changesBetween(before, after)
		if len(changed) == 0 {
			return nil
		}
		if _, err := db.Exec(ctx, `update public.entity_types set name = ?, top_level = ?, parent_type_keys = ?, member_type_keys = ?, accepts_devices = ?,
			carries_timezone = ?, carries_location = ?, naming_template = ?, naming_example = ?, naming_description = ?, updated_by = ?, updated_at = ? where id = ?`,
			append(checked.arguments(), in.User.ID, storedTime(now(ctx)), t.ID)...); err != nil {
			return err
		}
		if t, err = typeWhere(ctx, `id = ?`, t.ID); err != nil {
			return err
		}
		organization, actor := in.OrganizationID, in.User.ID

		return audit.Record(ctx, audit.Entry{Action: "entity_type.updated", Organization: &organization, Actor: &actor, Subject: typeSubject(t),
			Details: map[string]any{"key": t.Key}, Changed: changed, Old: old})
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}
	view, err := typeView(ctx, t)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(dataOf(view))
}

// TypeDestroy answers `DELETE .../entity-types/{type}`: only a type no entity has and no
// other type's rules name.
func TypeDestroy(r *web.Request) *web.Response {
	ctx := r.Context()
	t, answer := boundType(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, PermissionTypeManage); refused != nil {
		return refused
	}
	in := access.In(ctx)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockTree(ctx, in.OrganizationID); err != nil {
			return err
		}
		if t.IsSite() {
			return refused("type", "The Site type cannot be deleted; existing sites are its entities.")
		}
		used, err := db.Select[int](ctx, `select 1 from public.entities where entity_type_id = ? limit 1`, t.ID)
		if err != nil {
			return err
		}
		if len(used) > 0 {
			return refused("type", t.Name+" is in use. Retype or delete its entities first; renaming it is allowed.")
		}
		others, err := db.Select[Type](ctx, `select `+typeColumns+` from public.entity_types where organization_id = ? and id <> ? order by id`, in.OrganizationID, t.ID)
		if err != nil {
			return err
		}
		naming := []string{}
		for _, other := range others {
			if slices.Contains(other.Parents(), t.Key) || slices.Contains(other.Members(), t.Key) {
				naming = append(naming, other.Name)
			}
		}
		if len(naming) > 0 {
			return refused("type", t.Name+" is named in the rules of "+joinAnd(naming)+". Remove it there first.")
		}
		organization, actor := in.OrganizationID, in.User.ID
		if err := audit.Record(ctx, audit.Entry{Action: "entity_type.deleted", Organization: &organization, Actor: &actor, Subject: typeSubject(t),
			Details: map[string]any{"key": t.Key}}); err != nil {
			return err
		}
		_, err = db.Exec(ctx, `delete from public.entity_types where id = ?`, t.ID)

		return err
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return &web.Response{Status: http.StatusNoContent}
}

// joinAnd is Collection::join(', ', ' and ').
func joinAnd(items []string) string {
	if len(items) <= 1 {
		return strings.Join(items, "")
	}

	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
