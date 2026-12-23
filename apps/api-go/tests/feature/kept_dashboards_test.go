package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"app/domain/dashboards"
	"app/support/php"
	"app/tests"
)

// Dashboards where the recorded answers (dashboards*_test.go, boards.*) have no case.

const (
	oldTracker   = "11111111-1111-4111-8111-111111111111"
	otherTracker = "22222222-2222-4222-8222-222222222222"
	newTracker   = "aaaaaaaa-1111-4111-8111-111111111111"
	oldFlow      = "33333333-3333-4333-8333-333333333333"
	newFlow      = "bbbbbbbb-3333-4333-8333-333333333333"
	otherFlow    = "44444444-4444-4444-8444-444444444444"
	oldWorkflow  = "55555555-5555-4555-8555-555555555555"
	newWorkflow  = "cccccccc-5555-4555-8555-555555555555"
	oldFence     = "66666666-6666-4666-8666-666666666666"
)

func boardPanel(id, kind, config string) string {
	return `{"id": "` + id + `", "schema_version": 2, "type": "` + kind + `", "title": "` + id + `", "description": "", "config": ` + config + `}`
}

func boardSource(device, parameter string) string {
	return `{"device_uuid": "` + device + `", "parameter_uuid": "` + parameter + `", "device_name": "Tracker", "label": "Flow"}`
}

// everyPanel is a panel of each type for the old tracker.
func everyPanel() []string {
	panels := []string{}
	for _, kind := range []string{"status", "timeseries", "controls", "state_history", "color_history", "gauge", "table", "consumption"} {
		panels = append(panels, boardPanel(kind, kind, `{"sources": [`+boardSource(oldTracker, oldFlow)+`]}`))
	}

	return append(panels,
		boardPanel("device_health", "device_health", `{"sources": [], "devices": [{"device_uuid": "`+oldTracker+`", "device_name": "Tracker"}]}`),
		boardPanel("location", "location", `{"sources": [], "location_device_uuids": ["`+oldTracker+`"], "geofence_uuid": "`+oldFence+`"}`),
		boardPanel("alerts", "alerts", `{"sources": [], "workflow_uuid": "`+oldWorkflow+`"}`),
		boardPanel("text", "text", `{"sources": [], "text": "Read me"}`))
}

// rewritten rewrites the panels and gives back the panels kept, by id, as JSON.
func rewritten(t *testing.T, panels []string, references map[string]string, parameters map[string]string, copied bool) (map[string]string, string, dashboards.Omitted) {
	t.Helper()
	places := []string{}
	for i, panel := range panels {
		var one struct{ ID string }
		if err := json.Unmarshal([]byte(panel), &one); err != nil {
			t.Fatal(err)
		}
		places = append(places, `{"i": "`+one.ID+`", "x": 0, "y": `+strconv.Itoa(i*2)+`, "w": 6, "h": 2}`)
	}
	widgets, _ := php.Decode([]byte("[" + strings.Join(panels, ",") + "]"))
	layouts, _ := php.Decode([]byte(`{"lg": [` + strings.Join(places, ",") + `]}`))
	made, err := dashboards.Rewrite(widgets, layouts, map[string]string{oldTracker: newTracker}, parameters, references, copied)
	if err != nil {
		t.Fatal(err)
	}
	kept, order := map[string]string{}, []string{}
	for _, widget := range made.Widgets {
		written := php.Encode(widget)
		var one struct{ ID string }
		_ = json.Unmarshal([]byte(written), &one)
		kept[one.ID] = string(written)
		order = append(order, one.ID)
	}
	written := php.Encode(made.Layouts)
	var placed struct{ Lg []struct{ I string } }
	if err := json.Unmarshal([]byte(written), &placed); err != nil {
		t.Fatal(err)
	}
	where := []string{}
	for _, one := range placed.Lg {
		where = append(where, one.I)
	}
	if fmt.Sprint(where) != fmt.Sprint(order) {
		t.Errorf("the panels are %v and their places %v", order, where)
	}

	return kept, strings.Join(order, ","), made.Omitted
}

