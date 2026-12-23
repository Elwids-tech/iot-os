package rules

import (
	"strings"

	"app/support/php"
)

// Validated is Laravel's `validated()` for fields that passed Validate with the same
// rules: only what a rule names, in the rules' order, wildcards after the others. An
// array whose own rows have rules is made of those rows' fields.
func Validated(fields *php.Object, written [][2]string) *php.Object {
	type named struct {
		path  string
		array bool
	}
	var plain, rows []named
	for _, one := range written {
		array := false
		for _, rule := range rulesOf(one[1]) {
			array = array || rule.name == "array" && len(rule.args) == 0
		}
		if !strings.Contains(one[0], "*") {
			plain = append(plain, named{one[0], array})

			continue
		}
		for _, path := range rowsOf(fields, "", strings.Split(one[0], ".")) {
			rows = append(rows, named{path, array})
		}
	}
	all := append(plain, rows...)
	out := php.NewObject()
	made := map[*php.Object]bool{out: true}
	for _, one := range all {
		value, sent := lookup(fields, one.path)
		if !sent {
			continue
		}
		if one.array && value != nil {
			inner := false
			for _, other := range all {
				inner = inner || strings.HasPrefix(other.path, one.path+".")
			}
			if inner {
				continue
			}
		}
		into := out
		parts := strings.Split(one.path, ".")
		for _, part := range parts[:len(parts)-1] {
			next, isObject := into.Values[part].(*php.Object)
			if !isObject || !made[next] {
				next = php.NewObject()
				made[next] = true
				into.Set(part, next)
			}
			into = next
		}
		into.Set(parts[len(parts)-1], value)
	}
	var finished func(object *php.Object)
	finished = func(object *php.Object) {
		for _, key := range object.Keys {
			if inside, isObject := object.Values[key].(*php.Object); isObject && made[inside] {
				finished(inside)
				object.Values[key] = php.Array(inside)
			}
		}
	}
	finished(out)

	return out
}
