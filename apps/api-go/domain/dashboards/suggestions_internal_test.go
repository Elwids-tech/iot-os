package dashboards

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"app/support/php"
	"app/support/rules"
)

// The server ranks panels and places them as the portal does: both read the same cases.

func fixture(t *testing.T) *php.Object {
	t.Helper()
	text, err := os.ReadFile("../../../../contracts/dashboards/v1/panel-suggestions.fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	read, _ := php.Decode(text)
	all, _ := php.ObjectOf(read)

	return all
}

func each(value php.Value) []*php.Object {
	var found []*php.Object
	list, _ := php.ObjectOf(value)
	for _, key := range list.Keys {
		one, _ := php.ObjectOf(list.Values[key])
		found = append(found, one)
	}

	return found
}

func Test_panel_suggestions_are_the_portals(t *testing.T) {
	cases := each(fixture(t).Values["suggestions"])
	if len(cases) < 40 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, one := range cases {
		id := rules.String(one.Values["id"])
		var candidates []Candidate
		for _, given := range each(one.Values["candidates"]) {
			device, _ := php.ObjectOf(given.Values["device"])
			parameter, _ := php.ObjectOf(given.Values["parameter"])
			candidates = append(candidates, Candidate{Device: rules.String(device.Values["uuid"]), DeviceName: rules.String(device.Values["name"]), Parameter: parameter,
				Writable: rules.Truthy(given.Values["writable"])})
		}
		var want []Suggestion
		for _, expected := range each(one.Values["expected"]) {
			want = append(want, Suggestion{Kind: rules.String(expected.Values["type"]), Reason: rules.String(expected.Values["reason"]), Preset: rules.String(expected.Values["preset"]), Layout: rules.String(expected.Values["layout"])})
		}
		if got := Suggest(candidates); !slices.Equal(got, want) {
			t.Errorf("%s suggests %v, not %v", id, got, want)
		}
		incompatible, _ := php.ObjectOf(one.Values["incompatible"])
		if len(incompatible.Keys) < 12 {
			t.Errorf("%s has only %d kinds", id, len(incompatible.Keys))
		}
		for _, kind := range incompatible.Keys {
			if got := Incompatible(kind, candidates); got != rules.String(incompatible.Values[kind]) {
				t.Errorf("%s as %s is refused with %q, not %v", id, kind, got, incompatible.Values[kind])
			}
		}
	}
}

func Test_panel_places_are_the_portals(t *testing.T) {
	all := fixture(t)
	cases := each(all.Values["layouts"])
	if len(cases) < 7 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, one := range cases {
		var panels []*php.Object
		added, _ := php.ObjectOf(one.Values["add"])
		for _, key := range added.Keys {
			// A panel is named by its id, or given with its preset.
			panel, isPanel := php.ObjectOf(added.Values[key])
			if !isPanel {
				panel = object("id", added.Values[key])
			}
			panels = append(panels, panel)
		}
		got, want := php.EncodeCanonical(Place(one.Values["existing"], panels, one.Values["placement"] == php.Value("bottom"))), php.EncodeCanonical(one.Values["expected"])
		if got != want {
			t.Errorf("%v places %s, not %s", one.Values["id"], got, want)
		}
	}
	var palette []string
	if err := json.Unmarshal([]byte(php.Encode(all.Values["palette"])), &palette); err != nil || !slices.Equal(palette, Palette) {
		t.Errorf("the palette is %v, not %v (%v)", Palette, palette, err)
	}
	neutral, _ := php.ObjectOf(all.Values["neutral"])
	if neutral.Values["label"] != php.Value(NeutralLabel) || neutral.Values["color"] != php.Value(NeutralColour) {
		t.Errorf("the band is %v", neutral.Values)
	}
}

func Test_gauge_scale_comes_from_the_profile(t *testing.T) {
	for given, want := range map[string][2]float64{
		`{"display":{"min":0,"max":80}}`:    {0, 80},
		`{"unit":"%"}`:                      {0, 100},
		`{"unit":"%","display":{"min":20}}`: {20, 100},
		`{"validation":{"rule":{"and":[{">=":[{"var":"value"},-5]},{"<=":[{"var":"value"},45.5]}]}}}`: {-5, 45.5},
		`{"validation":{"rule":{"and":[{">=":[{"var":"other"},-5]},{"<=":[{"var":"value"},45.5]}]}}}`: {},
		`{"display":{"min":"0","max":80}}`: {},
		`{"display":{"min":80,"max":80}}`:  {},
		`{}`:                               {},
	} {
		read, _ := php.Decode([]byte(given))
		parameter, _ := php.ObjectOf(read)
		if parameter == nil {
			parameter = php.NewObject()
		}
		least, most, known := Candidate{Parameter: parameter}.scale()
		if least != want[0] || most != want[1] || known != (want != [2]float64{}) {
			t.Errorf("%s gives %v to %v, %v", given, least, most, known)
		}
	}
}
