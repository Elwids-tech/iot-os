package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"app/tests"

	"go.laravel.com/laraveltest"
)

// The energy meter card of a Stat panel and its rows (spec 050, ADR-076). Nothing recorded
// from the PHP application knows them, so these tests stand on their own.

// marked are the readings the meter's profile marks, in the card's order.
var marked = []struct{ name, mark, kind, unit string }{
	{"energy_total", `{"role":"total"}`, "counter", "kWh"},
	{"current_l1", `{"group":"L1"}`, "measurement", "A"}, {"current_l2", `{"group":"L2"}`, "measurement", "A"}, {"current_l3", `{"group":"L3"}`, "measurement", "A"},
	{"voltage_l1", `{"group":"L1"}`, "measurement", "V"}, {"voltage_l2", `{"group":"L2"}`, "measurement", "V"}, {"voltage_l3", `{"group":"L3"}`, "measurement", "V"},
}

func markedUUID(index int) string {
	return fmt.Sprintf("00000000-0000-4000-8000-0000000db9%02d", index)
}

// marksPhases gives the profile the meter runs readings with neutral names and these marks,
// the phases in order and the kinds of reading not in the card's.
func marksPhases(t *testing.T, client *laraveltest.Client, without ...string) {
	t.Helper()
	var added []string
	for _, index := range []int{4, 5, 6, 1, 2, 3, 0} {
		one := marked[index]
		display := one.mark
		if slices.Contains(without, one.name) {
			display = `{}`
		}
		added = append(added, fmt.Sprintf(`{"uuid":"%s","key":"register_%d","label":"Register %d","kind":"%s","data_type":"number","unit":"%s","format":null,"reports_state":true,"accepts_command":false,"display":%s}`,
			markedUUID(index), index, index, one.kind, one.unit, display))
	}
	exec(t, client, `update public.device_configurations c
		set definition = (jsonb_set(c.definition::jsonb, '{profile_canonical_json}', to_jsonb(
			jsonb_set((c.definition->>'profile_canonical_json')::jsonb, '{parameters}', ((c.definition->>'profile_canonical_json')::jsonb->'parameters') || '[`+strings.Join(added, ",")+`]'::jsonb)::text)))::json
		from public.devices d where d.uuid = '`+boardMeter+`' and c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid)`)
}

func parameterNames(readings []map[string]any) (list []string) {
	for _, one := range readings {
		list = append(list, fmt.Sprint(one["parameter_uuid"]))
	}

	return list
}

func Test_assistant_makes_an_energy_meter_card(t *testing.T) {
	d := dashboardTalk(t)
	marksPhases(t, d.client)
	var all []string
	for index := range marked {
		all = append(all, markedUUID(index))
	}
	// One reading of the meter is enough: the card takes the ones the profile marks.
	made := d.drafts(map[string]any{"name": "Compressors", "panels": []any{
		panelOf("Compressor 02", map[string]any{"type": "status", "settings": map[string]any{"preset": "energy_meter", "compare_limit": 15}}, markedUUID(2)),
		panelOf("Compressor 03", nil, all...),
		panelOf("Air", map[string]any{"type": "status", "settings": map[string]any{"layout": "rows", "rows": []any{map[string]any{"label": "Air", "bar": true}}}, "reading_settings": []any{
			map[string]any{"parameter_uuid": pressure, "row": 1}, map[string]any{"parameter_uuid": temperature, "row": 2}}}, pressure, temperature),
	}})
	if made.Error != "" || len(made.Data.Panels) != 3 {
		t.Fatalf("it answered %+v", made)
	}
	card, chosen, rows := made.Data.Panels[0], made.Data.Panels[1], made.Data.Panels[2]
	for _, one := range []shownPanel{card, chosen} {
		if one.Type != "status" || one.Settings["preset"] != "energy_meter" || !slices.Equal(parameterNames(one.Readings), all) {
			t.Errorf("%s is %+v", one.Title, one)
		}
		if one.Place.Width != 4 || one.Place.Height != 11 {
			t.Errorf("%s has the place %+v", one.Title, one.Place)
		}
	}
	if card.Settings["compare_limit"] != float64(15) || chosen.Settings["compare_limit"] != float64(10) {
		t.Errorf("the limits are %v and %v", card.Settings["compare_limit"], chosen.Settings["compare_limit"])
	}
	if rows.Settings["layout"] != "rows" || rows.Readings[0]["row"] != float64(1) || rows.Readings[1]["row"] != float64(2) {
		t.Errorf("the rows are %+v", rows)
	}
	if said, isList := rows.Settings["rows"].([]any); !isList || len(said) != 1 || said[0].(map[string]any)["label"] != "Air" {
		t.Errorf("the rows say %+v", rows.Settings["rows"])
	}

	back := d.drafts(map[string]any{"dashboard_uuid": made.Data.Dashboard.UUID, "panels": []any{map[string]any{"panel_id": card.ID, "settings": map[string]any{"preset": "none"}}}})
	if back.Error != "" || len(back.Data.Changes) != 1 || back.Data.Panels[0].Settings["preset"] != nil || back.Data.Panels[0].Settings["compare_limit"] != nil {
		t.Errorf("without the preset it is %+v", back)
	}
}

