package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// The states of a board of machines (spec 051, ADR-077): one request to the runtime for all of
// them, and what counts as running said by the one who asks. This build alone answers this
// operation, so these tests stand on their own.

const modeReading = "00000000-0000-4000-8000-0000000c0006"

type stateAsk struct {
	From, To      string
	RetentionDays int `json:"retention_days"`
	Series        []struct {
		Device    string `json:"device_uuid"`
		Parameter string `json:"parameter_uuid"`
	}
}

// boarding is a runtime that answers each reading with the run kept for it.
type boarding struct {
	*comparing
	runs   map[string]map[string]any
	status int
	asks   []stateAsk
	broken bool
}

func newBoarding(t *testing.T) *boarding {
	t.Helper()
	b := &boarding{runs: map[string]map[string]any{}, status: http.StatusOK}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ask stateAsk
		_ = json.NewDecoder(r.Body).Decode(&ask)
		b.asks = append(b.asks, ask)
		series := []any{}
		for _, one := range ask.Series {
			run := map[string]any{"presence": "online", "durations": []any{}, "timeline": []any{}, "sampled": false, "known": false, "value": nil, "since": nil, "since_exact": false, "last_at": nil}
			for key, value := range b.runs[one.Device+one.Parameter] {
				run[key] = value
			}
			series = append(series, run)
		}
		if b.broken {
			series = nil
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(b.status)
		if r.URL.Path != "/internal/measurements/states" {
			t.Errorf("the runtime was asked %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"from": ask.From, "to": b.at(1), "live": true, "series": series}})
	}))
	t.Cleanup(server.Close)
	b.comparing = newComparing(t, map[string]string{"DEVICE_RUNTIME_URL": server.URL})
	exec(t, b.client, `update public.devices d set applied_configuration_uuid = (select c.uuid from public.device_configurations c where c.device_id = d.id order by c.id desc limit 1)
		where d.uuid in (?::uuid, ?::uuid, ?::uuid)`, pumpOne, pumpTwo, meterTri)
	exec(t, b.client, `update public.device_configurations c set definition = jsonb_build_object('profile_canonical_json', jsonb_set((c.definition->>'profile_canonical_json')::jsonb, '{parameters}',
		((c.definition->>'profile_canonical_json')::jsonb->'parameters') || ?::jsonb)::text)::json from public.devices d where d.id = c.device_id and d.uuid in (?::uuid, ?::uuid)
		and c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid)`,
		`[{"uuid":"`+modeReading+`","key":"mode","label":"Mode","data_type":"enum","display":{"states":[{"value":"wash","label":"Washing","tone":"good"},{"value":"idle","label":"Waiting","tone":"warning"}]}}]`, pumpOne, pumpTwo)

	return b
}

func (b *boarding) ask(body map[string]any, status int, holds ...string) map[string]any {
	b.t.Helper()
	b.asks = nil
	res := b.browser.Send(http.MethodPost, strings.TrimSuffix(b.path(), "comparison")+"states", body, nil)
	answers(b.t, res, status, holds...)
	var decoded struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Body), &decoded); err != nil {
		b.t.Fatal(err)
	}

	return decoded.Data
}

func on(device, parameter string, running ...any) map[string]any {
	one := map[string]any{"device_uuid": device, "parameter_uuid": parameter}
	if running != nil {
		one["running"] = running
	}

	return one
}

// ran is a run of an hour on, half an hour off and half an hour without data.
func (b *boarding) ran(now, before any) map[string]any {
	return map[string]any{"known": true, "value": now, "since": b.at(2), "since_exact": true, "last_at": b.at(1),
		"durations": []any{map[string]any{"known": true, "value": now, "duration_ms": 3600_000}, map[string]any{"known": true, "value": before, "duration_ms": 1200_000}, map[string]any{"known": false, "value": nil, "duration_ms": 600_000}},
		"timeline":  []any{map[string]any{"from": b.at(3), "to": b.at(2), "known": false, "value": nil}, map[string]any{"from": b.at(2), "to": b.at(1), "known": true, "value": now}}}
}

func summaryOf(t *testing.T, answer map[string]any) string {
	t.Helper()
	said := []string{fmt.Sprintf("%v of %v, %v silent", answer["running"], answer["reporting"], answer["not_reporting"])}
	for _, each := range list(t, answer["series"]) {
		one := object(t, each)
		said = append(said, fmt.Sprintf("%v %v %v%%", one["state"], one["value"], one["running_percent"]))
	}

	return strings.Join(said, "; ")
}

