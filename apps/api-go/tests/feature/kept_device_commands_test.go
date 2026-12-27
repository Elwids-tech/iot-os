package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"app/domain/devices"
	"app/support/php"
	"app/tests"
)

// What the recorded cases of commands.* leave out: the direct send's refusals, and
// overrides between people and organizations. The devices are the commands' fixture:
// Command 31 takes commands itself, VAV 33 is collected and its mode has an automatic
// value.
const (
	keptPlain, keptPlainConfiguration         = "00000000-0000-4000-8000-0000000c0d01", "00000000-0000-4000-8000-0000000c0c01"
	keptCollected, keptCollectedConfiguration = "00000000-0000-4000-8000-0000000c0d03", "00000000-0000-4000-8000-0000000c0c03"
	keptSetpoint, keptMode                    = "00000000-0000-4000-8000-0000000c0a01", "00000000-0000-4000-8000-0000000c0b01"
	keptModeState                             = "00000000-0000-4000-8000-0000000c0b02"
)

type keptCommands struct {
	t      *testing.T
	client *laraveltest.Client
	acme   string
	events int
}

func keepCommands(t *testing.T, with ...laraveltest.Option) *keptCommands {
	t.Helper()
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_URL": agreeingRuntime(t), "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken, "IOT_BUILDING_WRITES_ENABLED": "true"}, with...)
	exec(t, client, recordedSQL(t, "commands.setup"))

	return &keptCommands{t: t, client: client, acme: value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)}
}

func (k *keptCommands) signIn(email string) *tests.Browser {
	k.t.Helper()
	browser := tests.NewBrowser(k.t, k.client.Client)
	browser.SignIn(email)

	return browser
}

func (k *keptCommands) ask(browser *tests.Browser, status int, method, path string, body any) *webtest.Response {
	k.t.Helper()
	res := browser.Send(method, path, body, nil)
	if res.Status != status {
		k.t.Fatalf("%s %s answered %d, not %d: %s", method, path, res.Status, status, res.Body)
	}

	return res
}

// send commands a device's parameter directly and returns the command's UUID.
func (k *keptCommands) send(browser *tests.Browser, status int, device, configuration, parameter, key string, value any, override map[string]any) string {
	k.t.Helper()
	body := map[string]any{"configuration_uuid": configuration, "parameter_uuid": parameter, "idempotency_key": key, "value": value}
	if override != nil {
		body["override"] = override
	}
	res := k.ask(browser, status, http.MethodPost, "/api/v1/organizations/"+k.acme+"/devices/"+device+"/commands/send", body)
	var made struct {
		Data struct {
			UUID string `json:"uuid"`
		} `json:"data"`
	}
	json.Unmarshal([]byte(res.Body), &made)

	return made.Data.UUID
}

// outcome is the runtime's report on a command.
func (k *keptCommands) outcome(device, command, status string) {
	k.t.Helper()
	k.events++
	res := tests.NewBrowser(k.t, k.client.Client).Send(http.MethodPost, "/api/internal/devices/events", map[string]any{
		"uuid": fmt.Sprintf("00000000-0000-4000-8000-aaaa3%07d", k.events), "type": "command.status.v1",
		"payload": map[string]any{"organization_uuid": k.acme, "device_uuid": device, "command_uuid": command, "status": status},
	}, asRuntime)
	if res.Status != http.StatusOK {
		k.t.Fatalf("the runtime's report answered %d %s", res.Status, res.Body)
	}
}

func (k *keptCommands) is(want, query string, args ...any) {
	k.t.Helper()
	if got := value[string](k.t, k.client, query, args...); got != want {
		k.t.Errorf("got %s, not %s, from %s", got, want, query)
	}
}

