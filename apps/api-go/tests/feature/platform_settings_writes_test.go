package feature_test

import (
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/domain/adapters"
	"app/domain/devices"
	"app/support/platformsettings"
	"app/tests"
)

// Writing to building equipment on the Platform features page (spec 049, US3).

// The very next command is refused once the platform's switch is saved off, and carried out
// once it is on again.
func Test_v1_admin_platformSetting_writes_decide_the_next_command(t *testing.T) {
	client, service := newAgreeable(t, nil)
	exec(t, client, recordedSQL(t, "commands.setup"))
	mona := superIn(t, client)
	if got := settingsOf(t, mona)["building_writes"]; !got.Value || !got.Available || !got.Working || got.Source != "server" {
		t.Errorf("before anything is saved: %+v", got)
	}
	// What a process kept of the other switches does not matter to this one.
	platformsettings.Effective(client.Context())
	turn(t, mona, "building_writes", false)
	if res := sendDamper(t, client, 40); res.Status != http.StatusConflict || !strings.Contains(res.Body, `"deployment_off"`) {
		t.Errorf("a command with writing off answered %d: %s", res.Status, res.Body)
	}
	if asked := service.times("/internal/command-check"); asked != 0 {
		t.Errorf("the runtime was asked %d times", asked)
	}
	turn(t, mona, "building_writes", true)
	if res := sendDamper(t, client, 41); res.Status != http.StatusCreated {
		t.Errorf("a command with writing on again answered %d: %s", res.Status, res.Body)
	}
}

// Every organization's data sources that write are deployed again, without or with the write
// sign-in, and one being deployed at that moment is followed.
func Test_v1_admin_platformSetting_writes_deploy_every_writer_again(t *testing.T) {
	client, service := newAgreeable(t, map[string]string{"DEVICE_MQTT_CA_FILE": tests.Root() + "/contracts/firmware/fixtures/settings/test-ca.crt"})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-servers-deploys.setup"))
	exec(t, client, `update public.device_adapters set status = 'running' where id = 970044`)
	// Another organization writes through a server of its own, and a third connection only reads.
	exec(t, client, `insert into public.adapter_connections select (jsonb_populate_record(null::public.adapter_connections, to_jsonb(c) || jsonb_build_object('id', 970931,
		'uuid', '00000000-0000-4000-8000-000000970931', 'organization_id', (select id from public.organizations where id <> c.organization_id order by id limit 1)))).*
		from public.adapter_connections c where c.id = 970031`)
	exec(t, client, `insert into public.device_adapters select (jsonb_populate_record(null::public.device_adapters, to_jsonb(a) || jsonb_build_object('id', 970944,
		'uuid', '00000000-0000-4000-8000-000000970944', 'applied_revision_uuid', '00000000-0000-4000-8000-000000970955', 'adapter_connection_id', 970931, 'organization_id', (select organization_id from public.adapter_connections where id = 970931)))).*
		from public.device_adapters a where a.id = 970044`)
	exec(t, client, `insert into public.device_adapter_revisions select (jsonb_populate_record(null::public.device_adapter_revisions, to_jsonb(r) || jsonb_build_object('id', 970955,
		'uuid', '00000000-0000-4000-8000-000000970955', 'device_adapter_id', 970944))).*
		from public.device_adapter_revisions r where r.uuid = (select applied_revision_uuid from public.device_adapters where id = 970044)`)
	mona := superIn(t, client)
	const asked = `select string_agg(device_adapter_id || ' ' || n, ', ' order by device_adapter_id) from (select device_adapter_id, count(*) n from public.device_adapter_operations where device_adapter_id in (970044, 970944) group by 1) o`
	deploy := func(source int64) string {
		t.Helper()
		queued := value[int64](t, client, `select coalesce(max(id), 0) from public.device_adapter_operations where device_adapter_id = ? and status = 'queued'`, source)
		if queued == 0 {
			t.Fatalf("no deployment of %d is queued", source)
		}
		if err := (adapters.DeployAdapter{Operation: queued}).Handle(client.Context()); err != nil {
			t.Fatal(err)
		}

		return service.last["/deploy"]
	}

	// Saving what the server says changes nothing, and nothing is deployed.
	turn(t, mona, "building_writes", true)
	if got := value[*string](t, client, asked); got != nil {
		t.Fatalf("deployed without a change: %s", *got)
	}
	turn(t, mona, "building_writes", false)
	if got := value[string](t, client, asked); got != "970044 1, 970944 1" {
		t.Errorf("turned off, asked for %s", got)
	}
	if sent := deploy(970044); strings.Contains(sent, "recorded-writer-password") {
		t.Error("the adapter kept the write sign-in after writing was turned off")
	}
	turn(t, mona, "building_writes", true)
	if sent := deploy(970044); !strings.Contains(sent, "recorded-writer-password") {
		t.Error("the adapter did not get the write sign-in back")
	}
	// The other one was still being deployed, so it waits for that to be over.
	if got := value[string](t, client, asked); got != "970044 2, 970944 1" {
		t.Errorf("turned on again, asked for %s", got)
	}
	if follow := value[int64](t, client, `select count(*) from api_go.jobs where queue = 'device-adapters' and available_at > created_at and payload::text like '%970931%'`); follow != 1 {
		t.Errorf("%d follow-ups are queued", follow)
	}
}

