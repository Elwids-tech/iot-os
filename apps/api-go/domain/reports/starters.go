package reports

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/domain/thresholds"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// The starters: which pages a new report begins with (FR-022).
const (
	forManagement  = "management"
	forMaintenance = "maintenance"
	forLimits      = "limits"
	forNobody      = "empty"
)

// suggestedMeasures is how many measures a starter begins with, unless they leave a device out.
const suggestedMeasures = 3

var starterTitles = map[string]string{forManagement: "Operations review", forMaintenance: "Maintenance review", forLimits: "Limits review", forNobody: "New report"}

// kindsFirst are the kinds of reading a starter would rather show.
var kindsFirst = map[string][]string{
	forManagement: {kindCounter, kindState, kindNumber}, forMaintenance: {kindState, kindNumber, kindCounter},
	forLimits: {kindNumber, kindState, kindCounter}, forNobody: {kindCounter, kindState, kindNumber},
}

// Suggestion is a definition nobody has saved, with what the platform chose where it could
// have chosen otherwise.
type Suggestion struct {
	Definition *Definition `json:"definition"`
	Choices    []Choice    `json:"choices"`
	// LeftOut are the devices no measure has: they report nothing a report can show, or
	// nothing the report has room for.
	LeftOut []string `json:"left_out"`
}

// Choice asks once which reading the devices of one make have in a measure.
type Choice struct {
	Measure       string   `json:"measure"`
	Profile       Make     `json:"profile"`
	DeviceUUIDs   []string `json:"device_uuids"`
	ParameterUUID string   `json:"parameter_uuid"`
	Options       []Option `json:"options"`
}

// Make is a device profile.
type Make struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// Option is a reading that fits.
type Option struct {
	ParameterUUID string `json:"parameter_uuid"`
	Label         string `json:"label"`
}

// suggested is a reading of a device that a starter may use.
type suggested struct {
	Reading
	fact

	running  string
	settable bool
}

// alike is what readings of one measure have in common when they are named the same.
func (s suggested) alike() string {
	return s.kind + "\x00" + s.unit + "\x00" + strings.ToLower(strings.TrimSpace(s.label))
}

// Suggest answers POST /v1/organizations/{organization}/reports/suggestions. It saves nothing.
func Suggest(r *web.Request) *web.Response {
	ctx := r.Context()
	for _, permission := range []string{authorization.ReportCreate, authorization.DeviceView} {
		if refused := access.Authorize(ctx, permission); refused != nil {
			return refused
		}
	}
	in, fields := access.In(ctx), input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"starter", "required|in:" + strings.Join([]string{forManagement, forMaintenance, forLimits, forNobody}, ",")},
		{"device_uuids", "required|array|min:1|max:" + strconv.Itoa(maxDevices)}, {"device_uuids.*", "required|uuid"},
		{"groups", "sometimes|nullable|array|max:" + strconv.Itoa(maxGroups)},
	}); invalid.Any() {
		return invalid.Response()
	}
	named, _ := php.ObjectOf(fields.Values["device_uuids"])
	devices := make([]string, 0, len(named.Keys))
	for _, key := range named.Keys {
		device := strings.ToLower(rules.String(named.Values[key]))
		if slices.Contains(devices, device) {
			return api.Refused("device_uuids."+key, "Name each device once.")
		}
		devices = append(devices, device)
	}
	groups, refused := groupsFrom(fields.Values["groups"], devices)
	if refused != nil {
		return refused
	}
	makes, err := makesOf(ctx, in.OrganizationID, devices)
	if err != nil {
		return web.Fail(err)
	}
	for i, device := range devices {
		if _, known := makes[device]; !known {
			return api.Refused("device_uuids."+strconv.Itoa(i), "Choose a device of this organization.")
		}
	}
	suggestion, err := suggest(ctx, in.OrganizationID, rules.String(fields.Values["starter"]), devices, makes, groups)
	if err != nil {
		return web.Fail(err)
	}
	if suggestion == nil {
		return api.Refused("device_uuids", "None of these devices reports a number, a counter or a state.")
	}

	return web.JSON(map[string]any{"data": suggestion})
}

