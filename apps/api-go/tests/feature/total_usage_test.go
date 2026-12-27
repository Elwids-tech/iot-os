package feature_test

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"app/domain/agents"
	"app/domain/devices"
	"app/support/php"
)

// What many counters used, together and each (spec 045 US4, acceptance 9): the figures of
// total_usage, worked out by hand from what the runtime answers.

// meterNumber is n of the n-th of moreMeters.
func meterNumber(q url.Values) int {
	device := q.Get("device_uuid")
	n, _ := strconv.Atoi(device[len(device)-3:])

	return n
}

// metered is what the runtime answers about a counter that used this much, in two parts.
func metered(path string, q url.Values, unit string, used, held float64) map[string]any {
	if path == "summary" {
		return map[string]any{"data": summarized(q, unit, 10, 1, 1, 1, held, 1)}
	}
	point := func(day string, increase float64) map[string]any {
		return map[string]any{"at": day, "increase": increase, "samples": 5, "resets": 0, "partial": true}
	}

	return map[string]any{"data": map[string]any{"from": q.Get("from"), "to": q.Get("to"), "bucket": q.Get("bucket"), "timezone": q.Get("timezone"), "unit": unit,
		"points": []any{point("2025-01-01T00:00:00Z", used/4), point("2026-01-01T00:00:00Z", used*3/4)}}}
}

func unmetered(path string, q url.Values) map[string]any {
	if path == "summary" {
		return map[string]any{"data": nothingRead(q)}
	}

	return map[string]any{"data": map[string]any{"from": q.Get("from"), "to": q.Get("to"), "bucket": q.Get("bucket"), "timezone": q.Get("timezone"), "unit": nil, "points": []any{}}}
}

func usesOf(meters []string) (sources []any) {
	for _, meter := range meters {
		sources = append(sources, map[string]any{"device_uuid": meter, "parameter_uuid": energyUsed})
	}

	return sources
}

