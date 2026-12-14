// Package rules judges input as Laravel's validator does, with rules written as the
// PHP application writes them.
package rules

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"app/support/api"
	"app/support/php"
)

// Fields are judged as Laravel's validator judges them: every rule of a field in turn,
// a field that is missing where it is needed judged no further, the fields in the
// order of the rules with the rows of a list after everything else.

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
	// written is a row's rule path as written, with its `*`.
	written string
	// now is the time `after` and `before` count from.
	now time.Time
	// label is how messages name the field when the request names it (`attributes()`).
	label string
}

func (f field) has(name string) bool {
	for _, rule := range f.rules {
		if rule.name == name {
			return true
		}
	}

	return false
}

// numeric is whether the field is measured as a number: it has a numeric rule.
func (f field) numeric() bool { return f.has("integer") || f.has("numeric") }

func (f field) display() string {
	if f.label != "" {
		return f.label
	}
	if f.row {
		return f.path
	}

	return strings.ReplaceAll(f.path, "_", " ")
}

func rulesOf(written string) []rule {
	var rules []rule
	for written != "" {
		one, rest, _ := strings.Cut(written, "|")
		// A pattern between slashes may hold a pipe of its own: it ends at the slash
		// before the next rule (Go's syntax, without PHP's delimiters).
		if strings.HasPrefix(written, "regex:/") {
			end := strings.Index(written[len("regex:/"):], "/|")
			if end < 0 {
				one, rest = written, ""
			} else {
				one, rest = written[:len("regex:/")+end+1], written[len("regex:/")+end+2:]
			}
			one = "regex:" + strings.TrimSuffix(strings.TrimPrefix(one, "regex:/"), "/")
		}
		written = rest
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
func Validate(fields *php.Object, written [][2]string) *api.Invalid {
	return ValidateAt(time.Now(), fields, written)
}

// ValidateAt is Validate with `now` for the rules that compare with it (`after:now`,
// `before:+31 days`).
func ValidateAt(now time.Time, fields *php.Object, written [][2]string) *api.Invalid {
	return validate(now, fields, written, nil)
}

// ValidateLabelled is Validate for a request that names some of its fields itself
// (a form request's `attributes()`): labels by field path.
func ValidateLabelled(fields *php.Object, written [][2]string, labels map[string]string) *api.Invalid {
	return validate(time.Now(), fields, written, labels)
}

func validate(now time.Time, fields *php.Object, written [][2]string, labels map[string]string) *api.Invalid {
	var plain, rows []field
	for _, one := range written {
		rules := rulesOf(one[1])
		if !strings.Contains(one[0], "*") {
			plain = append(plain, field{path: one[0], rules: rules, now: now, label: labels[one[0]]})

			continue
		}
		paths := rowsOf(fields, "", strings.Split(one[0], "."))
		if strings.HasSuffix(one[0], ".*") {
			paths = leavesFirst(fields, paths)
		}
		for _, path := range paths {
			rows = append(rows, field{path: path, row: true, rules: rules, now: now, written: one[0]})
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
		var next php.Value
		if inside, isArray := php.ObjectOf(value); isArray {
			next, _ = inside.Get(parts[0])
		}

		return rowsOf(next, under(parts[0]), parts[1:])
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

// leavesFirst orders the rows of a rule that ends in a wildcard (`points.*`) as Laravel
// finds them: it reads the report flattened to dotted keys, so a row that is no array, or
// an empty one, is found where it is, and the rows holding more are added after them.
func leavesFirst(fields *php.Object, paths []string) []string {
	var leaves, more []string
	for _, path := range paths {
		value, _ := lookup(fields, path)
		if inside, isArray := php.ObjectOf(value); isArray && len(inside.Keys) > 0 {
			more = append(more, path)
		} else {
			leaves = append(leaves, path)
		}
	}

	return append(leaves, more...)
}

// resolve is a field another rule names, with each `*` the row's own key, as Laravel
// reads `required_if:points.*.kind,…` for the row `points.2`. It is true when a `*` was
// filled in: such a field is named as it is written.
func (f field) resolve(other string) (string, bool) {
	if f.written == "" || !strings.Contains(other, "*") {
		return other, false
	}
	written, at := strings.Split(f.written, "."), strings.Split(f.path, ".")
	var keys []string
	for i, part := range written {
		if part == "*" && i < len(at) {
			keys = append(keys, at[i])
		}
	}
	for _, key := range keys {
		other = strings.Replace(other, "*", key, 1)
	}

	return other, true
}

// named is how a message names another field.
func named(path string, row bool) string {
	if row {
		return path
	}

	return field{path: path}.display()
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
			if !Required(value) {
				message = "The " + f.display() + " field is required."
			}
		case "present":
			needed = true
			if !present {
				message = "The " + f.display() + " field must be present."
			}
		case "required_if":
			needed = true
			path, row := f.resolve(rule.args[0])
			if other, holds := otherIs(fields, append([]string{path}, rule.args[1:]...)); holds && !Required(value) {
				message = "The " + f.display() + " field is required when " + ifNamed(rule.args[0], path, row) + " is " + other + "."
			}
		case "required_unless":
			// Implicit: required unless the other field holds one of the values.
			needed = true
			path, row := f.resolve(rule.args[0])
			if _, holds := otherIs(fields, append([]string{path}, rule.args[1:]...)); !holds && !Required(value) {
				message = "The " + f.display() + " field is required unless " + ifNamed(rule.args[0], path, row) + " is in " + strings.Join(rule.args[1:], ", ") + "."
			}
		case "present_if":
			needed = true
			path, row := f.resolve(rule.args[0])
			if other, holds := otherIs(fields, append([]string{path}, rule.args[1:]...)); holds && !present {
				message = "The " + f.display() + " field must be present when " + ifNamed(rule.args[0], path, row) + " is " + other + "."
			}
		case "prohibited":
			// Implicit: a field that is sent and filled is refused; missing or blank
			// passes.
			if Required(value) {
				message = "The " + f.display() + " field is prohibited."
			}
		case "prohibited_if":
			// Implicit: refused when sent and filled while the other field holds one of
			// the values.
			needed = true
			path, row := f.resolve(rule.args[0])
			if other, holds := otherIs(fields, append([]string{path}, rule.args[1:]...)); holds && Required(value) {
				message = "The " + f.display() + " field is prohibited when " + ifNamed(rule.args[0], path, row) + " is " + other + "."
			}
		case "prohibited_unless":
			// Refused when sent and filled unless the other field holds one of the values.
			// Not implicit: the field's other rules are judged after it fails.
			path, row := f.resolve(rule.args[0])
			if _, holds := otherIs(fields, append([]string{path}, rule.args[1:]...)); !holds && Required(value) {
				message = "The " + f.display() + " field is prohibited unless " + ifNamed(rule.args[0], path, row) + " is in " + strings.Join(rule.args[1:], ", ") + "."
			}
		case "accepted":
			// Implicit, as `required` is: judged when the field is missing too.
			if !accepted(value) {
				message = "The " + f.display() + " field must be accepted."
			}
		case "declined":
			// Implicit too: a missing field is not declined.
			if !declined(value) {
				message = "The " + f.display() + " field must be declined."
			}
		case "accepted_if":
			// Implicit too: accepted when the other field holds one of the values.
			path, row := f.resolve(rule.args[0])
			if other, holds := otherIs(fields, append([]string{path}, rule.args[1:]...)); holds && !(Required(value) && accepted(value)) {
				message = "The " + f.display() + " field must be accepted when " + ifNamed(rule.args[0], path, row) + " is " + other + "."
			}
		case "required_without":
			// Required when any field named is missing or blank.
			needed = true
			some := false
			var names []string
			for _, other := range rule.args {
				there, _ := lookup(fields, other)
				some = some || !Required(there)
				names = append(names, field{path: other}.display())
			}
			if some && !Required(value) {
				message = "The " + f.display() + " field is required when " + strings.Join(names, " / ") + " is not present."
			}
		case "required_without_all":
			// Required when every field named is missing or blank.
			needed = true
			none := true
			var names []string
			for _, other := range rule.args {
				there, _ := lookup(fields, other)
				none = none && !Required(there)
				names = append(names, field{path: other}.display())
			}
			if none && !Required(value) {
				message = "The " + f.display() + " field is required when none of " + strings.Join(names, " / ") + " are present."
			}
		case "required_with":
			needed = true
			if other, _ := lookup(fields, rule.args[0]); Required(other) && !Required(value) {
				message = "The " + f.display() + " field is required when " + field{path: rule.args[0]}.display() + " is present."
			}
		default:
			// A rule about the value is for a value that was sent, and that is not a
			// null the field allows.
			if !present || (value == nil && f.has("nullable")) {
				continue
			}
			message = f.broken(fields, rule, value)
		}
		if message != "" {
			invalid.Add(f.path, message)
			if needed {
				return
			}
		}
	}
}

// ifNamed is how `required_if` names the field it depends on: as written, or as the
// row's own field when it has a `*`.
func ifNamed(written, path string, row bool) string {
	if row {
		return path
	}

	return written
}

// otherIs reports whether the field a rule depends on holds one of the rule's values,
// and which.
func otherIs(fields *php.Object, args []string) (string, bool) {
	other, _ := lookup(fields, args[0])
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

// Required is Laravel's `required` of a value: not null, not blank, not an empty list.
func Required(value php.Value) bool {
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

// dateFormats are the `date_format` rules the application writes, as patterns a value
// must match to be read and written back unchanged.
var dateFormats = map[string]*regexp.Regexp{
	"Y-m": regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`),
}

// broken is the message of a rule the value breaks, or nothing.
func (f field) broken(fields *php.Object, rule rule, value php.Value) string {
	name := "The " + f.display() + " field "
	text, isText := value.(string)
	switch rule.name {
	case "file":
		if _, isFile := value.(*Upload); !isFile {
			return name + "must be a file."
		}
	case "starts_with":
		if _, isFile := value.(*Upload); isFile || IsArray(value) || !startsWithAny(String(value), rule.args) {
			return name + "must start with one of the following: " + strings.Join(rule.args, ", ") + "."
		}
	case "uuid":
		if !isText || !api.IsUUID(text) {
			return name + "must be a valid UUID."
		}
	case "timezone":
		// `timezone:all`: one of PHP's identifiers, exactly; a number is never one.
		if !isText || !timezones[text] {
			return name + "must be a valid timezone."
		}
	case "in":
		if IsArray(value) || !contains(rule.args, String(value)) {
			return "The selected " + f.display() + " is invalid."
		}
	case "not_in":
		if !IsArray(value) && contains(rule.args, String(value)) {
			return "The selected " + f.display() + " is invalid."
		}
	case "string":
		if !isText {
			return name + "must be a string."
		}
	case "array":
		// With keys, `array:a,b` takes an array of those keys and no other.
		if !IsArray(value) || !keysAmong(value, rule.args) {
			return name + "must be an array."
		}
	case "prohibits":
		if Required(value) {
			for _, other := range rule.args {
				if there, _ := lookup(fields, other); Required(there) {
					var names []string
					for _, one := range rule.args {
						names = append(names, field{path: one}.display())
					}

					return name + "prohibits " + strings.Join(names, " / ") + " from being present."
				}
			}
		}
	case "different":
		// Each other field the request sends must not hold the very same value (`!==`).
		for _, other := range rule.args {
			path, row := f.resolve(other)
			if there, sent := lookup(fields, path); sent && string(php.Encode(there)) == string(php.Encode(value)) {
				return name + "and " + named(path, row) + " must be different."
			}
		}
	case "distinct":
		// A row whose value another row of the same list holds, compared loosely.
		if f.duplicated(fields, value, contains(rule.args, "strict")) {
			return name + "has a duplicate value."
		}
	case "after", "before", "after_or_equal", "before_or_equal":
		at, valid := ParseTime(text)
		against, known := relative(f.now, rule.args[0])
		shown := rule.args[0]
		if !known {
			// Not a time: the date another field holds, if it holds one.
			path, row := f.resolve(rule.args[0])
			shown = named(path, row)
			if other, isText := lookupText(fields, path); isText {
				against, known = ParseTime(other)
			}
		}
		if !isText || !inOrder(valid, at, known, against, rule.name) {
			return name + "must be a date " + strings.ReplaceAll(strings.ReplaceAll(rule.name, "_or_equal", " or equal to"), "_", " ") + " " + shown + "."
		}
	case "state_value":
		// DashboardDefinition's closure for a state a panel colours: true or false, or
		// the value as reported, up to 120 characters.
		if _, isBool := value.(bool); !isBool && (!isText || text == "" || utf8.RuneCountInString(text) > 120) {
			return "Enter the state value as reported, up to 120 characters."
		}
	case "url":
		if !isText || !IsURL(text, rule.args) {
			return name + "must be a valid URL."
		}
	case "return_address":
		// ApplicationController::partnerClient's closure: an https address, or http on
		// localhost, with a host and no fragment, as parse_url reads it.
		if !isText || !ReturnAddress(text) {
			return "Each return address must be an https address, or http on localhost."
		}
	case "browser_key":
		// The PHP application's closure for a browser's push key: base64url of so many
		// bytes, starting with the given byte (in hex) when one is named.
		if !isText || !browserKey(text, rule.args) {
			return "The " + f.display() + " is not a browser push key."
		}
	case "boolean":
		if !Boolean(value) {
			return name + "must be true or false."
		}
	case "date":
		if _, valid := ParseTime(text); !isText || !valid {
			return name + "must be a valid date."
		}
	case "date_format":
		// PHP's DateTime::createFromFormat, written back the same: only the formats the
		// application uses.
		if !isText || !dateFormats[rule.args[0]].MatchString(text) {
			return name + "must match the format " + rule.args[0] + "."
		}
	case "integer":
		if !Integer(value) {
			return name + "must be an integer."
		}
	case "numeric":
		if _, isNumber := Numeric(value); !isNumber {
			return name + "must be a number."
		}
	case "between":
		least, _ := strconv.ParseFloat(rule.args[0], 64)
		most, _ := strconv.ParseFloat(rule.args[1], 64)
		if size := f.size(value); size < least || size > most {
			switch {
			case f.numeric():
				return name + "must be between " + rule.args[0] + " and " + rule.args[1] + "."
			case f.has("array"):
				return name + "must have between " + rule.args[0] + " and " + rule.args[1] + " items."
			}

			return name + "must be between " + rule.args[0] + " and " + rule.args[1] + " characters."
		}
	case "gt":
		// A number as the bound (`gt:0`), not another field: Laravel then refuses any
		// value that is not a number above it.
		bound, _ := strconv.ParseFloat(rule.args[0], 64)
		if number, isNumber := Numeric(value); !isNumber || number <= bound {
			return name + "must be greater than " + rule.args[0] + "."
		}
	case "min":
		if f.compareSize(value, rule.args[0]) < 0 {
			_, isFile := value.(*Upload)
			switch {
			case f.numeric():
				return name + "must be at least " + rule.args[0] + "."
			case f.has("array"):
				return name + "must have at least " + rule.args[0] + " items."
			case isFile:
				return name + "must be at least " + rule.args[0] + " kilobytes."
			}

			return name + "must be at least " + rule.args[0] + " characters."
		}
	case "size":
		exactly, _ := strconv.ParseFloat(rule.args[0], 64)
		if f.size(value) != exactly {
			switch {
			case f.numeric():
				return name + "must be " + rule.args[0] + "."
			case f.has("array"):
				return name + "must contain " + rule.args[0] + " items."
			}

			return name + "must be " + rule.args[0] + " characters."
		}
	case "max":
		if f.compareSize(value, rule.args[0]) > 0 {
			_, isFile := value.(*Upload)
			switch {
			case f.has("array"):
				return name + "must not have more than " + rule.args[0] + " items."
			case f.numeric():
				return name + "must not be greater than " + rule.args[0] + "."
			case isFile:
				return name + "must not be greater than " + rule.args[0] + " kilobytes."
			}

			return name + "must not be greater than " + rule.args[0] + " characters."
		}
	case "regex":
		if IsArray(value) || value == nil || !regexp.MustCompile(rule.args[0]).MatchString(String(value)) {
			return name + "format is invalid."
		}
	}

	return ""
}

// duplicated is whether another row of the list holding this row has the same value,
// as PHP's loose `in_array` finds it: numeric text by number, other text as written.
func (f field) duplicated(fields *php.Object, value php.Value, strict bool) bool {
	same := looselyEqual
	if strict {
		same = strictlyEqual
	}
	if f.written != "" && !strings.HasSuffix(f.written, ".*") {
		// A field of each row (`nodes.*.id`): the same field of the other rows.
		for _, path := range rowsOf(fields, "", strings.Split(f.written, ".")) {
			other, present := lookup(fields, path)
			if path == f.path || !present || IsArray(other) {
				continue
			}
			if same(other, value) {
				return true
			}
		}

		return false
	}
	cut := strings.LastIndexByte(f.path, '.')
	if cut < 0 {
		return false
	}
	list, _ := lookup(fields, f.path[:cut])
	rows, isArray := php.ObjectOf(list)
	if !isArray {
		return false
	}
	for _, key := range rows.Keys {
		if key == f.path[cut+1:] {
			continue
		}
		if same(rows.Values[key], value) {
			return true
		}
	}

	return false
}

// strictlyEqual is PHP's `===` of two values that are no arrays.
func strictlyEqual(a, b php.Value) bool {
	if IsArray(a) || IsArray(b) {
		return false
	}

	return a == b
}

// looselyEqual is PHP's `==` of two values as far as `distinct` needs it.
func looselyEqual(a, b php.Value) bool {
	x, xNumber := Numeric(a)
	y, yNumber := Numeric(b)
	if xNumber && yNumber {
		return x == y
	}
	if IsArray(a) || IsArray(b) || (a == nil) != (b == nil) {
		return false
	}

	return String(a) == String(b)
}

// size is what `min` and `max` measure: a number where the field is one, a list's
// length, else the characters of the value as text.
func (f field) size(value php.Value) float64 {
	if number, isNumber := Numeric(value); isNumber && f.numeric() {
		return number
	}
	switch value := value.(type) {
	case php.List:
		return float64(len(value))
	case *php.Object:
		return float64(len(value.Keys))
	case *Upload:
		return float64(value.Size()) / 1024
	}

	return float64(utf8.RuneCountInString(String(value)))
}

// compareSize compares the field's size with a bound, as `min` and `max` do: a number
// exactly, as Laravel's BigNumber does, so 9223372036854775808 is above
// 9223372036854775807 though a float holds them as one; any other size as a float.
func (f field) compareSize(value php.Value, bound string) int {
	if _, isNumber := Numeric(value); isNumber && f.numeric() {
		if number, exact := new(big.Rat).SetString(strings.TrimSpace(String(value))); exact {
			if limit, exactLimit := new(big.Rat).SetString(bound); exactLimit {
				return number.Cmp(limit)
			}
		}
	}
	size := f.size(value)
	limit, _ := strconv.ParseFloat(bound, 64)
	switch {
	case size < limit:
		return -1
	case size > limit:
		return 1
	}

	return 0
}

// keysAmong is whether an array's keys are all among the given ones; any are when none
// are given.
func keysAmong(value php.Value, keys []string) bool {
	if len(keys) == 0 {
		return true
	}
	switch value := value.(type) {
	case php.List:
		for i := range value {
			if !contains(keys, strconv.Itoa(i)) {
				return false
			}
		}
	case *php.Object:
		for _, key := range value.Keys {
			// Laravel hides a dot in a data key behind a placeholder before it checks,
			// so a dotted key never matches the list, even one that names it.
			if strings.Contains(key, ".") || !contains(keys, key) {
				return false
			}
		}
	}

	return true
}

// accepted is Laravel's `accepted` rule: yes, on, 1, true.
func accepted(value php.Value) bool {
	switch value := value.(type) {
	case bool:
		return value
	case php.Int:
		return value == 1
	case string:
		return value == "yes" || value == "on" || value == "1" || value == "true"
	}

	return false
}

// declined is Laravel's validateDeclined: no, off, 0, false, as text or not.
func declined(value php.Value) bool {
	switch value := value.(type) {
	case bool:
		return !value
	case php.Int:
		return value == 0
	case string:
		return value == "no" || value == "off" || value == "0" || value == "false"
	}

	return false
}

// lookupText is a field's value when it is text.
func lookupText(fields *php.Object, path string) (string, bool) {
	value, _ := lookup(fields, path)
	text, isText := value.(string)

	return text, isText
}

// inOrder is PHP's comparison of two dates for `after`, `before` and their or-equal
// forms. A date that cannot be read is null, and PHP compares null with a time as false
// with true.
func inOrder(valid bool, at time.Time, known bool, against time.Time, rule string) bool {
	var first, second int64
	switch {
	case valid && known:
		first, second = at.Unix(), against.Unix()
	case valid:
		first, second = boolNumber(at.Unix() != 0), 0
	case known:
		first, second = 0, boolNumber(against.Unix() != 0)
	}
	switch rule {
	case "after":
		return first > second
	case "before":
		return first < second
	case "after_or_equal":
		return first >= second
	}

	return first <= second
}

func boolNumber(truth bool) int64 {
	if truth {
		return 1
	}

	return 0
}

// relative is the time a rule names: `now`, or now and a whole number of days
// (`+31 days`), the forms the PHP application's rules use.
func relative(now time.Time, text string) (time.Time, bool) {
	if text == "now" {
		return now, true
	}
	var days int
	if _, err := fmt.Sscanf(text, "+%d days", &days); err == nil {
		return now.AddDate(0, 0, days), true
	}

	return ParseTime(text)
}

func contains(values []string, value string) bool {
	for _, one := range values {
		if one == value {
			return true
		}
	}

	return false
}

func IsArray(value php.Value) bool {
	switch value.(type) {
	case php.List, *php.Object:
		return true
	}

	return false
}

// Boolean is Laravel's `boolean` rule: true, false, 1, 0, "1" and "0".
func Boolean(value php.Value) bool {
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

// Integer is Laravel's `integer` rule (FILTER_VALIDATE_INT).
func Integer(value php.Value) bool {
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

// Numeric is PHP's is_numeric, with the number.
func Numeric(value php.Value) (float64, bool) {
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

// Whole is PHP's `(int)` of a value.
func Whole(value php.Value) int64 {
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
		if number, isNumber := Numeric(value); isNumber {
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

// String is PHP's `(string)` of a value that is no array.
func String(value php.Value) string {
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

// Truthy is PHP's `(bool)` of a value.
func Truthy(value php.Value) bool {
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
func ParseTime(text string) (time.Time, bool) {
	for _, layout := range timeLayouts {
		if at, err := time.Parse(layout, text); err == nil {
			return at, true
		}
	}

	return time.Time{}, false
}

// From is a value decoded by encoding/json in PHP's terms: a whole number is an Int,
// and an object's keys are put in order, as nothing else tells their order.
func From(value any) php.Value {
	switch value := value.(type) {
	case float64:
		if value == math.Trunc(value) && math.Abs(value) < 1<<53 {
			return php.Int(int64(value))
		}

		return php.Float(value)
	case []any:
		list := make(php.List, len(value))
		for i, item := range value {
			list[i] = From(item)
		}

		return list
	case map[string]any:
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		object := php.NewObject()
		for _, key := range keys {
			object.Set(key, From(value[key]))
		}

		return object
	}

	return value
}

// ReturnAddress is the check ApplicationController::partnerClient makes of a partner
// application's return address with parse_url: a host, no fragment, and https, or http
// to localhost, 127.0.0.1 or [::1]. The scheme and host keep the case they were sent in.
func ReturnAddress(text string) bool {
	scheme, rest, found := strings.Cut(text, "://")
	if !found || strings.Contains(text, "#") {
		return false
	}
	authority, _, _ := strings.Cut(rest, "/")
	authority, _, _ = strings.Cut(authority, "?")
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		authority = authority[at+1:]
	}
	host := authority
	if strings.HasPrefix(authority, "[") {
		end := strings.Index(authority, "]")
		if end < 0 {
			return false
		}
		host = authority[:end+1]
	} else if colon := strings.LastIndex(authority, ":"); colon >= 0 {
		host = authority[:colon]
	}
	if host == "" {
		return false
	}
	local := host == "localhost" || host == "127.0.0.1" || host == "[::1]"

	return scheme == "https" || (scheme == "http" && local)
}

// startsWithAny is Str::startsWith with several prefixes; an empty one never matches.
func startsWithAny(text string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if prefix != "" && strings.HasPrefix(text, prefix) {
			return true
		}
	}

	return false
}
