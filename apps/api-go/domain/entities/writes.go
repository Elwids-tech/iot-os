package entities

import (
	"context"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/integrations"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// The tree's limits (config/entities.php).
const (
	maxPerOrganization = 100000
	maxDepth           = 12
	maxAttributes      = 30
)

// attributeKey is the shape of an attribute's name, as on devices.
var attributeKey = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

// entityRules are EntityController::rules: the fields people give an entity.
func entityRules(fields *php.Object, creating bool) ([][2]string, *web.Response) {
	keys := "_"
	if value, _ := fields.Get("attributes"); value != nil {
		if object, isObject := value.(*php.Object); isObject {
			for _, key := range object.Keys {
				// A key PHP reads as a number is no name.
				if php.IntegerKey(key) || !attributeKey.MatchString(key) {
					return nil, api.Refused("attributes", "Attribute names start with a lowercase letter and use lowercase letters, digits, dots, dashes or underscores.")
				}
			}
			if len(object.Keys) > 0 {
				keys = strings.Join(object.Keys, ",")
			}
		} else if list, isList := value.(php.List); isList && len(list) > 0 {
			return nil, api.Refused("attributes", "Attribute names start with a lowercase letter and use lowercase letters, digits, dots, dashes or underscores.")
		}
	}
	name := "sometimes|string|max:120"
	if creating {
		name = "required|string|max:120"
	}

	return [][2]string{
		{"name", name},
		{"path_name", "sometimes|nullable|string|max:64"},
		{"description", "sometimes|nullable|string|max:2000"},
		{"timezone", "sometimes|nullable|timezone:all"},
		{"address", "sometimes|nullable|string|max:500"},
		{"latitude", "nullable|numeric|between:-90,90|required_with:longitude"},
		{"longitude", "nullable|numeric|between:-180,180|required_with:latitude"},
		{"icon", "sometimes|nullable|string|in:" + strings.Join(Icons, ",")},
		{"color", "sometimes|nullable|string|regex:^#[0-9a-fA-F]{6}$"},
		{"attributes", "sometimes|nullable|array:" + keys + "|max:" + strconv.Itoa(maxAttributes)},
		{"attributes.*", "nullable"},
	}, nil
}

// validated runs the rules, then the closure on each attribute's value.
func validated(fields *php.Object, written [][2]string) *web.Response {
	invalid := rules.Validate(fields, written)
	if value, _ := fields.Get("attributes"); value != nil {
		if object, isObject := value.(*php.Object); isObject {
			for _, key := range object.Keys {
				switch item := object.Values[key].(type) {
				case nil, bool, php.Int, php.Float:
				case string:
					if utf8.RuneCountInString(item) > 500 {
						invalid.Add("attributes."+key, "Attribute values are text up to 500 characters, numbers or true/false.")
					}
				default:
					invalid.Add("attributes."+key, "Attribute values are text up to 500 characters, numbers or true/false.")
				}
			}
		}
	}
	if invalid.Any() {
		return invalid.Response()
	}

	return nil
}

// sent are the validated values, as `$request->validate` returns them: only those sent.
func sent(fields *php.Object, names ...string) map[string]php.Value {
	values := map[string]php.Value{}
	for _, name := range names {
		if value, present := fields.Get(name); present {
			values[name] = value
		}
	}

	return values
}

var entityFields = []string{"type_key", "parent_uuid", "name", "path_name", "description", "timezone", "address", "latitude", "longitude", "icon", "color", "attributes"}

// branch is an entity with its type and parent, as EntityTree::fresh loads it.
type branch struct {
	*Entity
	t      *Type
	parent *Entity
}

func freshEntity(ctx context.Context, id int64) (*branch, error) {
	entity, err := entityWhere(ctx, `e.id = ?`, id)
	if err != nil || entity == nil {
		return nil, err
	}
	b := &branch{Entity: entity}
	if b.t, err = typeWhere(ctx, `id = ?`, entity.TypeID); err != nil {
		return nil, err
	}
	if entity.ParentID != nil {
		if b.parent, err = entityWhere(ctx, `e.id = ?`, *entity.ParentID); err != nil {
			return nil, err
		}
	}

	return b, nil
}

func entitySubject(e *Entity) *audit.Subject {
	return &audit.Subject{Type: entityClass, ID: e.ID, UUID: e.UUID, Name: e.Name}
}

// logEntity is ActivityLog::record for an entity, by the person asking.
func logEntity(ctx context.Context, action string, e *Entity, details map[string]any, changed, old map[string]any) error {
	in := access.In(ctx)
	organization, actor := e.OrganizationID, in.User.ID

	return audit.Record(ctx, audit.Entry{Action: action, Organization: &organization, Actor: &actor, Subject: entitySubject(e), Details: details, Changed: changed, Old: old})
}

// change writes the tree's own history row.
func change(ctx context.Context, e *Entity, kind string, values map[string]any) error {
	columns, marks, args := []string{"organization_id", "entity_id", "kind", "user_id", "changed_at"}, []string{"?", "?", "?", "?", "?"},
		[]any{e.OrganizationID, e.ID, kind, access.In(ctx).User.ID, storedTime(now(ctx))}
	for _, column := range []string{"old_parent_id", "new_parent_id", "old_path_name", "new_path_name", "old_type_id", "new_type_id"} {
		if value, present := values[column]; present {
			columns, marks, args = append(columns, column), append(marks, "?"), append(args, value)
		}
	}
	_, err := db.Exec(ctx, `insert into public.entity_changes (`+strings.Join(columns, ", ")+`) values (`+strings.Join(marks, ", ")+`)`, args...)

	return err
}

func orgType(ctx context.Context, organization int64, key string) (*Type, error) {
	t, err := typeWhere(ctx, `organization_id = ? and key = ?`, organization, key)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, refused("type_key", "Choose one of this organization's entity types.")
	}

	return t, nil
}

