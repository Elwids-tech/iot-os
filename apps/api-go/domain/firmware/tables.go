// Package firmware builds firmware starters and kits (spec 027) as the PHP
// application's Firmware domain does: a target from firmware/starters/targets.json,
// the SDK copied in, the profiles' metrics as the SDK's C tables, stubs for the field
// side, and for a kit the device's or gateway's connection settings, zipped.
package firmware

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"app/support/php"
)

// The SDK's build limits (IOTOS_MAX_DEVICE_TYPES, IOTOS_MAX_METRICS_PER_TYPE,
// IOTOS_TX_BUFFER).
const (
	maxTypes   = 8
	maxMetrics = 64
	txBuffer   = 4096
)

// datatypes are a parameter's data type as a Sparkplug datatype.
var datatypes = map[string]string{
	"boolean": "Boolean", "integer": "Int64", "number": "Double", "enum": "String",
	"string": "String", "timestamp": "DateTime", "bytes": "Bytes",
}

var cDatatypes = map[string]string{
	"Boolean": "IOTOS_BOOLEAN", "Int64": "IOTOS_INT64", "Double": "IOTOS_DOUBLE",
	"String": "IOTOS_STRING", "DateTime": "IOTOS_DATETIME", "Bytes": "IOTOS_BYTES",
}

// health is the SDK's default gateway health table (iotos_health.h).
var health = [][4]string{
	{"uptime", "Uptime", "Int64", "s"},
	{"connection_type", "Connection type", "String", ""},
	{"signal_strength", "Signal strength", "Double", "dBm"},
	{"firmware_version", "Firmware version", "String", ""},
	{"sdk_version", "SDK version", "String", ""},
	{"devices_configured", "Devices configured", "Int64", ""},
	{"devices_online", "Devices online", "Int64", ""},
	{"reconnects", "Reconnects", "Int64", ""},
}

// metric is one metric a device publishes.
type metric struct {
	Key         string
	Label       string
	Description *string
	Datatype    string
	Unit        *string
	Writable    bool
	EnumValues  []string // nil: not an enum
	Min, Max    php.Value
	// function is the stub's name, set by the field stubs.
	function string
}

// object is the metric as profile JSON writes it.
func (m metric) object() *php.Object {
	out := php.NewObject()
	out.Set("key", m.Key)
	out.Set("label", m.Label)
	out.Set("description", textOrNil(m.Description))
	out.Set("datatype", m.Datatype)
	out.Set("unit", textOrNil(m.Unit))
	out.Set("writable", m.Writable)
	if m.EnumValues == nil {
		out.Set("enum_values", nil)
	} else {
		values := php.List{}
		for _, value := range m.EnumValues {
			values = append(values, value)
		}
		out.Set("enum_values", values)
	}
	out.Set("min", m.Min)
	out.Set("max", m.Max)

	return out
}

func textOrNil(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

// deviceType is a profile, or the default health table, as the starter takes it.
type deviceType struct {
	Code          string
	CIdentifier   string
	Name          string
	Revision      int64
	ArtifactUUID  *string
	Metrics       []metric
	History       *history
	DefaultHealth bool
	IsNode        bool
}

// lookup reads a path of keys from a decoded value.
func lookup(value php.Value, keys ...string) php.Value {
	for _, key := range keys {
		object, isObject := php.ObjectOf(value)
		if !isObject {
			return nil
		}
		value = object.Values[key]
	}

	return value
}

// items are a decoded array's values in order, a list's or an associative array's.
func items(value php.Value) []php.Value {
	switch value := value.(type) {
	case php.List:
		return value
	case *php.Object:
		out := make([]php.Value, 0, len(value.Keys))
		for _, key := range value.Keys {
			out = append(out, value.Values[key])
		}

		return out
	}

	return nil
}

// text is PHP's (string) of a decoded scalar.
func text(value php.Value) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	case bool:
		if value {
			return "1"
		}

		return ""
	case php.Int:
		return strconv.FormatInt(int64(value), 10)
	case php.Float:
		return floatText(float64(value))
	}

	return "Array"
}

// truthy is PHP's (bool) of a decoded value.
func truthy(value php.Value) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != "" && value != "0"
	case php.Int:
		return value != 0
	case php.Float:
		return value != 0
	case php.List:
		return len(value) > 0
	case *php.Object:
		return len(value.Keys) > 0
	}

	return true
}