func keptKey(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-aaaa4%07d", n) }

func Test_device_command_sent_directly_is_sent_once_and_refused_whole(t *testing.T) {
	k := keepCommands(t)
	const counts = `select (select count(*) from public.device_commands c join public.devices d on d.id = c.device_id where d.uuid = '` + keptPlain + `' and c.parameter_uuid = '` + keptSetpoint + `')
		|| ' ' || (select count(*) from public.device_outbox where type = 'device.command.v1')`
	before := value[int64](t, k.client, `select count(*) from public.device_outbox where type = 'device.command.v1'`)
	after := func(commands, sent int64) {
		t.Helper()
		k.is(fmt.Sprintf("%d %d", commands, before+sent), counts)
	}

	// Reading a device is not commanding it.
	vik := k.signIn("viewer@example.test")
	k.send(vik, http.StatusForbidden, keptPlain, keptPlainConfiguration, keptSetpoint, keptKey(1), 10, nil)
	// Another organization's device is not found, whichever organization is named.
	asha := k.signIn("admin@example.test")
	harbour := value[string](t, k.client, `select uuid::text from public.organizations where slug = 'harbour-shop'`)
	exec(t, k.client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select r.id, 'App\Domain\Shared\Models\User', u.id, r.organization_id from public.roles r join public.organizations o on o.id = r.organization_id, public.users u
		where o.slug = 'harbour-shop' and r.name = 'organization-admin' and u.email = 'admin@example.test' on conflict do nothing`)
	k.ask(asha, http.StatusNotFound, http.MethodPost, "/api/v1/organizations/"+harbour+"/devices/"+keptPlain+"/commands/send",
		map[string]any{"configuration_uuid": keptPlainConfiguration, "parameter_uuid": keptSetpoint, "idempotency_key": keptKey(2), "value": 10})
	// A configuration the device no longer runs is refused.
	k.send(asha, http.StatusConflict, keptPlain, keptCollectedConfiguration, keptSetpoint, keptKey(3), 10, nil)
	after(0, 0)

	first := k.send(asha, http.StatusCreated, keptPlain, keptPlainConfiguration, keptSetpoint, keptKey(4), 10, nil)
	after(1, 1)
	res := k.ask(asha, http.StatusCreated, http.MethodPost, "/api/v1/organizations/"+k.acme+"/devices/"+keptPlain+"/commands/send",
		map[string]any{"configuration_uuid": keptPlainConfiguration, "parameter_uuid": keptSetpoint, "idempotency_key": keptKey(4), "value": 10})
	if !strings.Contains(res.Body, first) {
		t.Errorf("the same send again answered %s, not command %s", res.Body, first)
	}
	k.send(asha, http.StatusConflict, keptPlain, keptPlainConfiguration, keptSetpoint, keptKey(4), 11, nil)
	k.send(asha, http.StatusConflict, keptPlain, keptPlainConfiguration, keptSetpoint, keptKey(5), 10, nil)
	after(1, 1)

	// The runtime receives what was asked for, once.
	k.is(fmt.Sprintf("%s %s %s 10", k.acme, keptPlain, first), `select concat_ws(' ', payload->>'organization_uuid', payload->>'device_uuid', payload->>'command_uuid', payload->>'value')
		from public.device_outbox where type = 'device.command.v1' and payload->>'command_uuid' = ?`, first)
	// Its outcome makes room for the next.
	k.outcome(keptPlain, first, "observed")
	k.send(asha, http.StatusCreated, keptPlain, keptPlainConfiguration, keptSetpoint, keptKey(6), 12, nil)
	after(2, 2)
}

// Who may release an override: its own person, and whoever holds the permission for
// other people's (spec 040 US4). The fixture's commander may command and nothing more.
func Test_device_override_is_released_by_its_person_or_an_administrator(t *testing.T) {
	k := keepCommands(t)
	exec(t, k.client, recordedSQL(t, "commands.grant"))
	asha, vik := k.signIn("admin@example.test"), k.signIn("viewer@example.test")
	path := "/api/v1/organizations/" + k.acme
	release := func(browser *tests.Browser, status int) string {
		t.Helper()
		res := k.ask(browser, status, http.MethodPost, path+"/devices/"+keptCollected+"/overrides/release", map[string]any{"parameter_uuid": keptMode})
		var made struct {
			Data struct {
				UUID string `json:"uuid"`
			} `json:"data"`
		}
		json.Unmarshal([]byte(res.Body), &made)

		return made.Data.UUID
	}
	const open = `select coalesce(string_agg(value::text || ' ' || u.email, ','), 'none') from public.overrides o left join public.users u on u.id = o.made_by where o.released_at is null`

	k.outcome(keptCollected, k.send(asha, http.StatusCreated, keptCollected, keptCollectedConfiguration, keptMode, keptKey(11), 1, map[string]any{"duration": "until_released"}), "observed")
	k.is("1 admin@example.test", open)
	release(vik, http.StatusForbidden)
	// The automatic value sent as an ordinary command is the same act.
	k.send(vik, http.StatusForbidden, keptCollected, keptCollectedConfiguration, keptMode, keptKey(12), 0, nil)
	k.is("1 admin@example.test", open)

	// Another value makes the override theirs, to release themselves.
	k.outcome(keptCollected, k.send(vik, http.StatusCreated, keptCollected, keptCollectedConfiguration, keptMode, keptKey(13), 2, map[string]any{"duration": "one_hour"}), "observed")
	k.is("2 viewer@example.test", open)
	k.outcome(keptCollected, release(vik, http.StatusCreated), "observed")
	k.is("none", open)
	k.is("released viewer@example.test", `select ended || ' ' || u.email from public.overrides o join public.users u on u.id = o.released_by order by o.id desc limit 1`)

	// An administrator releases what somebody else made.
	k.outcome(keptCollected, k.send(vik, http.StatusCreated, keptCollected, keptCollectedConfiguration, keptMode, keptKey(14), 2, map[string]any{"duration": "until_released"}), "observed")
	k.outcome(keptCollected, release(asha, http.StatusCreated), "observed")
	k.is("none", open)
	k.is("released admin@example.test", `select ended || ' ' || u.email from public.overrides o join public.users u on u.id = o.released_by order by o.id desc limit 1`)
}

func Test_device_overrides_stay_inside_their_organization(t *testing.T) {
	k := keepCommands(t)
	asha, nora := k.signIn("admin@example.test"), k.signIn("nobody@example.test")
	k.outcome(keptCollected, k.send(asha, http.StatusCreated, keptCollected, keptCollectedConfiguration, keptMode, keptKey(21), 1, map[string]any{"duration": "until_released"}), "observed")
	exec(t, k.client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select r.id, 'App\Domain\Shared\Models\User', u.id, r.organization_id from public.roles r join public.organizations o on o.id = r.organization_id, public.users u
		where o.slug = 'harbour-shop' and r.name = 'organization-admin' and u.email = 'nobody@example.test'`)
	exec(t, k.client, `delete from public.organization_user where organization_id = (select id from public.organizations where slug = 'acme-manufacturing')
		and user_id = (select id from public.users where email = 'nobody@example.test')`)
	harbour := value[string](t, k.client, `select uuid::text from public.organizations where slug = 'harbour-shop'`)
	commands := value[string](t, k.client, `select count(*)::text from public.device_commands`)

	theirs, own := "/api/v1/organizations/"+k.acme, "/api/v1/organizations/"+harbour
	parameter := map[string]any{"parameter_uuid": keptMode}
	k.ask(nora, http.StatusForbidden, http.MethodGet, theirs+"/overrides", nil)
	k.ask(nora, http.StatusForbidden, http.MethodGet, theirs+"/devices/"+keptCollected+"/overrides", nil)
	k.ask(nora, http.StatusForbidden, http.MethodPost, theirs+"/devices/"+keptCollected+"/overrides/release", parameter)
	k.ask(nora, http.StatusForbidden, http.MethodPut, theirs+"/settings/override-duration", map[string]any{"default_duration": "one_hour"})
	if res := k.ask(nora, http.StatusOK, http.MethodGet, own+"/overrides", nil); !strings.Contains(res.Body, `"data":[]`) {
		t.Errorf("Harbour Shop lists %s", res.Body)
	}
	k.ask(nora, http.StatusNotFound, http.MethodGet, own+"/devices/"+keptCollected+"/overrides", nil)
	k.ask(nora, http.StatusNotFound, http.MethodPost, own+"/devices/"+keptCollected+"/overrides/release", parameter)

	k.is("1 "+commands+" four_hours", `select (select count(*) from public.overrides where released_at is null) || ' ' || (select count(*) from public.device_commands)
		|| ' ' || (select override_default_duration from public.organizations where slug = 'acme-manufacturing')`)
}

// A release the runtime never reports on is uncertain after its deadline, and counts as
// not released: the override stays listed, people are told once, nothing is sent again.
func Test_device_override_release_without_an_outcome_is_told_once(t *testing.T) {
	k := keepCommands(t)
	asha := k.signIn("admin@example.test")
	now := k.client.Now()
	k.outcome(keptCollected, k.send(asha, http.StatusCreated, keptCollected, keptCollectedConfiguration, keptMode, keptKey(31), 1, map[string]any{"duration": "one_hour"}), "observed")
	const state = `select concat_ws(' ', (select count(*) from public.device_commands where origin = 'override_release'),
		(select status from public.device_commands where origin = 'override_release'), release_failed_at is not null, released_at is null,
		(select count(*) from public.automation_alerts where kind = 'override_unreleased' and cleared_at is null),
		(select count(*) > 0 from public.notifications where data->>'kind' = 'override_unreleased')) from public.overrides`
	run := func(at time.Duration, want string) {
		t.Helper()
		k.client.TravelTo(now.Add(at))
		k.client.Command("overrides:release").AssertSuccessful()
		k.is(want, state)
	}
	// Sent at the second it is due, and not one sooner.
	run(60*time.Minute-time.Second, "0 f t 0 f")
	run(60*time.Minute, "1 pending f t 0 f")
	run(60*time.Minute+10*time.Second, "1 pending f t 0 f")
	run(65*time.Minute, "1 uncertain t t 1 t")
	told := value[int64](t, k.client, `select count(*) from public.notifications`)
	run(90*time.Minute, "1 uncertain t t 1 t")
	if again := value[int64](t, k.client, `select count(*) from public.notifications`); again != told {
		t.Errorf("%d notifications became %d", told, again)
	}
}

// Times are kept in whole seconds: one asked for between two is not released before it.
func Test_device_override_is_never_released_before_the_time_asked_for(t *testing.T) {
	k := keepCommands(t)
	asha := k.signIn("admin@example.test")
	asked := k.client.Now().UTC().Truncate(time.Second).Add(2*time.Hour + 400*time.Millisecond)
	k.send(asha, http.StatusCreated, keptCollected, keptCollectedConfiguration, keptMode, keptKey(41), 1,
		map[string]any{"release_at": asked.Format("2006-01-02T15:04:05.000Z")})
	k.is(asked.Truncate(time.Second).Add(time.Second).Format("2006-01-02 15:04:05"),
		`select to_char(override_release_at at time zone 'utc', 'YYYY-MM-DD HH24:MI:SS') from public.device_commands order by id desc limit 1`)
}

// A point that reads off automatic with no override of the platform's is overridden at the
// building, as long as its server vouched for the value, however long ago.
func Test_device_override_at_the_building_needs_a_value_its_server_vouched_for(t *testing.T) {
	reading := ""
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/internal/measurements/latest-batch" {
			fmt.Fprintf(w, `{"data":{"%s":{"data":[{"parameter_uuid":"%s","value":2,"observed_at":"2026-01-01T05:00:00Z","received_at":"2026-01-01T05:00:00Z",%s}],"presence":"offline"}}}`,
				keptCollected, keptModeState, reading)

			return
		}
		w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(runtime.Close)
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_URL": runtime.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken, "IOT_BUILDING_WRITES_ENABLED": "true"})
	exec(t, client, recordedSQL(t, "commands.setup"))
	k := &keptCommands{t: t, client: client, acme: value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)}
	asha := k.signIn("admin@example.test")
	for _, c := range []struct {
		reading string
		listed  bool
	}{
		{`"quality":"good"`, true},
		{`"quality":"stale"`, true},
		{`"quality":"uncertain","uncertain":true`, false},
		{`"quality":"stale","uncertain":true`, false},
	} {
		reading = c.reading
		res := k.ask(asha, http.StatusOK, http.MethodGet, "/api/v1/organizations/"+k.acme+"/overrides", nil)
		if listed := strings.Contains(res.Body, `"made":"building"`); listed != c.listed {
			t.Errorf("%s: listed %t, want %t: %s", c.reading, listed, c.listed, res.Body)
		}
	}
}