func joined(parent *Entity, pathName string) string {
	if parent == nil {
		return pathName
	}

	return parent.Path + "/" + pathName
}

func parentType(ctx context.Context, parent *Entity) (*Type, error) {
	if parent == nil {
		return nil, nil
	}

	return typeWhere(ctx, `id = ?`, parent.TypeID)
}

// checkPlacement is EntityTree::checkPlacement: the type may sit under the parent.
func checkPlacement(ctx context.Context, t *Type, parent *Entity, field string) error {
	above, err := parentType(ctx, parent)
	if err != nil {
		return err
	}
	if t.allowsParent(above) {
		return nil
	}
	allowed := []string{}
	if parents := t.Parents(); len(parents) > 0 {
		args := []any{t.OrganizationID}
		for _, key := range parents {
			args = append(args, key)
		}
		if allowed, err = db.Select[string](ctx, `select name from public.entity_types where organization_id = ? and key in (`+
			strings.TrimSuffix(strings.Repeat("?, ", len(parents)), ", ")+`) order by name`, args...); err != nil {
			return err
		}
	}
	if t.TopLevel {
		allowed = append([]string{"the top level"}, allowed...)
	}
	where := "at the top level"
	if above != nil {
		where = "under " + above.Name
	}
	options := "It has no allowed place yet; change its rules first."
	if len(allowed) > 0 {
		options = "Allowed: " + strings.Join(allowed, ", ") + "."
	}

	return refused(field, t.Name+" cannot sit "+where+". "+options)
}

func checkDepth(depth int64, field string) error {
	if depth >= maxDepth {
		return refused(field, "A branch can be at most "+strconv.Itoa(maxDepth)+" levels deep.")
	}

	return nil
}

// checkSibling is EntityTree::checkSibling: no active sibling, and no point placed at
// the parent, has the path name, whatever its case.
func checkSibling(ctx context.Context, organization int64, parent *int64, pathName string, ignore *int64, field string) error {
	where, args := `organization_id = ? and archived_at is null and lower(path_name) = ?`, []any{organization, asciiLower(pathName)}
	if parent != nil {
		where, args = where+` and parent_id = ?`, append(args, *parent)
	} else {
		where += ` and parent_id is null`
	}
	if ignore != nil {
		where, args = where+` and id <> ?`, append(args, *ignore)
	}
	taken, err := db.Select[string](ctx, `select name from public.entities where `+where+` limit 1`, args...)
	if err != nil {
		return err
	}
	if len(taken) > 0 {
		return refused(field, taken[0]+" already uses the path name "+pathName+" here.")
	}
	if parent == nil {
		return nil
	}
	points, err := integrations.PointsAt(ctx, []int64{*parent})
	if err != nil {
		return err
	}
	for _, point := range points {
		if point.State == "placed" && asciiLower(point.Name) == asciiLower(pathName) {
			device, err := db.SelectOne[string](ctx, `select name from public.devices where id = ?`, point.Device)
			if err != nil {
				return err
			}

			return refused(field, "A point of "+device+" already uses the name "+pathName+" here.")
		}
	}

	return nil
}