// integer is PHP's (int) of a decoded scalar.
func integer(value php.Value) int64 {
	switch value := value.(type) {
	case php.Int:
		return int64(value)
	case php.Float:
		return int64(value)
	case bool:
		if value {
			return 1
		}
	case string:
		trimmed := strings.TrimLeft(value, " \t\n\r\v\f")
		end := 0
		for end < len(trimmed) && (trimmed[end] >= '0' && trimmed[end] <= '9' || end == 0 && (trimmed[end] == '-' || trimmed[end] == '+')) {
			end++
		}
		number, _ := strconv.ParseInt(trimmed[:end], 10, 64)

		return number
	}

	return 0
}

// definitionError is MetricTables' InvalidArgumentException: a server error.
type definitionError struct{ message string }

func (e *definitionError) Error() string { return e.message }

// metricsOf is MetricTables::metrics: the parameters that report state and are not
// derived, in the definition's order.
func metricsOf(definition php.Value) ([]metric, error) {
	var metrics []metric
	for _, parameter := range items(lookup(definition, "parameters")) {
		if !truthy(lookup(parameter, "reports_state")) || lookup(parameter, "kind") == "derived" {
			continue
		}
		dataType, _ := lookup(parameter, "data_type").(string)
		datatype, known := datatypes[dataType]
		if !known {
			key := "?"
			if named := lookup(parameter, "key"); named != nil {
				key = text(named)
			}

			return nil, &definitionError{"Parameter " + key + " has an unknown data type."}
		}
		label := lookup(parameter, "label")
		if label == nil {
			label = lookup(parameter, "key")
		}
		found := metric{Key: text(lookup(parameter, "key")), Label: text(label), Datatype: datatype, Writable: truthy(lookup(parameter, "accepts_command"))}
		if description, isText := lookup(parameter, "description").(string); isText {
			found.Description = &description
		}
		if unit, isText := lookup(parameter, "unit").(string); isText && unit != "" {
			found.Unit = &unit
		}
		if values, isList := lookup(parameter, "validation", "rule", "in").(php.List); isList && len(values) > 1 && dataType == "enum" {
			if listed, isList := values[1].(php.List); isList {
				found.EnumValues = []string{}
				for _, value := range listed {
					found.EnumValues = append(found.EnumValues, text(value))
				}
			}
		}
		found.Min, found.Max = rangeOf(lookup(parameter, "validation"))
		metrics = append(metrics, found)
	}

	return metrics, nil
}

// rangeOf is MetricTables::range: the `>=` and `<=` limits on the value.
func rangeOf(validation php.Value) (php.Value, php.Value) {
	rule, isObject := php.ObjectOf(lookup(validation, "rule"))
	if !isObject {
		return nil, nil
	}
	conditions := []php.Value{rule}
	if and, isList := rule.Values["and"].(php.List); isList {
		conditions = and
	}
	var low, high php.Value
	for _, condition := range conditions {
		for _, bound := range [][2]string{{">=", "min"}, {"<=", "max"}} {
			operands, isList := lookup(condition, bound[0]).(php.List)
			if !isList || len(operands) != 2 || lookup(operands[0], "var") != "value" {
				continue
			}
			switch operands[1].(type) {
			case php.Int, php.Float:
				if bound[1] == "min" {
					low = operands[1]
				} else {
					high = operands[1]
				}
			}
		}
	}

	return low, high
}

// healthMetrics is the default health table as metrics.
func healthMetrics() []metric {
	metrics := make([]metric, 0, len(health))
	for _, row := range health {
		found := metric{Key: row[0], Label: row[1], Datatype: row[2]}
		if row[3] != "" {
			unit := row[3]
			found.Unit = &unit
		}
		metrics = append(metrics, found)
	}

	return metrics
}

func healthKeys() map[string]bool {
	keys := map[string]bool{}
	for _, row := range health {
		keys[row[0]] = true
	}

	return keys
}

var nonIdentifier = regexp.MustCompile(`[^a-z0-9]+`)

// slug is `[a-z0-9_]` only.
func slug(name string) string {
	return strings.Trim(nonIdentifier.ReplaceAllString(asciiOnlyLower(name), "_"), "_")
}

