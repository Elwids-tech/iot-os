package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// What the runtime reports (spec 041, T064): every report the PHP application was sent,
// in the order it was sent them, and then what they left behind.
func Test_internal_devices_events(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "events.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "events.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 60 {
		t.Fatalf("only %d reports were recorded", len(order))
	}

	runtime := tests.NewBrowser(t, client.Client)
	for _, name := range order {
		runtime.Replay(name)
	}
	organizationEffects(t, client, "events.effects")

	// A failed stop gives the device its place back, which a later phase ports: the
	// report is refused whole, to be sent again, and nothing of it is kept.
	kept := tests.Recorded(t, "events.failed.kept")
	var report map[string]any
	if err := json.Unmarshal(kept.Request.Body, &report); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]any{
		"/api/internal/devices/events":       report,
		"/api/internal/devices/events/batch": map[string]any{"events": []any{heartbeatReport("00000000-0000-4000-8000-ffff00000001"), report}},
	} {
		res := runtime.Send(http.MethodPost, path, body, asRuntime)
		if res.Status != http.StatusNotImplemented || !strings.Contains(res.Body, "a device taking its place back") {
			t.Errorf("%s answers a failed stop with %d %s", path, res.Status, res.Body)
		}
	}
	if left := value[int64](t, client, `select count(*) from public.device_inbox where uuid in (?, '00000000-0000-4000-8000-ffff00000001')`, report["uuid"]); left != 0 {
		t.Errorf("a refused report left %d rows in the inbox", left)
	}
	organizationEffects(t, client, "events.effects")
}

func heartbeatReport(uuid string) map[string]any {
	return map[string]any{"uuid": uuid, "type": "runtime.heartbeat.v1", "payload": map[string]any{"at": "2026-01-10T09:00:00Z"}}
}

// What the runtime reports of automations (spec 041, T062): intents, the answers to
// deployments, suspended executions, transitions and geofence memberships, every one
// the PHP application was sent, in its order, and then what they left behind.
func Test_internal_devices_workflow_reports(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "workflows.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "workflows.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 40 {
		t.Fatalf("only %d reports were recorded", len(order))
	}

	runtime := tests.NewBrowser(t, client.Client)
	for _, name := range order {
		runtime.Replay(name)
	}
	organizationEffects(t, client, "workflows.effects")

	// Sent again, every report is a duplicate and changes nothing.
	for _, name := range order {
		var report map[string]any
		if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &report); err != nil {
			t.Fatal(err)
		}
		if _, isBatch := report["events"]; isBatch {
			continue
		}
		runtime.Send(http.MethodPost, "/api/internal/devices/events", report, asRuntime)
	}
	organizationEffects(t, client, "workflows.effects")
}

