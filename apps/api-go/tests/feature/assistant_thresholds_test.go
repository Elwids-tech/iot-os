package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"go.laravel.com/db"
)

// Thresholds through the assistant (spec 048 story 8): it reads and proposes them, and only
// the person's Save writes them. The fixture is the dashboards' (boards.setup).

type thresholdsSaid struct {
	Error, Code string
	Details     map[string][]string
	Data        struct {
		Saved   bool
		MaySave bool `json:"may_save"`
		Profile struct {
			UUID, Name string
			Devices    int
		}
		Device   *struct{ UUID, Name string }
		Readings []struct {
			ParameterUUID     string         `json:"parameter_uuid"`
			Kind              string         `json:"kind"`
			Takes             []string       `json:"takes"`
			ProfileThresholds map[string]any `json:"profile_thresholds"`
			OwnThresholds     map[string]any `json:"this_devices_own"`
		}
		Proposed     []struct{ Definition map[string]any }
		LastProposal *struct{ Status, Summary string } `json:"last_proposal"`
	}
}

func (d *drafter) thresholds(name string, with map[string]any) thresholdsSaid {
	d.t.Helper()
	d.calls(name, with)
	results := d.provider.results(1)
	var got thresholdsSaid
	if err := json.Unmarshal([]byte(results[len(results)-1]), &got); err != nil {
		d.t.Fatalf("%v: %s", err, results[len(results)-1])
	}

	return got
}

// boardParameters lists the readings of a device's profile, as a published one has them.
const boardParameters = `insert into public.profile_parameters (uuid, device_profile_id, key, label, kind, data_type, unit, sort_order)
		select (p.value->>'uuid')::uuid, a.device_profile_id, p.value->>'key', p.value->>'label', coalesce(p.value->>'kind', 'measurement'), p.value->>'data_type',
		       p.value->>'unit', p.ordinality
		  from public.devices m
		  join public.device_configurations c on c.uuid = m.applied_configuration_uuid and c.device_id = m.id
		  join public.device_profile_artifacts a on a.id = c.device_profile_artifact_id
		  cross join jsonb_array_elements(coalesce(c.definition->>'profile_canonical_json', a.definition::text)::jsonb->'parameters') with ordinality p
		 where m.uuid = ?`

// thresholdTalk is a dashboard conversation whose board meter's profile lists its
// readings, as a profile that was published does.
func thresholdTalk(t *testing.T) *drafter {
	t.Helper()
	d := dashboardTalk(t)
	exec(t, d.client, boardParameters, boardMeter)

	return d
}

func pressureRanges(profile string, more map[string]any, rows ...map[string]any) map[string]any {
	if rows == nil {
		rows = []map[string]any{
			{"from": 80, "label": "High", "level": "critical"},
			{"label": "Fine", "level": "normal"},
		}
	}
	item := map[string]any{"profile_uuid": profile, "parameter_uuid": pressure, "ranges": rows, "basis": "You gave 80 kPa as too high."}
	for key, value := range more {
		item[key] = value
	}

	return map[string]any{"thresholds": []any{item}}
}

func stored(d *drafter) []string {
	d.t.Helper()
	found, err := db.Select[string](d.client.Context(), `select case when device_id is null then 'profile ' else 'device ' end || revision || ' ' || definition::text
		from public.threshold_sets order by device_id nulls first`)
	if err != nil {
		d.t.Fatal(err)
	}

	return found
}

func Test_assistant_proposes_thresholds_and_a_person_saves_them(t *testing.T) {
	d := thresholdTalk(t)

	read := d.thresholds("read_thresholds", map[string]any{"device_uuid": boardMeter})
	if read.Error != "" || read.Data.Profile.UUID == "" || read.Data.Device == nil || !read.Data.MaySave || len(read.Data.Readings) == 0 {
		t.Fatalf("it read %+v", read)
	}
	profile := read.Data.Profile.UUID

	proposed := d.thresholds("propose_thresholds", pressureRanges(profile, nil))
	if proposed.Error != "" || proposed.Data.Saved || len(proposed.Data.Proposed) != 1 {
		t.Fatalf("it answered %+v", proposed)
	}
	// The ranges come back lowest first, each with a key, and nothing alerts.
	encoded, _ := json.Marshal(proposed.Data.Proposed[0].Definition["ranges"])
	if string(encoded) != `[{"alert":false,"from":null,"key":"r1","label":"Fine","level":"normal"},{"alert":false,"from":80,"key":"r2","label":"High","level":"critical"}]` {
		t.Errorf("it proposes %s", encoded)
	}
	if found := stored(d); len(found) != 0 {
		t.Fatalf("a proposal saved %v", found)
	}
	waiting := d.latest()
	if waiting.Section != "thresholds" || waiting.Status != "pending" {
		t.Fatalf("it keeps %+v", waiting)
	}

	answers(t, d.decides(waiting, "approve"), http.StatusOK)
	if found := stored(d); len(found) != 1 || found[0][:10] != "profile 1 " {
		t.Fatalf("saved, there is %v", found)
	}
	if d.latest().Status != "applied" {
		t.Errorf("it is %s", d.latest().Status)
	}
	// Pressed again, nothing more happens.
	answers(t, d.decides(waiting, "approve"), http.StatusOK)

	again := d.thresholds("read_thresholds", map[string]any{"profile_uuid": profile})
	if again.Data.LastProposal == nil || again.Data.LastProposal.Status != "applied" {
		t.Errorf("it is told of %+v", again.Data.LastProposal)
	}
	if same := d.thresholds("propose_thresholds", pressureRanges(profile, nil)); same.Code != "conflict" {
		t.Errorf("the same again answered %+v", same)
	}
}

