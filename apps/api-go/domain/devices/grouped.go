package devices

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/support/php"
)

// Figures of groups of devices: by place, profile, tag or device, or of the things a person named
// (spec 046, FR-051 to FR-054, ADR-084). It works on what was read for each device and combines it
// as a report does (Combine), so a line has one total in a conversation, a report and an agent's
// answer. Nothing is left out or counted twice without the answer saying so.

const (
	byPlaces   = "places"
	byProfiles = "profiles"
	byTags     = "tags"
	byDevices  = "devices"
	byNamed    = "named"

	// maxGroupsShown is how many groups an answer has, before the rest is one.
	maxGroupsShown = 30
)

// Why a device is not in the figures. Other reasons are those of a PeriodReading's problem.
const (
	whyNoReadings = "no_readings"
	whyOtherUnit  = "other_unit"
	whyNoFitting  = "no_fitting_reading"
	whyNoPlace    = "no_place"
)

// placedReading is one reading of a device, where it is, and what it was in both periods.
type placedReading struct {
	device      *plantDevice
	reading     plantReading
	at          *place
	now, before *PeriodReading
}

// read is whether there are readings in either period.
func (r *placedReading) read() bool {
	return r.now.HasReadings() || r.before != nil && r.before.HasReadings()
}

// group is one row of an answer.
type group struct {
	place *place
	// kind says what a group without a place is: profile, tag or device.
	kind, uuid, name string
	has              func(*placedReading) bool
}

func (g *group) about() (key string, value php.Value) {
	switch {
	case g.place != nil:
		return "place", g.place.short()
	case g.uuid != "":
		return g.kind, pairs("uuid", g.uuid, "name", g.name)
	}

	return g.kind, g.name
}

func (g *group) called() string {
	if g.place != nil {
		return g.place.Name
	}

	return g.name
}

// groupsFor are the groups a question makes of the places and devices it is about. nested is
// whether places of the level stand inside others of it, which are then part of the outer one.
func (w *within) groupsFor(by, level string, items []*placedReading) (groups []*group, nested bool) {
	ofPlace := func(at *place) *group {
		covered := w.plant.covers(at.ID)

		return &group{place: at, has: func(item *placedReading) bool { return item.at != nil && covered[item.at.ID] }}
	}
	ofDevice := func(device *plantDevice) *group {
		return &group{kind: "device", uuid: device.UUID, name: device.Name, has: func(item *placedReading) bool { return item.device == device }}
	}
	switch by {
	case byNamed:
		for _, at := range w.places {
			groups = append(groups, ofPlace(at))
		}
		for _, device := range w.devices {
			groups = append(groups, ofDevice(device))
		}
	case byPlaces:
		var at []*place
		at, nested = w.placesAt(level)
		for _, one := range at {
			groups = append(groups, ofPlace(one))
		}
	case byDevices:
		seen := map[*plantDevice]bool{}
		for _, item := range items {
			if !seen[item.device] {
				seen[item.device] = true
				groups = append(groups, ofDevice(item.device))
			}
		}
	case byProfiles:
		seen := map[string]bool{}
		for _, item := range items {
			if of := item.device; of.ProfileUUID != "" && !seen[of.ProfileUUID] {
				seen[of.ProfileUUID] = true
				groups = append(groups, &group{kind: "profile", uuid: of.ProfileUUID, name: of.ProfileName,
					has: func(item *placedReading) bool { return item.device.ProfileUUID == of.ProfileUUID }})
			}
		}
	case byTags:
		seen := map[string]bool{}
		for _, item := range items {
			for _, tag := range item.device.Tags {
				if !seen[tag] {
					seen[tag] = true
					groups = append(groups, &group{kind: "tag", name: tag, has: func(item *placedReading) bool { return slices.Contains(item.device.Tags, tag) }})
				}
			}
		}
	}

	return groups, nested
}

// placesAt are the places that are groups: those directly below what is asked about, or every
// one of a type.
func (w *within) placesAt(level string) (found []*place, nested bool) {
	add := func(one *place) {
		if !slices.Contains(found, one) {
			found = append(found, one)
		}
	}
	if level == "" {
		if len(w.places) == 0 {
			return w.plant.directlyBelow(0), false
		}
		for _, at := range w.places {
			for _, one := range w.plant.directlyBelow(at.ID) {
				add(one)
			}
		}

		return found, false
	}
	for _, one := range w.plant.places {
		if one.TypeUUID != level || len(w.places) > 0 && !w.covered[one.ID] {
			continue
		}
		if w.insideAnother(one, level) {
			nested = true

			continue
		}
		add(one)
	}
	slices.SortFunc(found, func(a, b *place) int { return cmp.Compare(a.Path, b.Path) })

	return found, nested
}