// asciiOnlyLower keeps PHP's strtolower: bytes above ASCII are left as they are.
func asciiOnlyLower(name string) string {
	out := []byte(name)
	for i, b := range out {
		if b >= 'A' && b <= 'Z' {
			out[i] = b + 32
		}
	}

	return string(out)
}

// identifier is a profile code as a C identifier, at most 48 characters.
func identifier(name string) string {
	id := slug(name)
	if id == "" || !(id[0] >= 'a' && id[0] <= 'z') {
		id = "p_" + id
	}
	if len(id) > 48 {
		id = id[:48]
	}

	return id
}

// identifiers are distinct C identifiers for the codes, a numeric suffix on a clash.
func identifiers(codes []string, taken ...string) []string {
	used := map[string]bool{}
	for _, name := range taken {
		used[name] = true
	}
	out := make([]string, 0, len(codes))
	for _, code := range codes {
		base := identifier(code)
		candidate := base
		for n := 2; used[candidate]; n++ {
			candidate = base + "_" + strconv.Itoa(n)
		}
		out = append(out, candidate)
		used[candidate] = true
	}

	return out
}

// birthBytes is an upper estimate of a type's DBIRTH in bytes.
func birthBytes(metrics []metric) int {
	bytes := 5 + 2 + 120 + 12
	for _, m := range metrics {
		bytes += 3 + 2 + len(m.Key) + 5 + 7 + 2
		switch m.Datatype {
		case "Boolean":
			bytes += 2
		case "Double":
			bytes += 9
		case "Int64":
			bytes += 11
		case "DateTime":
			bytes += 7
		default:
			bytes += 2 + 32
		}
	}

	return bytes
}

// cString is a C string literal: printable ASCII as is, other bytes as octal escapes.
func cString(value string) (string, error) {
	var out strings.Builder
	out.WriteByte('"')
	for i := 0; i < len(value); i++ {
		b := value[i]
		switch {
		case b < 0x20 || b == 0x7f:
			return "", &definitionError{"Names and units cannot contain control characters."}
		case b == '"' || b == '\\':
			out.WriteByte('\\')
			out.WriteByte(b)
		case b >= 0x80:
			fmt.Fprintf(&out, "\\%03o", b)
		case b == '?':
			out.WriteString(`\?`)
		default:
			out.WriteByte(b)
		}
	}
	out.WriteByte('"')

	return out.String(), nil
}

// cWriter writes C string literals, keeping the first refusal.
type cWriter struct{ err error }

func (w *cWriter) str(value string) string {
	out, err := cString(value)
	if err != nil && w.err == nil {
		w.err = err
	}

	return out
}

// comment is text safe in a C comment: printable ASCII only, no comment markers.
func comment(text string) string {
	// PHP's preg_replace without /u works on bytes.
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if b := text[i]; b >= 0x20 && b <= 0x7e {
			out.WriteByte(b)
		} else {
			out.WriteByte('?')
		}
	}

	return strings.NewReplacer("*/", "* /", "/*", "/ *").Replace(out.String())
}

// tables writes generated/ for a node type and the downstream types.
type tables struct {
	product string
	w       cWriter
}

func (t *tables) files(node deviceType, types []deviceType, gateway bool) (map[string]string, error) {
	files := map[string]string{}
	all := append([]deviceType{node}, types...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].CIdentifier < all[j].CIdentifier })
	for _, typ := range all {
		files["iotos_type_"+typ.CIdentifier+".h"] = t.typeHeader(typ)
	}
	files["iotos_types.h"] = t.typesHeader(node, types, gateway)
	files["iotos_types.c"] = t.typesSource(node, types, all)
	for i, typ := range append([]deviceType{node}, types...) {
		if !typ.DefaultHealth {
			profile, err := profileJSON(typ, gateway && i == 0)
			if err != nil {
				return nil, err
			}
			files["profiles/"+typ.Code+".json"] = profile
		}
	}

	return files, t.w.err
}

