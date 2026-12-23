package feature_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.laravel.com/laraveltest"

	"app/support/logic"
	"app/support/php"
	"app/tests"
)

// The language-neutral contracts of the devices module (contracts/devices), which the
// runtime reads: its fixtures against this application's arithmetic, and the control
// messages this application writes against their schemas.

func deviceContract(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(tests.Root(), "contracts", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}

	return content
}

// deviceSchema is a schema of contracts/devices by its $id, with the others it names.
func deviceSchema(t *testing.T, name string) *jsonschema.Schema {
	t.Helper()
	const base = "https://iot-os.local/contracts/devices/"
	compiler := jsonschema.NewCompiler()
	for _, part := range []string{"v1/activation.schema.json", "v1/command.schema.json", "v1/configuration.schema.json", "v2/configuration.schema.json"} {
		document, err := jsonschema.UnmarshalJSON(bytes.NewReader(deviceContract(t, "devices/"+part)))
		if err != nil {
			t.Fatal(err)
		}
		if err := compiler.AddResource(base+part, document); err != nil {
			t.Fatal(err)
		}
	}
	schema, err := compiler.Compile(base + name)
	if err != nil {
		t.Fatal(err)
	}

	return schema
}

func Test_device_expressions_follow_the_shared_fixture(t *testing.T) {
	decoded, _ := php.Decode(deviceContract(t, "devices/v1/expressions.fixture.json"))
	cases, _ := decoded.(php.List)
	if len(cases) == 0 {
		t.Fatal("the fixture holds no cases")
	}
	for _, item := range cases {
		fixture, _ := php.ObjectOf(item)
		inputs := map[string]php.Value{}
		if context, is := php.ObjectOf(fixture.Values["context"]); is {
			inputs = context.Values
		}
		got, err := logic.Evaluate(fixture.Values["expression"], inputs)
		if err != nil {
			t.Errorf("%v: %v", fixture.Values["id"], err)
		} else if !logic.Identical(got, fixture.Values["expected"]) {
			t.Errorf("%v is %#v, not %#v", fixture.Values["id"], got, fixture.Values["expected"])
		}
	}
}

// The conversions reach this application through a profile's preview, which converts a
// sample as it arrives; a refused definition or sample answers 422.
func Test_device_conversions_follow_the_shared_fixture(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "profile-preview.setup"))
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	example := tests.Recorded(t, "profile-preview.conversion")
	var recorded map[string]any
	if err := json.Unmarshal(example.Request.Body, &recorded); err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name       string          `json:"name"`
		Type       string          `json:"type"`
		Conversion json.RawMessage `json:"conversion"`
		Value      any             `json:"value"`
		Expected   *float64        `json:"expected"`
		Error      bool            `json:"error"`
	}
	if err := json.Unmarshal(deviceContract(t, "devices/v2/conversions.fixture.json"), &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("the fixture holds no cases")
	}
	for _, fixture := range cases {
		if fixture.Type == "" {
			fixture.Type = "number"
		}
		res := asha.Send(http.MethodPost, example.Request.Path, map[string]any{"kind": "conversion", "draft_revision": recorded["draft_revision"], "value": fixture.Value,
			"parameter": map[string]any{"kind": "measurement", "data_type": fixture.Type, "reports_state": true, "ingress_conversion": fixture.Conversion}}, nil)
		if fixture.Error {
			if res.Status != http.StatusUnprocessableEntity {
				t.Errorf("%s answers %d %s", fixture.Name, res.Status, res.Body)
			}

			continue
		}
		var answer struct {
			Data struct {
				Result float64 `json:"result"`
			} `json:"data"`
		}
		json.Unmarshal([]byte(res.Body), &answer)
		if res.Status != http.StatusOK || math.Abs(answer.Data.Result-*fixture.Expected) > 1e-10 {
			t.Errorf("%s answers %d %s, not %v", fixture.Name, res.Status, res.Body, *fixture.Expected)
		}
	}
}