func (w *within) insideAnother(one *place, level string) bool {
	for at := one.ParentID; at != nil; {
		above := w.plant.places[*at]
		if above == nil {
			return false
		}
		if above.TypeUUID == level && (len(w.places) == 0 || w.covered[above.ID]) {
			return true
		}
		at = above.ParentID
	}

	return false
}

/* ------------------------------------------------------------ main meters */

// mainMeter is a counter that stands above others, with what they measured. Several at one place
// are one entry: together they supply what is below.
type mainMeter struct {
	at    *place
	items []*placedReading
	below []*placedReading
}

// mainShare is how much of what the meters below measured a main meter measures at least, in
// percent. It measures all of it, less what the meters are off by. A machine that hangs at the
// line, beside cells with meters of their own, measures less.
const mainShare = 90

// mainMeters finds the counters at a place that have others at places below it and measured at
// least what those did. below holds the nearest ones: a line's own main meter, and not also the
// machines behind it. others are the counters that stand above some and measured less, so they
// contain none of them.
func (p *plant) mainMeters(items []*placedReading, together func(*placedReading) bool) (found []*mainMeter, others []*placedReading) {
	covers, standing := map[int64]map[int64]bool{}, map[int64][]*placedReading{}
	var at []*place
	for _, item := range items {
		if item.at == nil || !item.read() {
			continue
		}
		if covers[item.at.ID] == nil {
			covers[item.at.ID] = p.covers(item.at.ID)
			at = append(at, item.at)
		}
		standing[item.at.ID] = append(standing[item.at.ID], item)
	}
	above := func(one, other *place) bool {
		return one != other && covers[one.ID][other.ID] && !covers[other.ID][one.ID]
	}
	below := map[*place][]*place{}
	for _, one := range at {
		for _, other := range at {
			if above(one, other) {
				below[one] = append(below[one], other)
			}
		}
	}
	// From the lowest up: whether a line has a main meter says what the plant's is set against.
	upwards := slices.Clone(at)
	slices.SortStableFunc(upwards, func(a, b *place) int { return cmp.Compare(len(below[a]), len(below[b])) })
	mains := map[*place]*mainMeter{}
	for _, one := range upwards {
		main := &mainMeter{at: one}
		for _, item := range standing[one.ID] {
			if !together(item) {
				main.items = append(main.items, item)
			}
		}
		if len(below[one]) == 0 || len(main.items) == 0 {
			continue
		}
		for _, other := range below[one] {
			if slices.ContainsFunc(below[one], func(between *place) bool { return mains[between] != nil && above(between, other) }) {
				continue
			}
			main.below = append(main.below, standing[other.ID]...)
		}
		if !main.measuresThemAll() {
			others = append(others, main.items...)

			continue
		}
		mains[one] = main
		found = append(found, main)
	}
	slices.SortStableFunc(found, func(a, b *mainMeter) int { return cmp.Compare(a.at.Path, b.at.Path) })

	return found, others
}

// measuresThemAll is whether the meters measured, in one of the periods, at least what those
// below them did. Without a period that says so either way they may be main meters, and stay out
// of the sum.
func (m *mainMeter) measuresThemAll() bool {
	decided := false
	for _, of := range []func(*placedReading) *PeriodReading{
		func(item *placedReading) *PeriodReading { return item.now }, func(item *placedReading) *PeriodReading { return item.before },
	} {
		own, below := 0.0, 0.0
		for _, item := range m.items {
			if part := of(item); part != nil && !part.empty() && part.Covered > 0 {
				// One that was silent for half of the month measured about twice as much.
				own += part.increase() * 100 / min(part.Covered, 100)
			}
		}
		for _, item := range m.below {
			if part := of(item); part != nil {
				below += part.increase()
			}
		}
		if own == 0 || below <= 0 {
			continue
		}
		if own*100 >= below*mainShare {
			return true
		}
		decided = true
	}

	return !decided
}

