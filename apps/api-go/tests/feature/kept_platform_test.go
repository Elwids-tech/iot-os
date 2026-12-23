package feature_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.laravel.com/mailtest"

	"app/commands"
	"app/routes"
	"app/tests"
)

// Commands, metrics and routes where the recorded answers (deployment_commands_test.go,
// operations_test.go, reset_two_step_command_test.go) have no case.

// A restored checkpoint runs none of the jobs it was holding: queued, delayed or reserved.
func Test_deployment_quarantine_restore_ClearsEveryJob(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_RECOVERY_MODE": "true"})
	exec(t, client, `insert into api_go.jobs (queue, payload, attempts, reserved_at, available_at, created_at) values
		('default', '{"job":"ChargeInvoice"}', 0, null, now(), now()),
		('mail', '{"job":"DeliverAlertEmail"}', 0, null, now() + interval '1 hour', now()),
		('default', '{"job":"DeployAdapter"}', 1, now(), now(), now())`)
	client.Command(`deployment:quarantine-restore`).AssertSuccessful()
	if left := value[int64](t, client, `select count(*) from api_go.jobs`); left != 0 {
		t.Errorf("%d jobs are left", left)
	}
}

// One identity broker-admin refuses does not stop the others; the command says which, and fails.
func Test_devices_reprovision_broker_GoesOnPastARefusal(t *testing.T) {
	refused := "legacy-gateway"
	asked := map[string]int{}
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var identity struct{ Username string }
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &identity)
		asked[identity.Username]++
		if identity.Username == refused {
			w.WriteHeader(http.StatusBadRequest)

			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(broker.Close)
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_BROKER_ADMIN_URL": broker.URL, "DEVICE_BROKER_ADMIN_TOKEN": tests.BrokerAdminToken})
	exec(t, client, recordedSQL(t, "firmware-kits.setup"))
	exec(t, client, `update public.sparkplug_gateways set username = ? where id = 992361`, refused)
	managed := value[int64](t, client, `select count(*) from public.sparkplug_gateways where username <> '' and password is not null`)

	result := client.Command(`devices:reprovision-broker`)
	said := result.Stdout + result.Stderr
	if result.Code != 1 || !strings.Contains(said, "gateway 00000000-0000-4000-8000-0000000f2361") || strings.Count(said, "gateway 00000000") != 1 {
		t.Errorf("the command left %d and said %s", result.Code, said)
	}
	if int64(len(asked)) < managed || asked["kit-direct-1-user"] != 1 {
		t.Errorf("broker-admin was asked for %d of %d identities", len(asked), managed)
	}

	refused = ""
	if result := client.Command(`devices:reprovision-broker`); result.Code != 0 {
		t.Errorf("with every identity taken the command left %d: %s%s", result.Code, result.Stdout, result.Stderr)
	}
}

// The operator's reset takes the second step, the passkeys and the kept sign-ins, names
// nobody as its cause, and tells the person. An email address is found in any case.
func Test_auth_reset_two_step_TakesEveryFactor(t *testing.T) {
	client := tests.New(t)
	mail := mailtest.New(client)
	exec(t, client, `update public.users set two_factor_confirmed_at = now() where email = 'twostep@example.test'`)
	passkeys := value[int64](t, client, `select count(*) from public.passkeys p join public.users u on u.id = p.user_id where u.email = 'passkey@example.test'`)
	client.Command(`auth:reset-two-step TwoStep@Example.test --reason="Identity checked in person"`).AssertSuccessful()
	left := value[string](t, client, `select (two_factor_secret is null)::text || (two_factor_recovery_codes is null)::text || (two_factor_confirmed_at is null)::text from public.users where email = 'twostep@example.test'`)
	if left != "truetruetrue" {
		t.Errorf("the second step is %s", left)
	}
	logged := value[string](t, client, `select (causer_id is null)::text || '|' || (organization_id is null)::text || '|' || (properties->>'reason') || '|' || (properties->>'source')
		from public.activity_log where event = 'person.two_step_reset' order by id desc limit 1`)
	if logged != "true|true|Identity checked in person|console" {
		t.Errorf("the activity says %q", logged)
	}
	if sent := len(mail.Emails()) + len(mail.QueuedEmails()); sent != 1 {
		t.Errorf("%d emails were sent", sent)
	}
	if now := value[int64](t, client, `select count(*) from public.passkeys p join public.users u on u.id = p.user_id where u.email = 'passkey@example.test'`); now != passkeys {
		t.Errorf("another person's passkeys went from %d to %d", passkeys, now)
	}
}

// A run that is killed never releases its lock, so every lock lapses well before the
// task's next run: ten minutes for a task of a few minutes, half the interval for the rest.
func Test_scheduler_EveryLockLapsesBeforeTheNextRun(t *testing.T) {
	daily := regexp.MustCompile(`^\d+ \d+ \* \* \*$`)
	hourly := regexp.MustCompile(`^\d+ \* \* \* \*$`)
	locked := 0
	for _, task := range commands.Tasks {
		if task.Overlap == 0 {
			continue
		}
		locked++
		most := 10 * time.Minute
		switch {
		case daily.MatchString(task.Cron):
			most = 12 * time.Hour
		case hourly.MatchString(task.Cron):
			most = 30 * time.Minute
		}
		if task.Overlap > most {
			t.Errorf("%s (%s) keeps its lock for %s", task.PHP, task.Cron, task.Overlap)
		}
	}
	if locked == 0 {
		t.Error("no task has a lock")
	}
}

// fakeNATS answers JetStream's monitor in place of the network.
type fakeNATS struct{ jsz string }

