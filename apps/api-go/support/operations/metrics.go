package operations

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/build"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/settings"
)

// The operations endpoints (routes/web.php in the PHP application): the readiness
// probe the stack's load balancer reads and the metrics Prometheus scrapes, both off
// unless IOT_OPS_ENABLED is on.

// natsMonitor is where the metrics read JetStream's state, as in PHP.
var natsMonitor = "http://nats:8222/jsz"

// Ready answers GET /health/ready: this build owns the database, the database answers
// and the device runtime is ready.
func Ready(r *web.Request) *web.Response {
	ctx := r.Context()
	if !settings.From(ctx).OpsEnabled {
		return api.Message(http.StatusNotFound, "")
	}
	ready := build.Probe(r) == "" && runtimeReady(ctx)
	status := http.StatusOK
	if !ready {
		status = http.StatusServiceUnavailable
	}

	return web.JSON(map[string]any{"ok": ready}).WithStatus(status)
}

func runtimeReady(ctx context.Context) bool {
	if _, err := db.Select[int64](ctx, `select 1`); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(settings.From(ctx).RuntimeURL, "/")+"/health/ready", nil)
	if err != nil {
		return false
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()

	return response.StatusCode >= 200 && response.StatusCode < 300
}

// Metrics answers GET /internal/ops/metrics in Prometheus's text format, for the
// bearer of the metrics token.
func Metrics(r *web.Request) *web.Response {
	ctx := r.Context()
	deployment := settings.From(ctx)
	token := deployment.MetricsToken
	if !deployment.OpsEnabled || len(token) < 32 || subtle.ConstantTimeCompare([]byte(token), []byte(api.Bearer(r.Header.Get("Authorization")))) != 1 {
		return api.Message(http.StatusForbidden, "")
	}
	text, err := metrics(ctx)
	if err != nil {
		return web.Fail(err)
	}

	return web.Text(text).WithHeader("Content-Type", "text/plain; version=0.0.4")
}

// gauges collects the lines, each `iot_<name>{labels} value`.
type gauges struct{ lines []string }

func (g *gauges) add(name string, value any, labels string) {
	var written string
	switch value := value.(type) {
	case float64:
		written = php.FormatFloat(value)
	case int64:
		written = strconv.FormatInt(value, 10)
	case int:
		written = strconv.Itoa(value)
	}
	g.lines = append(g.lines, "iot_"+name+labels+" "+written)
}

// label is a label's value quoted as the PHP application's addcslashes quotes it.
func label(value string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value)
}

func count(ctx context.Context, query string, args ...any) (int64, error) {
	found, err := db.Select[int64](ctx, query, args...)
	if err != nil || len(found) == 0 {
		return 0, err
	}

	return found[0], nil
}

// age is how many seconds ago the epoch was, never less than 0, or 0 for none.
func age(now int64, epoch *float64) int64 {
	if epoch == nil {
		return 0
	}

	return max(0, now-int64(*epoch))
}

// newest is when the newest stored reading arrived, as a Unix time, or 0 for none.
// It leaves err alone when an earlier query has already failed.
func newest(ctx context.Context, err *error) float64 {
	if *err != nil {
		return 0
	}
	var found []float64
	found, *err = db.Select[float64](ctx, `select coalesce(extract(epoch from max(received_at)), 0)::float8 from device_runtime.latest`)
	if *err != nil || len(found) == 0 {
		return 0
	}

	return found[0]
}

