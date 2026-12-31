package reports

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"app/support/php"
)

// Two lines with a meter each, a stenter each with a state, and a store with a temperature.
const (
	lineOne, lineTwo, store        = "00000000-0000-4000-8000-000000046d01", "00000000-0000-4000-8000-000000046d02", "00000000-0000-4000-8000-000000046d03"
	meterOne, meterTwo, running    = "00000000-0000-4000-8000-000000046b01", "00000000-0000-4000-8000-000000046b02", "00000000-0000-4000-8000-000000046b03"
	temperature, humidity, unknown = "00000000-0000-4000-8000-000000046b04", "00000000-0000-4000-8000-000000046b05", "00000000-0000-4000-8000-000000046b09"
)

func reading(device, parameter string) map[string]any {
	return map[string]any{"device_uuid": device, "parameter_uuid": parameter}
}

func knownFacts() map[Reading]fact {
	return map[Reading]fact{
		{lineOne, meterOne}:    {device: "Line 1", label: "Energy", unit: "kWh", kind: kindCounter},
		{lineTwo, meterTwo}:    {device: "Line 2", label: "Total energy", unit: "kWh", kind: kindCounter},
		{lineOne, running}:     {device: "Line 1", label: "Running", kind: kindState, states: []string{"true", "false"}},
		{lineTwo, running}:     {device: "Line 2", label: "Running", kind: kindState, states: []string{"true", "false"}},
		{store, temperature}:   {device: "Store", label: "Temperature", unit: "°C", kind: kindNumber},
		{lineOne, temperature}: {device: "Line 1", label: "Temperature", unit: "°C", kind: kindNumber},
		{store, humidity}:      {device: "Store", label: "Humidity", unit: "%", kind: kindNumber},
	}
}

// document is a report with every component, which the check takes as it is.
func document() map[string]any {
	return map[string]any{
		"title": "Operations review", "subtitle": "Dyeing", "audience": nil, "timezone": "Asia/Colombo",
		"period": map[string]any{"unit": "month", "comparison": "previous"},
		"measures": []any{
			map[string]any{"id": "energy", "name": "Energy", "readings": []any{reading(lineOne, meterOne), reading(lineTwo, meterTwo)}, "limit": nil,
				"price": map[string]any{"amount": 0.21, "currency": "EUR"}},
			map[string]any{"id": "running", "name": "Running", "readings": []any{reading(lineOne, running), reading(lineTwo, running)}},
			map[string]any{"id": "air", "name": "Air", "readings": []any{reading(store, temperature), reading(lineOne, temperature)},
				"limit": map[string]any{"value": 8, "set_by": "agent"}},
		},
		"groups": []any{map[string]any{"id": "g1", "name": "Line 1", "device_uuids": []any{lineOne}}, map[string]any{"id": "g2", "name": "Line 2", "device_uuids": []any{lineTwo}}},
		"targets": []any{map[string]any{"measure": "energy", "figure": "total", "group": "g1", "value": 1000, "better": "lower", "for": "week"},
			map[string]any{"measure": "energy", "figure": "total", "group": nil, "value": nil, "better": "lower", "for": "month"}},
		"pages": []any{
			map[string]any{"id": "p1", "component": "figures", "items": []any{
				map[string]any{"measure": "energy", "figure": "cost", "of": nil, "label": "Cost of energy"},
				map[string]any{"measure": "air", "figure": "average_above", "of": map[string]any{"device": store}, "label": nil}}},
			map[string]any{"id": "p2", "component": "comparison", "draw": "bars", "rows": "groups", "order_by": "target", "combined": true, "print_devices": true,
				"columns": []any{map[string]any{"measure": "energy", "figure": "total", "label": nil}, map[string]any{"measure": "running", "figure": "share:time_in:true"}}},
			map[string]any{"id": "p3", "component": "comparison", "draw": "doughnut", "rows": "devices", "columns": []any{map[string]any{"measure": "energy", "figure": "total"}}},
			map[string]any{"id": "p4", "component": "trend", "measure": "energy", "series": []any{nil}, "bucket": "1d", "compared": true},
			map[string]any{"id": "p5", "component": "times", "measure": "running", "figure": "time_in:false", "rows": "devices", "of": nil, "when": true},
			map[string]any{"id": "p6", "component": "alerts", "of": map[string]any{"group": "g1"}, "show": "groups", "most": 3},
			map[string]any{"id": "p7", "component": "text"}, map[string]any{"id": "p8", "component": "actions"}, map[string]any{"id": "end", "component": "about"},
		},
	}
}

