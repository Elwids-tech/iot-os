package devices

import (
	"app/support/logic"
	"app/support/php"
)

// The bounded JSON Logic of device profiles lives in support/logic, shared with the
// profile domain; these are its names here.

// hexColour is the `hex_color` format of a parameter.
var hexColour = logic.HexColour

// strictBase64 is `base64_decode($text, true) !== false`.
func strictBase64(text string) bool { return logic.StrictBase64(text) }

// evaluate is RestrictedExpression::evaluate: bounded JSON Logic over the given inputs.
func evaluate(expression php.Value, inputs map[string]php.Value) (php.Value, error) {
	return logic.Evaluate(expression, inputs)
}

// arithmetic is array_sum, array_product and subtraction: whole while the inputs are.
func arithmetic(operator string, values []php.Value) php.Value {
	return logic.Arithmetic(operator, values)
}

// compare is PHP 8's `<=>` of scalars.
func compare(a, b php.Value) int { return logic.Compare(a, b) }

func isText(value php.Value) bool {
	_, text := value.(string)

	return text
}
