// The sdk-fixture command makes what tooling/verify-integration-sdk.mjs and the checks
// beside it need on the local stack: a temporary organization with three devices, an
// automation with one active alert, and an administrator with a random password. It writes
// their names to /tmp/iot-sdk-fixture.json, waits up to three minutes for
// /tmp/iot-sdk-release, and removes all of it, whatever happened.
//
//	node tooling/verify-integration-sdk.mjs   while this runs:
//	GOWORK=off go run ./tests/cmd/sdk-fixture [--telemetry] [--dashboard] [--machines] [--wait 1h]
//
// --telemetry adds measurements and location readings, and --dashboard a stopped automation
// whose stored state a panel can show. --machines makes simulated machines with two weeks of
// readings instead (machines.go), for tooling/verify-assistant-answers.mjs, and --wait keeps
// the records longer than three minutes. --remove NAME only removes what an interrupted run
// left (NAME is its organization's slug, sdk-check-...). The database is DATABASE_URL, or the development
// stack's; one on another machine is refused.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

const (
	fixtureFile = "/tmp/iot-sdk-fixture.json"
	releaseFile = "/tmp/iot-sdk-release"
)

func main() {
	telemetry := flag.Bool("telemetry", false, "add measurements and location readings")
	dashboard := flag.Bool("dashboard", false, "add a stopped automation's stored state (with --telemetry)")
	simulated := flag.Bool("machines", false, "make simulated machines with two weeks of readings instead")
	wait := flag.Duration("wait", 3*time.Minute, "how long to keep the records for the checks")
	left := flag.String("remove", "", "remove what an earlier run left: its organization's slug")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *left != "" {
		if err := removeLeft(ctx, *left); err != nil {
			fmt.Fprintln(os.Stderr, "sdk-fixture:", err)
			os.Exit(1)
		}

		return
	}
	create := func(ctx context.Context, f *fixture) error {
		return f.create(ctx, *telemetry || *dashboard, *dashboard)
	}
	if *simulated {
		create = func(ctx context.Context, f *fixture) error { return f.createMachines(ctx) }
	}
	if err := run(ctx, *wait, create); err != nil {
		fmt.Fprintln(os.Stderr, "sdk-fixture:", err)
		os.Exit(1)
	}
}

func removeLeft(ctx context.Context, slug string) error {
	if !strings.HasPrefix(slug, "sdk-check-") {
		return errors.New("--remove takes a slug this command made (sdk-check-...)")
	}
	conn, err := connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())

	return (&fixture{conn: conn, slug: slug}).remove(ctx)
}

func run(ctx context.Context, wait time.Duration, create func(context.Context, *fixture) error) (err error) {
	conn, err := connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())

	f := &fixture{conn: conn, slug: "sdk-check-" + strings.ToLower(rand.Text())}
	defer func() {
		// The records go even when the wait was interrupted.
		clean, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = os.Remove(fixtureFile)
		_ = os.Remove(releaseFile)
		if failed := f.remove(clean); failed != nil {
			err = errors.Join(err, fmt.Errorf("the temporary records are still there: %w", failed))
			return
		}
		fmt.Println("Temporary SDK records removed.")
	}()
	if err := create(ctx, f); err != nil {
		return err
	}
	encoded, err := json.Marshal(f.written)
	if err != nil {
		return err
	}
	_ = os.Remove(releaseFile)
	if err := os.WriteFile(fixtureFile, encoded, 0o600); err != nil {
		return err
	}
	fmt.Println("SDK fixture ready. Run the checks, then: touch " + releaseFile)
	for until := time.Now().Add(wait); time.Now().Before(until); {
		if _, err := os.Stat(releaseFile); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}

	return fmt.Errorf("no check finished within %s", wait)
}