// A moved device's dashboards follow it: every panel type names the new device, and what
// does not come along is left out and listed.
func Test_dashboards_rewrite_EveryPanelType(t *testing.T) {
	parameters := map[string]string{oldFlow: newFlow}
	kept, order, omitted := rewritten(t, everyPanel(), map[string]string{oldWorkflow: newWorkflow}, parameters, false)
	if order != "status,timeseries,controls,state_history,color_history,gauge,table,consumption,device_health,location,alerts,text" || len(omitted.Panels) != 0 {
		t.Errorf("a move kept %s and left out %v", order, omitted.Panels)
	}
	for id, panel := range kept {
		want := map[string]string{"device_health": newTracker, "location": newTracker, "alerts": newWorkflow, "text": "Read me"}[id]
		if want == "" {
			want = newFlow
			if !strings.Contains(panel, newTracker) {
				t.Errorf("%s does not name the new device: %s", id, panel)
			}
		}
		if !strings.Contains(panel, want) || strings.Contains(panel, oldTracker) || strings.Contains(panel, oldFlow) || strings.Contains(panel, oldWorkflow) {
			t.Errorf("%s was rewritten as %s", id, panel)
		}
	}
	if strings.Contains(kept["location"], "geofence_uuid") || fmt.Sprint(omitted.References) != "[{location geofence "+oldFence+"}]" {
		t.Errorf("the map is %s, left out %v", kept["location"], omitted.References)
	}

	// A copy keeps only what shows a moving device.
	panels := append(everyPanel(),
		boardPanel("mixed", "timeseries", `{"sources": [`+boardSource(oldTracker, oldFlow)+`,`+boardSource(otherTracker, otherFlow)+`]}`),
		boardPanel("only-other", "status", `{"sources": [`+boardSource(otherTracker, otherFlow)+`]}`),
		boardPanel("fleet", "device_health", `{"sources": [], "devices": [{"device_uuid": "`+oldTracker+`", "device_name": "A"}, {"device_uuid": "`+otherTracker+`", "device_name": "B"}]}`))
	kept, order, omitted = rewritten(t, panels, nil, map[string]string{oldFlow: newFlow, otherFlow: otherFlow}, true)
	if order != "status,timeseries,controls,state_history,color_history,gauge,table,consumption,device_health,location,mixed,fleet" {
		t.Errorf("a copy kept %s", order)
	}
	if strings.Contains(kept["mixed"], otherTracker) || strings.Contains(kept["fleet"], otherTracker) {
		t.Errorf("a copy still shows the other device: %s %s", kept["mixed"], kept["fleet"])
	}
	left := []string{}
	for _, panel := range omitted.Panels {
		left = append(left, panel.ID+strings.Join(panel.Devices, "+"))
	}
	if strings.Join(left, ",") != "alerts,text,only-other"+otherTracker || fmt.Sprint(omitted.Sources) != "[{mixed "+otherTracker+"} {fleet "+otherTracker+"}]" {
		t.Errorf("a copy left out %v and %v", left, omitted.Sources)
	}

	// A source whose parameter does not come along is dropped, and its panel with it.
	_, order, omitted = rewritten(t, []string{boardPanel("stale", "status", `{"sources": [`+boardSource(oldTracker, otherFlow)+`]}`)}, nil, parameters, false)
	if order != "" || fmt.Sprint(omitted.Panels) != "[{stale stale ["+oldTracker+"]}]" {
		t.Errorf("a panel without its reading: kept %q, left out %v", order, omitted.Panels)
	}
}

