package devices

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/support/php"
)

// Where devices are (spec 009, FR-009), as the PHP application's Placements and
// DeviceAnchors keep it: a device has at most one current placement, at an active
// entity of its own organization whose type accepts devices. Moving it ends the
// current placement and starts the next; nothing is deleted.

// Why a placement ended (EntityPlacement's constants).
const (
	placementMoved          = "moved"
	placementUnplaced       = "unplaced"
	placementDeviceArchived = "device_archived"
)

// deviceEntityManage is EntityPermission::MANAGE: placing a device anywhere but a site
// needs it besides Device.manage (spec 009 FR-018).
const deviceEntityManage = "Entity.manage"

// pathNamePattern and pathNameRule are PathNames::PATTERN and PathNames::RULE.
var pathNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

const pathNameRule = "Path names are 1 to 64 letters, digits, dots, dashes or underscores, without spaces."

// placementRefusal is a hierarchy rule that refused a placement (HierarchyRuleBroken):
// a 422 naming the field.
type placementRefusal struct{ field, message string }

func (p *placementRefusal) Error() string { return p.message }

// lockEntityTree is EntityTree::lock: one change to an organization's tree at a time.
func lockEntityTree(ctx context.Context, organization int64) error {
	_, err := db.Exec(ctx, `select pg_advisory_xact_lock(hashtext('entity_tree'), ?::integer)`, organization)

	return err
}

// placementDevice is what placing reads of a device.
type placementDevice struct {
	ID             int64
	OrganizationID int64
	Lifecycle      string
}

// placeDevice is Placements::place without leaf names and without its own log entry
// (a device edit records one `device.updated`).
func placeDevice(ctx context.Context, device placementDevice, entity int64, actor *int64, now time.Time) error {
	_, err := placeDeviceAt(ctx, device, entity, actor, nil, now)

	return err
}

// placed is what placing did: the placement now current, and whether it is new, with
// the path of the place the device left.
type placed struct {
	ID       int64
	Created  bool
	FromPath *string
}

// placeDeviceAt is Placements::place without its own log entry: the device placed at
// the entity under the leaf names given (parameter UUID => name, nil for none). Placed
// there already under the same names, nothing changes.
func placeDeviceAt(ctx context.Context, device placementDevice, entity int64, actor *int64, leaves *php.Object, now time.Time) (*placed, error) {
	if err := lockEntityTree(ctx, device.OrganizationID); err != nil {
		return nil, err
	}
	found, err := db.Select[struct {
		ID             int64
		OrganizationID int64
		Name           string
		Archived       bool
		AcceptsDevices bool
		TypeName       string
	}](ctx, `select e.id, e.organization_id, e.name, e.archived_at is not null as archived, t.accepts_devices, t.name as type_name
		from public.entities e join public.entity_types t on t.id = e.entity_type_id where e.id = ?`, entity)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, &placementRefusal{"entity_uuid", "Choose a place in this device's organization."}
	}
	place := found[0]
	switch {
	case place.OrganizationID != device.OrganizationID:
		return nil, &placementRefusal{"entity_uuid", "Choose a place in this device's organization."}
	case place.Archived:
		return nil, &placementRefusal{"entity_uuid", place.Name + " is archived."}
	case !place.AcceptsDevices:
		return nil, &placementRefusal{"entity_uuid", "Devices cannot be placed on a " + place.TypeName + "."}
	case device.Lifecycle == "archived":
		return nil, &placementRefusal{"entity_uuid", "Archived devices are read-only."}
	}
	current, err := currentPlacement(ctx, device.ID)
	if err != nil {
		return nil, err
	}
	if current != nil && current.EntityID == entity && current.sameLeafNames(leaves) {
		return &placed{ID: current.ID}, nil
	}
	if err := checkDeviceLeaves(ctx, device.ID, entity, leaves); err != nil {
		return nil, err
	}
	result := &placed{Created: true}
	if current != nil {
		if err := endPlacement(ctx, current.ID, placementMoved, actor, now); err != nil {
			return nil, err
		}
		from, err := db.SelectOne[string](ctx, `select path from public.entities where id = ?`, current.EntityID)
		if err != nil {
			return nil, err
		}
		result.FromPath = &from
	}
	if result.ID, err = startPlacement(ctx, device.OrganizationID, device.ID, entity, actor, leaves, now); err != nil {
		return nil, err
	}

	return result, refreshDeviceAnchors(ctx, device.ID)
}

