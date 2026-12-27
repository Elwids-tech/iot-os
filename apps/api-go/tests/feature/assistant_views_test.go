package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"app/tests"
)

// Charts and comparisons below a reply (spec 045 US4): what each shows is kept, never a
// reading, and it is read again as the person who opens it.

// aSummary is what the runtime answers a comparison's reads with: 4 readings, 33 kW in all.
const aSummary = `{"data":{"from":"2026-01-01T00:00:00Z","to":"2026-01-02T00:00:00Z","unit":"kW","last_at":"2026-01-01T23:59:00Z","min":2.5,"max":12.75,
	"count":4,"sum":33,"held_ms":86400000,"held_sum":712800,"limit":{"above":{"count":2,"sum":24,"held_ms":36000000,"held_sum":432000},"below":{"count":2,"sum":9,"held_ms":50400000,"held_sum":280800},"crossed_up":3}}}`

type shownView struct {
	ID         string
	RunID      string `json:"run_id"`
	Kind       string
	Title      string
	Definition map[string]any
	Period     map[string]any
}

func viewsIn(t *testing.T, browser *tests.Browser, talk string) (views []shownView, unconfirmed []string) {
	t.Helper()
	res := browser.Send(http.MethodGet, acmeTalks+"/"+talk, nil, nil)
	answers(t, res, http.StatusOK)
	var shown struct {
		Data struct {
			Views []shownView
			Runs  []struct{ Unconfirmed []string }
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &shown); err != nil {
		t.Fatalf("%v: %s", err, res.Body)
	}

	return shown.Data.Views, shown.Data.Runs[len(shown.Data.Runs)-1].Unconfirmed
}

func periods(reading string, days ...string) []any {
	var series []any
	for i := 0; i+1 < len(days); i += 2 {
		series = append(series, map[string]any{"device_uuid": boardMeter, "parameter_uuid": reading, "from": days[i] + "T00:00:00Z", "to": days[i+1] + "T00:00:00Z"})
	}

	return series
}

func Test_assistant_shows_a_comparison(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	exec(t, client, `update public.organizations set assistant_readings_enabled = true where slug = 'acme-manufacturing'`)
	admin := signedInPerson(t, client, "admin@example.test")
	provider.runtime["/internal/measurements/summary"] = aSummary
	reading, talk := meterReading(t, provider), talkTo(t, admin)
	compare := func(with map[string]any) []called {
		with["title"] = "Power by day"
		return []called{{"compare", with}}
	}
	week := periods(reading, "2026-01-01", "2026-01-02", "2026-01-02", "2026-01-03")
	reply := ask(t, admin, talk, "Compare the meter's first two days, and count above 8 as running", nil)
	left := provider.writes(reply,
		said{calls: compare(map[string]any{"series": week}), in: 10, out: 5},
		said{calls: compare(map[string]any{"series": week, "limit": 8}), in: 10, out: 5},
		said{calls: compare(map[string]any{"series": week, "limit": 5}), in: 10, out: 5},
		said{text: "Both days average 8.25 kW. [guide:none]", in: 10, out: 5})
	if left.Status != "completed" {
		t.Fatalf("the reply is %+v", left)
	}
	given := provider.results(3)
	if len(given) != 3 || !strings.Contains(given[0], `"figures":`) || !strings.Contains(given[0], `"shown_below_your_answer":[{"kind":"panel"`) ||
		!strings.Contains(given[1], `"limit_chosen_by":"the person"`) || !strings.Contains(given[2], `"limit_chosen_by":"you: say so"`) {
		t.Fatalf("the comparisons answered %q", given)
	}
	views, unconfirmed := viewsIn(t, admin, talk)
	// The chart is the same in all three, so it is there once.
	if len(views) != 4 || len(unconfirmed) != 0 {
		t.Fatalf("%d views, unconfirmed %q: %+v", len(views), unconfirmed, views)
	}
	chart := views[0]
	if chart.Kind != "panel" || chart.RunID != reply.id || chart.Title != "Power by day" || chart.Definition["type"] != "timeseries" || chart.Period["previous"] != true ||
		chart.Period["from"] != "2026-01-02T00:00:00Z" || chart.Period["to"] != "2026-01-03T00:00:00Z" {
		t.Errorf("the chart is %+v", chart)
	}
	if source := chart.Definition["config"].(map[string]any)["sources"].([]any)[0].(map[string]any); source["device_name"] != "Board meter" || source["color"] != "#3987e5" {
		t.Errorf("its source is %+v", source)
	}
	for i, limit := range []any{nil, 8.0, 5.0} {
		table := views[i+1]
		series := table.Definition["series"].([]any)
		if table.Kind != "comparison" || table.Definition["limit"] != limit || table.Definition["limit_assumed"] != (limit == 5.0) || len(series) != 2 ||
			series[0].(map[string]any)["from"] != "2026-01-01T00:00:00Z" || table.Period["from"] != "2026-01-01T00:00:00Z" || table.Period["to"] != "2026-01-03T00:00:00Z" {
			t.Errorf("table %d is %+v", i, table)
		}
	}
	kept := value[string](t, client, `select string_agg(definition::text || period::text, ' ') from public.assistant_views`)
	for _, reading := range []string{"8.25", "12.75", "2.5"} {
		if strings.Contains(kept, reading) {
			t.Errorf("a reading is kept: %s", kept)
		}
	}
	if events := value[int](t, client, `select count(*)::int from public.assistant_events e join public.assistant_views v on v.id::text = e.payload->>'id' where e.type = 'view'`); events != 4 {
		t.Errorf("%d views were announced", events)
	}
	if label := value[string](t, client, `select payload->>'label' from public.assistant_events where type = 'tool' and payload->>'name' = 'compare' limit 1`); label != "Comparing periods" {
		t.Errorf("it is announced as %q", label)
	}
	if used := value[string](t, client, `select used->0->>'tool' || ' ' || (used->0->>'from') || ' ' || (used->0->>'to') from public.assistant_runs where id = ?::uuid`, reply.id); used != "compare 2026-01-01T00:00:00Z 2026-01-03T00:00:00Z" {
		t.Errorf("it says it used %q", used)
	}

	// Periods apart have a chart each.
	provider.writes(ask(t, admin, talk, "And the 5th against the 1st?", nil),
		said{calls: compare(map[string]any{"series": periods(reading, "2026-01-01", "2026-01-02", "2026-01-05", "2026-01-06")}), in: 10, out: 5}, said{text: "The same. [guide:none]", in: 10, out: 5})
	views, _ = viewsIn(t, admin, talk)
	if len(views) != 7 || views[4].Title != "Power by day, 1 Jan 2026" || views[5].Title != "Power by day, 5 Jan 2026" || views[6].Kind != "comparison" {
		t.Errorf("the second reply shows %+v", views[4:])
	}

	// One reading over one period has its figures too, with its chart.
	alone := provider.writes(ask(t, admin, talk, "What was the average on the 1st?", nil),
		said{calls: compare(map[string]any{"series": periods(reading, "2026-01-01", "2026-01-02")}), in: 10, out: 5}, said{text: "8.25 kW. [guide:none]", in: 10, out: 5})
	views, _ = viewsIn(t, admin, talk)
	answered := provider.results(1)
	if alone.Status != "completed" || strings.Contains(answered[len(answered)-1], "difference") || len(views) != 9 || views[7].Kind != "panel" || views[8].Kind != "comparison" {
		t.Errorf("one reading answered %q and shows %+v", answered[len(answered)-1], views[7:])
	}

	// Access lost after the reply: the title stays, and nothing of what it showed.
	exec(t, client, `update public.devices set organization_id = (select id from public.organizations where slug <> 'acme-manufacturing' order by id limit 1) where uuid = ?::uuid`, boardMeter)
	views, _ = viewsIn(t, admin, talk)
	if len(views) != 9 || views[0].Definition != nil || views[1].Definition != nil || views[0].Title == "" {
		t.Errorf("without the device the views are %+v", views)
	}

	answers(t, admin.Send(http.MethodDelete, acmeTalks+"/"+talk, nil, nil), http.StatusNoContent)
	if left := value[int](t, client, `select count(*)::int from public.assistant_views`); left != 0 {
		t.Errorf("%d views of a deleted conversation are left", left)
	}
}

func Test_assistant_shows_a_chart(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	admin := signedInPerson(t, client, "admin@example.test")
	reading, talk := meterReading(t, provider), talkTo(t, admin)
	panel := func(change map[string]any) called {
		with := map[string]any{"type": "timeseries", "title": "Power", "sources": []any{map[string]any{"device_uuid": boardMeter, "parameter_uuid": reading}}, "period": map[string]any{"preset": "24h"}}
		for name, value := range change {
			with[name] = value
		}

		return called{"show_panel", with}
	}
	done := said{text: "Here. [guide:none]", in: 10, out: 5}
	compared := called{"compare", map[string]any{"title": "Power", "series": periods(reading, "2026-01-01", "2026-01-02", "2026-01-02", "2026-01-03")}}
	provider.writes(ask(t, admin, talk, "Show the power", nil), said{calls: []called{panel(nil), compared}, in: 10, out: 5}, done)
	for _, answer := range provider.results(1) {
		if !strings.Contains(answer, `"code":"readings_off"`) {
			t.Errorf("while readings are off it answered %s", answer)
		}
	}
	if kept, _ := viewsIn(t, admin, talk); len(kept) != 0 || len(provider.read) != 0 {
		t.Errorf("while readings are off %+v is kept, and the runtime was asked for %q", kept, provider.read)
	}

	exec(t, client, `update public.organizations set assistant_readings_enabled = true where slug = 'acme-manufacturing'`)
	calls := []called{
		panel(map[string]any{"type": "text"}),
		panel(map[string]any{"type": "state_history"}),
		panel(map[string]any{"sources": []any{map[string]any{"device_uuid": harbourMtr, "parameter_uuid": reading}}}),
		panel(map[string]any{"period": map[string]any{"from": "2026-01-02T00:00:00Z", "to": "2026-01-01T00:00:00Z"}}),
		panel(map[string]any{"period": map[string]any{}}),
	}
	refused := len(calls)
	for _, preset := range []string{"1h", "6h", "24h", "24h", "7d", "30d"} {
		calls = append(calls, panel(map[string]any{"period": map[string]any{"preset": preset}}))
	}
	calls = append(calls, panel(map[string]any{"period": map[string]any{"from": "2026-01-01T00:00:00Z", "to": "2026-01-02T00:00:00Z"}}),
		panel(map[string]any{"period": map[string]any{"from": "2026-01-01T00:00:00Z", "to": "2026-01-03T00:00:00Z"}}))
	provider.writes(ask(t, admin, talk, "Show the power", nil), said{calls: calls, in: 10, out: 5}, done)
	given := provider.results(1)
	given = given[len(given)-len(calls):]
	for i, answer := range given {
		if (i < refused || i == len(given)-1) != strings.Contains(answer, `"code":"invalid_input"`) {
			t.Errorf("call %d answered %s", i, answer)
		}
	}
	if views, _ := viewsIn(t, admin, talk); len(views) != 6 || views[0].Period["preset"] != "1h" || views[5].Period["from"] != "2026-01-01T00:00:00Z" {
		t.Errorf("the reply shows %+v", views)
	}
	if used := value[bool](t, client, `select bool_and(used is null) from public.assistant_runs`); !used {
		t.Error("a chart counts as looked up for the provider")
	}
}

// What a dozen meters used is one chart that adds them up; other charts stay small.
func Test_assistant_shows_what_many_meters_used(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	exec(t, client, `update public.organizations set assistant_readings_enabled = true where slug = 'acme-manufacturing'`)
	admin := signedInPerson(t, client, "admin@example.test")
	meters, talk := moreMeters(t, client, 31), talkTo(t, admin)
	panel := func(kind, parameter string, count int, more map[string]any) called {
		var sources []any
		for _, meter := range meters[:count] {
			sources = append(sources, map[string]any{"device_uuid": meter, "parameter_uuid": parameter})
		}
		with := map[string]any{"type": kind, "title": "Meters", "sources": sources, "period": map[string]any{"preset": "7d"}}
		for name, value := range more {
			with[name] = value
		}

		return called{"show_panel", with}
	}
	calls := []called{
		panel("consumption", energyUsed, 12, nil),
		panel("consumption", energyUsed, 3, nil),
		panel("consumption", energyUsed, 3, map[string]any{"stacked": true}),
		panel("consumption", energyUsed, 31, nil),
		panel("timeseries", temperature, 9, nil),
		panel("timeseries", temperature, 2, map[string]any{"stacked": true}),
	}
	provider.writes(ask(t, admin, talk, "What did the meters use?", nil), said{calls: calls, in: 10, out: 5}, said{text: "Here. [guide:none]", in: 10, out: 5})
	given := provider.results(1)
	for i, answer := range given[len(given)-len(calls):] {
		if (i > 2) != strings.Contains(answer, `"code":"invalid_input"`) {
			t.Errorf("call %d answered %s", i, answer)
		}
	}
	stacked := value[string](t, client, `select string_agg(jsonb_array_length(definition->'config'->'sources') || ' ' || coalesce(definition->'config'->>'stacked', 'apart'), ', ' order by id) from public.assistant_views`)
	if stacked != "12 true, 3 apart, 3 true" {
		t.Errorf("the reply shows %s", stacked)
	}
}

// A figure nothing confirms is written again once, unseen, then named.
func Test_assistant_corrects_its_figures(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	exec(t, client, `update public.organizations set assistant_readings_enabled = true where slug = 'acme-manufacturing'`)
	provider.runtime["/internal/measurements/summary"] = aSummary
	admin := signedInPerson(t, client, "admin@example.test")
	compared := said{calls: []called{{"compare", map[string]any{"title": "Power", "series": periods(meterReading(t, provider), "2026-01-01", "2026-01-02", "2026-01-02", "2026-01-03")}}}, in: 10, out: 5}
	wrong, right := said{text: "It averages 9.9 kW. [guide:none]", in: 10, out: 5}, said{text: "It averages 8.25 kW. [guide:none]", in: 10, out: 5}
	streamed := func(run string) string {
		return value[string](t, client, `select coalesce(string_agg(payload->>'delta', '' order by id), '') from public.assistant_events where run_id = ?::uuid and type = 'text_delta'`, run)
	}

	talk := talkTo(t, admin)
	reply := ask(t, admin, talk, "Compare the two days", nil)
	left := provider.writes(reply, compared, wrong, right)
	if _, unconfirmed := viewsIn(t, admin, talk); left.Answer != "It averages 8.25 kW." || len(unconfirmed) != 0 {
		t.Errorf("the corrected reply is %+v, unconfirmed %q", left, unconfirmed)
	}
	if !strings.Contains(provider.raw[2], "no tool returned these figures: 9.9 kW") {
		t.Errorf("it was asked again with %s", provider.raw[2])
	}
	if text := streamed(reply.id); text != "It averages 9.9 kW." {
		t.Errorf("the person was streamed %q", text)
	}
	if labels := value[string](t, client, `select string_agg(payload->>'label', ', ' order by id) from public.assistant_events where run_id = ?::uuid and type = 'tool'`, reply.id); labels != "Comparing periods, Checking the figures" {
		t.Errorf("it said it was %q", labels)
	}
	// What is remembered is the answer that was kept.
	provider.writes(ask(t, admin, talk, "Thanks", nil), said{text: "You are welcome. [guide:none]", in: 10, out: 5})
	if strings.Contains(provider.raw[0], "9.9 kW") || !strings.Contains(provider.raw[0], "8.25 kW") {
		t.Errorf("the next reply is told %s", provider.raw[0])
	}

	talk = talkTo(t, admin)
	left = provider.writes(ask(t, admin, talk, "Compare the two days", nil), compared, wrong, said{text: "It averages 9.8 kW. [guide:none]", in: 10, out: 5})
	if _, unconfirmed := viewsIn(t, admin, talk); left.Status != "completed" || left.Answer != "It averages 9.8 kW." || strings.Join(unconfirmed, "|") != "9.8 kW" {
		t.Errorf("still wrong, the reply is %+v, unconfirmed %q", left, unconfirmed)
	}

	// The second try failed: the first answer stays, with its figure named.
	talk = talkTo(t, admin)
	left = provider.writes(ask(t, admin, talk, "Compare the two days", nil), compared, wrong, said{in: 10, out: 5})
	if _, unconfirmed := viewsIn(t, admin, talk); left.Status != "completed" || left.Answer != "It averages 9.9 kW." || strings.Join(unconfirmed, "|") != "9.9 kW" {
		t.Errorf("without a second answer the reply is %+v, unconfirmed %q", left, unconfirmed)
	}
}
