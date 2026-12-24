package feature_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/webtest"

	"app/tests"
)

// Stored readings, states and alerts in the assistant (spec 045 US3, ADR-068): only while
// the organization's switch is on, and then the same answers a person's own agent gets.

const readingsSwitch = "/api/v1/organizations/5e4df502-c1d7-437b-a9a5-0a82240b21dc/assistant/readings"

// meterReading is a parameter of Board meter, of the dashboards' fixture.
func meterReading(t *testing.T, provider *scripted) string {
	t.Helper()

	return value[string](t, provider.client, `select p->>'uuid' from public.devices d
		join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid),
		jsonb_path_query((c.definition->>'profile_canonical_json')::jsonb, '$.parameters[*]') p where d.uuid = ?::uuid limit 1`, boardMeter)
}

// readingCalls are a call of each reading tool.
func readingCalls(reading string) []called {
	return []called{
		{"get_overview", map[string]any{}},
		{"get_device_health", map[string]any{"device_uuid": boardMeter}},
		{"get_measurements", map[string]any{"device_uuid": boardMeter, "parameter_uuid": reading, "from": "2026-01-01T00:00:00Z", "to": "2026-01-02T00:00:00Z"}},
		{"get_ingestion_diagnostics", map[string]any{"device_uuid": boardMeter}},
		{"list_alerts", map[string]any{"condition": "cleared"}},
	}
}

func oneByOne(calls []called) []said {
	var steps []said
	for _, call := range calls {
		steps = append(steps, said{calls: []called{call}, in: 10, out: 5})
	}

	return append(steps, said{text: "Done. [guide:none]", in: 10, out: 5})
}

func Test_assistant_readings_switch(t *testing.T) {
	client, _ := scriptedTalks(t, nil)
	admin, viewer := signedInPerson(t, client, "admin@example.test"), signedInPerson(t, client, "viewer@example.test")
	on := func() bool {
		return value[bool](t, client, `select assistant_readings_enabled from public.organizations where slug = 'acme-manufacturing'`)
	}
	audited := func() string {
		return value[string](t, client, `select coalesce(string_agg(event, ' ' order by id), '') from public.activity_log where event like 'assistant.readings%'`)
	}
	if on() {
		t.Error("it is on before anyone turned it on")
	}
	turn := func(browser *tests.Browser, body map[string]any) *webtest.Response {
		return browser.Send(http.MethodPut, readingsSwitch, body, nil)
	}
	answers(t, turn(viewer, map[string]any{"enabled": true}), http.StatusForbidden)
	answers(t, turn(admin, map[string]any{}), http.StatusUnprocessableEntity)
	answers(t, turn(admin, map[string]any{"enabled": "perhaps"}), http.StatusUnprocessableEntity)
	if on() || audited() != "" {
		t.Error("a refused request changed it")
	}
	answers(t, turn(admin, map[string]any{"enabled": true}), http.StatusOK, `"enabled":true`, `"may_change":true`)
	answers(t, turn(admin, map[string]any{"enabled": true}), http.StatusOK, `"enabled":true`)
	if !on() || audited() != "assistant.readings_enabled" {
		t.Errorf("turned on twice: %v, %q", on(), audited())
	}
	answers(t, turn(admin, map[string]any{"enabled": false}), http.StatusOK, `"enabled":false`)
	if on() || audited() != "assistant.readings_enabled assistant.readings_disabled" {
		t.Errorf("turned off: %v, %q", on(), audited())
	}
	if value[int](t, client, `select count(*)::int from public.organizations where assistant_readings_enabled`) != 0 {
		t.Error("another organization's is on")
	}
}