// Reading a device's commands settles those whose time ran out, but not one whose outcome
// arrives, or that is confirmed, at that moment: what happened stands.
func Test_device_command_keeps_an_outcome_that_arrives_while_it_is_read(t *testing.T) {
	between := &interruption{}
	k := keepCommands(t, between)
	asha := k.signIn("admin@example.test")
	list := func() string {
		return k.ask(asha, http.StatusOK, http.MethodGet, "/api/v1/organizations/"+k.acme+"/devices/"+keptPlain+"/commands", nil).Body
	}
	apply := func(uuid string) string {
		view, err := devices.CommandForApplication(k.client.Context(), value[int64](t, k.client, `select id from public.device_commands where uuid = ?`, uuid))
		if err != nil {
			t.Fatal(err)
		}

		return string(php.Encode(view))
	}
	// meanwhile happens between finding the overdue commands and settling them.
	meanwhile := func(change, uuid string) {
		between.within("c.outstanding_key is not null", func(ctx context.Context) {
			if _, err := db.Exec(ctx, change, uuid); err != nil {
				t.Error(err)
			}
		})
	}
	const state = `select concat_ws(' ', status, outstanding_key is null, diagnostic) from public.device_commands where uuid = ?`
	for i, read := range []func(string) string{func(string) string { return list() }, apply} {
		overdue := k.send(asha, http.StatusCreated, keptPlain, keptPlainConfiguration, keptSetpoint, keptKey(51+i), 10+i, nil)
		k.client.Travel(time.Minute)
		meanwhile(`update public.device_commands set status = 'observed', outstanding_key = null, completed_at = now() where uuid = ?`, overdue)
		if body := read(overdue); !strings.Contains(body, `"status":"observed"`) {
			t.Errorf("the outcome is read as %s", body)
		}
		k.is("observed t", state, overdue)
		k.is("0", `select count(*)::text from public.integration_events where type = 'command.status.v1' and snapshot->>'command_uuid' = ? and snapshot->>'status' = 'uncertain'`, overdue)

		// One nobody reported on is uncertain, as before.
		silent := k.send(asha, http.StatusCreated, keptPlain, keptPlainConfiguration, keptSetpoint, keptKey(61+i), 20+i, nil)
		k.client.Travel(time.Minute)
		if body := read(silent); !strings.Contains(body, `"status":"uncertain"`) {
			t.Errorf("a command without an outcome is read as %s", body)
		}
	}

	// One confirmed at its last moment was sent: it is not cancelled.
	exec(t, k.client, `update public.device_commands set status = 'prepared', outstanding_key = 'last-moment', expires_at = now() - interval '1 year' where idempotency_key = ?`, keptKey(61))
	last := value[string](t, k.client, `select uuid::text from public.device_commands where idempotency_key = ?`, keptKey(61))
	meanwhile(`update public.device_commands set status = 'pending', expires_at = now() + interval '1 year', diagnostic = null where uuid = ?`, last)
	list()
	k.is("pending f", state, last)
}