func metrics(ctx context.Context) (string, error) {
	deployment := settings.From(ctx)
	now := date.Now(ctx)
	unix := now.Unix()
	g := &gauges{}
	var err error
	one := func(query string, args ...any) int64 {
		if err != nil {
			return 0
		}
		var n int64
		n, err = count(ctx, query, args...)

		return n
	}
	oldest := func(query string, args ...any) *float64 {
		if err != nil {
			return nil
		}
		var found []*float64
		found, err = db.Select[*float64](ctx, query, args...)
		if len(found) == 0 {
			return nil
		}

		return found[0]
	}

	g.add("failed_jobs", one(`select count(*) from failed_jobs`), "")
	type bucket struct {
		StatusClass int64
		Requests    int64
		Duration    float64
	}
	buckets := map[int64]bucket{}
	if err == nil {
		var rows []bucket
		rows, err = db.Select[bucket](ctx, `select status_class, sum(requests)::bigint as requests, sum(duration_seconds)::float8 as duration
			from public.operation_http_buckets where minute >= ? group by status_class`, unix/60*60-240)
		for _, row := range rows {
			buckets[row.StatusClass] = row
		}
	}
	for _, class := range []int64{2, 3, 4, 5} {
		labels := `{status_class="` + strconv.FormatInt(class, 10) + `xx"}`
		g.add("http_requests_window", buckets[class].Requests, labels)
		g.add("http_duration_window_seconds", buckets[class].Duration, labels)
	}
	// This build's own queue, which its workers work.
	for _, queue := range []string{"default", "alerts", "assistant", "reports"} {
		labels := `{queue="` + queue + `"}`
		g.add("queue_depth", one(`select count(*) from jobs where queue = ?`, queue), labels)
		g.add("queue_oldest_seconds", age(unix, oldest(`select extract(epoch from min(created_at))::float8 from jobs where queue = ?`, queue)), labels)
	}
	for _, worker := range deployment.ExpectedWorkers {
		g.add("worker_heartbeat_timestamp_seconds", one(`select coalesce(max(seen_at), 0) from public.operation_heartbeats where name = ?`, worker), `{worker="`+worker+`"}`)
	}
	g.add("device_outbox_pending", one(`select count(*) from public.device_outbox where published_at is null`), "")
	// A row stays unacknowledged until the runtime has applied it (ADR-043), so a bulk
	// change raises the count for a moment; the age of the oldest row says it is stuck.
	g.add("device_outbox_oldest_seconds", age(unix, oldest(`select extract(epoch from min(created_at))::float8 from public.device_outbox where published_at is null`)), "")
	// Open application telemetry streams per organization (spec 030).
	type streams struct {
		Slug    string
		Streams int64
	}
	var open []streams
	if err == nil {
		open, err = db.Select[streams](ctx, `select o.slug, count(*) as streams from public.integration_stream_sessions s
			join public.organizations o on o.id = s.organization_id
			where s.closed_at is null and s.last_seen_at > ? group by o.slug order by o.slug`, now.UTC().Add(-90*time.Second).Format("2006-01-02 15:04:05"))
	}
	var openTotal int64
	for _, row := range open {
		g.add("integration_streams_open", row.Streams, `{organization="`+label(row.Slug)+`"}`)
		openTotal += row.Streams
	}
	g.add("integration_streams_open_total", openTotal, "")
	g.add("integration_streams_limit", deployment.StreamsMaxOpen, "")
	g.add("commands_uncertain", one(`select count(*) from public.device_commands where status = 'uncertain'`), "")
	g.add("retention_cleanup_failures", one(`select count(*) from public.activity_log where id in
		(select max(id) from public.activity_log where event = 'retention.cleanup' group by organization_id) and properties::jsonb ->> 'status' = 'failed'`), "")
	g.add("commands_pending", one(`select count(*) from public.device_commands where outstanding_key is not null`), "")
	for _, status := range []string{"accepted", "dispatched", "succeeded", "observed_at_target", "failed", "expired", "uncertain", "cancelled"} {
		g.add("automation_actions", one(`select count(*) from public.automation_actions where status = ?`, status), `{status="`+status+`"}`)
	}
	g.add("automation_oldest_pending_seconds", age(unix, oldest(`select extract(epoch from min(created_at))::float8 from public.automation_actions where status in ('accepted', 'dispatched')`)), "")
	g.add("automation_uncertain_targets", one(`select count(*) from public.automation_command_targets where uncertain_command_uuid is not null`), "")
	g.add("simulator_expected_devices", deployment.ExpectedSimulators, "")
	type budget struct{ Spent, Reserved float64 }
	var spent []budget
	if err == nil {
		spent, err = db.Select[budget](ctx, `select coalesce(spent_usd, 0)::float8 as spent, coalesce(reserved_usd, 0)::float8 as reserved from public.assistant_budgets where day = ? limit 1`,
			now.UTC().Format("2006-01-02"))
	}
	daily := deployment.Assistant.DailyBudget
	if err == nil {
		var set []*float64
		set, err = db.Select[*float64](ctx, `select daily_budget_usd::float8 from public.assistant_settings where scope_key = 'platform' limit 1`)
		if len(set) > 0 && set[0] != nil {
			daily = *set[0]
		}
	}
	g.add("assistant_daily_budget_usd", daily, "")
	enabled := 0
	if platformsettings.Effective(ctx).Assistant {
		enabled = 1
	}
	g.add("assistant_enabled", enabled, "")
	today := budget{}
	if len(spent) > 0 {
		today = spent[0]
	}
	g.add("assistant_spent_usd", today.Spent, "")
	g.add("assistant_reserved_usd", today.Reserved, "")
	// Serving custom domains whose certificate the check has looked for (spec 036).
	type domain struct {
		Host    string
		Expires *float64
	}
	var domains []domain
	if err == nil {
		domains, err = db.Select[domain](ctx, `select host, extract(epoch from certificate_expires_at)::float8 as expires from public.portal_addresses
			where kind = 'domain' and state in ('active', 'unreachable') and certificate_checked_at is not null order by host`)
	}
	for _, d := range domains {
		var expires int64
		if d.Expires != nil {
			expires = int64(*d.Expires)
		}
		g.add("portal_address_certificate_expiry_timestamp_seconds", expires, `{host="`+label(d.Host)+`"}`)
	}
	g.add("postgres_connections", one(`select count(*) from pg_stat_activity`), "")
	g.add("postgres_database_bytes", one(`select pg_database_size(current_database())`), "")
	// Aggregate across configured simulators: one healthy source must not hide a stalled one.
	type freshness struct {
		Oldest  float64
		Devices int64
	}
	var fresh []freshness
	if err == nil {
		fresh, err = db.Select[freshness](ctx, `select coalesce(min(coalesce(latest.seen, 0)), 0)::float8 as oldest, count(*) as devices from public.devices d
			left join lateral (select extract(epoch from max(received_at)) as seen from device_runtime.latest l where l.device_uuid = d.uuid and l.configuration_uuid = d.applied_configuration_uuid) latest on true
			where d.applied_configuration_uuid is not null and d.reserved_source_uuid in (select c.uuid from public.device_discovery_candidates c
				join public.sparkplug_gateways g on g.id = c.sparkplug_gateway_id where g.edge_node_id like 'simulator-%')`)
	}
	simulated := freshness{}
	if len(fresh) > 0 {
		simulated = fresh[0]
	}
	g.add("simulator_oldest_observation_timestamp_seconds", simulated.Oldest, "")
	g.add("simulator_active_devices", simulated.Devices, "")
	// The newest reading any device has stored, so ingestion that stops while devices
	// stay connected alerts without a simulator. device_runtime.latest holds one row
	// per device parameter, so this never reads the observations hypertable. 0 when
	// nothing has been stored yet.
	g.add("observations_newest_received_timestamp_seconds", newest(ctx, &err), "")
	for _, table := range []string{"outbox", "telemetry_outbox"} {
		g.add("runtime_outbox_pending", one(`select count(*) from device_runtime.`+table+` where published_at is null`), `{stream="`+table+`"}`)
	}
	g.add("workflow_executions", one(`select count(*) from device_runtime.rule_executions where enabled`), "")
	g.add("dag_executions", one(`select count(*) from device_runtime.dag_executions where enabled`), "")
	clock := now.UTC().Format("2006-01-02 15:04:05")
	g.add("dag_due_timers", one(`select count(*) from device_runtime.dag_executions where enabled and next_timer <= ?`, clock), "")
	g.add("dag_oldest_timer_seconds", age(unix, oldest(`select extract(epoch from min(next_timer))::float8 from device_runtime.dag_executions where enabled`)), "")
	// Only a run its automation still holds as applied: turning the automation off or
	// archiving it clears that, while the run keeps the reason the runtime stopped it for.
	g.add("dag_suspended", one(`select count(*) from device_runtime.dag_executions e
		join public.automation_workflows w on w.uuid = e.workflow_uuid and w.applied_deployment_uuid = e.operation_uuid
		where not e.enabled and e.stopped_reason not in ('disabled', 'superseded')`), "")
	if err != nil {
		return "", err
	}
	healthy := 0
	var health struct {
		ConsumerHealthy bool `json:"consumer_healthy"`
	}
	if fetch(ctx, strings.TrimRight(deployment.RuntimeURL, "/")+"/internal/dag/health", deployment.RuntimeToken, 2*time.Second, &health) && health.ConsumerHealthy {
		healthy = 1
	}
	g.add("dag_consumer_healthy", healthy, "")
	natsGauges(ctx, g)

	return strings.Join(g.lines, "\n") + "\n", nil
}

