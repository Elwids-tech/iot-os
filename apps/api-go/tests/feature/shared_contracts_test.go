package feature_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// The contracts this application shares with the device runtime and the adapter services:
// each side reads the same fixtures and cases (contracts/README.md), so neither can change
// a message alone. The producers' half is in services/runtime and services/adapters.

// sharedCase is an entry of a contract's cases file. A tolerant consumer accepts a field a
// newer producer adds.
type sharedCase struct {
	Description string          `json:"description"`
	Valid       bool            `json:"valid"`
	Tolerant    bool            `json:"tolerant_valid"`
	Data        json.RawMessage `json:"data"`
}

func sharedFile(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(tests.Root(), "contracts", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}

	return content
}

func sharedCases(t *testing.T, contract string) []sharedCase {
	t.Helper()
	var cases []sharedCase
	if err := json.Unmarshal(sharedFile(t, contract+".cases.json"), &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 4 {
		t.Fatalf("%s has %d cases", contract, len(cases))
	}

	return cases
}

// sentAs is a case with the contract's own names replaced by a test's.
func sentAs(t *testing.T, data []byte, names ...string) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(strings.NewReplacer(names...).Replace(string(data))), &body); err != nil {
		t.Fatal(err)
	}

	return body
}

// Every offline episode the contract device.connectivity.v1 accepts is recorded as an alert
// of its subject's kind.
func Test_shared_contracts_device_connectivity(t *testing.T) {
	shared := map[string]string{"device": "device_offline", "gateway": "gateway_offline", "source": "connection_lost"}
	for _, one := range sharedCases(t, "internal/events/device.connectivity.v1") {
		if !one.Valid && !one.Tolerant {
			continue
		}
		t.Run(one.Description, func(t *testing.T) {
			client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken, "IOT_ADAPTERS_ENABLED": "true"})
			exec(t, client, recordedSQL(t, "adapters.setup"))
			exec(t, client, hostedDevices)
			acme := organizationUUID(t, client, "acme-manufacturing")
			harbour := value[string](t, client, `select uuid::text from public.organizations where id = 2`)
			var sent struct {
				Payload struct {
					Organization string `json:"organization_uuid"`
					Transition   string `json:"transition"`
					Subject      struct {
						Kind string  `json:"kind"`
						Pipe *string `json:"pipe_organization_uuid"`
					} `json:"subject"`
				} `json:"payload"`
			}
			if err := json.Unmarshal(one.Data, &sent); err != nil {
				t.Fatal(err)
			}
			body := sentAs(t, one.Data, "18000000-0000-4000-8000-000000000003", pipeConnection, "edge-7", "line-1")
			payload := body["payload"].(map[string]any)
			subject := payload["subject"].(map[string]any)
			payload["organization_uuid"], payload["affected_device_uuids"] = acme, []any{acmeMeter}
			switch sent.Payload.Subject.Kind {
			case "device":
				subject["device_uuid"] = acmeMeter
			case "source":
				subject["adapter_uuid"] = value[string](t, client, `select uuid::text from public.device_adapters where organization_id = 1 order by id limit 1`)
			case "gateway":
				if sent.Payload.Subject.Pipe != nil {
					payload["organization_uuid"], payload["affected_device_uuids"], subject["pipe_organization_uuid"] = harbour, []any{harbourMeter}, acme
				}
			}
			before := value[int64](t, client, `select coalesce(max(id), 0) from public.automation_alerts`)
			res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/devices/events", body, asRuntime)
			if res.Status != http.StatusOK || strings.TrimSpace(res.Body) != `{"ok":true}` {
				t.Fatalf("the episode answers %d %s", res.Status, res.Body)
			}
			made := value[string](t, client, `select coalesce(string_agg(kind || ' ' || case when cleared_at is null then 'open' else 'over' end, ', '), '') from public.automation_alerts where id > ?`, before)
			want := shared[sent.Payload.Subject.Kind] + " open"
			if sent.Payload.Transition != "opened" {
				want = shared[sent.Payload.Subject.Kind] + " over"
			}
			if made != want {
				t.Errorf("the episode made %q, not %q", made, want)
			}
		})
	}
}