// groupsFrom reads the groups the person made, each of a name and some of the devices.
func groupsFrom(value php.Value, devices []string) ([]Group, *web.Response) {
	invalid, groups, placed := &api.Invalid{}, []Group{}, map[string]bool{}
	listed, _ := value.(php.List)
	for i, item := range listed {
		fields := object(item, "groups."+strconv.Itoa(i), invalid)
		group := Group{ID: "g" + strconv.Itoa(i+1), Name: fields.text("name", maxName), DeviceUUIDs: []string{}}
		for j, one := range fields.list("device_uuids", 1, maxDevices, "device") {
			device, _ := uuid(one)
			if !slices.Contains(devices, device) || placed[device] {
				fields.refuse("device_uuids."+strconv.Itoa(j), "Name a device of the report, in one group only.")
			}
			placed[device] = true
			group.DeviceUUIDs = append(group.DeviceUUIDs, device)
		}
		fields.done()
		groups = append(groups, group)
	}
	if invalid.Any() {
		return nil, invalid.Response()
	}

	return groups, nil
}

// makesOf are the organization's devices among these, each with the profile it runs, or an
// empty one.
func makesOf(ctx context.Context, organization int64, devices []string) (map[string]Make, error) {
	found, err := db.Select[struct {
		Device  string
		Profile *string
		Name    *string
	}](ctx, `select d.uuid::text as device, p.uuid::text as profile, p.name
		  from public.devices d
		  left join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid) and c.device_id = d.id
		  left join public.device_profile_artifacts a on a.id = c.device_profile_artifact_id
		  left join public.device_profiles p on p.id = a.device_profile_id
		 where d.organization_id = ? and d.uuid = any(?::uuid[])`, organization, devices)
	if err != nil {
		return nil, err
	}
	makes := map[string]Make{}
	for _, one := range found {
		made := Make{}
		if one.Profile != nil && one.Name != nil {
			made = Make{*one.Profile, *one.Name}
		}
		makes[one.Device] = made
	}

	return makes, nil
}

// suggest is what a starter makes of the devices, or nil when they report nothing for it.
func suggest(ctx context.Context, organization int64, starter string, devices []string, makes map[string]Make, groups []Group) (*Suggestion, error) {
	readings, err := readingsOf(ctx, organization, devices)
	if err != nil || len(readings) == 0 {
		return nil, err
	}
	limits := map[Reading]limitOf{}
	if starter != forManagement {
		if limits, err = limitsOf(ctx, organization, devices); err != nil {
			return nil, err
		}
	}
	found := measuresFrom(starter, readings, makes, limits)
	definition := &Definition{Title: starterTitles[starter], Period: Period{Unit: "month", Comparison: "previous"}, Measures: []Measure{}, Groups: []Group{}, Targets: []Target{}}
	for _, one := range found {
		definition.Measures = append(definition.Measures, one.Measure)
	}
	if len(groups) == 0 {
		if groups, err = placesOf(ctx, organization, devices); err != nil {
			return nil, err
		}
	}
	covered := definition.devices()
	for _, group := range groups {
		// A device without a reading is not in the report, and neither is a group of them.
		group.DeviceUUIDs = slices.DeleteFunc(group.DeviceUUIDs, func(device string) bool { return !slices.Contains(covered, device) })
		if len(group.DeviceUUIDs) > 0 {
			definition.Groups = append(definition.Groups, group)
		}
	}
	definition.Pages = pagesFor(starter, definition, found)
	definition.finish()
	suggestion := &Suggestion{Definition: definition, Choices: choicesOf(found, readings, makes), LeftOut: []string{}}
	for _, device := range devices {
		if !slices.Contains(covered, device) {
			suggestion.LeftOut = append(suggestion.LeftOut, device)
		}
	}

	return suggestion, nil
}

// readingsOf are the readings of the devices that a report can show, in the profiles' order.
func readingsOf(ctx context.Context, organization int64, devices []string) ([]suggested, error) {
	var asked []dashboards.Reading
	for _, device := range devices {
		listed, err := dashboards.ReadingsOf(ctx, organization, device)
		if err != nil {
			return nil, err
		}
		for _, one := range listed {
			if fields, isArray := php.ObjectOf(one); isArray {
				asked = append(asked, dashboards.Reading{Device: device, Parameter: rules.String(fields.Values["parameter_uuid"])})
			}
		}
	}
	candidates, _, err := dashboards.Candidates(ctx, organization, asked)
	if err != nil {
		return nil, err
	}
	var found []suggested
	for _, one := range candidates {
		about := factOf(one)
		if about.kind == "" {
			continue
		}
		reading := suggested{Reading: Reading{one.Device, one.UUID()}, fact: about, settable: one.Settable()}
		if usual := dashboards.UsualRunning(one.Parameter); about.kind == kindState && len(usual) > 0 {
			reading.running = rules.String(usual[0])
			if one.Boolean() {
				reading.running = "true"
			}
		} else if len(about.states) > 0 {
			reading.running = about.states[0]
		}
		found = append(found, reading)
	}

	return found, nil
}

