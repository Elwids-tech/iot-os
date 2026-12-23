package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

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
)

type keptCommands struct {
	t      *testing.T
	client *laraveltest.Client
	acme   string
	events int
}

func keepCommands(t *testing.T) *keptCommands {
	t.Helper()
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_URL": agreeingRuntime(t), "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken, "IOT_BUILDING_WRITES_ENABLED": "true"})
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
	run(59*time.Minute, "0 f t 0 f")
	run(61*time.Minute, "1 pending f t 0 f")
	run(61*time.Minute+10*time.Second, "1 pending f t 0 f")
	run(65*time.Minute, "1 uncertain t t 1 t")
	told := value[int64](t, k.client, `select count(*) from public.notifications`)
	run(90*time.Minute, "1 uncertain t t 1 t")
	if again := value[int64](t, k.client, `select count(*) from public.notifications`); again != told {
		t.Errorf("%d notifications became %d", told, again)
	}
}