// asciiLower is PHP's strtolower: ASCII letters only.
func asciiLower(text string) string {
	lower := []byte(text)
	for i, c := range lower {
		if c >= 'A' && c <= 'Z' {
			lower[i] = c + ('a' - 'A')
		}
	}

	return string(lower)
}

func checkNaming(t *Type, pathName string) error {
	if t.NamingTemplate != nil && !templateMatches(*t.NamingTemplate, pathName) {
		hint := ""
		if t.NamingDescription != nil && *t.NamingDescription != "" {
			hint = *t.NamingDescription + ". "
		}
		example := ""
		if t.NamingExample != nil {
			example = *t.NamingExample
		}
		hint = strings.TrimSpace(hint + "For example " + example + ".")

		return refused("path_name", t.Name+" path names follow "+*t.NamingTemplate+". "+hint)
	}

	return nil
}

func entityName(value php.Value) (string, error) {
	name := strings.TrimSpace(textOfValue(value))
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return "", refused("name", "Names are 1 to 120 characters.")
	}

	return name, nil
}

// textOfValue is `(string) $value`, null as "".
func textOfValue(value php.Value) string {
	if value == nil {
		return ""
	}

	return rules.String(value)
}

func pathNameOf(value php.Value, name string, t *Type) (string, error) {
	pathName := strings.TrimSpace(textOfValue(value))
	if pathName == "" {
		if pathName = SuggestPathName(name); pathName == "" {
			return "", refused("path_name", "Give a path name: none could be made from the name. "+PathNameRule)
		}
	}
	if !validPathName(pathName) {
		return "", refused("path_name", PathNameRule)
	}

	return pathName, checkNaming(t, pathName)
}

// detail is one column EntityTree::details sets, with the value it is written as.
type detail struct {
	column string
	value  php.Value
}

// details is EntityTree::details: description, time zone, location and attributes,
// each only where the type allows it, in the order PHP checks them.
func details(t *Type, values map[string]php.Value, entity *Entity) ([]detail, error) {
	out := []detail{}
	if value, present := values["description"]; present {
		var description php.Value
		if text := strings.TrimSpace(textOfValue(value)); text != "" {
			description = text
		}
		out = append(out, detail{"description", description})
	}
	var zone php.Value
	if entity != nil && entity.Timezone != nil {
		zone = *entity.Timezone
	}
	if value, present := values["timezone"]; present {
		if value != nil && !t.CarriesTimezone {
			return nil, refused("timezone", t.Name+" entities have no time zone.")
		}
		out = append(out, detail{"timezone", value})
		zone = value
	}
	if t.IsSite() && zone == nil {
		return nil, refused("timezone", "Sites need a time zone.")
	}
	for _, field := range []string{"address", "latitude", "longitude"} {
		if value, present := values[field]; present {
			if value != nil && !t.CarriesLocation {
				return nil, refused(field, t.Name+" entities have no location.")
			}
			out = append(out, detail{field, value})
		}
	}
	if value, present := values["icon"]; present {
		out = append(out, detail{"icon", value})
	}
	if value, present := values["color"]; present {
		if value != nil {
			value = strings.ToLower(textOfValue(value))
		}
		out = append(out, detail{"color", value})
	}
	if value, present := values["attributes"]; present {
		if value == nil {
			value = php.List{}
		}
		out = append(out, detail{"custom_attributes", value})
	}

	return out, nil
}

// column is a detail as its column takes it.
func (d detail) argument() any {
	switch {
	case d.value == nil:
		return nil
	case d.column == "custom_attributes":
		return php.EncodeStored(d.value, false)
	default:
		return rules.String(d.value)
	}
}

// placeholder is the bind for a detail's column: decimals and JSON need a cast from text.
func (d detail) placeholder() string {
	switch d.column {
	case "latitude", "longitude":
		return "?::text::numeric"
	case "custom_attributes":
		return "?::text::json"
	}

	return "?"
}

