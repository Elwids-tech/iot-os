package dashboards

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"app/support/php"
)

// How a Stat panel lays its readings out is settled when it is saved (spec 050).
func Test_stat_arrangement(t *testing.T) {
	arranged := func(settings, sources string) (string, *refused) {
		t.Helper()
		read := func(text string) *php.Object {
			value, ok := php.Decode([]byte(text))
			object, isArray := php.ObjectOf(value)
			if !ok || !isArray {
				t.Fatalf("not an array: %s", text)
			}

			return object
		}
		config, listed := read(settings), read(sources)
		problem := checkArrangement("widgets.0", config, listed)
		config.Set("sources", php.Array(listed))

		return string(php.EncodeCanonical(config)), problem
	}
	for _, one := range []struct{ name, settings, sources, want string }{
		{"tiles keep no rows", `{"align":"right"}`, `[{"device_uuid":"a","row":2}]`, `{"align":"right","sources":[{"device_uuid":"a"}]}`},
		{"a reading without a row joins the one before", `{"layout":"rows"}`, `[{"device_uuid":"a"},{"device_uuid":"b","row":2},{"device_uuid":"c"}]`,
			`{"layout":"rows","sources":[{"device_uuid":"a","row":1},{"device_uuid":"b","row":2},{"device_uuid":"c","row":2}]}`},
		{"rows keep what is said of them", `{"layout":"rows","rows":[{"label":" Supply ","bar":true},{"label":"","bar":false},{"bar":true},{"label":null}]}`, `[{"device_uuid":"a","row":1}]`,
			`{"layout":"rows","rows":[{"bar":true,"label":"Supply"},{"bar":false},{"bar":true}],"sources":[{"device_uuid":"a","row":1}]}`},
		{"tiles say nothing of rows", `{"rows":[{"label":"Supply"}]}`, `[{"device_uuid":"a"}]`, `{"sources":[{"device_uuid":"a"}]}`},
		{"a preset is instead of a layout", `{"layout":"rows","preset":"energy_meter","compare_limit":15}`, `[{"device_uuid":"a","row":1}]`,
			`{"compare_limit":15.0,"preset":"energy_meter","sources":[{"device_uuid":"a"}]}`},
		{"the usual limit is not stored", `{"preset":"energy_meter","compare_limit":10}`, `[{"device_uuid":"a"}]`, `{"preset":"energy_meter","sources":[{"device_uuid":"a"}]}`},
		{"the limit can be off", `{"preset":"energy_meter","compare_limit":0}`, `[{"device_uuid":"a"}]`, `{"compare_limit":0.0,"preset":"energy_meter","sources":[{"device_uuid":"a"}]}`},
		{"a limit without the card means nothing", `{"preset":null,"compare_limit":20}`, `[{"device_uuid":"a"}]`, `{"sources":[{"device_uuid":"a"}]}`},
	} {
		got, problem := arranged(one.settings, one.sources)
		if problem != nil || got != one.want {
			t.Errorf("%s: %s, not %s (%v)", one.name, got, one.want, problem)
		}
	}
	if _, problem := arranged(`{"preset":"energy_meter"}`, `[{"device_uuid":"a"},{"device_uuid":"b"}]`); problem == nil || problem.field != "widgets.0.config.sources.1" {
		t.Errorf("a card of two meters is saved: %v", problem)
	}
	nine := `[{"row":3},{},{},{},{},{},{},{},{}]`
	if _, problem := arranged(`{"layout":"rows"}`, nine); problem == nil || problem.field != "widgets.0.config.sources.8.row" {
		t.Errorf("nine readings stand in one row: %v", problem)
	}
}

// The units a preset looks for are the unit catalogue's.
func Test_preset_quantities_are_the_catalogues(t *testing.T) {
	text, err := os.ReadFile("../../../../contracts/units/v1/units.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalogue struct {
		Units []struct{ Symbol, Quantity string }
	}
	if err := json.Unmarshal(text, &catalogue); err != nil {
		t.Fatal(err)
	}
	for quantity, units := range quantities {
		var symbols []string
		for _, one := range catalogue.Units {
			if one.Quantity == quantity {
				symbols = append(symbols, one.Symbol)
			}
		}
		if !slices.Equal(symbols, units) {
			t.Errorf("%s is %v, not %v", quantity, units, symbols)
		}
	}
}
