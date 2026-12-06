package adapters

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"app/support/api"
	"app/support/php"
)

// The rules a report is judged by, written as the PHP application writes them and
// judged as Laravel's validator judges them: every rule of a field in turn, a field
// that is missing where it is needed judged no further, the fields in the order of
// the rules with the rows of a list after everything else.

// eventRules is AdapterController::event's rules. The states a report may name depend
// on its kind.
func eventRules(kind php.Value) [][2]string {
	states := "polling,retrying,stopped"
	if kind == "connection_status" {
		states = "connected,unreachable,stopped"
	}

	return [][2]string{
		{"adapter_uuid", "required|uuid"}, {"revision_uuid", "nullable|uuid"},
		{"kind", "required|in:sample,health,diagnostic,poll_run,failure,outcomes,connection_status,refused_points,server_certificate"},
		{"source_device_id", "required_if:kind,sample|string|max:128"}, {"sparkplug_device_id", "required_if:kind,sample|string|max:80"},
		{"preview", "required_if:kind,sample|array"}, {"retained", "sometimes|boolean"}, {"source_connected", "sometimes|boolean"},
		{"upstream_connected", "sometimes|boolean"}, {"source_state", "sometimes|in:polling,retrying,stopped"},
		{"run_id", "required_if:kind,poll_run|string|max:64"}, {"started_at", "required_if:kind,poll_run|date"},
		{"outcome", "required_if:kind,poll_run|in:ok,empty,partial,retrying,stopped"}, {"state", "required_if:kind,poll_run,connection_status|in:" + states},
		{"report_id", "required_if:kind,failure,outcomes|string|max:64"}, {"reason", "nullable|string|max:300"}, {"error", "nullable|string|max:300"},
		{"input", "nullable|array"}, {"source", "sometimes|in:mqtt,webhook,poll"}, {"bucket", "required_if:kind,outcomes|date"},
		{"counts", "required_if:kind,outcomes|array"},
		// An OPC UA source (spec 038): the connection it reads through, its state, the
		// points it could not collect, and a server certificate that changed.
		{"connection_uuid", "required_if:kind,connection_status,refused_points,server_certificate|uuid"},
		{"since", "required_if:kind,connection_status|date"}, {"message", "nullable|string|max:300"}, {"fix", "nullable|string|max:300"},
		{"security", "nullable|array"}, {"limits", "nullable|array"},
		{"points_read", "required_if:kind,connection_status|integer|min:0"}, {"points_bad", "required_if:kind,connection_status|integer|min:0"},
		{"values_last_minute", "required_if:kind,connection_status|integer|min:0"}, {"clock_difference_ms", "nullable|integer"},
		{"points", "present_if:kind,refused_points|array|max:1000"}, {"polled", "present_if:kind,refused_points|array|max:1000"},
		{"points.*.source_id", "required|string|max:1024"}, {"points.*.key", "required|string|max:64"}, {"points.*.reason", "required|string|max:300"},
		{"polled.*.source_id", "required|string|max:1024"}, {"polled.*.key", "required|string|max:64"}, {"polled.*.reason", "required|string|max:300"},
		{"presented", "required_if:kind,server_certificate|array"}, {"presented.fingerprint", "required_with:presented|string|regex:^[0-9a-f]{64}$"},
		{"presented.subject", "nullable|string|max:1024"}, {"presented.valid_from", "nullable|date"}, {"presented.valid_to", "nullable|date"},
		{"presented.application_uri", "nullable|string|max:1024"}, {"presented.der", "required_with:presented|string|max:16384"},
	}
}

type rule struct {
	name string
	args []string
}

// field is one field with its rules. A row's field (`points.0.key`) is named as it is
// written; any other reads with spaces for underscores.
type field struct {
	path  string
	row   bool
	rules []rule
}

func (f field) has(name string) bool {
	for _, rule := range f.rules {
		if rule.name == name {
			return true
		}
	}

	return false
}

func (f field) display() string {
	if f.row {
		return f.path
	}

	return strings.ReplaceAll(f.path, "_", " ")
}

func rulesOf(written string) []rule {
	var rules []rule
	for _, one := range strings.Split(written, "|") {
		name, args, _ := strings.Cut(one, ":")
		parsed := rule{name: name}
		if name == "regex" {
			parsed.args = []string{args}
		} else if args != "" {
			parsed.args = strings.Split(args, ",")
		}
		rules = append(rules, parsed)
	}

	return rules
}