// createEntity is EntityTree::create, in the caller's transaction: the entity's id.
func createEntity(ctx context.Context, organization int64, values map[string]php.Value, log bool) (int64, error) {
	in := access.In(ctx)
	var made int64
	err := func() error {
		if err := lockTree(ctx, organization); err != nil {
			return err
		}
		if _, err := EnsureSite(ctx, organization); err != nil {
			return err
		}
		t, err := orgType(ctx, organization, textOfValue(values["type_key"]))
		if err != nil {
			return err
		}
		var parent *Entity
		if uuid := values["parent_uuid"]; uuid != nil {
			if parent, err = entityWhere(ctx, `e.organization_id = ? and e.uuid = ?`, organization, rules.String(uuid)); err != nil {
				return err
			}
			if parent == nil || parent.ArchivedAt != nil {
				return refused("parent_uuid", "Choose an active entity of this organization.")
			}
		}
		count, err := db.SelectOne[int64](ctx, `select count(*) from public.entities where organization_id = ?`, organization)
		if err != nil {
			return err
		}
		if count >= maxPerOrganization {
			return refused("name", "This organization has reached its limit of 100,000 entities.")
		}
		if err := checkPlacement(ctx, t, parent, "type_key"); err != nil {
			return err
		}
		var depth int64
		var parentID *int64
		if parent != nil {
			depth, parentID = parent.Depth+1, &parent.ID
		}
		if err := checkDepth(depth, "parent_uuid"); err != nil {
			return err
		}
		name, err := entityName(values["name"])
		if err != nil {
			return err
		}
		pathName, err := pathNameOf(values["path_name"], name, t)
		if err != nil {
			return err
		}
		if err := checkSibling(ctx, organization, parentID, pathName, nil, "path_name"); err != nil {
			return err
		}
		chosen, err := details(t, values, nil)
		if err != nil {
			return err
		}
		at := storedTime(now(ctx))
		columns := []string{"organization_id", "entity_type_id", "parent_id", "name", "path_name", "depth", "path", "created_by", "updated_by", "uuid", "created_at", "updated_at"}
		marks := []string{"?", "?", "?", "?", "?", "?", "?", "?", "?", "gen_random_uuid()", "?", "?"}
		args := []any{organization, t.ID, parentID, name, pathName, depth, joined(parent, pathName), in.User.ID, in.User.ID, at, at}
		for _, d := range chosen {
			columns, marks, args = append(columns, d.column), append(marks, d.placeholder()), append(args, d.argument())
		}
		if made, err = db.SelectOne[int64](ctx, `insert into public.entities (`+strings.Join(columns, ", ")+`) values (`+strings.Join(marks, ", ")+`) returning id`, args...); err != nil {
			return err
		}
		var above int64
		if parentID != nil {
			above = *parentID
		}
		if _, err := db.Exec(ctx, `insert into public.entity_closure (ancestor_id, descendant_id, depth) select ancestor_id, ?, depth + 1 from public.entity_closure where descendant_id = ?`,
			made, above); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.entity_closure (ancestor_id, descendant_id, depth) values (?, ?, 0)`, made, made); err != nil {
			return err
		}
		entity, err := entityWhere(ctx, `e.id = ?`, made)
		if err != nil {
			return err
		}
		if err := change(ctx, entity, "created", map[string]any{"new_parent_id": parentID, "new_path_name": pathName, "new_type_id": t.ID}); err != nil {
			return err
		}

		if !log {
			return nil
		}

		return logEntity(ctx, "entity.created", entity, map[string]any{"path": entity.Path, "type": t.Key}, nil, nil)
	}()

	return made, err
}

// Store answers `POST .../entities`: a new entity under a parent, or at the top level.
func Store(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, PermissionManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	written, answer := entityRules(fields, true)
	if answer != nil {
		return answer
	}
	if invalid := validated(fields, append([][2]string{{"type_key", "required|string|max:40"}, {"parent_uuid", "sometimes|nullable|uuid"}}, written...)); invalid != nil {
		return invalid
	}
	values := sent(fields, entityFields...)
	in := access.In(ctx)
	var made int64
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var err error
		made, err = createEntity(ctx, in.OrganizationID, values, true)

		return err
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return entityAnswer(ctx, made, http.StatusCreated)
}

// entityAnswer is EntityResource of the entity as it is now.
func entityAnswer(ctx context.Context, id int64, status int) *web.Response {
	entity, err := entityWhere(ctx, `e.id = ?`, id)
	if err != nil {
		return web.Fail(err)
	}
	view, err := entityView(ctx, entity)
	if err != nil {
		return web.Fail(err)
	}
	answer := runtime.JSON(dataOf(view))
	answer.Status = status

	return answer
}

// described are an entity's fields as the activity log compares them (EntityTree::DESCRIBED,
// the type's key and the attributes), as PHP values: `===` tells keys in another order apart.
func described(b *branch) map[string]php.Value {
	attributes := php.Value(php.List{})
	if b.Attributes != nil {
		attributes, _ = php.Decode([]byte(*b.Attributes))
	}

	return map[string]php.Value{
		"name": b.Name, "path_name": b.PathName, "description": textOf(b.Description), "timezone": textOf(b.Timezone),
		"address": textOf(b.Address), "latitude": floatOf(b.Latitude), "longitude": floatOf(b.Longitude),
		"type": b.t.Key, "icon": textOf(b.Icon), "color": textOf(b.Color), "attributes": attributes,
	}
}

// describedChanges is ActivityChanges::between for two described sets.
func describedChanges(before, after map[string]php.Value) (map[string]any, map[string]any) {
	changed, old := map[string]any{}, map[string]any{}
	for field, value := range after {
		if string(php.Encode(before[field])) != string(php.Encode(value)) {
			changed[field], old[field] = plainOf(value), plainOf(before[field])
		}
	}

	return changed, old
}

func plainOf(value php.Value) any {
	switch value := value.(type) {
	case *php.Object:
		out := map[string]any{}
		for _, key := range value.Keys {
			out[key] = plainOf(value.Values[key])
		}

		return out
	case php.List:
		out := []any{}
		for _, item := range value {
			out = append(out, plainOf(item))
		}

		return out
	case php.Int:
		return int64(value)
	case php.Float:
		return float64(value)
	}

	return value
}

// dirty is Eloquent's isDirty for a detail: whether the value differs from the stored one.
func dirty(d detail, e *Entity) bool {
	switch d.column {
	case "description":
		return !sameText(d.value, e.Description)
	case "timezone":
		return !sameText(d.value, e.Timezone)
	case "address":
		return !sameText(d.value, e.Address)
	case "icon":
		return !sameText(d.value, e.Icon)
	case "color":
		return !sameText(d.value, e.Color)
	case "latitude", "longitude":
		stored := e.Latitude
		if d.column == "longitude" {
			stored = e.Longitude
		}
		if d.value == nil || stored == nil {
			return (d.value == nil) != (stored == nil)
		}
		number, _ := rules.Numeric(d.value)

		return math.Abs(number-*stored) >= 4*2.220446049250313e-16
	case "custom_attributes":
		if e.Attributes == nil {
			return true
		}
		decoded, _ := php.Decode([]byte(*e.Attributes))

		return string(php.Encode(decoded)) != string(php.Encode(d.value))
	}

	return true
}

func sameText(value php.Value, stored *string) bool {
	if value == nil || stored == nil {
		return value == nil && stored == nil
	}

	return rules.String(value) == *stored
}

// rewriteBranch is EntityTree::rewriteBranch: the branch's paths take the new start.
func rewriteBranch(ctx context.Context, e *Entity, newPath, pathName string, depthDelta int64) error {
	if _, err := db.Exec(ctx, `update public.entities set path = ? || substr(path, ?), depth = depth + ? where id in (select descendant_id from public.entity_closure where ancestor_id = ?)`,
		newPath, len(e.Path)+1, depthDelta, e.ID); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.entities set path_name = ?, updated_at = ? where id = ?`, pathName, storedTime(now(ctx)), e.ID)

	return err
}

