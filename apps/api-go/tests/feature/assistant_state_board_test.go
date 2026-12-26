package feature_test

import (
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
)

const (
	pumpRuns  = "00000000-0000-4000-8000-0000000dbb01"
	doorShut  = "00000000-0000-4000-8000-0000000dbb02"
	ovenPhase = "00000000-0000-4000-8000-0000000dbb03"
	kilnPhase = "00000000-0000-4000-8000-0000000dbb04"
)

// hasStates gives the meter two on/off readings, an enum whose good state its profile names, and
// one whose profile names none.
func hasStates(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	var added []string
	for _, one := range [][4]string{
		{pumpRuns, "pump_runs", "boolean", `{}`},
		{doorShut, "door_open", "boolean", `{}`},
		{ovenPhase, "oven_phase", "enum", `{"states":[{"value":"bake","label":"Baking","tone":"good"},{"value":"rest","label":"Resting"}]}`},
		{kilnPhase, "kiln_phase", "enum", `{"states":[{"value":"fire","label":"Firing"},{"value":"cool","label":"Cooling"}]}`},
	} {
		added = append(added, fmt.Sprintf(`{"uuid":"%s","key":"%s","label":"%s","kind":"measurement","data_type":"%s","unit":null,"format":null,"reports_state":true,"accepts_command":false,"display":%s}`, one[0], one[1], one[1], one[2], one[3]))
	}
	exec(t, client, `update public.device_configurations c
		set definition = (jsonb_set(c.definition::jsonb, '{profile_canonical_json}', to_jsonb(
			jsonb_set((c.definition->>'profile_canonical_json')::jsonb, '{parameters}', ((c.definition->>'profile_canonical_json')::jsonb->'parameters') || '[`+strings.Join(added, ",")+`]'::jsonb)::text)))::json
		from public.devices d where d.uuid = '`+boardMeter+`' and c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid)`)
}

func Test_assistant_makes_a_state_board_and_a_wall(t *testing.T) {
	d := dashboardTalk(t)
	hasStates(t, d.client)
	said := func(parameter string, more map[string]any) map[string]any {
		more["parameter_uuid"] = parameter
		return more
	}
	made := d.drafts(map[string]any{"name": "Hall", "panels": []any{
		// Several on/off readings and no kind: a board.
		panelOf("Pumps", nil, pumpRuns, doorShut, ovenPhase),
		panelOf("Doors", map[string]any{"type": "state_history", "settings": map[string]any{"layout": "board", "order": "fixed", "period": "today"}, "reading_settings": []any{
			said(doorShut, map[string]any{"running_states": []any{"off"}, "state_names": []any{map[string]any{"state": "off", "name": "Shut"}}}),
		}}, doorShut, pumpRuns),
		panelOf("For the TV", map[string]any{"type": "state_history", "settings": map[string]any{"layout": "wall", "text_size": "large"}, "reading_settings": []any{
			said(kilnPhase, map[string]any{"running_states": []any{"fire"}}),
		}}, pumpRuns, kilnPhase),
	}})
	if made.Error != "" || len(made.Data.Panels) != 3 {
		t.Fatalf("it answered %+v", made)
	}
	pumps, doors, tv := made.Data.Panels[0], made.Data.Panels[1], made.Data.Panels[2]
	if pumps.Type != "state_history" || pumps.Settings["layout"] != "board" || pumps.Place.Width != 12 {
		t.Errorf("the suggested panel is %+v", pumps)
	}
	if doors.Settings["order"] != "fixed" || doors.Settings["period"] != "today" || doors.Place.Width != 12 {
		t.Errorf("the board is %+v", doors)
	}
	if tv.Settings["layout"] != "wall" || tv.Settings["text_size"] != "large" || tv.Place.Height != 30 {
		t.Errorf("the wall is %+v", tv)
	}
	if got := fmt.Sprint(doors.Readings[0]["running_states"], doors.Readings[0]["state_names"]); !strings.Contains(got, "Shut") || !strings.Contains(strings.ToLower(got), "false") && !strings.Contains(strings.ToLower(got), "off") {
		t.Errorf("the door says %+v", doors.Readings[0])
	}

	back := d.drafts(map[string]any{"dashboard_uuid": made.Data.Dashboard.UUID, "panels": []any{map[string]any{"panel_id": doors.ID, "settings": map[string]any{"layout": "timeline"}}}})
	if back.Error != "" || len(back.Data.Changes) != 1 {
		t.Errorf("as timelines it is %+v", back)
	}
}

func Test_assistant_does_not_guess_what_counts_as_running(t *testing.T) {
	d := dashboardTalk(t)
	hasStates(t, d.client)
	board := func(settings map[string]any, reading map[string]any, parameters ...string) map[string]any {
		more := map[string]any{"type": "state_history", "settings": settings}
		if reading != nil {
			more["reading_settings"] = []any{reading}
		}
		return panelOf("P", more, parameters...)
	}
	onBoard := map[string]any{"layout": "board"}
	for name, one := range map[string]map[string]any{
		"an enum whose profile calls no state good": board(onBoard, nil, pumpRuns, kilnPhase),
		"a state the reading does not have":         board(onBoard, map[string]any{"parameter_uuid": ovenPhase, "running_states": []any{"boil"}}, ovenPhase),
		"a name the profile gives already":          board(onBoard, map[string]any{"parameter_uuid": ovenPhase, "state_names": []any{map[string]any{"state": "bake", "name": "Hot"}}}, ovenPhase),
		"an order on another kind":                  panelOf("P", map[string]any{"type": "table", "settings": map[string]any{"order": "fixed"}}, pressure),
		"a measured value on a board":               board(onBoard, nil, pressure),
	} {
		if answer := d.drafts(map[string]any{"name": "A", "panels": []any{one}}); answer.Code != "invalid_input" || len(answer.Details) == 0 {
			t.Errorf("%s: it answered %+v", name, answer)
		}
	}
}
