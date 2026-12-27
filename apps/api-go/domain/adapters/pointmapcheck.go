package adapters

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/web"

	"app/support/api"
	"app/support/contracts"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// A point map held to its contract and its rules (PointMaps::validate, ::problems;
// spec 038 US3, spec 040), and the command points of one (PointMaps::commandPointsOf;
// spec 041, Part 13i).

// pointMapSchema is PointMaps::SCHEMA.
const pointMapSchema = "pointmaps/v1/point-map.v1.schema.json"

// pointMapRules is PointMaps::RULES: what each rule says.
var pointMapRules = map[string]string{
	"duplicate_reading_key":    "Two readings have the same key.",
	"duplicate_source_id":      "Two equipment items have the same path.",
	"unknown_reading":          "This names a reading the map does not have.",
	"overridden_and_missing":   "A reading cannot be both overridden and missing.",
	"mixed_addressing":         "Use tag patterns for every reading or for none.",
	"scaled_command":           "A command point is written as the server holds it: remove the scale and offset.",
	"limits_reversed":          "The limits run from the lowest value to the highest.",
	"unknown_state_reading":    "This names a reading the map does not have.",
	"automatic_outside_limits": "The automatic value must be one that may be sent.",
	"not_writable":             "The server does not let this point be written, so it cannot be a command.",
	"limits_wider":             "The limits cannot be wider than the server's.",
	"states_unknown":           "The server does not have every state this point may be set to.",
}

// pointMapProblem is a rule a map breaks, and where (a JSON pointer).
type pointMapProblem struct {
	Rule string
	At   string
}

// validatePointMap is PointMaps::validate: the schema's violations, or else the rules'
// problems, as field errors under source.point_map (one each); nil when there are none.
func validatePointMap(ctx context.Context, pointMap php.Value) (*api.Invalid, error) {
	schema, err := contracts.Load(settings.From(ctx).ContractsPath, pointMapSchema)
	if err != nil {
		return nil, err
	}
	invalid := &api.Invalid{}
	for _, violation := range schema.Validate(pointMap) {
		field := "source.point_map" + strings.ReplaceAll(violation.InstanceLocation, "/", ".")
		if !invalid.Has(field) {
			invalid.Add(field, where(pointMap, violation.InstanceLocation)+schemaMessage(violation.Keyword, violation.Missing))
		}
	}
	if !invalid.Any() {
		for _, problem := range pointMapProblems(pointMap, nil) {
			field := "source.point_map" + strings.ReplaceAll(problem.At, "/", ".")
			if !invalid.Has(field) {
				invalid.Add(field, where(pointMap, problem.At)+pointMapRules[problem.Rule])
			}
		}
	}
	if !invalid.Any() {
		return nil, nil
	}

	return invalid, nil
}

var wherePlace = regexp.MustCompile(`^/(readings|equipment)/(\d+)`)

// where is PointMaps::where: "Reading 2 (flow): " for a place in a reading or an
// equipment item, "" elsewhere.
func where(pointMap php.Value, pointer string) string {
	found := wherePlace.FindStringSubmatch(pointer)
	if found == nil {
		return ""
	}
	index, _ := strconv.Atoi(found[2])
	item := get(get(pointMap, found[1]), strconv.Itoa(index))
	label, field := "Equipment ", "display_name"
	if found[1] == "readings" {
		label, field = "Reading ", "key"
	}
	out := label + strconv.Itoa(index+1)
	if name, isText := get(item, field).(string); isText && name != "" {
		out += " (" + name + ")"
	}

	return out + ": "
}

// schemaMessage is PointMaps::schemaMessage.
func schemaMessage(keyword string, missing []string) string {
	switch keyword {
	case "required":
		return "Missing " + strings.Join(missing, ", ") + "."
	case "pattern":
		return "This is not in the expected form."
	case "minItems":
		return "Add at least one."
	case "maxItems":
		return "There are too many."
	case "minimum", "maximum":
		return "This is out of range."
	case "enum", "const":
		return "This is not one of the allowed values."
	case "type":
		return "This has the wrong type."
	case "additionalProperties":
		return "This has a field the point map does not have."
	}

	return "This is not a valid point map."
}