// refreshSites is DeviceAnchors::refreshBranch: devices anchored in the branch take the
// nearest Site at or above their anchor.
func refreshSites(ctx context.Context, e *Entity) error {
	_, err := db.Exec(ctx, `update public.devices set site_id = case when entity_id is null then null else (
			select c.ancestor_id from public.entity_closure c join public.entities x on x.id = c.ancestor_id join public.entity_types t on t.id = x.entity_type_id
			where c.descendant_id = devices.entity_id and t.key = 'site' order by c.depth limit 1) end
		where entity_id in (select descendant_id from public.entity_closure where ancestor_id = ?)`, e.ID)

	return err
}

// updateEntity is EntityTree::update, in the caller's transaction.
func updateEntity(ctx context.Context, id int64, values map[string]php.Value, log bool) error {
	in := access.In(ctx)
	b0, err := entityWhere(ctx, `e.id = ?`, id)
	if err != nil {
		return err
	}
	if err := lockTree(ctx, b0.OrganizationID); err != nil {
		return err
	}
	b, err := freshEntity(ctx, id)
	if err != nil {
		return err
	}
	if b.ArchivedAt != nil {
		return refused("name", "Restore this entity before changing it.")
	}
	before := described(b)
	t := b.t
	if key, present := values["type_key"]; present {
		if t, err = orgType(ctx, b.OrganizationID, textOfValue(key)); err != nil {
			return err
		}
	}
	retyped := t.ID != b.TypeID
	if retyped {
		if err := checkRetype(ctx, b, t); err != nil {
			return err
		}
	}
	name := b.Name
	if value, present := values["name"]; present {
		if name, err = entityName(value); err != nil {
			return err
		}
	}
	pathName := b.PathName
	if value, present := values["path_name"]; present {
		if pathName, err = pathNameOf(value, name, t); err != nil {
			return err
		}
	}
	renamed := pathName != b.PathName
	if renamed {
		if err := checkSibling(ctx, b.OrganizationID, b.ParentID, pathName, &b.ID, "path_name"); err != nil {
			return err
		}
	} else if retyped {
		if err := checkNaming(t, pathName); err != nil {
			return err
		}
	}
	chosen, err := details(t, values, b.Entity)
	if err != nil {
		return err
	}
	sets, args := []string{}, []any{}
	for _, d := range chosen {
		if dirty(d, b.Entity) {
			sets, args = append(sets, d.column+" = "+d.placeholder()), append(args, d.argument())
		}
	}
	if name != b.Name {
		sets, args = append(sets, "name = ?"), append(args, name)
	}
	if retyped {
		sets, args = append(sets, "entity_type_id = ?"), append(args, t.ID)
	}
	if len(sets) == 0 && !renamed {
		return nil
	}
	// `forceFill(['updated_by' => ...])->save()` writes only what changed.
	if len(sets) > 0 || b.updatedBy(ctx) != in.User.ID {
		sets = append(sets, "updated_by = ?", "updated_at = ?")
		args = append(args, in.User.ID, storedTime(now(ctx)), b.ID)
		if _, err := db.Exec(ctx, `update public.entities set `+strings.Join(sets, ", ")+` where id = ?`, args...); err != nil {
			return err
		}
	}
	if renamed {
		if err := rewriteBranch(ctx, b.Entity, joined(b.parent, pathName), pathName, 0); err != nil {
			return err
		}
		if err := change(ctx, b.Entity, "renamed", map[string]any{"old_path_name": b.PathName, "new_path_name": pathName}); err != nil {
			return err
		}
	}
	if retyped {
		if err := change(ctx, b.Entity, "retyped", map[string]any{"old_type_id": b.TypeID, "new_type_id": t.ID}); err != nil {
			return err
		}
		if err := refreshSites(ctx, b.Entity); err != nil {
			return err
		}
	}
	after, err := freshEntity(ctx, b.ID)
	if err != nil {
		return err
	}
	action := "entity.updated"
	if retyped {
		action = "entity.retyped"
	}
	changed, old := describedChanges(before, described(after))

	if !log {
		return nil
	}

	return logEntity(ctx, action, after.Entity, map[string]any{"path": after.Path}, changed, old)
}

