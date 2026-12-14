// Package contracts is ContractValidator: a value held against a JSON Schema of the
// repository's contracts/ as the PHP application's opis/json-schema 2.6
// CompliantValidator holds it (50 errors at most, not stopping at the first), and its
// violations reported as ContractValidator reports them.
//
// Only what the contracts it is used for need is here: draft 2020-12's type, const,
// enum, minLength, maxLength, pattern, minimum, maximum, minItems, maxItems,
// uniqueItems, items, required, propertyNames, properties, additionalProperties, if,
// anyOf, allOf, not and local $ref. A schema with another keyword is refused when it is
// loaded, so nothing is silently not checked.
package contracts

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"app/support/php"
)

// maxErrors is ContractRegistry::MAX_ERRORS.
const maxErrors = 50

// Violation is a ContractViolation: the keyword that failed, where (a JSON pointer
// into the value) and, for `required`, the fields missing.
type Violation struct {
	Keyword          string
	InstanceLocation string
	Missing          []string
}

func (v Violation) String() string {
	return v.Keyword + "\x00" + v.InstanceLocation + "\x00" + strings.Join(v.Missing, ",")
}

// Schema is a loaded contract schema.
type Schema struct {
	root *node
}

var (
	loaded   = map[string]*Schema{}
	loadedMu sync.Mutex
)

// Load reads the schema at path (relative to the contracts directory), once.
func Load(contractsDir, path string) (*Schema, error) {
	full := filepath.Join(contractsDir, path)
	loadedMu.Lock()
	defer loadedMu.Unlock()
	if schema, done := loaded[full]; done {
		return schema, nil
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return nil, err
	}
	document, isJSON := php.Decode(raw)
	if !isJSON {
		return nil, fmt.Errorf("%s is not JSON", path)
	}
	c := compiler{document: document, refs: map[string]*node{}}
	root, err := c.compile(document, "#")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	schema := &Schema{root: root}
	loaded[full] = schema

	return schema, nil
}

// Validate is ContractValidator::validate: the violations of value, sorted by place and
// keyword, each once. Value is as the PHP application holds it: json_encode and
// json_decode turn an empty or 0..n-1 keyed array into a JSON array.
func (s *Schema) Validate(value php.Value) []Violation {
	err := s.root.validate(&context{data: normalize(value), shared: &shared{}})
	if err == nil {
		return nil
	}
	var found []Violation
	collect(err, &found)
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].InstanceLocation != found[j].InstanceLocation {
			return found[i].InstanceLocation < found[j].InstanceLocation
		}

		return found[i].Keyword < found[j].Keyword
	})
	seen := map[string]bool{}
	unique := []Violation{}
	for _, violation := range found {
		if !seen[violation.String()] {
			seen[violation.String()] = true
			unique = append(unique, violation)
		}
	}

	return unique
}

// normalize is json_decode(json_encode($value)) as values: lists where PHP writes
// lists, whole floats kept floats.
func normalize(value php.Value) php.Value {
	switch value := value.(type) {
	case *php.Object:
		if listed, isList := php.Array(value).(php.List); isList {
			return normalize(listed)
		}
		out := php.NewObject()
		for _, key := range value.Keys {
			out.Set(key, normalize(value.Values[key]))
		}

		return out
	case php.List:
		out := make(php.List, len(value))
		for i, item := range value {
			out[i] = normalize(item)
		}

		return out
	}

	return value
}

/* ------------------------------------------------------------------ errors */

// failure is a ValidationError: a keyword (” for several of one schema's keywords),
// where, its arguments and the errors under it.
type failure struct {
	keyword  string
	at       []string
	missing  []string
	extra    []string // additionalProperties: the properties it judged
	declared *node    // additionalProperties: the schema it belongs to
	children []*failure
}

// reportedParents is ContractValidator::REPORTED_PARENTS (of those this package has).
var reportedParents = []string{"anyOf"}

func collect(f *failure, found *[]Violation) {
	if f.keyword != "" && (len(f.children) == 0 || slices.Contains(reportedParents, f.keyword)) {
		if f.keyword != "additionalProperties" || hasUndeclared(f) {
			var missing []string
			if f.keyword == "required" {
				missing = f.missing
			}
			*found = append(*found, Violation{Keyword: f.keyword, InstanceLocation: pointer(f.at), Missing: missing})
		}
	}
	for _, child := range f.children {
		collect(child, found)
	}
}

