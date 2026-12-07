package devices

import (
	"encoding/base64"
	"errors"
	"math"
	"regexp"
	"strings"

	"app/support/php"
	"app/support/rules"
)

// hexColour is the `hex_color` format of a parameter.
var hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// strictBase64 is `base64_decode($text, true) !== false`: only the alphabet, padding at
// the end, and whitespace, which PHP skips.
func strictBase64(text string) bool {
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

// errExpression is RestrictedExpression's InvalidArgumentException: the rule cannot be
// evaluated, so the value does not pass.
var errExpression = errors.New("the expression cannot be evaluated")

// evaluate is RestrictedExpression::evaluate: bounded JSON Logic over the given inputs.
func evaluate(expression php.Value, inputs map[string]php.Value) (php.Value, error) {
	switch node := expression.(type) {
	case php.List:
		values := make(php.List, len(node))
		for i, item := range node {
			value, err := evaluate(item, inputs)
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
				return nil, errExpression
			}

			return value, nil
		}
		list, isList := operands.(php.List)
		if !isList {
			list = php.List{operands}
		}
		values := make([]php.Value, len(list))
		for i, item := range list {
			value, err := evaluate(item, inputs)
			if err != nil {
				return nil, err
			}
			values[i] = value
		}
		if strings.Contains("+-*/", operator) && len(operator) == 1 {
			for _, value := range values {
				if _, isNumber := numberOf(value); !isNumber {
					return nil, errExpression
				}
			}
			if operator == "/" && looseEqual(index(values, 1), php.Int(0)) {
				return nil, errExpression
			}
		}
		arity := map[string][2]int{"and": {1, 100}, "or": {1, 100}, "!": {1, 1}, "==": {2, 2}, "===": {2, 2}, "!=": {2, 2}, "!==": {2, 2},
			">": {2, 2}, ">=": {2, 2}, "<": {2, 2}, "<=": {2, 2}, "+": {2, 100}, "-": {2, 2}, "*": {2, 100}, "/": {2, 2}, "in": {2, 2}}
		bounds, known := arity[operator]
		if !known || len(values) < bounds[0] {
			return nil, errExpression
		}
		var result php.Value
		switch operator {
		case "and":
			result = true
			for _, value := range values {
				result = result.(bool) && truthyLogic(value)
			}
		case "or":
			result = false
			for _, value := range values {
				result = result.(bool) || truthyLogic(value)
			}
		case "!":
			result = !truthyLogic(values[0])
		case "==":
			result = looseEqual(values[0], values[1])
		case "===":
			result = identical(values[0], values[1])
		case "!=":
			result = !looseEqual(values[0], values[1])
		case "!==":
			result = !identical(values[0], values[1])
		case ">":
			result = compare(values[0], values[1]) > 0
		case ">=":
			result = compare(values[0], values[1]) >= 0
		case "<":
			result = compare(values[0], values[1]) < 0
		case "<=":
			result = compare(values[0], values[1]) <= 0
		case "+", "*":
			result = arithmetic(operator, values)
		case "-":
			result = arithmetic("-", values[:2])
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
					found = found || identical(item, values[0])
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
			return nil, errExpression
		}

		return result, nil
	}

	return expression, nil
}

// truthyLogic is the expression's truth: false, null, 0, 0.0, ” and [] are false.
func truthyLogic(value php.Value) bool {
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

// arithmetic is array_sum, array_product and subtraction: whole while the inputs are.
func arithmetic(operator string, values []php.Value) php.Value {
	whole := true
	for _, value := range values {
		_, isInt := value.(php.Int)
		whole = whole && isInt
	}
	if whole {
		total := int64(values[0].(php.Int))
		for _, value := range values[1:] {
			switch operator {
			case "+":
				total += int64(value.(php.Int))
			case "*":
				total *= int64(value.(php.Int))
			case "-":
				total -= int64(value.(php.Int))
			}
		}

		return php.Int(total)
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

// compare is PHP 8's `<=>` of scalars: numbers by value, numeric text as a number, a
// boolean or null against anything as booleans, other text by its bytes.
func compare(a, b php.Value) int {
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