// Update answers `PATCH .../entities/{entity}`: name, path name (renaming the branch's
// paths), type, description, time zone, location and attributes.
func Update(r *web.Request) *web.Response {
	ctx := r.Context()
	bound, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, PermissionManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	written, answer := entityRules(fields, false)
	if answer != nil {
		return answer
	}
	if invalid := validated(fields, append([][2]string{{"type_key", "sometimes|string|max:40"}}, written...)); invalid != nil {
		return invalid
	}
	values := sent(fields, entityFields...)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		return updateEntity(ctx, bound.ID, values, true)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return entityAnswer(ctx, bound.ID, http.StatusOK)
}

func (b *branch) updatedBy(ctx context.Context) int64 {
	by, _ := db.SelectOne[*int64](ctx, `select updated_by from public.entities where id = ?`, b.ID)
	if by == nil {
		return 0
	}

	return *by
}

// checkRetype is EntityTree::checkRetype.
func checkRetype(ctx context.Context, b *branch, t *Type) error {
	if err := checkPlacement(ctx, t, b.parent, "type_key"); err != nil {
		return err
	}
	type child struct {
		Name     string
		TypeName string `db:"type_name"`
		TypeID   int64  `db:"entity_type_id"`
	}
	children, err := db.Select[child](ctx, `select e.name, t.name as type_name, e.entity_type_id from public.entities e join public.entity_types t on t.id = e.entity_type_id
		where e.parent_id = ? and e.archived_at is null order by e.id`, b.ID)
	if err != nil {
		return err
	}
	for _, c := range children {
		childType, err := typeWhere(ctx, `id = ?`, c.TypeID)
		if err != nil {
			return err
		}
		if !childType.allowsParent(t) {
			return refused("type_key", c.Name+" ("+c.TypeName+") cannot sit under "+t.Name+".")
		}
	}
	if !t.CarriesTimezone && b.Timezone != nil {
		return refused("type_key", t.Name+" has no time zone; clear this entity's time zone first.")
	}
	if !t.CarriesLocation && (b.Address != nil || b.Latitude != nil) {
		return refused("type_key", t.Name+" has no location; clear this entity's location first.")
	}

	return nil
}

