package feature_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// Comparing readings (spec 045 US4, contracts/runtime-summary.md): the figures, their
// differences and the notes, worked out by hand from what the runtime answers.

const (
	pumpOne  = "c354d3d8-bf57-42ce-a07a-1e09a3021d95"
	pumpTwo  = "7c4510b7-a831-4a44-9d76-09ade2f4b448"
	meterTri = "45038a8a-673a-4aea-abf5-bcf9f14d67dd"

	powerReading    = "00000000-0000-4000-8000-0000000c0001"
	pressureReading = "00000000-0000-4000-8000-0000000c0002"
	energyReading   = "00000000-0000-4000-8000-0000000c0003"
	runningReading  = "00000000-0000-4000-8000-0000000c0004"
	noteReading     = "00000000-0000-4000-8000-0000000c0005"
)

// comparing is a stand-in for the runtime that answers by path and query.
type comparing struct {
	t       *testing.T
	client  *laraveltest.Client
	browser *tests.Browser
	mu      sync.Mutex
	asked   []url.Values
	answer  func(path string, q url.Values) (int, any)
	// now and most are how many requests are, and were, under way at one moment.
	now, most atomic.Int64
}

// serve starts the stand-in, and gives the variables of an application that asks it.
func (c *comparing) serve(env map[string]string) map[string]string {
	c.t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		under := c.now.Add(1)
		defer c.now.Add(-1)
		c.mu.Lock()
		c.most.Store(max(c.most.Load(), under))
		q := r.URL.Query()
		q.Set("path", strings.TrimPrefix(r.URL.Path, "/internal/measurements/"))
		c.asked = append(c.asked, q)
		status, body := c.answer(q.Get("path"), q)
		c.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	c.t.Cleanup(server.Close)
	variables := map[string]string{"DEVICE_RUNTIME_URL": server.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken}
	for name, value := range env {
		variables[name] = value
	}

	return variables
}

func newComparing(t *testing.T, env map[string]string) *comparing {
	t.Helper()
	c := &comparing{t: t}
	c.client = tests.NewWithEnv(t, c.serve(env))
	parameters := `[{"uuid":"` + powerReading + `","key":"power","label":"Active power","data_type":"number","unit":"kW"},
		{"uuid":"` + pressureReading + `","key":"pressure","label":"Pressure","data_type":"number","unit":"bar"},
		{"uuid":"` + energyReading + `","key":"energy","label":"Energy","data_type":"number","unit":"kWh","kind":"counter","counter":{"rollover_at":1000}},
		{"uuid":"` + runningReading + `","key":"running","label":"Running","data_type":"boolean","display":{"states":[{"value":true,"label":"On"},{"value":false,"label":"Off"}]}},
		{"uuid":"` + noteReading + `","key":"note","label":"Note","data_type":"string"}]`
	exec(t, c.client, `insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
		select gen_random_uuid(), d.id, (select min(id) from public.device_profile_artifacts),
			(select coalesce(max(revision), 0) + 1 from public.device_configurations where device_id = d.id), repeat('c', 64),
			jsonb_build_object('profile_canonical_json', jsonb_build_object('parameters', ?::jsonb)::text), now()
		from public.devices d where d.uuid in (?::uuid, ?::uuid, ?::uuid)`, parameters, pumpOne, pumpTwo, meterTri)
	c.browser = signedInPerson(t, c.client, "admin@example.test")

	return c
}

