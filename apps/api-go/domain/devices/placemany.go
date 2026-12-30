package devices

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/audit"
	"app/support/php"
)

// Many devices placed, moved or taken out of the hierarchy at once. What would happen is
// planned first, for the review people see, and the change applies the same plan: all of
// it or nothing. Devices of one profile have the same readings, whose names would clash
// at one place, so a device whose names are contested takes its own name before them
// ("PumpA.flow"), where placing one device asks for other leaf names instead.

// PlaceManyLimit is the most devices one change places.
const PlaceManyLimit = 500

// What placing does to one device.
const (
	PlacementPlaced    = "placed"
	PlacementMoved     = "moved"
	PlacementRemoved   = "removed"
	PlacementUnchanged = "unchanged"
	PlacementRefused   = "refused"
)

// PlaceTo is the entity devices go to.
type PlaceTo struct {
	ID       int64
	UUID     string
	Name     string
	Path     string
	Archived bool
	Accepts  bool
	TypeName string
}

// Refusal is why no device can be placed there, or empty.
func (p *PlaceTo) Refusal() string {
	switch {
	case p.Archived:
		return p.Name + " is archived."
	case !p.Accepts:
		return "Devices cannot be placed on a " + p.TypeName + "."
	}

	return ""
}

// PlaceOf is an organization's entity by its UUID, or nil.
func PlaceOf(ctx context.Context, organization int64, uuid string) (*PlaceTo, error) {
	found, err := db.Select[PlaceTo](ctx, `select e.id, e.uuid::text as uuid, e.name, e.path, e.archived_at is not null as archived,
			t.accepts_devices as accepts, t.name as type_name
		from public.entities e join public.entity_types t on t.id = e.entity_type_id
		where e.organization_id = ? and e.uuid = ?::uuid limit 1`, organization, uuid)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// PlannedDevice is one device of a plan.
type PlannedDevice struct {
	ID        int64
	UUID      string
	Name      string
	Code      string
	Lifecycle string
	SiteID    *int64
	// FromID is the entity the device is placed at now, with FromPath and the leaf names there.
	FromID      *int64
	FromPath    *string
	PlacementID *int64
	LeafNames   *string
	Definition  *string

	Outcome string `db:"-"`
	// Reason is why a refused device cannot be placed.
	Reason string `db:"-"`
	// Renamed is a point's name at the new place when the device's names were contested there.
	Renamed string `db:"-"`
	// leaves are the names its parameters take, nil for their keys.
	leaves *php.Object
}

// Moves is whether the plan changes where the device is.
func (d *PlannedDevice) Moves() bool {
	return d.Outcome == PlacementPlaced || d.Outcome == PlacementMoved || d.Outcome == PlacementRemoved
}

// PlacementPlan is what placing the devices at Place, or nowhere when it is nil, does.
type PlacementPlan struct {
	Place   *PlaceTo
	Devices []*PlannedDevice
	// Timezone is the reporting time zone at the new place.
	Timezone         string
	ChangingSite     int
	ChangingTimezone int
}

// Count is how many of the plan's devices have the outcome.
func (p *PlacementPlan) Count(outcome string) int {
	count := 0
	for _, device := range p.Devices {
		if device.Outcome == outcome {
			count++
		}
	}

	return count
}

// PlanPlacements says what placing the organization's devices at the place would do, in
// the order asked, or nil when one of them is not the organization's. suggest writes a
// device's name as a path name. With lock, the devices are held for the change to come.
func PlanPlacements(ctx context.Context, organization int64, uuids []string, place *PlaceTo, suggest func(string) string, lock bool) (*PlacementPlan, error) {
	if lock {
		// The devices first, then the tree, as editing one device does.
		if _, err := db.Select[int64](ctx, `select id from public.devices where organization_id = ? and uuid in (?) order by id for no key update`, organization, many(uuids)); err != nil {
			return nil, err
		}
		if err := lockEntityTree(ctx, organization); err != nil {
			return nil, err
		}
	}
	found, err := db.Select[PlannedDevice](ctx, `select d.id, d.uuid::text as uuid, d.name, d.code, d.lifecycle, d.site_id,
			p.id as placement_id, p.entity_id as from_id, e.path as from_path, p.leaf_names::text as leaf_names, c.definition::text as definition
		from public.devices d
		left join public.entity_placements p on p.device_id = d.id and p.ended_at is null
		left join public.entities e on e.id = p.entity_id
		left join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid)
		where d.organization_id = ? and d.uuid in (?)`, organization, many(uuids))
	if err != nil {
		return nil, err
	}
	known := map[string]*PlannedDevice{}
	for i := range found {
		known[found[i].UUID] = &found[i]
	}
	plan := &PlacementPlan{Place: place}
	for _, uuid := range uuids {
		device := known[strings.ToLower(uuid)]
		if device == nil {
			return nil, nil
		}
		switch {
		case device.Lifecycle == "archived":
			device.Outcome, device.Reason = PlacementRefused, "Archived devices are read-only."
		case place == nil && device.FromID == nil, place != nil && device.FromID != nil && *device.FromID == place.ID:
			device.Outcome = PlacementUnchanged
		case place == nil:
			device.Outcome = PlacementRemoved
		case device.FromID == nil:
			device.Outcome = PlacementPlaced
		default:
			device.Outcome = PlacementMoved
		}
		plan.Devices = append(plan.Devices, device)
	}
	if place != nil {
		if err := plan.nameLeaves(ctx, suggest); err != nil {
			return nil, err
		}
	}

	return plan, plan.findChanges(ctx, organization)
}

// findChanges counts the devices whose site or reporting time zone changes.
func (p *PlacementPlan) findChanges(ctx context.Context, organization int64) error {
	zones := map[int64]string{}
	zoneAt := func(entity *int64) (string, error) {
		var key int64
		if entity != nil {
			key = *entity
		}
		if zone, read := zones[key]; read {
			return zone, nil
		}
		zone, err := reportingTimezone(ctx, row{OrganizationID: organization, EntityID: entity})
		zones[key] = zone

		return zone, err
	}
	var to, site *int64
	if p.Place != nil {
		to = &p.Place.ID
		sites, err := db.Select[int64](ctx, `select e.id from public.entity_closure c join public.entities e on e.id = c.ancestor_id
			join public.entity_types t on t.id = e.entity_type_id where c.descendant_id = ? and t.key = 'site' order by c.depth limit 1`, p.Place.ID)
		if err != nil {
			return err
		}
		if len(sites) > 0 {
			site = &sites[0]
		}
	}
	var err error
	if p.Timezone, err = zoneAt(to); err != nil {
		return err
	}
	for _, device := range p.Devices {
		if !device.Moves() {
			continue
		}
		if (device.SiteID == nil) != (site == nil) || (site != nil && *device.SiteID != *site) {
			p.ChangingSite++
		}
		zone, err := zoneAt(device.FromID)
		if err != nil {
			return err
		}
		if zone != p.Timezone {
			p.ChangingTimezone++
		}
	}

	return nil
}

// arriving is a device to name at its new place: its parameters that go there with it,
// and the names it gave them where it is now.
type arriving struct {
	device     *PlannedDevice
	parameters [][2]string
	custom     map[string]string
}

// name is what the device calls a parameter where it is now.
func (a *arriving) name(parameter [2]string) string {
	if name, custom := a.custom[parameter[0]]; custom {
		return name
	}

	return parameter[1]
}

// notPathName is what a device code may hold that a path name may not.
var notPathName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// nameLeaves gives every device that arrives names free at the place: its own leaf names
// and parameter keys, or, when any of them is contested there or among the devices, its
// name before each key.
func (p *PlacementPlan) nameLeaves(ctx context.Context, suggest func(string) string) error {
	var ids []int64
	for _, device := range p.Devices {
		if device.Moves() {
			ids = append(ids, device.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	placedApart, err := db.Select[struct {
		DeviceID      int64
		ParameterUUID string
	}](ctx, `select device_id, parameter_uuid::text as parameter_uuid from public.parameter_placements where ended_at is null and device_id in (?)`, many(ids))
	if err != nil {
		return err
	}
	apart := map[int64]map[string]bool{}
	for _, one := range placedApart {
		if apart[one.DeviceID] == nil {
			apart[one.DeviceID] = map[string]bool{}
		}
		apart[one.DeviceID][one.ParameterUUID] = true
	}
	taken, err := pointNamesAt(ctx, p.Place.ID, 0, "")
	if err != nil {
		return err
	}

	var devices []*arriving
	wanted := map[string]int{}
	for _, device := range p.Devices {
		if !device.Moves() || device.Definition == nil {
			continue
		}
		one := &arriving{device: device, custom: map[string]string{}}
		var stored *php.Object
		if device.LeafNames != nil {
			decoded, _ := php.Decode([]byte(*device.LeafNames))
			stored, _ = decoded.(*php.Object)
		}
		for _, parameter := range parameterKeysOf(*device.Definition) {
			if apart[device.ID][parameter[0]] {
				continue
			}
			name := parameter[1]
			if stored != nil {
				if leaf, named := stored.Get(parameter[0]); named && leaf != nil {
					name = phpStringOf(leaf)
					one.custom[parameter[0]] = name
				}
			}
			if !pathNamePattern.MatchString(name) {
				device.Outcome, device.Reason = PlacementRefused, name+": "+pathNameRule

				break
			}
			one.parameters = append(one.parameters, parameter)
		}
		if device.Outcome == PlacementRefused {
			continue
		}
		for _, parameter := range one.parameters {
			wanted[strings.ToLower(one.name(parameter))]++
		}
		devices = append(devices, one)
	}
	free := func(name string) bool { return !taken[strings.ToLower(name)] }

	// The uncontested keep their names, whatever the order asked.
	var contested []*arriving
	for _, one := range devices {
		if slices.ContainsFunc(one.parameters, func(parameter [2]string) bool {
			name := one.name(parameter)

			return !free(name) || wanted[strings.ToLower(name)] > 1
		}) {
			contested = append(contested, one)
		}
	}
	for _, one := range devices {
		if slices.Contains(contested, one) {
			continue
		}
		leaves := php.NewObject()
		for _, parameter := range one.parameters {
			taken[strings.ToLower(one.name(parameter))] = true
			if name, custom := one.custom[parameter[0]]; custom {
				leaves.Set(parameter[0], name)
			}
		}
		one.device.leaves = leaves
	}
	for _, one := range contested {
		device := one.device
		// Two keys that differ only in case clash whatever comes before them.
		keys := map[string]bool{}
		for _, parameter := range one.parameters {
			if key := strings.ToLower(parameter[1]); keys[key] {
				device.Outcome, device.Reason = PlacementRefused, "Two of its parameters are named "+parameter[1]+"."
			} else {
				keys[key] = true
			}
		}
		names := []string{suggest(device.Name), notPathName.ReplaceAllString(device.Code, "-")}
		for attempt := 0; device.leaves == nil && device.Outcome != PlacementRefused; attempt++ {
			prefix := names[min(attempt, 1)]
			if attempt > 1 {
				prefix += "_" + strconv.Itoa(attempt)
			}
			if prefix == "" {
				continue
			}
			leaves, mine, example := php.NewObject(), map[string]bool{}, ""
			for _, parameter := range one.parameters {
				name, custom := one.custom[parameter[0]]
				if !custom || !free(name) || wanted[strings.ToLower(name)] > 1 {
					room := 63 - len(parameter[1])
					if room < 8 {
						device.Outcome, device.Reason = PlacementRefused, parameter[1]+" is already used there, and is too long to name after the device."

						break
					}
					// The end of a long prefix tells an attempt from the last.
					name = prefix[max(0, len(prefix)-room):] + "." + parameter[1]
					if example == "" {
						example = name
					}
				}
				if !free(name) || mine[strings.ToLower(name)] {
					leaves = nil

					break
				}
				mine[strings.ToLower(name)] = true
				leaves.Set(parameter[0], name)
			}
			if leaves == nil || device.Outcome == PlacementRefused {
				continue
			}
			for name := range mine {
				taken[name] = true
			}
			device.leaves, device.Renamed = leaves, example
		}
	}

	return nil
}

// ApplyPlacements makes a locked plan's changes, with one `device.placed` or
// `device.unplaced` in the activity log for each device that moves.
func ApplyPlacements(ctx context.Context, organization int64, plan *PlacementPlan, actor int64) error {
	now := date.Now(ctx)
	var moved []int64
	for _, device := range plan.Devices {
		if !device.Moves() {
			continue
		}
		moved = append(moved, device.ID)
		action, details := "device.unplaced", map[string]any{"path": device.FromPath}
		if plan.Place == nil {
			if err := endPlacement(ctx, *device.PlacementID, placementUnplaced, &actor, now); err != nil {
				return err
			}
		} else {
			if device.PlacementID != nil {
				if err := endPlacement(ctx, *device.PlacementID, placementMoved, &actor, now); err != nil {
					return err
				}
			}
			if _, err := startPlacement(ctx, organization, device.ID, plan.Place.ID, &actor, device.leaves, now); err != nil {
				return err
			}
			action, details = "device.placed", map[string]any{"entity_uuid": plan.Place.UUID, "path": plan.Place.Path, "from": device.FromPath}
		}
		if err := audit.Record(ctx, audit.Entry{Action: action, Organization: &organization, Actor: &actor,
			Subject: &audit.Subject{Type: php.Device, ID: device.ID, UUID: device.UUID, Name: device.Name}, Details: details}); err != nil {
			return err
		}
	}
	if len(moved) == 0 {
		return nil
	}

	return refreshDeviceAnchors(ctx, moved...)
}
