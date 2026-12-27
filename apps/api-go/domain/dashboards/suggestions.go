package dashboards

import (
	"context"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"app/domain/devices"
	"app/support/php"
	"app/support/rules"
)

// The rules of **Add panel** (spec 045 FR-033): which panels show a set of readings, best
// first, and where a new one goes. The portal has the same in
// apps/portal/src/dashboards/suggest.ts and model.ts, and both read
// contracts/dashboards/v1/panel-suggestions.fixture.json.

// Candidate is a device's reading considered for a panel.
type Candidate struct {
	Device     string
	DeviceName string
	// Parameter is the profile's parameter.
	Parameter *php.Object
	// Writable is whether the applied configuration maps it for commands.
	Writable bool
}

// Suggestion is a kind of panel and why it fits, with its ready-made card or its layout if it
// is one.
type Suggestion struct{ Kind, Reason, Preset, Layout string }

// ParameterPanels are the kinds that show readings, in the order of the gallery.
var ParameterPanels = []string{"status", "gauge", "timeseries", "consumption", "table", "controls", "state_history", "color_history"}

// hintedPanels are the kinds a profile's own hint asks for.
var hintedPanels = map[string]string{"stat": "status", "state": "status", "gauge": "gauge", "meter": "gauge", "timeseries": "timeseries",
	"consumption": "consumption", "state_timeline": "state_history", "table": "table", "color": "color_history", "control": "controls"}

const (
	// MaxCounters is how many counters a consumption panel shows.
	MaxCounters = devices.MaxCounters
	// sideBySide is the most counters whose bars are easy to compare beside each other.
	sideBySide = 4
)

// Stacks is whether a new consumption panel of these readings adds them up: more than a few,
// each of a device of its own. Two counters of one device, such as energy in and out, do not
// add up to anything.
func Stacks(readings []Reading) bool {
	seen := map[string]bool{}
	for _, reading := range readings {
		device := strings.ToLower(reading.Device)
		if seen[device] {
			return false
		}
		seen[device] = true
	}

	return len(readings) > sideBySide
}

func (c Candidate) numeric() bool {
	return isOneOf(get(c.Parameter, "data_type"), "number", "integer")
}

func (c Candidate) stateful() bool {
	return isOneOf(get(c.Parameter, "data_type"), "boolean", "enum")
}

// runs is whether it is known which of its states count as running.
func (c Candidate) runs() bool { return c.stateful() && len(UsualRunning(c.Parameter)) > 0 }

func (c Candidate) counter() bool {
	return get(c.Parameter, "kind") == "counter" && c.numeric()
}

func (c Candidate) unit() string { return rules.String(get(c.Parameter, "unit")) }

func (c Candidate) display() *php.Object {
	display, _ := php.ObjectOf(get(c.Parameter, "display"))

	return display
}

func (c Candidate) colour() bool {
	return get(c.Parameter, "data_type") == "string" && (get(c.Parameter, "format") == "hex_color" || get(c.display(), "widget") == "color")
}

// scale is the scale a gauge gets: the profile's display range, else its validation
// limits, else 0 to 100 for a percentage.
func (c Candidate) scale() (least, most float64, known bool) {
	low, high := validationRange(c.Parameter)
	if c.unit() == "%" {
		if low == nil {
			low = new(float64)
		}
		if high == nil {
			hundred := 100.0
			high = &hundred
		}
	}
	if shown := numberOf(get(c.display(), "min")); shown != nil {
		low = shown
	}
	if shown := numberOf(get(c.display(), "max")); shown != nil {
		high = shown
	}
	if low == nil || high == nil || *high <= *low {
		return 0, 0, false
	}

	return *low, *high, true
}

// numberOf is a number of a JSON document, or nil: text that reads as one is not.
func numberOf(value php.Value) *float64 {
	switch value.(type) {
	case php.Int, php.Float:
	default:
		return nil
	}
	number, _ := rules.Numeric(value)
	if math.IsInf(number, 0) || math.IsNaN(number) {
		return nil
	}

	return &number
}

