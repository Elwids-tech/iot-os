package dashboards

import (
	"context"
	"regexp"
	"slices"
	"sort"
	"strings"

	"app/support/php"
	"app/support/rules"
)

// What someone who edits a panel in words needs to know of it (spec 045): which settings a
// kind of panel takes, the colours by name, the states a reading has, and how panels move
// on the grid.

// PanelTypes are all kinds of panel.
func PanelTypes() []string { return strings.Split(panelTypes, ",") }

// SettingsOf are the settings a kind of panel takes, without what it shows.
func SettingsOf(kind string) []string {
	if kind == "controls" {
		return []string{"columns"}
	}
	var found []string
	for _, key := range panelSettings[kind] {
		switch key {
		case "sources", "workflow_uuid", "location_device_uuids", "geofence_uuid", "devices", "text":
		case "columns":
			// Only controls have cards per row; the others keep the key from before.
		default:
			found = append(found, key)
		}
	}

	return found
}

// SettingOf is a panel's setting as it works: what it is when the document does not name it.
func SettingOf(kind string, config *php.Object, name string) php.Value {
	if value, set := config.Get(name); set {
		return value
	}
	if kind == "state_history" {
		// The timelines have no other settings, and a wall has a fixed order and shows what is so now.
		if usual, known := boardDefaults[name]; known && (name == "layout" || boarded(config)) && !((name == "order" || name == "period") && get(config, "layout") == "wall") {
			return usual
		}

		return nil
	}
	switch name {
	case "alert_limits", "range_labels", "trend", "show_trails", "show_labels":
		return true
	case "stacked":
		return false
	case "trail_window":
		return "24h"
	case "bucket":
		return "auto"
	case "period":
		return "dashboard"
	case "columns":
		return "auto"
	}
	if preset := PresetOf(get(config, "preset")); name == "compare_limit" && preset != nil {
		return php.Int(int64(preset.Limit))
	}
	if usual, known := statDefaults[name]; known {
		return usual
	}

	return nil
}

/* --------------------------------------------------------------- colours */

// ToneNames are the colours with a meaning, by name. They are the portal's TONE_BANDS
// (contracts/dashboards/v1/panel-suggestions.fixture.json), whose names panels read.
var ToneNames = []string{"good", "info", "warning", "critical", "neutral"}

var tones = map[string]string{"good": "#006133", "info": "#0056cf", "warning": "#844600", "critical": "#be1218", "neutral": NeutralColour}

var hexText = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Colour is a colour given by name or as #rrggbb.
func Colour(text string) (string, bool) {
	text = strings.ToLower(strings.TrimSpace(text))
	if hex, named := tones[text]; named {
		return hex, true
	}

	return text, hexText.MatchString(text)
}

// ColourName is a colour's name when it has one, or else the colour.
func ColourName(colour string) string {
	for _, name := range ToneNames {
		if strings.EqualFold(tones[name], colour) {
			return name
		}
	}

	return colour
}

/* -------------------------------------------------------------- readings */

// Candidates are the readings with what their device's applied profile says of them.
func Candidates(ctx context.Context, organization int64, readings []Reading) ([]Candidate, []Problem, error) {
	return candidatesFor(ctx, organization, readings)
}

// ReadingsOf are the readings the device's applied profile has, by name and kind: never a
// value or when one came.
func ReadingsOf(ctx context.Context, organization int64, device string) (php.List, error) {
	found, err := devicesNumbered(ctx, organization, []string{device})
	if err != nil {
		return nil, err
	}
	readings := php.List{}
	one, known := found[strings.ToLower(device)]
	if !known || one.Profile == nil {
		return readings, nil
	}
	parameters, _ := php.ObjectOf(parametersIn(*one.Profile))
	if parameters == nil {
		return readings, nil
	}
	for _, at := range parameters.Keys {
		listed, _ := php.ObjectOf(parameters.Values[at])
		// Only one the panels can show: of the configuration this device itself runs.
		if parameter := one.parameter(rules.String(get(listed, "uuid"))); parameter != nil {
			readings = append(readings, object("parameter_uuid", get(parameter, "uuid"), "key", get(parameter, "key"), "label", get(parameter, "label"),
				"unit", get(parameter, "unit"), "data_type", get(parameter, "data_type")))
		}
	}

	return readings, nil
}

// Numeric is whether the reading is a number.
func (c Candidate) Numeric() bool { return c.numeric() }

// Label is the reading's name in the profile.
func (c Candidate) Label() string { return rules.String(get(c.Parameter, "label")) }

// Boolean is whether the reading is on or off.
func (c Candidate) Boolean() bool { return get(c.Parameter, "data_type") == "boolean" }

// Settable is whether a command sets the reading: a setpoint, a mode or a switch.
func (c Candidate) Settable() bool { return get(c.Parameter, "accepts_command") == true }

// Stateful is whether the reading is on or off, or one of several states.
func (c Candidate) Stateful() bool { return c.stateful() }

// StateName is what the profile calls a state, or "" when it does not name it.
func (c Candidate) StateName(value php.Value) string {
	for _, one := range listOf(get(c.display(), "states")) {
		if state, _ := php.ObjectOf(one); get(state, "value") == value {
			return phpTrim(rules.String(get(state, "label")))
		}
	}

	return ""
}