// startPlacement starts a device's placement at an entity. The caller holds the tree's
// lock, has checked the rules, and refreshes the device's anchor.
func startPlacement(ctx context.Context, organization, device, entity int64, actor *int64, leaves *php.Object, now time.Time) (int64, error) {
	var names *string
	if leaves != nil && len(leaves.Keys) > 0 {
		text := string(php.Encode(leaves))
		names = &text
	}

	return db.SelectOne[int64](ctx, `insert into public.entity_placements (uuid, organization_id, device_id, entity_id, leaf_names, started_at, started_by)
		values (gen_random_uuid(), ?, ?, ?, ?::json, ?, ?) returning id`, organization, device, entity, names, now.UTC().Truncate(time.Second), actor)
}

// endPlacement ends one placement, and says why.
func endPlacement(ctx context.Context, placement int64, reason string, actor *int64, now time.Time) error {
	_, err := db.Exec(ctx, `update public.entity_placements set ended_at = ?, end_reason = ?, ended_by = ? where id = ?`,
		now.UTC().Truncate(time.Second), reason, actor, placement)

	return err
}

// endDevicePlacement is Placements::end without its own log entry: the device is no
// longer anywhere in the tree.
func endDevicePlacement(ctx context.Context, device placementDevice, actor *int64, reason string, now time.Time) error {
	if err := lockEntityTree(ctx, device.OrganizationID); err != nil {
		return err
	}
	current, err := currentPlacement(ctx, device.ID)
	if err != nil || current == nil {
		return err
	}
	if err := endPlacement(ctx, current.ID, reason, actor, now); err != nil {
		return err
	}

	return refreshDeviceAnchors(ctx, device.ID)
}

// archivedDevicePlacement is Placements::archived: an archived device's placement ends,
// it keeps the place as its anchor, and its parameters placed apart end too.
func archivedDevicePlacement(ctx context.Context, device placementDevice, actor *int64, now time.Time) error {
	if err := endDevicePlacement(ctx, device, actor, placementDeviceArchived, now); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.parameter_placements set ended_at = ?, end_reason = ?, ended_by = ? where device_id = ? and ended_at is null`,
		now.UTC().Truncate(time.Second), placementDeviceArchived, actor, device.ID)

	return err
}

type currentPlacementRow struct {
	ID        int64
	EntityID  int64
	LeafNames *string
}

// sameLeafNames is PHP's `($current->leaf_names ?? []) === $leafNames`: the same names
// for the same parameters, in the same order.
func (p currentPlacementRow) sameLeafNames(leaves *php.Object) bool {
	var stored php.Value
	if p.LeafNames != nil {
		stored, _ = php.Decode([]byte(*p.LeafNames))
	}
	var keys []string
	values := map[string]php.Value{}
	switch stored := stored.(type) {
	case *php.Object:
		keys, values = stored.Keys, stored.Values
	case php.List:
		for i, v := range stored {
			key := strconv.Itoa(i)
			keys = append(keys, key)
			values[key] = v
		}
	}
	given := 0
	if leaves != nil {
		given = len(leaves.Keys)
	}
	if len(keys) != given {
		return false
	}
	for i, key := range keys {
		if leaves.Keys[i] != key || !identical(values[key], leaves.Values[key]) {
			return false
		}
	}

	return true
}

func currentPlacement(ctx context.Context, device int64) (*currentPlacementRow, error) {
	found, err := db.Select[currentPlacementRow](ctx, `select id, entity_id, leaf_names::text as leaf_names from public.entity_placements
		where device_id = ? and ended_at is null order by id limit 1 for update`, device)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// refreshDeviceAnchors is DeviceAnchors::refreshDevices: the anchor from the placements
// (the last one once archived), then the nearest site at or above it.
func refreshDeviceAnchors(ctx context.Context, devices ...int64) error {
	if _, err := db.Exec(ctx, `update public.devices set entity_id = case when lifecycle = 'archived'
		then (select p.entity_id from public.entity_placements p where p.device_id = devices.id order by p.ended_at is null desc, p.ended_at desc, p.id desc limit 1)
		else (select p.entity_id from public.entity_placements p where p.device_id = devices.id and p.ended_at is null) end
		where id in (?)`, many(devices)); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.devices set site_id = case when entity_id is null then null else (
		select c.ancestor_id from public.entity_closure c join public.entities e on e.id = c.ancestor_id join public.entity_types t on t.id = e.entity_type_id
		 where c.descendant_id = devices.entity_id and t.key = 'site' order by c.depth limit 1) end
		where id in (?)`, many(devices))

	return err
}

