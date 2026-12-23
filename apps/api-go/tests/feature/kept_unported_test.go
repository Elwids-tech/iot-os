package feature_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// What this application answered as not available until the PHP one was retired.

const (
	pipeGateway    = "00000000-0000-4000-8000-0000000fa002"
	pipeConnection = "00000000-0000-4000-8000-0000000fa001"
	acmeMeter      = "00000000-0000-4000-8000-0000000fa011" // Acme's, behind the gateway
	harbourMeter   = "00000000-0000-4000-8000-0000000fa012" // Harbour's, behind Acme's gateway
	harbourShelf   = "00000000-0000-4000-8000-0000000fa013" // Harbour's, without a source
)

// hostedDevices is a gateway of Acme's with a device of Acme's and one of Harbour's behind it.
const hostedDevices = `
insert into public.sparkplug_connections (id, uuid, organization_id, name, group_id, host_id, username, password, status) values
	(880001, '00000000-0000-4000-8000-0000000fa001', 1, 'Plant broker', 'kept-plant', 'kept-plant-host', 'plant-kept', 'not read', 'ready');
insert into public.sparkplug_gateways (id, uuid, organization_id, sparkplug_connection_id, edge_node_id, name) values
	(880002, '00000000-0000-4000-8000-0000000fa002', 1, 880001, 'line-1', 'Line gateway');
insert into public.device_discovery_candidates (id, uuid, organization_id, sparkplug_gateway_id, source_device_id, metrics) values
	(880003, '00000000-0000-4000-8000-0000000fa003', 1, 880002, 'meter-1', '[]'), (880004, '00000000-0000-4000-8000-0000000fa004', 1, 880002, 'meter-2', '[]');
insert into public.devices (id, uuid, organization_id, code, name, lifecycle, device_discovery_candidate_id) values
	(880011, '00000000-0000-4000-8000-0000000fa011', 1, 'kept-y', 'Meter Y', 'active', 880003),
	(880012, '00000000-0000-4000-8000-0000000fa012', 2, 'kept-x', 'Meter X', 'active', 880004),
	(880013, '00000000-0000-4000-8000-0000000fa013', 2, 'kept-shelf', 'Shelf sensor', 'registered', null)`

// gatewayEpisode is an episode of the line gateway as the runtime writes it: the owner's
// own, or a hosted organization's, which names the pipe's organization.
func gatewayEpisode(uuid, organization, pipe, transition, at string, affected ...string) map[string]any {
	subject := map[string]any{"kind": "gateway", "device_uuid": nil, "connection_uuid": pipeConnection, "edge_node_id": "line-1", "adapter_uuid": nil}
	if pipe != "" {
		subject["pipe_organization_uuid"] = pipe
	}
	devices := []any{}
	for _, device := range affected {
		devices = append(devices, device)
	}

	return map[string]any{"uuid": uuid, "type": "device.connectivity.v1", "payload": map[string]any{
		"organization_uuid": organization, "subject": subject, "episode": 1, "transition": transition, "cause": "death_certificate",
		"offline_since": "2026-11-06T10:00:00Z", "at": at, "last_heard_at": "2026-11-06T09:59:58Z", "last_observed_at": nil,
		"offline_after_seconds": 900, "offline_after_automatic": false, "reporting_interval_seconds": nil, "poll_interval_seconds": nil,
		"grace_seconds": 120, "settings_generation": 0, "affected_device_uuids": devices, "stop_reason": nil,
	}}
}

