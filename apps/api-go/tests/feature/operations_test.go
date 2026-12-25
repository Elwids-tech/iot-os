package feature_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"app/support/operations"
	"app/tests"
)

// Worker heartbeats (spec 041, T049): the row the PHP application's
// Operations::heartbeat writes, read by the operations metrics.
func TestAWorkerBeatsUnderItsNameWhileOperationsAreOn(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_OPS_ENABLED": "true", "IOT_WORKER_NAME": "go-test-alerts"})
	ctx := client.Context()

	if err := operations.Heartbeat(ctx, ""); err != nil {
		t.Fatal(err)
	}
	seen := value[int64](t, client, `select seen_at from public.operation_heartbeats where name = 'go-test-alerts'`)
	if now := client.Now().Unix(); seen < now-5 || seen > now+1 {
		t.Errorf("seen at %d, now %d", seen, now)
	}

	// At most every 15 seconds.
	exec(t, client, `update public.operation_heartbeats set seen_at = 1 where name = 'go-test-alerts'`)
	if err := operations.Heartbeat(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if again := value[int64](t, client, `select seen_at from public.operation_heartbeats where name = 'go-test-alerts'`); again != 1 {
		t.Errorf("beat again within 15 seconds (%d)", again)
	}

	// The scheduler beats under its own name.
	if err := operations.Scheduler(ctx); err != nil {
		t.Fatal(err)
	}
	if !value[bool](t, client, `select exists (select 1 from public.operation_heartbeats where name = 'scheduler')`) {
		t.Error("the scheduler did not beat")
	}
}

func TestNothingBeatsWhileOperationsAreOff(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_OPS_ENABLED": "false", "IOT_WORKER_NAME": "go-test-off"})
	if err := operations.Heartbeat(client.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if value[bool](t, client, `select exists (select 1 from public.operation_heartbeats where name = 'go-test-off')`) {
		t.Error("a worker beat with operations off")
	}
}

// The readiness probe and the metrics (spec 041, Part 15a): both off unless operations
// are on; the metrics only for the bearer of their token.
func TestTheOperationsEndpointsAreOffUnlessOperationsAreOn(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_OPS_ENABLED": "false", "IOT_METRICS_TOKEN": metricsToken})
	browser := tests.NewBrowser(t, client.Client)
	if res := browser.Send("GET", "/health/ready", nil, map[string]string{}); res.Status != 404 {
		t.Errorf("readiness answered %d with operations off", res.Status)
	}
	if res := browser.Send("GET", "/internal/ops/metrics", nil, map[string]string{"Authorization": "Bearer " + metricsToken}); res.Status != 403 {
		t.Errorf("the metrics answered %d with operations off", res.Status)
	}
}

const metricsToken = "metrics-token-for-the-go-tests-000000000001"

// A run the runtime suspended counts while its automation still holds it as applied, and
// no longer once the automation is turned off or archived, whatever is asked for after.
func TestASuspendedAutomationCountsUntilItIsTurnedOff(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_OPS_ENABLED": "true", "IOT_METRICS_TOKEN": metricsToken})
	browser := tests.NewBrowser(t, client.Client)
	suspended := func() string {
		t.Helper()
		res := browser.Send("GET", "/internal/ops/metrics", nil, map[string]string{"Authorization": "Bearer " + metricsToken})
		if res.Status != 200 {
			t.Fatalf("metrics: %d %s", res.Status, res.Body)
		}
		for _, line := range strings.Split(res.Body, "\n") {
			if count, found := strings.CutPrefix(line, "iot_dag_suspended "); found {
				return count
			}
		}
		t.Fatal("iot_dag_suspended is not reported")
		return ""
	}
	const workflow, operation = "00000000-0000-4000-8000-0000000d0001", "00000000-0000-4000-8000-0000000d0002"
	exec(t, client, `delete from device_runtime.dag_intents`)
	exec(t, client, `delete from device_runtime.dag_executions`)
	exec(t, client, `insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, deployment_status, desired_deployment_uuid, applied_deployment_uuid)
		select '`+workflow+`', min(id), 'Watch', '{}', '{}', repeat('b', 64), 'applied', '`+operation+`', '`+operation+`' from public.organizations`)
	exec(t, client, `insert into device_runtime.dag_executions (operation_uuid, workflow_uuid, organization_uuid, definition, definition_hash, state, started_at, updated_at)
		select '`+operation+`', '`+workflow+`', o.uuid, '{}', repeat('b', 64), '{}', now(), now() from public.organizations o order by o.id limit 1`)

	for _, step := range []struct{ name, change, want string }{
		{"running", ``, "0"},
		{"suspended", `update device_runtime.dag_executions set enabled = false, stopped_reason = 'binding_changed: power'`, "1"},
		{"turning off, not yet confirmed", `update public.automation_workflows set desired_deployment_uuid = null where uuid = '` + workflow + `'`, "1"},
		{"turned off", `update public.automation_workflows set applied_deployment_uuid = null, deployment_status = 'inactive' where uuid = '` + workflow + `'`, "0"},
		{"a later activation failed", `update public.automation_workflows set deployment_status = 'failed' where uuid = '` + workflow + `'`, "0"},
	} {
		if step.change != "" {
			exec(t, client, step.change)
		}
		if got := suspended(); got != step.want {
			t.Errorf("%s: %s suspended, want %s", step.name, got, step.want)
		}
	}
}

func TestReadinessAsksTheRuntime(t *testing.T) {
	ready := true
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health/ready" && ready {
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(503)
	}))
	defer runtime.Close()
	client := tests.NewWithEnv(t, map[string]string{"IOT_OPS_ENABLED": "true", "DEVICE_RUNTIME_URL": runtime.URL})
	browser := tests.NewBrowser(t, client.Client)
	// Not ready on a database the PHP application owns, whatever the runtime says.
	if res := browser.Send("GET", "/health/ready", nil, map[string]string{}); res.Status != 503 || res.Body != `{"ok":false}` {
		t.Errorf("ready on the PHP application's database: %d %s", res.Status, res.Body)
	}
	ownedByGo(t, client)
	if res := browser.Send("GET", "/health/ready", nil, map[string]string{}); res.Status != 200 || res.Body != `{"ok":true}` {
		t.Errorf("ready: %d %s", res.Status, res.Body)
	}
	ready = false
	if res := browser.Send("GET", "/health/ready", nil, map[string]string{}); res.Status != 503 || res.Body != `{"ok":false}` {
		t.Errorf("runtime not ready: %d %s", res.Status, res.Body)
	}
}