func (f fakeNATS) RoundTrip(r *http.Request) (*http.Response, error) {
	body := `{}`
	if r.URL.Host == "nats:8222" {
		body = f.jsz
	}

	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// The metrics name the platform's own streams and consumers only, keep dead letters out of
// the capacity gauges, and count the telemetry streams open for each organization.
func Test_ops_metrics_StreamsAndConsumers(t *testing.T) {
	transport := http.DefaultClient.Transport
	t.Cleanup(func() { http.DefaultClient.Transport = transport })
	client := tests.NewWithEnv(t, map[string]string{"IOT_OPS_ENABLED": "true", "IOT_METRICS_TOKEN": metricsToken})
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, `insert into public.integration_stream_sessions (integration_application_id, organization_id, opened_at, last_seen_at, closed_at, device_count)
		select a.id, a.organization_id, ?::timestamptz - interval '10 minutes', ?::timestamptz - make_interval(secs => s.quiet), case when s.closed then ?::timestamptz end, 3
		from public.integration_applications a join (values ('00000000-0000-4000-8000-0000000ab0e1', 5, false), ('00000000-0000-4000-8000-0000000ab0e1', 5, false),
			('00000000-0000-4000-8000-0000000ab0e1', 5, true), ('00000000-0000-4000-8000-0000000ab0e1', 180, false), ('00000000-0000-4000-8000-0000000ab0e4', 5, false)) as s (app, quiet, closed)
			on s.app = a.uuid::text`, client.Now(), client.Now(), client.Now())
	metrics := func(jsz string) string {
		t.Helper()
		http.DefaultClient.Transport = fakeNATS{jsz}
		res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/internal/ops/metrics", nil, map[string]string{"Authorization": "Bearer " + metricsToken})
		if res.Status != http.StatusOK {
			t.Fatalf("the metrics answered %d %s", res.Status, res.Body)
		}

		return "\n" + res.Body + "\n"
	}
	said := metrics(`{"storage": 99, "config": {"max_storage": 1000}, "account_details": [{"stream_detail": [
		{"name": "IOT_DEVICE_TELEMETRY", "state": {"bytes": 95}, "config": {"max_bytes": 100}},
		{"name": "untrusted-tenant-stream", "state": {"bytes": 123}, "config": {"max_bytes": 456}},
		{"name": "IOT_DEAD_LETTERS", "state": {"messages": 3, "bytes": 260000000}, "config": {"max_bytes": 268435456}},
		{"name": "IOT_COMMITTED_TELEMETRY", "consumer_detail": [{"name": "workflow-evaluator-v1", "num_pending": 2, "num_ack_pending": 1}, {"name": "retired-verification", "num_pending": 9000}]}]}]}`)
	for _, line := range []string{
		`iot_nats_monitor_up 1`, `iot_nats_store_limit_bytes 1000`, `iot_nats_stream_bytes{stream="IOT_DEVICE_TELEMETRY"} 95`, `iot_nats_stream_limit_bytes{stream="IOT_DEVICE_TELEMETRY"} 100`,
		`iot_nats_dead_letters 3`, `iot_nats_consumer_pending 3`, `iot_nats_unmanaged_consumer_pending 9000`,
		`iot_integration_streams_open{organization="acme-manufacturing"} 2`, `iot_integration_streams_open{organization="harbour-shop"} 1`,
		`iot_integration_streams_open_total 3`, `iot_integration_streams_limit 10`,
	} {
		if !strings.Contains(said, "\n"+line+"\n") {
			t.Errorf("the metrics do not say %s", line)
		}
	}
	for _, name := range []string{"untrusted-tenant-stream", "retired-verification", `stream="IOT_DEAD_LETTERS"`} {
		if strings.Contains(said, name) {
			t.Errorf("the metrics name %s", name)
		}
	}
	if said := metrics(`{"storage": 99, "account_details": [{"stream_detail": []}]}`); !strings.Contains(said, "\niot_nats_dead_letters 0\n") {
		t.Error("without a dead-letter stream there is no count of zero")
	}
}

// A path parameter that cannot be a record's id is no route, for anyone, on every route of
// an organization; PostgreSQL never sees it.
func Test_organization_routes_MalformedIDsAreNotFound(t *testing.T) {
	client := tests.New(t)
	guest := tests.NewBrowser(t, client.Client)
	parameter := regexp.MustCompile(`\{[^}]+\}`)
	// Checked by their handlers instead.
	validated := map[string]bool{"{evaluation}": true}
	tried := 0
	for _, operation := range routes.Operations {
		if !strings.HasPrefix(operation.Path, "/v1/organizations/{organization}") && !strings.HasPrefix(operation.Path, "/integration/v1/organizations/{organization}") {
			continue
		}
		names := parameter.FindAllString(operation.Path, -1)
		for i, name := range names {
			if validated[name] {
				continue
			}
			at := -1
			path := parameter.ReplaceAllStringFunc(operation.Path, func(one string) string {
				if at++; at == i {
					return "%27settings%27"
				}
				switch one {
				case "{number}", "{revision}", "{user}", "{member}", "{role}", "{passkey}", "{item}", "{line}":
					return "1"
				}

				return board
			})
			tried++
			if res := guest.Send(operation.Method, "/api"+path, nil, nil); res.Status != http.StatusNotFound {
				t.Errorf("%s %s with a malformed %s answered %d %.120s", operation.Method, operation.Path, name, res.Status, res.Body)
			}
		}
	}
	if tried < 400 {
		t.Errorf("only %d parameters were tried", tried)
	}
}