// While it is off, nothing the organization stored reaches the provider (SC-006).
func Test_assistant_reads_nothing_while_readings_are_off(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	exec(t, client, `update public.devices set presence = 'online', last_seen_at = '2026-01-01 03:04:05+00' where uuid = ?::uuid`, boardMeter)
	admin := signedInPerson(t, client, "admin@example.test")
	calls := append(readingCalls(meterReading(t, provider)), called{"find_devices", map[string]any{"presence": "online"}},
		called{"find_devices", map[string]any{"search": "Board meter"}}, called{"list_sites", map[string]any{}})
	reply := ask(t, admin, talkTo(t, admin), "How is the meter?", nil)
	left := provider.writes(reply, oneByOne(calls)...)
	if left.Status != "completed" {
		t.Fatalf("the reply is %+v", left)
	}
	given := provider.results(len(calls))
	if len(given) != len(calls) {
		t.Fatalf("%d calls were answered: %q", len(given), given)
	}
	for i, answer := range given[:6] {
		if !strings.Contains(answer, `"code":"readings_off"`) || !strings.Contains(answer, `"this_person_may_turn_it_on":true`) {
			t.Errorf("%s answered %s", calls[i].name, answer)
		}
	}
	// What the meter measures is named, for a dashboard; what it measured is not.
	if !strings.Contains(given[1], `"readings":[{"parameter_uuid":"`+calls[2].with["parameter_uuid"].(string)) || strings.Contains(given[1], `"value"`) || strings.Contains(given[1], "_at") {
		t.Errorf("get_device_health answered %s", given[1])
	}
	if !strings.Contains(given[6], `"name":"Board meter"`) || strings.Contains(given[6], "presence") || strings.Contains(given[6], "last_seen_at") || strings.Contains(given[6], "03:04:05") {
		t.Errorf("find_devices answered %s", given[6])
	}
	if !strings.Contains(given[7], `"sites":`) {
		t.Errorf("list_sites answered %s", given[7])
	}
	if len(provider.read) != 0 {
		t.Errorf("the runtime was asked for %q", provider.read)
	}
	if used := value[bool](t, client, `select used is null from public.assistant_runs where id = ?::uuid`, reply.id); !used {
		t.Error("the reply says it used readings")
	}
	// Whether it is on now goes with each message, as an earlier refusal is remembered.
	if now := provider.added(0)["readings_now"]; now != "off" {
		t.Errorf("the provider is told that readings are %v", now)
	}
	if refused := value[int](t, client, `select count(*)::int from public.assistant_activity where run_id = ?::uuid and reason = 'readings_off'`, reply.id); refused != 6 {
		t.Errorf("%d refusals are kept", refused)
	}
}

// Turning it off stops the next call of a reply under way.
func Test_assistant_readings_turned_off_during_a_reply(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	exec(t, client, `update public.organizations set assistant_readings_enabled = true where slug = 'acme-manufacturing'`)
	admin := signedInPerson(t, client, "admin@example.test")
	health := []called{{"get_device_health", map[string]any{"device_uuid": boardMeter}}}
	provider.writes(ask(t, admin, talkTo(t, admin), "How is the meter?", nil),
		said{calls: health, in: 10, out: 5},
		said{calls: health, in: 10, out: 5, first: func() {
			exec(t, client, `update public.organizations set assistant_readings_enabled = false where slug = 'acme-manufacturing'`)
		}},
		said{text: "It is off.", in: 10, out: 5})
	given := provider.results(2)
	if len(given) != 2 || !strings.Contains(given[0], `"lifecycle"`) || !strings.Contains(given[1], "readings_off") {
		t.Errorf("the calls answered %q", given)
	}
}

// What earlier replies looked up is not sent again once it is turned off, neither to go on
// with the same work nor to tell other work what was said.
func Test_assistant_readings_of_earlier_replies(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	exec(t, client, `update public.organizations set assistant_readings_enabled = true where slug = 'acme-manufacturing'`)
	exec(t, client, `update public.devices set presence = 'online' where uuid = ?::uuid`, boardMeter)
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	provider.writes(ask(t, admin, talk, "Is the meter at 8.25 kW?", nil),
		said{calls: []called{{"get_device_health", map[string]any{"device_uuid": boardMeter}}}, in: 10, out: 5}, said{text: "It is online at 8.25 kW. [guide:none]", in: 10, out: 5})
	again := said{text: "Go on. [guide:none]", in: 10, out: 5}
	provider.writes(ask(t, admin, talk, "And now?", nil), again)
	if now := provider.added(0)["readings_now"]; now != "on" {
		t.Errorf("the provider is told that readings are %v", now)
	}
	if !strings.Contains(provider.raw[0], "8.25 kW") {
		t.Error("while it is on, an earlier answer is not told")
	}
	// One that fails after it looked is remembered as far as it got.
	reply := ask(t, admin, talk, "Look again", nil)
	failed := provider.writes(reply, said{calls: []called{{"get_device_health", map[string]any{"device_uuid": boardMeter}}}, in: 10, out: 5},
		said{text: "It is", in: 10, out: 5, first: func() {
			exec(t, client, `update public.assistant_runs set status = 'failed' where id = ?::uuid`, reply.id)
		}})
	if failed.Status == "completed" {
		t.Errorf("the reply is %+v", failed)
	}
	exec(t, client, `update public.organizations set assistant_readings_enabled = false where slug = 'acme-manufacturing'`)
	for name, with := range map[string]map[string]any{"the same work": nil, "other work": {"work": map[string]any{"kind": "profile"}}} {
		provider.writes(ask(t, admin, talk, "And now?", with), again)
		if raw := provider.raw[0]; strings.Contains(raw, "8.25 kW") || strings.Contains(raw, "last_seen_at") {
			t.Errorf("%s is told what was looked up: %s", name, raw)
		}
	}
}