// hasUndeclared is ContractValidator::hasUndeclaredProperty: whether a property it
// judged is one its schema does not name.
func hasUndeclared(f *failure) bool {
	for _, name := range f.extra {
		if _, named := f.declared.properties[name]; !named {
			return true
		}
	}

	return false
}

func pointer(path []string) string {
	var out strings.Builder
	for _, part := range path {
		out.WriteString("/" + strings.ReplaceAll(strings.ReplaceAll(part, "~", "~0"), "/", "~1"))
	}

	return out.String()
}

/* ----------------------------------------------------------------- context */

// shared is what opis keeps while one schema judges a value: the properties checked.
type shared struct {
	checked []string
}

type context struct {
	data   php.Value
	path   []string
	shared *shared
}

// push is pushDataPath: the value under key.
func (c *context) push(key string, data php.Value) *context {
	return &context{data: data, path: append(slices.Clone(c.path), key), shared: &shared{}}
}

// dataType is currentDataType: integer for a whole number.
func dataType(value php.Value) string {
	switch value := value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case php.Int:
		return "integer"
	case php.Float:
		if f := float64(value); !math.IsInf(f, 0) && f == math.Trunc(f) {
			return "integer"
		}

		return "number"
	case php.List:
		return "array"
	case *php.Object:
		return "object"
	}

	return ""
}

// superType is Helper::getJsonSuperType.
func superType(t string) string {
	if t == "integer" {
		return "number"
	}

	return ""
}

func number(value php.Value) (float64, bool) {
	switch value := value.(type) {
	case php.Int:
		return float64(value), true
	case php.Float:
		return float64(value), true
	}

	return 0, false
}

// equals is Helper::equals.
func equals(a, b php.Value) bool {
	ta, tb := dataType(a), dataType(b)
	if superType(ta) != "" {
		ta = superType(ta)
	}
	if superType(tb) != "" {
		tb = superType(tb)
	}
	if ta == "" || ta != tb {
		return false
	}
	switch ta {
	case "number":
		x, _ := number(a)
		y, _ := number(b)

		return x == y
	case "array":
		x, y := a.(php.List), b.(php.List)
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equals(x[i], y[i]) {
				return false
			}
		}

		return true
	case "object":
		x, y := a.(*php.Object), b.(*php.Object)
		if len(x.Keys) != len(y.Keys) {
			return false
		}
		for _, key := range x.Keys {
			other, found := y.Get(key)
			if !found || !equals(x.Values[key], other) {
				return false
			}
		}

		return true
	}

	return a == b
}

/* ------------------------------------------------------------------ schema */

type node struct {
	always   *bool // a boolean schema
	types    []string
	hasConst bool
	constant php.Value
	enum     []php.Value
	hasEnum  bool

	minLength, maxLength *int
	pattern              *regexp.Regexp
	minimum, maximum     *float64

	minItems, maxItems *int
	uniqueItems        bool
	items              *node

	required             []string
	propertyNames        *node
	properties           map[string]*node
	propertyOrder        []string
	additional           *node
	hasAdditional        bool
	ifSchema, thenSchema *node
	anyOf, allOf         []*node
	not                  *node
	ref                  string
	refTo                *node
}

type compiler struct {
	document php.Value
	refs     map[string]*node
}

var annotations = map[string]bool{"$schema": true, "$id": true, "$defs": true, "title": true, "description": true}