func (t *tables) typeHeader(typ deviceType) string {
	id := typ.CIdentifier
	guard := "IOTOS_TYPE_" + strings.ToUpper(id) + "_H"
	title := "/* The SDK's default gateway health table (iotos_health.h). Metric order is the alias order; do not edit. */"
	if !typ.DefaultHealth {
		title = "/* Profile " + comment(`"`+typ.Name+`" (`+typ.Code+`)`) + " revision " + strconv.FormatInt(typ.Revision, 10) + ". Metric order is the alias order; do not edit. */"
	}
	lines := []string{title, "#ifndef " + guard, "#define " + guard, "", `#include "iotos/iotos.h"`, ""}
	count := len(typ.Metrics)
	if count > 0 {
		lines = append(lines, "static const iotos_metric_def iotos_type_"+id+"_metrics[] = {")
		for _, m := range typ.Metrics {
			unit := "NULL"
			if m.Unit != nil {
				unit = t.w.str(*m.Unit)
			}
			line := "    {" + t.w.str(m.Key) + ", " + cDatatypes[m.Datatype] + ", " + unit + ", " + boolText(m.Writable) + "},"
			if m.Writable {
				line += " /* accepts commands */"
			}
			lines = append(lines, line)
		}
		lines = append(lines, "};")
	}
	table := "NULL"
	if count > 0 {
		table = "iotos_type_" + id + "_metrics"
	}
	lines = append(lines, "static const iotos_device_type iotos_type_"+id+" = {",
		"    "+t.w.str(typ.Code)+", "+strconv.FormatInt(typ.Revision, 10)+", "+table+", "+strconv.Itoa(count), "};", "", "#endif")

	return strings.Join(lines, "\n") + "\n"
}

func boolText(value bool) string {
	if value {
		return "true"
	}

	return "false"
}

func (t *tables) typesHeader(node deviceType, types []deviceType, gateway bool) string {
	slots := max(1, len(types))
	nodeText := "the SDK's default gateway health table"
	if !node.DefaultHealth {
		nodeText = comment(node.Name + " (" + node.Code + ")")
	}
	typeText := "none, so the array holds a single NULL, which keeps it valid C99"
	if len(types) > 0 {
		codes := make([]string, len(types))
		for i, typ := range types {
			codes[i] = comment(typ.Code)
		}
		typeText = strings.Join(codes, ", ")
	}
	role, roleNote := "0", "1 in a gateway starter"
	if gateway {
		role, roleNote = "1", "0 in a direct-device starter"
	}

	return strings.Join([]string{
		"/* Generated by " + t.product + ": this starter's device types. Do not edit: an update replaces generated/.",
		" * The SDK matches device types by address, so always use these two declarations, never a",
		" * type header's own copy. */",
		"#ifndef IOTOS_KIT_TYPES_H",
		"#define IOTOS_KIT_TYPES_H",
		"",
		`#include "iotos/iotos.h"`,
		"",
		"#define IOTOS_KIT_ROLE_GATEWAY " + role + " /* " + roleNote + " */",
		"#define IOTOS_KIT_TYPE_COUNT " + strconv.Itoa(len(types)),
		"",
		"/* The node's own metrics: " + nodeText + ". */",
		"extern const iotos_device_type iotos_kit_node_type;",
		"/* The downstream device types: " + typeText + ". */",
		"extern const iotos_device_type *const iotos_kit_types[" + strconv.Itoa(slots) + "];",
		"",
		"#endif",
	}, "\n") + "\n"
}

func (t *tables) typesSource(node deviceType, types, all []deviceType) string {
	lines := []string{"/* Generated by " + t.product + ". Do not edit: an update replaces generated/. */", `#include "iotos_types.h"`, ""}
	for _, typ := range all {
		lines = append(lines, `#include "iotos_type_`+typ.CIdentifier+`.h"`)
	}
	count := len(node.Metrics)
	table := "NULL"
	if count > 0 {
		table = "iotos_type_" + node.CIdentifier + "_metrics"
	}
	lines = append(lines, "", "const iotos_device_type iotos_kit_node_type = {"+t.w.str(node.Code)+", "+strconv.FormatInt(node.Revision, 10)+", "+table+", "+strconv.Itoa(count)+"};",
		"const iotos_device_type *const iotos_kit_types["+strconv.Itoa(max(1, len(types)))+"] = {")
	for _, typ := range types {
		lines = append(lines, "    &iotos_type_"+typ.CIdentifier+",")
	}
	if len(types) == 0 {
		lines = append(lines, "    NULL,")
	}
	lines = append(lines, "};")

	return strings.Join(lines, "\n") + "\n"
}