func connect(ctx context.Context) (*pgx.Conn, error) {
	address := os.Getenv("DATABASE_URL")
	if address == "" {
		address = "postgres://iot_os:" + orElse(os.Getenv("IOT_POSTGRES_PASSWORD"), "iot_os_dev_only") + "@127.0.0.1:" + orElse(os.Getenv("IOT_POSTGRES_PORT"), "15432") + "/iot_os?sslmode=disable"
	}
	config, err := pgx.ParseConfig(address)
	if err != nil {
		return nil, errors.New("DATABASE_URL is not a PostgreSQL address")
	}
	if ip := net.ParseIP(config.Host); config.Host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("this makes and deletes records: it runs against a database on this machine only")
	}

	// Values as literals: PostgreSQL then gives one used twice the type of each place.
	config.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol

	return pgx.ConnectConfig(ctx, config)
}

func orElse(value, other string) string {
	if value == "" {
		return other
	}

	return value
}

type fixture struct {
	conn    *pgx.Conn
	slug    string
	written map[string]any
}

func bareOrganization(ctx context.Context, tx pgx.Tx, name, slug string) (id int64, uuid string, err error) {
	err = tx.QueryRow(ctx, `with account as (insert into public.billing_accounts (uuid, name, created_at, updated_at) values (gen_random_uuid(), $1, now(), now()) returning id)
		insert into public.organizations (uuid, name, slug, billing_account_id, created_at, updated_at)
		select gen_random_uuid(), $1, $2, id, now(), now() from account returning id, uuid::text`, name, slug).Scan(&id, &uuid)

	return id, uuid, err
}

// newOrganization makes an organization and its administrator, whose role grants what the
// seeded organizations' does. People reach the portal's API by session, so the checks sign
// in as this one.
func newOrganization(ctx context.Context, tx pgx.Tx, name, slug string) (id int64, uuid string, user int64, admin map[string]string, err error) {
	if id, uuid, err = bareOrganization(ctx, tx, name, slug); err != nil {
		return
	}
	password, email := rand.Text(), slug+"@example.test"
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return
	}
	if err = tx.QueryRow(ctx, `insert into public.users (name, email, password, email_verified_at, created_at, updated_at)
		values ('Temporary SDK admin', $1, $2, now(), now(), now()) returning id`, email, string(hashed)).Scan(&user); err != nil {
		return
	}
	var role int64
	if err = tx.QueryRow(ctx, `insert into public.roles (name, guard_name, organization_id, display_name, is_default, created_at, updated_at)
		values ('organization-admin', 'web', $1, 'Organization administrator', true, now(), now()) returning id`, id).Scan(&role); err != nil {
		return
	}
	for _, granted := range []struct {
		sql  string
		args []any
	}{
		{`insert into public.organization_user (organization_id, user_id) values ($1, $2)`, []any{id, user}},
		{`insert into public.role_has_permissions (permission_id, role_id)
			select permission_id, $1 from public.role_has_permissions where role_id =
				(select id from public.roles where name = 'organization-admin' and organization_id <> $2 order by id limit 1)`, []any{role, id}},
		{`insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
			select $1, model_type, $2, $3 from public.model_has_roles order by role_id limit 1`, []any{role, user, id}},
	} {
		if _, err = tx.Exec(ctx, granted.sql, granted.args...); err != nil {
			return
		}
	}

	return id, uuid, user, map[string]string{"email": email, "password": password}, nil
}