// validationRange is the least and most a parameter's validation rule lets through.
func validationRange(parameter *php.Object) (low, high *float64) {
	validation, _ := php.ObjectOf(get(parameter, "validation"))
	rule, isObject := php.ObjectOf(get(validation, "rule"))
	if !isObject {
		return nil, nil
	}
	conditions := []php.Value{rule}
	if all, isList := php.ObjectOf(get(rule, "and")); isList {
		conditions = nil
		for _, key := range all.Keys {
			conditions = append(conditions, all.Values[key])
		}
	}
	for _, condition := range conditions {
		node, _ := php.ObjectOf(condition)
		for _, operator := range []string{">=", "<="} {
			operands, _ := php.ObjectOf(get(node, operator))
			if operands == nil || len(operands.Keys) != 2 {
				continue
			}
			variable, _ := php.ObjectOf(operands.Values[operands.Keys[0]])
			limit := numberOf(operands.Values[operands.Keys[1]])
			if get(variable, "var") != "value" || limit == nil {
				continue
			}
			if operator == ">=" {
				low = limit
			} else {
				high = limit
			}
		}
	}

	return low, high
}

func readingsOf(candidates []Candidate) []Reading {
	readings := make([]Reading, len(candidates))
	for i, candidate := range candidates {
		readings[i] = Reading{Device: candidate.Device, Parameter: rules.String(get(candidate.Parameter, "uuid"))}
	}

	return readings
}

func every(candidates []Candidate, is func(Candidate) bool) bool {
	return !slices.ContainsFunc(candidates, func(c Candidate) bool { return !is(c) })
}

func oneUnit(candidates []Candidate) bool {
	return every(candidates, func(c Candidate) bool { return c.unit() == candidates[0].unit() })
}

// Incompatible is why a kind of panel cannot show these readings, or "" when it can.
func Incompatible(kind string, candidates []Candidate) string {
	if !slices.Contains(ParameterPanels, kind) {
		return "Configured without device parameters."
	}
	if len(candidates) == 0 {
		return ""
	}
	switch kind {
	case "gauge":
		if !every(candidates, Candidate.numeric) {
			return "Needs numeric parameters."
		}
		if len(candidates) > 4 {
			return "Shows up to 4 parameters."
		}
	case "timeseries":
		if !every(candidates, Candidate.numeric) {
			return "Needs numeric parameters."
		}
		if !oneUnit(candidates) {
			return "Needs parameters with one unit."
		}
	case "consumption":
		if !every(candidates, Candidate.counter) {
			return "Needs counter parameters."
		}
		if len(candidates) > MaxCounters {
			return "Shows up to " + strconv.Itoa(MaxCounters) + " counters."
		}
		if !oneUnit(candidates) {
			return "Needs parameters with one unit."
		}
	case "state_history":
		if !every(candidates, Candidate.stateful) {
			return "Needs boolean or enum parameters."
		}
	case "color_history":
		if !every(candidates, Candidate.colour) {
			return "Needs colour parameters."
		}
	case "controls":
		if !every(candidates, func(c Candidate) bool { return c.Writable }) {
			return "Needs writable parameters."
		}
	}

	return ""
}