// increase is what a counter counted.
func (p *PeriodReading) increase() (sum float64) {
	for _, bucket := range p.Buckets {
		sum += bucket.Increase
	}

	return sum
}

/* --------------------------------------------------------------- the answer */

// groupQuestion is what is asked of the readings.
type groupQuestion struct {
	by, level, figure string
	from, to, until   time.Time
	// before is null without another period.
	before *struct{ from, to time.Time }
	// follows is whether the other period ends where this one begins.
	follows bool
	zone    *time.Location
	limit   *float64
	// price is what one unit costs, for the figure cost.
	price    *float64
	currency string
	together []string
}

// ofOneDevice is whether the figure cannot be put together from several devices.
func (q *groupQuestion) ofOneDevice() bool {
	return q.figure == "average_above" || q.figure == "average_below"
}

func addsUpGroups(figure string) bool {
	return slices.Contains([]string{"total", "per_day", "cost", "times_above", "changes"}, figure) || isDuration(figure)
}

func isDuration(figure string) bool {
	return figure == "time_above" || figure == "time_below" || strings.HasPrefix(figure, timeIn)
}

func isShare(figure string) bool { return strings.HasPrefix(figure, ShareOf) }

// of is the question's figure of some readings in one period, and for how much of it there are any.
func (q *groupQuestion) of(items []*placedReading, before bool) Combined {
	var parts []*PeriodReading
	for _, item := range items {
		part := item.now
		if before {
			part = item.before
		}
		if part != nil {
			parts = append(parts, part)
		}
	}
	asked := q.figure
	if asked == "per_day" || asked == "cost" {
		asked = "total"
	}
	found := Combine(asked, parts)
	if q.figure == "cost" && found.Value != nil {
		found.Value = new(round(*found.Value*(*q.price), 2))
	}
	if q.figure == "per_day" && found.Value != nil {
		from, to := q.from, q.until
		if before {
			from, to = q.before.from, q.before.to
		}
		found.Value = new(*found.Value / daysOf(from, to, q.zone))
	}

	return found
}

// daysOf is how many days a period has: calendar days, whatever their hours, when it goes from
// midnight to midnight.
func daysOf(from, to time.Time, zone *time.Location) float64 {
	from, to = from.In(zone), to.In(zone)
	midnight := func(at time.Time) time.Time { return time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC) }
	if from.Equal(time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, zone)) && to.Equal(time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, zone)) {
		return midnight(to).Sub(midnight(from)).Hours() / 24
	}

	return max(to.Sub(from).Hours()/24, 1.0/24)
}

// leftOut is a device that is not in the figures, and why.
type leftOut struct {
	device       *plantDevice
	why, message string
}