// create makes the records in one transaction, so a failure leaves nothing.
func (f *fixture) create(ctx context.Context, telemetry, dashboard bool) error {
	tx, err := f.conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var failed error
	one := func(into any, sql string, args ...any) {
		if failed == nil {
			failed = tx.QueryRow(ctx, sql, args...).Scan(into)
		}
	}
	do := func(sql string, args ...any) {
		if failed == nil {
			_, failed = tx.Exec(ctx, sql, args...)
		}
	}

	id, uuid, user, admin, err := newOrganization(ctx, tx, "Temporary SDK check", f.slug)
	if err != nil {
		return err
	}
	_, foreign, err := bareOrganization(ctx, tx, "Temporary SDK isolation check", f.slug+"-foreign")
	if err != nil {
		return err
	}

	devices := make([]string, 3)
	for i, code := range []string{"one", "two", "private"} {
		one(&devices[i], `insert into public.devices (uuid, organization_id, code, name, presence, runtime_seen_at, created_at, updated_at)
			values (gen_random_uuid(), $1, $2, 'SDK fixture ' || $2, 'online', now() - interval '1 minute', now(), now()) returning uuid::text`, id, code)
	}
	var workflow, workflowUUID, alert string
	one(&workflow, `insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, updated_by, created_at, updated_at)
		values (gen_random_uuid(), $1, 'SDK fixture boundary', '{"schema_version":"automation-workflow.v1","nodes":[],"edges":[]}', '[]', repeat('a', 64), $2, now(), now())
		returning id::text`, id, user)
	one(&workflowUUID, `select uuid::text from public.automation_workflows where id = $1`, workflow)
	deploy := func(generation int, status, hash string, definition any) (deployment, uuid string) {
		encoded, err := json.Marshal(definition)
		if err != nil && failed == nil {
			failed = err
		}
		one(&deployment, `insert into public.automation_deployments (uuid, automation_workflow_id, created_by, created_at, generation, draft_revision, target, status, definition_hash, definition)
			values (gen_random_uuid(), $1, $2, now(), $3, 1, 'active', $4, repeat($5, 64), $6) returning id::text`, workflow, user, generation, status, hash, string(encoded))
		one(&uuid, `select uuid::text from public.automation_deployments where id = $1`, deployment)

		return deployment, uuid
	}
	deployment, _ := deploy(1, "applied", "a", map[string]any{"binding": map[string]any{"device_uuid": devices[0]}})

	var stored map[string]any
	if telemetry {
		stored = map[string]any{}
		newUUID := func() (made string) {
			one(&made, `select gen_random_uuid()::text`)

			return made
		}
		configuration, parameter, latitude, longitude := newUUID(), newUUID(), newUUID(), newUUID()
		at := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Second)
		reading := func(parameter, key, unit string, value float64) map[string]any {
			return map[string]any{"parameter_uuid": parameter, "key": key, "label": "Temperature", "data_type": "number", "unit": unit, "value": value,
				"quality": "good", "observed_at": at.Format(time.RFC3339), "received_at": at.Format(time.RFC3339), "timestamp_source": "source", "historical": false}
		}
		observe := func(event string, reading map[string]any) {
			encoded, _ := json.Marshal(reading)
			do(`insert into device_runtime.observations (event_uuid, organization_uuid, device_uuid, configuration_uuid, parameter_uuid, received_at, observed_at, reading)
				values ($1, $2, $3, $4, $5, $6, $6, $7)`, event, uuid, devices[0], configuration, reading["parameter_uuid"], at, string(encoded))
		}
		do(`update public.devices set last_applied_configuration_uuid = $1 where uuid = $2`, configuration, devices[0])
		temperature := reading(parameter, "temperature", "°C", 21.5)
		encoded, _ := json.Marshal(temperature)
		do(`insert into device_runtime.latest (organization_uuid, device_uuid, configuration_uuid, parameter_uuid, received_at, reading) values ($1, $2, $3, $4, $5, $6)`,
			uuid, devices[0], configuration, parameter, at, string(encoded))
		observe(newUUID(), temperature)

		boundary := map[string]any{
			"binding": map[string]any{"schema_version": "location-binding.v1", "uuid": newUUID(), "revision": 1, "organization_uuid": uuid, "device_uuid": devices[0],
				"configuration_uuid": configuration, "generation": 1, "latitude_parameter_uuid": latitude, "longitude_parameter_uuid": longitude,
				"accuracy_parameter_uuid": nil, "pairing": "same_event", "max_age_seconds": 3600, "max_future_skew_seconds": 30, "allow_unknown_accuracy": true},
			"geometry": map[string]any{"type": "Polygon", "coordinates": [][][]float64{{{-115, 51}, {-113, 51}, {-113, 52}, {-115, 52}, {-115, 51}}}},
		}
		_, version := deploy(2, "succeeded", "b", boundary)
		events := make([]string, 3)
		for i := range events {
			events[i] = newUUID()
			readings := []map[string]any{reading(latitude, "latitude", "deg", 51.5)}
			if i < 2 { // The last position lacks its longitude.
				readings = append(readings, reading(longitude, "longitude", "deg", -114.1))
			}
			for _, reading := range readings {
				observe(events[i], reading)
			}
			event, _ := json.Marshal(map[string]any{"schema_version": "telemetry.committed.v1", "event_id": events[i], "telemetry_id": events[i], "sequence": "",
				"organization_uuid": uuid, "device_uuid": devices[0], "configuration_uuid": configuration, "generation": 1, "readings": readings})
			// Rows already published never enter the live broker or the rules.
			do(`with sent as (insert into device_runtime.telemetry_outbox (telemetry_uuid, organization_uuid, event, created_at, published_at)
					values ($1, $2, $3, $4, now()) returning sequence)
				insert into device_runtime.telemetry_events (sequence, telemetry_uuid, organization_uuid, device_uuid, configuration_uuid, generation, received_at)
				select sequence, $1::uuid, $2::uuid, $5::uuid, $6::uuid, 1, $4::timestamptz from sent`, events[i], uuid, string(event), at, devices[0], configuration)
		}
		if dashboard {
			// A stopped execution: its stored state is read, and it runs and sends nothing.
			definition, _ := json.Marshal(boundary)
			state, _ := json.Marshal(map[string]any{"condition": "unknown", "active": false, "last_event_id": events[2], "expires_at": nil})
			do(`update public.automation_workflows set applied_deployment_uuid = $1, deployment_status = 'applied' where uuid = $2`, version, workflowUUID)
			do(`insert into device_runtime.rule_executions (operation_uuid, rule_uuid, organization_uuid, device_uuid, definition, definition_hash, state, enabled, stopped_reason, started_at, updated_at)
				values ($1, $2, $3, $4, $5, repeat('b', 64), $6, false, 'Verification fixture is stopped', now(), now())`,
				version, workflowUUID, uuid, devices[0], string(definition), string(state))
		}
		stored = map[string]any{"parameter": parameter, "configuration": configuration, "from": at.Add(-time.Minute).Format(time.RFC3339),
			"to": at.Add(time.Minute).Format(time.RFC3339), "latitude": latitude, "events": events, "version": version}
	}
	one(&alert, `insert into public.automation_alerts (uuid, organization_id, automation_workflow_id, automation_deployment_id, episode, activated_at, created_at, updated_at)
		values (gen_random_uuid(), $1, $2, $3, 1, now(), now(), now()) returning uuid::text`, id, workflow, deployment)
	if failed != nil {
		return failed
	}
	f.written = map[string]any{"organization": uuid, "foreign": foreign, "devices": devices, "alert": alert, "workflow": workflowUUID,
		"admin": admin, "telemetry": nil}
	if stored != nil {
		f.written["telemetry"] = stored
	}

	return tx.Commit(ctx)
}

