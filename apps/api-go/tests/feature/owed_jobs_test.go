package feature_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/webtest"

	"app/domain/adapters"
	"app/domain/devices"
	"app/domain/geospatial"
	"app/domain/moves"
	"app/domain/tickets"
	"app/tests"
)

// owedJobs is a change that records rows a queued job must finish. When the queue takes
// no job the rows are not kept either, so whoever asked is told and can ask again; a
// row without its job would wait for ever.
type owedJobs struct {
	// rows counts what the change records, and queued the jobs it must queue: the queue
	// and the seconds each waits.
	rows, queued string
	change       func()
}

func (o owedJobs) check(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	tests.ExpectServerError(t)
	before := value[int64](t, client, o.rows)
	exec(t, client, `create function api_go.refuse_jobs() returns trigger language plpgsql as $$ begin raise exception 'the queue is full' using errcode = 'disk_full'; end $$;
		create trigger refuse_jobs before insert on api_go.jobs for each row execute function api_go.refuse_jobs()`)
	o.change()
	if kept := value[int64](t, client, o.rows) - before; kept != 0 {
		t.Errorf("%d rows were kept without their jobs", kept)
	}
	exec(t, client, `drop function api_go.refuse_jobs() cascade`)
	exec(t, client, `delete from api_go.jobs`)
	o.change()
	if kept := value[int64](t, client, o.rows) - before; kept == 0 {
		t.Error("asked again, nothing was recorded")
	}
	if queued := value[string](t, client, `select coalesce(string_agg(queue || ' ' || extract(epoch from available_at - created_at)::int, ', ' order by id), 'none') from api_go.jobs`); queued != o.queued {
		t.Errorf("queued %s, not %s", queued, o.queued)
	}
}

