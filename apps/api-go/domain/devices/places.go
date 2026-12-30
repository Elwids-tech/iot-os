package devices

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/php"
	"app/support/rules"
)

// Where devices are, and which readings the devices of a place have (spec 046 story 8, ADR-084):
// the agent tools list_places and find_readings. They answer names and never a value.

const (
	// maxWithin is how many places and devices one question is about.
	maxWithin = 10
	// maxNamed is how many devices an answer names one by one.
	maxNamed = 20
)

// Codes of a refusal that an HTTP status does not tell apart.
const (
	refusedTooMany = "too_many"
	refusedTooSlow = "too_slow"
)

type place struct {
	ID                 int64
	UUID, Name, Path   string
	TypeUUID, TypeName string
	ParentID           *int64
	Depth              int
}

func (p *place) short() *php.Object {
	return pairs("uuid", p.UUID, "name", p.Name, "path", p.Path)
}

// plantDevice is a device with its place, its tags and the profile it runs, or last ran.
type plantDevice struct {
	ID          int64
	UUID, Name  string
	EntityID    *int64
	Tags        []string
	ArtifactID  *int64
	ProfileUUID string
	ProfileName string
}

func (d *plantDevice) short() *php.Object { return pairs("uuid", d.UUID, "name", d.Name) }

// plantReading is a reading of a profile.
type plantReading struct {
	UUID, Key, Name, Unit, Kind string
	States                      []plantState
}

type plantState struct{ Value, Label string }

// placeMove is a device or a reading that came to its present place, From being where it was.
type placeMove struct {
	Device int64
	From   *string
	At     time.Time
}

// plant is an organization's places and devices as they are now.
type plant struct {
	places  map[int64]*place
	below   map[int64][]int64
	members map[int64][]int64
	devices []*plantDevice
	// readings are those of a profile's version, by its number.
	readings map[int64][]plantReading
	// own are the places of readings that have one themselves, by device and reading.
	own map[int64]map[string]int64
}

// plantOf reads the organization's places and devices. Readings are read apart, for the devices
// that matter.
func plantOf(ctx context.Context, organization int64, places bool) (*plant, error) {
	found := newPlant()
	if places {
		listed, err := db.Select[place](ctx, `select e.id, e.uuid::text as uuid, e.name, e.path, e.parent_id, e.depth, t.uuid::text as type_uuid, t.name as type_name
			from public.entities e join public.entity_types t on t.id = e.entity_type_id
			where e.organization_id = ? and e.archived_at is null order by e.path, e.id`, organization)
		if err != nil {
			return nil, err
		}
		for _, one := range listed {
			found.addPlace(&one)
		}
		members, err := db.Select[struct{ GroupID, MemberID int64 }](ctx,
			`select group_id, member_id from public.entity_memberships where organization_id = ? and ended_at is null order by group_id, id`, organization)
		if err != nil {
			return nil, err
		}
		for _, one := range members {
			found.members[one.GroupID] = append(found.members[one.GroupID], one.MemberID)
		}
		own, err := db.Select[struct {
			DeviceID, EntityID int64
			ParameterUUID      string
		}](ctx, `select device_id, entity_id, parameter_uuid::text as parameter_uuid from public.parameter_placements where organization_id = ? and ended_at is null`, organization)
		if err != nil {
			return nil, err
		}
		for _, one := range own {
			found.placeReading(one.DeviceID, one.ParameterUUID, one.EntityID)
		}
	}
	devices, err := db.Select[struct {
		ID, OrganizationID int64
		UUID, Name         string
		EntityID           *int64
		Tags               *string
		ArtifactID         *int64
		ProfileUUID        *string
		ProfileName        *string
	}](ctx, `select d.id, d.uuid::text as uuid, d.name, d.entity_id, d.tags::text as tags, a.id as artifact_id, p.uuid::text as profile_uuid, p.name as profile_name
		from public.devices d
		left join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid) and c.device_id = d.id
		left join public.device_profile_artifacts a on a.id = c.device_profile_artifact_id
		left join public.device_profiles p on p.id = a.device_profile_id
		where d.organization_id = ? and d.lifecycle != 'archived' order by d.name, d.id`, organization)
	if err != nil {
		return nil, err
	}
	for _, one := range devices {
		device := &plantDevice{ID: one.ID, UUID: one.UUID, Name: one.Name, EntityID: one.EntityID, ArtifactID: one.ArtifactID,
			ProfileUUID: deref(one.ProfileUUID), ProfileName: deref(one.ProfileName)}
		if one.Tags != nil {
			_ = json.Unmarshal([]byte(*one.Tags), &device.Tags)
		}
		found.devices = append(found.devices, device)
	}

	return found, nil
}