// archiveEntity is EntityTree::archive, in the caller's transaction.
func archiveEntity(ctx context.Context, id int64, log bool) error {
	in := access.In(ctx)
	b0, err := entityWhere(ctx, `e.id = ?`, id)
	if err != nil {
		return err
	}
	if err := lockTree(ctx, b0.OrganizationID); err != nil {
		return err
	}
	b, err := freshEntity(ctx, id)
	if err != nil || b.ArchivedAt != nil {
		return err
	}
	if held, err := exists(ctx, `select 1 from public.entities where parent_id = ? and archived_at is null`, b.ID); err != nil {
		return err
	} else if held {
		return refused("entity", "Move or archive the entities under this one first.")
	}
	if held, err := exists(ctx, `select 1 from public.entity_placements where entity_id = ? and ended_at is null
		union all select 1 from public.parameter_placements where entity_id = ? and ended_at is null`, b.ID, b.ID); err != nil {
		return err
	} else if held {
		return refused("entity", "Move or unplace the devices here first.")
	}
	at := storedTime(now(ctx))
	if _, err := db.Exec(ctx, `update public.entities set archived_at = ?, archived_by = ?, updated_by = ?, updated_at = ? where id = ?`,
		at, in.User.ID, in.User.ID, at, b.ID); err != nil {
		return err
	}
	if err := change(ctx, b.Entity, "archived", nil); err != nil {
		return err
	}
	if err := integrations.EntityArchived(ctx, b.OrganizationID, b.UUID, b.Name, b.t.IsSite()); err != nil {
		return err
	}
	if err := endMemberships(ctx, b.Entity, at); err != nil {
		return err
	}

	if !log {
		return nil
	}

	return logEntity(ctx, "entity.archived", b.Entity, map[string]any{"path": b.Path}, nil, nil)
}

// Archive answers `POST .../entities/{entity}/archive`: an entity with nothing active
// under or at it leaves the tree and frees its path name.
func Archive(r *web.Request) *web.Response {
	ctx := r.Context()
	bound, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, PermissionManage); refused != nil {
		return refused
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		return archiveEntity(ctx, bound.ID, true)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return entityAnswer(ctx, bound.ID, http.StatusOK)
}

func exists(ctx context.Context, query string, args ...any) (bool, error) {
	found, err := db.Select[int](ctx, `select 1 from (`+query+`) as found limit 1`, args...)

	return len(found) > 0, err
}