// answer groups what was read. absent are the devices without a fitting reading or a place.
func (w *within) answer(q *groupQuestion, items []*placedReading, absent []leftOut, moves []placeMove) *php.Object {
	notes := &groupNotes{}
	counted, readingUnit, out := q.counted(items, notes)
	out = append(out, absent...)
	var unit php.Value
	written := ""
	switch {
	case isDuration(q.figure):
		unit, written = "s", ""
	case isShare(q.figure):
		unit, written = "%", "%"
	case q.figure == "times_above" || q.figure == "changes":
	case q.figure == "cost":
		unit, written = q.currency, q.currency
	default:
		unit, written = orNone(readingUnit), readingUnit
	}

	groups, nested := w.groupsFor(q.by, q.level, items)
	if nested {
		notes.add("inside_another", "Places of this kind that are inside another one are part of the outer one.")
	}

	// A main meter that a person named, or that is a group of its own, stays: only the sum is left out.
	var mains []*mainMeter
	overlaps := false
	if len(counted) > 0 && counted[0].reading.Kind == kindCounter {
		var others []*placedReading
		mains, others = w.plant.mainMeters(counted, func(item *placedReading) bool { return slices.Contains(q.together, item.device.UUID) })
		if len(others) > 0 {
			those := devicesOf(others)
			notes.add("not_a_main_meter", namesTogether(those)+verb(those, " stands above other meters and measured less than they did, so it is in the sum and not taken for a main meter.",
				" stand above other meters and measured less than those did, so they are in the sum and not taken for main meters."))
		}
	}
	apart := map[*placedReading]bool{}
	mains = slices.DeleteFunc(mains, func(main *mainMeter) bool {
		if q.by == byNamed && slices.ContainsFunc(main.items, func(item *placedReading) bool { return slices.Contains(w.devices, item.device) }) {
			overlaps = true
			notes.add("main_meter_named", namesTogether(devicesOf(main.items))+" stands above other meters in this answer, so what they measured is in it too and no total is given.")

			return true
		}
		for _, item := range main.items {
			apart[item] = true
		}

		return false
	})
	summed := slices.DeleteFunc(slices.Clone(counted), func(item *placedReading) bool { return apart[item] })

	of, in := make([][]*placedReading, len(groups)), map[*placedReading]int{}
	for i, one := range groups {
		for _, item := range summed {
			if one.has(item) {
				of[i] = append(of[i], item)
				in[item]++
			}
		}
	}
	var twice []*plantDevice
	var here []*placedReading
	for _, item := range summed {
		if in[item] > 1 && !slices.Contains(twice, item.device) {
			twice = append(twice, item.device)
		}
		if in[item] == 0 {
			here = append(here, item)
		}
	}
	whole := len(twice) == 0 && !overlaps

	rows := make([]*groupRow, 0, len(groups))
	empty := []*group{}
	for i, one := range groups {
		if len(of[i]) == 0 {
			empty = append(empty, one)

			continue
		}
		row := q.row(of[i])
		row.group = one
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows, func(a, b *groupRow) int {
		switch {
		case a.now.Value == nil || b.now.Value == nil:
			return cmp.Compare(boolToInt(a.now.Value == nil), boolToInt(b.now.Value == nil))
		case *a.now.Value != *b.now.Value:
			return cmp.Compare(*b.now.Value, *a.now.Value)
		}

		return cmp.Compare(a.group.called(), b.group.called())
	})
	all := q.row(summed)
	if !whole || q.ofOneDevice() {
		all = nil
	}

	listed := php.List{}
	for i, row := range rows {
		if i == maxGroupsShown {
			var rest []*placedReading
			for _, other := range rows[i:] {
				rest = append(rest, other.items...)
			}
			view := pairs("others", php.Int(len(rows)-i))
			q.describe(view, q.row(unique(rest)), all, "The others", written)
			listed = append(listed, view)

			break
		}
		key, about := row.group.about()
		view := pairs(key, about)
		q.describe(view, row, all, row.group.called(), written)
		listed = append(listed, view)
	}

	data := pairs("figure", q.figure, "unit", unit, "from", jsonTime(q.from), "to", jsonTime(q.until), "timezone", q.zone.String())
	if q.before != nil {
		data.Set("compared_from", jsonTime(q.before.from))
		data.Set("compared_to", jsonTime(q.before.to))
	}
	data.Set("groups", listed)
	if all != nil && len(summed) > 0 {
		view := php.NewObject()
		q.describe(view, all, nil, "All of them", written)
		data.Set("together", view)
	}
	if len(here) > 0 {
		view := php.NewObject()
		key, called := "directly_here", "What is directly here"
		if q.by == byTags {
			key, called = "without_a_tag", "The devices without a tag"
		}
		q.describe(view, q.row(here), all, called, written)
		view.Set("names", namesOf(devicesOf(here)))
		data.Set(key, view)
	}
	if len(mains) > 0 {
		data.Set("above_others", q.above(mains))
	}
	if len(twice) > 0 {
		data.Set("in_two_groups", pairs("devices", php.Int(len(twice)), "names", namesOf(twice)))
		notes.add("in_two_groups", namesTogether(twice)+verb(twice, " is", " are")+" in more than one group, so no total is given.")
	}
	if len(empty) > 0 {
		names := php.List{}
		for _, one := range empty[:min(len(empty), maxNamed)] {
			names = append(names, one.called())
		}
		data.Set("groups_without_a_figure", pairs("groups", php.Int(len(empty)), "names", names))
	}
	data.Set("not_in_it", notInIt(out))
	if len(moves) > 0 {
		data.Set("moved", w.moved(items, moves))
	}
	q.warn(summed, notes)
	data.Set("notes", notes.list())

	return data
}

