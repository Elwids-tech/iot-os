package profiles

import (
	"context"
	"math"
	"regexp"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/input"
	"app/support/logic"
	"app/support/php"
	"app/support/rules"
)

// previewRules are ProfilePreviewController's, in its order.
var previewRules = [][2]string{
	{"kind", "required|in:validation,conversion,calculation"},
	revisionRule,
	{"parameter", "required_if:kind,validation,conversion|array"},
	{"parameter.data_type", "required_if:kind,validation,conversion|in:boolean,integer,number,enum,string,timestamp,bytes"},
	{"parameter.kind", "sometimes|in:measurement,counter"},
	{"parameter.reports_state", "sometimes|boolean"},
	{"parameter.accepts_command", "sometimes|boolean"},
	{"parameter.counter_config", "nullable|array"},
	{"parameter.ingress_conversion", "nullable|array:source_unit,multiplier,offset"},
	{"parameter.format", "nullable|string"},
	{"parameter.validation_logic", "nullable|array"},
	{"value", "present_if:kind,validation,conversion"},
	{"previous_value", "nullable"},
	{"output_data_type", "sometimes|in:boolean,integer,number,string,timestamp,bytes"},
	{"expression", "required_if:kind,calculation|array"},
	{"inputs", "required_if:kind,calculation|array|max:100"},
	{"inputs.*.parameter_uuid", "required|uuid|distinct"},
	{"inputs.*.alias", "required|string|max:255|distinct"},
	{"samples", "required_if:kind,calculation|array"},
}

// hexSample is a six-digit colour, either case.
var hexSample = regexp.MustCompile(`(?i)^#[0-9a-f]{6}$`)

// previewParameterKeys are the parameter's keys the preview's rules name.
var previewParameterKeys = map[string]bool{"data_type": true, "kind": true, "reports_state": true, "accepts_command": true,
	"counter_config": true, "ingress_conversion": true, "format": true, "validation_logic": true}