func (c *compiler) compile(raw php.Value, at string) (*node, error) {
	if always, isBool := raw.(bool); isBool {
		return &node{always: &always}, nil
	}
	object, isObject := raw.(*php.Object)
	if !isObject {
		return nil, fmt.Errorf("%s is no schema", at)
	}
	n := &node{}
	for _, key := range object.Keys {
		value := object.Values[key]
		var err error
		switch key {
		case "type":
			switch value := value.(type) {
			case string:
				n.types = []string{value}
			case php.List:
				for _, one := range value {
					n.types = append(n.types, one.(string))
				}
			}
		case "const":
			n.hasConst, n.constant = true, value
		case "enum":
			n.hasEnum = true
			n.enum = value.(php.List)
		case "minLength":
			n.minLength = whole(value)
		case "maxLength":
			n.maxLength = whole(value)
		case "pattern":
			n.pattern, err = pcre(value.(string))
		case "minimum":
			f, _ := number(value)
			n.minimum = &f
		case "maximum":
			f, _ := number(value)
			n.maximum = &f
		case "minItems":
			n.minItems = whole(value)
		case "maxItems":
			n.maxItems = whole(value)
		case "uniqueItems":
			n.uniqueItems = value.(bool)
		case "items":
			n.items, err = c.compile(value, at+"/items")
		case "required":
			for _, one := range value.(php.List) {
				n.required = append(n.required, one.(string))
			}
		case "propertyNames":
			n.propertyNames, err = c.compile(value, at+"/propertyNames")
		case "properties":
			n.properties = map[string]*node{}
			named := value.(*php.Object)
			for _, name := range named.Keys {
				if n.properties[name], err = c.compile(named.Values[name], at+"/properties/"+name); err != nil {
					break
				}
				n.propertyOrder = append(n.propertyOrder, name)
			}
		case "additionalProperties":
			n.hasAdditional = true
			n.additional, err = c.compile(value, at+"/additionalProperties")
		case "if":
			n.ifSchema, err = c.compile(value, at+"/if")
		case "then":
			n.thenSchema, err = c.compile(value, at+"/then")
		case "anyOf", "allOf":
			var list []*node
			for i, one := range value.(php.List) {
				compiled, failed := c.compile(one, at+"/"+key+"/"+strconv.Itoa(i))
				if failed != nil {
					err = failed

					break
				}
				list = append(list, compiled)
			}
			if key == "anyOf" {
				n.anyOf = list
			} else {
				n.allOf = list
			}
		case "not":
			n.not, err = c.compile(value, at+"/not")
		case "$ref":
			n.ref = value.(string)
			n.refTo, err = c.resolve(n.ref)
		default:
			if !annotations[key] {
				return nil, fmt.Errorf("%s: the keyword %s is not supported", at, key)
			}
		}
		if err != nil {
			return nil, err
		}
	}

	return n, nil
}

// resolve compiles a local reference once; a reference to a schema being compiled is
// filled in when it is done.
func (c *compiler) resolve(ref string) (*node, error) {
	if found, done := c.refs[ref]; done {
		return found, nil
	}
	if !strings.HasPrefix(ref, "#/") {
		return nil, fmt.Errorf("only local references are supported, not %s", ref)
	}
	at := c.document
	for _, part := range strings.Split(ref[2:], "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		object, isObject := at.(*php.Object)
		if !isObject {
			return nil, fmt.Errorf("%s does not resolve", ref)
		}
		at, _ = object.Get(part)
	}
	placeholder := &node{}
	c.refs[ref] = placeholder
	compiled, err := c.compile(at, ref)
	if err != nil {
		return nil, err
	}
	*placeholder = *compiled

	return placeholder, nil
}

func whole(value php.Value) *int {
	n, _ := number(value)
	i := int(n)

	return &i
}

// pcre is a pattern as preg_match reads it with /u: a `$` that ends it also takes a
// final newline before the end.
func pcre(pattern string) (*regexp.Regexp, error) {
	if strings.HasSuffix(pattern, "$") && !strings.HasSuffix(pattern, `\$`) {
		pattern = strings.TrimSuffix(pattern, "$") + `\n?\z`
	}

	return regexp.Compile(pattern)
}

/* -------------------------------------------------------------- validation */

// validate is ObjectSchema::doValidate: the keywords before the type's, the type's,
// then those after (and $ref); a group that fails ends the schema.
func (n *node) validate(c *context) *failure {
	if n.always != nil {
		if *n.always {
			return nil
		}

		return &failure{keyword: "$schema", at: c.path}
	}
	// pushSharedObject: each schema judged keeps its own checked properties.
	c = &context{data: c.data, path: c.path, shared: &shared{}}
	if f := group(c, n.before(c)); f != nil {
		return f
	}
	t := dataType(c.data)
	if f := group(c, n.ofType(c, t)); f != nil {
		return f
	}
	if super := superType(t); super != "" {
		if f := group(c, n.ofType(c, super)); f != nil {
			return f
		}
	}

	return group(c, n.after(c))
}