func newPlant() *plant {
	return &plant{places: map[int64]*place{}, below: map[int64][]int64{}, members: map[int64][]int64{}, readings: map[int64][]plantReading{}, own: map[int64]map[string]int64{}}
}

func (p *plant) addPlace(one *place) {
	p.places[one.ID] = one
	parent := int64(0)
	if one.ParentID != nil {
		parent = *one.ParentID
	}
	p.below[parent] = append(p.below[parent], one.ID)
}

func (p *plant) placeReading(device int64, reading string, at int64) {
	if p.own[device] == nil {
		p.own[device] = map[string]int64{}
	}
	p.own[device][reading] = at
}

// readProfiles reads which readings the profiles of some devices have.
func (p *plant) readProfiles(ctx context.Context, devices []*plantDevice) error {
	var asked []int64
	for _, device := range devices {
		if device.ArtifactID != nil && !slices.Contains(asked, *device.ArtifactID) {
			asked = append(asked, *device.ArtifactID)
		}
	}
	if len(asked) == 0 {
		return nil
	}
	found, err := db.Select[struct {
		ID         int64
		Parameters *string
	}](ctx, `select id, (definition->'parameters')::text as parameters from public.device_profile_artifacts where id in (?)`, many(asked))
	if err != nil {
		return err
	}
	for _, one := range found {
		parameters, _ := php.Decode([]byte(deref(one.Parameters)))
		p.readings[one.ID] = plantReadings(parameters)
	}

	return nil
}

// plantReadings are the parameters of a profile that have figures: numbers, counters and states.
func plantReadings(parameters php.Value) []plantReading {
	var found []plantReading
	for _, one := range itemsOf(parameters) {
		text := func(key string) string { return rules.String(field(one, key)) }
		reading := plantReading{UUID: strings.ToLower(text("uuid")), Key: text("key"), Name: rules.String(valueOr(field(one, "label"), field(one, "key"))), Unit: text("unit")}
		switch text("data_type") {
		case "integer", "number":
			reading.Kind = kindNumber
			if text("kind") == "counter" {
				reading.Kind = kindCounter
			}
		case "boolean", "enum":
			reading.Kind, reading.Unit = kindState, ""
			display := field(one, "display")
			for _, state := range itemsOf(field(display, "states")) {
				reading.States = append(reading.States, plantState{stateKey(field(state, "value")), rules.String(field(state, "label"))})
			}
			if len(reading.States) == 0 && text("data_type") == "boolean" {
				reading.States = []plantState{{Value: "true"}, {Value: "false"}}
			}
		default:
			continue
		}
		found = append(found, reading)
	}

	return found
}

func (p *plant) readingsOf(device *plantDevice) []plantReading {
	if device.ArtifactID == nil {
		return nil
	}

	return p.readings[*device.ArtifactID]
}

// at is where a reading of a device is: at its own place, or else at its device's. It is nil
// for one without a place.
func (p *plant) at(device *plantDevice, reading string) *place {
	if own, has := p.own[device.ID][reading]; has {
		return p.places[own]
	}
	if device.EntityID == nil {
		return nil
	}

	return p.places[*device.EntityID]
}

// covers are the places a place means: itself, everything below it, and the places that are
// members of it with everything below them, as in the list of devices (conditions).
func (p *plant) covers(id int64) map[int64]bool {
	covered := map[int64]bool{}
	var add func(int64)
	add = func(one int64) {
		if covered[one] || p.places[one] == nil {
			return
		}
		covered[one] = true
		for _, child := range p.below[one] {
			add(child)
		}
	}
	add(id)
	for _, member := range p.members[id] {
		add(member)
	}

	return covered
}

