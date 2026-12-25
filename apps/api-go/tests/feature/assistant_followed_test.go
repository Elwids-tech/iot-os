package feature_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// The assistant's dashboard panels and a reading's thresholds (spec 048 FR-013 to FR-016):
// a new panel follows them, the assistant reads what a following panel draws, and ranges
// of its own stop the following. The fixture is the dashboards' (boards.setup).

// boardThresholds gives the board meter's profile thresholds for one reading.
func boardThresholds(t *testing.T, d *drafter, parameter, kind, unit, definition string) {
	t.Helper()
	exec(t, d.client, `insert into public.threshold_sets (uuid, organization_id, device_profile_id, parameter_uuid, kind, unit, definition, created_at, updated_at)
		select gen_random_uuid(), m.organization_id, a.device_profile_id, ?::uuid, ?, nullif(?, ''), ?::jsonb, now(), now()
		  from public.devices m
		  join public.device_configurations c on c.uuid = m.applied_configuration_uuid and c.device_id = m.id
		  join public.device_profile_artifacts a on a.id = c.device_profile_artifact_id
		 where m.uuid = ?`, parameter, kind, unit, definition, boardMeter)
}

func Test_assistant_follows_a_readings_thresholds(t *testing.T) {
	d := dashboardTalk(t)
	boardThresholds(t, d, pressure, "numeric", "kPa", `{"ranges":[
		{"key":"r1","from":null,"label":"Too low","level":"critical","alert":false},
		{"key":"r2","from":20,"label":"Fine","level":"normal","alert":false},
		{"key":"r3","from":80,"label":"High","level":"warning","color":"#2e90fa","alert":false}]}`)
	boardThresholds(t, d, runningNow, "values", "", `{"values":[
		{"value":"true","label":"Running","level":"normal","alert":false},
		{"value":"false","label":"Stopped","level":"warning","alert":false}]}`)

	ranges := func(panel shownPanel) string {
		out, _ := json.Marshal(panel.Readings[0]["ranges"])

		return string(out)
	}
	const followedRanges = `[{"color":"critical","label":"Too low"},{"color":"good","from":20,"label":"Fine"},{"color":"#2e90fa","from":80,"label":"High"}]`

	made := d.drafts(map[string]any{"name": "Followed", "panels": []any{
		panelOf("Gauge", map[string]any{"type": "gauge", "settings": map[string]any{"min": 0, "max": 50}}, pressure),
		panelOf("States", map[string]any{"type": "state_history"}, runningNow),
		panelOf("Other", map[string]any{"type": "status"}, temperature),
	}})
	if made.Error != "" || len(made.Data.Panels) != 3 {
		t.Fatalf("it answered %+v", made)
	}
	gauge, states, other := made.Data.Panels[0], made.Data.Panels[1], made.Data.Panels[2]
	if gauge.Readings[0]["follows_thresholds"] != true || ranges(gauge) != followedRanges {
		t.Errorf("the gauge is %+v", gauge.Readings[0])
	}
	if out, _ := json.Marshal(states.Readings[0]["state_colors"]); states.Readings[0]["follows_thresholds"] != true ||
		string(out) != `[{"color":"good","state":"on"},{"color":"warning","state":"off"}]` {
		t.Errorf("the states are %+v", states.Readings[0])
	}
	if other.Readings[0]["follows_thresholds"] != nil || other.Readings[0]["ranges"] != nil {
		t.Errorf("a reading without thresholds is %+v", other.Readings[0])
	}
	// The reading's limits are not the assistant's own, and 80 is past the gauge's scale.
	if made.Data.OwnRanges != nil || strings.Join(made.Data.OutsideScale, ",") != "Gauge" {
		t.Errorf("it is told of %v and %v", made.Data.OwnRanges, made.Data.OutsideScale)
	}
	draft := made.Data.Dashboard.UUID
	stored := func() map[string]any {
		for _, widget := range d.latest().Changes.Widgets {
			if widget["id"] == gauge.ID {
				return widget["config"].(map[string]any)["sources"].([]any)[0].(map[string]any)
			}
		}
		panels := d.latest().Changes.Document["widgets"].([]any)
		for _, one := range panels {
			if widget := one.(map[string]any); widget["id"] == gauge.ID {
				return widget["config"].(map[string]any)["sources"].([]any)[0].(map[string]any)
			}
		}
		t.Fatalf("the gauge is not kept")

		return nil
	}
	change := func(reading map[string]any) toolSaid {
		return d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{map[string]any{"panel_id": gauge.ID, "reading_settings": []any{reading}}}})
	}
	if source := stored(); source["follow_thresholds"] != true || len(source["thresholds"].([]any)) != 0 {
		t.Fatalf("it keeps %v", source)
	}

	// Ranges of its own are what the panel shows from then on.
	own := change(ranged(band(nil, "Fine", "good"), band(40, "High", "critical")))
	if own.Error != "" || own.Data.Panels[0].Readings[0]["follows_thresholds"] != nil ||
		ranges(own.Data.Panels[0]) != `[{"color":"good","label":"Fine"},{"color":"critical","from":40,"label":"High"}]` {
		t.Errorf("with ranges of its own it is %+v", own)
	}
	again := change(map[string]any{"follow_thresholds": true})
	if again.Error != "" || ranges(again.Data.Panels[0]) != followedRanges || !slices.Contains(again.Data.Changes[0].What, "ranges") {
		t.Errorf("following again it is %+v", again)
	}
	// Stopping keeps what the panel showed, as its own.
	kept := change(map[string]any{"follow_thresholds": false})
	if kept.Error != "" || kept.Data.Panels[0].Readings[0]["follows_thresholds"] != nil || ranges(kept.Data.Panels[0]) != followedRanges {
		t.Errorf("its own copy is %+v", kept)
	}
	if source := stored(); source["follow_thresholds"] != nil || len(source["thresholds"].([]any)) != 2 {
		t.Errorf("it keeps %v", source)
	}

	for name, one := range map[string]struct {
		reading map[string]any
		field   string
	}{
		"both at once": {map[string]any{"follow_thresholds": true, "ranges": []any{band(nil, "A", "good")}}, "panels.0.reading_settings.0.follow_thresholds"},
	} {
		if refused := change(one.reading); refused.Code != "invalid_input" || len(refused.Details[one.field]) == 0 {
			t.Errorf("%s answered %+v", name, refused)
		}
	}
	if refused := d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{map[string]any{"panel_id": other.ID, "reading_settings": []any{map[string]any{"follow_thresholds": true}}}}}); refused.Code != "invalid_input" ||
		len(refused.Details["panels.0.reading_settings.0.follow_thresholds"]) == 0 {
		t.Errorf("following nothing answered %+v", refused)
	}
}