// check is one keyword: nil when it passes.
type check func() *failure

// group is applyKeywords: every keyword judged, one failure or several under ”.
func group(c *context, checks []check) *failure {
	var failed []*failure
	for _, one := range checks {
		if f := one(); f != nil {
			failed = append(failed, f)
		}
	}
	switch len(failed) {
	case 0:
		return nil
	case 1:
		return failed[0]
	}

	return &failure{at: c.path, children: failed}
}

func (n *node) before(c *context) []check {
	var checks []check
	if n.types != nil {
		checks = append(checks, func() *failure {
			t := dataType(c.data)
			if slices.Contains(n.types, t) || (superType(t) != "" && slices.Contains(n.types, superType(t))) {
				return nil
			}

			return &failure{keyword: "type", at: c.path}
		})
	}
	if n.hasConst {
		checks = append(checks, func() *failure {
			if equals(n.constant, c.data) {
				return nil
			}

			return &failure{keyword: "const", at: c.path}
		})
	}
	if n.hasEnum {
		checks = append(checks, func() *failure {
			// EnumKeyword: only the values of the data's own type (subtypes kept).
			t := dataType(c.data)
			for _, value := range n.enum {
				if dataType(value) == t && equals(value, c.data) {
					return nil
				}
			}

			return &failure{keyword: "enum", at: c.path}
		})
	}

	return checks
}

func (n *node) ofType(c *context, t string) []check {
	var checks []check
	switch t {
	case "string":
		text := c.data.(string)
		length := utf8.RuneCountInString(text)
		if n.minLength != nil && *n.minLength > 0 {
			checks = append(checks, func() *failure {
				if length >= *n.minLength {
					return nil
				}

				return &failure{keyword: "minLength", at: c.path}
			})
		}
		if n.maxLength != nil {
			checks = append(checks, func() *failure {
				if length <= *n.maxLength {
					return nil
				}

				return &failure{keyword: "maxLength", at: c.path}
			})
		}
		if n.pattern != nil {
			checks = append(checks, func() *failure {
				if n.pattern.MatchString(text) {
					return nil
				}

				return &failure{keyword: "pattern", at: c.path}
			})
		}
	case "number":
		value, _ := number(c.data)
		if n.minimum != nil {
			checks = append(checks, func() *failure {
				if value >= *n.minimum {
					return nil
				}

				return &failure{keyword: "minimum", at: c.path}
			})
		}
		if n.maximum != nil {
			checks = append(checks, func() *failure {
				if value <= *n.maximum {
					return nil
				}

				return &failure{keyword: "maximum", at: c.path}
			})
		}
	case "array":
		list := c.data.(php.List)
		if n.minItems != nil && *n.minItems > 0 {
			checks = append(checks, func() *failure {
				if len(list) >= *n.minItems {
					return nil
				}

				return &failure{keyword: "minItems", at: c.path}
			})
		}
		if n.maxItems != nil {
			checks = append(checks, func() *failure {
				if len(list) <= *n.maxItems {
					return nil
				}

				return &failure{keyword: "maxItems", at: c.path}
			})
		}
		if n.uniqueItems {
			checks = append(checks, func() *failure {
				for i := 0; i < len(list)-1; i++ {
					for j := i + 1; j < len(list); j++ {
						if equals(list[i], list[j]) {
							return &failure{keyword: "uniqueItems", at: c.path}
						}
					}
				}

				return nil
			})
		}
		if n.items != nil {
			checks = append(checks, func() *failure {
				var failed []*failure
				for i, item := range list {
					if f := n.items.validate(c.push(strconv.Itoa(i), item)); f != nil {
						failed = append(failed, f)
						if len(failed) >= maxErrors {
							break
						}
					}
				}
				if failed == nil {
					return nil
				}

				return &failure{keyword: "items", at: c.path, children: failed}
			})
		}
	case "object":
		object := c.data.(*php.Object)
		if n.required != nil {
			checks = append(checks, func() *failure {
				var missing []string
				for _, name := range n.required {
					if _, found := object.Get(name); !found {
						missing = append(missing, name)
						if len(missing) >= maxErrors {
							break
						}
					}
				}
				if missing == nil {
					return nil
				}

				return &failure{keyword: "required", at: c.path, missing: missing}
			})
		}
		if n.propertyNames != nil {
			checks = append(checks, func() *failure {
				for _, key := range object.Keys {
					if f := n.propertyNames.validate(&context{data: key, path: c.path, shared: &shared{}}); f != nil {
						return &failure{keyword: "propertyNames", at: c.path, children: []*failure{f}}
					}
				}

				return nil
			})
		}
		if n.properties != nil {
			checks = append(checks, func() *failure {
				var checked []string
				var failed []*failure
				for _, name := range n.order() {
					value, found := object.Get(name)
					if !found {
						continue
					}
					checked = append(checked, name)
					if f := n.properties[name].validate(c.push(name, value)); f != nil {
						failed = append(failed, f)
						if len(failed) >= maxErrors {
							break
						}
					}
				}
				if failed != nil {
					return &failure{keyword: "properties", at: c.path, children: failed}
				}
				for _, name := range checked {
					if !slices.Contains(c.shared.checked, name) {
						c.shared.checked = append(c.shared.checked, name)
					}
				}

				return nil
			})
		}
		if n.hasAdditional {
			checks = append(checks, func() *failure {
				var unchecked []string
				for _, key := range object.Keys {
					if !slices.Contains(c.shared.checked, key) {
						unchecked = append(unchecked, key)
					}
				}
				if len(unchecked) == 0 {
					return nil
				}
				if n.additional.always != nil {
					if *n.additional.always {
						return nil
					}

					return &failure{keyword: "additionalProperties", at: c.path, extra: unchecked, declared: n}
				}
				var failed []*failure
				for _, key := range unchecked {
					if f := n.additional.validate(c.push(key, object.Values[key])); f != nil {
						failed = append(failed, f)
						if len(failed) >= maxErrors {
							break
						}
					}
				}
				if failed == nil {
					return nil
				}

				return &failure{keyword: "additionalProperties", at: c.path, extra: unchecked, declared: n, children: failed}
			})
		}
	}

	return checks
}