// limitOf is the edge of a reading's normal range, from its thresholds.
type limitOf struct {
	value float64
	above bool
}

// limitsOf are the limits the organization has already set for its devices' readings.
func limitsOf(ctx context.Context, organization int64, devices []string) (map[Reading]limitOf, error) {
	applying, err := thresholds.Applying(ctx, organization, devices)
	if err != nil {
		return nil, err
	}
	limits := map[Reading]limitOf{}
	for _, device := range applying {
		for _, one := range device.Thresholds {
			if one.UnitChanged || one.Kind != thresholds.KindNumeric {
				continue
			}
			var set thresholds.Definition
			if err := json.Unmarshal(one.Definition, &set); err != nil {
				return nil, err
			}
			if limit, found := edgeOf(set.Ranges); found {
				limits[Reading{device.DeviceUUID, one.ParameterUUID}] = limit
			}
		}
	}

	return limits, nil
}

// edgeOf is where the normal range ends: at its top when something above it is not normal,
// else at its bottom.
func edgeOf(ranges []thresholds.Range) (limitOf, bool) {
	normal := slices.IndexFunc(ranges, func(one thresholds.Range) bool { return one.Level == "normal" })
	if normal < 0 {
		return limitOf{}, false
	}
	for _, one := range ranges[normal:] {
		if one.Level != "normal" && one.From != nil {
			return limitOf{*one.From, true}, true
		}
	}
	if normal > 0 && ranges[normal].From != nil {
		return limitOf{*ranges[normal].From, false}, true
	}

	return limitOf{}, false
}

// foundMeasure is a measure with what its pages need to know of it.
type foundMeasure struct {
	Measure

	kind, unit, running string
	above               bool
}

// after orders what is so behind what is not.
func after(is bool) int {
	if is {
		return 1
	}

	return 0
}

// measuresFrom puts readings together that are named the same and have one kind and unit, and
// takes a few of them, more only to leave no device out. A device of another make joins a counter or a number with
// the reading of its own that fits.
func measuresFrom(starter string, readings []suggested, makes map[string]Make, limits map[Reading]limitOf) []foundMeasure {
	var order []string
	named := map[string][]suggested{}
	for _, one := range readings {
		key := one.alike()
		if !slices.ContainsFunc(named[key], func(other suggested) bool { return other.DeviceUUID == one.DeviceUUID }) {
			if named[key] == nil {
				order = append(order, key)
			}
			named[key] = append(named[key], one)
		}
	}
	var found []foundMeasure
	used, covered, total := map[Reading]bool{}, map[string]bool{}, 0
	// before is what decides which readings are taken next: ones with a limit for a starter
	// about limits, a device nothing shows yet, what is measured rather than set, a kind
	// of reading not shown yet unless the starter is about one, the kind the starter prefers, and what
	// most devices have.
	before := func(key string) []int {
		members := named[key]
		uncovered, kind := 0, members[0].kind
		for _, one := range members {
			if !covered[one.DeviceUUID] {
				uncovered++
			}
		}
		limited := starter == forLimits && slices.ContainsFunc(members, func(one suggested) bool { _, has := limits[one.Reading]; return has })
		shown := (starter == forManagement || starter == forNobody) && slices.ContainsFunc(found, func(one foundMeasure) bool { return one.kind == kind })

		return []int{after(!limited), after(uncovered == 0), after(members[0].settable), after(shown), slices.Index(kindsFirst[starter], kind), -uncovered, -len(members)}
	}
	for len(order) > 0 && len(found) < maxMeasures {
		at := 0
		for i := range order {
			if slices.Compare(before(order[i]), before(order[at])) < 0 {
				at = i
			}
		}
		key := order[at]
		order = slices.Delete(order, at, at+1)
		// More than a few measures only where a device would be left out.
		if len(found) >= suggestedMeasures && !slices.ContainsFunc(named[key], func(one suggested) bool { return !covered[one.DeviceUUID] }) {
			continue
		}
		members := slices.DeleteFunc(slices.Clone(named[key]), func(one suggested) bool { return used[one.Reading] })
		if len(members) == 0 {
			continue
		}
		first := members[0]
		if first.kind != kindState && first.unit != "" {
			for _, one := range readings {
				taken := slices.ContainsFunc(members, func(other suggested) bool { return other.DeviceUUID == one.DeviceUUID })
				if !taken && !used[one.Reading] && one.kind == first.kind && one.unit == first.unit && one.settable == first.settable && makes[one.DeviceUUID] != makes[first.DeviceUUID] {
					members = append(members, one)
				}
			}
		}
		if total+len(members) > maxReadings {
			continue
		}
		total += len(members)
		name := first.label
		if utf8.RuneCountInString(name) > maxName {
			name = string([]rune(name)[:maxName])
		}
		measure := foundMeasure{Measure: Measure{ID: "m" + strconv.Itoa(len(found)+1), Name: name, Readings: []Reading{}}, kind: first.kind, unit: first.unit, running: first.running}
		var limit *limitOf
		same := true
		for _, one := range members {
			used[one.Reading], covered[one.DeviceUUID] = true, true
			measure.Readings = append(measure.Readings, one.Reading)
			if set, has := limits[one.Reading]; has {
				same = same && (limit == nil || *limit == set)
				limit = &set
			}
		}
		if first.kind == kindNumber && limit != nil && same {
			measure.Limit, measure.above = &Limit{Value: limit.value, SetBy: "person"}, limit.above
		}
		found = append(found, measure)
	}

	return found
}