// The state the runtime reconciles against is internal.control-state.v1, and each device's
// offline settings in it are what a device.connectivity-settings.v1 message carries.
func Test_shared_contracts_control_state(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken, "IOT_ADAPTERS_ENABLED": "true"})
	// The recorded devices' configurations are stand-ins; the contract's own is a real one.
	exec(t, client, `update public.device_configurations c set definition = ?::jsonb || jsonb_build_object('device_uuid', d.uuid, 'organization_uuid', o.uuid, 'configuration_uuid', c.uuid)
		from public.devices d join public.organizations o on o.id = d.organization_id where d.id = c.device_id`, string(sharedFile(t, "devices/v2/configuration.fixture.json")))
	res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/internal/devices/state", nil, asRuntime)
	if res.Status != http.StatusOK {
		t.Fatalf("the state answers %d %s", res.Status, res.Body)
	}
	tests.AssertConforms(t, tests.InternalSchema(t, "state/internal.control-state.v1.schema.json"), res.Body)
	var state struct {
		Devices []struct {
			UUID         string         `json:"uuid"`
			Connectivity map[string]any `json:"connectivity"`
		} `json:"devices"`
	}
	if err := json.Unmarshal([]byte(res.Body), &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Devices) == 0 {
		t.Fatal("the state has no device")
	}
	for _, device := range state.Devices {
		payload := map[string]any{"device_uuid": device.UUID, "organization_uuid": organizationUUID(t, client, "acme-manufacturing")}
		for name, setting := range device.Connectivity {
			payload[name] = setting
		}
		message, err := json.Marshal(map[string]any{"uuid": "00000000-0000-4000-8000-00000000c001", "type": "device.connectivity-settings.v1", "payload": payload})
		if err != nil {
			t.Fatal(err)
		}
		tests.AssertConforms(t, tests.InternalSchema(t, "control/device.connectivity-settings.v1.schema.json"), string(message))
	}
}