// A gateway going offline tells its own organization about its devices, and an organization
// hosted behind it about its own: that one learns the gateway's name and nothing else.
func Test_kept_unported_AHostedGatewaysEpisodeIsTheHostedOrganizations(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, hostedDevices)
	exec(t, client, `update public.model_has_roles set role_id = (select id from public.roles where organization_id = 2 and name = 'organization-admin')
		where organization_id = 2 and model_id = 1`)
	acme, harbour := organizationUUID(t, client, "acme-manufacturing"), value[string](t, client, `select uuid::text from public.organizations where id = 2`)
	runtime := tests.NewBrowser(t, client.Client)
	send := func(event map[string]any) {
		t.Helper()
		if res := runtime.Send(http.MethodPost, "/api/internal/devices/events", event, asRuntime); res.Status != http.StatusOK || strings.TrimSpace(res.Body) != `{"ok":true}` {
			t.Fatalf("the episode answers %d %s", res.Status, res.Body)
		}
	}
	send(gatewayEpisode("00000000-0000-4000-8000-ffff00000401", acme, "", "opened", "2026-11-06T10:02:00Z", acmeMeter))
	send(gatewayEpisode("00000000-0000-4000-8000-ffff00000402", harbour, acme, "opened", "2026-11-06T10:02:00Z", harbourMeter))

	const alerts = `select string_agg(a.organization_id || ' ' || a.kind || ' ' || a.episode_key || ' ' || a.subject_gateway_id || ' ' ||
			(select string_agg(device_id::text, ',') from public.automation_alert_devices where automation_alert_id = a.id) || ' ' || coalesce(to_char(a.cleared_at at time zone 'UTC', 'HH24:MI'), 'open'), '; ' order by a.organization_id)
		from public.automation_alerts a where a.subject_gateway_id = 880002`
	own, hosted := "1 gateway_offline gateway:"+pipeConnection+"/line-1#1 880002 880011 open", "2 gateway_offline gateway:"+pipeConnection+"/line-1@"+harbour+"#1 880002 880012 "
	if left := value[string](t, client, alerts); left != own+"; "+hosted+"open" {
		t.Fatalf("the episodes left %s", left)
	}

	asha := signedInPerson(t, client, "admin@example.test")
	uuid := value[string](t, client, `select uuid::text from public.automation_alerts where organization_id = 2 and subject_gateway_id = 880002`)
	for _, path := range []string{"/alerts", "/alerts/" + uuid, "/devices/" + harbourMeter} {
		res := asha.Send(http.MethodGet, harbourManagedPath+path, nil, nil)
		if res.Status != http.StatusOK || !strings.Contains(res.Body, "Line gateway") {
			t.Errorf("%s answers %d %s", path, res.Status, res.Body)
		}
		for _, hidden := range []string{pipeGateway, pipeConnection, acmeMeter} {
			if strings.Contains(res.Body, hidden) {
				t.Errorf("%s shows %s of the gateway's organization", path, hidden)
			}
		}
	}
	if res := asha.Send(http.MethodGet, acmeManagedPath+"/alerts/"+uuid, nil, nil); res.Status != http.StatusNotFound {
		t.Errorf("the gateway's organization reads the hosted alert: %d", res.Status)
	}

	// Each episode clears in its own organization.
	send(gatewayEpisode("00000000-0000-4000-8000-ffff00000403", harbour, acme, "cleared", "2026-11-06T10:30:00Z", harbourMeter))
	if left := value[string](t, client, alerts); left != own+"; "+hosted+"10:30" {
		t.Errorf("clearing the hosted episode left %s", left)
	}
}

// An episode that names a gateway outside the billing account, or devices the gateway does
// not serve, is acknowledged and changes nothing.
func Test_kept_unported_AHostedEpisodeReachesNoOtherGateway(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, hostedDevices)
	acme, harbour, beacon := organizationUUID(t, client, "acme-manufacturing"), value[string](t, client, `select uuid::text from public.organizations where id = 2`), organizationUUID(t, client, "beacon-labs")
	runtime := tests.NewBrowser(t, client.Client)
	for i, one := range []struct {
		organization, pipe string
		affected           []string
	}{
		{harbour, beacon, []string{harbourMeter}},
		{harbour, "00000000-0000-4000-8000-00000000dead", []string{harbourMeter}},
		{harbour, acme, []string{harbourShelf}},
		{harbour, acme, []string{harbourMeter, harbourShelf}},
		{harbour, acme, nil},
		{harbour, harbour, []string{harbourMeter}},
		{harbour, acme, []string{acmeMeter}},
		{beacon, acme, []string{harbourMeter}},
	} {
		event := gatewayEpisode("00000000-0000-4000-8000-ffff0000041"+strconv.Itoa(i), one.organization, one.pipe, "opened", "2026-11-06T10:02:00Z", one.affected...)
		if res := runtime.Send(http.MethodPost, "/api/internal/devices/events", event, asRuntime); res.Status != http.StatusOK || !strings.Contains(res.Body, `"ignored":"unknown_reference"`) {
			t.Errorf("episode %d answers %d %s", i, res.Status, res.Body)
		}
	}
	if left := value[int64](t, client, `select count(*) from public.automation_alerts where subject_gateway_id = 880002`); left != 0 {
		t.Errorf("%d alerts were made", left)
	}
}