// A share to edit lets a person change a dashboard, never share, archive or delete it; a
// copy has the original's audience and its maker as owner.
func Test_v1_dashboards_AShareToEditIsNotOwnership(t *testing.T) {
	client := tests.New(t)
	owner, member := signedInPerson(t, client, "admin@example.test"), signedInPerson(t, client, "viewer@example.test")
	plain := map[string]any{"name": "Line 2", "widgets": []any{}, "layouts": map[string]any{"lg": []any{}}, "defaults": map[string]any{
		"range": map[string]any{"mode": "relative", "preset": "6h"}, "timezone": "browser", "refresh": 0}}
	made := owner.Send(http.MethodPost, acmeManagedPath+"/dashboards", plain, nil)
	var created struct{ Data struct{ UUID string } }
	if err := json.Unmarshal([]byte(made.Body), &created); err != nil || made.Status != http.StatusOK {
		t.Fatalf("the dashboard answered %d %s", made.Status, made.Body)
	}
	path := acmeManagedPath + "/dashboards/" + created.Data.UUID
	expect := func(browser *tests.Browser, status int, method, path string, body any) string {
		t.Helper()
		res := browser.Send(method, path, body, nil)
		if res.Status != status {
			t.Errorf("%s %s answered %d %s, want %d", method, path, res.Status, res.Body, status)
		}

		return res.Body
	}
	share := func(access, level string) {
		t.Helper()
		shares := []any{}
		if level != "" {
			shares = append(shares, map[string]any{"type": "user", "id": 2, "level": level})
		}
		expect(owner, http.StatusOK, http.MethodPut, path+"/access", map[string]any{"access": access, "shares": shares})
	}
	change := map[string]any{"revision": 1}
	for key, was := range plain {
		change[key] = was
	}
	refused := func() {
		t.Helper()
		expect(member, http.StatusForbidden, http.MethodGet, path+"/access", nil)
		expect(member, http.StatusForbidden, http.MethodPut, path+"/access", map[string]any{"access": "organization", "shares": []any{}})
		expect(member, http.StatusForbidden, http.MethodPost, path+"/archive", nil)
		expect(member, http.StatusForbidden, http.MethodDelete, path, nil)
		expect(member, http.StatusForbidden, http.MethodPost, path+"/duplicate", map[string]any{"name": "Mine"})
	}
	share("restricted", "")
	expect(member, http.StatusForbidden, http.MethodGet, path, nil)
	share("restricted", "view")
	expect(member, http.StatusOK, http.MethodGet, path, nil)
	expect(member, http.StatusForbidden, http.MethodPut, path, change)
	refused()
	share("restricted", "edit")
	expect(member, http.StatusOK, http.MethodPut, path, change)
	expect(member, http.StatusOK, http.MethodPost, path+"/revisions/1/restore", map[string]any{"revision": 2})
	refused()

	var copied struct {
		Data struct{ UUID, Access string }
	}
	if err := json.Unmarshal([]byte(expect(owner, http.StatusOK, http.MethodPost, path+"/duplicate", map[string]any{"name": "Copy"})), &copied); err != nil {
		t.Fatal(err)
	}
	audience := value[string](t, client, `select d.access || ' ' || d.created_by || ' ' || (select string_agg(s.user_id || ':' || s.level, ',') from public.dashboard_shares s where s.dashboard_id = d.id)
		from public.dashboards d where d.uuid = ?::uuid`, copied.Data.UUID)
	if audience != "restricted 1 2:edit" {
		t.Errorf("the copy's audience is %q", audience)
	}
	expect(owner, http.StatusNoContent, http.MethodDelete, path, nil)
	if shares := value[int64](t, client, `select count(*) from public.dashboard_shares s left join public.dashboards d on d.id = s.dashboard_id where d.id is null`); shares != 0 {
		t.Errorf("%d shares outlived their dashboard", shares)
	}
}

// Settings that are on unless turned off are kept only when off, on the panel type they are for.
func Test_v1_dashboards_KeepsOnlySettingsTurnedOff(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "boards.setup"))
	manager := signedInPerson(t, client, "admin@example.test")
	save := func(kind string, config map[string]any) (int, map[string]any) {
		t.Helper()
		settings := map[string]any{"sources": []any{map[string]any{"device_uuid": "00000000-0000-4000-8000-0000000db1d1", "parameter_uuid": "00000000-0000-4000-8000-0000000db1a2",
			"label": "", "unit": nil, "data_type": "number", "color": "#2563eb", "base": map[string]any{"label": "Current", "color": "#64748b"}, "thresholds": []any{}}}}
		if kind == "gauge" {
			settings["min"], settings["max"] = 0, 100
		}
		for key, now := range config {
			settings[key] = now
		}
		res := manager.Send(http.MethodPost, acmeManagedPath+"/dashboards", map[string]any{"name": "Boiler", "widgets": []any{map[string]any{"id": "p-1", "schema_version": 2, "type": kind, "title": "Panel", "description": "", "config": settings}},
			"layouts":  map[string]any{"lg": []any{map[string]any{"i": "p-1", "x": 0, "y": 0, "w": 6, "h": 8}}},
			"defaults": map[string]any{"range": map[string]any{"mode": "relative", "preset": "6h"}, "timezone": "browser", "refresh": 0}}, nil)
		if res.Status != http.StatusOK {
			return res.Status, nil
		}
		var body map[string]any
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatal(err)
		}

		return res.Status, object(t, object(t, list(t, object(t, body["data"])["widgets"])[0])["config"])
	}
	for setting, its := range map[string]string{"alert_limits": "timeseries", "range_labels": "gauge"} {
		if status, config := save(its, map[string]any{setting: false}); status != http.StatusOK || config[setting] != false {
			t.Errorf("%s off is saved as %d %v", setting, status, config[setting])
		}
		for _, on := range []map[string]any{{setting: true}, {}} {
			status, config := save(its, on)
			if _, kept := config[setting]; status != http.StatusOK || kept {
				t.Errorf("%s on (%v) answered %d and is kept: %v", setting, on, status, kept)
			}
		}
		if status, _ := save(its, map[string]any{setting: "sometimes"}); status != http.StatusUnprocessableEntity {
			t.Errorf("%s in words answered %d", setting, status)
		}
		for _, kind := range []string{"status", "timeseries", "gauge", "table"} {
			if kind == its {
				continue
			}
			if status, _ := save(kind, map[string]any{setting: false}); status != http.StatusUnprocessableEntity {
				t.Errorf("%s on a %s panel answered %d", setting, kind, status)
			}
		}
	}
}
