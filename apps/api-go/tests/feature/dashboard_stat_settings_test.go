package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"app/tests"
)

// How a Stat panel shows its values: this build alone saves these settings (ADR-060),
// so these tests stand where the replay of the PHP application's answers stands for
// ported operations.
func Test_stat_panel_display_settings(t *testing.T) {
	client := tests.New(t)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "boards.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	browser := tests.NewBrowser(t, client.Client)
	if res := browser.SignIn("admin@example.test"); res.Status != http.StatusOK {
		t.Fatalf("not signed in: %d %s", res.Status, res.Body)
	}
	org := value[string](t, client, `select uuid::text from public.organizations where slug = ?`, acmeUUID)
	path := "/api/v1/organizations/" + org + "/dashboards/" + board
	read := func(body string) map[string]any {
		t.Helper()
		var got struct{ Data map[string]any }
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}

		return got.Data
	}
	res := browser.Send(http.MethodGet, path, nil, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("read: %d %s", res.Status, res.Body)
	}
	opened := read(res.Body)
	revision := opened["revision"]
	var widget map[string]any
	for _, one := range list(t, opened["widgets"]) {
		if found := object(t, one); found["type"] == "status" {
			widget = found
		}
	}
	if widget == nil {
		t.Fatalf("the fixture has no Stat panel: %v", opened["widgets"])
	}
	id := widget["id"]
	// save saves the dashboard with this one panel changed, and gives its config back.
	save := func(kind string, config, source map[string]any) (int, map[string]any, string) {
		t.Helper()
		sources := []any{}
		for _, one := range list(t, object(t, widget["config"])["sources"]) {
			changed := map[string]any{}
			for key, was := range object(t, one) {
				changed[key] = was
			}
			for key, now := range source {
				changed[key] = now
			}
			sources = append(sources, changed)
		}
		settings := map[string]any{"sources": sources}
		for key, now := range config {
			settings[key] = now
		}
		body := map[string]any{"name": opened["name"], "revision": revision, "defaults": opened["defaults"], "widgets": []any{map[string]any{"id": id, "schema_version": widget["schema_version"],
			"type": kind, "title": "Right now", "description": "", "config": settings}},
			"layouts": map[string]any{"lg": []any{map[string]any{"i": id, "x": 0, "y": 0, "w": 4, "h": 8}}}}
		res := browser.Send(http.MethodPut, path, body, nil)
		if res.Status != http.StatusOK {
			return res.Status, nil, res.Body
		}
		saved := read(res.Body)
		revision = saved["revision"]

		return res.Status, object(t, object(t, list(t, saved["widgets"])[0])["config"]), res.Body
	}

	chosen := map[string]any{"align": "right", "value_size": "xl", "unit_style": "raised", "detail": "change", "color_mode": "background", "value_layout": "side", "trend": false}
	status, config, body := save("status", chosen, map[string]any{"shorten": true})
	if status != http.StatusOK {
		t.Fatalf("save: %d %s", status, body)
	}
	for key, want := range chosen {
		if config[key] != want {
			t.Errorf("%s is saved as %v, not %v", key, config[key], want)
		}
	}
	if got := object(t, list(t, config["sources"])[0])["shorten"]; got != true {
		t.Errorf("shorten is saved as %v", got)
	}

	// A default is the absent key, so a dashboard saved earlier never gains one.
	usual := map[string]any{"align": "left", "value_size": "auto", "unit_style": "small", "detail": "range", "color_mode": "value", "value_layout": "stacked", "trend": true}
	status, config, body = save("status", usual, map[string]any{"shorten": false})
	if status != http.StatusOK {
		t.Fatalf("save the defaults: %d %s", status, body)
	}
	for key := range usual {
		if got, found := config[key]; found {
			t.Errorf("the default of %s is stored as %v", key, got)
		}
	}
	if got, found := object(t, list(t, config["sources"])[0])["shorten"]; found {
		t.Errorf("shorten off is stored as %v", got)
	}

	for key, wrong := range map[string]any{"align": "middle", "value_size": "huge", "unit_style": "bold", "detail": "median", "color_mode": "rainbow", "value_layout": "grid", "trend": "sometimes"} {
		if status, _, body := save("status", map[string]any{key: wrong}, nil); status != http.StatusUnprocessableEntity {
			t.Errorf("%s %v: %d %s", key, wrong, status, body)
		}
	}
	// Rows and the energy meter card (spec 050): the other of the two leaves nothing behind.
	if status, config, body = save("status", map[string]any{"layout": "rows", "compare_limit": 20, "rows": []any{map[string]any{}, map[string]any{"label": "Air", "bar": true}}}, map[string]any{"row": 2}); status != http.StatusOK {
		t.Fatalf("save rows: %d %s", status, body)
	}
	if _, limited := config["compare_limit"]; config["layout"] != "rows" || limited || object(t, list(t, config["sources"])[0])["row"] != float64(2) {
		t.Errorf("rows are saved as %v", config)
	}
	if said := list(t, config["rows"]); len(said) != 2 || object(t, said[1])["label"] != "Air" || object(t, said[1])["bar"] != true {
		t.Errorf("the rows say %v", config["rows"])
	}
	if status, config, body = save("status", map[string]any{"preset": "energy_meter", "layout": "rows", "compare_limit": 0}, map[string]any{"row": 2}); status != http.StatusOK {
		t.Fatalf("save the card: %d %s", status, body)
	}
	if _, rows := config["layout"]; config["preset"] != "energy_meter" || rows || config["compare_limit"] != float64(0) || object(t, list(t, config["sources"])[0])["row"] != nil {
		t.Errorf("the card is saved as %v", config)
	}
	for key, wrong := range map[string]any{"rows": []any{map[string]any{"colour": "red"}}, "layout": "table", "preset": "steam_meter", "compare_limit": 101} {
		if status, _, body := save("status", map[string]any{key: wrong}, nil); status != http.StatusUnprocessableEntity {
			t.Errorf("%s %v: %d %s", key, wrong, status, body)
		}
	}
	if status, _, body := save("status", map[string]any{"layout": "rows"}, map[string]any{"row": 9}); status != http.StatusUnprocessableEntity {
		t.Errorf("a ninth row: %d %s", status, body)
	}
	if status, _, body := save("timeseries", map[string]any{"preset": "energy_meter"}, nil); status != http.StatusUnprocessableEntity {
		t.Errorf("a time series with a preset: %d %s", status, body)
	}
	// No other panel takes them.
	if status, _, body := save("timeseries", map[string]any{"align": "right"}, nil); status != http.StatusUnprocessableEntity {
		t.Errorf("a time series with an alignment: %d %s", status, body)
	}
}