// asSent is a document as the request gives it.
func asSent(t *testing.T, document any) php.Value {
	t.Helper()
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	value, _ := php.Decode(raw)

	return value
}

// problems are what the check says of a document, as `field: message`.
func problems(t *testing.T, sent any, before *Definition, mayAdd bool) (*Definition, []string) {
	t.Helper()
	definition, invalid := parse(asSent(t, sent), "definition")
	if !invalid.Any() {
		invalid = (&checker{definition: definition, facts: knownFacts(), before: before, mayAdd: mayAdd, path: "definition"}).check()
	}
	var found []string
	invalid.EachMessage(func(field, message string) {
		found = append(found, strings.TrimPrefix(field, "definition.")+": "+message)
	})

	return definition, found
}

// in is the value at a path of a document, as `pages.3`.
func in(document map[string]any, path string) map[string]any {
	var at any = document
	for part := range strings.SplitSeq(path, ".") {
		switch here := at.(type) {
		case map[string]any:
			at = here[part]
		case []any:
			var index int
			fmt.Sscan(part, &index)
			at = here[index]
		}
	}

	return at.(map[string]any)
}

func TestADefinitionWithEveryComponentIsTaken(t *testing.T) {
	definition, found := problems(t, document(), nil, true)
	if len(found) > 0 {
		t.Fatalf("refused: %v", found)
	}
	raw, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	// What is stored reads back as what was checked, and is taken again as it is.
	stored := &Definition{}
	if err := json.Unmarshal(raw, stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored, definition) {
		t.Errorf("stored %+v, checked %+v", stored, definition)
	}
	var again any
	if err := json.Unmarshal(raw, &again); err != nil {
		t.Fatal(err)
	}
	if _, found := problems(t, again, nil, true); len(found) > 0 {
		t.Errorf("the stored definition is refused: %v", found)
	}
	if doughnut := definition.page("p3").Comparison; !doughnut.Combined {
		t.Error("a doughnut has no whole")
	}
}

func TestThePageAboutTheDataIsLastAndNeverMissing(t *testing.T) {
	sent := document()
	pages := sent["pages"].([]any)
	sent["pages"] = append([]any{pages[8]}, pages[:8]...)
	definition, _ := problems(t, sent, nil, true)
	if last := definition.Pages[len(definition.Pages)-1]; last.Component != aboutPage || last.ID != "end" || len(definition.Pages) != 9 {
		t.Errorf("moved: %+v", definition.Pages)
	}
	sent["pages"] = []any{map[string]any{"id": "about", "component": "text"}}
	definition, found := problems(t, sent, nil, true)
	if len(found) > 0 || len(definition.Pages) != 2 || definition.Pages[1].Component != aboutPage || definition.Pages[1].ID == "about" {
		t.Errorf("added: %+v, %v", definition, found)
	}
	delete(sent, "pages")
	if definition, _ := problems(t, sent, nil, true); len(definition.Pages) != 1 {
		t.Errorf("without pages: %+v", definition.Pages)
	}
}

func many(number int, make func(int) any) []any {
	list := []any{}
	for i := range number {
		list = append(list, make(i))
	}

	return list
}

func numbered(i int) string { return fmt.Sprintf("00000000-0000-4000-8000-0000000%05d", i) }