// remove deletes everything of the temporary organizations, and what the checks added.
func (f *fixture) remove(ctx context.Context) error {
	const (
		organizations = `(select id from public.organizations where slug in ($1, $1 || '-foreign'))`
		uuids         = `(select uuid from public.organizations where slug in ($1, $1 || '-foreign'))`
		applications  = `(select id from public.integration_applications where organization_id in ` + organizations + `)`
		hooks         = `(select id from public.integration_webhooks where integration_application_id in ` + applications + `)`
		person        = `(select id from public.users where email = $1 || '@example.test')`
	)
	tx, err := f.conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var accounts []int64
	if err := tx.QueryRow(ctx, `select coalesce(array_agg(billing_account_id), '{}') from public.organizations where slug in ($1, $1 || '-foreign')`, f.slug).Scan(&accounts); err != nil {
		return err
	}
	// The history is many compressed chunks: a delete without a fixed time and organizations
	// in its text unpacks every one of them.
	var since time.Time
	var made []string
	if err := tx.QueryRow(ctx, `select coalesce(min(created_at), now()), coalesce(array_agg(uuid::text), '{}') from public.organizations where slug in ($1, $1 || '-foreign')`, f.slug).
		Scan(&since, &made); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf(`delete from device_runtime.observations where received_at > '%s' and organization_uuid = any('{%s}'::uuid[])`,
		since.Add(-time.Hour).UTC().Format(time.RFC3339), strings.Join(made, ","))); err != nil {
		return fmt.Errorf("device_runtime.observations: %w", err)
	}
	for _, statement := range []string{
		`delete from public.integration_webhook_attempts where integration_webhook_delivery_id in
			(select id from public.integration_webhook_deliveries where integration_webhook_id in ` + hooks + `)`,
		`delete from public.integration_webhook_deliveries where integration_webhook_id in ` + hooks,
		`delete from public.integration_webhooks where id in ` + hooks,
		`delete from public.personal_access_tokens where tokenable_type like '%IntegrationApplication' and tokenable_id in ` + applications,
		`delete from public.integration_applications where id in ` + applications,
		`delete from public.integration_events where organization_id in ` + organizations,
		`delete from public.integration_streams where organization_id in ` + organizations,
		`delete from public.dashboards where organization_id in ` + organizations,
		`delete from device_runtime.rule_executions where organization_uuid in ` + uuids,
		`delete from device_runtime.telemetry_events where organization_uuid in ` + uuids,
		`delete from device_runtime.telemetry_outbox where organization_uuid in ` + uuids,
		`delete from device_runtime.latest where organization_uuid in ` + uuids,
		`delete from device_runtime.usage_data_points where organization_uuid in ` + uuids,
		`delete from public.automation_alert_devices where automation_alert_id in (select id from public.automation_alerts where organization_id in ` + organizations + `)`,
		`delete from public.automation_alerts where organization_id in ` + organizations,
		`delete from public.automation_deployments where automation_workflow_id in (select id from public.automation_workflows where organization_id in ` + organizations + `)`,
		`delete from public.automation_workflows where organization_id in ` + organizations,
		`delete from public.device_configurations where device_id in (select id from public.devices where organization_id in ` + organizations + `)`,
		`delete from public.devices where organization_id in ` + organizations,
		`delete from public.device_profile_artifacts where device_profile_id in (select id from public.device_profiles where organization_id in ` + organizations + `)`,
		`delete from public.device_profiles where organization_id in ` + organizations,
		`delete from public.activity_log where organization_id in ` + organizations + ` or causer_type like '%User' and causer_id in ` + person,
		`delete from public.model_has_roles where organization_id in ` + organizations,
		`delete from public.organization_user where organization_id in ` + organizations,
		`delete from public.role_has_permissions where role_id in (select id from public.roles where organization_id in ` + organizations + `)`,
		`delete from public.roles where organization_id in ` + organizations,
		`delete from public.organizations where id in ` + organizations,
		`delete from public.users where id in ` + person,
	} {
		if _, err := tx.Exec(ctx, statement, f.slug); err != nil {
			return fmt.Errorf("%s: %w", strings.Fields(statement)[2], err)
		}
	}
	if _, err := tx.Exec(ctx, `delete from public.billing_accounts where id = any($1)`, accounts); err != nil {
		return err
	}

	return tx.Commit(ctx)
}