// An alert's email and push, and either sent again, are queued with the delivery.
func Test_alert_deliveries_are_queued_with_their_jobs(t *testing.T) {
	a := newAlerting(t, 201, "QUEUE_CONNECTION=database")
	mails := mailtest.New(a.client)
	exec(t, a.client, `update public.automation_workflows set notification_settings = jsonb_set(notification_settings::jsonb, '{recipient_ids}',
		(select jsonb_build_array(id) from public.users where email = 'admin@example.test')) where uuid = ?`, coldRoom)
	id := a.intend(coldRoomRuns, "activated", 11)
	owedJobs{rows: `select count(*) from public.automation_alert_deliveries`, queued: "alerts 0, alerts 0",
		change: func() { _ = devices.TickAction(a.client.Context(), id) }}.check(t, a.client)

	email := a.delivery("email")
	for range 2 {
		if err := (devices.DeliverAlertEmail{Delivery: email}).Handle(a.client.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if sent := len(mails.Emails()); sent != 1 {
		t.Errorf("a job that ran twice sent %d emails", sent)
	}

	asha := browserOf(t, a.client, "admin@example.test")
	for _, channel := range []string{"email", "push"} {
		exec(t, a.client, `update public.automation_alert_deliveries set status = 'failed' where channel = ?`, channel)
		path := value[string](t, a.client, `select '/api/v1/organizations/' || o.uuid || '/alerts/' || a.uuid || '/deliveries/' || d.uuid || '/retry' from public.automation_alert_deliveries d
			join public.automation_alerts a on a.id = d.automation_alert_id join public.organizations o on o.id = a.organization_id where d.uuid = ?`, a.delivery(channel))
		owedJobs{rows: `select count(*) from public.automation_alert_deliveries where retry_generation = 1`, queued: "alerts 0",
			change: func() { asha.Send(http.MethodPost, path, map[string]any{"retry_generation": 0}, nil) }}.check(t, a.client)
	}
}

// The push that sums a burst up is queued with its window, for when that ends.
func Test_alert_push_summary_is_queued_with_its_job(t *testing.T) {
	a := newAlerting(t, 201, "QUEUE_CONNECTION=database")
	a.burst(coldRoomRuns, 11, 12, 13)
	a.transition(coldRoomRuns, "activated", 14)
	push := a.delivery("push")
	owedJobs{rows: `select count(*) from public.push_summaries`, queued: "alerts 60", change: func() { _ = a.push(push) }}.check(t, a.client)
}

// The operator's email of a monitoring event is queued with the event.
func Test_monitoring_email_is_queued_with_its_job(t *testing.T) {
	const token = "recorded-monitoring-ingest-token-0000000001"
	client := tests.NewWithEnv(t, map[string]string{"NOTIFICATION_INGEST_TOKEN": token, "NOTIFICATION_OPERATOR_EMAIL": "operator-989@example.test", "QUEUE_CONNECTION": "database"})
	mails := mailtest.New(client)
	exec(t, client, recordedSQL(t, "monitoring-ingest.setup"))
	exec(t, client, `delete from public.notification_email_deliveries`)
	owedJobs{rows: `select count(*) from public.notification_email_deliveries`, queued: "alerts 0", change: func() {
		tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/notifications/alertmanager", map[string]any{"alerts": []any{map[string]any{
			"status": "firing", "fingerprint": "owed-fingerprint", "startsAt": "2026-01-10T09:00:00Z", "endsAt": "2026-01-10T10:00:00Z",
			"labels":      map[string]any{"alertname": "ApiUnhealthy", "severity": "critical", "service": "api", "environment": "staging"},
			"annotations": map[string]any{"summary": "API readiness failed"},
		}}}, map[string]string{"Authorization": "Bearer " + token})
	}}.check(t, client)
	for range 2 {
		if err := (devices.DeliverNotificationEmail{Delivery: value[int64](t, client, `select id from public.notification_email_deliveries`)}).Handle(client.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if sent := len(mails.Emails()); sent != 1 {
		t.Errorf("a job that ran twice sent %d emails", sent)
	}
}

// A ticket's emails are queued with the ticket.
func Test_ticket_emails_are_queued_with_their_jobs(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"QUEUE_CONNECTION": "database"})
	mails := mailtest.New(client)
	exec(t, client, `delete from public.support_ticket_email_deliveries`)
	exec(t, client, `update public.users set is_super_admin = false where email <> 'chief@example.test'`)
	vik := browserOf(t, client, "viewer@example.test")
	owedJobs{rows: `select count(*) from public.support_ticket_email_deliveries`, queued: "alerts 0", change: func() {
		vik.Send(http.MethodPost, acmeManagedPath+"/tickets", map[string]any{"client_id": "00000000-0000-4000-8000-0000000c0201", "type": "bug",
			"title": "The pump page is blank", "body": "Since this morning."}, nil)
	}}.check(t, client)
	for range 2 {
		if err := (tickets.DeliverTicketEmail{Delivery: value[int64](t, client, `select id from public.support_ticket_email_deliveries`)}).Handle(client.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if sent := len(mails.Emails()); sent != 1 {
		t.Errorf("a job that ran twice sent %d emails", sent)
	}
}

// A profile migration, and its retry, are queued with the run: one left queued without
// its job would refuse every later migration of the profile.
func Test_profile_migration_run_is_queued_with_its_job(t *testing.T) {
	m := newMigrating(t)
	_, preview := m.send(m.asha, http.MethodPost, "/preview", map[string]any{})
	hash := preview["data"].(map[string]any)["preview_hash"]
	const queued = `select count(*) from public.device_profile_migrations where status = 'queued'`
	owedJobs{rows: queued, queued: "default 0", change: func() {
		m.send(m.asha, http.MethodPost, "", map[string]any{"operation_uuid": migrationRun, "preview_hash": hash})
	}}.check(t, m.client)

	job := devices.MigrateProfileDevices{Run: value[int64](t, m.client, `select id from public.device_profile_migrations`)}
	m.runJob(1)
	if err := job.Handle(m.client.Context()); err != nil {
		t.Fatal(err)
	}
	if asked := value[int64](t, m.client, `select count(*) from public.device_outbox where type = 'device.activate.v1'`); asked != 1 {
		t.Errorf("a job that ran twice asked for %d activations", asked)
	}
	m.answer(config42, "device.failed.v1")
	m.runJob(0)
	owedJobs{rows: queued, queued: "default 0", change: func() { m.send(m.asha, http.MethodPost, "/"+migrationRun+"/retry", nil) }}.check(t, m.client)
}

// A bulk onboarding run, and its retry, are queued with the run.
func Test_bulk_onboarding_run_is_queued_with_its_job(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"QUEUE_CONNECTION": "database", "DEVICE_RUNTIME_URL": agreeingRuntime(t), "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, recordedSQL(t, "bulk.setup"))
	asha := browserOf(t, client, "admin@example.test")
	const run, queued = "00000000-0000-4000-8000-0000000f4501", `select count(*) from public.device_bulk_onboardings where status = 'queued'`
	example := tests.Recorded(t, "bulk.store")
	owedJobs{rows: queued, queued: "default 0", change: func() { asha.Send(example.Request.Method, example.Request.Path, example.Request.Body, nil) }}.check(t, client)

	exec(t, client, `update public.device_bulk_onboarding_items set status = 'failed' where device_bulk_onboarding_id = (select id from public.device_bulk_onboardings where uuid = ?)`, run)
	exec(t, client, `update public.device_bulk_onboardings set status = 'failed', finished_at = now() where uuid = ?`, run)
	retry := value[string](t, client, `select '/api/v1/organizations/' || o.uuid || '/bulk-onboardings/' || r.uuid || '/retry' from public.device_bulk_onboardings r join public.organizations o on o.id = r.organization_id where r.uuid = ?`, run)
	owedJobs{rows: queued, queued: "default 0", change: func() { asha.Send(http.MethodPost, retry, nil, nil) }}.check(t, client)
}

// A stop the runtime confirmed takes its move on with the report. A report that could not
// queue the job is answered so that the runtime sends it again.
func Test_device_move_is_taken_on_with_its_job(t *testing.T) {
	m := newKeptMoves(t)
	move := m.confirm(nil, movedValve)
	var answers []int
	owedJobs{rows: `select count(*) from public.device_move_devices where state = 'stopped'`, queued: "default 0", change: func() {
		status, _ := m.reported(movedValve, "device.deactivated.v1", nil)
		answers = append(answers, status)
	}}.check(t, m.client)
	if !slices.Equal(answers, []int{http.StatusInternalServerError, http.StatusOK}) {
		t.Errorf("the reports were answered %v", answers)
	}
	m.work()
	if move = m.show(m.asha, m.acme, move); move["status"] != "completed" {
		t.Errorf("the move is %s: %v", move["status"], move["failure_reason"])
	}
}

// A move's job delivered again while the first is still at work waits for it, and then
// finds nothing left to do.
func Test_device_move_job_delivered_twice_at_once_moves_once(t *testing.T) {
	client, owner := tests.NewCommitted(t, keptMovesEnv(t))
	client.Command("migrate").AssertSuccessful() // the queue's own tables
	m := keptMovesOn(t, client)
	move := m.confirm(nil, movedValve)
	m.stopped(movedValve)
	ctx := context.Background()
	connect := func() *pgx.Conn {
		conn, err := pgx.Connect(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close(ctx) })

		return conn
	}
	holder, watcher := connect(), connect()
	held, err := holder.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback(ctx)
	// The cutover locks the device after the organizations and the move.
	if _, err := held.Exec(ctx, `select 1 from public.devices where uuid = $1 for update`, movedValve); err != nil {
		t.Fatal(err)
	}
	job := moves.ContinueDeviceMove{Move: value[int64](t, client, `select max(id) from public.device_moves`)}
	done := make(chan error, 2)
	for delivery := 1; delivery <= 2; delivery++ {
		go func() { done <- job.Handle(client.Context()) }()
		for tries, waiting := 0, 0; waiting < delivery; tries++ {
			if err := watcher.QueryRow(ctx, `select count(*) from pg_stat_activity where datname = current_database() and wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if tries == 500 {
				t.Fatalf("delivery %d never waited", delivery)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err := held.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if move = m.show(m.asha, m.acme, move); move["status"] != "completed" {
		t.Errorf("the move is %s: %v", move["status"], move["failure_reason"])
	}
	m.is("1 1", `select (select count(*) from public.device_links l join public.devices d on d.id = l.predecessor_device_id where d.uuid = '`+movedValve+`') || ' ' ||
		(select count(*) from public.activity_log where description = 'device_move.completed' and organization_id = (select id from public.organizations where slug = 'harbour-shop'))`)
}

// What a saved geofence asks of the runtime is queued with the save, for a minute later,
// and so is what the retry of a failed item and the removal of a moved device ask: each
// also asks at once, unless the API stops first.
func Test_geofence_activation_is_queued_with_its_job(t *testing.T) {
	f := newFencing(t, "QUEUE_CONNECTION", "database")
	var activation string
	owedJobs{rows: `select count(*) from public.geofence_activation_batches`, queued: "default 60", change: func() { activation, _ = f.saved(fencedPump) }}.check(t, f.client)
	f.revision, f.fence = 1, value[string](t, f.client, `select uuid::text from public.geofences where name = 'Yard'`)
	f.answered(activation, fencedPump, "failed", "definition refused")
	exec(t, f.client, `delete from api_go.jobs`)
	path := fmt.Sprintf("/api/v1/organizations/%s/geofences/%s/activations/%s/items/%d/retry", f.acme, f.fence, activation, value[int64](t, f.client, `select i.id `+fenceItem, activation, fencedPump))
	owedJobs{rows: `select count(*) from public.geofence_activation_items where status = 'pending'`, queued: "default 60",
		change: func() { f.asha.Send(http.MethodPost, path, nil, nil) }}.check(t, f.client)

	pump := value[int64](t, f.client, `select id from public.devices where uuid = ?`, fencedPump)
	acme := value[int64](t, f.client, `select id from public.organizations where uuid = ?`, f.acme)
	exec(t, f.client, `delete from api_go.jobs`)
	owedJobs{rows: `select count(*) from public.geofence_activation_items where target = 'inactive'`, queued: "default 60", change: func() {
		_ = db.Transaction(f.client.Context(), func(ctx context.Context) error { return geospatial.RemoveDevice(ctx, acme, pump, fencedPump, nil) })
	}}.check(t, f.client)
}

// A data source's deployment is queued with its operation: one left without its job would
// refuse every later deployment.
func Test_adapter_deployment_is_queued_with_its_job(t *testing.T) {
	client, service := newAgreeable(t, map[string]string{"DEVICE_MQTT_CA_FILE": tests.Root() + "/contracts/firmware/fixtures/settings/test-ca.crt"})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-servers-deploys.setup"))
	exec(t, client, `update public.device_adapters set status = 'running' where id = 970044`)
	asha := browserOf(t, client, "admin@example.test")
	asked := 0
	deploy := func(request int) *webtest.Response {
		return asha.Send(http.MethodPost, floorServer+"/deploy", map[string]any{"request_uuid": fmt.Sprintf("b5c0ffee-0000-4000-8000-00000000f0%02d", request), "draft_revision": 1}, nil)
	}
	// Each time as a deployment of its own.
	owedJobs{rows: `select count(*) from public.device_adapter_operations`, queued: "device-adapters 0", change: func() {
		asked++
		if res := deploy(asked); asked == 2 && res.Status != http.StatusAccepted {
			t.Errorf("a later deployment answers %d %s", res.Status, res.Body)
		}
	}}.check(t, client)

	const state = `select o.status || ' ' || a.status || ' ' || (select count(*) from public.device_adapter_operations) from public.device_adapter_operations o
		join public.device_adapters a on a.id = o.device_adapter_id where o.id = ?`
	job := adapters.DeployAdapter{Operation: value[int64](t, client, `select id from public.device_adapter_operations where uuid = 'b5c0ffee-0000-4000-8000-00000000f002'`)}
	before := value[int64](t, client, `select count(*) from public.device_adapter_operations`)
	deliver := func() {
		if err := job.Handle(client.Context()); err != nil {
			t.Error(err)
		}
	}
	// Delivered again while the first is at the runtime, and once it is over.
	service.deploying = func() {
		service.deploying = nil
		deliver()
		if got, want := value[string](t, client, state, job.Operation), fmt.Sprintf("running pending %d", before); got != want {
			t.Errorf("a second delivery left %q, not %q", got, want)
		}
	}
	deliver()
	deliver()
	if got, want := value[string](t, client, state, job.Operation), fmt.Sprintf("applied running %d", before); got != want || service.times("/deploy") != 1 {
		t.Errorf("three deliveries left %q, not %q, and deployed %d times", got, want, service.times("/deploy"))
	}
	if res := deploy(asked); res.Status != http.StatusAccepted || !strings.Contains(res.Body, `"status":"applied"`) {
		t.Errorf("the same request again answers %d %s", res.Status, res.Body)
	}
}
