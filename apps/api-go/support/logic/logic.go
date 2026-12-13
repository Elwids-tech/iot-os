// Package logic is the bounded JSON Logic of device profiles (RestrictedExpression):
// what a calculation computes and what a validation rule checks, with PHP 8's
// comparisons, shared by the device and profile domains.
package logic

import (
	"encoding/base64"
	"math"
	"regexp"
	"slices"
	"strings"

	"app/support/php"
	"app/support/rules"
)

// HexColour is the `hex_color` format of a parameter.
var HexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// StrictBase64 is `base64_decode($text, true) !== false`: only the alphabet, padding at
// the end, and whitespace, which PHP skips.
func StrictBase64(text string) bool {
	cleaned := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}

		return r
	}, text)
	unpadded := strings.TrimRight(cleaned, "=")
	if len(cleaned)-len(unpadded) > 2 {
		return false
	}
	_, err := base64.RawStdEncoding.DecodeString(unpadded)

	return err == nil || (len(unpadded)%4 == 1 && validAlphabet(unpadded))
}

func validAlphabet(text string) bool {
	for _, r := range text {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '/') {
			return false
		}
	}

	return true
}

// Failure is RestrictedExpression's InvalidArgumentException: the expression cannot be
// evaluated over these inputs, and why, in PHP's words.
type Failure struct{ Message string }

func (f *Failure) Error() string { return f.Message }

func fail(message string) error { return &Failure{Message: message} }

// Evaluate is RestrictedExpression::evaluate: bounded JSON Logic over the given inputs.
func Evaluate(expression php.Value, inputs map[string]php.Value) (php.Value, error) {
	switch node := expression.(type) {
	case php.List:
		values := make(php.List, len(node))
		for i, item := range node {
			value, err := Evaluate(item, inputs)
			if err != nil {
				return nil, err
			}
			values[i] = value
		}

		return values, nil
	case *php.Object:
		if len(node.Keys) == 0 {
			return php.List{}, nil
		}
		operator := node.Keys[0]
		operands := node.Values[operator]
		if operator == "var" {
			alias := operands
			if list, isList := operands.(php.List); isList {
				alias = index(list, 0)
			} else if object, isObject := operands.(*php.Object); isObject {
				alias = object.Values[object.Keys[0]]
			}
			value, found := inputs[rules.String(alias)]
			if !found {
				return nil, fail("Provide a sample value for " + rules.String(alias) + ".")
			}

			return value, nil
		}
		list, isList := operands.(php.List)
		if !isList {
			list = php.List{operands}
		}
		values := make([]php.Value, len(list))
		for i, item := range list {
			value, err := Evaluate(item, inputs)
			if err != nil {
				return nil, err
			}
			values[i] = value
		}
		if strings.Contains("+-*/", operator) && len(operator) == 1 {
			for _, value := range values {
				if _, isNumber := numberOf(value); !isNumber {
					return nil, fail("Arithmetic inputs must be numbers.")
				}
			}
			if operator == "/" && LooseEqual(index(values, 1), php.Int(0)) {
				return nil, fail("Division by zero is not defined.")
			}
		}
		arity := map[string][2]int{"and": {1, 100}, "or": {1, 100}, "!": {1, 1}, "==": {2, 2}, "===": {2, 2}, "!=": {2, 2}, "!==": {2, 2},
			">": {2, 2}, ">=": {2, 2}, "<": {2, 2}, "<=": {2, 2}, "+": {2, 100}, "-": {2, 2}, "*": {2, 100}, "/": {2, 2}, "in": {2, 2}}
		bounds, known := arity[operator]
		if !known || len(values) < bounds[0] {
			// PHP reads past the operands it has; the checked expressions never get here.
			return nil, fail("Unsupported expression.")
		}
		var result php.Value
		switch operator {
		case "and":
			result = true
			for _, value := range values {
				result = result.(bool) && Truthy(value)
			}
		case "or":
			result = false
			for _, value := range values {
				result = result.(bool) || Truthy(value)
			}
		case "!":
			result = !Truthy(values[0])
		case "==":
			result = LooseEqual(values[0], values[1])
		case "===":
			result = Identical(values[0], values[1])
		case "!=":
			result = !LooseEqual(values[0], values[1])
		case "!==":
			result = !Identical(values[0], values[1])
		case ">":
			result = Compare(values[0], values[1]) > 0
		case ">=":
			result = Compare(values[0], values[1]) >= 0
		case "<":
			result = Compare(values[0], values[1]) < 0
		case "<=":
			result = Compare(values[0], values[1]) <= 0
		case "+", "*":
			result = Arithmetic(operator, values)
		case "-":
			result = Arithmetic("-", values[:2])
		case "/":
			a, _ := numberOf(values[0])
			b, _ := numberOf(values[1])
			x, aInt := values[0].(php.Int)
			y, bInt := values[1].(php.Int)
			if aInt && bInt && int64(x)%int64(y) == 0 {
				result = php.Int(int64(x) / int64(y))
			} else {
				result = php.Float(a / b)
			}
		case "in":
			switch haystack := values[1].(type) {
			case php.List:
				found := false
				for _, item := range haystack {
					found = found || Identical(item, values[0])
				}
				result = found
			case string:
				needle, isText := values[0].(string)
				result = isText && strings.Contains(haystack, needle)
			default:
				result = false
			}
		}
		if number, isFloat := result.(php.Float); isFloat && (math.IsInf(float64(number), 0) || math.IsNaN(float64(number))) {
			return nil, fail("The result is outside the supported numeric range.")
		}

		return result, nil
	}

	return expression, nil
}