// validate judges a report's fields by rules as the PHP application writes them. A
// rule for the rows of a list (`points.*.key`) becomes one field for each row.
func validate(fields *php.Object, written [][2]string) *api.Invalid {
	var plain, rows []field
	for _, one := range written {
		rules := rulesOf(one[1])
		if !strings.Contains(one[0], "*") {
			plain = append(plain, field{path: one[0], rules: rules})

			continue
		}
		for _, path := range rowsOf(fields, "", strings.Split(one[0], ".")) {
			rows = append(rows, field{path: path, row: true, rules: rules})
		}
	}

	invalid := &api.Invalid{}
	for _, field := range append(plain, rows...) {
		judge(fields, field, invalid)
	}

	return invalid
}

// rowsOf is a rule's path with every `*` filled in by the rows the report has there,
// whatever each row is.
func rowsOf(value php.Value, prefix string, parts []string) []string {
	if len(parts) == 0 {
		return []string{prefix}
	}
	under := func(key string) string {
		if prefix == "" {
			return key
		}

		return prefix + "." + key
	}
	if parts[0] != "*" {
		return rowsOf(get(value, parts[0]), under(parts[0]), parts[1:])
	}
	inside, isArray := php.ObjectOf(value)
	if !isArray {
		return nil
	}
	var paths []string
	for _, key := range inside.Keys {
		paths = append(paths, rowsOf(inside.Values[key], under(key), parts[1:])...)
	}

	return paths
}

// lookup is `Arr::get` and `Arr::has` of a dotted path.
func lookup(fields *php.Object, path string) (php.Value, bool) {
	var at php.Value = fields
	for _, part := range strings.Split(path, ".") {
		inside, isArray := php.ObjectOf(at)
		if !isArray {
			return nil, false
		}
		value, found := inside.Get(part)
		if !found {
			return nil, false
		}
		at = value
	}

	return at, true
}

func judge(fields *php.Object, f field, invalid *api.Invalid) {
	value, present := lookup(fields, f.path)
	if f.has("sometimes") && !present {
		return
	}
	for _, rule := range f.rules {
		var message string
		needed := false
		switch rule.name {
		case "nullable", "sometimes":
			continue
		case "required":
			needed = true
			if !required(value) {
				message = "The " + f.display() + " field is required."
			}
		case "present":
			needed = true
			if !present {
				message = "The " + f.display() + " field must be present."
			}
		case "required_if":
			needed = true
			if other, named := otherIs(fields, rule.args); named && !required(value) {
				message = "The " + f.display() + " field is required when " + rule.args[0] + " is " + other + "."
			}
		case "present_if":
			needed = true
			if other, named := otherIs(fields, rule.args); named && !present {
				message = "The " + f.display() + " field must be present when " + rule.args[0] + " is " + other + "."
			}
		case "required_with":
			needed = true
			if other, _ := lookup(fields, rule.args[0]); required(other) && !required(value) {
				message = "The " + f.display() + " field is required when " + rule.args[0] + " is present."
			}
		default:
			// A rule about the value is for a value that was sent, and that is not a
			// null the field allows.
			if !present || (value == nil && f.has("nullable")) {
				continue
			}
			message = f.broken(rule, value)
		}
		if message != "" {
			invalid.Add(f.path, message)
			if needed {
				return
			}
		}
	}
}

// otherIs reports whether the field a rule depends on holds one of the rule's values,
// and which.
func otherIs(fields *php.Object, args []string) (string, bool) {
	other, _ := fields.Get(args[0])
	text, isText := other.(string)
	if !isText {
		return "", false
	}
	for _, value := range args[1:] {
		if text == value {
			return text, true
		}
	}

	return "", false
}

// required is Laravel's `required` of a value: not null, not blank, not an empty list.
func required(value php.Value) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(value) != ""
	case php.List:
		return len(value) > 0
	case *php.Object:
		return len(value.Keys) > 0
	}

	return true
}

// broken is the message of a rule the value breaks, or nothing.
func (f field) broken(rule rule, value php.Value) string {
	name := "The " + f.display() + " field "
	text, isText := value.(string)
	switch rule.name {
	case "uuid":
		if !isText || !api.IsUUID(text) {
			return name + "must be a valid UUID."
		}
	case "in":
		if isArray(value) || !contains(rule.args, phpString(value)) {
			return "The selected " + f.display() + " is invalid."
		}
	case "string":
		if !isText {
			return name + "must be a string."
		}
	case "array":
		if !isArray(value) {
			return name + "must be an array."
		}
	case "boolean":
		if !boolean(value) {
			return name + "must be true or false."
		}
	case "date":
		if _, valid := parseTime(text); !isText || !valid {
			return name + "must be a valid date."
		}
	case "integer":
		if !integer(value) {
			return name + "must be an integer."
		}
	case "min":
		least, _ := strconv.ParseFloat(rule.args[0], 64)
		if f.size(value) < least {
			return name + "must be at least " + rule.args[0] + "."
		}
	case "max":
		most, _ := strconv.ParseFloat(rule.args[0], 64)
		if f.size(value) > most {
			switch {
			case f.has("array"):
				return name + "must not have more than " + rule.args[0] + " items."
			case f.has("integer"):
				return name + "must not be greater than " + rule.args[0] + "."
			}

			return name + "must not be greater than " + rule.args[0] + " characters."
		}
	case "regex":
		if isArray(value) || value == nil || !regexp.MustCompile(rule.args[0]).MatchString(phpString(value)) {
			return name + "format is invalid."
		}
	}

	return ""
}