func TestWhatADefinitionCannotSay(t *testing.T) {
	type edit = func(map[string]any)
	text := func(length int) string { return strings.Repeat("é", length) }
	for _, test := range []struct {
		name  string
		edit  edit
		field string
		words string
	}{
		{"no title", set("", "title", nil), "title", "Enter a text"},
		{"a long title", set("", "title", text(121)), "title", "120 characters"},
		{"a long subtitle", set("", "subtitle", text(161)), "subtitle", "160 characters"},
		{"an unknown zone", set("", "timezone", "Mars/Base"), "timezone", "time zone"},
		{"an unknown field", set("", "colour", "red"), "colour", "no such field"},
		{"an unknown period", set("period", "unit", "decade"), "period.unit", "quarter, year or dates"},
		{"an unknown comparison", set("period", "comparison", "budget"), "period.comparison", "year_before or none"},
		{"no measure", set("", "measures", []any{}), "measures", "at least 1 measure"},
		{"no pages list", set("", "pages", "all"), "pages", "at least 0 pages"},

		{"seven measures", set("", "measures", many(7, func(i int) any {
			return map[string]any{"id": fmt.Sprint("m", i), "name": "M", "readings": []any{reading(lineOne, meterOne)}}
		})), "measures", "at most 6 measures"},
		{"31 devices in a measure", set("measures.0", "readings", many(31, func(i int) any { return reading(numbered(i), meterOne) })), "measures.0.readings", "at most 30 devices"},
		{"31 devices in a report", func(d map[string]any) {
			in(d, "measures.0")["readings"] = many(28, func(i int) any { return reading(numbered(i), meterOne) })
		}, "measures", "at most 30 devices; this one names 31"},
		{"61 readings", func(d map[string]any) {
			same := func(int) func(int) any { return func(i int) any { return reading(numbered(i), meterOne) } }
			d["measures"] = []any{map[string]any{"id": "a", "name": "A", "readings": many(30, same(0))}, map[string]any{"id": "b", "name": "B", "readings": many(30, same(0))},
				map[string]any{"id": "c", "name": "C", "readings": many(1, same(0))}}
		}, "measures", "at most 60 readings; this one names 61"},
		{"a device twice in a measure", set("measures.0", "readings", []any{reading(lineOne, meterOne), reading(lineOne, meterTwo)}), "measures.0.readings.1", "one reading"},
		{"an id with a capital", set("measures.0", "id", "Energy"), "measures.0.id", "small letters"},
		{"two measures of one id", set("measures.1", "id", "energy"), "measures.1.id", "used twice"},
		{"a reading the device does not have", set("measures.0", "readings", []any{reading(lineOne, unknown)}), "measures.0.readings.0", "device of this organization reports"},
		{"a device of nobody here", set("measures.0", "readings", []any{reading(numbered(7), meterOne)}), "measures.0.readings.0", "device of this organization reports"},
		{"two units", set("measures.2", "readings", []any{reading(lineOne, temperature), reading(store, humidity)}), "measures.2.readings.1",
			"Store's Humidity is in %, and Line 1's Temperature is in °C."},
		{"two kinds", set("measures.0", "readings", []any{reading(lineOne, meterOne), reading(store, temperature)}), "measures.0.readings.1", "is a number, and Line 1's Energy is a counter"},
		{"a limit on a counter", set("measures.0", "limit", map[string]any{"value": 5}), "measures.0.limit", "Only a number has a limit"},
		{"a price on a number", set("measures.2", "price", map[string]any{"amount": 1, "currency": "EUR"}), "measures.2.price", "Only a counter has a price"},
		{"a limit without a value", set("measures.2", "limit", map[string]any{"set_by": "person"}), "measures.2.limit.value", "Enter the limit"},
		{"a negative price", set("measures.0", "price", map[string]any{"amount": -1, "currency": "EUR"}), "measures.0.price.amount", "price of one unit"},
		{"an unknown currency", set("measures.0", "price", map[string]any{"amount": 1, "currency": "euro"}), "measures.0.price.currency", "three letters"},

		{"a device in two groups", set("groups.1", "device_uuids", []any{lineTwo, lineOne}), "groups.1.device_uuids.1", "already in Line 1"},
		{"a group's device outside the report", set("groups.1", "device_uuids", []any{numbered(3)}), "groups.1.device_uuids.0", "No measure"},
		{"an empty group", set("groups.1", "device_uuids", []any{}), "groups.1.device_uuids", "at least 1 device"},
		{"eleven groups", set("", "groups", many(11, func(i int) any { return map[string]any{} })), "groups", "at most 10 groups"},

		{"a target of no measure", set("targets.0", "measure", "steam"), "targets.0.measure", "no such measure"},
		{"a target of no group", set("targets.0", "group", "g9"), "targets.0.group", "no such group"},
		{"a target twice", set("targets.0", "group", nil), "targets.1", "already has a target"},
		{"a target that is not better", set("targets.0", "better", "faster"), "targets.0.better", "lower or higher"},
		{"a target of a figure for one device", set("targets.0", "figure", "average_above"), "targets.0.figure", "is a counter and has no"},
		{"41 targets", set("", "targets", many(41, func(int) any { return map[string]any{} })), "targets", "at most 40 targets"},

		{"twenty pages and the one about the data", set("", "pages", many(20, func(i int) any { return map[string]any{"id": fmt.Sprint("p", i), "component": "text"} })), "pages", "with the one about the data"},
		{"an unknown component", set("pages.0", "component", "gauge"), "pages.0.component", "Choose figures"},
		{"a value on a page", set("pages.6", "value", 12), "pages.6.value", "takes no values"},
		{"a setting of another component", set("pages.6", "bucket", "1d"), "pages.6.bucket", "no such field"},
		{"two pages of one id", set("pages.1", "id", "p1"), "pages.1.id", "used twice"},

		{"five figures", set("pages.0", "items", many(5, func(int) any { return map[string]any{} })), "pages.0.items", "at most 4 figures"},
		{"a figure of no measure", set("pages.0.items.0", "measure", "steam"), "pages.0.items.0.measure", "no such measure"},
		{"a figure the kind has not", set("pages.0.items.0", "figure", "average"), "pages.0.items.0.figure", "Energy is a counter and has no “average”. Choose total"},
		{"a figure for several devices", set("pages.0.items.1", "of", nil), "pages.0.items.1.figure", "for one device"},
		{"a cost without a price", set("measures.0", "price", nil), "pages.0.items.0.figure", "Set a price"},
		{"a time without a limit", set("measures.2", "limit", nil), "pages.0.items.1.figure", "Set a limit"},
		{"a figure of an unknown group", set("pages.0.items.0", "of", map[string]any{"group": "g7"}), "pages.0.items.0.of", "no such group"},
		{"a figure of a device outside the measure", set("pages.0.items.0", "of", map[string]any{"device": store}), "pages.0.items.0.of", "No device here"},
		{"a group and a device", set("pages.0.items.0", "of", map[string]any{"group": "g1", "device": lineOne}), "pages.0.items.0.of", "a group or a device"},
		{"a state it does not have", set("pages.4", "figure", "time_in:washing"), "pages.4.figure", "has no state “washing”"},

		{"groups where there are none", func(d map[string]any) { d["groups"], d["targets"] = []any{}, []any{}; in(d, "pages.5")["of"] = nil }, "pages.1.rows", "no groups"},
		{"a column that is not there", set("pages.1", "order_by", 2), "pages.1.order_by", "from 0 to 1"},
		{"an order by a name", set("pages.1", "order_by", "total"), "pages.1.order_by", "or target"},
		{"a doughnut of two figures", set("pages.2", "columns", []any{map[string]any{"measure": "energy", "figure": "total"}, map[string]any{"measure": "energy", "figure": "cost"}}), "pages.2.columns", "one figure"},
		{"a doughnut of averages", set("pages.2", "columns", []any{map[string]any{"measure": "air", "figure": "average"}}), "pages.2.columns.0.figure", "does not add up"},
		{"a pie of a share", func(d map[string]any) {
			page := in(d, "pages.2")
			page["draw"], page["columns"] = "pie", []any{map[string]any{"measure": "running", "figure": "share:time_in:true"}}
		}, "pages.2.columns.0.figure", "does not add up"},
		{"a doughnut of one part", set("measures.0", "readings", []any{reading(lineOne, meterOne)}), "pages.2.draw", "2 to 12 parts; this one would have 1"},

		{"a trend of a state", set("pages.3", "measure", "running"), "pages.3.measure", "a number or a counter"},
		{"a number of several devices as one line", set("pages.3", "measure", "air"), "pages.3.series.0", "one line for each device"},
		{"hours of a month", set("pages.3", "bucket", "1h"), "pages.3.bucket", "too many points"},
		{"days of a year beside another", func(d map[string]any) {
			in(d, "period")["unit"] = "year"
			in(d, "pages.3")["compared"] = true
		}, "pages.3.bucket", "Choose weeks"},
		{"the period before beside two lines", set("pages.3", "series", []any{map[string]any{"group": "g1"}, map[string]any{"group": "g2"}}), "pages.3.compared", "beside one line"},
		{"a line twice", func(d map[string]any) {
			page := in(d, "pages.3")
			page["compared"], page["series"] = false, []any{map[string]any{"group": "g1"}, map[string]any{"group": "g1"}}
		}, "pages.3.series.1", "already on the page"},
		{"five lines", set("pages.3", "series", many(5, func(int) any { return nil })), "pages.3.series", "at most 4 lines"},

		{"times of an average", set("pages.4", "figure", "changes"), "pages.4.figure", "shows a time"},
		{"when for groups", set("pages.4", "rows", "groups"), "pages.4.when", "up to 4 devices"},
		{"alerts of a device", set("pages.5", "of", map[string]any{"device": lineOne}), "pages.5.of", "Choose a group"},
		{"21 alerts", set("pages.5", "most", 21), "pages.5.most", "from 1 to 20"},
	} {
		t.Run(test.name, func(t *testing.T) {
			sent := document()
			test.edit(sent)
			_, found := problems(t, sent, nil, true)
			if !slices.ContainsFunc(found, func(one string) bool {
				return strings.HasPrefix(one, test.field+": ") && strings.Contains(one, test.words)
			}) {
				t.Errorf("want %s: …%s…, got %q", test.field, test.words, found)
			}
		})
	}
}