// Any ISO 8601 time is read. One that can't be read never will be, so its report is
// refused for good and the runtime does not send it for ever.
func Test_kept_unported_ATimeIsReadOrRefusedForGood(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, hostedDevices)
	acme, beacon := organizationUUID(t, client, "acme-manufacturing"), organizationUUID(t, client, "beacon-labs")
	runtime := tests.NewBrowser(t, client.Client)
	usage := func(uuid string, hour any) map[string]any {
		return map[string]any{"uuid": uuid, "type": "usage.data_points.v1", "payload": map[string]any{
			"schema_version": 1, "generated_at": "2026-10-10T10:00:00.123456789Z", "final_through": "2026-10-10T09:00Z",
			"buckets": []any{map[string]any{"organization_uuid": beacon, "hour": hour, "count": 5, "final": true}},
		}}
	}
	for i, one := range []struct {
		event   map[string]any
		status  int
		message string
	}{
		{usage("00000000-0000-4000-8000-ffff00000421", "2026-10-10 14:30:00+0530"), http.StatusOK, ""},
		{usage("00000000-0000-4000-8000-ffff00000422", "soon"), http.StatusUnprocessableEntity, "The usage.data_points.v1 payload is malformed: The buckets.0.hour field must be a valid date."},
		{usage("00000000-0000-4000-8000-ffff00000423", 1768036200), http.StatusUnprocessableEntity, "The usage.data_points.v1 payload is malformed: The buckets.0.hour field must be a valid date."},
		{gatewayEpisode("00000000-0000-4000-8000-ffff00000424", acme, "", "opened", "soon", acmeMeter), http.StatusUnprocessableEntity, "The runtime event payload is malformed."},
		{gatewayEpisode("00000000-0000-4000-8000-ffff00000425", acme, "", "opened", "2026-11-06T10:02:00", acmeMeter), http.StatusOK, ""},
	} {
		if res := runtime.Send(http.MethodPost, "/api/internal/devices/events", one.event, asRuntime); res.Status != one.status || !strings.Contains(res.Body, one.message) {
			t.Errorf("report %d answers %d %s", i, res.Status, res.Body)
		}
	}
	if left := value[string](t, client, `select (select string_agg(to_char(hour at time zone 'UTC', 'YYYY-MM-DD HH24:MI') || ' ' || count, ',') from public.billing_data_point_buckets) || '; ' ||
		(select string_agg(to_char(activated_at at time zone 'UTC', 'HH24:MI'), ',') from public.automation_alerts where subject_gateway_id = 880002) || '; ' || (select count(*) from public.device_inbox)`); left != "2026-10-10 09:00 5; 10:02; 2" {
		t.Errorf("the reports left %s", left)
	}
}