// A page of the state is internal.control-state-page.v1. The pages together name every
// device of the whole state once, with the definition of the pending ones alone.
func Test_shared_contracts_control_state_page(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken, "IOT_ADAPTERS_ENABLED": "true"})
	exec(t, client, `insert into public.devices (uuid, organization_id, code, name, lifecycle, deployment_status, created_by, created_at, updated_at)
		select gen_random_uuid(), d.organization_id, 'page-' || n, 'Page ' || n, 'registered', 'inactive', d.created_by, now(), now()
		from (select * from public.devices order by id limit 1) d, generate_series(1, 1100) n`)
	// Definitions of 600 kB: a page carries three of them.
	exec(t, client, `with picked as (
			select d.id, d.uuid, d.organization_id, gen_random_uuid() as configuration from public.devices d where d.code in ('page-3', 'page-5', 'page-7', 'page-9', 'page-1100')
		), stored as (
			insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
			select p.configuration, p.id, (select min(id) from public.device_profile_artifacts), 1, repeat('a', 64),
				?::jsonb || jsonb_build_object('device_uuid', p.uuid, 'organization_uuid', o.uuid, 'configuration_uuid', p.configuration, 'profile_canonical_json', repeat('x', 600000)), now()
			from picked p join public.organizations o on o.id = p.organization_id
		) update public.devices d set desired_configuration_uuid = p.configuration, deployment_status = 'pending', deployment_generation = 1 from picked p where p.id = d.id`,
		string(sharedFile(t, "devices/v2/configuration.fixture.json")))
	// A stop that waits for the runtime says so with a definition of null.
	exec(t, client, `update public.devices set deployment_status = 'pending', deployment_generation = 1 where code = 'page-10'`)

	type device struct {
		UUID    string           `json:"uuid"`
		Status  string           `json:"deployment_status"`
		Desired *json.RawMessage `json:"desired"`
	}
	type state struct {
		Connections []any    `json:"connections"`
		Retention   []any    `json:"retention"`
		Devices     []device `json:"devices"`
		Next        *int64   `json:"next"`
	}
	ask := func(query string) (state, string) {
		t.Helper()
		res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/internal/devices/state"+query, nil, asRuntime)
		if res.Status != http.StatusOK {
			t.Fatalf("the state answers %d %s", res.Status, res.Body)
		}
		var answer state
		if err := json.Unmarshal([]byte(res.Body), &answer); err != nil {
			t.Fatal(err)
		}

		return answer, res.Body
	}
	whole, body := ask("")
	if strings.Contains(body, `"next"`) || len(whole.Devices) < 1100 {
		t.Fatalf("without a page the state has %d devices and next: %v", len(whole.Devices), strings.Contains(body, `"next"`))
	}

	var found []device
	pages, after := 0, int64(0)
	for {
		page, body := ask("?after=" + strconv.FormatInt(after, 10))
		tests.AssertConforms(t, tests.InternalSchema(t, "state/internal.control-state-page.v1.schema.json"), body)
		if len(body) > 4<<20 {
			t.Errorf("page %d is %d bytes", pages, len(body))
		}
		if first := pages == 0; first != (len(page.Connections) > 0) || first != (len(page.Retention) > 0) {
			t.Errorf("page %d has %d connections and %d retentions", pages, len(page.Connections), len(page.Retention))
		}
		found = append(found, page.Devices...)
		if pages++; page.Next == nil {
			break
		}
		after = *page.Next
	}
	// The first ends before the fourth large definition, the second at 1,000 devices.
	if pages != 3 {
		t.Errorf("the state came in %d pages", pages)
	}
	if len(found) != len(whole.Devices) {
		t.Fatalf("the pages have %d devices, the whole state %d", len(found), len(whole.Devices))
	}
	pending := 0
	for i, one := range found {
		if one.UUID != whole.Devices[i].UUID || one.Status != whole.Devices[i].Status {
			t.Fatalf("device %d is %s %s in the pages and %s %s in the whole state", i, one.UUID, one.Status, whole.Devices[i].UUID, whole.Devices[i].Status)
		}
		if one.Status == "pending" && one.Desired != nil {
			pending++
		} else if one.Desired != nil {
			t.Errorf("device %s is %s and carries its definition", one.UUID, one.Status)
		}
	}
	if pending != 5 {
		t.Errorf("%d pending devices carry their definition, want 5", pending)
	}

	for _, after := range []string{"", "-1", "next", "1.5"} {
		if res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/internal/devices/state?after="+after, nil, asRuntime); res.Status != http.StatusUnprocessableEntity {
			t.Errorf("after=%s answers %d", after, res.Status)
		}
	}
}

// Every usage report usage.data_points.v1 accepts is counted, and one that breaks it is
// refused for good.
func Test_shared_contracts_usage_data_points(t *testing.T) {
	for _, one := range sharedCases(t, "internal/events/usage.data_points.v1") {
		t.Run(one.Description, func(t *testing.T) {
			client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
			body := sentAs(t, one.Data, "29000000-0000-4000-8000-000000000001", organizationUUID(t, client, "acme-manufacturing"))
			res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/devices/events", body, asRuntime)
			want := http.StatusOK
			if !one.Valid && !one.Tolerant {
				want = http.StatusUnprocessableEntity
			}
			if res.Status != want {
				t.Errorf("answered %d, not %d: %s", res.Status, want, res.Body)
			}
		})
	}
}