// deviceParameterKeys is DeviceParameters::of: a device's parameters, UUID and key in
// its profile's order, from the applied configuration, else the last confirmed one.
func deviceParameterKeys(ctx context.Context, device int64) ([][2]string, error) {
	definitions, err := db.Select[*string](ctx, `select c.definition::text from public.devices d
		join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid)
		where d.id = ? limit 1`, device)
	if err != nil || len(definitions) == 0 || definitions[0] == nil {
		return nil, err
	}

	return parameterKeysOf(*definitions[0]), nil
}

// parameterKeysOf reads the parameters of a configuration's definition.
func parameterKeysOf(definition string) [][2]string {
	decoded, _ := php.Decode([]byte(definition))
	profile := lookupPath(decoded, "profile_canonical_json")
	if text, isText := profile.(string); isText {
		profile, _ = php.Decode([]byte(text))
	}
	var parameters php.List
	switch listed := lookupPath(profile, "parameters").(type) {
	case php.List:
		parameters = listed
	case *php.Object:
		for _, key := range listed.Keys {
			parameters = append(parameters, listed.Values[key])
		}
	}
	var keys [][2]string
	seen := map[string]int{}
	for _, parameter := range parameters {
		uuid, key := lookupPath(parameter, "uuid"), lookupPath(parameter, "key")
		if uuid == nil || key == nil {
			continue
		}
		pair := [2]string{phpStringOf(uuid), phpStringOf(key)}
		if at, again := seen[pair[0]]; again {
			keys[at] = pair

			continue
		}
		seen[pair[0]] = len(keys)
		keys = append(keys, pair)
	}

	return keys
}

// phpStringOf is PHP's (string) of a decoded scalar.
func phpStringOf(value php.Value) string {
	switch value := value.(type) {
	case string:
		return value
	case bool:
		if value {
			return "1"
		}

		return ""
	case php.Int, php.Float:
		return strings.TrimSpace(string(php.Encode(value)))
	}
	encoded, _ := json.Marshal(value)

	return string(encoded)
}

// checkDeviceLeaves is Placements::checkLeaves: the names the device's parameters would
// take at the entity (their leaf names, else their keys) must follow the path-name rules
// and be free there. Its own placement is left out.
func checkDeviceLeaves(ctx context.Context, device, entity int64, leaves *php.Object) error {
	parameters, err := deviceParameterKeys(ctx, device)
	if err != nil {
		return err
	}
	if leaves != nil {
		for _, uuid := range leaves.Keys {
			known := false
			for _, parameter := range parameters {
				known = known || parameter[0] == uuid
			}
			if !known {
				return &placementRefusal{"leaf_names", "This device has no parameter " + uuid + "."}
			}
		}
	}
	if len(parameters) == 0 {
		return nil
	}
	elsewhere, err := db.Select[string](ctx, `select parameter_uuid::text from public.parameter_placements where device_id = ? and ended_at is null`, device)
	if err != nil {
		return err
	}
	taken, err := devicePointNamesAt(ctx, entity, device)
	if err != nil {
		return err
	}
	mine := map[string]bool{}
	var clashes []string
	for _, parameter := range parameters {
		placedApart := false
		for _, uuid := range elsewhere {
			if uuid == parameter[0] {
				placedApart = true
			}
		}
		if placedApart {
			continue
		}
		name := parameter[1]
		if leaves != nil {
			if leaf, named := leaves.Get(parameter[0]); named {
				name = phpStringOf(leaf)
			}
		}
		if !pathNamePattern.MatchString(name) {
			return &placementRefusal{"leaf_names", name + ": " + pathNameRule}
		}
		key := strings.ToLower(name)
		if taken[key] || mine[key] {
			clashes = append(clashes, name)
		}
		mine[key] = true
	}
	if len(clashes) > 0 {
		path, err := db.SelectOne[string](ctx, `select path from public.entities where id = ?`, entity)
		if err != nil {
			return err
		}

		return &placementRefusal{"leaf_names", "These names are already used at " + path + ": " + strings.Join(clashes, ", ") + ". Rename their leaves."}
	}

	return nil
}

