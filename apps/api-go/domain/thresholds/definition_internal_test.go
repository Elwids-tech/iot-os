package thresholds

import (
	"slices"
	"strings"
	"testing"

	"app/support/php"
)

// The rules of specs/048-parameter-thresholds/data-model.md (FR-004 to FR-009).

func sent(t *testing.T, document string) php.Value {
	t.Helper()
	value, ok := php.Decode([]byte(document))
	if !ok {
		t.Fatalf("not JSON: %s", document)
	}

	return value
}

// ranges are "from level alert" rows, in order; "-" is no start.
func ranges(rows ...string) string {
	listed := make([]string, len(rows))
	for i, row := range rows {
		parts := strings.Fields(row)
		from := parts[0]
		if from == "-" {
			from = "null"
		}
		listed[i] = `{"from": ` + from + `, "label": "Range", "level": "` + parts[1] + `", "alert": ` + parts[2] + `}`
	}

	return `{"ranges": [` + strings.Join(listed, ", ") + `]}`
}

func Test_definition_rules(t *testing.T) {
	numeric := subject{kind: KindNumeric}
	door := subject{kind: KindValues, options: []string{"true", "false"}}
	counter := subject{kind: KindCounter, retentionDays: 90}
	limit := func(amount, period string) string {
		return `{"limits": [{"label": "High use", "level": "warning", "amount": ` + amount + `, "alert": true, "period": ` + period + `}]}`
	}
	const daily = `{"unit": "day", "every": 1, "anchor": "2026-01-05T00:00"}`
	many := func(count int, row string) string {
		return strings.TrimSuffix(strings.Repeat(row+", ", count), ", ")
	}
	manyRanges := func(count int) string {
		rows := []string{"- normal false"}
		for i := 1; i < count; i++ {
			rows = append(rows, itoa(i)+" warning false")
		}

		return ranges(rows...)
	}

	for name, test := range map[string]struct {
		of       subject
		document string
		// refused is the field the definition is refused on, or "" when it is accepted.
		refused string
	}{
		"ranges":                           {numeric, ranges("- normal false", "5 warning true", "8 critical true"), ""},
		"warning below and above":          {numeric, ranges("- critical true", "2 warning true", "4 normal false", "6 normal false", "8 warning true"), ""},
		"display only, any order of level": {numeric, ranges("- critical false", "5 warning false", "8 critical false"), ""},
		"one range":                        {numeric, ranges("- normal false"), ""},
		"ten ranges":                       {numeric, manyRanges(10), ""},
		"eleven ranges":                    {numeric, manyRanges(11), "definition.ranges"},
		"no ranges":                        {numeric, `{"ranges": []}`, "definition.ranges"},
		"no lowest range":                  {numeric, ranges("1 normal false", "5 warning true"), "definition.ranges"},
		"two lowest ranges":                {numeric, ranges("- normal false", "- warning true"), "definition.ranges"},
		"the lowest given last":            {numeric, ranges("5 warning true", "- normal false"), "definition.ranges"},
		"descending":                       {numeric, ranges("- normal false", "8 warning true", "5 critical true"), "definition.ranges"},
		"equal starts":                     {numeric, ranges("- normal false", "5 warning true", "5 critical true"), "definition.ranges"},
		"a start that is text":             {numeric, `{"ranges": [{"from": "5", "label": "A", "level": "normal"}]}`, "definition.ranges.0.from"},
		"a start too large to be finite":   {numeric, ranges("- normal false", "1e999 warning true"), "definition.ranges.1.from"},
		"alerting without a normal range":  {numeric, ranges("- warning true", "8 critical true"), "definition.ranges"},
		"normal ranges apart":              {numeric, ranges("- normal false", "5 warning true", "8 normal false"), "definition.ranges"},
		"a level falling upwards":          {numeric, ranges("- normal false", "5 critical true", "8 warning true"), "definition.ranges.2.level"},
		"a level falling downwards":        {numeric, ranges("- warning true", "2 critical true", "4 normal false"), "definition.ranges.0.level"},
		"a normal range that alerts":       {numeric, ranges("- normal true"), "definition.ranges.0.alert"},
		"an unknown level":                 {numeric, ranges("- info false"), "definition.ranges.0.level"},
		"no label":                         {numeric, `{"ranges": [{"from": null, "label": null, "level": "normal"}]}`, "definition.ranges.0.label"},
		"a label too long":                 {numeric, `{"ranges": [{"from": null, "label": "` + strings.Repeat("x", 81) + `", "level": "normal"}]}`, "definition.ranges.0.label"},
		"the same key twice": {numeric, `{"ranges": [{"key": "a", "from": null, "label": "A", "level": "normal"}, {"key": "a", "from": 1, "label": "B", "level": "normal"}]}`,
			"definition.ranges.1.key"},
		"an unknown setting":      {numeric, `{"ranges": [{"from": null, "label": "A", "level": "normal", "colour": "red"}]}`, "definition.ranges.0.colour"},
		"another kind's settings": {numeric, `{"ranges": [{"from": null, "label": "A", "level": "normal"}], "limits": []}`, "definition.limits"},
		"hold of a day":           {numeric, `{"ranges": [{"from": null, "label": "A", "level": "normal"}], "hold_seconds": 86400, "margin": 0}`, ""},
		"hold past a day":         {numeric, `{"ranges": [{"from": null, "label": "A", "level": "normal"}], "hold_seconds": 86401}`, "definition.hold_seconds"},
		"a negative hold":         {numeric, `{"ranges": [{"from": null, "label": "A", "level": "normal"}], "hold_seconds": -1}`, "definition.hold_seconds"},
		"a negative margin":       {numeric, `{"ranges": [{"from": null, "label": "A", "level": "normal"}], "margin": -0.5}`, "definition.margin"},

		"values":               {door, `{"values": [{"value": "true", "label": "Open", "level": "critical", "alert": true}], "hold_seconds": 0}`, ""},
		"no values":            {door, `{"values": []}`, "definition.values"},
		"a value it cannot be": {door, `{"values": [{"value": "ajar", "label": "Ajar", "level": "warning"}]}`, "definition.values.0.value"},
		"a value twice": {door, `{"values": [{"value": "true", "label": "Open", "level": "warning"}, {"value": "true", "label": "Open", "level": "critical"}]}`,
			"definition.values.1.value"},
		"fifty values":     {subject{kind: KindValues}, `{"values": [` + distinctValues(50) + `]}`, ""},
		"too many values":  {subject{kind: KindValues}, `{"values": [` + distinctValues(51) + `]}`, "definition.values"},
		"values no margin": {door, `{"values": [{"value": "true", "label": "Open", "level": "critical"}], "margin": 1}`, "definition.margin"},

		"limits":                   {counter, limit("40", daily), ""},
		"ten limits":               {counter, `{"limits": [` + many(10, `{"label": "A", "level": "warning", "amount": 1, "period": `+daily+`}`) + `]}`, ""},
		"eleven limits":            {counter, `{"limits": [` + many(11, `{"label": "A", "level": "warning", "amount": 1, "period": `+daily+`}`) + `]}`, "definition.limits"},
		"no hold on a counter":     {counter, `{"limits": [], "hold_seconds": 0}`, "definition.hold_seconds"},
		"an amount of nothing":     {counter, limit("0", daily), "definition.limits.0.amount"},
		"no period":                {counter, limit("40", "null"), "definition.limits.0.period"},
		"an unknown unit":          {counter, limit("40", `{"unit": "year", "every": 1, "anchor": "2026-01-05T00:00"}`), "definition.limits.0.period.unit"},
		"every nothing":            {counter, limit("40", `{"unit": "day", "every": 0, "anchor": "2026-01-05T00:00"}`), "definition.limits.0.period.every"},
		"every 366 hours":          {counter, limit("40", `{"unit": "hour", "every": 366, "anchor": "2026-01-05T06:00"}`), ""},
		"every 367 hours":          {counter, limit("40", `{"unit": "hour", "every": 367, "anchor": "2026-01-05T06:00"}`), "definition.limits.0.period.every"},
		"an anchor without a time": {counter, limit("40", `{"unit": "day", "every": 1, "anchor": "2026-01-05"}`), "definition.limits.0.period.anchor"},
		"an anchor that is no day": {counter, limit("40", `{"unit": "month", "every": 1, "anchor": "2026-02-30T00:00"}`), "definition.limits.0.period.anchor"},
		"as long as retention":     {counter, limit("40", `{"unit": "day", "every": 90, "anchor": "2026-01-05T00:00"}`), ""},
		"longer than retention":    {counter, limit("40", `{"unit": "day", "every": 91, "anchor": "2026-01-05T00:00"}`), "definition.limits.0.period"},
		"three months in 90 days":  {counter, limit("40", `{"unit": "month", "every": 3, "anchor": "2026-01-15T00:00"}`), "definition.limits.0.period"},

		"not an object": {numeric, `[1]`, "definition"},
	} {
		t.Run(name, func(t *testing.T) {
			definition, invalid := parse(sent(t, test.document), test.of)
			switch {
			case test.refused == "" && invalid.Any():
				t.Errorf("refused: %v %v", invalid.Fields(), invalid.First())
			case test.refused != "" && (definition != nil || !slices.Contains(invalid.Fields(), test.refused)):
				t.Errorf("want it refused on %s, got %v", test.refused, invalid.Fields())
			}
		})
	}
}