// choicesOf asks about each make that has several readings a measure could have.
func choicesOf(found []foundMeasure, readings []suggested, makes map[string]Make) []Choice {
	choices, used := []Choice{}, map[Reading]string{}
	for _, measure := range found {
		for _, reading := range measure.Readings {
			used[reading] = measure.ID
		}
	}
	for _, measure := range found {
		asked := map[string]int{}
		for _, reading := range measure.Readings {
			made := makes[reading.DeviceUUID]
			if at, seen := asked[made.UUID]; seen {
				if at >= 0 {
					choices[at].DeviceUUIDs = append(choices[at].DeviceUUIDs, reading.DeviceUUID)
				}

				continue
			}
			choice := Choice{Measure: measure.ID, Profile: made, DeviceUUIDs: []string{reading.DeviceUUID}, ParameterUUID: reading.ParameterUUID}
			for _, one := range readings {
				if other := used[one.Reading]; one.DeviceUUID == reading.DeviceUUID && one.kind == measure.kind && one.unit == measure.unit && (other == "" || other == measure.ID) {
					choice.Options = append(choice.Options, Option{one.ParameterUUID, one.label})
				}
			}
			asked[made.UUID] = -1
			if made.UUID != "" && len(choice.Options) > 1 {
				asked[made.UUID] = len(choices)
				choices = append(choices, choice)
			}
		}
	}

	return choices
}

// placesOf are the devices' places as groups. With more places than a report can compare, it
// takes the places above them. Devices in one place, or in none, are not grouped.
func placesOf(ctx context.Context, organization int64, devices []string) ([]Group, error) {
	rows, err := db.Select[struct {
		Device string
		ID     int64
		Name   string
		Above  *string
		Depth  int
	}](ctx, `select d.uuid::text as device, place.id, place.name, parent.name as above, place.depth
		  from public.devices d
		  join public.entity_closure c on c.descendant_id = d.entity_id
		  join public.entities place on place.id = c.ancestor_id
		  left join public.entities parent on parent.id = place.parent_id
		 where d.organization_id = ? and d.uuid = any(?::uuid[]) order by array_position(?::uuid[], d.uuid), place.depth desc`, organization, devices, devices)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	deepest := 0
	for _, row := range rows {
		deepest = max(deepest, row.Depth)
	}
	for ; deepest >= 0; deepest-- {
		groups, at, above, placed := []Group{}, map[int64]int{}, []*string{}, map[string]bool{}
		for _, row := range rows {
			if row.Depth > deepest || placed[row.Device] {
				continue
			}
			placed[row.Device] = true
			index, seen := at[row.ID]
			if !seen {
				index = len(groups)
				at[row.ID] = index
				groups, above = append(groups, Group{ID: "g" + strconv.Itoa(index+1), Name: row.Name}), append(above, row.Above)
			}
			groups[index].DeviceUUIDs = append(groups[index].DeviceUUIDs, row.Device)
		}
		if len(groups) < 2 {
			return nil, nil
		}
		if len(groups) <= maxGroups {
			return distinctly(groups, above), nil
		}
	}

	return nil, nil
}