// directlyBelow are the places one step below a place, its members too. 0 is above the top.
func (p *plant) directlyBelow(id int64) []*place {
	var found []*place
	for _, one := range slices.Concat(p.below[id], p.members[id]) {
		if at := p.places[one]; at != nil && !slices.Contains(found, at) {
			found = append(found, at)
		}
	}

	return found
}

// devicesIn is how many devices are in some places, by their own place or that of a reading.
func (p *plant) devicesIn(covered map[int64]bool) int {
	count := 0
	for _, device := range p.devices {
		in := device.EntityID != nil && covered[*device.EntityID]
		for _, at := range p.own[device.ID] {
			in = in || covered[at]
		}
		if in {
			count++
		}
	}

	return count
}

/* ----------------------------------------------------- what is asked about */

// within is what a question is about: places, devices, or everything.
type within struct {
	plant   *plant
	places  []*place
	devices []*plantDevice
	covered map[int64]bool
	// opened narrows the question to one of its groups.
	opened func(device *plantDevice, at *place) bool
}

func (w *within) all() bool { return len(w.places) == 0 && len(w.devices) == 0 }

// has is whether a device's reading at a place is asked about.
func (w *within) has(device *plantDevice, at *place) bool {
	return (w.opened == nil || w.opened(device, at)) && (w.all() || slices.Contains(w.devices, device) || at != nil && w.covered[at.ID])
}

var withinRules = [][2]string{
	{"within", "nullable|array|max:" + strconv.Itoa(maxWithin)},
	{"within.*", "array:entity_uuid,device_uuid"},
	{"within.*.entity_uuid", "nullable|uuid"},
	{"within.*.device_uuid", "nullable|uuid"},
}

// askedWithin reads the organization's places and devices, and which of them are asked about.
// placed is whether the question needs places even when it names none.
func askedWithin(ctx context.Context, in *access.Context, arguments *php.Object, placed bool) (*within, *AgentRefusal, error) {
	type named struct{ entity, device string }
	var asked []named
	for i, item := range itemsOf(arguments.Values["within"]) {
		one := named{strings.ToLower(rules.String(field(item, "entity_uuid"))), strings.ToLower(rules.String(field(item, "device_uuid")))}
		if (one.entity == "") == (one.device == "") {
			return nil, refusedField("within."+strconv.Itoa(i), "Name one place by its entity_uuid, or one device by its device_uuid."), nil
		}
		placed = placed || one.entity != ""
		asked = append(asked, one)
	}
	sees := in.Can(deviceEntityView)
	if placed && !sees {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	found, err := plantOf(ctx, in.OrganizationID, sees)
	if err != nil {
		return nil, nil, err
	}
	about := &within{plant: found, covered: map[int64]bool{}}
	for _, one := range asked {
		if one.device != "" {
			at := slices.IndexFunc(found.devices, func(device *plantDevice) bool { return device.UUID == one.device })
			if at < 0 {
				return nil, &AgentRefusal{NotFound: true}, nil
			}
			if !slices.Contains(about.devices, found.devices[at]) {
				about.devices = append(about.devices, found.devices[at])
			}

			continue
		}
		at := found.placeCalled(one.entity)
		if at == nil {
			return nil, &AgentRefusal{NotFound: true}, nil
		}
		if !slices.Contains(about.places, at) {
			about.places = append(about.places, at)
			maps.Copy(about.covered, found.covers(at.ID))
		}
	}

	return about, nil, nil
}

func (p *plant) placeCalled(uuid string) *place {
	for _, one := range p.places {
		if one.UUID == strings.ToLower(uuid) {
			return one
		}
	}

	return nil
}

func refusedField(field, message string) *AgentRefusal {
	return refusedComparison(field, message).toAgent()
}

/* -------------------------------------------------------------- list_places */

// AgentListPlaces is the agent tool list_places: the places below one, or at the top.
func AgentListPlaces(ctx context.Context, in *access.Context, arguments *php.Object) (*AgentResult, *AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) || !in.Can(deviceEntityView) {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{
		{"entity_uuid", "nullable|uuid"}, {"search", "nullable|string|max:255"}, {"levels", "nullable|integer|min:1|max:3"},
		{"cursor", "nullable|string|max:20|regex:/^[1-9][0-9]*$/"}, {"limit", "nullable|integer|min:1|max:50"},
	}); invalid.Any() {
		return nil, &AgentRefusal{Invalid: invalid}, nil
	}
	found, err := plantOf(ctx, in.OrganizationID, true)
	if err != nil {
		return nil, nil, err
	}
	var from *place
	if asked := rules.String(arguments.Values["entity_uuid"]); asked != "" {
		if from = found.placeCalled(asked); from == nil {
			return nil, &AgentRefusal{NotFound: true}, nil
		}
	}
	levels := 1
	if asked := arguments.Values["levels"]; asked != nil {
		levels = int(rules.Whole(asked))
	}
	listed := found.listed(from, strings.ToLower(strings.TrimSpace(rules.String(arguments.Values["search"]))), levels)
	if arguments.Values["limit"] == nil {
		arguments.Set("limit", php.Int(50))
	}
	page, limit := paging(arguments)
	shown := listed[min(len(listed), (page-1)*limit):min(len(listed), page*limit)]
	places := php.List{}
	for _, one := range shown {
		places = append(places, found.described(one))
	}
	data := pairs("places", places)
	if from != nil {
		data = pairs("in", found.described(from), "places", places)
	} else {
		without := 0
		for _, device := range found.devices {
			if device.EntityID == nil {
				without++
			}
		}
		data.Set("devices_without_a_place", php.Int(without))
	}

	return &AgentResult{Data: data, Page: pageOf(page, limit, len(listed))}, nil, nil
}