func TestHoursOfAWeekCanBeDrawn(t *testing.T) {
	sent := document()
	in(sent, "period")["unit"] = "week"
	in(sent, "pages.3")["bucket"] = "1h"
	if _, found := problems(t, sent, nil, true); len(found) > 0 {
		t.Error(found)
	}
}

// set changes one field of a document.
func set(path, field string, value any) func(map[string]any) {
	return func(d map[string]any) {
		at := d
		if path != "" {
			at = in(d, path)
		}
		at[field] = value
	}
}

// A day has no days to compare, and is drawn by the hour.
func TestAReportOfOneDay(t *testing.T) {
	daily := func() map[string]any {
		sent := document()
		sent["period"] = map[string]any{"unit": "day"}
		sent["targets"] = []any{}
		sent["pages"] = []any{
			map[string]any{"id": "p1", "component": "figures", "items": []any{map[string]any{"measure": "energy", "figure": "total"}}},
			map[string]any{"id": "p2", "component": "trend", "measure": "energy", "compared": true},
		}

		return sent
	}
	definition, found := problems(t, daily(), nil, true)
	if len(found) > 0 {
		t.Fatal(found)
	}
	if definition.Period.Comparison != weekBefore || definition.Pages[1].Trend.Bucket != hourly {
		t.Errorf("a day stands beside %s and is drawn by %s", definition.Period.Comparison, definition.Pages[1].Trend.Bucket)
	}
	for _, test := range []struct {
		name         string
		edit         func(map[string]any)
		field, words string
	}{
		{"a total for each day", set("pages.0.items.0", "figure", "per_day"), "pages.0.items.0.figure", "Choose total"},
		{"its highest day", set("pages.0.items.0", "figure", "highest_bucket"), "pages.0.items.0.figure", "Choose total"},
		{"drawn by the day", set("pages.1", "bucket", "1d"), "pages.1.bucket", "by the hour"},
		{"a week drawn by a step nobody knows", func(d map[string]any) { in(d, "period")["unit"], in(d, "pages.1")["bucket"] = "week", "2h" }, "pages.1.bucket", "Choose 1h, 1d or 1w"},
		{"a week beside the same weekday", func(d map[string]any) {
			d["period"] = map[string]any{"unit": "week", "comparison": "week_before"}
		}, "period.comparison", "previous, year_before or none"},
	} {
		sent := daily()
		test.edit(sent)
		if _, found := problems(t, sent, nil, true); !slices.ContainsFunc(found, func(one string) bool {
			return strings.HasPrefix(one, test.field+": ") && strings.Contains(one, test.words)
		}) {
			t.Errorf("%s: got %q", test.name, found)
		}
	}
}