// totalling is an agent that may read, in the organization with 31 more meters.
func totalling(t *testing.T) (*comparing, *drafting, []string) {
	t.Helper()
	keys := oauthKeys(t)
	c := newComparing(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_PARTNER_CONNECTIONS_ENABLED": "true", "IOT_AGENTS_REDIRECT_DOMAINS": "*",
		"PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
	exec(t, c.client, recordedSQL(t, "boards.setup"))
	c.answer = func(path string, q url.Values) (int, any) {
		return http.StatusOK, metered(path, q, "kWh", float64(meterNumber(q))+0.5, 1)
	}

	return c, newDrafting(t, c.client, keys, "admin@example.test", "read"), moreMeters(t, c.client, devices.MaxCounters+1)
}

func Test_total_usage_of_many_counters(t *testing.T) {
	c, agent, meters := totalling(t)
	period := map[string]any{"from": c.at(24 * 7), "to": c.at(0)}
	total := func(sources []any) toolAnswer {
		c.asked = nil
		c.most.Store(0)

		return agent.call("total_usage", map[string]any{"sources": sources, "from": period["from"], "to": period["to"]})
	}
	for _, count := range []int{5, devices.MaxCounters} {
		answer := total(usesOf(meters[:count]))
		if answer.failed {
			t.Fatalf("%d meters: %+v", count, answer.Error)
		}
		together, listed := object(t, answer.Data["together"]), list(t, answer.Data["largest_first"])
		// 1.5 + 2.5 + ... + n and a half.
		sum := float64(count*(count+1))/2 + float64(count)/2
		if together["used"] != sum || together["devices"] != float64(count) || answer.Data["unit"] != "kWh" || len(listed) != count || len(list(t, answer.Data["notes"])) != 0 {
			t.Errorf("%d meters used %+v %v in %d parts, with notes %v", count, together, answer.Data["unit"], len(listed), answer.Data["notes"])
		}
		for i, each := range listed {
			one, used := object(t, each), float64(count-i)+0.5
			if device := object(t, one["device"]); device["uuid"] != meters[count-1-i] || device["name"] != fmt.Sprint("Meter ", count-i) || one["used"] != used ||
				one["share_percent"] != math.Round(used/sum*1000)/10 || one["covered_percent"] != 100.0 {
				t.Errorf("place %d of %d is %+v", i+1, count, one)
			}
		}
		// Each is read once for what it used and once for how much of the period it covers.
		if len(c.asked) != 2*count || c.most.Load() > 4 {
			t.Errorf("%d meters took %d requests, up to %d at a time", count, len(c.asked), c.most.Load())
		}
	}
	if text := agent.rawCall("total_usage", map[string]any{"sources": usesOf(meters[:devices.MaxCounters]), "from": period["from"], "to": period["to"]}); len(text) > 15000 {
		t.Errorf("the answer for %d meters is %d characters", devices.MaxCounters, len(text))
	}

	if many := total(usesOf(meters)); many.Error.Code != "invalid_input" || len(c.asked) != 0 {
		t.Errorf("one too many answered %+v, after %d requests", many, len(c.asked))
	}
	_, schema := agents.ToolSchema("total_usage")
	properties, _ := php.ObjectOf(schema.Values["properties"])
	sources, _ := php.ObjectOf(properties.Values["sources"])
	if most := fmt.Sprint(sources.Values["maxItems"]); most != strconv.Itoa(devices.MaxCounters) {
		t.Errorf("agents are told of up to %s counters", most)
	}
}

func Test_total_usage_names_what_it_leaves_out(t *testing.T) {
	c, agent, meters := totalling(t)
	with := map[string]any{"sources": usesOf(meters[:4]), "from": c.at(24), "to": c.at(0)}
	// The first never reported in the period, and the second for half of it.
	c.answer = func(path string, q url.Values) (int, any) {
		switch n := meterNumber(q); n {
		case 1:
			return http.StatusOK, unmetered(path, q)
		case 2:
			return http.StatusOK, metered(path, q, "kWh", 10, 0.5)
		default:
			return http.StatusOK, metered(path, q, "kWh", 20, 1)
		}
	}
	answer := agent.call("total_usage", with)
	if got := fmt.Sprint(answer.Data["together"], len(list(t, answer.Data["largest_first"]))); got != "map[devices:3 used:50] 3" {
		t.Errorf("without the first it is %s", got)
	}
	without := list(t, answer.Data["without_readings"])
	if len(without) != 1 || object(t, object(t, without[0])["device"])["name"] != "Meter 1" {
		t.Errorf("without readings are %+v", without)
	}
	notes := list(t, answer.Data["notes"])
	if len(notes) != 1 || object(t, notes[0])["code"] != "low_coverage" || !strings.Contains(fmt.Sprint(notes[0]), "Meter 2's") || !strings.Contains(fmt.Sprint(notes[0]), "50%") {
		t.Errorf("notes %+v", notes)
	}

	// Nothing used is a figure, and nothing known is none.
	c.answer = func(path string, q url.Values) (int, any) { return http.StatusOK, metered(path, q, "kWh", 0, 1) }
	idle := agent.call("total_usage", with)
	if first := object(t, list(t, idle.Data["largest_first"])[0]); object(t, idle.Data["together"])["used"] != 0.0 || first["used"] != 0.0 || first["share_percent"] != nil {
		t.Errorf("idle meters are %+v", idle.Data)
	}
	c.answer = func(path string, q url.Values) (int, any) { return http.StatusOK, unmetered(path, q) }
	silent := agent.call("total_usage", with)
	if object(t, silent.Data["together"])["used"] != nil || len(list(t, silent.Data["largest_first"])) != 0 || len(list(t, silent.Data["without_readings"])) != 4 {
		t.Errorf("silent meters are %+v", silent.Data)
	}
}

func Test_total_usage_refusals(t *testing.T) {
	c, agent, meters := totalling(t)
	from, to := c.at(24), c.at(0)
	refused := func(sources []any, from, to, code, says string) {
		t.Helper()
		answer := agent.call("total_usage", map[string]any{"sources": sources, "from": from, "to": to})
		if !answer.failed || answer.Error.Code != code || !strings.Contains(fmt.Sprint(answer.Error), says) {
			t.Errorf("not refused with %q: %+v", says, answer)
		}
	}
	refused(nil, from, to, "invalid_input", "sources")
	refused(usesOf(meters[:2]), to, from, "invalid_input", "must end after it starts")
	refused(usesOf([]string{meters[0], meters[1], meters[0]}), from, to, "invalid_input", "Meter 1 is in the list twice")
	refused(append(usesOf(meters[:1]), map[string]any{"device_uuid": meters[1], "parameter_uuid": temperature}), from, to, "invalid_input", "Choose a counter, such as energy or volume, from Meter 2")
	refused(usesOf([]string{meters[0], harbourMtr}), from, to, "not_found", "")
	if len(c.asked) != 0 {
		t.Errorf("the runtime was asked %d times for what is refused", len(c.asked))
	}

	// kWh and MWh are two scales.
	c.answer = func(path string, q url.Values) (int, any) {
		return http.StatusOK, metered(path, q, map[bool]string{true: "MWh", false: "kWh"}[meterNumber(q) == 3], 10, 1)
	}
	refused(usesOf(meters[:5]), from, to, "invalid_input", "Meter 3's Energy is in MWh")

	// Once one fails the rest are not asked for.
	c.asked = nil
	c.answer = func(string, url.Values) (int, any) {
		return http.StatusGatewayTimeout, map[string]any{"message": "This range took too long to load. Choose a shorter range."}
	}
	refused(usesOf(meters[:devices.MaxCounters]), from, to, "unavailable", "too long")
	if len(c.asked) > 8 {
		t.Errorf("after a failure the runtime was asked %d times", len(c.asked))
	}
}

// Asked what a dozen meters used and which used the most, the assistant has both figures.
func Test_assistant_answers_what_many_meters_used(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	exec(t, client, `update public.organizations set assistant_readings_enabled = true where slug = 'acme-manufacturing'`)
	admin := signedInPerson(t, client, "admin@example.test")
	meters, talk := moreMeters(t, client, 31), talkTo(t, admin)
	provider.reading = func(path string, q url.Values) any {
		if meterNumber(q) == 4 {
			return unmetered(strings.TrimPrefix(path, "/internal/measurements/"), q)
		}

		return metered(strings.TrimPrefix(path, "/internal/measurements/"), q, "kWh", 100+float64(meterNumber(q)), 1)
	}
	call := func(count int) called {
		return called{"total_usage", map[string]any{"title": "Energy last week", "sources": usesOf(meters[:count]), "from": "2025-12-22T00:00:00Z", "to": "2025-12-29T00:00:00Z"}}
	}
	// 101 to 112 without 104: 1,174 in all.
	reply := ask(t, admin, talk, "How much energy did all my meters use last week, and which used the most?", nil)
	left := provider.writes(reply, said{calls: []called{call(12), call(31)}, in: 10, out: 5},
		said{text: "They used 1,174 kWh. Meter 12 used the most: 112 kWh, 9.5% of it. Meter 4 has no readings, so it is not in the total. [guide:none]", in: 10, out: 5})
	given := provider.results(1)
	if left.Status != "completed" || len(given) != 2 || !strings.Contains(given[0], `"together":{"used":1174,"devices":11}`) ||
		!strings.Contains(given[0], `"largest_first":[{"device":{"uuid":"`+meters[11]+`"`) || !strings.Contains(given[0], `"without_readings":[{"device":{"uuid":"`+meters[3]+`"`) ||
		!strings.Contains(given[0], `"shown_below_your_answer":[{"kind":"panel","title":"Energy last week"}]`) || !strings.Contains(given[1], `"code":"invalid_input"`) {
		t.Fatalf("%+v after %q", left, given)
	}
	views, unconfirmed := viewsIn(t, admin, talk)
	if len(unconfirmed) != 0 {
		t.Errorf("unconfirmed are %q", unconfirmed)
	}
	if len(views) != 1 || views[0].Kind != "panel" || views[0].Definition["type"] != "consumption" || views[0].Period["from"] != "2025-12-22T00:00:00Z" {
		t.Fatalf("the reply shows %+v", views)
	}
	if config := object(t, views[0].Definition["config"]); config["stacked"] != true || len(list(t, config["sources"])) != 12 {
		t.Errorf("its chart is %+v", config)
	}
	used := value[string](t, client, `select concat_ws(' ', used->0->>'tool', used->0->>'devices_total', used->0->'reading'->>'name', used->0->'reading'->>'unit', used->0->>'from') from public.assistant_runs where id = ?::uuid`, reply.id)
	if used != "total_usage 12 Energy kWh 2025-12-22T00:00:00Z" {
		t.Errorf("it says it used %q", used)
	}
	if label := value[string](t, client, `select payload->>'label' from public.assistant_events where type = 'tool' limit 1`); label != "Adding up what was used" {
		t.Errorf("it is announced as %q", label)
	}

	// A total of its own making is named.
	talk = talkTo(t, admin)
	guessed := func(text string) said { return said{text: text + " [guide:none]", in: 10, out: 5} }
	provider.writes(ask(t, admin, talk, "And together?", nil), said{calls: []called{call(12)}, in: 10, out: 5}, guessed("They used 1,278 kWh."), guessed("They used 1,286 kWh."))
	if _, unconfirmed := viewsIn(t, admin, talk); strings.Join(unconfirmed, "|") != "1,286 kWh" {
		t.Errorf("a wrong total leaves %q unconfirmed", unconfirmed)
	}
}
