package devices

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"app/support/php"
	"app/support/rules"
)

// The alert limits of an applied deployment (spec 037): DeploymentGraph::alertLimits,
// each value on one device parameter at which an alert step is raised or cleared. The
// walk goes from every alert step upstream to its conditions, and from each condition
// to the one reading it compares, and gives up on a branch it cannot place exactly on
// the reading's own value axis. contracts/rules/v2/alert-limits.fixture.json holds
// the cases, which the PHP application and the runtime are tested against too.

// alertLimit is one limit, in the order PHP writes it.
type alertLimit struct {
	DeviceUUID    string
	ParameterUUID string
	Role          string
	Operator      string
	Value         php.Value
	Unit          string
	Aggregate     php.Value
	WindowSeconds php.Value
	HeldSeconds   php.Value
	Combined      bool
}

func (l alertLimit) object() *php.Object {
	return pairs("device_uuid", l.DeviceUUID, "parameter_uuid", l.ParameterUUID, "role", l.Role, "operator", l.Operator, "value", l.Value,
		"unit", l.Unit, "aggregate", l.Aggregate, "window_seconds", l.WindowSeconds, "held_seconds", l.HeldSeconds, "combined", l.Combined)
}

// opposite is what a comparison becomes when the alert is raised on its opposite outcome.
var opposite = map[string]string{"gt": "lte", "gte": "lt", "lt": "gte", "lte": "gt"}

// unitScale is the runtime's unit table: family, scale and offset to the family's base.
var unitScale = map[string]struct {
	family        string
	scale, offset float64
}{
	"C": {"temperature", 1.0, 273.15}, "F": {"temperature", 5.0 / 9, 255.3722222222222}, "K": {"temperature", 1.0, 0.0},
	"Pa": {"pressure", 1.0, 0.0}, "kPa": {"pressure", 1000.0, 0.0}, "bar": {"pressure", 100000.0, 0.0},
	"m": {"length", 1.0, 0.0}, "cm": {"length", 0.01, 0.0},
}

// laravelUUID is Str::isUuid's pattern.
var laravelUUID = regexp.MustCompile(`^[\da-fA-F]{8}-[\da-fA-F]{4}-[\da-fA-F]{4}-[\da-fA-F]{4}-[\da-fA-F]{12}$`)

func isLaravelUUID(value php.Value) bool {
	text, isText := value.(string)

	return isText && laravelUUID.MatchString(text)
}

// arrayKey is the key PHP files a value under in an array.
func limitKey(value php.Value) string {
	switch value := value.(type) {
	case string:
		return value
	case php.Int:
		return strconv.FormatInt(int64(value), 10)
	case php.Float:
		return strconv.FormatInt(int64(value), 10)
	case bool:
		if value {
			return "1"
		}

		return "0"
	}

	return ""
}

// phpString is `(string)` of a scalar.
func phpString(value php.Value) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	case php.Int:
		return strconv.FormatInt(int64(value), 10)
	case php.Float:
		return php.FormatFloat(float64(value))
	case bool:
		if value {
			return "1"
		}
	}

	return ""
}

// configOf is `(array) ($node['config'] ?? [])`.
func configOf(node *php.Object) *php.Object {
	if node == nil {
		return php.NewObject()
	}
	config := node.Values["config"]
	if config == nil {
		return php.NewObject()
	}
	if object, isArray := php.ObjectOf(config); isArray {
		return object
	}

	return pairs("0", config)
}

type limitGraph struct {
	nodes    map[string]*php.Object
	order    []string
	inputs   map[string]*[2]string
	bindings map[string]*php.Object
}

// alertLimitsOf is DeploymentGraph::of($definition)->alertLimits().
func alertLimitsOf(definition php.Value) []alertLimit {
	g := limitGraph{nodes: map[string]*php.Object{}, inputs: map[string]*[2]string{}, bindings: map[string]*php.Object{}}
	graph, _ := php.ObjectOf(definition)
	if graph == nil {
		graph = php.NewObject()
	}
	for _, item := range limitValues(graph.Values["nodes"]) {
		node, isArray := php.ObjectOf(item)
		if !isArray {
			continue
		}
		id, idText := node.Values["id"].(string)
		_, typeText := node.Values["type"].(string)
		if !idText || !typeText {
			continue
		}
		key := limitKey(id)
		if _, seen := g.nodes[key]; !seen {
			g.order = append(g.order, key)
		}
		g.nodes[key] = node
	}
	// What feeds each input port. A port fed twice is not a graph the runtime runs.
	for _, item := range limitValues(graph.Values["edges"]) {
		edge, isArray := php.ObjectOf(item)
		if !isArray || edge.Values["source"] == nil || edge.Values["target"] == nil {
			continue
		}
		port := edge.Values["target_port"]
		if port == nil {
			port = "in"
		}
		key := phpString(edge.Values["target"]) + "|" + phpString(port)
		if _, fed := g.inputs[key]; fed {
			g.inputs[key] = nil

			continue
		}
		from := edge.Values["source_port"]
		if from == nil {
			from = "out"
		}
		g.inputs[key] = &[2]string{phpString(edge.Values["source"]), phpString(from)}
	}
	for _, item := range limitValues(graph.Values["bindings"]) {
		binding, isArray := php.ObjectOf(item)
		if !isArray {
			continue
		}
		if role, isText := binding.Values["role"].(string); isText {
			g.bindings[limitKey(role)] = binding
		}
	}
	limits := []alertLimit{}
	seen := map[string]bool{}
	for _, id := range g.order {
		if g.nodes[id].Values["type"] != "action.alert.v1" {
			continue
		}
		for _, limit := range g.conditions(id, "in", false, 0, false, 0) {
			key := string(php.Encode(limit.object()))
			if !seen[key] {
				seen[key] = true
				limits = append(limits, limit)
			}
		}
	}
	sort.SliceStable(limits, func(i, j int) bool { return compareLimits(limits[i], limits[j]) < 0 })

	return limits
}