func (n *node) after(c *context) []check {
	var checks []check
	if n.ifSchema != nil {
		checks = append(checks, func() *failure {
			if n.ifSchema.validate(c) != nil || n.thenSchema == nil {
				return nil
			}
			if f := n.thenSchema.validate(c); f != nil {
				return &failure{keyword: "then", at: c.path, children: []*failure{f}}
			}

			return nil
		})
	}
	if n.anyOf != nil {
		checks = append(checks, func() *failure {
			var failed []*failure
			for _, one := range n.anyOf {
				f := one.validate(c)
				if f == nil {
					return nil
				}
				failed = append(failed, f)
			}

			return &failure{keyword: "anyOf", at: c.path, children: failed}
		})
	}
	if n.allOf != nil {
		checks = append(checks, func() *failure {
			for _, one := range n.allOf {
				if f := one.validate(c); f != nil {
					return &failure{keyword: "allOf", at: c.path, children: []*failure{f}}
				}
			}

			return nil
		})
	}
	if n.not != nil {
		checks = append(checks, func() *failure {
			if n.not.validate(c) == nil {
				return &failure{keyword: "not", at: c.path}
			}

			return nil
		})
	}
	if n.refTo != nil {
		checks = append(checks, func() *failure {
			if f := n.refTo.validate(c); f != nil {
				return &failure{keyword: "$ref", at: c.path, children: []*failure{f}}
			}

			return nil
		})
	}

	return checks
}

// order is the properties in the order the schema names them.
func (n *node) order() []string {
	if n.propertyOrder != nil {
		return n.propertyOrder
	}
	names := make([]string, 0, len(n.properties))
	for name := range n.properties {
		names = append(names, name)
	}
	sort.Strings(names)

	return names
}