// counted are the readings that the figures are made of: in the unit that most of them have, and
// without those that could not be read. One that was silent stays, as in a report: it lowers what
// the group's readings cover, and what it had in the other period is in that figure.
func (q *groupQuestion) counted(items []*placedReading, notes *groupNotes) (kept []*placedReading, most string, out []leftOut) {
	units := map[string]int{}
	var order []string
	for _, item := range items {
		if item.now.HasReadings() {
			unit := deref(item.now.Unit)
			if units[unit]++; units[unit] == 1 {
				order = append(order, unit)
			}
		}
	}
	for i, unit := range order {
		if i == 0 || units[unit] > units[most] {
			most = unit
		}
	}
	var silent, fresh, changed []*plantDevice
	for _, item := range items {
		switch {
		case item.now.Problem != nil:
			out = append(out, leftOut{item.device, item.now.Problem.Code, item.now.Problem.Message})

			continue
		case item.now.HasReadings() && deref(item.now.Unit) != most:
			said := item.reading.Name + " is in " + deref(item.now.Unit)
			if deref(item.now.Unit) == "" {
				said = item.reading.Name + " has no unit"
			}
			out = append(out, leftOut{item.device, whyOtherUnit, said + ", and the figures are in " + or(most, "no unit") + "."})

			continue
		case !item.now.HasReadings():
			out = append(out, leftOut{device: item.device, why: whyNoReadings})
		}
		kept = append(kept, item)
		if item.before == nil {
			continue
		}
		switch had := item.before.HasReadings(); {
		case had && len(order) > 0 && deref(item.before.Unit) != most:
			item.before = nil
			changed = append(changed, item.device)
		case !had && item.now.HasReadings():
			fresh = append(fresh, item.device)
		case had && !item.now.HasReadings():
			silent = append(silent, item.device)
		}
		if item.before != nil && item.before.Problem != nil {
			item.before = nil
		}
	}
	if len(silent) > 0 {
		notes.add("silent_now", namesTogether(silent)+" had readings in the other period and none in this one, so a part of the difference may be that they are silent.")
	}
	if len(fresh) > 0 {
		notes.add("silent_before", namesTogether(fresh)+" had no readings in the other period, so a part of the difference may be that they are new.")
	}
	if len(changed) > 0 {
		notes.add("unit_changed", "The unit of "+namesTogether(changed)+" changed since the other period, whose figure does not have them.")
	}

	return kept, most, out
}

func or(text, otherwise string) string {
	if text == "" {
		return otherwise
	}

	return text
}

// groupRow is a figure of some readings in both periods.
type groupRow struct {
	group       *group
	items       []*placedReading
	now, before Combined
}

func (q *groupQuestion) row(items []*placedReading) *groupRow {
	row := &groupRow{items: items, now: q.of(items, false)}
	if q.before != nil {
		row.before = q.of(items, true)
	}

	return row
}

// change is by how much a row's figure is more than in the other period.
func (r *groupRow) change() *float64 {
	if r == nil || r.now.Value == nil || r.before.Value == nil {
		return nil
	}

	return new(*r.now.Value - *r.before.Value)
}

// describe writes a row: its figure, its part of the whole, and how it changed.
func (q *groupQuestion) describe(view *php.Object, row, all *groupRow, called, unit string) {
	view.Set("devices", php.Int(len(devicesOf(slices.DeleteFunc(slices.Clone(row.items), func(item *placedReading) bool { return !item.now.HasReadings() })))))
	q.value(view, "value", row.now.Value)
	if all != nil && addsUpGroups(q.figure) && row.now.Value != nil && all.now.Value != nil && *all.now.Value > 0 {
		view.Set("share_percent", figureValue(new(round(*row.now.Value / *all.now.Value * 100, 1))))
	}
	if q.before != nil {
		q.value(view, "compared", row.before.Value)
		if change := row.change(); change != nil {
			q.value(view, "difference", change)
			if percent := q.percent(row); percent != nil {
				view.Set("difference_percent", figureValue(percent))
			}
			view.Set("difference_in_words", q.inWords(called, row, unit))
			if whole := all.change(); addsUpGroups(q.figure) && whole != nil && tidy(*whole) != 0 {
				view.Set("part_of_change_percent", figureValue(new(round(*change / *whole * 100, 1))))
			}
		}
	}
	view.Set("covered_percent", php.Float(round(row.now.Covered, 1)))
}

// value sets a figure, a time in words too.
func (q *groupQuestion) value(view *php.Object, key string, value *float64) {
	view.Set(key, figureValue(value))
	if isDuration(q.figure) && value != nil {
		view.Set(key+"_text", durationText(*value))
	}
}