// claimedMessages are the outbox messages of a type as the runtime receives them.
func claimedMessages(t *testing.T, client *laraveltest.Client, kind string) []string {
	t.Helper()
	res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/devices/outbox/claim", nil, asRuntime)
	if res.Status != http.StatusOK {
		t.Fatalf("the claim answered %d %s", res.Status, res.Body)
	}
	var claimed struct {
		Messages []json.RawMessage `json:"messages"`
		Data     []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Body), &claimed); err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, message := range append(claimed.Messages, claimed.Data...) {
		var typed struct {
			Type string `json:"type"`
		}
		json.Unmarshal(message, &typed)
		if typed.Type == kind {
			found = append(found, string(message))
		}
	}

	return found
}

// device.activate.v1 of a configure, a rollback and a resume, and device.command.v1
// with and without a source session, over a contract profile.
func Test_device_control_messages_conform_to_their_contracts(t *testing.T) {
	session := `,"session_id":"session-test"`
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_URL": runtimeSaying(t, func() string {
		return `{"valid":true,"already_at_target":false` + session + `}`
	}), "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	const device, artifact, source = "00000000-0000-4000-8000-0000000fc001", "00000000-0000-4000-8000-0000000fc002", "00000000-0000-4000-8000-0000000fc003"
	exec(t, client, `with acme as (select id from public.organizations where slug = 'acme-manufacturing'),
		profile as (insert into public.device_profiles (uuid, organization_id, code, name, created_at, updated_at)
			select gen_random_uuid(), id, 'contract-light', 'Contract light', now(), now() from acme returning id),
		connection as (insert into public.sparkplug_connections (uuid, organization_id, name, group_id, host_id, username, password, status, created_at, updated_at)
			select gen_random_uuid(), id, 'Contract', 'contract', 'contract', 'contract', 'sealed', 'ready', now(), now() from acme returning id, organization_id),
		gateway as (insert into public.sparkplug_gateways (uuid, organization_id, sparkplug_connection_id, name, edge_node_id, created_at, updated_at)
			select gen_random_uuid(), organization_id, id, 'Contract gateway', 'edge', now(), now() from connection returning id, organization_id),
		device as (insert into public.devices (uuid, organization_id, name, code, lifecycle, created_at, updated_at)
			select '`+device+`', id, 'Contract light', 'contract-light', 'registered', now(), now() from acme returning id),
		artifact as (insert into public.device_profile_artifacts (uuid, device_profile_id, revision, definition, definition_hash, status, compiled_at)
			select '`+artifact+`', id, 1, ?::jsonb, repeat('a', 64), 'active', now() from profile returning id)
		insert into public.device_discovery_candidates (uuid, organization_id, sparkplug_gateway_id, source_device_id, metrics, presence, session_id, birth_revision, last_seen_at, created_at, updated_at)
			select '`+source+`', organization_id, id, 'light', '[]'::jsonb, 'online', 'session-test', 1, now(), now(), now() from gateway`,
		string(deviceContract(t, "definitions/device-profiles/rgb-light.v1.json")))
	var profile struct {
		Parameters []struct {
			UUID           string `json:"uuid"`
			Key            string `json:"key"`
			Label          string `json:"label"`
			DataType       string `json:"data_type"`
			ReportsState   bool   `json:"reports_state"`
			AcceptsCommand bool   `json:"accepts_command"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(deviceContract(t, "definitions/device-profiles/rgb-light.v1.json"), &profile); err != nil {
		t.Fatal(err)
	}
	var metrics, mappings []any
	brightness := ""
	for _, parameter := range profile.Parameters {
		if parameter.Key == "brightness" {
			brightness = parameter.UUID
		}
		if !parameter.ReportsState {
			continue
		}
		datatype, value := "Double", any(5)
		switch parameter.DataType {
		case "boolean":
			datatype, value = "Boolean", false
		case "integer":
			datatype = "Int32"
		case "string", "enum":
			datatype, value = "String", "#ff0000"
		}
		metrics = append(metrics, map[string]any{"name": parameter.Label, "datatype": datatype, "value": value})
		mapping := map[string]any{"parameter_uuid": parameter.UUID, "metric": parameter.Label, "command_metric": nil}
		if parameter.AcceptsCommand {
			mapping["command_metric"] = parameter.Label
		}
		mappings = append(mappings, mapping)
	}
	birth, _ := json.Marshal(metrics)
	exec(t, client, `update public.device_discovery_candidates set metrics = ?::jsonb where uuid = ?::uuid`, string(birth), source)

	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	path := "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`) + "/devices/" + device
	ask := func(status int, method, address string, body any) {
		t.Helper()
		if res := asha.Send(method, path+address, body, nil); res.Status != status {
			t.Fatalf("%s %s answered %d, not %d: %s", method, address, res.Status, status, res.Body)
		}
	}
	events := 0
	report := func(kind string, payload map[string]any) {
		t.Helper()
		events++
		payload["device_uuid"] = device
		payload["organization_uuid"] = value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
		res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/devices/events",
			map[string]any{"uuid": fmt.Sprintf("00000000-0000-4000-8000-aaaa6%07d", events), "type": kind, "payload": payload}, asRuntime)
		if res.Status != http.StatusOK {
			t.Fatalf("%s answered %d %s", kind, res.Status, res.Body)
		}
	}
	revision := func() int64 {
		return value[int64](t, client, `select draft_revision from public.devices where uuid = ?::uuid`, device)
	}
	generation := func() int64 {
		return value[int64](t, client, `select deployment_generation from public.devices where uuid = ?::uuid`, device)
	}
	configuration := func() string {
		return value[string](t, client, `select coalesce(desired_configuration_uuid, applied_configuration_uuid)::text from public.devices where uuid = ?::uuid`, device)
	}
	applied := func() {
		t.Helper()
		report("device.applied.v1", map[string]any{"generation": generation(), "configuration_uuid": configuration()})
	}
	activation, command := deviceSchema(t, "v1/activation.schema.json"), deviceSchema(t, "v1/command.schema.json")
	activates := func(producer string) {
		t.Helper()
		messages := claimedMessages(t, client, "device.activate.v1")
		if len(messages) != 1 {
			t.Fatalf("a %s wrote %d activations", producer, len(messages))
		}
		tests.AssertConforms(t, activation, messages[0])
		if strings.Contains(messages[0], `"birth_metrics"`) {
			t.Errorf("a %s of a device that announces itself carries a stored birth", producer)
		}
	}

	ask(http.StatusOK, http.MethodPut, "/configuration", map[string]any{"draft_revision": revision(), "artifact_uuid": artifact, "candidate_uuid": source, "birth_revision": 1, "mappings": mappings})
	ask(http.StatusAccepted, http.MethodPost, "/activate", map[string]any{"draft_revision": revision()})
	activates("configure")
	first := configuration()
	applied()
	ask(http.StatusAccepted, http.MethodPost, "/activate", map[string]any{"draft_revision": revision(), "rollback_configuration_uuid": first})
	activates("rollback")
	applied()
	const stop, resume = "00000000-0000-4000-8000-0000000fc004", "00000000-0000-4000-8000-0000000fc005"
	ask(http.StatusAccepted, http.MethodPost, "/lifecycle", map[string]any{"operation_uuid": stop, "target_state": "inactive", "expected_generation": generation()})
	report("device.deactivated.v1", map[string]any{"generation": generation(), "operation_uuid": stop, "uncertain_command_uuids": []any{}})
	ask(http.StatusAccepted, http.MethodPost, "/lifecycle", map[string]any{"operation_uuid": resume, "target_state": "active", "expected_generation": generation()})
	activates("resume")
	applied()

	commanded := func(value int, want any) {
		t.Helper()
		messages := claimedMessages(t, client, "device.command.v1")
		if len(messages) != 1 {
			t.Fatalf("%d commands were written", len(messages))
		}
		var message struct {
			Payload json.RawMessage `json:"payload"`
		}
		json.Unmarshal([]byte(messages[0]), &message)
		tests.AssertConforms(t, command, string(message.Payload))
		var payload map[string]any
		json.Unmarshal(message.Payload, &payload)
		if payload["session_id"] != want || payload["generation"] != float64(generation()) || payload["value"] != float64(value) {
			t.Errorf("the command is %s", message.Payload)
		}
		report("command.status.v1", map[string]any{"command_uuid": payload["command_uuid"], "status": "observed"})
	}
	ask(http.StatusCreated, http.MethodPost, "/commands/send", map[string]any{"configuration_uuid": configuration(), "parameter_uuid": brightness, "idempotency_key": keptKey(41), "value": 8})
	commanded(8, "session-test")
	session = ""
	ask(http.StatusCreated, http.MethodPost, "/commands/send", map[string]any{"configuration_uuid": configuration(), "parameter_uuid": brightness, "idempotency_key": keptKey(42), "value": 9})
	commanded(9, nil)
}