// evidenceClient is the deployment of assistant-messages.setup with a runtime that answers
// a timeline as told, the automation Pump watch deployed once, and Asha signed in.
func evidenceClient(t *testing.T, timeline *string) (*laraveltest.Client, func(request, execution string) (int, string), *[]string) {
	t.Helper()
	asked := &[]string{}
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Method+" "+r.URL.Path+" "+r.URL.Query().Get("evaluation_id"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, *timeline)
	}))
	t.Cleanup(runtime.Close)
	environment := map[string]string{"IOT_ADAPTERS_ENABLED": "false", "QUEUE_CONNECTION": "database", "DEVICE_RUNTIME_URL": runtime.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken}
	for name, value := range conversationsEnvironment {
		environment[name] = value
	}
	client := tests.NewWithEnv(t, environment)
	exec(t, client, recordedSQL(t, "assistant-messages.setup"))
	exec(t, client, `insert into public.automation_deployments (id, uuid, automation_workflow_id, generation, draft_revision, target, definition, status, created_at)
		select 880021, '00000000-0000-4000-8000-0000000fa021', id, 4, 3, 'active',
			'{"nodes":[{"id":"threshold","type":"compare.v1","config":{"operator":"gt","value":25}}],"edges":[],"bindings":[]}', 'succeeded', now()
		from public.automation_workflows where uuid = 'b5c0ffee-0000-4000-8000-00000000f201'`)
	device := value[string](t, client, `select uuid::text from public.devices where organization_id = 1 order by id limit 1`)
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")

	return client, func(request, execution string) (int, string) {
		res := asha.Send(http.MethodPost, acmeManagedPath+"/assistant/conversations/b5c0ffee-0000-4000-8000-0000000000c5/messages", map[string]any{
			"request_id": request, "text": "Why did it not fire?", "execution_id": execution, "execution_context": map[string]any{"outcome": "forged success"},
			"target": map[string]any{"name": "Pump watch", "draft_revision": 2, "workflow": map[string]any{
				"schema_version": "automation-workflow.v2", "uuid": "b5c0ffee-0000-4000-8000-00000000f201", "version_uuid": nil, "organization_uuid": nil,
				"bindings": []any{map[string]any{"role": "pump", "device_uuid": device}}, "edges": []any{},
				"nodes": []any{map[string]any{"id": "threshold", "type": "compare.v1", "config": map[string]any{"operator": "gt", "value": 99}}},
			}},
		}, nil)

		return res.Status, res.Body
	}, asked
}

// recordedEvaluation is evaluation 17 as the runtime answers it, of a deployment.
func recordedEvaluation(deployment, reason string) string {
	return `{"data":{"id":"17","operation_uuid":"` + deployment + `","at":"2026-12-22T09:00:00Z","source":null,"trigger":"timer","outcome":"evaluated",
		"intent_ids":["intent-1"],"trace_truncated":false,"trace":[{"node_id":"threshold","status":"not_matched","reason":"` + reason + `",
		"inputs":{"in":{"known":true,"value":20}},"outputs":{"out":{"known":true,"value":false}}}]}}`
}

const pumpDeployment = "00000000-0000-4000-8000-0000000fa021"