// listed are the places up to some levels below one, each followed by what is in it. A search
// looks through everything below.
func (p *plant) listed(from *place, search string, levels int) []*place {
	var found []*place
	top := int64(0)
	if from != nil {
		top = from.ID
	}
	seen := map[int64]bool{top: true}
	var add func(at int64, left int)
	add = func(at int64, left int) {
		if left == 0 && search == "" {
			return
		}
		for _, one := range p.directlyBelow(at) {
			if seen[one.ID] {
				continue
			}
			seen[one.ID] = true
			if search == "" || strings.Contains(strings.ToLower(one.Name), search) || strings.Contains(strings.ToLower(one.Path), search) {
				found = append(found, one)
			}
			add(one.ID, left-1)
		}
	}
	add(top, levels)

	return found
}

func (p *plant) described(one *place) *php.Object {
	return pairs("uuid", one.UUID, "name", one.Name, "type", pairs("uuid", one.TypeUUID, "name", one.TypeName), "path", one.Path,
		"places_directly_below", php.Int(len(p.directlyBelow(one.ID))), "devices", php.Int(p.devicesIn(p.covers(one.ID))))
}

// DescribePlaces says of some places what list_places does, by their UUID. A person who may not
// see the hierarchy is told nothing.
func DescribePlaces(ctx context.Context, in *access.Context, uuids []string) (map[string]*php.Object, error) {
	described := map[string]*php.Object{}
	if !in.Can(authorization.DeviceView) || !in.Can(deviceEntityView) {
		return described, nil
	}
	found, err := plantOf(ctx, in.OrganizationID, true)
	if err != nil {
		return nil, err
	}
	for _, uuid := range uuids {
		if at := found.placeCalled(uuid); at != nil {
			described[uuid] = found.described(at)
		}
	}

	return described, nil
}

/* ------------------------------------------------------------ find_readings */

// AgentFindReadings is the agent tool find_readings: which readings the devices asked about have,
// one entry for each name, unit and kind, with the parameter_uuid of each profile.
func AgentFindReadings(ctx context.Context, in *access.Context, arguments *php.Object) (*AgentResult, *AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, append([][2]string{{"search", "nullable|string|max:100"}}, withinRules...)); invalid.Any() {
		return nil, &AgentRefusal{Invalid: invalid}, nil
	}
	about, refusal, err := askedWithin(ctx, in, arguments, false)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	if err := about.plant.readProfiles(ctx, about.plant.devices); err != nil {
		return nil, nil, err
	}

	return &AgentResult{Data: about.readings(strings.ToLower(strings.TrimSpace(rules.String(arguments.Values["search"]))))}, nil, nil
}

