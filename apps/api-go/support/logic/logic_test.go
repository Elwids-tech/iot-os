package logic

import (
	"math"
	"testing"

	"app/support/php"
)

func decoded(t *testing.T, text string) php.Value {
	t.Helper()
	v, ok := php.Decode([]byte(text))
	if !ok {
		t.Fatalf("%s is not JSON", text)
	}

	return v
}

// The answers and messages are RestrictedExpression::evaluate's.
func TestEvaluate(t *testing.T) {
	inputs := map[string]php.Value{"a": php.Int(6), "b": php.Int(4), "f": php.Float(1.5), "s": "on", "big": php.Int(math.MaxInt64)}
	cases := []struct {
		expression string
		want       php.Value
		failure    string
	}{
		{`{"+": [{"var": "a"}, {"var": "b"}]}`, php.Int(10), ""},
		{`{"/": [{"var": "a"}, 3]}`, php.Int(2), ""},
		{`{"/": [{"var": "a"}, {"var": "b"}]}`, php.Float(1.5), ""},
		{`{"*": [{"var": "f"}, 2]}`, php.Float(3), ""},
		{`{"+": [{"var": "big"}, 1]}`, php.Float(float64(math.MaxInt64) + 1), ""},
		{`{"*": [{"var": "big"}, 2]}`, php.Float(float64(math.MaxInt64) * 2), ""},
		{`{"-": [-9223372036854775807, 2]}`, php.Float(-9223372036854775809), ""},
		{`{"in": [{"var": "s"}, ["on", "off"]]}`, true, ""},
		{`{">": ["10", 9]}`, true, ""},
		{`{"+": [{"var": "zz"}, 1]}`, nil, "Provide a sample value for zz."},
		{`{"+": [{"var": "s"}, 1]}`, nil, "Arithmetic inputs must be numbers."},
		{`{"/": [{"var": "a"}, 0.0]}`, nil, "Division by zero is not defined."},
		{`{"*": [1e308, 10]}`, nil, "The result is outside the supported numeric range."},
	}
	for _, c := range cases {
		got, err := Evaluate(decoded(t, c.expression), inputs)
		if c.failure != "" {
			failure, isFailure := err.(*Failure)
			if !isFailure || failure.Message != c.failure {
				t.Errorf("%s: want the failure %q, got %v", c.expression, c.failure, err)
			}

			continue
		}
		if err != nil || !Identical(got, c.want) {
			t.Errorf("%s: want %#v, got %#v (%v)", c.expression, c.want, got, err)
		}
	}
}