// arrayValues is the values of `(array) $value` that foreach walks.
func limitValues(value php.Value) []php.Value {
	if value == nil {
		return nil
	}
	if object, isArray := php.ObjectOf(value); isArray {
		values := make([]php.Value, 0, len(object.Keys))
		for _, key := range object.Keys {
			values = append(values, object.Values[key])
		}

		return values
	}

	return []php.Value{value}
}

// compareLimits is `[device, parameter, value, role] <=> [...]`.
func compareLimits(a, b alertLimit) int {
	if c := strings.Compare(a.DeviceUUID, b.DeviceUUID); c != 0 {
		return c
	}
	if c := strings.Compare(a.ParameterUUID, b.ParameterUUID); c != 0 {
		return c
	}
	x, _ := rules.Numeric(a.Value)
	y, _ := rules.Numeric(b.Value)
	if x != y {
		if x < y {
			return -1
		}

		return 1
	}

	return strings.Compare(a.Role, b.Role)
}

// conditions is the limits behind one boolean input, walking upstream.
func (g limitGraph) conditions(target, port string, inverted bool, held int64, combined bool, depth int) []alertLimit {
	from := g.inputs[target+"|"+port]
	if from == nil || depth > 64 {
		return nil
	}
	node := g.nodes[from[0]]
	if node == nil {
		return nil
	}
	config := configOf(node)
	id := limitKey(node.Values["id"])
	up := func(port string, inverted bool, held int64, combined bool) []alertLimit {
		return g.conditions(id, port, inverted, held, combined, depth+1)
	}
	var marks [][3]php.Value
	switch node.Values["type"] {
	case "sustained.v1":
		if !isNumeric(config.Values["seconds"]) {
			return nil
		}

		return up("in", inverted, held+rules.Whole(config.Values["seconds"]), combined)
	case "cooldown.v1":
		return up("in", inverted, held, combined)
	case "boolean.v1":
		// Up to ten inputs; an unconnected one adds nothing.
		found := []alertLimit{}
		for _, port := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
			found = append(found, up(port, inverted, held, true)...)
		}

		return found
	case "branch.v1":
		if from[1] != "true" && from[1] != "false" {
			return nil
		}

		return up("in", inverted != (from[1] == "false"), held, combined)
	case "compare.v1":
		operator, _ := config.Values["operator"].(string)
		if inverted {
			operator = opposite[operator]
		} else if operator != "gt" && operator != "gte" && operator != "lt" && operator != "lte" && operator != "eq" {
			operator = ""
		}
		if operator != "" {
			marks = [][3]php.Value{{"raise", operator, config.Values["value"]}}
		}
	case "hysteresis.v1":
		// On the opposite outcome the alert depends on what happened before, not on one value.
		if !inverted {
			marks = [][3]php.Value{{"raise", "gt", config.Values["activate_above"]}, {"clear", "lt", config.Values["clear_below"]}}
		}
	default:
		return nil
	}
	if len(marks) == 0 {
		return nil
	}
	reading := g.reading(id)
	if reading == nil {
		return nil
	}
	unit := phpString(reading.binding.Values["unit"])
	limits := []alertLimit{}
	for _, mark := range marks {
		var value php.Value
		switch mark[2].(type) {
		case php.Int, php.Float:
			value = inParameterUnit(mark[2], reading.conversions, unit)
		}
		if value == nil {
			return nil
		}
		var heldSeconds php.Value
		if held > 0 {
			heldSeconds = php.Int(held)
		}
		limits = append(limits, alertLimit{
			DeviceUUID: reading.binding.Values["device_uuid"].(string), ParameterUUID: reading.binding.Values["parameter_uuid"].(string),
			Role: mark[0].(string), Operator: mark[1].(string), Value: value, Unit: unit,
			Aggregate: reading.aggregate, WindowSeconds: reading.window, HeldSeconds: heldSeconds, Combined: combined,
		})
	}

	return limits
}