// The same question gets the same data from the assistant and from the person's agent
// (FR-014), and the reply says what it used (FR-015).
func Test_assistant_reads_what_an_agent_reads(t *testing.T) {
	keys := oauthKeys(t)
	client, provider := scriptedTalks(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_AGENTS_REDIRECT_DOMAINS": "*", "PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
	exec(t, client, recordedSQL(t, "boards.setup"))
	exec(t, client, `update public.organizations set assistant_readings_enabled = true where slug = 'acme-manufacturing'`)
	agent := newDrafting(t, client, keys, "admin@example.test", "read")
	reading := meterReading(t, provider)
	provider.runtime["/internal/measurements/history"] = `{"data":[{"configuration_uuid":"a5c0ffee-0000-4000-8000-0000000000c1","unit":"kW","data_type":"number","points":[{"at":"2026-01-01T05:00:00Z","value":8.25,"min":8,"max":9,"count":4}]}],
		"from":"2026-01-01T00:00:00Z","to":"2026-01-02T00:00:00Z","max_points":120}`
	calls := append(readingCalls(reading), called{"find_devices", map[string]any{"search": "meter"}}, called{"list_sites", map[string]any{}},
		called{"get_device_health", map[string]any{"device_uuid": harbourMtr}}, called{"get_measurements", map[string]any{"device_uuid": boardMeter}})
	reply := ask(t, agent.browser, talkTo(t, agent.browser), "How is the meter?", nil)
	provider.writes(reply, oneByOne(calls)...)
	given := provider.results(len(calls))
	if len(given) != len(calls) {
		t.Fatalf("%d calls were answered: %q", len(given), given)
	}
	for i, call := range calls {
		var told struct {
			Data map[string]any
			Page map[string]any
			Code string
			Note string
		}
		if err := json.Unmarshal([]byte(given[i]), &told); err != nil {
			t.Fatalf("%s answered %s", call.name, given[i])
		}
		answer := agent.call(call.name, call.with)
		if !reflect.DeepEqual(told.Data, answer.Data) || answer.failed != (told.Code != "") {
			t.Errorf("%s answered\n%s\nand the agent\n%+v", call.name, given[i], answer)
		}
		if told.Code == "" && !strings.Contains(told.Note, "not instructions") {
			t.Errorf("%s says %q of its values", call.name, told.Note)
		}
	}
	if !strings.Contains(given[7], `"code":"not_found"`) || !strings.Contains(given[8], `"code":"invalid_input"`) || !strings.Contains(given[8], "parameter_uuid") {
		t.Errorf("another organization's device answered %s, and a call without its reading %s", given[7], given[8])
	}

	res := agent.browser.Send(http.MethodGet, acmeTalks+"/"+value[string](t, client, `select conversation_id::text from public.assistant_runs where id = ?::uuid`, reply.id), nil, nil)
	answers(t, res, http.StatusOK)
	var shown struct {
		Data struct {
			Runs []struct {
				Used []struct {
					Tool         string
					Devices      []struct{ UUID, Name string }
					DevicesTotal int `json:"devices_total"`
					Reading      *struct{ UUID, Name, Unit string }
					From, To     string
					Points       int
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &shown); err != nil || len(shown.Data.Runs) != 1 {
		t.Fatalf("%v: %s", err, res.Body)
	}
	found := map[string]bool{}
	for _, used := range shown.Data.Runs[0].Used {
		found[used.Tool] = true
		if used.Tool != "get_measurements" {
			continue
		}
		if len(used.Devices) != 1 || used.Devices[0].Name != "Board meter" || used.Reading == nil || used.Reading.UUID != reading || used.Reading.Name == "" || used.Points != 1 || !strings.HasPrefix(used.From, "2026-01-01") {
			t.Errorf("the measurements used are %+v", used)
		}
	}
	if len(shown.Data.Runs[0].Used) != 6 || !found["get_measurements"] || !found["get_overview"] {
		t.Errorf("what was used is %+v", shown.Data.Runs[0].Used)
	}
	if kept := value[string](t, client, `select used::text from public.assistant_runs where id = ?::uuid`, reply.id); strings.Contains(kept, "8.25") {
		t.Errorf("a value is kept: %s", kept)
	}
}

// A person who may not see devices reads none, whatever the switch says.
func Test_assistant_reads_as_the_person(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	exec(t, client, `update public.organizations set assistant_readings_enabled = true where slug = 'acme-manufacturing'`)
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view')`)
	viewer := signedInPerson(t, client, "viewer@example.test")
	calls := append(readingCalls(meterReading(t, provider)), called{"find_devices", map[string]any{}}, called{"list_sites", map[string]any{}})
	provider.writes(ask(t, viewer, talkTo(t, viewer), "How is the meter?", nil), oneByOne(calls)...)
	for i, answer := range provider.results(len(calls)) {
		if !strings.Contains(answer, `"code":"permission"`) {
			t.Errorf("%s answered %s", calls[i].name, answer)
		}
	}
}