// A question about an execution is answered from what the runtime recorded and the version
// that ran, kept with the reply: not from what the browser says of it, nor the draft.
func Test_kept_unported_AMessageKeepsTheExecutionItCites(t *testing.T) {
	timeline := recordedEvaluation(pumpDeployment, "Condition is false.")
	client, ask, asked := evidenceClient(t, &timeline)
	const request = "b5c0ffee-0000-4000-8000-000000000502"
	status, body := ask(request, "17")
	if status != http.StatusAccepted {
		t.Fatalf("the message answers %d %s", status, body)
	}
	var sent struct {
		Data struct {
			ID        string `json:"id"`
			Execution struct {
				EvaluationID  string `json:"evaluation_id"`
				Generation    int    `json:"generation"`
				DraftRevision int    `json:"draft_revision"`
				Steps         []struct {
					NodeID   string `json:"node_id"`
					NodeType string `json:"node_type"`
				} `json:"steps"`
				Actions []struct {
					ID string `json:"id"`
				} `json:"actions"`
			} `json:"execution"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &sent); err != nil {
		t.Fatal(err)
	}
	cited := sent.Data.Execution
	if cited.EvaluationID != "17" || cited.Generation != 4 || cited.DraftRevision != 3 || len(cited.Steps) != 1 || cited.Steps[0].NodeID != "threshold" ||
		cited.Steps[0].NodeType != "compare.v1" || len(cited.Actions) != 1 || cited.Actions[0].ID != "intent-1" {
		t.Errorf("the reply cites %s", body)
	}
	kept := value[string](t, client, `select concat_ws(' | ', e->>'workflow_name', e->'evaluation'->>'citation', e->'evaluation'->'trace'->0->>'citation', e->'evaluation'->'trace'->0->'config'->>'value',
		e->'evaluation'->'actions'->0->>'citation', e->'evaluation'->'actions'->0->>'status', e::text like '%forged%')
		from (select execution_context::jsonb as e from public.assistant_runs) run`)
	if name := value[string](t, client, `select name from public.automation_workflows where uuid = 'b5c0ffee-0000-4000-8000-00000000f201'`); kept != name+" | [evaluation] | [step:1] | 25 | [action:1] | awaiting_dispatch | f" {
		t.Errorf("the evidence kept is %s", kept)
	}

	// The same request is the same reply, whatever it cites now.
	if status, body := ask(request, "999"); status != http.StatusAccepted || !strings.Contains(body, sent.Data.ID) || !strings.Contains(body, `"evaluation_id":"17"`) {
		t.Errorf("the same request answers %d %s", status, body)
	}
	if strings.Join(*asked, ",") != "GET /internal/dag/timeline 17" {
		t.Errorf("the runtime was asked %v", *asked)
	}
}

// An execution of a version this automation never had, one too long to show whole, and no
// execution at all are refused, and no reply is queued or paid for.
func Test_kept_unported_AMessageCitingWhatCannotBeShownIsRefused(t *testing.T) {
	timeline := ""
	client, ask, _ := evidenceClient(t, &timeline)
	for i, one := range []struct {
		timeline, execution string
		status              int
		message             string
	}{
		{recordedEvaluation("00000000-0000-4000-8000-00000000dead", "Condition is false."), "17", http.StatusNotFound, "Deployment history is unavailable."},
		{recordedEvaluation(pumpDeployment, strings.Repeat("x", 60000)), "17", http.StatusUnprocessableEntity, "This execution contains too much evidence for the assistant. Inspect its node decisions in the timeline."},
		{recordedEvaluation(pumpDeployment, "Condition is false."), "-1", http.StatusUnprocessableEntity, "must be at least 1"},
	} {
		timeline = one.timeline
		if status, body := ask("b5c0ffee-0000-4000-8000-00000000060"+strconv.Itoa(i), one.execution); status != one.status || !strings.Contains(body, one.message) {
			t.Errorf("message %d answers %d %s", i, status, body)
		}
	}
	if left := value[string](t, client, `select (select count(*) from public.assistant_runs) || ' ' || (select count(*) from api_go.jobs where queue = 'assistant') || ' ' ||
		(select coalesce(sum(reserved_usd), 0)::float8 from public.assistant_budgets where day = current_date)`); left != "0 0 0" {
		t.Errorf("the refused messages left %s", left)
	}
}

// A first activation the runtime refuses gives its place in the device limit back. A
// refused reconfiguration keeps it, and a device that could not be stopped takes it back.
func Test_kept_unported_ARefusedActivationGivesItsPlaceBack(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	runtime := tests.NewBrowser(t, client.Client)
	acme := organizationUUID(t, client, "acme-manufacturing")
	for i, one := range []struct {
		name, lifecycle, target string
		placed, keeps           bool
	}{
		{"a first activation", "registered", "active", true, false},
		{"a reconfiguration", "active", "active", true, true},
		{"a deactivation", "active", "inactive", false, true},
	} {
		id, device, operation := 880031+i, "00000000-0000-4000-8000-0000000fa03"+strconv.Itoa(1+i), "00000000-0000-4000-8000-0000000fa04"+strconv.Itoa(1+i)
		exec(t, client, `insert into public.devices (id, uuid, organization_id, code, name, lifecycle, deployment_status, deployment_generation, limit_place_at)
			values (?, ?::uuid, 1, ?, 'Meter', ?, 'pending', 1, case when ? then now() end)`, id, device, "kept-"+strconv.Itoa(id), one.lifecycle, one.placed)
		exec(t, client, `insert into public.device_operations (uuid, device_id, target_state, kind, expected_generation, generation, outstanding_key, created_at)
			values (?::uuid, ?, ?, 'configuration', 0, 1, ?, now())`, operation, id, one.target, "device:"+strconv.Itoa(id))
		res := runtime.Send(http.MethodPost, "/api/internal/devices/events", map[string]any{"uuid": "00000000-0000-4000-8000-ffff0000043" + strconv.Itoa(i), "type": "device.failed.v1", "payload": map[string]any{
			"organization_uuid": acme, "device_uuid": device, "operation_uuid": operation, "generation": 1, "diagnostic": "The runtime refused it."}}, asRuntime)
		if res.Status != http.StatusOK || strings.Contains(res.Body, "stale") {
			t.Fatalf("%s: the report answers %d %s", one.name, res.Status, res.Body)
		}
		if left := value[string](t, client, `select (limit_place_at is not null)::text || ' ' || lifecycle || ' ' || deployment_status from public.devices where id = ?`, id); left != strconv.FormatBool(one.keeps)+" "+one.lifecycle+" failed" {
			t.Errorf("%s left %s", one.name, left)
		}
	}
}

// A trial started or moved onto a plan the account's running devices already fill, or
// nearly, tells the owners at once, once per threshold.
func Test_kept_unported_ATrialOntoAFullPlanWarnsTheOwners(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `update public.devices set limit_place_at = null where organization_id in (select id from public.organizations where billing_account_id = `+beaconAccount+`)`)
	exec(t, client, `insert into public.devices (uuid, organization_id, code, name, lifecycle, limit_place_at)
		select gen_random_uuid(), 3, 'kept-place-' || n, 'Meter ' || n, 'active', now() from generate_series(1, 4) n`)
	exec(t, client, `insert into public.billing_account_owners (billing_account_id, user_id, created_at) values (`+beaconAccount+`, 1, now())`)
	exec(t, client, `insert into public.billing_plans (id, uuid, name, created_at, updated_at) values (77005, '00000000-0000-4000-8000-000000077005', 'Five', now(), now()), (77004, '00000000-0000-4000-8000-000000077004', 'Four', now(), now())`)
	exec(t, client, `insert into public.billing_plan_allowances (billing_plan_id, kind, value) values (77005, 'devices', 5), (77004, 'devices', 4)`)
	month := client.Now().UTC().Format("2006-01")
	trial := "/api/v1/admin/billing-accounts/" + value[string](t, client, `select uuid::text from public.billing_accounts where id = `+beaconAccount) + "/trial"
	mona := managerIn(t, client)
	notices := func() string {
		return value[string](t, client, `select coalesce(string_agg(key, ',' order by key), 'none') from public.billing_notices where billing_account_id = `+beaconAccount+` and key like 'devices:%'`)
	}
	if before := notices(); before != "none" {
		t.Fatalf("the owners were told %s before", before)
	}
	for _, one := range []struct{ method, plan, told string }{
		{http.MethodPost, "00000000-0000-4000-8000-000000077005", "devices:" + month + ":80"},
		{http.MethodPatch, "00000000-0000-4000-8000-000000077004", "devices:" + month + ":100,devices:" + month + ":80"},
	} {
		res := mona.Send(one.method, trial, map[string]any{"plan_uuid": one.plan, "ends_at": client.Now().UTC().Add(20 * 24 * time.Hour).Format(time.RFC3339)}, nil)
		if res.Status != http.StatusOK {
			t.Fatalf("%s the trial answers %d %s", one.method, res.Status, res.Body)
		}
		if told := notices(); told != one.told {
			t.Errorf("after %s the owners were told %s", one.method, told)
		}
	}
}
