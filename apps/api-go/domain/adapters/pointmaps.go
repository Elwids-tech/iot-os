package adapters

import (
	"strconv"
	"strings"
	"unicode"

	"go.laravel.com/web"

	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Building a point map (spec 038 US3; spec 041, Part 13j): equipment like one mapped,
// and readings suggested from the server's points (PointMapController::similar,
// ::suggest, with PointMaps::suggest and ::commandPoints).

// sampleMs is PointMaps::SAMPLE_MS: how often a suggested reading is sampled.
const sampleMs = 10_000

// SimilarEquipment answers POST .../adapter-connections/{connection}/nodes/similar:
// equipment like one mapped, by its declared type, by matching point names or by a tag
// pattern (FR-022).
func SimilarEquipment(r *web.Request) *web.Response {
	connection, refused := connectionAllowed(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"equipment", "required|array"}, {"equipment.node", "nullable|string|max:4200"},
		{"equipment.path", "required|array|min:1|max:32"}, {"equipment.path.*.namespace_uri", "required|string|max:512"}, {"equipment.path.*.name", "required|string|max:512"},
		{"points", "required|array|min:1|max:500"}, {"points.*.key", "required|string|max:255"}, {"points.*.name", "required_unless:by,pattern|nullable|string|max:512"},
		{"points.*.pattern", "required_if:by,pattern|nullable|string|max:512"},
		{"by", "required|in:type,names,pattern"}, {"root", "nullable|string|max:4200"},
	}); invalid.Any() {
		return invalid.Response()
	}
	equipment := fields.Values["equipment"]
	node, refused := address(get(equipment, "node"))
	if refused != nil {
		return refused
	}
	// What validate() keeps of the path: each step's ruled keys only.
	path := php.List{}
	for _, step := range list(get(equipment, "path")) {
		kept := php.NewObject()
		kept.Set("namespace_uri", get(step, "namespace_uri"))
		kept.Set("name", get(step, "name"))
		path = append(path, kept)
	}
	last := path[len(path)-1]
	described := php.NewObject()
	described.Set("node_id", get(node, "node_id"))
	described.Set("namespace_uri", or(get(node, "namespace_uri"), get(last, "namespace_uri")))
	described.Set("path", path)
	points := php.List{}
	for _, point := range list(fields.Values["points"]) {
		// array_filter of key, name and pattern: the nulls left out.
		kept := php.NewObject()
		for _, key := range []string{"key", "name", "pattern"} {
			if value := get(point, key); value != nil {
				kept.Set(key, value)
			}
		}
		points = append(points, kept)
	}
	root, refused := address(fields.Values["root"])
	if refused != nil {
		return refused
	}
	extra := php.NewObject()
	extra.Set("equipment", described)
	extra.Set("points", points)
	extra.Set("by", fields.Values["by"])
	extra.Set("root", root)

	return browsed(r.Context(), connection, "/opcua/similar", extra)
}

// SuggestReadings answers POST .../adapter-connections/{connection}/point-map/suggest:
// the ticked points read once, each one the platform can store suggested as a reading
// (key, name, unit, data type, range, reporting), with what the server lets be written
// of it (FR-023; spec 040).
func SuggestReadings(r *web.Request) *web.Response {
	connection, refused := connectionAllowed(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"points", "required|array|min:1|max:200"}, {"points.*.node", "required|string|max:4200"},
		{"points.*.name", "required|string|max:512"}, {"points.*.display_name", "nullable|string|max:512"},
	}); invalid.Any() {
		return invalid.Response()
	}
	asked := list(fields.Values["points"])
	addresses := php.List{}
	for _, point := range asked {
		at, refused := address(get(point, "node"))
		if refused != nil {
			return refused
		}
		addresses = append(addresses, at)
	}
	extra := php.NewObject()
	extra.Set("points", addresses)
	result, refused, err := callConnection(r.Context(), connection, "/opcua/read", extra)
	if refused != nil || err != nil {
		return answered(refused, err)
	}
	read := list(get(result, "points"))
	points := []*php.Object{}
	notStored := php.List{}
	for i, point := range asked {
		var value php.Value = php.NewObject()
		if i < len(read) && read[i] != nil {
			value = read[i]
		}
		if storable, _ := get(value, "storable").(bool); !storable {
			reason := php.NewObject()
			reason.Set("node", get(point, "node"))
			reason.Set("name", get(point, "name"))
			reason.Set("reason", or(get(value, "not_storable"), "The platform cannot store this point."))
			notStored = append(notStored, reason)

			continue
		}
		// [...$value, 'name' => ..., 'display_name' => ...]
		suggested := spread(value)
		suggested.Set("name", get(point, "name"))
		suggested.Set("display_name", or(get(point, "display_name"), get(point, "name")))
		points = append(points, suggested)
	}
	readings := suggestReadings(points)
	out := php.NewObject()
	out.Set("readings", readings)
	out.Set("refused", notStored)
	out.Set("command_points", commandPoints(points, readings))

	return data(out)
}

