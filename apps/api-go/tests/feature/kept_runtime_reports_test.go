package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/laraveltest"

	"app/domain/devices"
	"app/tests"
)

// What the runtime reports, where the recorded cases (events.*) stop short.

func keepReports(t *testing.T) (*laraveltest.Client, func(status int, path string, body any) string) {
	t.Helper()
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	runtime := tests.NewBrowser(t, client.Client)

	return client, func(status int, path string, body any) string {
		t.Helper()
		res := runtime.Send(http.MethodPost, "/api/internal/devices/"+path, body, asRuntime)
		if res.Status != status {
			t.Fatalf("%s answered %d, not %d: %s", path, res.Status, status, res.Body)
		}

		return res.Body
	}
}

// A database that cannot answer partway through a batch: the runtime sends the whole
// batch again, so nothing of it may stay applied.
func Test_runtime_batch_is_rolled_back_whole_when_a_report_must_be_retried(t *testing.T) {
	client, report := keepReports(t)
	exec(t, client, `update public.sparkplug_connections set status = 'pending' where group_id = 'plant'`)
	online := func(uuid, group string) map[string]any {
		return map[string]any{"uuid": uuid, "type": "connection.presence.v1", "payload": map[string]any{
			"connection_uuid": value[string](t, client, `select uuid::text from public.sparkplug_connections where group_id = ?`, group), "presence": "online"}}
	}
	batch := map[string]any{"events": []any{heartbeatReport("00000000-0000-4000-8000-aaaa70000001"),
		online("00000000-0000-4000-8000-aaaa70000002", "plant"), online("00000000-0000-4000-8000-aaaa70000003", "yard")}}
	const left = `select (select count(*) from public.device_inbox) || ' ' || (select status from public.sparkplug_connections where group_id = 'plant')`
	before := value[string](t, client, left)

	// Somebody else holds the last report's connection for longer than this waits.
	ctx := t.Context()
	owner, err := pgx.Connect(ctx, tests.AdminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(context.Background())
	held, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := held.Exec(ctx, `select 1 from public.sparkplug_connections where group_id = 'yard' for update`); err != nil {
		t.Fatal(err)
	}
	exec(t, client, `set local lock_timeout = '100ms'`)
	report(http.StatusInternalServerError, "events/batch", batch)
	if after := value[string](t, client, left); after != before {
		t.Errorf("the refused batch left %s, not %s", after, before)
	}

	if err := held.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if body := report(http.StatusOK, "events/batch", batch); strings.Contains(body, "duplicate") || strings.Count(body, `"status":200`) != 3 {
		t.Errorf("the batch sent again answered %s", body)
	}
	if after := value[string](t, client, left); after == before {
		t.Errorf("the batch sent again left %s", after)
	}
}

// A cleanup that failed is counted for the platform's staff until one succeeds.
func Test_runtime_cleanup_failure_is_shown_until_a_cleanup_succeeds(t *testing.T) {
	client, report := keepReports(t)
	exec(t, client, recordedSQL(t, "retention.setup"))
	acme := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	mona := tests.NewBrowser(t, client.Client)
	mona.SignIn("manager@example.test")
	if res := mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, billingManagerSecret, 0)}, nil); res.Status != http.StatusOK {
		t.Fatalf("the code answered %d %s", res.Status, res.Body)
	}
	cleaned := func(n int, status, diagnostic string, rows, failures int) {
		t.Helper()
		report(http.StatusOK, "events", map[string]any{"uuid": fmt.Sprintf("00000000-0000-4000-8000-aaaa8%07d", n), "type": "retention.cleanup.v1",
			"payload": map[string]any{"organization_uuid": acme, "status": status, "diagnostic": diagnostic, "deleted_rows": rows}})
		res := mona.Send(http.MethodGet, "/api/v1/admin/organizations/"+acme+"/settings/telemetry-retention", nil, nil)
		var shown struct {
			Data struct {
				Failures int `json:"cleanup_failures"`
				Cleanup  struct {
					Status string `json:"status"`
					Rows   int    `json:"deleted_rows"`
				} `json:"cleanup"`
			} `json:"data"`
		}
		json.Unmarshal([]byte(res.Body), &shown)
		if res.Status != http.StatusOK || shown.Data.Failures != failures || shown.Data.Cleanup.Status != status || shown.Data.Cleanup.Rows != rows {
			t.Errorf("after a cleanup that is %s the retention answers %d %s", status, res.Status, res.Body)
		}
	}
	cleaned(1, "failed", "Storage unavailable", 0, 1)
	cleaned(2, "complete", "", 5, 0)
}