func TestTheMetricsCountRequestsQueuesAndWorkers(t *testing.T) {
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/dag/health" && r.Header.Get("Authorization") == "Bearer runtime-token-for-the-go-tests-0000000001" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"consumer_healthy":true}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer runtime.Close()
	client := tests.NewWithEnv(t, map[string]string{"IOT_OPS_ENABLED": "true", "IOT_METRICS_TOKEN": metricsToken, "IOT_OPS_WORKERS": "alerts,scheduler,nobody",
		"IOT_OPS_EXPECTED_SIMULATORS": "3", "DEVICE_RUNTIME_URL": runtime.URL, "DEVICE_RUNTIME_TOKEN": "runtime-token-for-the-go-tests-0000000001"})
	exec(t, client, `delete from public.operation_http_buckets`)
	exec(t, client, `insert into public.operation_heartbeats (name, seen_at) values ('alerts', 1700000000) on conflict (name) do update set seen_at = excluded.seen_at`)
	exec(t, client, `insert into api_go.jobs (queue, payload, attempts, available_at, created_at) values ('alerts', '{}', 0, now(), now() - interval '90 seconds')`)
	browser := tests.NewBrowser(t, client.Client)

	for _, token := range []string{"", "Bearer wrong", "Bearer " + metricsToken[:31]} {
		if res := browser.Send("GET", "/internal/ops/metrics", nil, map[string]string{"Authorization": token}); res.Status != 403 {
			t.Errorf("the metrics answered %d to %q", res.Status, token)
		}
	}
	// Counted: a refusal under /api. Not counted: the probes and the metrics themselves.
	// A caller's request ID is never kept.
	refused := browser.Send("GET", "/api/v1/me", nil, map[string]string{"Accept": "application/json", "X-Request-Id": "callers-own-id-0001"})
	if id := refused.Header.Get("X-Request-ID"); id == "" || id == "callers-own-id-0001" {
		t.Errorf("the request ID is %q", id)
	}
	browser.Send("GET", "/up", nil, map[string]string{})

	res := browser.Send("GET", "/internal/ops/metrics", nil, map[string]string{"Authorization": "Bearer " + metricsToken})
	if res.Status != 200 || res.Header.Get("Content-Type") != "text/plain; version=0.0.4" {
		t.Fatalf("metrics: %d %s\n%s", res.Status, res.Header.Get("Content-Type"), res.Body)
	}
	lines := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(res.Body, "\n"), "\n") {
		name, value, _ := strings.Cut(line, " ")
		lines[name] = value
	}
	class := strconv.Itoa(refused.Status/100) + "xx"
	for name, want := range map[string]string{
		`iot_http_requests_window{status_class="` + class + `"}`:     "1",
		`iot_http_requests_window{status_class="5xx"}`:               "0",
		`iot_queue_depth{queue="alerts"}`:                            "1",
		`iot_worker_heartbeat_timestamp_seconds{worker="alerts"}`:    "1700000000",
		`iot_worker_heartbeat_timestamp_seconds{worker="scheduler"}`: "0",
		`iot_simulator_expected_devices`:                             "3",
		`iot_dag_consumer_healthy`:                                   "1",
		`iot_nats_monitor_up`:                                        "0",
		`iot_assistant_enabled`:                                      "0",
	} {
		if lines[name] != want {
			t.Errorf("%s is %q, want %q", name, lines[name], want)
		}
	}
	if _, reported := lines[`iot_worker_heartbeat_timestamp_seconds{worker="nobody"}`]; reported {
		t.Error("a worker that is not one of the known ones was reported")
	}
	if oldest, _ := strconv.Atoi(lines[`iot_queue_oldest_seconds{queue="alerts"}`]); oldest < 89 || oldest > 120 {
		t.Errorf("the oldest alerts job is %d seconds old", oldest)
	}
	for _, name := range []string{"iot_failed_jobs", "iot_device_outbox_pending", "iot_postgres_connections", `iot_runtime_outbox_pending{stream="outbox"}`, "iot_dag_suspended", "iot_observations_newest_received_timestamp_seconds"} {
		if _, reported := lines[name]; !reported {
			t.Errorf("%s is not reported", name)
		}
	}
}