// maxReadingsFound is how many different readings an answer lists.
const maxReadingsFound = 60

func (w *within) readings(search string) *php.Object {
	type one struct {
		plantReading
		devices  map[int64]bool
		profiles []*php.Object
		counts   map[string]int
		names    map[string]string
		order    []string
	}
	found := map[[3]string]*one{}
	var listed []*one
	covered, without := 0, []*plantDevice{}
	for _, device := range w.plant.devices {
		named, fits := w.has(device, w.plant.at(device, "")), false
		for _, reading := range w.plant.readingsOf(device) {
			if !w.has(device, w.plant.at(device, reading.UUID)) {
				continue
			}
			named = true
			if !reading.fits(search) {
				continue
			}
			fits = true
			key := [3]string{strings.ToLower(reading.Name), reading.Unit, reading.Kind}
			if found[key] == nil {
				found[key] = &one{plantReading: reading, devices: map[int64]bool{}, counts: map[string]int{}, names: map[string]string{}}
				listed = append(listed, found[key])
			}
			entry, of := found[key], device.ProfileUUID+"|"+reading.UUID
			entry.devices[device.ID] = true
			if entry.counts[of] == 0 {
				entry.order, entry.names[of] = append(entry.order, of), device.ProfileName
			}
			entry.counts[of]++
		}
		if named {
			covered++
			if !fits {
				without = append(without, device)
			}
		}
	}
	slices.SortStableFunc(listed, func(a, b *one) int { return cmp.Compare(len(b.devices), len(a.devices)) })
	readings := php.List{}
	for _, entry := range listed[:min(len(listed), maxReadingsFound)] {
		profiles := php.List{}
		for _, of := range entry.order {
			profile, parameter, _ := strings.Cut(of, "|")
			profiles = append(profiles, pairs("parameter_uuid", parameter, "profile", pairs("uuid", profile, "name", entry.names[of]), "devices", php.Int(entry.counts[of])))
		}
		view := pairs("name", entry.Name, "unit", orNone(entry.Unit), "kind", entry.Kind)
		if entry.Kind == kindState {
			states := php.List{}
			for _, state := range entry.States {
				states = append(states, pairs("value", state.Value, "name", orNone(state.Label)))
			}
			view.Set("states", states)
		}
		view.Set("devices", php.Int(len(entry.devices)))
		view.Set("for_each_profile", profiles)
		readings = append(readings, view)
	}
	data := pairs("devices", php.Int(covered), "readings", readings)
	if left := len(listed) - maxReadingsFound; left > 0 {
		data.Set("more_readings", php.Int(left))
	}
	data.Set("devices_without_one", pairs("devices", php.Int(len(without)), "names", namesOf(without)))

	return data
}

// fits is whether every word of a search is in the reading's name, key or unit.
func (r plantReading) fits(search string) bool {
	about := strings.ToLower(r.Name + " " + strings.ReplaceAll(r.Key, "_", " ") + " " + r.Unit)
	for word := range strings.FieldsSeq(search) {
		if !strings.Contains(about, word) {
			return false
		}
	}

	return true
}

// namesOf names some devices, not more than an answer names one by one.
func namesOf(devices []*plantDevice) php.List {
	names := php.List{}
	for _, device := range devices[:min(len(devices), maxNamed)] {
		names = append(names, device.Name)
	}

	return names
}

func orNone(text string) php.Value {
	if text == "" {
		return nil
	}

	return text
}

// refusedMany says how large a question is and what is below, so that a smaller one can be asked.
func refusedMany(message string, asked, most int, below php.List) *AgentRefusal {
	return &AgentRefusal{Status: http.StatusUnprocessableEntity, Code: refusedTooMany, Message: message,
		Details: pairs("asked_for", php.Int(asked), "most", php.Int(most), "in_the_places_below", below)}
}