// The activation of a device a data source feeds names its adapter and carries the
// source's stored birth (ADR-027), in the message and, while it is pending, in the
// runtime's state.
func Test_device_activation_of_an_adapter_fed_device_conforms_to_its_contract(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_URL": agreeingRuntime(t), "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken, "IOT_ADAPTERS_ENABLED": "true"})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-sources-activate.setup"))
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	example := tests.Recorded(t, "adapter-sources-activate.one")
	res := asha.Send(example.Request.Method, example.Request.Path, map[string]any{"name": "Meter 2", "device_uuid": "00000000-0000-4000-8000-0000000b1001"}, nil)
	if res.Status != http.StatusAccepted {
		t.Fatalf("the activation answered %d %s", res.Status, res.Body)
	}
	messages := claimedMessages(t, client, "device.activate.v1")
	if len(messages) != 1 {
		t.Fatalf("%d activations were written", len(messages))
	}
	tests.AssertConforms(t, deviceSchema(t, "v1/activation.schema.json"), messages[0])
	var message struct {
		Payload struct {
			DeviceUUID   string `json:"device_uuid"`
			BirthMetrics []struct {
				Name     string `json:"name"`
				Datatype string `json:"datatype"`
			} `json:"birth_metrics"`
			Definition struct {
				Adapter struct {
					InstallationUUID string `json:"installation_uuid"`
				} `json:"adapter"`
			} `json:"definition"`
		} `json:"payload"`
	}
	json.Unmarshal([]byte(messages[0]), &message)
	if len(message.Payload.BirthMetrics) == 0 {
		t.Errorf("the activation carries no birth: %s", messages[0])
	}
	if state := pendingBirth(t, client, message.Payload.DeviceUUID); state != len(message.Payload.BirthMetrics) {
		t.Errorf("the state carries %d metrics of the birth, not %d", state, len(message.Payload.BirthMetrics))
	}
	if got := value[string](t, client, `select i.uuid::text from public.device_installations i join public.devices d on d.id = i.device_id where d.uuid = ?::uuid and i.ended_at is null`,
		message.Payload.DeviceUUID); got != message.Payload.Definition.Adapter.InstallationUUID {
		t.Errorf("the definition names installation %q, not %s", message.Payload.Definition.Adapter.InstallationUUID, got)
	}
}

// pendingBirth is how many metrics of a stored birth the runtime's state carries for a
// device.
func pendingBirth(t *testing.T, client *laraveltest.Client, device string) int {
	t.Helper()
	exec(t, client, `update public.sparkplug_connections set password = (select password from public.sparkplug_connections where password like 'eyJ%' limit 1)`)
	res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/internal/devices/state", nil, asRuntime)
	if res.Status != http.StatusOK {
		t.Fatalf("the state answered %d %s", res.Status, res.Body)
	}
	var state struct {
		Devices []struct {
			UUID         string `json:"uuid"`
			BirthMetrics []any  `json:"birth_metrics"`
		} `json:"devices"`
	}
	if err := json.Unmarshal([]byte(res.Body), &state); err != nil {
		t.Fatal(err)
	}
	for _, found := range state.Devices {
		if found.UUID == device {
			return len(found.BirthMetrics)
		}
	}
	t.Fatalf("the state does not name device %s", device)

	return 0
}
