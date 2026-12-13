package profiles

import (
	"strconv"
	"strings"

	"app/support/php"
)

// diagnostic is ProfileDiagnostic: a problem with the draft, a code, a message and
// where in the draft it is.
type diagnostic struct {
	Code    string
	Message string
	Pointer string
}

func (d diagnostic) view() *php.Object {
	row := php.NewObject()
	row.Set("code", d.Code)
	row.Set("message", d.Message)
	row.Set("pointer", d.Pointer)

	return row
}

// arity is RestrictedExpression::ARITY: the operators an expression may use, with the
// fewest and most inputs each takes.
var arity = map[string][2]int{
	"and": {1, 100}, "or": {1, 100}, "!": {1, 1}, "==": {2, 2}, "===": {2, 2}, "!=": {2, 2}, "!==": {2, 2},
	">": {2, 2}, ">=": {2, 2}, "<": {2, 2}, "<=": {2, 2}, "+": {2, 100}, "-": {2, 2}, "*": {2, 100}, "/": {2, 2}, "in": {2, 2},
}

// expressionDiagnostics is RestrictedExpression::diagnostics: bounded JSON Logic, at
// most 1000 nodes and 32 levels, the operators above with their number of inputs,
// and `var` naming one of the declared variables.
func expressionDiagnostics(expression php.Value, variables []string, pointer, prefix string) []diagnostic {
	var found []diagnostic
	nodes := 0
	var inspect func(node php.Value, path string, depth int, literal bool)
	inspect = func(node php.Value, path string, depth int, literal bool) {
		fail := func(code, message string) {
			found = append(found, diagnostic{Code: prefix + "." + code, Message: message, Pointer: path})
		}
		nodes++
		if nodes > 1000 || depth > 32 {
			fail("expression_too_complex", "Use fewer than 1000 nodes and 32 nesting levels.")

			return
		}
		list, isList := node.(php.List)
		object, isObject := node.(*php.Object)
		if !isList && !isObject {
			if !literal {
				fail("invalid_expression", "An expression must be a JSON Logic object.")
			}

			return
		}
		if literal && isList {
			for i, item := range list {
				if nodes > 1000 {
					break
				}
				inspect(item, path+"/"+strconv.Itoa(i), depth+1, true)
			}

			return
		}
		if isList || len(object.Keys) != 1 {
			fail("invalid_expression", "Each expression must contain exactly one operator.")

			return
		}
		operator := object.Keys[0]
		operands := object.Values[operator]
		if operator == "var" {
			variable := operands
			if one, isOne := operands.(php.List); isOne && len(one) == 1 {
				variable = one[0]
			} else if named, isNamed := operands.(*php.Object); isNamed && len(named.Keys) == 1 {
				// `$operands[0]` of an array without the key 0.
				variable = nil
			}
			name, isText := variable.(string)
			declared := false
			for _, v := range variables {
				if isText && v == name {
					declared = true
				}
			}
			if !declared {
				fail("unsupported_variable", "Choose a declared input: "+strings.Join(variables, ", ")+".")
			}

			return
		}
		bounds, known := arity[operator]
		if !known {
			fail("unsupported_operator", `The operator "`+operator+`" is not supported.`)

			return
		}
		inputs, isInputs := operands.(php.List)
		if !isInputs {
			inputs = php.List{operands}
		}
		if len(inputs) < bounds[0] || len(inputs) > bounds[1] {
			fail("invalid_arity", "Check the number of inputs for "+operator+".")
		}
		for i, operand := range inputs {
			if nodes > 1000 {
				break
			}
			inspect(operand, path+"/"+operator+"/"+strconv.Itoa(i), depth+1, true)
		}
	}
	inspect(expression, pointer, 0, false)

	return found
}

// logicDiagnostics is JsonLogicValidator::validateDefinition: a parameter's validation
// uses the json_logic engine, a rule object that is not bare arithmetic over `value`
// and `previous_value`, a diagnostic code and a message.
func logicDiagnostics(definition php.Value, pointer string) []diagnostic {
	if definition == nil {
		return nil
	}
	var found []diagnostic
	if at(definition, "engine") != "json_logic" {
		found = append(found, diagnostic{"validation_logic.unsupported_engine", "Validation must use the json_logic engine.", pointer + "/engine"})
	}
	rule := at(definition, "rule")
	_, isList := rule.(php.List)
	object, isObject := rule.(*php.Object)
	if !isList && !isObject {
		found = append(found, diagnostic{"validation_logic.missing_rule", "Validation requires a rule object.", pointer + "/rule"})
	} else {
		if isObject && len(object.Keys) > 0 {
			switch object.Keys[0] {
			case "+", "-", "*", "/":
				found = append(found, diagnostic{"validation_logic.non_boolean_rule", "Wrap arithmetic in a comparison so validation produces a Boolean result.", pointer + "/rule"})
			}
		}
		found = append(found, expressionDiagnostics(rule, []string{"value", "previous_value"}, pointer+"/rule", "validation_logic")...)
	}
	for _, field := range []string{"diagnostic_code", "message"} {
		text, isText := at(definition, field).(string)
		if !isText || strings.Trim(text, " \t\n\r\x00\x0B") == "" {
			found = append(found, diagnostic{"validation_logic.missing_" + field, "Provide a " + strings.ReplaceAll(field, "_", " ") + ".", pointer + "/" + field})
		}
	}

	return found
}