func Test_assistant_does_not_guess_which_reading_is_a_phase(t *testing.T) {
	d := dashboardTalk(t)
	marksPhases(t, d.client, "current_l1", "current_l2", "current_l3")
	answer := d.drafts(map[string]any{"name": "A", "panels": []any{panelOf("Compressor 02", map[string]any{"type": "status", "settings": map[string]any{"preset": "energy_meter"}}, markedUUID(1))}})
	if said := answer.Details["panels.0.settings.preset"]; answer.Code != "invalid_input" || len(said) == 0 || !strings.Contains(said[0], "does not mark") {
		t.Errorf("it answered %+v", answer)
	}
	for name, one := range map[string]map[string]any{
		"panels.0.settings.preset":        panelOf("P", map[string]any{"type": "gauge", "settings": map[string]any{"preset": "energy_meter"}}, pressure),
		"panels.0.reading_settings.0.row": panelOf("P", map[string]any{"type": "table", "reading_settings": []any{map[string]any{"row": 2}}}, pressure),
		"panels.0.settings.compare_limit": panelOf("P", map[string]any{"type": "status", "settings": map[string]any{"compare_limit": 120}}, pressure),
	} {
		if answer := d.drafts(map[string]any{"name": "A", "panels": []any{one}}); answer.Code != "invalid_input" || len(answer.Details[name]) == 0 {
			t.Errorf("%s: it answered %+v", name, answer)
		}
	}
}

// Two readings marked as the same one are not told apart by their names or their order.
func Test_assistant_does_not_choose_between_two_marked_alike(t *testing.T) {
	d := dashboardTalk(t)
	was := marked[2].mark
	marked[2].mark = marked[1].mark
	defer func() { marked[2].mark = was }()
	marksPhases(t, d.client)
	answer := d.drafts(map[string]any{"name": "A", "panels": []any{panelOf("Compressor 02", map[string]any{"type": "status", "settings": map[string]any{"preset": "energy_meter"}}, markedUUID(1))}})
	if answer.Code != "invalid_input" || len(answer.Details["panels.0.settings.preset"]) == 0 {
		t.Errorf("it answered %+v", answer)
	}
}

// A mark is for any parameter: the whole device's figure or one of a group, never both.
func Test_profile_marks_totals_and_groups(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "profile-parameters.setup"))
	browser := tests.NewBrowser(t, client.Client)
	if res := browser.SignIn("admin@example.test"); res.Status != http.StatusOK {
		t.Fatalf("not signed in: %d %s", res.Status, res.Body)
	}
	recorded := tests.Recorded(t, "profile-parameters.store")
	path := recorded.Request.Path
	var usual map[string]any
	if err := json.Unmarshal(recorded.Request.Body, &usual); err != nil {
		t.Fatal(err)
	}
	add := func(key string, display map[string]any) (int, string) {
		t.Helper()
		body := map[string]any{"key": key, "label": key, "kind": "measurement", "data_type": "number", "unit": "bar", "display_config": display}
		for name, value := range usual {
			if _, set := body[name]; !set && !strings.HasSuffix(name, "_config") && name != "validation_logic" {
				body[name] = value
			}
		}
		body["draft_revision"] = value[int](t, client, `select draft_revision from public.device_profiles where id = 982001`)
		res := browser.Send(http.MethodPost, path, body, nil)

		return res.Status, res.Body
	}
	for name, one := range map[string]struct {
		display map[string]any
		status  int
		field   string
	}{
		"whole":   {map[string]any{"role": "total"}, http.StatusCreated, ""},
		"zone":    {map[string]any{"group": "Zone 4"}, http.StatusCreated, ""},
		"neither": {map[string]any{"role": nil, "group": nil}, http.StatusCreated, ""},
		"both":    {map[string]any{"role": "total", "group": "Zone 4"}, http.StatusUnprocessableEntity, "display_config.group"},
		"unknown": {map[string]any{"role": "current_l4"}, http.StatusUnprocessableEntity, "display_config.role"},
		"long":    {map[string]any{"group": strings.Repeat("a", 41)}, http.StatusUnprocessableEntity, "display_config.group"},
	} {
		if status, body := add(name, one.display); status != one.status || !strings.Contains(body, one.field) {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
}