// An offline alert is recorded and shown, and tells nobody: no email, bell or push,
// and no event for the integrations (spec 018 FR-018).
func Test_runtime_offline_episode_notifies_nobody(t *testing.T) {
	client := tests.NewWithEnv(t, pushing)
	pushTo(t, client, "admin@example.test")
	acme := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	device := value[string](t, client, `select uuid::text from public.devices where code = 'pump-01' and organization_id = (select id from public.organizations where slug = 'acme-manufacturing')`)
	const sent = `select concat_ws(' ', (select count(*) from public.automation_alert_deliveries), (select count(*) from public.notifications),
		(select count(*) from public.notification_email_deliveries), (select count(*) from public.integration_events))`
	before := value[string](t, client, sent)
	runtime := tests.NewBrowser(t, client.Client)
	for n, transition := range []string{"opened", "cleared"} {
		payload := map[string]any{"organization_uuid": acme, "transition": transition, "at": fmt.Sprintf("2026-01-10T09:%d0:00Z", n+1), "episode": 1,
			"subject": map[string]any{"kind": "device", "device_uuid": device}, "affected_device_uuids": []any{device}, "cause": "missed_check_in",
			"offline_since": "2026-01-10T09:05:00Z", "offline_after_seconds": 600, "offline_after_automatic": true, "grace_seconds": 120}
		if res := runtime.Send(http.MethodPost, "/api/internal/devices/events", map[string]any{"uuid": fmt.Sprintf("00000000-0000-4000-8000-aaaa9%07d", n),
			"type": "device.connectivity.v1", "payload": payload}, asRuntime); res.Status != http.StatusOK {
			t.Fatalf("the episode's %s answered %d %s", transition, res.Status, res.Body)
		}
	}
	if alerts := value[int64](t, client, `select count(*) from public.automation_alerts where kind = 'device_offline' and episode_key = ? and cleared_at is not null`, "device:"+device+"#1"); alerts != 1 {
		t.Errorf("%d alerts were recorded", alerts)
	}
	if after := value[string](t, client, sent); after != before {
		t.Errorf("the episode sent %s, not %s", after, before)
	}
}

// A device taken off a geofence keeps its assignment until the runtime confirms the
// automation is off; the activation's history then still names both.
func Test_geofence_assignment_goes_only_after_its_deactivation_succeeded(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "fences.setup"))
	exec(t, client, `with assignment as (select a.*, d.uuid as device_uuid from public.geofence_assignments a join public.device_location_bindings b on b.id = a.device_location_binding_id
			join public.devices d on d.id = b.device_id where a.uuid = '00000000-0000-4000-8000-0000000f7a11'),
		batch as (insert into public.geofence_activation_batches (uuid, organization_id, geofence_id, geofence_revision, request_hash, status, created_at, updated_at)
			select '00000000-0000-4000-8000-0000000f7ae9', organization_id, geofence_id, 2, repeat('a', 64), 'pending', now(), now() from assignment returning id),
		deployment as (insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, status, definition, definition_hash, created_by, created_at)
			select '00000000-0000-4000-8000-0000000f7ae8', automation_workflow_id, 2, 1, 'inactive', 'pending', '{}', 'dock-hash', (select id from public.users where email = 'admin@example.test'), now() from assignment returning uuid)
		insert into public.geofence_activation_items (geofence_activation_batch_id, geofence_assignment_id, assignment_uuid, device_uuid, operation_uuid, target, status, created_at, updated_at)
			select batch.id, assignment.id, assignment.uuid, assignment.device_uuid, deployment.uuid, 'inactive', 'pending', now(), now() from assignment, batch, deployment`)
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	path := "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`) +
		"/geofences/00000000-0000-4000-8000-0000000f7a01/activations/00000000-0000-4000-8000-0000000f7ae9"
	device := value[string](t, client, `select device_uuid::text from public.geofence_activation_items where operation_uuid = '00000000-0000-4000-8000-0000000f7ae8'`)
	for _, step := range []struct {
		status string
		kept   int64
	}{{"pending", 1}, {"failed", 1}, {"succeeded", 0}, {"succeeded", 0}} {
		exec(t, client, `update public.automation_deployments set status = ? where uuid = '00000000-0000-4000-8000-0000000f7ae8'`, step.status)
		res := asha.Send(http.MethodGet, path, nil, nil)
		if res.Status != http.StatusOK || !strings.Contains(res.Body, `"assignment_uuid":"00000000-0000-4000-8000-0000000f7a11"`) || !strings.Contains(res.Body, `"device_uuid":"`+device+`"`) ||
			!strings.Contains(res.Body, `"status":"`+step.status+`"`) {
			t.Errorf("a deactivation that is %s answers %d %s", step.status, res.Status, res.Body)
		}
		if kept := value[int64](t, client, `select count(*) from public.geofence_assignments where uuid = '00000000-0000-4000-8000-0000000f7a11'`); kept != step.kept {
			t.Errorf("a deactivation that is %s leaves %d assignments", step.status, kept)
		}
	}
}

// A bulk onboarding run delivered twice by the queue onboards no source twice.
func Test_bulk_onboarding_run_delivered_twice_onboards_each_source_once(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"QUEUE_CONNECTION": "database", "DEVICE_RUNTIME_URL": agreeingRuntime(t), "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, recordedSQL(t, "bulk.setup"))
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	example := tests.Recorded(t, "bulk.store")
	if res := asha.Send(example.Request.Method, example.Request.Path, example.Request.Body, nil); res.Status != http.StatusAccepted {
		t.Fatalf("the run answered %d %s", res.Status, res.Body)
	}
	run := value[int64](t, client, `select id from public.device_bulk_onboardings where uuid = '00000000-0000-4000-8000-0000000f4501'`)
	const made = `select (select count(*) from public.devices) || ' ' || (select count(*) from public.device_outbox where type = 'device.activate.v1') || ' ' ||
		(select string_agg(status || coalesce(device_id::text, ''), ',' order by id) from public.device_bulk_onboarding_items)`
	before := value[string](t, client, made)
	if err := (devices.OnboardDiscoveredSources{Run: run}).Handle(client.Context()); err != nil {
		t.Fatal(err)
	}
	once := value[string](t, client, made)
	if once == before {
		t.Fatalf("the run onboarded nothing: %s", once)
	}
	if err := (devices.OnboardDiscoveredSources{Run: run}).Handle(client.Context()); err != nil {
		t.Fatal(err)
	}
	if twice := value[string](t, client, made); twice != once {
		t.Errorf("the run delivered again left %s, not %s", twice, once)
	}
}