// The webhook receiver's report and the adapter runtime's events, in every form their
// contracts accept.
func Test_shared_contracts_adapter_reports(t *testing.T) {
	setUp := func(t *testing.T) (*laraveltest.Client, []string) {
		t.Helper()
		client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true", "IOT_WEBHOOK_RECEIVER_TOKEN": receiverToken})
		exec(t, client, recordedSQL(t, "adapters.setup"))
		exec(t, client, recordedSQL(t, "receiver.setup"))
		adapter := value[string](t, client, `select uuid::text from public.device_adapters where applied_revision_uuid is not null order by id limit 1`)
		revision := value[string](t, client, `select applied_revision_uuid::text from public.device_adapters where uuid = ?`, adapter)

		return client, []string{"30000000-0000-4000-8000-000000000001", adapter, "30000000-0000-4000-8000-000000000003", revision}
	}
	for contract, one := range map[string]struct{ path, recorded string }{
		"adapters/v1/receiver-report.v1": {"/api/internal/adapters/receiver-reports", "receiver.report.full"},
		"adapters/v1/runtime-event.v1":   {"/api/internal/adapters/events", "adapters.event.failure"},
	} {
		t.Run(contract, func(t *testing.T) {
			schema := tests.SharedSchema(t, contract+".schema.json")
			tests.AssertConforms(t, schema, string(sharedFile(t, contract+".fixture.json")))
			client, names := setUp(t)
			sender := tests.NewBrowser(t, client.Client)
			headers := tests.Recorded(t, one.recorded).Request.Headers
			for _, form := range append([]sharedCase{{Description: "the fixture", Valid: true, Data: sharedFile(t, contract+".fixture.json")}}, sharedCases(t, contract)...) {
				if !form.Valid {
					continue
				}
				if res := sender.Send(http.MethodPost, one.path, sentAs(t, form.Data, names...), headers); res.Status != http.StatusNoContent {
					t.Errorf("%s: %s answers %d %s", contract, form.Description, res.Status, res.Body)
				}
			}
			if strings.HasSuffix(contract, "runtime-event.v1") {
				if runs := value[int64](t, client, `select count(*) from public.device_adapter_poll_runs where started_at = '2026-10-27T09:12:00Z'`); runs != 2 {
					t.Errorf("%d polling runs were kept, not the fixture's and the stopped one", runs)
				}
			}
		})
	}

	// Another version of a report is another contract.
	t.Run("refused", func(t *testing.T) {
		client, names := setUp(t)
		wrong := sentAs(t, sharedFile(t, "adapters/v1/receiver-report.v1.fixture.json"), append(names, `"receiver-report.v1"`, `"receiver-report.v2"`)...)
		if res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/adapters/receiver-reports", wrong, tests.Recorded(t, "receiver.report.full").Request.Headers); res.Status != http.StatusUnprocessableEntity {
			t.Errorf("a report of another version answers %d", res.Status)
		}
		unknown := sentAs(t, sharedFile(t, "adapters/v1/runtime-event.v1.fixture.json"), append(names, `"outcome": "ok"`, `"outcome": "done"`)...)
		if res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/adapters/events", unknown, tests.Recorded(t, "adapters.event.failure").Request.Headers); res.Status != http.StatusUnprocessableEntity {
			t.Errorf("an outcome the contract does not name answers %d", res.Status)
		}
		if runs := value[int64](t, client, `select count(*) from public.device_adapter_poll_runs where started_at = '2026-10-27T09:12:00Z'`); runs != 0 {
			t.Errorf("the refused run was kept")
		}
	})
}