func Test_measurements_states(t *testing.T) {
	b := newBoarding(t)
	b.runs[pumpOne+runningReading], b.runs[pumpTwo+runningReading] = b.ran(true, false), b.ran(false, true)
	period := func(series ...any) map[string]any {
		return map[string]any{"series": series, "from": b.at(26), "to": b.at(-1)}
	}
	// Time without data is left out of the share; a silent machine is left out of the count.
	answer := b.ask(period(on(pumpOne, runningReading), on(pumpTwo, runningReading), on(meterTri, runningReading)), http.StatusOK,
		`"name":"Pump 01"`, `"label":"On"`, `"unknown_ms":600000`, `"until"`)
	if got := summaryOf(t, answer); got != "1 of 2, 1 silent; running true 75%; stopped false 25%; unknown <nil> <nil>%" {
		t.Errorf("the board says %s", got)
	}
	if len(b.asks) != 1 || len(b.asks[0].Series) != 3 || b.asks[0].RetentionDays == 0 {
		t.Errorf("the runtime was asked %+v", b.asks)
	}
	timeline := list(t, object(t, list(t, answer["series"])[0])["timeline"])
	if first, second := object(t, timeline[0]), object(t, timeline[1]); first["state"] != "unknown" || first["value"] != nil || second["state"] != "running" {
		t.Errorf("the strip is %v", timeline)
	}

	// Some sensors are on while the machine is off.
	if got := summaryOf(t, b.ask(period(on(pumpOne, runningReading, false), on(pumpTwo, runningReading, false)), http.StatusOK)); got != "1 of 2, 0 silent; stopped true 25%; running false 75%" {
		t.Errorf("the other way round it says %s", got)
	}

	// The profile's good states are running until the asker says otherwise; a state nobody
	// named is not running.
	b.runs[pumpOne+modeReading], b.runs[pumpTwo+modeReading] = b.ran("wash", "rinse"), b.ran("rinse", "wash")
	if got := summaryOf(t, b.ask(period(on(pumpOne, modeReading), on(pumpTwo, modeReading, "wash", "rinse")), http.StatusOK)); got != "2 of 2, 0 silent; running wash 75%; running rinse 100%" {
		t.Errorf("the modes are %s", got)
	}

	// A reading that is gone, or is no state, stays on the board and the others are read.
	answer = b.ask(period(on("00000000-0000-4000-8000-00000000dead", runningReading), on(pumpOne, powerReading), on(pumpOne, runningReading)), http.StatusOK, `"available":false`)
	if got := summaryOf(t, answer); got != "1 of 1, 2 silent; unknown <nil> <nil>%; unknown <nil> <nil>%; running true 75%" || len(b.asks[0].Series) != 1 {
		t.Errorf("without two it says %s", got)
	}
	b.ask(period(on(pumpOne, powerReading)), http.StatusOK, `"running":0`)
	if len(b.asks) != 0 {
		t.Error("the runtime was asked for nothing")
	}
}

func Test_measurements_states_of_calendar_periods(t *testing.T) {
	b := newBoarding(t)
	exec(t, b.client, `update public.organizations set timezone = 'Asia/Colombo' where slug = 'acme-manufacturing'`)
	exec(t, b.client, `update public.entities set timezone = null`)
	zone, err := time.LoadLocation("Asia/Colombo")
	if err != nil {
		t.Fatal(err)
	}
	now := b.client.Now().In(zone)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	for period, want := range map[string][2]time.Time{
		"today": {midnight, midnight.AddDate(0, 0, 1)}, "7d": {midnight.AddDate(0, 0, -6), midnight.AddDate(0, 0, 1)},
		"month": {time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, zone), time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, zone)},
	} {
		answer := b.ask(map[string]any{"series": []any{on(pumpOne, runningReading)}, "period": period}, http.StatusOK, `"timezone":"Asia`)
		for i, key := range []string{"from", "to"} {
			if got, err := time.Parse(time.RFC3339, fmt.Sprint(answer[key])); err != nil || !got.Equal(want[i]) {
				t.Errorf("%s %s is %v, not %v", period, key, answer[key], want[i])
			}
		}
	}
}

func Test_measurements_states_refusals(t *testing.T) {
	b := newBoarding(t)
	good := func() map[string]any {
		return map[string]any{"series": []any{on(pumpOne, runningReading)}, "from": b.at(2), "to": b.at(1)}
	}
	for field, change := range map[string]func(map[string]any){
		"series": func(body map[string]any) { body["series"] = []any{} },
		"from":   func(body map[string]any) { delete(body, "from") },
		"to":     func(body map[string]any) { body["to"] = b.at(3) },
		"period": func(body map[string]any) { body["period"] = "12mo" },
		"series.0.running": func(body map[string]any) {
			body["series"] = []any{map[string]any{"device_uuid": pumpOne, "parameter_uuid": runningReading, "running": "yes"}}
		},
	} {
		body := good()
		change(body)
		b.ask(body, http.StatusUnprocessableEntity, `"`+field+`"`)
	}
	many := good()
	for range 30 {
		many["series"] = append(many["series"].([]any), on(pumpOne, runningReading))
	}
	b.ask(many, http.StatusUnprocessableEntity, `"series"`)

	b.broken = true
	b.ask(good(), http.StatusServiceUnavailable)
	b.broken, b.status = false, http.StatusInternalServerError
	b.ask(good(), http.StatusServiceUnavailable)

	b.status = http.StatusGatewayTimeout
	b.ask(good(), http.StatusGatewayTimeout)
	b.status = http.StatusOK

	path := strings.TrimSuffix(b.path(), "comparison") + "states"
	stranger := tests.NewBrowser(t, b.client.Client)
	answers(t, stranger.Send(http.MethodPost, path, good(), nil), 419)
	stranger.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	answers(t, stranger.Send(http.MethodPost, path, good(), nil), http.StatusUnauthorized)
	answers(t, signedInPerson(t, b.client, "nobody@example.test").Send(http.MethodPost, path, good(), nil), http.StatusForbidden)
}