type limitReading struct {
	binding     *php.Object
	aggregate   php.Value
	window      php.Value
	conversions [][2]string
}

// reading is the one reading a condition compares, with at most one window and any
// unit conversions on the way, nearest the condition first; nil when the value is not
// one numeric device parameter on its own axis.
func (g limitGraph) reading(target string) *limitReading {
	port := "in"
	found := limitReading{}
	for depth := 0; depth <= 64; depth++ {
		from := g.inputs[target+"|"+port]
		var node *php.Object
		if from != nil {
			node = g.nodes[from[0]]
		}
		config := configOf(node)
		var kind php.Value
		if node != nil {
			kind = node.Values["type"]
		}
		switch kind {
		case "source.parameter.v1":
			role := config.Values["binding"]
			if role == nil {
				role = ""
			}
			binding := g.bindings[limitKey(role)]
			if binding == nil || binding.Values["data_type"] != "number" || !isLaravelUUID(binding.Values["device_uuid"]) || !isLaravelUUID(binding.Values["parameter_uuid"]) {
				return nil
			}
			found.binding = binding

			return &found
		case "join.v1":
			target, port = limitKey(node.Values["id"]), from[1]
		case "window.v1":
			aggregate, isText := config.Values["aggregate"].(string)
			if found.aggregate != nil || !isText || (aggregate != "average" && aggregate != "min" && aggregate != "max") || !isNumeric(config.Values["duration_seconds"]) {
				return nil
			}
			target, port = limitKey(node.Values["id"]), "in"
			found.aggregate, found.window = aggregate, php.Int(rules.Whole(config.Values["duration_seconds"]))
		case "convert.v1":
			fromUnit, fromText := config.Values["from"].(string)
			toUnit, toText := config.Values["to"].(string)
			if !fromText || !toText {
				return nil
			}
			target, port = limitKey(node.Values["id"]), "in"
			found.conversions = append(found.conversions, [2]string{fromUnit, toUnit})
		default:
			return nil
		}
	}

	return nil
}

// inParameterUnit takes a limit stated after conversions back to the parameter's own
// unit, or nil when a conversion does not start where the one before it ended, or
// from the parameter's unit, or crosses unit families.
func inParameterUnit(value php.Value, conversions [][2]string, unit string) php.Value {
	if len(conversions) == 0 {
		return value
	}
	number, _ := rules.Numeric(value)
	expected := ""
	for i, conversion := range conversions {
		a, knownA := unitScale[conversion[0]]
		b, knownB := unitScale[conversion[1]]
		if !knownA || !knownB || a.family != b.family || (i > 0 && conversion[1] != expected) {
			return nil
		}
		number = (number*b.scale + b.offset - a.offset) / a.scale
		expected = conversion[0]
	}
	if expected != unit || number == 0 {
		if expected == unit {
			return php.Int(0)
		}

		return nil
	}
	rounded := phpRound(number, 9-int(math.Floor(math.Log10(math.Abs(number)))))
	if rounded == math.Trunc(rounded) && math.Abs(rounded) < 1e15 {
		return php.Int(int64(rounded))
	}

	return php.Float(rounded)
}

// phpRound is PHP's round() half away from zero, on the shortest decimal that reads
// back as the value, so 1.005 rounds as the 1.005 it prints.
func phpRound(value float64, places int) float64 {
	if math.IsInf(value, 0) || math.IsNaN(value) || value == 0 {
		return value
	}
	text := strconv.FormatFloat(value, 'f', -1, 64)
	negative := strings.HasPrefix(text, "-")
	text = strings.TrimPrefix(text, "-")
	whole, fraction, _ := strings.Cut(text, ".")
	digits := whole + fraction
	point := len(whole) + places
	if point >= len(digits) {
		return value
	}
	if point < 0 {
		return 0 * value
	}
	kept := []byte(digits[:point])
	if digits[point] >= '5' {
		i := len(kept) - 1
		for ; i >= 0; i-- {
			if kept[i] == '9' {
				kept[i] = '0'

				continue
			}
			kept[i]++

			break
		}
		if i < 0 {
			kept = append([]byte{'1'}, kept...)
		}
	}
	n := len(kept)
	decimal := string(kept) + strings.Repeat("0", max(-places, 0))
	if places > 0 {
		decimal = string(kept[:n-places]) + "." + string(kept[n-places:])
	}
	rounded, _ := strconv.ParseFloat(decimal, 64)
	if negative {
		rounded = -rounded
	}

	return rounded
}