// Suggest are the kinds of panel for these readings, best first: a single reading's own
// hint wins, then what its type, kind, unit and range say.
func Suggest(candidates []Candidate) []Suggestion {
	if len(candidates) == 0 {
		return nil
	}
	var ranked []Suggestion
	add := func(kind, reason string) {
		if !slices.ContainsFunc(ranked, func(s Suggestion) bool { return s.Kind == kind && s.Preset == "" && s.Layout == "" }) && Incompatible(kind, candidates) == "" {
			ranked = append(ranked, Suggestion{Kind: kind, Reason: reason})
		}
	}
	if preset := presetFor(candidates); preset != nil {
		ranked = append(ranked, Suggestion{Kind: "status", Preset: preset.Name, Reason: preset.Reason})
	}
	single := len(candidates) == 1
	// Several readings that are running or not fit one board, whatever else they can do.
	onBoard := !single && len(candidates) <= MaxBoardReadings && every(candidates, Candidate.runs)
	if onBoard {
		ranked = append(ranked, Suggestion{Kind: "state_history", Layout: "board", Reason: "Which are running, for how long, and the share of the time."})
	}
	either := func(one, several string) string {
		if single {
			return one
		}

		return several
	}
	if single {
		hint, _ := get(candidates[0].display(), "visualization").(string)
		if kind := hintedPanels[hint]; kind != "" {
			add(kind, "Suggested by the device profile.")
		}
	}
	if every(candidates, func(c Candidate) bool { return c.Writable }) {
		add("controls", either("Writable, so it can be changed from the dashboard.", "All writable, so they can be changed from the dashboard."))
	}
	switch {
	case every(candidates, Candidate.colour):
		add("status", "Shows the current colour.")
		add("color_history", "Shows colour changes over time.")
	case every(candidates, Candidate.stateful):
		add("status", either("Shows the current state with its label.", "Shows each current state with its label."))
		add("state_history", "Shows time spent in each state.")
		if onBoard {
			ranked = append(ranked, Suggestion{Kind: "state_history", Layout: "wall", Reason: "Large tiles in fixed places, for a TV."})
		}
	case every(candidates, Candidate.numeric):
		counters := every(candidates, Candidate.counter)
		ranged := every(candidates, func(c Candidate) bool { _, _, known := c.scale(); return known })
		// Running totals read best as usage per period, with meter resets handled.
		if counters {
			several := "Compares usage per period, with meter resets handled."
			if Stacks(readingsOf(candidates)) {
				several = "Adds up usage per period and lists each counter’s, with meter resets handled."
			}
			add("consumption", either("Usage per hour, day or month, with meter resets handled.", several))
		}
		if single {
			if ranged && !counters {
				least, most, _ := candidates[0].scale()
				add("gauge", strings.TrimRight("Profile range "+plainNumber(least)+"–"+plainNumber(most)+" "+candidates[0].unit(), " ")+".")
			}
			now := "Shows the current value and how fresh it is."
			if counters {
				now = "Shows the running total now."
			}
			add("status", now)
			add("timeseries", "Follows the dashboard time range.")
		} else {
			add("timeseries", "One unit, so a single chart compares them.")
			add("status", "Shows each current value.")
			if ranged && oneUnit(candidates) && !counters {
				add("gauge", "Ranges come from the profile.")
			}
		}
	}
	add("table", "Lists every value in rows.")
	add("status", "Shows each current value.")

	return ranked
}

func plainNumber(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }

/* ------------------------------------------------------ where a panel goes */

// newPanelRows is a new panel's height: 12 of the grid's rows.
const newPanelRows = 12

type placed struct {
	id         string
	x, y, w, h int64
}

func (p placed) meets(o placed) bool {
	return p.x < o.x+o.w && p.x+p.w > o.x && p.y < o.y+o.h && p.y+p.h > o.y
}

// Place gives each new panel a place in every saved layout: half the width unless its kind is
// made for another size, in the first gap, or with bottom under everything.
func Place(layouts php.Value, panels []*php.Object, bottom bool) *php.Object {
	saved, _ := php.ObjectOf(layouts)
	if saved == nil || len(saved.Keys) == 0 {
		saved = php.NewObject()
		saved.Set("lg", php.List{})
	}
	out := php.NewObject()
	for _, breakpoint := range saved.Keys {
		columns := gridColumns[breakpoint]
		if columns == 0 {
			columns = 12
		}
		items := php.List{}
		var there []placed
		if listed, _ := php.ObjectOf(saved.Values[breakpoint]); listed != nil {
			for _, key := range listed.Keys {
				items = append(items, listed.Values[key])
				item, _ := php.ObjectOf(listed.Values[key])
				there = append(there, placed{rules.String(get(item, "i")), rules.Whole(get(item, "x")), rules.Whole(get(item, "y")), rules.Whole(get(item, "w")), rules.Whole(get(item, "h"))})
			}
		}
		for _, panel := range panels {
			width, height := sizeOf(panel)
			one := placed{id: rules.String(get(panel, "id")), w: max(1, columns*width/GridColumns), h: height}
			if bottom {
				one.under(there, columns)
			} else {
				one.fit(there, columns)
			}
			there = append(there, one)
			item := php.NewObject()
			item.Set("i", one.id)
			item.Set("x", php.Int(one.x))
			item.Set("y", php.Int(one.y))
			item.Set("w", php.Int(one.w))
			item.Set("h", php.Int(one.h))
			items = append(items, item)
		}
		out.Set(breakpoint, items)
	}

	return out
}