// Whatever settles a device's commands and overrides takes the device first, so that a
// release falling due while an overdue command of its point is settled waits, and is sent,
// and so that reading the commands waits as well.
func Test_device_override_is_released_while_an_overdue_command_of_its_point_is_settled(t *testing.T) {
	client, owner := tests.NewCommitted(t, map[string]string{"DEVICE_RUNTIME_URL": agreeingRuntime(t), "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken, "IOT_BUILDING_WRITES_ENABLED": "true"})
	exec(t, client, recordedSQL(t, "commands.setup"))
	k := &keptCommands{t: t, client: client, acme: value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)}
	asha := k.signIn("admin@example.test")
	hour := map[string]any{"duration": "one_hour"}
	k.outcome(keptCollected, k.send(asha, http.StatusCreated, keptCollected, keptCollectedConfiguration, keptMode, keptKey(71), 1, hour), "observed")
	client.Travel(59 * time.Minute)
	k.send(asha, http.StatusCreated, keptCollected, keptCollectedConfiguration, keptMode, keptKey(72), 2, hour)
	client.Travel(2 * time.Minute)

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
	// meanwhile runs act while a settlement holds the device, and lets the settlement take
	// the override once act waits.
	meanwhile := func(act func() error) {
		t.Helper()
		settling, err := holder.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer settling.Rollback(ctx)
		if _, err := settling.Exec(ctx, `select 1 from public.devices where uuid = $1 for update`, keptCollected); err != nil {
			t.Fatal(err)
		}
		acted := make(chan error, 1)
		go func() { acted <- act() }()
		for tries, waiting := 0, 0; waiting == 0; tries++ {
			if err := watcher.QueryRow(ctx, `select count(*) from pg_stat_activity where datname = current_database() and wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if tries == 300 {
				t.Fatal("it never waited for the device")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if _, err := settling.Exec(ctx, `select 1 from public.overrides where released_at is null for update`); err != nil {
			t.Fatal(err)
		}
		if err := settling.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-acted; err != nil {
			t.Fatal(err)
		}
	}
	meanwhile(func() error {
		_, err := devices.CommandForApplication(client.Context(), value[int64](t, client, `select max(id) from public.device_commands`))

		return err
	})
	k.is("uncertain", `select status from public.device_commands order by id desc limit 1`)
	meanwhile(func() error {
		_, err := devices.ReleaseDueOverrides(client.Context())

		return err
	})
	k.is("sent f", `select case when release_command_id is null then 'not sent' else 'sent' end || ' ' || left((release_failed_at is not null)::text, 1) from public.overrides where released_at is null`)
}