// percent is by how much of the figure before it changed. A temperature has no such part, since
// its scale does not begin at nothing.
func (q *groupQuestion) percent(row *groupRow) *float64 {
	if isShare(q.figure) || !addsUpGroups(q.figure) && q.figure != "highest_bucket" && q.figure != "lowest_bucket" || *row.before.Value == 0 {
		return nil
	}

	return new(round(*row.change()/math.Abs(*row.before.Value)*100, 1))
}

func (q *groupQuestion) inWords(called string, row *groupRow, unit string) string {
	change := *row.change()
	size := digitsOf(math.Abs(change))
	switch {
	case isDuration(q.figure):
		size = durationText(math.Abs(change))
	case isShare(q.figure):
		size = digitsOf(round(math.Abs(change), 1)) + " percentage points"
	case unit == "%":
		size += "%"
	case unit != "":
		size += " " + unit
	}
	if percent := q.percent(row); percent != nil {
		size += " (" + strconv.FormatFloat(math.Abs(*percent), 'f', -1, 64) + "%)"
	}
	period := "the other period"
	if q.follows {
		period = "the period before"
	}
	used := q.figure == "total" || q.figure == "per_day"
	way := []string{"lower", "higher"}
	if addsUpGroups(q.figure) {
		way = []string{"less", "more"}
	}
	switch {
	case tidy(change) == 0:
		return called + ": the same as in " + period
	case used:
		if q.figure == "per_day" {
			period += ", for each day"
		}

		return called + " used " + size + " " + way[boolToInt(change > 0)] + " than in " + period
	}

	return called + ": " + size + " " + way[boolToInt(change > 0)] + " than in " + period
}

// digitsOf writes a value with commas between thousands.
func digitsOf(value float64) string {
	value = tidy(value)
	if value >= 1000 {
		value = math.Round(value)
	}
	text := strconv.FormatFloat(value, 'f', -1, 64)
	whole, rest, has := strings.Cut(text, ".")
	for at := len(whole) - 3; at > 0; at -= 3 {
		whole = whole[:at] + "," + whole[at:]
	}
	if has {
		return whole + "." + rest
	}

	return whole
}

// above says what each main meter measured beside the meters below it.
func (q *groupQuestion) above(mains []*mainMeter) php.List {
	listed := php.List{}
	for _, main := range mains[:min(len(mains), maxGroupsShown)] {
		own, below := q.row(main.items), q.row(main.below)
		names := php.List{}
		for _, device := range devicesOf(main.items) {
			names = append(names, device.short())
		}
		view := pairs("devices", names, "place", main.at.Path, "value", figureValue(own.now.Value), "measured_below", figureValue(below.now.Value),
			"meters_below", php.Int(len(main.below)))
		if own.now.Value != nil && below.now.Value != nil {
			view.Set("difference", figureValue(new(*own.now.Value-*below.now.Value)))
		}
		if q.before != nil {
			view.Set("compared", figureValue(own.before.Value))
		}
		listed = append(listed, view)
	}

	return listed
}

// notInIt counts what is not in the figures by why, and names the first of each.
func notInIt(out []leftOut) php.List {
	order := []string{whyNoReadings, whyOtherUnit, whyNoPlace, whyNoFitting}
	by := map[string][]leftOut{}
	for _, one := range out {
		if !slices.Contains(order, one.why) {
			// What went wrong is said first.
			order = slices.Insert(order, 0, one.why)
		}
		by[one.why] = append(by[one.why], one)
	}
	listed := php.List{}
	for _, why := range order {
		if len(by[why]) == 0 {
			continue
		}
		devices := make([]*plantDevice, len(by[why]))
		for i, one := range by[why] {
			devices[i] = one.device
		}
		view := pairs("why", why, "devices", php.Int(len(devices)), "names", namesOf(devices))
		if message := by[why][0].message; message != "" {
			view.Set("first", message)
		}
		listed = append(listed, view)
	}

	return listed
}

// moved names what came to its place during the period.
func (w *within) moved(items []*placedReading, moves []placeMove) php.List {
	listed := php.List{}
	for _, move := range moves {
		at := slices.IndexFunc(items, func(item *placedReading) bool { return item.device.ID == move.Device })
		if at < 0 || len(listed) == maxNamed {
			continue
		}
		var now php.Value
		if items[at].at != nil {
			now = items[at].at.Path
		}
		listed = append(listed, pairs("device", items[at].device.short(), "from", optional(move.From), "to", now, "at", jsonTime(move.At)))
	}

	return listed
}