// suggestReadings is PointMaps::suggest: a reading for each point, keyed from its
// name (a vendor tag in capitals, "ZN-T", becomes zn_t), each key once.
func suggestReadings(points []*php.Object) php.List {
	taken := map[string]bool{}
	readings := php.List{}
	for _, point := range points {
		name := text(or(get(point, "display_name"), get(point, "name")))
		words := nonAlphanumeric(text(get(point, "name")))
		if words == "" || words == "0" {
			words = "reading"
		}
		if strings.IndexFunc(words, func(r rune) bool { return r >= 'a' && r <= 'z' }) < 0 {
			words = strings.ToLower(words)
		}
		base := laravelSnake(words)
		if base == "" || base[0] < 'a' || base[0] > 'z' {
			base = "reading_" + base
		}
		key := base
		for n := 2; taken[key]; n++ {
			key = base + "_" + strconv.Itoa(n)
		}
		taken[key] = true
		kind := "number"
		if written, isText := get(point, "data_type").(string); isText && (written == "number" || written == "boolean" || written == "state" || written == "text") {
			kind = written
		}
		limits := rangeOf(get(point, "range"))
		deadband := php.NewObject()
		if kind == "number" && limits != nil {
			deadband.Set("kind", "percent")
			deadband.Set("value", php.Float(0.5))
		} else {
			deadband.Set("kind", "none")
			deadband.Set("value", php.Int(0))
		}
		reading := php.NewObject()
		reading.Set("key", key)
		reading.Set("name", php.Limit(upperFirst(strings.ReplaceAll(name, "_", " ")), 120))
		reading.Set("data_type", kind)
		var unit php.Value
		if kind == "number" {
			unit = get(point, "unit")
		}
		reading.Set("unit", unit)
		if limits != nil {
			reading.Set("range", limits)
		}
		report := php.NewObject()
		report.Set("sample_ms", php.Int(sampleMs))
		report.Set("deadband", deadband)
		reading.Set("report", report)
		readings = append(readings, reading)
	}

	return readings
}

// commandPoints is PointMaps::commandPoints: by reading key, what the server allows of
// the point it was suggested from.
func commandPoints(points []*php.Object, readings php.List) *php.Object {
	out := php.NewObject()
	for i, reading := range readings {
		var point php.Value = php.NewObject()
		if i < len(points) {
			point = points[i]
		}
		out.Set(text(get(reading, "key")), commandPoint(point, text(get(reading, "data_type"))))
	}

	return out
}

// commandPoint is PointMaps::commandPoint: whether a point may be written (text never
// is), and the limits or states a command starts from.
func commandPoint(point php.Value, kind string) *php.Object {
	writable, _ := get(point, "writable").(bool)
	out := php.NewObject()
	out.Set("writable", writable && kind != "text")
	var limits php.Value
	if kind == "number" {
		if found := rangeOf(get(point, "range")); found != nil {
			limits = found
		}
	}
	out.Set("limits", limits)
	var states php.Value
	if kind == "state" {
		if _, isArray := php.ObjectOf(get(point, "states")); isArray {
			states = list(get(point, "states"))
		}
	}
	out.Set("states", states)

	return out
}

// rangeOf is a point's range when it is two numbers, the second above the first, as
// floats; nil otherwise.
func rangeOf(value php.Value) php.List {
	pair := list(value)
	if _, isArray := php.ObjectOf(value); !isArray || len(pair) != 2 {
		return nil
	}
	low, lowIs := floatOf(pair[0])
	high, highIs := floatOf(pair[1])
	if !lowIs || !highIs || !(high > low) {
		return nil
	}

	return php.List{php.Float(low), php.Float(high)}
}

// floatOf is a JSON number as a float.
func floatOf(value php.Value) (float64, bool) {
	switch value := value.(type) {
	case php.Int:
		return float64(value), true
	case php.Float:
		return float64(value), true
	}

	return 0, false
}

// nonAlphanumeric is `preg_replace('/[^A-Za-z0-9]+/', ' ', $text)`.
func nonAlphanumeric(written string) string {
	var out strings.Builder
	gap := false
	for _, c := range []byte(written) {
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			out.WriteByte(c)
			gap = false
		} else if !gap {
			out.WriteByte(' ')
			gap = true
		}
	}

	return out.String()
}

// laravelSnake is Str::snake: a value all in lower case as it is; else each word's
// first letter raised, the spaces taken out, an underscore put before each capital but
// the first, and all lowered.
func laravelSnake(value string) string {
	lower := value != ""
	for _, c := range value {
		if c < 'a' || c > 'z' {
			lower = false

			break
		}
	}
	if lower {
		return value
	}
	var joined []rune
	start := true
	for _, c := range value {
		if unicode.IsSpace(c) {
			start = true

			continue
		}
		if start {
			c = unicode.ToUpper(c)
			start = false
		}
		joined = append(joined, c)
	}
	var out strings.Builder
	for i, c := range joined {
		if i > 0 && unicode.IsUpper(c) {
			out.WriteByte('_')
		}
		out.WriteRune(unicode.ToLower(c))
	}

	return out.String()
}

// upperFirst is Str::ucfirst.
func upperFirst(value string) string {
	for i, c := range value {
		return string(unicode.ToUpper(c)) + value[i+len(string(c)):]
	}

	return value
}