func Test_definition_defaults_and_keys(t *testing.T) {
	numeric, _ := parse(sent(t, `{"ranges": [{"from": null, "label": "Normal", "level": "normal"}, {"key": "r1", "from": 5, "label": "Warm", "level": "warning"}]}`),
		subject{kind: KindNumeric})
	if *numeric.HoldSeconds != 300 || *numeric.Margin != 0 {
		t.Errorf("hold %d, margin %v", *numeric.HoldSeconds, *numeric.Margin)
	}
	if first, second := numeric.Ranges[0].Key, numeric.Ranges[1].Key; first != "r2" || second != "r1" {
		t.Errorf("keys %s and %s: a row without one takes a key no other has", first, second)
	}
	values, _ := parse(sent(t, `{"values": [{"value": "true", "label": "Open", "level": "critical"}]}`), subject{kind: KindValues})
	if *values.HoldSeconds != 300 || values.Margin != nil || values.Values[0].Alert {
		t.Errorf("an on/off reading: hold %d, margin %v, alert %t", *values.HoldSeconds, values.Margin, values.Values[0].Alert)
	}
	counter, _ := parse(sent(t, `{"limits": [{"label": "Use", "level": "warning", "amount": 4, "period": {"unit": "week", "every": 1, "anchor": "2026-01-05T06:00"}}]}`),
		subject{kind: KindCounter, retentionDays: 90})
	if counter.HoldSeconds != nil || counter.Margin != nil || counter.Limits[0].Key != "l1" {
		t.Errorf("a counter: %+v", counter)
	}
}