/* ------------------------------------------------------------------- notes */

type groupNotes struct{ listed []*php.Object }

func (n *groupNotes) add(code, message string) {
	n.listed = append(n.listed, pairs("code", code, "message", message))
}

func (n *groupNotes) list() php.List {
	list := php.List{}
	for _, one := range n.listed {
		list = append(list, one)
	}

	return list
}

// warn says what a reader must know before trusting the figures.
func (q *groupQuestion) warn(items []*placedReading, notes *groupNotes) {
	var little, shortened, across, uneven, otherDays []*plantDevice
	days := q.figure == "highest_bucket" || q.figure == "lowest_bucket"
	for _, item := range items {
		for i, part := range []*PeriodReading{item.now, item.before} {
			// One without any is named with the devices that are not in it.
			if part == nil || !part.HasReadings() {
				continue
			}
			if part.Covered < lowCoverage {
				little = append(little, item.device)
			}
			if part.Shortened() {
				shortened = append(shortened, item.device)
			}
			if part.AcrossStart() || part.AcrossEnd() && (i == 1 || !q.until.Before(q.to)) {
				across = append(across, item.device)
			}
			if q.figure == "average" && part.AveragesDiffer() {
				uneven = append(uneven, item.device)
			}
			if days && part.OwnTimezone != q.zone.String() {
				otherDays = append(otherDays, item.device)
			}
		}
	}
	say := func(code string, devices []*plantDevice, message string) {
		if devices = unique(devices); len(devices) > 0 {
			notes.add(code, strings.ReplaceAll(message, "{}", namesTogether(devices)))
		}
	}
	say("low_coverage", little, "Readings for less than 90% of a period, so a figure may not cover all of it: {}.")
	say("range_shortened", shortened, "Readings are no longer kept for all of a period: {}.")
	say("after_a_gap", across, "Silent when a period began or ended, so a part of one period's use may be counted in the other: {}.")
	say("averages_differ", uneven, "These do not report at an even pace, so the average of the readings differs from the average over time: {}.")
	say("other_days", otherDays, "Days are those of "+q.zone.String()+". On their own pages, the days of these start at another moment: {}.")
	if q.until.Before(q.to) {
		notes.add("period_not_over", "The period has not ended. The figures go up to "+jsonTime(q.until)+".")
	}
}

// namesTogether names devices in a sentence: the first five, and how many more.
func namesTogether(devices []*plantDevice) string {
	const most = 5
	names := make([]string, 0, most)
	for _, device := range devices[:min(len(devices), most)] {
		names = append(names, device.Name)
	}
	text := strings.Join(names, ", ")
	if left := len(devices) - most; left > 0 {
		return text + " and " + strconv.Itoa(left) + " more"
	}
	if last := strings.LastIndex(text, ", "); last > 0 && len(names) > 1 {
		return text[:last] + " and " + text[last+2:]
	}

	return text
}

func verb(devices []*plantDevice, one, several string) string {
	if len(devices) == 1 {
		return one
	}

	return several
}

func devicesOf(items []*placedReading) []*plantDevice {
	devices := make([]*plantDevice, len(items))
	for i, item := range items {
		devices[i] = item.device
	}

	return unique(devices)
}

// unique keeps the first of each.
func unique[T comparable](all []T) []T {
	seen, kept := map[T]bool{}, []T{}
	for _, one := range all {
		if !seen[one] {
			seen[one] = true
			kept = append(kept, one)
		}
	}

	return kept
}

func boolToInt(is bool) int {
	if is {
		return 1
	}

	return 0
}

// sizes are how many of some readings each place directly below has, the largest first.
func (w *within) sizes(items []*placedReading) php.List {
	places, _ := w.placesAt("")
	counts := map[*place]int{}
	for _, at := range places {
		covered := w.plant.covers(at.ID)
		for _, item := range items {
			if item.at != nil && covered[item.at.ID] {
				counts[at]++
			}
		}
	}
	largest := slices.SortedFunc(maps.Keys(counts), func(a, b *place) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a.Path, b.Path))
	})
	listed := php.List{}
	for _, at := range largest[:min(len(largest), maxGroupsShown)] {
		listed = append(listed, pairs("place", at.short(), "readings", php.Int(counts[at])))
	}

	return listed
}