// devicePointNamesAt is EntityPoints::namesAt($entity, [$device, null]): the names in
// use at an entity, lower-cased: its active children's path names and the points
// placed there, leaving out the device's own placement.
func devicePointNamesAt(ctx context.Context, entity, device int64) (map[string]bool, error) {
	return pointNamesAt(ctx, entity, device, "")
}

// pointNamesAt is EntityPoints::namesAt($entity, [$device, $parameter]): with a
// parameter, only that parameter of the device is left out, wherever it is placed;
// without one, the device's own placement is.
func pointNamesAt(ctx context.Context, entity, device int64, parameter string) (map[string]bool, error) {
	names := map[string]bool{}
	children, err := db.Select[string](ctx, `select path_name from public.entities where parent_id = ? and archived_at is null`, entity)
	if err != nil {
		return nil, err
	}
	for _, child := range children {
		names[strings.ToLower(child)] = true
	}

	// Each device placed there, its parameters under their leaf names, less those
	// placed apart anywhere.
	placements, err := db.Select[struct {
		DeviceID   int64
		LeafNames  *string
		Definition *string
	}](ctx, `select p.device_id, p.leaf_names::text as leaf_names, c.definition::text as definition
		from public.entity_placements p join public.devices d on d.id = p.device_id
		left join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid)
		where p.entity_id = ? and p.ended_at is null and (p.device_id <> ? or ? <> '')`, entity, device, parameter)
	if err != nil {
		return nil, err
	}
	for _, placement := range placements {
		if placement.Definition == nil {
			continue
		}
		apart, err := db.Select[string](ctx, `select parameter_uuid::text from public.parameter_placements where device_id = ? and ended_at is null`, placement.DeviceID)
		if err != nil {
			return nil, err
		}
		var leaves *php.Object
		if placement.LeafNames != nil {
			decoded, _ := php.Decode([]byte(*placement.LeafNames))
			leaves, _ = decoded.(*php.Object)
		}
		for _, known := range parameterKeysOf(*placement.Definition) {
			skip := placement.DeviceID == device && known[0] == parameter
			for _, uuid := range apart {
				skip = skip || uuid == known[0]
			}
			if skip {
				continue
			}
			name := known[1]
			if leaves != nil {
				if leaf, named := leaves.Get(known[0]); named && leaf != nil {
					name = phpStringOf(leaf)
				}
			}
			names[strings.ToLower(name)] = true
		}
	}

	// Parameters placed there on their own, while the device's profile still has them.
	apart, err := db.Select[struct {
		DeviceID      int64
		ParameterUUID string
		LeafName      string
		Definition    *string
	}](ctx, `select p.device_id, p.parameter_uuid::text as parameter_uuid, p.leaf_name, c.definition::text as definition
		from public.parameter_placements p join public.devices d on d.id = p.device_id
		left join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid)
		where p.entity_id = ? and p.ended_at is null`, entity)
	if err != nil {
		return nil, err
	}
	for _, placed := range apart {
		if placed.Definition == nil || (parameter != "" && placed.DeviceID == device && placed.ParameterUUID == parameter) {
			continue
		}
		for _, known := range parameterKeysOf(*placed.Definition) {
			if known[0] == placed.ParameterUUID {
				names[strings.ToLower(placed.LeafName)] = true
			}
		}
	}

	return names, nil
}
