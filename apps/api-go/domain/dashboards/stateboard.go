package dashboards

import (
	"strconv"
	"strings"

	"app/support/php"
	"app/support/rules"
)

// A State history panel's layouts (spec 051, ADR-077): its timelines, a board with a row for
// each reading, or a wall with a tile for each, for a screen across the room. Both need to
// know which values count as running, because sensors differ.

const (
	// MaxBoardReadings is how many readings a board or a wall shows.
	MaxBoardReadings = 30
	boardLayouts     = "board,wall"
	boardPeriods     = "dashboard,today,7d,month"
	boardOrders      = "attention,fixed"
	boardTextSizes   = "normal,large"
)

// StateLayouts, BoardOrders, BoardTextSizes and BoardPeriods are what the settings of the
// same names take, the usual one first.
func StateLayouts() []string {
	return append([]string{"timeline"}, strings.Split(boardLayouts, ",")...)
}
func BoardOrders() []string    { return strings.Split(boardOrders, ",") }
func BoardTextSizes() []string { return strings.Split(boardTextSizes, ",") }
func BoardPeriods() []string   { return strings.Split(boardPeriods, ",") }

// boardDefaults are what a board does without a setting; as for a Stat, the absent key.
var boardDefaults = map[string]string{"layout": "timeline", "order": "attention", "text_size": "normal", "period": "dashboard"}

// boarded is whether a State history panel shows its readings on a board or a wall.
func boarded(config *php.Object) bool {
	return isOneOf(get(config, "layout"), strings.Split(boardLayouts, ",")...)
}

// checkBoard settles how a State history panel lays its readings out. A panel without a
// layout keeps the timelines and nothing of what only a board uses.
func checkBoard(path string, config, sources *php.Object, devices map[string]boardDevice) *refused {
	for key, usual := range boardDefaults {
		if rules.String(get(config, key)) == usual || !boarded(config) {
			config.Delete(key)
		}
	}
	board := boarded(config)
	if get(config, "layout") == "wall" {
		// Tiles keep their places, so that people find them again, and say what is so now.
		config.Delete("order")
		config.Delete("period")
	}
	if !board {
		for _, si := range sources.Keys {
			source, _ := php.ObjectOf(sources.Values[si])
			source.Delete("running_values")
			sources.Set(si, source)
		}

		return nil
	}
	if period := get(config, "period"); period != nil && !isOneOf(period, BoardPeriods()...) {
		return &refused{path + ".config.period", "A board shows the dashboard's period, today, 7 days or this month."}
	}
	if len(sources.Keys) > MaxBoardReadings {
		return &refused{path + ".config.sources", "A board shows up to " + strconv.Itoa(MaxBoardReadings) + " readings."}
	}
	for _, si := range sources.Keys {
		source, _ := php.ObjectOf(sources.Values[si])
		at := path + ".config.sources." + si + ".running_values"
		if problem := checkRunning(at, source, devices[rules.String(get(source, "device_uuid"))].parameter(rules.String(get(source, "parameter_uuid")))); problem != nil {
			return problem
		}
		sources.Set(si, source)
	}

	return nil
}

// checkRunning checks which values of a reading count as running. What the profile says, or
// on, is the absent key.
func checkRunning(path string, source, parameter *php.Object) *refused {
	boolean := get(source, "data_type") == "boolean"
	given := listOf(get(source, "running_values"))
	usual := UsualRunning(parameter)
	if len(given) == 0 {
		source.Delete("running_values")
		if len(usual) == 0 {
			return &refused{path, "Choose which values of " + rules.String(get(source, "label")) + " count as running."}
		}

		return nil
	}
	if boolean && len(given) > 1 {
		return &refused{path, "Choose on or off as running, not both."}
	}
	if problem := checkStateValues(path, "", given, boolean, "Choose On (true) or Off (false) as running.", "Name each running value once."); problem != nil {
		return problem
	}
	if boolean && given[0] == true {
		source.Delete("running_values")
	}

	return nil
}

// checkStateValues checks that values are states of a reading, each named once: true or
// false of an on/off reading, text of the others.
func checkStateValues(path, field string, given php.List, boolean bool, onBoolean, twice string) *refused {
	seen := map[string]bool{}
	for i, one := range given {
		at, value := path+"."+strconv.Itoa(i), one
		if field != "" {
			entry, _ := php.ObjectOf(one)
			at, value = at+"."+field, get(entry, field)
		}
		_, isBool := value.(bool)
		if isBool != boolean {
			if boolean {
				return &refused{at, onBoolean}
			}

			return &refused{at, "Enter the state value as text."}
		}
		if key := rules.String(value); seen[key] {
			return &refused{at, twice}
		} else {
			seen[key] = true
		}
	}

	return nil
}

// checkLabels checks what a panel calls a reading's states. The profile's own names win, so
// these stand where it has none.
func checkLabels(path string, source *php.Object) *refused {
	given := listOf(get(source, "state_labels"))
	source.Delete("state_labels")
	kept := php.List{}
	for _, one := range given {
		entry, _ := php.ObjectOf(one)
		if label := phpTrim(rules.String(get(entry, "label"))); label != "" {
			kept = append(kept, object("value", get(entry, "value"), "label", label))
		}
	}
	boolean := get(source, "data_type") == "boolean"
	if len(kept) == 0 || !boolean && get(source, "data_type") != "enum" {
		return nil
	}
	if problem := checkStateValues(path+".state_labels", "value", kept, boolean, "Name On (true) or Off (false).", "Name each state once."); problem != nil {
		return problem
	}
	source.Set("state_labels", kept)

	return nil
}

// UsualRunning is what counts as running when a panel does not say: on, or the states the
// profile calls good. None when nothing says it.
func UsualRunning(parameter *php.Object) php.List {
	if get(parameter, "data_type") == "boolean" {
		return php.List{true}
	}
	display, _ := php.ObjectOf(get(parameter, "display"))
	found := php.List{}
	for _, one := range listOf(get(display, "states")) {
		if state, _ := php.ObjectOf(one); get(state, "tone") == "good" {
			found = append(found, get(state, "value"))
		}
	}

	return found
}

func listOf(value php.Value) php.List {
	rows, isArray := php.ObjectOf(value)
	if !isArray {
		return nil
	}
	found := php.List{}
	for _, key := range rows.Keys {
		found = append(found, rows.Values[key])
	}

	return found
}

// boardSize is how large a new board or wall is: the full width, with room for its rows.
func boardSize(layout php.Value, readings int64) (width, height int64) {
	if layout == php.Value("wall") {
		return GridColumns, 30
	}

	// 33 pixels a row and 260 for the rest, in the 28 a grid row and its share of the gap take.
	return GridColumns, min((33*max(readings, 2)+260+27)/28, 45)
}