// timestampShape is the start a preview's timestamp sample must have.
var timestampShape = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T`)

// matchesType is ProfilePreviewController::matchesType: whether a sample or a result
// is a value of the type.
func matchesType(value php.Value, dataType php.Value) bool {
	switch dataType {
	case "boolean":
		_, is := value.(bool)

		return is
	case "integer":
		var number float64
		switch v := value.(type) {
		case php.Int:
			number = float64(v)
		case php.Float:
			number = float64(v)
		default:
			return false
		}

		return !math.IsInf(number, 0) && !math.IsNaN(number) && math.Floor(number) == number && math.Abs(number) <= 9007199254740991
	case "number":
		switch v := value.(type) {
		case php.Int:
			return true
		case php.Float:
			return !math.IsInf(float64(v), 0) && !math.IsNaN(float64(v))
		}

		return false
	case "enum", "string":
		_, is := value.(string)

		return is
	case "bytes":
		text, is := value.(string)

		return is && logic.StrictBase64(text)
	case "timestamp":
		text, is := value.(string)
		if !is || !timestampShape.MatchString(text) {
			return false
		}
		_, parsed := rules.ParseTime(text)

		return parsed
	}

	return false
}

// convertSample is IngressConversion::apply: the incoming sample converted to the
// stored value, or a refusal on the field PHP names.
func convertSample(parameter *php.Object, value php.Value) (php.Value, error) {
	conversion, problem := ingressCheck(parameter)
	if problem != "" {
		return nil, input.Refuse(api.Refused("ingress_conversion", problem))
	}
	_, isInt := value.(php.Int)
	float, isFloat := value.(php.Float)
	if !isInt && (!isFloat || math.IsInf(float64(float), 0) || math.IsNaN(float64(float))) {
		return nil, input.Refuse(api.Refused("value", "The incoming sample must be a finite number."))
	}
	result := value
	if conversion != nil {
		result = logic.Arithmetic("+", []php.Value{
			logic.Arithmetic("*", []php.Value{value, at(conversion, "multiplier")}),
			at(conversion, "offset"),
		})
	}
	var outcome float64
	switch v := result.(type) {
	case php.Int:
		outcome = float64(v)
	case php.Float:
		outcome = float64(v)
	}
	integer := parameter.Values["data_type"] == "integer"
	if math.IsInf(outcome, 0) || math.IsNaN(outcome) || (integer && (math.Floor(outcome) != outcome || math.Abs(outcome) > 9007199254740991)) {
		return nil, input.Refuse(api.Refused("value", "The converted value must fit the stored numeric type without rounding."))
	}
	if integer {
		if _, whole := result.(php.Int); !whole {
			return php.Int(int64(outcome)), nil
		}
	}

	return result, nil
}

// sampleOf is `array_key_exists($alias, $samples)` and the sample: an alias that is a
// whole number names a list's item too, as PHP keys such an array.
func sampleOf(samples php.Value, alias string) (php.Value, bool) {
	switch s := samples.(type) {
	case *php.Object:
		return s.Get(alias)
	case php.List:
		i, err := strconv.Atoi(alias)
		if err != nil || strconv.Itoa(i) != alias || i < 0 || i >= len(s) {
			return nil, false
		}

		return s[i], true
	}

	return nil, false
}

// contextOf is the samples as an expression reads them.
func contextOf(samples php.Value) map[string]php.Value {
	context := map[string]php.Value{}
	switch s := samples.(type) {
	case *php.Object:
		for _, key := range s.Keys {
			context[key] = s.Values[key]
		}
	case php.List:
		for i, value := range s {
			context[strconv.Itoa(i)] = value
		}
	}

	return context
}

// Preview answers POST .../device-profiles/{profile}/preview: a sample checked against a
// parameter's type and rule, converted as it arrives, or a calculation worked out over
// samples, without changing the draft.
func Preview(r *web.Request) *web.Response {
	if refused := allowed(r, permissionValidate); refused != nil {
		return refused
	}
	fields := allInput(r)
	if invalid := rules.Validate(fields, previewRules); invalid.Any() {
		return invalid.Response()
	}
	expected := rules.Whole(fields.Values["draft_revision"])
	kind := fields.Values["kind"]
	var answer *php.Object
	err := snapshot(r.Context(), &expected, func(ctx context.Context, locked *profileRow) error {
		var found []diagnostic
		var result php.Value
		if kind == "validation" || kind == "conversion" {
			// The validated parameter holds only the keys the rules name, as Laravel's
			// validated() keeps them when nested keys have rules.
			sent, _ := php.ObjectOf(fields.Values["parameter"])
			parameter := php.NewObject()
			for _, key := range sent.Keys {
				if previewParameterKeys[key] {
					parameter.Set(key, sent.Values[key])
				}
			}
			value := fields.Values["value"]
			if kind == "conversion" {
				converted, err := convertSample(parameter, value)
				if err != nil {
					return err
				}
				value = converted
			}
			dataType := parameter.Values["data_type"]
			if !matchesType(value, dataType) {
				found = append(found, diagnostic{"preview.type_mismatch", "The sample must be a " + rules.String(dataType) + " value.", "/value"})
			}
			if parameter.Values["format"] == "hex_color" {
				text, isText := value.(string)
				if !isText || !hexSample.MatchString(text) {
					found = append(found, diagnostic{"preview.format_mismatch", "Use a six-digit color such as #3366ff.", "/value"})
				}
			}
			definition := parameter.Values["validation_logic"]
			found = append(found, logicDiagnostics(definition, "/parameter/validation_logic")...)
			if len(found) == 0 && definition != nil {
				outcome, err := logic.Evaluate(at(definition, "rule"), map[string]php.Value{"value": value, "previous_value": fields.Values["previous_value"]})
				switch failure := err.(type) {
				case nil:
					if outcome != true {
						found = append(found, diagnostic{rules.String(at(definition, "diagnostic_code")), rules.String(at(definition, "message")), "/value"})
					}
				case *logic.Failure:
					found = append(found, diagnostic{"validation_logic.evaluation_failed", failure.Message, "/value"})
				default:
					return err
				}
			}
			if kind == "conversion" {
				result = value
			} else {
				result = len(found) == 0
			}
		} else {
			owned, err := db.Select[struct {
				UUID     string
				DataType string
			}](ctx, `select uuid::text as uuid, data_type from public.profile_parameters where device_profile_id = ?`, locked.ID)
			if err != nil {
				return err
			}
			types := map[string]string{}
			for _, p := range owned {
				types[p.UUID] = p.DataType
			}
			samples := fields.Values["samples"]
			var aliases []string
			for _, item := range listOf(fields.Values["inputs"]) {
				alias := rules.String(at(item, "alias"))
				aliases = append(aliases, alias)
				dataType, mine := types[rules.String(at(item, "parameter_uuid"))]
				if !mine {
					found = append(found, diagnostic{"calculation.cross_profile_input", "Choose an input from this profile.", "/inputs"})

					continue
				}
				if sample, given := sampleOf(samples, alias); !given || !matchesType(sample, dataType) {
					found = append(found, diagnostic{"preview.type_mismatch", "Provide a " + dataType + " sample for " + alias + ".", "/samples/" + alias})
				}
			}
			found = append(found, expressionDiagnostics(fields.Values["expression"], aliases, "/expression", "calculation")...)
			if len(found) == 0 {
				outcome, err := logic.Evaluate(fields.Values["expression"], contextOf(samples))
				switch failure := err.(type) {
				case nil:
					result = outcome
					if output, named := fields.Get("output_data_type"); named && !matchesType(outcome, output) {
						found = append(found, diagnostic{"preview.output_type_mismatch", "The result must fit the output type without rounding.", "/expression"})
					}
				case *logic.Failure:
					found = append(found, diagnostic{"preview.evaluation_failed", failure.Message, "/expression"})
				default:
					return err
				}
			}
		}
		answer = php.NewObject()
		answer.Set("draft_revision", php.Int(locked.DraftRevision))
		answer.Set("valid", len(found) == 0)
		answer.Set("result", result)
		answer.Set("diagnostics", diagnosticViews(found))

		return nil
	})
	if refused := answerOf(err); refused != nil {
		return refused
	}

	return web.JSON(dataOf(answer))
}