// Truthy is the expression's truth: false, null, 0, 0.0, ” and [] are false.
func Truthy(value php.Value) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case php.Int:
		return value != 0
	case php.Float:
		return value != 0
	case string:
		return value != ""
	case php.List:
		return len(value) > 0
	case *php.Object:
		return len(value.Keys) > 0
	}

	return true
}

// Arithmetic is array_sum, array_product and subtraction: whole while the inputs are.
func Arithmetic(operator string, values []php.Value) php.Value {
	whole := true
	for _, value := range values {
		_, isInt := value.(php.Int)
		whole = whole && isInt
	}
	if whole {
		// PHP carries on in floats once a whole result leaves the 64-bit range.
		total, exact := int64(values[0].(php.Int)), true
		for _, value := range values[1:] {
			next := int64(value.(php.Int))
			switch operator {
			case "+":
				sum := total + next
				exact = exact && !((next > 0 && sum < total) || (next < 0 && sum > total))
				total = sum
			case "*":
				product := total * next
				exact = exact && (total == 0 || (product/total == next && !(total == -1 && next == math.MinInt64) && !(next == -1 && total == math.MinInt64)))
				total = product
			case "-":
				difference := total - next
				exact = exact && !((next > 0 && difference > total) || (next < 0 && difference < total))
				total = difference
			}
			if !exact {
				break
			}
		}
		if exact {
			return php.Int(total)
		}
	}
	total, _ := numberOf(values[0])
	for _, value := range values[1:] {
		number, _ := numberOf(value)
		switch operator {
		case "+":
			total += number
		case "*":
			total *= number
		case "-":
			total -= number
		}
	}

	return php.Float(total)
}

// Compare is PHP 8's `<=>` of scalars: numbers by value, numeric text as a number, a
// boolean or null against anything as booleans, other text by its bytes.
func Compare(a, b php.Value) int {
	_, aBool := a.(bool)
	_, bBool := b.(bool)
	if aBool || bBool || (a == nil) != (b == nil) && !isText(a) && !isText(b) {
		return boolCompare(rules.Truthy(a), rules.Truthy(b))
	}
	if a == nil && isText(b) || b == nil && isText(a) {
		return strings.Compare(rules.String(a), rules.String(b))
	}
	x, aNumber := numberOf(a)
	y, bNumber := numberOf(b)
	aText, aIsText := a.(string)
	bText, bIsText := b.(string)
	switch {
	case aNumber && bNumber:
		return floatCompare(x, y)
	case aNumber && bIsText:
		if number, numeric := rules.Numeric(bText); numeric {
			return floatCompare(x, number)
		}

		return strings.Compare(rules.String(a), bText)
	case aIsText && bNumber:
		if number, numeric := rules.Numeric(aText); numeric {
			return floatCompare(number, y)
		}

		return strings.Compare(aText, rules.String(b))
	case aIsText && bIsText:
		first, firstNumeric := rules.Numeric(aText)
		second, secondNumeric := rules.Numeric(bText)
		if firstNumeric && secondNumeric {
			return floatCompare(first, second)
		}

		return strings.Compare(aText, bText)
	}

	return boolCompare(rules.Truthy(a), rules.Truthy(b))
}

func isText(value php.Value) bool {
	_, text := value.(string)

	return text
}

func floatCompare(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}

	return 0
}

func boolCompare(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}

	return -1
}

// index is a list's i-th item, or null.
func index(list php.List, i int) php.Value {
	if i < len(list) {
		return list[i]
	}

	return nil
}

// numberOf is a value that is an int or a float, as a number.
func numberOf(value php.Value) (float64, bool) {
	switch value := value.(type) {
	case php.Int:
		return float64(value), true
	case php.Float:
		return float64(value), true
	}

	return 0, false
}

// LooseEqual is PHP 8's `==`.
func LooseEqual(a, b php.Value) bool {
	if a == nil || b == nil {
		other := a
		if a == nil {
			other = b
		}
		if text, isText := other.(string); isText {
			return text == ""
		}

		return !rules.Truthy(other)
	}
	if x, isBool := a.(bool); isBool {
		return x == rules.Truthy(b)
	}
	if y, isBool := b.(bool); isBool {
		return y == rules.Truthy(a)
	}
	left, leftArray := php.ObjectOf(a)
	right, rightArray := php.ObjectOf(b)
	if leftArray || rightArray {
		if !leftArray || !rightArray || len(left.Keys) != len(right.Keys) {
			return false
		}
		for _, key := range left.Keys {
			other, has := right.Get(key)
			if !has || !LooseEqual(left.Values[key], other) {
				return false
			}
		}

		return true
	}
	x, xText := a.(string)
	y, yText := b.(string)
	if xText && yText {
		m, mNumber := rules.Numeric(x)
		n, nNumber := rules.Numeric(y)
		if mNumber && nNumber {
			return m == n
		}

		return x == y
	}
	m, mNumber := rules.Numeric(a)
	n, nNumber := rules.Numeric(b)
	if mNumber && nNumber {
		return m == n && !math.IsNaN(m)
	}
	// A number and text that is no number compare as text.
	return rules.String(a) == rules.String(b)
}

// Identical is PHP's `===` of two decoded JSON values: the same types, and an array's
// keys in the same order.
func Identical(a, b php.Value) bool {
	switch a := a.(type) {
	case php.List:
		other, isList := b.(php.List)
		if !isList || len(a) != len(other) {
			return false
		}
		for i := range a {
			if !Identical(a[i], other[i]) {
				return false
			}
		}

		return true
	case *php.Object:
		other, isObject := b.(*php.Object)
		if !isObject || !slices.Equal(a.Keys, other.Keys) {
			return false
		}
		for _, key := range a.Keys {
			if !Identical(a.Values[key], other.Values[key]) {
				return false
			}
		}

		return true
	}

	return a == b
}