// pointMapProblems is PointMaps::problems: the rules no schema states, against what the
// server says of each reading's point (by reading key) when that is known. The map is
// one the schema passed.
func pointMapProblems(pointMap php.Value, server *php.Object) []pointMapProblem {
	var found []pointMapProblem
	readings := list(get(pointMap, "readings"))
	var keys []php.Value
	for i, reading := range readings {
		key := get(reading, "key")
		if containsStrict(keys, key) {
			found = append(found, pointMapProblem{"duplicate_reading_key", "/readings/" + strconv.Itoa(i) + "/key"})
		}
		keys = append(keys, key)
	}
	patterned := make([]bool, len(readings))
	some, all := false, true
	for i, reading := range readings {
		for _, segment := range list(get(get(reading, "address"), "relative_path")) {
			if object, isArray := php.ObjectOf(segment); isArray {
				if _, has := object.Get("pattern"); has {
					patterned[i] = true
				}
			}
		}
		some = some || patterned[i]
		all = all && patterned[i]
	}
	if some && !all {
		for i := range patterned {
			if patterned[i] != patterned[0] {
				found = append(found, pointMapProblem{"mixed_addressing", "/readings/" + strconv.Itoa(i) + "/address/relative_path"})

				break
			}
		}
	}
	for i, reading := range readings {
		var point php.Value
		if server != nil {
			point, _ = server.Get(text(get(reading, "key")))
		}
		found = append(found, commandProblems(reading, i, keys, point)...)
	}
	var sources []php.Value
	for i, equipment := range list(get(pointMap, "equipment")) {
		at := "/equipment/" + strconv.Itoa(i)
		source := get(equipment, "source_id")
		if containsStrict(sources, source) {
			found = append(found, pointMapProblem{"duplicate_source_id", at + "/source_id"})
		}
		sources = append(sources, source)
		missing := list(get(equipment, "missing"))
		if overrides, isArray := php.ObjectOf(get(equipment, "overrides")); isArray {
			for _, key := range overrides.Keys {
				if !containsStrict(keys, arrayKey(key)) {
					found = append(found, pointMapProblem{"unknown_reading", at + "/overrides/" + key})
				} else if containsStrict(missing, arrayKey(key)) {
					found = append(found, pointMapProblem{"overridden_and_missing", at + "/overrides/" + key})
				}
			}
		}
		for position, key := range missing {
			if !containsStrict(keys, key) {
				found = append(found, pointMapProblem{"unknown_reading", at + "/missing/" + strconv.Itoa(position)})
			}
		}
	}

	return found
}

// commandProblems is PointMaps::commandProblems: a command point's rules, against the
// map and against what the server says of the point when that is known.
func commandProblems(reading php.Value, index int, keys []php.Value, point php.Value) []pointMapProblem {
	command, isArray := php.ObjectOf(get(reading, "command"))
	if !isArray {
		return nil
	}
	at := "/readings/" + strconv.Itoa(index) + "/command"
	var found []pointMapProblem
	if !looseEquals(or(get(reading, "scale"), php.Int(1)), php.Int(1)) || !looseEquals(or(get(reading, "offset"), php.Int(0)), php.Int(0)) {
		found = append(found, pointMapProblem{"scaled_command", at})
	}
	limits, _ := command.Get("limits")
	states, _ := command.Get("states")
	limitList := list(limits)
	hasLimits := rules.Truthy(limits)
	if hasLimits && !lessThan(limitList, 0, 1) {
		found = append(found, pointMapProblem{"limits_reversed", at + "/limits"})
	}
	if stateKey, has := command.Get("state_key"); has && !containsStrict(keys, stateKey) {
		found = append(found, pointMapProblem{"unknown_state_reading", at + "/state_key"})
	}
	if override, _ := command.Get("override"); override != nil {
		automatic := get(override, "automatic")
		value, isNumber := floatOf(automatic)
		allowed := false
		switch text(get(reading, "data_type")) {
		case "boolean":
			_, allowed = automatic.(bool)
		case "state":
			allowed = isNumber && containsLoose(list(states), automatic)
		default:
			if isNumber && hasLimits && len(limitList) >= 2 {
				low, _ := floatOf(limitList[0])
				high, _ := floatOf(limitList[1])
				allowed = low <= value && value <= high
			}
		}
		if !allowed {
			found = append(found, pointMapProblem{"automatic_outside_limits", at + "/override/automatic"})
		}
	}
	if point == nil {
		return found
	}
	if writable, _ := get(point, "writable").(bool); !writable {
		return append(found, pointMapProblem{"not_writable", at})
	}
	served := get(point, "range")
	if hasLimits && rules.Truthy(served) {
		servedList := list(served)
		if len(limitList) >= 2 && len(servedList) >= 2 {
			low, _ := floatOf(limitList[0])
			high, _ := floatOf(limitList[1])
			from, _ := floatOf(servedList[0])
			to, _ := floatOf(servedList[1])
			if low < from || high > to {
				found = append(found, pointMapProblem{"limits_wider", at + "/limits"})
			}
		}
	}
	labels := get(point, "states")
	if rules.Truthy(states) && labels != nil {
		served := list(labels)
		for _, state := range list(states) {
			// A number that the server gives no state is null in its list.
			if value, _ := floatOf(state); value >= float64(len(served)) || served[int(value)] == nil {
				found = append(found, pointMapProblem{"states_unknown", at + "/states"})

				break
			}
		}
	}

	return found
}