// States are the values the profile lists for a reading that is one of several states: the
// allowed ones and the ones it names. None when it lists none.
func (c Candidate) States() []string {
	var found []string
	add := func(value php.Value) {
		if text, isText := value.(string); isText && !slices.Contains(found, text) {
			found = append(found, text)
		}
	}
	each := func(list php.Value, do func(php.Value)) {
		rows, isArray := php.ObjectOf(list)
		if !isArray {
			return
		}
		for _, key := range rows.Keys {
			do(rows.Values[key])
		}
	}
	validation, _ := php.ObjectOf(get(c.Parameter, "validation"))
	rule, _ := php.ObjectOf(get(validation, "rule"))
	conditions := []*php.Object{rule}
	each(get(rule, "and"), func(one php.Value) {
		node, _ := php.ObjectOf(one)
		conditions = append(conditions, node)
	})
	for _, node := range conditions {
		if operands, isArray := php.ObjectOf(get(node, "in")); isArray && len(operands.Keys) == 2 {
			each(operands.Values[operands.Keys[1]], add)
		}
	}
	each(get(c.display(), "states"), func(one php.Value) {
		state, _ := php.ObjectOf(one)
		add(get(state, "value"))
	})

	return found
}

/* --------------------------------------------------------- moving panels */

// GridColumns is how many columns the computer's grid has.
const GridColumns = 12

// Rect is a panel's place on the computer's grid.
type Rect struct{ X, Y, Width, Height int64 }

// RectOf is where a panel stands on the computer's grid.
func RectOf(layouts php.Value, id string) (Rect, bool) {
	saved, _ := php.ObjectOf(layouts)
	listed, _ := php.ObjectOf(get(saved, "lg"))
	if listed == nil {
		return Rect{}, false
	}
	for _, key := range listed.Keys {
		item, _ := php.ObjectOf(listed.Values[key])
		if rules.String(get(item, "i")) == id {
			return Rect{rules.Whole(get(item, "x")), rules.Whole(get(item, "y")), rules.Whole(get(item, "w")), rules.Whole(get(item, "h"))}, true
		}
	}

	return Rect{}, false
}

// Placement is a panel given a place.
type Placement struct {
	ID string
	To Rect
}

// Arrange gives panels their places in every saved layout, scaled to its columns. Whatever
// they come to stand on goes down, in the order it had.
func Arrange(layouts php.Value, moves []Placement) php.Value {
	saved, _ := php.ObjectOf(layouts)
	if saved == nil || len(moves) == 0 {
		return layouts
	}
	out := php.NewObject()
	for _, breakpoint := range saved.Keys {
		columns := gridColumns[breakpoint]
		if columns == 0 {
			columns = GridColumns
		}
		listed, _ := php.ObjectOf(saved.Values[breakpoint])
		if listed == nil {
			continue
		}
		var there []placed
		for _, key := range listed.Keys {
			item, _ := php.ObjectOf(listed.Values[key])
			there = append(there, placed{rules.String(get(item, "i")), rules.Whole(get(item, "x")), rules.Whole(get(item, "y")), rules.Whole(get(item, "w")), rules.Whole(get(item, "h"))})
		}
		var settled []placed
		down := func(one placed) {
			for i := 0; i < len(settled); i++ {
				if one.meets(settled[i]) {
					one.y, i = settled[i].y+settled[i].h, -1
				}
			}
			settled = append(settled, one)
		}
		for _, move := range moves {
			at := slices.IndexFunc(there, func(p placed) bool { return p.id == move.ID })
			if at < 0 {
				continue
			}
			one := there[at]
			there = slices.Delete(there, at, at+1)
			one.h = move.To.Height
			if columns > 1 {
				one.w = max(1, move.To.Width*columns/GridColumns)
				one.x, one.y = min(columns-one.w, move.To.X*columns/GridColumns), move.To.Y
			}
			down(one)
		}
		sort.SliceStable(there, func(i, j int) bool {
			return there[i].y < there[j].y || there[i].y == there[j].y && there[i].x < there[j].x
		})
		for _, one := range there {
			down(one)
		}
		items := php.List{}
		for _, one := range settled {
			items = append(items, object("i", one.id, "x", php.Int(one.x), "y", php.Int(one.y), "w", php.Int(one.w), "h", php.Int(one.h)))
		}
		out.Set(breakpoint, items)
	}

	return out
}

// Kind is what the reading is when it is compared or put in a report: `number`, `counter` or
// `state`, or "" for a text, which has no figures (domain/devices/comparison.go).
func (c Candidate) Kind() string {
	switch {
	case c.counter():
		return "counter"
	case c.numeric():
		return "number"
	case c.stateful(), c.colour():
		return "state"
	}

	return ""
}

// Unit is the reading's unit, or "".
func (c Candidate) Unit() string { return c.unit() }

// UUID is the reading's own.
func (c Candidate) UUID() string { return strings.ToLower(rules.String(get(c.Parameter, "uuid"))) }