// endMemberships is Memberships::archived: the entity's open memberships, as member or
// group, end.
func endMemberships(ctx context.Context, e *Entity, at string) error {
	type membership struct {
		ID       int64
		MemberID int64 `db:"member_id"`
		Group    string
	}
	open, err := db.Select[membership](ctx, `select m.id, m.member_id, g.path as "group" from public.entity_memberships m join public.entities g on g.id = m.group_id
		where m.ended_at is null and (m.member_id = ? or m.group_id = ?) order by m.id for update of m`, e.ID, e.ID)
	if err != nil {
		return err
	}
	for _, m := range open {
		if _, err := db.Exec(ctx, `update public.entity_memberships set ended_at = ?, end_reason = 'archived', ended_by = ? where id = ?`, at, access.In(ctx).User.ID, m.ID); err != nil {
			return err
		}
		member, err := entityWhere(ctx, `e.id = ?`, m.MemberID)
		if err != nil {
			return err
		}
		if err := logEntity(ctx, "entity.membership_ended", member, map[string]any{"member": member.Path, "group": m.Group, "reason": "archived"}, nil, nil); err != nil {
			return err
		}
	}

	return nil
}

// Restore answers `POST .../entities/{entity}/restore`: back into the tree under its
// parent, with a new path name when its old one has been taken.
func Restore(r *web.Request) *web.Response {
	ctx := r.Context()
	bound, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, PermissionManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"path_name", "sometimes|nullable|string|max:64"}}); invalid.Any() {
		return invalid.Response()
	}
	given, _ := fields.Get("path_name")
	in := access.In(ctx)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockTree(ctx, bound.OrganizationID); err != nil {
			return err
		}
		b, err := freshEntity(ctx, bound.ID)
		if err != nil || b.ArchivedAt == nil {
			return err
		}
		if b.parent != nil && b.parent.ArchivedAt != nil {
			return refused("path_name", "Restore "+b.parent.Name+" first.")
		}
		pathName := b.PathName
		if given != nil && textOfValue(given) != "" {
			if pathName, err = pathNameOf(given, b.Name, b.t); err != nil {
				return err
			}
		}
		if err := checkSibling(ctx, b.OrganizationID, b.ParentID, pathName, &b.ID, "path_name"); err != nil {
			return err
		}
		renamed := pathName != b.PathName
		// Renamed while still archived (the unique index leaves archived entities out).
		if renamed {
			if err := rewriteBranch(ctx, b.Entity, joined(b.parent, pathName), pathName, 0); err != nil {
				return err
			}
		}
		if _, err := db.Exec(ctx, `update public.entities set archived_at = null, archived_by = null, updated_by = ?, updated_at = ? where id = ?`,
			in.User.ID, storedTime(now(ctx)), b.ID); err != nil {
			return err
		}
		if err := change(ctx, b.Entity, "restored", nil); err != nil {
			return err
		}
		if renamed {
			if err := change(ctx, b.Entity, "renamed", map[string]any{"old_path_name": b.PathName, "new_path_name": pathName}); err != nil {
				return err
			}
		}
		after, err := entityWhere(ctx, `e.id = ?`, b.ID)
		if err != nil {
			return err
		}

		return logEntity(ctx, "entity.restored", after, map[string]any{"path": after.Path}, nil, nil)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return entityAnswer(ctx, bound.ID, http.StatusOK)
}

// Destroy answers `DELETE .../entities/{entity}`: only an entity that never held
// anything is deleted; any other is to be archived.
func Destroy(r *web.Request) *web.Response {
	ctx := r.Context()
	bound, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, PermissionManage); refused != nil {
		return refused
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockTree(ctx, bound.OrganizationID); err != nil {
			return err
		}
		b, err := freshEntity(ctx, bound.ID)
		if err != nil {
			return err
		}
		held, err := exists(ctx, `select 1 from public.entities where parent_id = ?
			union all select 1 from public.entity_changes where new_parent_id = ? or old_parent_id = ?
			union all select 1 from public.entity_placements where entity_id = ?
			union all select 1 from public.parameter_placements where entity_id = ?
			union all select 1 from public.entity_memberships where member_id = ? or group_id = ?`, b.ID, b.ID, b.ID, b.ID, b.ID, b.ID, b.ID)
		if err != nil {
			return err
		}
		if held {
			return refused("entity", "This entity has held entities or devices, so its history matters: archive it instead.")
		}
		if err := logEntity(ctx, "entity.deleted", b.Entity, map[string]any{"path": b.Path}, nil, nil); err != nil {
			return err
		}
		_, err = db.Exec(ctx, `delete from public.entities where id = ?`, b.ID)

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