// under is under the lowest panel, so that the grid keeps it at the bottom.
func (p *placed) under(there []placed, columns int64) {
	if len(there) == 0 {
		return
	}
	lowest := there[0]
	for _, one := range there[1:] {
		if one.y+one.h > lowest.y+lowest.h {
			lowest = one
		}
	}
	p.x, p.y = min(lowest.x, columns-p.w), lowest.y+lowest.h
}

// fit is the first place no other panel is in, from the top and the left.
func (p *placed) fit(there []placed, columns int64) {
	rows := []int64{0}
	for _, one := range there {
		rows = append(rows, one.y+one.h)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i] < rows[j] })
	for _, y := range rows {
		for x := int64(0); x <= columns-p.w; x++ {
			p.x, p.y = x, y
			if !slices.ContainsFunc(there, p.meets) {
				return
			}
		}
	}
}

/* ------------------------------------------------- a panel from readings */

// Ask is a panel asked for by what it shows. Kind is "" for the one the rules suggest.
type Ask struct {
	Kind, Title string
	Readings    []Reading
	Settings    *php.Object
}

// Compose is Build with the kind checked by the rules of Add panel, or chosen by them, and
// the settings a new panel of that kind starts with.
func Compose(ctx context.Context, organization int64, ask Ask) (*php.Object, []Problem, error) {
	candidates, problems, err := candidatesFor(ctx, organization, ask.Readings)
	if err != nil || len(problems) > 0 {
		return nil, problems, err
	}
	kind, preset, layout := ask.Kind, "", ""
	if kind == "" {
		first := Suggest(candidates)[0]
		kind, preset, layout = first.Kind, first.Preset, first.Layout
	} else if why := Incompatible(kind, candidates); why != "" {
		var fitting []string
		for _, one := range Suggest(candidates) {
			if one.Preset == "" && one.Layout == "" {
				fitting = append(fitting, one.Kind)
			}
		}

		return nil, []Problem{{Field: "type", Message: why + " These readings fit: " + strings.Join(fitting, ", ") + "."}}, nil
	}
	settings := php.NewObject()
	if preset != "" {
		settings.Set("preset", preset)
	}
	if layout != "" {
		settings.Set("layout", layout)
	}
	switch kind {
	case "controls":
		settings.Set("columns", "auto")
	case "consumption":
		settings.Set("bucket", "auto")
		settings.Set("period", "dashboard")
		if Stacks(ask.Readings) {
			settings.Set("stacked", true)
		}
	case "gauge":
		least, most, known := 0.0, 100.0, false
		for _, candidate := range candidates {
			if low, high, has := candidate.scale(); has {
				if !known {
					least, most, known = low, high, true
				}
				least, most = min(least, low), max(most, high)
			}
		}
		settings.Set("min", php.Float(least))
		settings.Set("max", php.Float(most))
	}
	if ask.Settings != nil {
		for _, key := range ask.Settings.Keys {
			settings.Set(key, ask.Settings.Values[key])
		}
	}

	return Build(ctx, organization, kind, ask.Title, ask.Readings, settings)
}

// candidatesFor are the readings with what their device's profile says of them.
func candidatesFor(ctx context.Context, organization int64, readings []Reading) ([]Candidate, []Problem, error) {
	uuids := make([]string, 0, len(readings))
	for _, reading := range readings {
		uuids = append(uuids, reading.Device)
	}
	devices, err := devicesNumbered(ctx, organization, uuids)
	if err != nil {
		return nil, nil, err
	}
	var candidates []Candidate
	var problems []Problem
	for i, reading := range readings {
		device := devices[strings.ToLower(reading.Device)]
		parameter := device.parameter(strings.ToLower(reading.Parameter))
		if parameter == nil {
			problems = append(problems, Problem{Field: "readings." + strconv.Itoa(i), Message: "Choose a reading the device's applied profile has, from get_device_health."})

			continue
		}
		candidates = append(candidates, Candidate{Device: device.UUID, DeviceName: device.Name, Parameter: parameter, Writable: device.commands(parameter)})
	}

	return candidates, problems, nil
}