func Test_assistant_thresholds_for_one_device_and_a_stale_proposal(t *testing.T) {
	d := thresholdTalk(t)
	profile := d.thresholds("read_thresholds", map[string]any{"device_uuid": boardMeter}).Data.Profile.UUID

	d.thresholds("propose_thresholds", pressureRanges(profile, map[string]any{"device_uuid": boardMeter, "applies_to": "device"}))
	answers(t, d.decides(d.latest(), "approve"), http.StatusOK)
	if found := stored(d); len(found) != 1 || found[0][:9] != "device 1 " {
		t.Fatalf("saved, there is %v", found)
	}

	d.thresholds("propose_thresholds", pressureRanges(profile, nil,
		map[string]any{"label": "Fine", "level": "normal"}, map[string]any{"from": 60, "label": "High", "level": "warning"}))
	first := d.latest()
	d.thresholds("propose_thresholds", pressureRanges(profile, nil,
		map[string]any{"label": "Fine", "level": "normal"}, map[string]any{"from": 70, "label": "High", "level": "warning"}))
	// A new proposal takes the place of the one that waited.
	answers(t, d.decides(first, "approve"), http.StatusConflict)

	// Meanwhile someone saves the profile's set in the editor.
	exec(t, d.client, `insert into public.threshold_sets (uuid, organization_id, device_profile_id, parameter_uuid, kind, unit, definition, revision, created_at, updated_at)
		select gen_random_uuid(), organization_id, device_profile_id, parameter_uuid, kind, unit, definition, 1, now(), now() from public.threshold_sets`)
	latest := d.latest()
	answers(t, d.decides(latest, "approve"), http.StatusConflict, "changed since this was proposed")
	if d.latest().Status != "superseded" || len(stored(d)) != 2 {
		t.Errorf("it is %s, with %v", d.latest().Status, stored(d))
	}
}

func Test_assistant_thresholds_need_permission_and_stand_the_rules(t *testing.T) {
	d := thresholdTalk(t)
	profile := d.thresholds("read_thresholds", map[string]any{"device_uuid": boardMeter}).Data.Profile.UUID

	wrong := d.thresholds("propose_thresholds", pressureRanges(profile, nil,
		map[string]any{"from": 10, "label": "Fine", "level": "normal"}, map[string]any{"from": 70, "label": "High", "level": "warning"}))
	if wrong.Error == "" || len(stored(d)) != 0 {
		t.Errorf("ranges without a lowest one answered %+v", wrong)
	}

	d.thresholds("propose_thresholds", pressureRanges(profile, nil))
	waiting := d.latest()
	answers(t, d.decides(waiting, "reject"), http.StatusOK)
	answers(t, d.decides(waiting, "approve"), http.StatusConflict)

	d.thresholds("propose_thresholds", pressureRanges(profile, nil))
	exec(t, d.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Threshold.manage')`)
	exec(t, d.client, `update public.users set is_super_admin = false where email = 'admin@example.test'`)
	answers(t, d.decides(d.latest(), "approve"), http.StatusForbidden)
	if refused := d.thresholds("propose_thresholds", pressureRanges(profile, nil)); refused.Code != "permission" || len(stored(d)) != 0 {
		t.Errorf("without permission it answered %+v", refused)
	}
}

// With other devices on the profile, a proposal for a tagged one is not saved until the
// person says whom it is for (FR-037).
func Test_assistant_thresholds_ask_whom_they_are_for(t *testing.T) {
	d := thresholdTalk(t)
	read := d.thresholds("read_thresholds", map[string]any{"device_uuid": boardMeter})
	d.thresholds("propose_thresholds", map[string]any{"thresholds": []any{map[string]any{
		"profile_uuid": read.Data.Profile.UUID, "parameter_uuid": runningNow, "device_uuid": boardMeter, "basis": "You said a stopped meter is a fault.",
		"values": []any{map[string]any{"value": "false", "label": "Stopped", "level": "critical"}, map[string]any{"value": "true", "label": "Running", "level": "normal"}},
	}}})
	waiting := d.latest()
	answers(t, d.decides(waiting, "approve"), http.StatusUnprocessableEntity, "every device of the profile")
	res := d.browser.Send(http.MethodPost, acmeTalks+"/"+d.talk+"/proposals/"+waiting.ID+"/decision",
		map[string]any{"decision": "approve", "content_hash": waiting.ContentHash, "request_id": "a5c0ffee-0000-4000-8000-00000000e000", "scope": "device"}, nil)
	answers(t, res, http.StatusOK)
	if found := stored(d); len(found) != 1 || found[0][:9] != "device 1 " {
		t.Errorf("saved, there is %v", found)
	}
}