// fetch reads a JSON answer, true when it came back with a success status.
func fetch(ctx context.Context, address, token string, timeout time.Duration, into any) bool {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	request.Header.Set("Accept", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return false
	}

	return json.NewDecoder(response.Body).Decode(into) == nil
}

// The platform's fixed streams, and the consumer each is meant to have: only these
// are reported, never a tenant's labels.
var (
	reportedStreams   = []string{"IOT_DEVICE_CONTROL", "IOT_DEVICE_TELEMETRY", "IOT_COMMITTED_TELEMETRY", "IOT_DEVICE_EVENTS"}
	expectedConsumers = map[string]string{
		"IOT_DEVICE_CONTROL":      "devices-control",
		"IOT_DEVICE_EVENTS":       "devices-control-inbox",
		"IOT_DEVICE_TELEMETRY":    "devices-storage",
		"IOT_COMMITTED_TELEMETRY": "workflow-evaluator-v1",
	}
)

func natsGauges(ctx context.Context, g *gauges) {
	var jsz struct {
		Storage int64 `json:"storage"`
		Config  struct {
			MaxStorage int64 `json:"max_storage"`
		} `json:"config"`
		Accounts []struct {
			Streams []struct {
				Name  string `json:"name"`
				State struct {
					Bytes    int64 `json:"bytes"`
					Messages int64 `json:"messages"`
				} `json:"state"`
				Config struct {
					MaxBytes int64 `json:"max_bytes"`
				} `json:"config"`
				Consumers []struct {
					Name       string `json:"name"`
					Pending    int64  `json:"num_pending"`
					AckPending int64  `json:"num_ack_pending"`
				} `json:"consumer_detail"`
			} `json:"stream_detail"`
		} `json:"account_details"`
	}
	query := url.Values{"accounts": {"true"}, "streams": {"true"}, "consumers": {"true"}, "config": {"true"}}
	if !fetch(ctx, natsMonitor+"?"+query.Encode(), "", 3*time.Second, &jsz) {
		g.add("nats_monitor_up", 0, "")

		return
	}
	g.add("nats_monitor_up", 1, "")
	g.add("nats_store_bytes", jsz.Storage, "")
	g.add("nats_store_limit_bytes", jsz.Config.MaxStorage, "")
	var pending, unmanaged, deadLetters int64
	for _, account := range jsz.Accounts {
		for _, stream := range account.Streams {
			for _, reported := range reportedStreams {
				if stream.Name == reported {
					labels := `{stream="` + stream.Name + `"}`
					g.add("nats_stream_bytes", stream.State.Bytes, labels)
					g.add("nats_stream_limit_bytes", stream.Config.MaxBytes, labels)
				}
			}
			// Messages the runtime set aside because retrying cannot fix them.
			if stream.Name == "IOT_DEAD_LETTERS" {
				deadLetters = stream.State.Messages
			}
			for _, consumer := range stream.Consumers {
				n := consumer.Pending + consumer.AckPending
				if expected, known := expectedConsumers[stream.Name]; known && expected == consumer.Name {
					pending += n
				} else {
					unmanaged += n
				}
			}
		}
	}
	g.add("nats_consumer_pending", pending, "")
	g.add("nats_unmanaged_consumer_pending", unmanaged, "")
	g.add("nats_dead_letters", deadLetters, "")
}