func (c *comparing) path() string {
	return "/api/v1/organizations/" + value[string](c.t, c.client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`) + "/measurements/comparison"
}

func (c *comparing) at(hoursAgo float64) string {
	return c.client.Now().UTC().Truncate(time.Hour).Add(-time.Duration(hoursAgo * float64(time.Hour))).Format(time.RFC3339)
}

// one is a series over a day that ended two hours ago.
func (c *comparing) one(device, reading string) map[string]any {
	return map[string]any{"device_uuid": device, "parameter_uuid": reading, "from": c.at(26), "to": c.at(2)}
}

func (c *comparing) compare(body map[string]any, status int, holds ...string) map[string]any {
	c.t.Helper()
	c.asked = nil
	res := c.browser.Send(http.MethodPost, c.path(), body, nil)
	answers(c.t, res, status, holds...)
	var decoded struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Body), &decoded); err != nil {
		c.t.Fatal(err)
	}

	return decoded.Data
}

func (c *comparing) figures(answer map[string]any, want map[string]string) {
	c.t.Helper()
	got := map[string]string{}
	for _, each := range list(c.t, answer["figures"]) {
		figure := object(c.t, each)
		parts := []string{fmt.Sprint(figure["values"])}
		for _, key := range []string{"texts", "difference", "difference_text", "difference_percent", "label"} {
			if value, has := figure[key]; has {
				parts = append(parts, fmt.Sprint(value))
			}
		}
		got[fmt.Sprint(figure["key"])] = strings.Join(parts, " | ")
	}
	if !reflect.DeepEqual(got, want) {
		c.t.Errorf("figures are\n%q\nnot\n%q", got, want)
	}
}

func noteCodes(t *testing.T, answer map[string]any) []string {
	t.Helper()
	codes := []string{}
	for _, each := range list(t, answer["notes"]) {
		note := object(t, each)
		codes = append(codes, fmt.Sprintf("%v:%v", note["code"], note["series"]))
	}

	return codes
}

// summarized is a runtime summary of a day of minute readings: `held` is the share of the
// period its readings speak for.
func summarized(q url.Values, unit string, count int, sum, low, high, held, heldAverage float64) map[string]any {
	from, _ := time.Parse(time.RFC3339, q.Get("from"))
	to, _ := time.Parse(time.RFC3339, q.Get("to"))
	ms := math.Round(float64(to.Sub(from).Milliseconds()) * held)

	return map[string]any{"from": q.Get("from"), "to": q.Get("to"), "unit": unit, "data_type": "number", "count": count,
		"first_at": q.Get("from"), "last_at": to.Add(-time.Minute).Format(time.RFC3339), "sum": sum, "min": low, "max": high,
		"held_ms": ms, "held_sum": heldAverage * ms / 1000, "limit": nil}
}

func nothingRead(q url.Values) map[string]any {
	return map[string]any{"from": q.Get("from"), "to": q.Get("to"), "unit": nil, "data_type": nil, "count": 0, "first_at": nil, "last_at": nil,
		"sum": nil, "min": nil, "max": nil, "held_ms": nil, "held_sum": nil, "limit": nil}
}

func side(count int, sum float64, heldMS int64) map[string]any {
	return map[string]any{"count": count, "sum": sum, "held_ms": heldMS, "held_sum": 0}
}

func Test_comparison_of_numbers(t *testing.T) {
	c := newComparing(t, nil)
	c.answer = func(_ string, q url.Values) (int, any) {
		one := summarized(q, "kW", 1000, 14200, 0.2, 31.4, 1, 14.2)
		above, below := side(600, 12000, 14*3600_000), side(400, 2200, 10*3600_000)
		if q.Get("device_uuid") == pumpTwo {
			one = summarized(q, "kW", 1000, 11360, 0, 28, 0.5, 9)
			above, below = side(500, 9000, 8*3600_000+20*60_000), side(500, 2360, 4*3600_000)
		}
		if q.Get("limit") == "8" {
			one["limit"] = map[string]any{"value": 8, "above": above, "below": below, "crossed_up": 42, "crossed_down": 41}
		}

		return http.StatusOK, map[string]any{"data": one}
	}
	answer := c.compare(map[string]any{"series": []any{c.one(pumpOne, powerReading), c.one(pumpTwo, powerReading)}, "limit": 8}, http.StatusOK,
		`"kind":"number"`, `"unit":"kW"`, `"name":"Pump 01"`, `"name":"Active power"`, `"covered_percent":50`)
	c.figures(answer, map[string]string{
		"average":           "[14.2 11.36] | -2.84 | -20",
		"average_over_time": "[14.2 9] | -5.2 | -36.6",
		"lowest":            "[0.2 0] | -0.2 | -100",
		"highest":           "[31.4 28] | -3.4 | -10.8",
		"time_above":        "[50400 30000] | [14 h 8 h 20 min] | -20400 | -5 h 40 min | -40.5",
		"time_below":        "[36000 14400] | [10 h 4 h] | -21600 | -6 h | -60",
		"average_above":     "[20 18] | -2 | -10",
		"average_below":     "[5.5 4.72] | -0.78 | -14.2",
		"times_above":       "[42 42] | 0 | 0",
	})
	// Pump 02 covers half its period, and reports faster while it runs.
	if codes := noteCodes(t, answer); !slices.Equal(codes, []string{"low_coverage:1", "averages_differ:1"}) {
		t.Errorf("notes %v", codes)
	}
	if len(c.asked) != 2 || c.asked[0].Get("retention_days") == "" {
		t.Errorf("the runtime was asked %v", c.asked)
	}

	// Without a limit, only what holds without one; three series have no difference.
	answer = c.compare(map[string]any{"series": []any{c.one(pumpOne, powerReading), c.one(pumpTwo, powerReading), c.one(meterTri, powerReading)}}, http.StatusOK, `"limit":null`)
	c.figures(answer, map[string]string{"average": "[14.2 11.36 14.2]", "average_over_time": "[14.2 9 14.2]", "lowest": "[0.2 0 0.2]", "highest": "[31.4 28 31.4]"})
}

func Test_comparison_of_two_periods_and_missing_values(t *testing.T) {
	c := newComparing(t, nil)
	yesterday, before := c.one(pumpOne, powerReading), c.one(pumpOne, powerReading)
	before["from"], before["to"] = c.at(50), c.at(26)
	c.answer = func(_ string, q url.Values) (int, any) {
		if strings.HasPrefix(q.Get("from"), c.at(50)[:13]) {
			return http.StatusOK, map[string]any{"data": summarized(q, "kW", 10, 0, 0, 0, 1, 0)}
		}

		return http.StatusOK, map[string]any{"data": summarized(q, "kW", 10, 30, 1, 5, 1, 3)}
	}
	// A first value of zero has a difference and no percentage.
	c.figures(c.compare(map[string]any{"series": []any{before, yesterday}}, http.StatusOK), map[string]string{
		"average": "[0 3] | 3 | <nil>", "average_over_time": "[0 3] | 3 | <nil>", "lowest": "[0 1] | 1 | <nil>", "highest": "[0 5] | 5 | <nil>"})

	c.answer = func(_ string, q url.Values) (int, any) {
		if q.Get("device_uuid") == pumpTwo {
			return http.StatusOK, map[string]any{"data": nothingRead(q)}
		}

		return http.StatusOK, map[string]any{"data": summarized(q, "kW", 10, 30, 1, 5, 1, 3)}
	}
	answer := c.compare(map[string]any{"series": []any{c.one(pumpOne, powerReading), c.one(pumpTwo, powerReading)}, "limit": 2}, http.StatusOK,
		`"last_reading_at":null`, "Pump 02's Active power has no readings in its period.")
	if got := object(t, list(t, answer["figures"])[0]); fmt.Sprint(got["values"], got["difference"], got["difference_percent"]) != "[3 <nil>] <nil> <nil>" {
		t.Errorf("a missing value gave %v", got)
	}

	// Readings from before what is kept: the runtime says where it started.
	c.answer = func(_ string, q url.Values) (int, any) {
		one := summarized(q, "kW", 10, 30, 1, 5, 0.5, 3)
		if q.Get("device_uuid") == pumpTwo {
			one["from"] = c.at(14)
		}

		return http.StatusOK, map[string]any{"data": one}
	}
	answer = c.compare(map[string]any{"series": []any{c.one(pumpOne, powerReading), c.one(pumpTwo, powerReading)}}, http.StatusOK)
	if codes := noteCodes(t, answer); !slices.Equal(codes, []string{"low_coverage:0", "range_shortened:1"}) {
		t.Errorf("notes %v", codes)
	}
}

func Test_comparison_of_counters(t *testing.T) {
	c := newComparing(t, nil)
	exec(t, c.client, `update public.entities set timezone = 'America/Toronto' where id = 1`)
	exec(t, c.client, `update public.entities set timezone = 'Europe/London' where id = 2`)
	c.answer = func(path string, q url.Values) (int, any) {
		if path == "summary" {
			return http.StatusOK, map[string]any{"data": summarized(q, "kWh", 100, 1, 1, 1, 1, 1)}
		}
		point := func(day string, increase float64, partial bool) map[string]any {
			return map[string]any{"at": day, "increase": increase, "samples": 10, "resets": 0, "partial": partial}
		}
		points := []any{point("2026-12-01T00:00:00-05:00", 4, true), point("2026-12-02T00:00:00-05:00", 10, false), point("2026-12-03T00:00:00-05:00", 20, false)}
		if q.Get("device_uuid") == meterTri {
			points = []any{point("2026-12-01T00:00:00Z", 12, false), point("2026-12-02T00:00:00Z", 24, false)}
		}

		return http.StatusOK, map[string]any{"data": map[string]any{"from": q.Get("from"), "to": q.Get("to"), "bucket": q.Get("bucket"), "timezone": q.Get("timezone"), "unit": "kWh", "points": points}}
	}
	answer := c.compare(map[string]any{"series": []any{c.one(pumpOne, energyReading), c.one(meterTri, energyReading)}}, http.StatusOK,
		`"kind":"counter"`, `"bucket":"1d"`, `"timezone":"America/Toronto"`, `"timezone":"Europe/London"`, `"at":"2026-12-02T00:00:00-05:00"`, "own midnight")
	// The part of a first day counts in the total and in nothing else.
	c.figures(answer, map[string]string{"total": "[34 36] | 2 | 5.9", "average_per_bucket": "[15 18] | 3 | 20", "highest_bucket": "[20 24] | 4 | 20", "lowest_bucket": "[10 12] | 2 | 20"})
	if codes := noteCodes(t, answer); !slices.Equal(codes, []string{"time_zones_differ:<nil>", "partial_bucket:0"}) {
		t.Errorf("notes %v", codes)
	}
	zones := map[string]string{}
	for _, q := range c.asked {
		if q.Get("path") == "increase" {
			zones[q.Get("device_uuid")] = q.Get("timezone") + " " + q.Get("rollover_at")
		}
	}
	if !reflect.DeepEqual(zones, map[string]string{pumpOne: "America/Toronto 1000", meterTri: "Europe/London 1000"}) {
		t.Errorf("each device's days were cut in %v", zones)
	}
}

func Test_comparison_of_states(t *testing.T) {
	c := newComparing(t, nil)
	sampled := false
	c.answer = func(_ string, q url.Values) (int, any) {
		span := func(value any, known bool, hours float64) map[string]any {
			return map[string]any{"value": value, "known": known, "data_type": "boolean", "duration_ms": hours * 3600_000, "percentage": 1}
		}
		durations := []any{span(true, true, 18), span(false, true, 6)}
		timeline := []any{span(true, true, 0), span(false, true, 0), span(nil, false, 0), span(false, true, 0), span(true, true, 0)}
		if q.Get("device_uuid") == pumpTwo {
			durations = []any{span(true, true, 12), span(nil, false, 12)}
			timeline = []any{span(true, true, 0), span(nil, false, 0)}
		}

		return http.StatusOK, map[string]any{"data": map[string]any{"from": q.Get("from"), "to": q.Get("to"), "durations": durations, "timeline": timeline, "sampled": sampled}}
	}
	body := map[string]any{"series": []any{c.one(pumpOne, runningReading), c.one(pumpTwo, runningReading)}}
	answer := c.compare(body, http.StatusOK, `"kind":"state"`, `"unit":null`)
	c.figures(answer, map[string]string{
		"time_in:true":  "[64800 43200] | [18 h 12 h] | -21600 | -6 h | -33.3 | On",
		"time_in:false": "[21600 0] | [6 h 0 s] | -21600 | -6 h | -100 | Off",
		"changes":       "[2 0] | -2 | -100",
	})
	if codes := noteCodes(t, answer); !slices.Equal(codes, []string{"low_coverage:1"}) {
		t.Errorf("notes %v", codes)
	}
	sampled = true
	if codes := noteCodes(t, c.compare(body, http.StatusOK)); !slices.Equal(codes, []string{"changes_not_counted:0", "low_coverage:1", "changes_not_counted:1"}) {
		t.Errorf("notes %v", codes)
	}
}

func Test_comparison_refusals(t *testing.T) {
	c := newComparing(t, nil)
	c.answer = func(_ string, q url.Values) (int, any) {
		unit := map[string]string{powerReading: "kW", pressureReading: "bar"}[q.Get("parameter_uuid")]

		return http.StatusOK, map[string]any{"data": summarized(q, unit, 10, 30, 1, 5, 1, 3)}
	}
	one, two := c.one(pumpOne, powerReading), c.one(pumpTwo, powerReading)
	earlier := c.one(pumpTwo, powerReading)
	earlier["from"], earlier["to"] = c.at(50), c.at(26)
	backwards := c.one(pumpTwo, powerReading)
	backwards["from"], backwards["to"] = backwards["to"], backwards["from"]
	elsewhere := value[string](t, c.client, `select d.uuid::text from public.devices d join public.organizations o on o.id = d.organization_id where o.slug <> 'acme-manufacturing' order by d.id limit 1`)
	refused := func(status int, holds string, asks int, body map[string]any) {
		t.Helper()
		c.compare(body, status, holds)
		if len(c.asked) != asks {
			t.Errorf("%s: the runtime was asked %d times, not %d", holds, len(c.asked), asks)
		}
	}
	series := func(all ...any) map[string]any { return map[string]any{"series": all} }
	refused(422, "series", 0, series())
	refused(422, "series", 0, series(one, two, c.one(meterTri, powerReading), c.one(pumpOne, pressureReading), c.one(pumpTwo, pressureReading)))
	refused(422, "already in the comparison", 0, series(one, one))
	refused(422, "over one period, or one reading over several", 0, series(one, earlier))
	refused(422, "must end after it starts", 0, series(one, backwards))
	refused(422, "Choose a number, a counter or a state from Pump 02", 0, series(one, c.one(pumpTwo, noteReading)))
	refused(422, "Pump 01's Active power is a number, Pump 02's Energy is a counter", 0, series(one, c.one(pumpTwo, energyReading)))
	refused(422, "Pump 01's Active power is in kW, Pump 02's Pressure is in bar", 2, series(one, c.one(pumpTwo, pressureReading)))
	refused(422, "A limit applies to readings that are numbers", 0, map[string]any{"series": []any{c.one(pumpOne, energyReading), c.one(pumpTwo, energyReading)}, "limit": 3})
	refused(422, "A bucket applies to counters", 0, map[string]any{"series": []any{one, two}, "bucket": "1d"})
	// Another organization's device answers as one that does not exist.
	refused(404, "No query results", 0, series(one, c.one(elsewhere, powerReading)))
	refused(404, "No query results", 0, series(one, c.one("00000000-0000-4000-8000-00000000dead", powerReading)))

	c.answer = func(string, url.Values) (int, any) {
		return http.StatusUnprocessableEntity, map[string]any{"message": "The reading's unit changed in this range. Choose a range on one side of the change."}
	}
	refused(422, "unit changed", 2, series(one, two))
	// An answer without its figures fails this request, not the application.
	c.answer = func(_ string, q url.Values) (int, any) {
		one := nothingRead(q)
		one["count"] = 3

		return http.StatusOK, map[string]any{"data": one}
	}
	refused(503, "could not complete", 2, series(one, two))
	c.answer = func(string, url.Values) (int, any) {
		return http.StatusGatewayTimeout, map[string]any{"message": "This range has too many readings to load in time. Choose a shorter range."}
	}
	refused(504, "Choose a shorter range", 2, series(one, two))
}

// Comparing has thirty requests a minute of its own, so charts leave the assistant's
// message limit alone.
func Test_comparison_has_its_own_limit(t *testing.T) {
	c := newComparing(t, nil)
	for range 30 {
		answers(t, c.browser.Send(http.MethodPost, c.path(), map[string]any{}, nil), http.StatusUnprocessableEntity)
	}
	answers(t, c.browser.Send(http.MethodPost, c.path(), map[string]any{}, nil), http.StatusTooManyRequests)
	other := strings.TrimSuffix(c.path(), "measurements/comparison") + "assistant/conversations"
	if res := c.browser.Send(http.MethodPost, other, map[string]any{}, nil); res.Status == http.StatusTooManyRequests {
		t.Error("comparing used up the person's other limit")
	}
}

// A moved device's readings from before each move are part of its series.
func Test_comparison_joins_a_moved_device(t *testing.T) {
	c := newComparing(t, nil)
	exec(t, c.client, recordedSQL(t, "apps.telemetry-moves-setup"))
	exec(t, c.client, recordedSQL(t, "measurements.setup"))
	const relay28, relay29, relay30 = "00000000-0000-4000-8000-0000000ab6d8", "00000000-0000-4000-8000-0000000ab6d9", "00000000-0000-4000-8000-0000000ab6da"
	const flow, flow29, flow28 = "00000000-0000-4000-8000-0000000ab6f8", "00000000-0000-4000-8000-0000000c0029", "00000000-0000-4000-8000-0000000c0028"
	exec(t, c.client, `update public.device_profile_copies set parameter_map = (parameter_map::jsonb || jsonb_build_object(?::text, ?::text, ?::text, ?::text))::json`, flow29, flow, flow28, flow29)
	c.answer = func(_ string, q url.Values) (int, any) {
		sums := map[string][3]float64{relay28 + flow28: {10, 2, 9}, relay29 + flow29: {20, 1, 5}, relay30 + flow: {30, 3, 12}}[q.Get("device_uuid")+q.Get("parameter_uuid")]
		one := summarized(q, "", 10, sums[0], sums[1], sums[2], 0.1, 2)
		one["unit"] = nil
		one["limit"] = map[string]any{"value": 4, "above": side(4, sums[0]/2, 60_000), "below": side(6, sums[0]/2, 120_000), "crossed_up": 1, "crossed_down": 1}

		return http.StatusOK, map[string]any{"data": one}
	}
	period := func(from, to string) map[string]any {
		return map[string]any{"device_uuid": relay30, "parameter_uuid": flow, "from": from, "to": to}
	}
	harbour := value[string](t, c.client, `select uuid::text from public.organizations where slug = 'harbour-shop'`)
	c.asked = nil
	res := c.browser.Send(http.MethodPost, "/api/v1/organizations/"+harbour+"/measurements/comparison", map[string]any{"limit": 4,
		"series": []any{period("2026-01-01T00:00:00Z", "2026-01-20T00:00:00Z"), period("2026-02-01T00:00:00Z", "2026-02-10T00:00:00Z")}}, nil)
	answers(t, res, http.StatusOK)
	var decoded struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Body), &decoded); err != nil {
		t.Fatal(err)
	}
	first := map[string]any{}
	for _, each := range list(t, decoded.Data["figures"]) {
		figure := object(t, each)
		first[fmt.Sprint(figure["key"])] = list(t, figure["values"])[0]
	}
	for key, want := range map[string]float64{"average": 2, "lowest": 1, "highest": 12, "time_above": 180, "time_below": 360, "average_above": 2.5, "times_above": 3} {
		if first[key] != want {
			t.Errorf("%s = %v, not %v", key, first[key], want)
		}
	}
	if len(c.asked) != 4 {
		t.Errorf("the runtime was asked %d times", len(c.asked))
	}
}

// An agent gets the same figures, and each call is recorded with the devices it read.
func Test_comparison_agent_tool(t *testing.T) {
	keys := oauthKeys(t)
	c := newComparing(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_PARTNER_CONNECTIONS_ENABLED": "true", "IOT_AGENTS_REDIRECT_DOMAINS": "*",
		"PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
	c.answer = func(_ string, q url.Values) (int, any) {
		return http.StatusOK, map[string]any{"data": summarized(q, "kW", 10, 30, 1, 5, 1, 3)}
	}
	agent := newDrafting(t, c.client, keys, "admin@example.test", "read")
	if !slices.Contains(agent.list(), "compare_measurements") {
		t.Error("a read connection is not offered compare_measurements")
	}
	one, two := c.one(pumpOne, powerReading), c.one(pumpTwo, powerReading)
	compared := agent.call("compare_measurements", map[string]any{"series": []any{one, two}})
	if compared.failed || compared.Data["kind"] != "number" || len(list(t, compared.Data["figures"])) != 4 {
		t.Fatalf("compared: %+v", compared)
	}
	if refused := agent.call("compare_measurements", map[string]any{"series": []any{}}); !refused.failed || refused.Error.Code != "invalid_input" {
		t.Errorf("no series: %+v", refused)
	}
	if alone := agent.call("compare_measurements", map[string]any{"series": []any{one}}); alone.failed || len(list(t, alone.Data["figures"])) != 4 {
		t.Errorf("one series: %+v", alone)
	}
	if refused := agent.call("compare_measurements", map[string]any{"series": []any{one, c.one(harbourMtr, powerReading)}}); refused.Error.Code != "not_found" {
		t.Errorf("a device elsewhere: %+v", refused)
	}
	recorded := value[string](t, c.client, `select string_agg(a::text, E'\n' order by a.id) from public.agent_activity a where a::text like '%compare_measurements%'`)
	if lines := strings.Split(recorded, "\n"); len(lines) != 4 || !strings.Contains(lines[0], pumpOne) || !strings.Contains(lines[0], pumpTwo) {
		t.Errorf("recorded %s", recorded)
	}
}
