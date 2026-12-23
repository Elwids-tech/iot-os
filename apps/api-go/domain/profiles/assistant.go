package profiles

import (
	"context"

	"app/support/logic"
	"app/support/php"
)

// What the profile assistant's tools ask of a device type besides its proposals.

// Diagnose is DeviceProfileValidator::validate: what is wrong with the draft, as the
// API shows it.
func Diagnose(ctx context.Context, profile int64) (php.List, error) {
	found, err := profileDiagnostics(ctx, profile)
	if err != nil {
		return nil, err
	}

	return diagnosticViews(found), nil
}

// TryCalculation is ProfileAssistantTools::testCalculation: whether the expression is
// one the platform runs over these samples' names, and its result when it is. An
// expression that cannot be evaluated is a *logic.Failure.
func TryCalculation(expression, samples php.Value) (*php.Object, error) {
	var names []string
	if inside, isArray := php.ObjectOf(samples); isArray {
		names = inside.Keys
	}
	found := expressionDiagnostics(expression, names, "/expression", "calculation")
	var result php.Value
	if len(found) == 0 {
		outcome, err := logic.Evaluate(expression, contextOf(samples))
		if err != nil {
			return nil, err
		}
		result = outcome
	}
	out := php.NewObject()
	out.Set("valid", len(found) == 0)
	out.Set("diagnostics", diagnosticViews(found))
	out.Set("result", result)

	return out, nil
}