// The live stream relays the runtime's telemetry-stream-open.v1, telemetry-stream-reset.v1
// and telemetry-stream.v1 frames as they are, and ends with its own telemetry-stream-closed.v1.
func Test_shared_contracts_telemetry_stream(t *testing.T) {
	client, live := newLiveRuntime(t, nil)
	frame := func(event, contract string) string {
		var body bytes.Buffer
		if err := json.Compact(&body, sharedFile(t, "events/v1/"+contract+".fixture.json")); err != nil {
			t.Fatal(err)
		}

		return "event: " + event + "\n" + "data: " + body.String() + "\n\n"
	}
	stream := func(sent string) string {
		live.scripts = []liveScript{{frames: sent}}
		_, _, body := asApplication(tests.NewBrowser(t, client.Client), livePumpsToken, "/telemetry/stream", "Accept", "text/event-stream")
		rest, relayed := strings.CutPrefix(strings.ReplaceAll(body, ": keepalive\n\n", ""), sent)
		if !relayed {
			t.Fatalf("the client read\n%s\nnot\n%s", body, sent)
		}

		return rest
	}
	closed, isClosed := strings.CutPrefix(stream(frame("open", "telemetry-stream-open")+"id: 42\n"+frame("reading", "telemetry-stream")), "event: closed\ndata: ")
	if !isClosed {
		t.Fatalf("the stream ends with %q", closed)
	}
	tests.AssertConforms(t, tests.SharedSchema(t, "events/v1/telemetry-stream-closed.schema.json"), strings.TrimSpace(closed))
	// After a reset the client starts from a new snapshot, and nothing else follows.
	if rest := stream(frame("open", "telemetry-stream-open") + frame("reset", "telemetry-stream-reset")); rest != "" {
		t.Errorf("a reset is followed by %q", rest)
	}
}

// Fetch now relays the adapter manager's fetch-result.v1 as it is.
func Test_shared_contracts_fetch_result(t *testing.T) {
	golden := sharedFile(t, "adapters/v1/fetch-result.v1.fixture.json")
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true"})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	recorded := tests.Recorded(t, "adapter-sources.fetch.first")
	exchange := *recorded.Runtime
	exchange.Response.Body = string(golden)
	exec(t, client, recordedSQL(t, "adapter-sources.no-cursor"))
	browser := tests.NewBrowser(t, client.Client)
	browser.SignIn("admin@example.test")
	runtime.Expect("fetch-result.v1", []tests.RuntimeExchange{exchange})
	res := browser.Send(recorded.Request.Method, recorded.Request.Path, json.RawMessage(recorded.Request.Body), recorded.Request.Headers)
	var answer struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Body), &answer); err != nil || res.Status != http.StatusOK {
		t.Fatalf("answered %d %s", res.Status, res.Body)
	}
	var got, want bytes.Buffer
	if json.Compact(&got, answer.Data) != nil || json.Compact(&want, golden) != nil {
		t.Fatal("not JSON")
	}
	if got.String() != want.String() {
		t.Errorf("the result became\n%s\nnot\n%s", got.String(), want.String())
	}
}

// The runtime judges readings against the definitions this application stores (spec 048):
// a saved set is a device.thresholds.v1 parameter as it is. The application does not send
// the document or take device.thresholds.applied.v1 and threshold.transition.v1 yet; this
// holds it to their shape until it does.
func Test_shared_contracts_thresholds(t *testing.T) {
	s := newThresholds(t)
	saved := s.save(s.warmRanges(0, nil))
	stored := value[string](t, s.client, `select definition::text from public.threshold_sets where uuid = ?`, saved["uuid"])
	message := fmt.Sprintf(`{"uuid":"00000000-0000-4000-8000-00000000c048","type":"device.thresholds.v1","payload":{"organization_uuid":"%s","device_uuid":"%s","revision":1,"time_zone":"Asia/Colombo",
		"parameters":[{"parameter_uuid":"%s","set_uuid":"%s","kind":"numeric","definition":%s}]}}`,
		organizationUUID(t, s.client, "acme-manufacturing"), coldRoomOne, coldTemperature, saved["uuid"], stored)
	tests.AssertConforms(t, tests.InternalSchema(t, "control/device.thresholds.v1.schema.json"), message)

	for _, contract := range []string{"device.thresholds.applied.v1", "threshold.transition.v1"} {
		schema := tests.InternalSchema(t, "events/"+contract+".schema.json")
		for _, one := range sharedCases(t, "internal/events/"+contract) {
			if one.Valid {
				tests.AssertConforms(t, schema, string(one.Data))
			}
		}
	}
}