func profileJSON(typ deviceType, gatewayNode bool) (string, error) {
	filled := map[string]bool{}
	if gatewayNode {
		filled = healthKeys()
	}
	role := "device_type"
	switch {
	case gatewayNode:
		role = "gateway_node"
	case typ.IsNode:
		role = "direct_device"
	}
	profile := php.NewObject()
	profile.Set("format", php.Int(1))
	profile.Set("code", typ.Code)
	profile.Set("name", typ.Name)
	profile.Set("revision", php.Int(typ.Revision))
	profile.Set("artifact_uuid", textOrNil(typ.ArtifactUUID))
	profile.Set("c_identifier", typ.CIdentifier)
	profile.Set("role", role)
	metrics := php.List{}
	for _, m := range typ.Metrics {
		object := m.object()
		object.Set("filled_by_sdk", filled[m.Key])
		metrics = append(metrics, object)
	}
	profile.Set("metrics", metrics)

	return prettyJSON(profile)
}

// prettyJSON is json_encode with JSON_PRETTY_PRINT, JSON_UNESCAPED_SLASHES and
// JSON_UNESCAPED_UNICODE, and a final newline.
func prettyJSON(value php.Value) (string, error) {
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, []byte(php.EncodeFlags(value, true, true)), "", "    "); err != nil {
		return "", err
	}

	return pretty.String() + "\n", nil
}

// history is MetricHistory::of: what changed in a profile's metrics across its
// published revisions.
type history struct {
	Metrics *php.List
	Retired *php.List
}

// revision is one published revision of a profile.
type revision struct {
	Number     int64
	Definition php.Value
}

func historyOf(revisions []revision) (*history, error) {
	sort.SliceStable(revisions, func(i, j int) bool { return revisions[i].Number < revisions[j].Number })
	introduced, changed, seenIn := map[string]int64{}, map[string]int64{}, map[string]int64{}
	var seenOrder []string
	last := map[string]string{}
	var current []metric
	for _, rev := range revisions {
		var err error
		if current, err = metricsOf(rev.Definition); err != nil {
			return nil, err
		}
		for _, m := range current {
			shape := m.Datatype + "\x00"
			if m.Unit != nil {
				shape += "u" + *m.Unit
			}
			if _, known := introduced[m.Key]; !known {
				introduced[m.Key] = rev.Number
			}
			if before, known := last[m.Key]; known && before != shape {
				changed[m.Key] = rev.Number
			}
			last[m.Key] = shape
			if _, seen := seenIn[m.Key]; !seen {
				seenOrder = append(seenOrder, m.Key)
			}
			seenIn[m.Key] = rev.Number
		}
	}
	metrics := php.List{}
	keys := map[string]bool{}
	for _, m := range current {
		keys[m.Key] = true
		entry := php.NewObject()
		entry.Set("key", m.Key)
		entry.Set("datatype", m.Datatype)
		entry.Set("unit", textOrNil(m.Unit))
		entry.Set("writable", m.Writable)
		entry.Set("introduced_in", php.Int(introduced[m.Key]))
		if at, known := changed[m.Key]; known {
			entry.Set("changed_in", php.Int(at))
		} else {
			entry.Set("changed_in", nil)
		}
		metrics = append(metrics, entry)
	}
	retired := php.List{}
	for _, key := range seenOrder {
		if keys[key] {
			continue
		}
		var next int64
		for _, rev := range revisions {
			if rev.Number > seenIn[key] {
				next = rev.Number

				break
			}
		}
		entry := php.NewObject()
		entry.Set("key", key)
		entry.Set("retired_in", php.Int(next))
		retired = append(retired, entry)
	}

	return &history{Metrics: &metrics, Retired: &retired}, nil
}

// floatText is PHP's (string) of a float: 14 significant digits, an exponent written
// as 1.0E+25.
func floatText(f float64) string {
	out := strconv.FormatFloat(f, 'G', 14, 64)
	if mantissa, exponent, found := strings.Cut(out, "E"); found {
		if !strings.Contains(mantissa, ".") {
			mantissa += ".0"
		}
		sign := exponent[:1]
		digits := strings.TrimLeft(exponent[1:], "0")

		return mantissa + "E" + sign + digits
	}

	return out
}