// distinctly names places that are named the same with the place they are in.
func distinctly(groups []Group, above []*string) []Group {
	names := map[string]int{}
	for _, group := range groups {
		names[group.Name]++
	}
	for i := range groups {
		name := groups[i].Name
		if names[name] > 1 && above[i] != nil {
			name = *above[i] + ", " + name
		}
		if runes := []rune(name); len(runes) > maxName {
			name = string(runes[:maxName])
		}
		groups[i].Name = name
	}

	return groups
}

// headline is the figure that says most of a measure.
func (m foundMeasure) headline() string {
	switch {
	case m.kind == kindCounter:
		return "total"
	case m.kind == kindState && m.running != "":
		return timeIn + m.running
	case m.kind == kindState:
		return "changes"
	}

	return "average"
}

// beyond is the time on the wrong side of the measure's limit.
func (m foundMeasure) beyond() string {
	if m.above {
		return "time_above"
	}

	return "time_below"
}

// pagesFor are the pages of a starter, each only where there is something to show on it.
func pagesFor(starter string, definition *Definition, found []foundMeasure) []Page {
	pages, rows := []Page{}, "devices"
	add := func(component string, page Page) {
		page.ID, page.Component = "p"+strconv.Itoa(len(pages)+1), component
		pages = append(pages, page)
	}
	if len(definition.Groups) > 1 {
		rows = "groups"
	}
	alerts := func() {
		show := "list"
		if len(definition.Groups) > 1 {
			show = "groups"
		}
		add(alertsPage, Page{Alerts: &Alerts{Show: show, Most: defaultListed}})
	}
	trend := func() {
		at := slices.IndexFunc(found, func(one foundMeasure) bool { return one.kind != kindState })
		if at < 0 {
			return
		}
		shown := &Trend{Measure: found[at].ID, Bucket: "1d", Series: []*Of{nil}, Compared: true}
		if found[at].kind == kindNumber {
			// A number has a line for each device.
			shown.Series = nil
			for _, reading := range found[at].Readings[:min(len(found[at].Readings), maxSeries)] {
				shown.Series = append(shown.Series, &Of{Device: &reading.DeviceUUID})
			}
			shown.Compared = len(shown.Series) == 1
		} else if len(definition.Groups) > 1 && len(definition.Groups) <= maxSeries {
			// Beside each other, so that the group that stands out is seen.
			shown.Series, shown.Compared = nil, false
			for _, group := range definition.Groups {
				shown.Series = append(shown.Series, &Of{Group: &group.ID})
			}
		}
		add(trendPage, Page{Trend: shown})
	}
	times := func(one foundMeasure, figure string) {
		add(timesPage, Page{Times: &Times{Measure: one.ID, Figure: figure, Rows: rows, When: rows == "devices" && len(one.Readings) <= maxTimedRows}})
	}
	switch starter {
	case forManagement:
		figures, compared := &Figures{}, &Comparison{Draw: "bars", Rows: rows, OrderBy: &Order{Target: true}, Combined: true}
		for _, one := range found[:min(len(found), maxFigures, maxColumns)] {
			figures.Items = append(figures.Items, Figure{Measure: one.ID, Figure: one.headline()})
			compared.Columns = append(compared.Columns, Column{Measure: one.ID, Figure: one.headline()})
		}
		if len(found) == 1 {
			switch found[0].kind {
			case kindCounter:
				figures.Items = append(figures.Items, Figure{Measure: found[0].ID, Figure: "per_day"})
			case kindNumber:
				figures.Items = append(figures.Items, Figure{Measure: found[0].ID, Figure: "highest"})
			}
		}
		add(figuresPage, Page{Figures: figures})
		if len(definition.devices()) > 1 {
			add(comparisonPage, Page{Comparison: compared})
		}
		trend()
		alerts()
		add(actionsPage, Page{})
	case forMaintenance:
		alerts()
		trend()
		for _, one := range found {
			switch {
			case one.kind == kindState && one.running != "":
				times(one, one.headline())
			case one.Limit != nil:
				times(one, one.beyond())
			}
		}
		add(actionsPage, Page{})
	case forLimits:
		figures := &Figures{}
		for _, one := range found {
			switch {
			case one.Limit != nil:
				times(one, one.beyond())
			case one.kind == kindNumber && len(figures.Items) < maxFigures:
				figures.Items = append(figures.Items, Figure{Measure: one.ID, Figure: "highest"}, Figure{Measure: one.ID, Figure: "lowest"})
			}
		}
		if len(figures.Items) > 0 {
			add(figuresPage, Page{Figures: figures})
		}
		alerts()
	}

	return pages
}