func Test_definition_row_colours(t *testing.T) {
	kept, invalid := parse(sent(t, `{"ranges": [{"from": null, "label": "Fine", "level": "normal", "color": "#2E90fa"}, {"from": 5, "label": "Warm", "level": "warning"}]}`),
		subject{kind: KindNumeric})
	if kept == nil || kept.Ranges[0].Color != "#2E90fa" || kept.Ranges[1].Color != "" {
		t.Fatalf("got %+v %+v", kept, invalid)
	}
	if refused, _ := parse(sent(t, `{"values": [{"value": "true", "label": "Open", "level": "critical", "color": "red"}]}`), subject{kind: KindValues}); refused != nil {
		t.Fatalf("a colour that is not hex was kept: %+v", refused)
	}
}

func Test_definition_kind_of_a_reading(t *testing.T) {
	for reading, want := range map[[2]string]string{
		{"measurement", "number"}: KindNumeric, {"state", "integer"}: KindNumeric, {"derived", "number"}: KindNumeric,
		{"counter", "number"}: KindCounter, {"counter", "integer"}: KindCounter,
		{"state", "boolean"}: KindValues, {"state", "enum"}: KindValues,
		{"state", "string"}: "", {"event", "timestamp"}: "", {"state", "bytes"}: "",
	} {
		if got := kindOf(reading[0], reading[1]); got != want {
			t.Errorf("a %s %s takes %q, not %q", reading[0], reading[1], got, want)
		}
	}
}

func itoa(i int) string { return string(php.Encode(php.Int(i))) }

func distinctValues(count int) string {
	rows := make([]string, count)
	for i := range rows {
		rows[i] = `{"value": "v` + itoa(i) + `", "label": "A", "level": "warning"}`
	}

	return strings.Join(rows, ", ")
}