// A device that has gone, or changed its profile, does not stop the rest from being saved.
func TestWhatTheSavedReportNamesMayStay(t *testing.T) {
	sent := document()
	in(sent, "measures.0")["readings"] = []any{reading(lineOne, meterOne), reading(lineTwo, meterTwo), reading(store, unknown)}
	in(sent, "measures.2")["readings"] = []any{reading(store, humidity), reading(lineOne, temperature)}
	before, invalid := parse(asSent(t, sent), "definition")
	if invalid.Any() {
		t.Fatal(invalid.First())
	}
	if _, found := problems(t, sent, nil, true); len(found) != 2 {
		t.Errorf("new: %q", found)
	}
	for _, mayAdd := range []bool{true, false} {
		if _, found := problems(t, sent, before, mayAdd); len(found) > 0 {
			t.Errorf("saved already, may see devices %v: %q", mayAdd, found)
		}
	}
	// A reading added to the mixed measure is checked with it, and needs Device.view.
	in(sent, "measures.1")["readings"] = append(in(sent, "measures.1")["readings"].([]any), reading(store, temperature))
	if _, found := problems(t, sent, before, false); len(found) == 0 || !strings.Contains(found[0], "You need to see the organization's devices") {
		t.Errorf("added without Device.view: %q", found)
	}
}