// A transition that owes people a notification is held whole until the alerts worker
// is ported: the runtime sends it again, and nothing of it is kept meanwhile.
func Test_internal_devices_workflow_reports_hold_notifications(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "workflows.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	exec(t, client, `update public.automation_workflows set notification_settings = json_build_object('enabled', true, 'recipient_ids', json_build_array((select min(id) from public.users)))
		where uuid = '00000000-0000-4000-8000-0000000f0001'`)
	var report map[string]any
	if err := json.Unmarshal(tests.Recorded(t, "events.transition.activated").Request.Body, &report); err != nil {
		t.Fatal(err)
	}
	runtime := tests.NewBrowser(t, client.Client)
	for path, body := range map[string]any{
		"/api/internal/devices/events":       report,
		"/api/internal/devices/events/batch": map[string]any{"events": []any{heartbeatReport("00000000-0000-4000-8000-ffff00000001"), report}},
	} {
		res := runtime.Send(http.MethodPost, path, body, asRuntime)
		if res.Status != http.StatusNotImplemented || !strings.Contains(res.Body, "an alert's notifications") {
			t.Errorf("%s answers %d %s", path, res.Status, res.Body)
		}
	}
	if left := value[string](t, client, `select (select count(*) from public.device_inbox) || ' ' || (select count(*) from public.automation_alerts where automation_workflow_id is not null)
		|| ' ' || (select count(*) from public.automation_transitions)`); left != "0 0 0" {
		t.Errorf("the held report left %s", left)
	}

	// Its clear owes nobody anything unless they asked to hear of clears.
	report["uuid"] = "00000000-0000-4000-8000-ffff00000002"
	report["payload"].(map[string]any)["transition"].(map[string]any)["type"] = "cleared"
	if res := runtime.Send(http.MethodPost, "/api/internal/devices/events", report, asRuntime); res.Status != http.StatusOK {
		t.Errorf("a clear nobody hears of answers %d %s", res.Status, res.Body)
	}
}

// A command to an override point and the answer a device move waits for belong to
// later phases: the report is refused whole and leaves the command and the operation
// as they were, for the runtime to send again.
func Test_internal_devices_events_refuse_overrides_and_moves(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "events.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	exec(t, client, `insert into public.overrides (uuid, organization_id, device_id, parameter_uuid, parameter_key, value, automatic, started_at)
		select gen_random_uuid(), d.organization_id, d.id, c.parameter_uuid, 'setpoint', '1', '0', now()
		  from public.device_commands c join public.devices d on d.id = c.device_id where c.uuid = '00000000-0000-4000-8000-0000000e00e1'`)
	exec(t, client, `with moved as (
		insert into public.device_moves (uuid, operation_uuid, request_hash, source_organization_id, target_organization_id, billing_account_id, mover_id, origin, status, review, confirmed_at)
		select gen_random_uuid(), gen_random_uuid(), repeat('a', 64), d.organization_id, d.organization_id, o.billing_account_id, (select min(id) from public.users), 'devices', 'stopping', '{}', now()
		  from public.devices d join public.organizations o on o.id = d.organization_id where d.uuid = '00000000-0000-4000-8000-0000000e00d2'
		returning id)
		insert into public.device_move_devices (device_move_id, predecessor_device_id, successor_device_id, name, code, was_active, arrives_active, state)
		select moved.id, d.id, d.id, d.name, d.code, true, true, 'moved' from moved, public.devices d where d.uuid = '00000000-0000-4000-8000-0000000e00d2'`)

	runtime := tests.NewBrowser(t, client.Client)
	for name, part := range map[string]string{
		"events.command.observed": "a command to a device collected from a building's server",
		"events.applied":          "a device move",
	} {
		var report map[string]any
		if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &report); err != nil {
			t.Fatal(err)
		}
		res := runtime.Send(http.MethodPost, "/api/internal/devices/events", report, asRuntime)
		if res.Status != http.StatusNotImplemented || !strings.Contains(res.Body, part) {
			t.Errorf("%s answers %d %s", name, res.Status, res.Body)
		}
	}
	if left := value[string](t, client, `select (select status from public.device_commands where uuid = '00000000-0000-4000-8000-0000000e00e1') || ' ' ||
		(select status from public.device_operations where uuid = '00000000-0000-4000-8000-0000000e00f2') || ' ' || (select count(*) from public.device_inbox)`); left != "pending pending 0" && left != "sent pending 0" {
		t.Errorf("the refused reports left %s", left)
	}
}

// A full batch has more fields than a form may: the runtime's JSON is not held to the
// form's limit, as it is not in the PHP application, which would otherwise answer 413
// and make the runtime give the batch up.
func Test_internal_devices_events_take_a_full_batch(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	runtime := tests.NewBrowser(t, client.Client)
	events := make([]any, 0, 500)
	for i := range 500 {
		events = append(events, map[string]any{"uuid": fmt.Sprintf("00000000-0000-4000-8000-ffff1%07d", i), "type": "device.presence.v1", "payload": map[string]any{
			"device_uuid": "00000000-0000-4000-8000-00000000dead", "organization_uuid": "00000000-0000-4000-8000-00000000dead", "presence": "online",
			"generation": 1, "configuration_uuid": nil, "last_seen_at": "2026-01-10T09:00:00Z", "diagnostic": strings.Repeat("x", 4000),
		}})
	}
	res := runtime.Send(http.MethodPost, "/api/internal/devices/events/batch", map[string]any{"events": events}, asRuntime)
	if res.Status != http.StatusOK || strings.Count(res.Body, `"ignored":"unknown_reference"`) != 500 {
		t.Fatalf("a full batch answers %d %.300s", res.Status, res.Body)
	}
}

// Usage that owes its account's owners an email at 80% of the allowance, and a hosted
// gateway's episode, belong to later phases: both are held whole.
func Test_internal_devices_events_refuse_threshold_emails_and_hosted_gateways(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, `insert into public.billing_allowance_overrides (billing_account_id, kind, value, note)
		select billing_account_id, 'data_points', 100, 'Tested.' from public.organizations where slug = 'acme-manufacturing'`)
	acme := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	runtime := tests.NewBrowser(t, client.Client)
	usage := func(uuid string, count int) map[string]any {
		return map[string]any{"uuid": uuid, "type": "usage.data_points.v1", "payload": map[string]any{
			"schema_version": 1, "generated_at": "2026-01-10T10:05:00Z", "final_through": "2026-01-10T09:00:00Z",
			"buckets": []any{map[string]any{"organization_uuid": acme, "hour": "2026-01-10T09:00:00Z", "count": count, "final": true}},
		}}
	}
	// Below 80% it is counted.
	if res := runtime.Send(http.MethodPost, "/api/internal/devices/events", usage("00000000-0000-4000-8000-ffff00000011", 79), asRuntime); res.Status != http.StatusOK {
		t.Fatalf("usage below the threshold answers %d %s", res.Status, res.Body)
	}
	for name, report := range map[string]map[string]any{
		"a usage threshold email": usage("00000000-0000-4000-8000-ffff00000012", 80),
		"a hosted gateway's episode": {"uuid": "00000000-0000-4000-8000-ffff00000013", "type": "device.connectivity.v1", "payload": map[string]any{
			"organization_uuid": acme, "transition": "opened", "at": "2026-01-10T09:10:00Z", "episode": 1, "affected_device_uuids": []any{},
			"subject": map[string]any{"kind": "gateway", "connection_uuid": "00000000-0000-4000-8000-0000000e00c1", "edge_node_id": "evt-edge", "pipe_organization_uuid": acme},
		}},
	} {
		res := runtime.Send(http.MethodPost, "/api/internal/devices/events", report, asRuntime)
		if res.Status != http.StatusNotImplemented || !strings.Contains(res.Body, name) {
			t.Errorf("%s answers %d %s", name, res.Status, res.Body)
		}
	}
	if left := value[string](t, client, `select (select count from public.billing_usage) || ' ' || (select count(*) from public.device_inbox) || ' ' ||
		(select count(*) from public.automation_alerts where episode_key like 'gateway:%@%')`); left != "79 1 0" {
		t.Errorf("the refused reports left %s", left)
	}
}

// A count for the month that is running is held against the account's allowance now,
// and what goes past it is overage.
func Test_internal_devices_events_count_this_month(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, `insert into public.billing_allowance_overrides (billing_account_id, kind, value, note)
		select billing_account_id, 'data_points', 10, 'Tested.' from public.organizations where slug = 'beacon-labs'`)
	beacon := value[string](t, client, `select uuid::text from public.organizations where slug = 'beacon-labs'`)
	hour := time.Now().UTC().Truncate(time.Hour).Format(time.RFC3339)
	runtime := tests.NewBrowser(t, client.Client)
	res := runtime.Send(http.MethodPost, "/api/internal/devices/events", map[string]any{"uuid": "00000000-0000-4000-8000-ffff00000021", "type": "usage.data_points.v1", "payload": map[string]any{
		"schema_version": 1, "generated_at": time.Now().UTC().Add(time.Hour).Format(time.RFC3339), "final_through": hour,
		"buckets": []any{map[string]any{"organization_uuid": beacon, "hour": hour, "count": 25, "final": false}},
	}}, asRuntime)
	if res.Status != http.StatusOK {
		t.Fatalf("this month's usage answers %d %s", res.Status, res.Body)
	}
	if left := value[string](t, client, `select (select count || '/' || overage from public.billing_usage where month = date_trunc('month', now() at time zone 'UTC')::date) || ' ' ||
		(select quantity from public.billing_overage) || ' ' || (select reported_at <= now() from public.billing_usage_watermarks)`); left != "25/15 15 true" {
		t.Errorf("this month's usage left %s", left)
	}
}