// size is what `min` and `max` measure: a number where the field is one, a list's
// length, else the characters of the value as text.
func (f field) size(value php.Value) float64 {
	if number, isNumber := numeric(value); isNumber && f.has("integer") {
		return number
	}
	switch value := value.(type) {
	case php.List:
		return float64(len(value))
	case *php.Object:
		return float64(len(value.Keys))
	}

	return float64(utf8.RuneCountInString(phpString(value)))
}

func contains(values []string, value string) bool {
	for _, one := range values {
		if one == value {
			return true
		}
	}

	return false
}

func isArray(value php.Value) bool {
	switch value.(type) {
	case php.List, *php.Object:
		return true
	}

	return false
}

// boolean is Laravel's `boolean` rule: true, false, 1, 0, "1" and "0".
func boolean(value php.Value) bool {
	switch value := value.(type) {
	case bool:
		return true
	case php.Int:
		return value == 0 || value == 1
	case string:
		return value == "0" || value == "1"
	}

	return false
}

var wholeNumber = regexp.MustCompile(`^[+-]?(0|[1-9][0-9]*)$`)

// integer is Laravel's `integer` rule (FILTER_VALIDATE_INT).
func integer(value php.Value) bool {
	switch value := value.(type) {
	case bool:
		return value
	case php.Int:
		return true
	case php.Float:
		whole := float64(value)

		return whole == math.Trunc(whole) && math.Abs(whole) < 1<<63
	case string:
		if !wholeNumber.MatchString(value) {
			return false
		}
		_, err := strconv.ParseInt(value, 10, 64)

		return err == nil
	}

	return false
}

var numericText = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?[ \t\n\r\v\f]*$`)

// numeric is PHP's is_numeric, with the number.
func numeric(value php.Value) (float64, bool) {
	switch value := value.(type) {
	case php.Int:
		return float64(value), true
	case php.Float:
		return float64(value), true
	case string:
		if !numericText.MatchString(value) {
			return 0, false
		}
		number, err := strconv.ParseFloat(strings.Trim(value, " \t\n\r\v\f"), 64)

		return number, err == nil || !math.IsNaN(number)
	}

	return 0, false
}

// whole is PHP's `(int)` of a value.
func whole(value php.Value) int64 {
	switch value := value.(type) {
	case bool:
		if value {
			return 1
		}
	case php.Int:
		return int64(value)
	case php.Float:
		return truncated(float64(value))
	case string:
		if number, isNumber := numeric(value); isNumber {
			if exact, err := strconv.ParseInt(strings.Trim(value, " \t\n\r\v\f"), 10, 64); err == nil {
				return exact
			}

			return truncated(number)
		}
		// Text that only starts with a number counts for that number.
		if leading := regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?[0-9]+`).FindString(value); leading != "" {
			exact, _ := strconv.ParseInt(strings.Trim(leading, " \t\n\r\v\f"), 10, 64)

			return exact
		}
	case php.List:
		if len(value) > 0 {
			return 1
		}
	case *php.Object:
		if len(value.Keys) > 0 {
			return 1
		}
	}

	return 0
}

func truncated(number float64) int64 {
	if math.IsNaN(number) || math.IsInf(number, 0) || math.Abs(number) >= 1<<63 {
		return 0
	}

	return int64(number)
}

// phpString is PHP's `(string)` of a value that is no array.
func phpString(value php.Value) string {
	switch value := value.(type) {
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

// truthy is PHP's `(bool)` of a value.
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

// timeLayouts are the ways a time is written that this build reads: ISO 8601, as the
// adapter runtime writes its times, with or without a fraction and a zone. A time with
// no zone is UTC.
var timeLayouts = []string{
	time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05", "2006-01-02 15:04:05Z07:00", "2006-01-02 15:04:05Z0700",
	"2006-01-02 15:04:05", "2006-01-02T15:04Z07:00", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02",
}

// parseTime reads a time. The PHP application reads anything `strtotime` does; a
// report writes ISO 8601 and nothing else is taken here.
func parseTime(text string) (time.Time, bool) {
	for _, layout := range timeLayouts {
		if at, err := time.Parse(layout, text); err == nil {
			return at, true
		}
	}

	return time.Time{}, false
}