// lessThan is `$list[$a] < $list[$b]` of two numbers.
func lessThan(values php.List, a, b int) bool {
	if len(values) <= b {
		return false
	}
	x, _ := floatOf(values[a])
	y, _ := floatOf(values[b])

	return x < y
}

// containsStrict is in_array(..., true) of JSON values that are strings, numbers,
// booleans or null.
func containsStrict(values []php.Value, value php.Value) bool {
	for _, one := range values {
		if one == value {
			return true
		}
	}

	return false
}

// containsLoose is in_array(..., false) of a number among numbers.
func containsLoose(values php.List, value php.Value) bool {
	for _, one := range values {
		if looseEquals(one, value) {
			return true
		}
	}

	return false
}

// looseEquals is `==` of a number and a number (else strict).
func looseEquals(a, b php.Value) bool {
	x, aNumber := floatOf(a)
	y, bNumber := floatOf(b)
	if aNumber && bNumber {
		return x == y
	}

	return a == b
}

// arrayKey is an array key as PHP holds it: a decimal integer's text becomes an int.
func arrayKey(key string) php.Value {
	if php.IntegerKey(key) {
		n, _ := strconv.ParseInt(key, 10, 64)

		return php.Int(n)
	}

	return key
}

// PointMapCommandPoints answers POST .../adapter-connections/{connection}/point-map/
// command-points: by reading key, what the server allows of each reading's point on
// the first equipment, and the connection's write sign-in (spec 040).
func PointMapCommandPoints(r *web.Request) *web.Response {
	connection, refused := connectionAllowed(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"point_map", "required|array"}}); invalid.Any() {
		return invalid.Response()
	}
	points, refused, err := commandPointsOf(r.Context(), connection, fields.Values["point_map"])
	if refused != nil || err != nil {
		return answered(refused, err)
	}
	writeSecrets, err := openArray(r.Context(), connection.WriteSecrets)
	if err != nil {
		return failed(err)
	}
	write, err := writeView(r.Context(), connection, writeSecrets)
	if err != nil {
		return failed(err)
	}
	out := php.NewObject()
	out.Set("command_points", points)
	out.Set("write", write)

	return data(out)
}

// commandPointsOf is PointMaps::commandPointsOf: the map held to its contract and rules,
// then, by reading key, what the server allows of each reading's point on the first
// equipment (null where it has no such point).
func commandPointsOf(ctx context.Context, connection *connectionRow, pointMap php.Value) (*php.Object, *web.Response, error) {
	checked, refused, err := firstEquipment(ctx, connection, pointMap)
	if refused != nil || err != nil {
		return nil, refused, err
	}
	rows := map[string]php.Value{}
	for _, row := range checked {
		rows[text(get(row, "key"))] = row
	}
	points := php.NewObject()
	for _, reading := range list(get(pointMap, "readings")) {
		key := text(get(reading, "key"))
		row, found := rows[key]
		if !found || !rules.Truthy(row) || get(row, "data_type") == nil {
			points.Set(key, nil)

			continue
		}
		points.Set(key, commandPoint(row, text(get(reading, "data_type"))))
	}

	return points, nil, nil
}

// firstEquipment is what the server says of each reading's point on the map's first
// equipment, the map held to its contract and rules first.
func firstEquipment(ctx context.Context, connection *connectionRow, pointMap php.Value) (php.List, *web.Response, error) {
	invalid, err := validatePointMap(ctx, pointMap)
	if err != nil {
		return nil, nil, err
	}
	if invalid != nil {
		return nil, invalid.Response(), nil
	}
	readings := php.List{}
	for _, reading := range list(get(pointMap, "readings")) {
		kept, _ := php.ObjectOf(reading)
		kept.Delete("command")
		readings = append(readings, php.Array(kept))
	}
	first, _ := php.ObjectOf(get(get(pointMap, "equipment"), "0"))
	first.Delete("missing")
	probe := spread(pointMap)
	probe.Set("readings", readings)
	probe.Set("equipment", php.List{php.Array(first)})
	extra := php.NewObject()
	extra.Set("point_map", probe)
	result, refused, err := callConnection(ctx, connection, "/opcua/check", extra)
	if refused != nil || err != nil {
		return nil, refused, err
	}

	return list(get(get(get(result, "equipment"), "0"), "readings")), nil, nil
}