// An override whose time ends while writing is off stays, and says so.
func Test_v1_admin_platformSetting_writes_leave_overrides_in_force(t *testing.T) {
	client, _ := newAgreeable(t, nil)
	exec(t, client, recordedSQL(t, "commands.setup"))
	exec(t, client, recordedSQL(t, "overrides.due.setup"))
	mona := superIn(t, client)
	open := value[int64](t, client, `select count(*) from public.overrides where released_at is null`)
	if open == 0 {
		t.Fatal("no override is in force")
	}
	if got := settingsOf(t, mona)["building_writes"].Effects["overrides_in_force"]; int64(got) != open {
		t.Errorf("%d overrides are counted of %d", got, open)
	}
	exec(t, client, `update public.overrides set release_failed_at = null, release_failure = null, release_command_id = null, release_at = now() - interval '1 minute' where released_at is null`)
	turn(t, mona, "building_writes", false)
	client.Command("overrides:release").AssertSuccessful()
	if left := value[string](t, client, `select string_agg(distinct coalesce(release_failure, 'none'), '|') from public.overrides where released_at is null`); left != "Writing to a building is turned off for this platform. The platform operator turns it on." {
		t.Errorf("not released because %q", left)
	}
	if still := value[int64](t, client, `select count(*) from public.overrides where released_at is null`); still != open {
		t.Errorf("%d overrides are left of %d", still, open)
	}
	if alerts := value[int64](t, client, `select count(*) from public.automation_alerts where kind = 'override_unreleased'`); alerts == 0 {
		t.Error("nobody is told that an override was not released")
	}
}

// An automation that commands a building says why its commands are not sent.
func Test_v1_admin_platformSetting_writes_hold_automations(t *testing.T) {
	client, _ := newAgreeable(t, nil)
	exec(t, client, recordedSQL(t, "automation-commands.setup"))
	turn(t, superIn(t, client), "building_writes", false)
	// The recording's command to a collected device; a later one to any other clears this.
	if err := devices.TickAction(client.Context(), value[string](t, client, `select id from public.automation_actions where id like 'd09%'`)); err != nil {
		t.Fatal(err)
	}
	if held := value[string](t, client, `select coalesce(string_agg(distinct commands_held->>'reason', ','), 'none') from public.automation_deployments where commands_held is not null`); held != "deployment_off" {
		t.Errorf("held for %s", held)
	}
}

func Test_v1_admin_platformSetting_writes_need_adapters(t *testing.T) {
	refusedWithout := func(t *testing.T, client *laraveltest.Client, on bool) *tests.Browser {
		mona := superIn(t, client)
		if got := settingsOf(t, mona)["building_writes"]; got.Value != on || got.Working == on || !got.lacks("adapters_not_installed") {
			t.Errorf("without adapters: %+v", got)
		}

		return mona
	}
	t.Run("off", func(t *testing.T) {
		client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "false", "IOT_BUILDING_WRITES_ENABLED": "false"})
		refuses(t, refusedWithout(t, client, false), "building_writes", "Device adapters are not installed")
	})
	t.Run("on", func(t *testing.T) {
		client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "false", "IOT_BUILDING_WRITES_ENABLED": "true"})
		turn(t, refusedWithout(t, client, true), "building_writes", false)
	})
}
