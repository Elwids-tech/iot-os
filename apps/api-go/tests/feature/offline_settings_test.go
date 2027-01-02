package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/domain/adapters"
	"app/domain/devices"
	"app/tests"
)

// Offline alert settings and mutes (spec 018, US5). Asha (admin@example.test) is Acme
// Manufacturing's administrator and only a moderator at Harbour Shop; Vik
// (viewer@example.test) may look at Acme's devices. Acme's "Pump monitor" profile has two
// pumps behind the line gateway, in the pump house of a site, and a tank a data source
// polls every 15 minutes, elsewhere.

const (
	pumpProfile   = "00000000-0000-4000-8000-000000018a01"
	dockProfile   = "00000000-0000-4000-8000-000000018a02"
	riverPumpOne  = "00000000-0000-4000-8000-000000018d01"
	riverPumpTwo  = "00000000-0000-4000-8000-000000018d02"
	tankMeter     = "00000000-0000-4000-8000-000000018d03"
	retiredPump   = "00000000-0000-4000-8000-000000018d04"
	dockSensor    = "00000000-0000-4000-8000-000000018d05"
	pumpSite      = "00000000-0000-4000-8000-000000018e01"
	pumpHouse     = "00000000-0000-4000-8000-000000018e02"
	dockPlace     = "00000000-0000-4000-8000-000000018e03"
	pumpGateway   = "00000000-0000-4000-8000-0000000fa002"
	pumpMute      = "00000000-0000-4000-8000-000000018b01"
	offlineAction = "offline_settings"
)

const offlineSetup = `do $$
declare
	acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
	harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
	pumps bigint; dock bigint; pump_artifact bigint; dock_artifact bigint; adapter bigint; collected bigint; site_type bigint; dock_type bigint;
	revision uuid := '00000000-0000-4000-8000-000000018f01';
	anyone bigint := (select id from public.users order by id limit 1);
begin
	insert into public.device_profiles (uuid, organization_id, code, name, created_at, updated_at) values ('` + pumpProfile + `', acme, 'pump-monitor', 'Pump monitor', now(), now()) returning id into pumps;
	insert into public.device_profiles (uuid, organization_id, code, name, created_at, updated_at) values ('` + dockProfile + `', harbour, 'dock', 'Dock sensor', now(), now()) returning id into dock;
	insert into public.device_profile_artifacts (uuid, device_profile_id, revision, definition_hash, definition, compiled_at) values (gen_random_uuid(), pumps, 1, repeat('a', 64), '{"parameters":[]}', now()) returning id into pump_artifact;
	insert into public.device_profile_artifacts (uuid, device_profile_id, revision, definition_hash, definition, compiled_at) values (gen_random_uuid(), dock, 1, repeat('b', 64), '{"parameters":[]}', now()) returning id into dock_artifact;
	insert into public.entity_types (uuid, organization_id, key, name, top_level, accepts_devices, parent_type_keys, member_type_keys, preset_keys, created_at, updated_at) values (gen_random_uuid(), acme, 'pump-site', 'Pump site', true, true, '[]', '[]', '[]', now(), now()) returning id into site_type;
	insert into public.entity_types (uuid, organization_id, key, name, top_level, accepts_devices, parent_type_keys, member_type_keys, preset_keys, created_at, updated_at) values (gen_random_uuid(), harbour, 'dock-site', 'Dock', true, true, '[]', '[]', '[]', now(), now()) returning id into dock_type;
	insert into public.entities (id, uuid, organization_id, entity_type_id, parent_id, name, path_name, path, depth, created_at, updated_at) values
		(180001, '` + pumpSite + `', acme, site_type, null, 'River site', 'River-site', 'River-site', 0, now(), now()),
		(180002, '` + pumpHouse + `', acme, site_type, 180001, 'Pump house', 'Pump-house', 'River-site/Pump-house', 1, now(), now()),
		(180003, '` + dockPlace + `', harbour, dock_type, null, 'Dock', 'Dock', 'Dock', 0, now(), now());
	insert into public.entity_closure (ancestor_id, descendant_id, depth) values (180001, 180001, 0), (180002, 180002, 0), (180001, 180002, 1), (180003, 180003, 0);
	insert into public.device_discovery_candidates (id, uuid, organization_id, sparkplug_gateway_id, source_device_id, metrics) values
		(180011, gen_random_uuid(), acme, 880002, 'pump-1', '[]'), (180012, gen_random_uuid(), acme, 880002, 'pump-2', '[]');
	insert into public.devices (id, uuid, organization_id, code, name, lifecycle, applied_configuration_uuid, last_applied_configuration_uuid, device_discovery_candidate_id, entity_id, created_at, updated_at) values
		(180021, '` + riverPumpOne + `', acme, 'pump-1', 'Pump 1', 'active', '00000000-0000-4000-8000-000000018c01', '00000000-0000-4000-8000-000000018c01', 180011, 180002, now(), now()),
		(180022, '` + riverPumpTwo + `', acme, 'pump-2', 'Pump 2', 'active', '00000000-0000-4000-8000-000000018c02', '00000000-0000-4000-8000-000000018c02', 180012, 180002, now(), now()),
		(180023, '` + tankMeter + `', acme, 'tank', 'Tank', 'active', '00000000-0000-4000-8000-000000018c03', '00000000-0000-4000-8000-000000018c03', null, null, now(), now()),
		(180024, '` + retiredPump + `', acme, 'retired', 'Retired pump', 'archived', null, '00000000-0000-4000-8000-000000018c04', null, null, now(), now()),
		(180025, '` + dockSensor + `', harbour, 'dock-1', 'Dock sensor 1', 'active', '00000000-0000-4000-8000-000000018c05', '00000000-0000-4000-8000-000000018c05', null, 180003, now(), now());
	insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
		('00000000-0000-4000-8000-000000018c01', 180021, pump_artifact, 1, repeat('c', 64), '{}', now()), ('00000000-0000-4000-8000-000000018c02', 180022, pump_artifact, 1, repeat('c', 64), '{}', now()),
		('00000000-0000-4000-8000-000000018c03', 180023, pump_artifact, 1, repeat('c', 64), '{}', now()), ('00000000-0000-4000-8000-000000018c04', 180024, pump_artifact, 1, repeat('c', 64), '{}', now()),
		('00000000-0000-4000-8000-000000018c05', 180025, dock_artifact, 1, repeat('c', 64), '{}', now());
	insert into public.device_adapters (uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, status, applied_revision_uuid, desired_revision_uuid, created_by, created_at, updated_at)
		values ('00000000-0000-4000-8000-000000018f02', acme, pump_artifact, 'Tank service', '', '[]', '{"type":"poll","interval_seconds":900}', 'running', null, null, anyone, now(), now()) returning id into adapter;
	insert into public.device_adapter_candidates (uuid, organization_id, device_adapter_id, source_device_id, sparkplug_device_id, preview, last_seen_at, created_at, updated_at)
		values (gen_random_uuid(), acme, adapter, 'tank', 'tank', '{}', now(), now(), now()) returning id into collected;
	insert into public.device_installations (uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid, manufacturer_serial, started_at, created_by, created_at, updated_at)
		values (gen_random_uuid(), acme, 180023, collected, revision, 'tank', now(), anyone, now(), now());
end $$`

type offline struct {
	t      *testing.T
	client *laraveltest.Client
	asha   *tests.Browser
	// acme and harbour are the organizations' paths.
	acme, harbour string
	// intervals is how often the runtime says each device reports; nil when it is down.
	intervals map[string]int
	events    int
}

func newOffline(t *testing.T) *offline {
	t.Helper()
	o := &offline{t: t, intervals: map[string]int{}}
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/connectivity" || o.intervals == nil {
			w.WriteHeader(http.StatusServiceUnavailable)

			return
		}
		known := []any{}
		for uuid := range strings.SplitSeq(r.URL.Query().Get("devices"), ",") {
			if interval, reports := o.intervals[uuid]; reports {
				known = append(known, map[string]any{"device_uuid": uuid, "state": "monitored", "monitoring_since": "2026-01-10T09:00:00Z", "last_heard_at": "2026-01-10T09:00:00Z",
					"last_observed_at": nil, "anchor_at": nil, "reporting_interval_seconds": interval, "readings_counted": 9, "poll_interval_seconds": nil,
					"offline_after_seconds": 900, "offline_after_automatic": true, "suppressed_by_gateway": false, "interruption": nil})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"devices": known})
	}))
	t.Cleanup(runtime.Close)
	o.client = tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken, "DEVICE_RUNTIME_URL": runtime.URL, "IOT_ADAPTERS_ENABLED": "true"})
	exec(t, o.client, hostedDevices)
	exec(t, o.client, offlineSetup)
	// The recorded alerts are over, and the line gateway's connection has a password that can be read.
	exec(t, o.client, `update public.automation_alerts set cleared_at = now() where cleared_at is null`)
	exec(t, o.client, `update public.sparkplug_connections set password = (select password from public.sparkplug_connections where id != 880001 order by id limit 1) where id = 880001`)
	path := func(slug string) string {
		return "/api/v1/organizations/" + value[string](t, o.client, `select uuid::text from public.organizations where slug = ?`, slug)
	}
	o.asha, o.acme, o.harbour = signedInPerson(t, o.client, "admin@example.test"), path("acme-manufacturing"), path("harbour-shop")

	return o
}

func (o *offline) send(who *tests.Browser, method, path string, body any, want int) map[string]any {
	o.t.Helper()
	res := who.Send(method, path, body, nil)
	if res.Status != want {
		o.t.Fatalf("%s %s %v answered %d, want %d: %s", method, path, body, res.Status, want, res.Body)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal([]byte(res.Body), &decoded); err != nil {
		o.t.Fatalf("not JSON: %s", res.Body)
	}

	return decoded
}

func (o *offline) data(method, path string, body any) map[string]any {
	o.t.Helper()

	return object(o.t, o.send(o.asha, method, path, body, http.StatusOK)["data"])
}

func profilePath(uuid string) string { return "/device-profiles/" + uuid + "/connectivity" }
func devicePath(uuid string) string  { return "/devices/" + uuid + "/connectivity" }

// told is what the runtime is told since the last look: "device generation enabled style after poll grace".
func (o *offline) told() string {
	o.t.Helper()
	lines := value[string](o.t, o.client, `select coalesce(string_agg(d.name || ' ' || (x.payload ->> 'generation') || ' ' || (x.payload ->> 'enabled') || ' ' || (x.payload ->> 'style') || ' '
			|| coalesce(x.payload ->> 'offline_after_seconds', 'automatic') || ' ' || coalesce(x.payload ->> 'poll_interval_seconds', '-') || ' ' || (x.payload ->> 'grace_seconds'), E'\n' order by x.id), '')
		from public.device_outbox x join public.devices d on d.uuid = (x.payload ->> 'device_uuid')::uuid where x.type = 'device.connectivity-settings.v1'`)
	messages := value[string](o.t, o.client, `select coalesce(json_agg(json_build_object('uuid', uuid, 'type', type, 'payload', payload)), '[]')::text
		from public.device_outbox where type = 'device.connectivity-settings.v1'`)
	var sent []json.RawMessage
	if err := json.Unmarshal([]byte(messages), &sent); err != nil {
		o.t.Fatal(err)
	}
	for _, message := range sent {
		tests.AssertConforms(o.t, tests.InternalSchema(o.t, "control/device.connectivity-settings.v1.schema.json"), string(message))
	}
	exec(o.t, o.client, `delete from public.device_outbox where type = 'device.connectivity-settings.v1'`)

	return lines
}

func (o *offline) wasTold(want string) {
	o.t.Helper()
	if got := o.told(); got != want {
		o.t.Errorf("the runtime was told\n%s\nwant\n%s", got, want)
	}
}

// episode reports a device's episode, its affected devices it alone.
func (o *offline) episode(device, transition string, number int) {
	o.t.Helper()
	o.reported(map[string]any{"kind": "device", "device_uuid": device, "connection_uuid": nil, "edge_node_id": nil, "adapter_uuid": nil}, transition, number, device)
}

func (o *offline) gatewayEpisode(transition string, number int, affected ...string) {
	o.t.Helper()
	o.reported(map[string]any{"kind": "gateway", "device_uuid": nil, "connection_uuid": pipeConnection, "edge_node_id": "line-1", "adapter_uuid": nil}, transition, number, affected...)
}

func (o *offline) reported(subject map[string]any, transition string, number int, affected ...string) {
	o.t.Helper()
	o.events++
	now := o.client.Now().UTC()
	res := tests.NewBrowser(o.t, o.client.Client).Send(http.MethodPost, "/api/internal/devices/events", map[string]any{
		"uuid": fmt.Sprintf("00000000-0000-4000-8000-0000018%05d", o.events), "type": "device.connectivity.v1", "payload": map[string]any{
			"organization_uuid": organizationUUID(o.t, o.client, "acme-manufacturing"), "subject": subject, "episode": number, "transition": transition, "cause": "missed_check_in",
			"offline_since": now.Add(-time.Hour).Format(time.RFC3339), "at": now.Format(time.RFC3339), "last_heard_at": nil, "last_observed_at": nil,
			"offline_after_seconds": 900, "offline_after_automatic": true, "reporting_interval_seconds": nil, "poll_interval_seconds": nil,
			"grace_seconds": 120, "settings_generation": 0, "affected_device_uuids": affected, "stop_reason": nil,
		}}, asRuntime)
	if res.Status != http.StatusOK || strings.TrimSpace(res.Body) != `{"ok":true}` {
		o.t.Fatalf("the episode answers %d %s", res.Status, res.Body)
	}
}

// inbox is the alerts a list shows, "subject severity" each.
func (o *offline) inbox(query string) string {
	o.t.Helper()
	lines := []string{}
	for _, one := range list(o.t, o.send(o.asha, http.MethodGet, o.acme+"/alerts?condition=active"+query, nil, http.StatusOK)["data"]) {
		alert := object(o.t, one)
		if subject, isObject := alert["subject"].(map[string]any); isObject {
			lines = append([]string{fmt.Sprintf("%s %s", subject["name"], alert["severity"])}, lines...)
		}
	}

	return strings.Join(lines, ", ")
}

func (o *offline) shows(query, want string) {
	o.t.Helper()
	if got := o.inbox(query); got != want {
		o.t.Errorf("the inbox%s shows %q, want %q", query, got, want)
	}
}

func (o *offline) mute(uuid, kind, target string, lasting time.Duration, want int) map[string]any {
	o.t.Helper()

	return o.send(o.asha, http.MethodPost, o.acme+"/connectivity/mutes", map[string]any{"uuid": uuid, "target_type": kind, "target_uuid": target,
		"until": o.client.Now().UTC().Add(lasting).Format(time.RFC3339), "reason": "Replacing the seals"}, want)
}

func (o *offline) strangers(method, path string, body any) {
	o.t.Helper()
	guest := tests.NewBrowser(o.t, o.client.Client)
	if method != http.MethodGet {
		o.send(guest, method, path, body, 419)
		guest.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	}
	o.send(guest, method, path, body, http.StatusUnauthorized)
	o.send(signedInPerson(o.t, o.client, "nobody@example.test"), method, path, body, http.StatusForbidden)
	if method != http.MethodGet {
		o.send(signedInPerson(o.t, o.client, "viewer@example.test"), method, path, body, http.StatusForbidden)
	}
}

func Test_profileConnectivity_show(t *testing.T) {
	o := newOffline(t)
	path := o.acme + profilePath(pumpProfile)
	shown := o.data(http.MethodGet, path, nil)
	settings, defaults, check := object(t, shown["settings"]), object(t, shown["defaults"]), object(t, shown["reporting_check"])
	if shown["revision"] != float64(0) || settings["enabled"] != nil || settings["offline_after_seconds"] != nil || defaults["enabled"] != true || defaults["offline_after_seconds"] != nil ||
		defaults["grace_seconds"] != float64(120) || defaults["severity"] != "warning" || shown["devices_total"] != float64(3) || check["available"] != true || check["total"] != float64(0) {
		t.Errorf("the profile shows %v", shown)
	}

	// Another organization's profile is not found, in either organization's path.
	o.send(o.asha, http.MethodGet, o.acme+profilePath(dockProfile), nil, http.StatusNotFound)
	o.send(o.asha, http.MethodGet, o.harbour+profilePath(pumpProfile), nil, http.StatusNotFound)
	o.strangers(http.MethodGet, path, nil)
	o.send(signedInPerson(t, o.client, "viewer@example.test"), http.MethodGet, path, nil, http.StatusOK)
}

func Test_profileConnectivity_update(t *testing.T) {
	o := newOffline(t)
	path := o.acme + profilePath(pumpProfile)
	draft := func() string {
		return value[string](t, o.client, `select status || draft_revision || updated_at::text from public.device_profiles where uuid = ?`, pumpProfile)
	}
	was := draft()

	// Every device of the profile that is not archived is told, each at its own next generation.
	saved := o.data(http.MethodPut, path, map[string]any{"revision": 0, "offline_after_seconds": 259200, "style": "connects_to_report", "severity": "critical"})
	if settings := object(t, saved["settings"]); saved["revision"] != float64(1) || settings["offline_after_seconds"] != float64(259200) || settings["severity"] != "critical" || settings["grace_seconds"] != nil {
		t.Errorf("saved %v", saved)
	}
	o.wasTold("Pump 1 1 true connects_to_report 259200 - 120\nPump 2 1 true connects_to_report 259200 - 120\nTank 1 true connects_to_report 259200 900 120")
	if is := draft(); is != was {
		t.Errorf("saving changed the profile's draft from %s to %s", was, is)
	}

	// Severity is not the runtime's business, and saving the same again changes nothing.
	o.data(http.MethodPut, path, map[string]any{"revision": 1, "offline_after_seconds": 259200, "style": "connects_to_report", "severity": "info"})
	again := o.data(http.MethodPut, path, map[string]any{"revision": 2, "offline_after_seconds": 259200, "style": "connects_to_report", "severity": "info", "enabled": nil})
	if again["revision"] != float64(2) {
		t.Errorf("saving the same again made revision %v", again["revision"])
	}
	o.wasTold("")

	// A device that has its own value is told only of what reaches it.
	o.data(http.MethodPut, o.acme+devicePath(riverPumpOne), map[string]any{"revision": 0, "overrides": map[string]any{"grace_seconds": 30}})
	o.wasTold("Pump 1 2 true connects_to_report 259200 - 30")
	o.data(http.MethodPut, path, map[string]any{"revision": 2, "offline_after_seconds": 259200, "style": "connects_to_report", "severity": "info", "grace_seconds": 60})
	o.wasTold("Pump 2 2 true connects_to_report 259200 - 60\nTank 2 true connects_to_report 259200 900 60")

	o.send(o.asha, http.MethodPut, path, map[string]any{"revision": 2}, http.StatusConflict)
	for field, wrong := range map[string]any{"offline_after_seconds": 59, "grace_seconds": 3601, "severity": "urgent", "style": "sometimes", "enabled": "perhaps", "revision": -1} {
		body := map[string]any{"revision": 3}
		body[field] = wrong
		refusedOn(t, o.send(o.asha, http.MethodPut, path, body, http.StatusUnprocessableEntity), field)
	}
	refusedOn(t, o.send(o.asha, http.MethodPut, path, map[string]any{"revision": 3, "offline_after_seconds": 604801}, http.StatusUnprocessableEntity), "offline_after_seconds")
	o.send(o.asha, http.MethodPut, o.acme+profilePath(dockProfile), map[string]any{"revision": 0}, http.StatusNotFound)
	o.strangers(http.MethodPut, path, map[string]any{"revision": 3})
	o.wasTold("")

	log := value[string](t, o.client, `select string_agg(event || ' ' || subject_name || ' ' || (select string_agg(k, ',' order by k) from jsonb_object_keys(attribute_changes -> 'attributes') k), E'\n' order by id)
		from public.activity_log where event like ?`, "%."+offlineAction+".saved")
	if want := "device_profile.offline_settings.saved Pump monitor offline_after_seconds,severity,style\ndevice_profile.offline_settings.saved Pump monitor severity\n" +
		"device.offline_settings.saved Pump 1 grace_seconds\ndevice_profile.offline_settings.saved Pump monitor grace_seconds"; log != want {
		t.Errorf("the activity log holds\n%s", log)
	}
}

// The devices that go longer without reporting than their Offline after allows (FR-004a).
func Test_offline_settings_reporting_check(t *testing.T) {
	o := newOffline(t)
	o.intervals = map[string]int{riverPumpOne: 3600, riverPumpTwo: 600, tankMeter: 1200}
	path := o.acme + profilePath(pumpProfile)
	check := object(t, o.data(http.MethodPut, path, map[string]any{"revision": 0, "offline_after_seconds": 1800})["reporting_check"])
	lines := []string{}
	for _, one := range list(t, check["devices"]) {
		entry := object(t, one)
		lines = append(lines, fmt.Sprintf("%v every %v polled %v after %v suggests %v", entry["name"], entry["reporting_interval_seconds"], entry["poll_interval_seconds"],
			entry["offline_after_seconds"], entry["suggested_offline_after_seconds"]))
	}
	if got, want := strings.Join(lines, "\n"), "Pump 1 every 3600 polled <nil> after 1800 suggests 10800\nTank every 1200 polled 900 after 1800 suggests 4500"; got != want || check["total"] != float64(2) {
		t.Errorf("the check lists %v\n%s", check["total"], got)
	}
	if warning := object(t, o.data(http.MethodGet, o.acme+devicePath(riverPumpOne), nil)["warning"]); warning["suggested_offline_after_seconds"] != float64(10800) {
		t.Errorf("the device is warned %v", warning)
	}
	if shown := o.data(http.MethodGet, o.acme+devicePath(riverPumpTwo), nil); shown["warning"] != nil {
		t.Errorf("a device that reports in time is warned %v", shown["warning"])
	}

	// The suggestion, as the pump's own value, settles it; automatic is never warned of.
	o.data(http.MethodPut, o.acme+devicePath(riverPumpOne), map[string]any{"revision": 0, "overrides": map[string]any{"offline_after_seconds": 10800}})
	if check := object(t, o.data(http.MethodGet, path, nil)["reporting_check"]); check["total"] != float64(1) {
		t.Errorf("after the suggestion the check lists %v", check)
	}
	o.intervals = nil
	if check := object(t, o.data(http.MethodGet, path, nil)["reporting_check"]); check["available"] != false || check["total"] != float64(0) {
		t.Errorf("with the runtime down the check says %v", check)
	}
}

func Test_deviceConnectivity_update(t *testing.T) {
	o := newOffline(t)
	path := o.acme + devicePath(riverPumpOne)
	o.data(http.MethodPut, o.acme+profilePath(pumpProfile), map[string]any{"revision": 0, "enabled": false, "severity": "critical"})
	o.told()
	shown := o.data(http.MethodPut, path, map[string]any{"revision": 0, "overrides": map[string]any{"enabled": true, "offline_after_seconds": 7200, "style": "connects_to_report"}})
	effective, from := object(t, shown["effective"]), object(t, shown["inherited_from"])
	if shown["revision"] != float64(1) || effective["enabled"] != true || effective["offline_after_seconds"] != float64(7200) || effective["severity"] != "critical" || effective["grace_seconds"] != float64(120) ||
		from["enabled"] != "device" || from["offline_after_seconds"] != "device" || from["style"] != "device" || from["severity"] != "profile" || from["grace_seconds"] != "default" || shown["mute"] != nil {
		t.Errorf("the device shows %v", shown)
	}
	o.wasTold("Pump 1 2 true connects_to_report 7200 - 120")
	o.send(o.asha, http.MethodPut, path, map[string]any{"revision": 0, "overrides": map[string]any{}}, http.StatusConflict)

	// Without overrides it follows its profile again.
	back := o.data(http.MethodPut, path, map[string]any{"revision": 1, "overrides": map[string]any{}})
	if from := object(t, back["inherited_from"]); from["enabled"] != "profile" || from["offline_after_seconds"] != "automatic" {
		t.Errorf("without overrides the device shows %v", back)
	}
	o.wasTold("Pump 1 3 false stays_connected automatic - 120")

	// A data source's device always connects to report.
	refusedOn(t, o.send(o.asha, http.MethodPut, o.acme+devicePath(tankMeter), map[string]any{"revision": 0, "overrides": map[string]any{"style": "stays_connected"}}, http.StatusUnprocessableEntity), "overrides.style")
	tank := o.data(http.MethodPut, o.acme+devicePath(tankMeter), map[string]any{"revision": 0, "overrides": map[string]any{"enabled": true}})
	if object(t, tank["effective"])["style"] != "connects_to_report" || object(t, tank["inherited_from"])["style"] != "adapter" || object(t, tank["style_locked"])["reason"] != "adapter" {
		t.Errorf("the tank shows %v", tank)
	}

	refusedOn(t, o.send(o.asha, http.MethodPut, path, map[string]any{"revision": 2}, http.StatusUnprocessableEntity), "overrides")
	refusedOn(t, o.send(o.asha, http.MethodPut, path, map[string]any{"revision": 2, "overrides": map[string]any{"grace_seconds": -1}}, http.StatusUnprocessableEntity), "overrides.grace_seconds")
	o.send(o.asha, http.MethodPut, o.acme+devicePath(retiredPump), map[string]any{"revision": 0, "overrides": map[string]any{"enabled": false}}, http.StatusConflict)
	o.send(o.asha, http.MethodPut, o.acme+devicePath(dockSensor), map[string]any{"revision": 0, "overrides": map[string]any{}}, http.StatusNotFound)
	o.strangers(http.MethodPut, path, map[string]any{"revision": 2, "overrides": map[string]any{}})

	// What the runtime reconciles against carries the same settings and generations.
	res := tests.NewBrowser(t, o.client.Client).Send(http.MethodGet, "/api/internal/devices/state", nil, asRuntime)
	var state struct {
		Devices []struct {
			UUID         string         `json:"uuid"`
			Connectivity map[string]any `json:"connectivity"`
		} `json:"devices"`
	}
	if err := json.Unmarshal([]byte(res.Body), &state); err != nil {
		t.Fatal(err)
	}
	held := map[string]string{}
	for _, device := range state.Devices {
		c := device.Connectivity
		held[device.UUID] = fmt.Sprintf("%v %v %v %v", c["generation"], c["enabled"], c["style"], c["poll_interval_seconds"])
	}
	if held[riverPumpOne] != "3 false stays_connected <nil>" || held[riverPumpTwo] != "1 false stays_connected <nil>" || held[tankMeter] != "2 true connects_to_report 900" {
		t.Errorf("the state holds %v", held)
	}
}

// An alert takes the severity set for its device, and a gateway's the highest of those
// behind it.
func Test_offline_alerts_take_their_severity(t *testing.T) {
	o := newOffline(t)
	o.data(http.MethodPut, o.acme+profilePath(pumpProfile), map[string]any{"revision": 0, "severity": "info"})
	o.data(http.MethodPut, o.acme+devicePath(riverPumpTwo), map[string]any{"revision": 0, "overrides": map[string]any{"severity": "critical"}})
	o.episode(riverPumpOne, "opened", 1)
	o.gatewayEpisode("opened", 1, riverPumpOne, riverPumpTwo)
	o.shows("", "Pump 1 info, Line gateway critical")
}

func Test_connectivityMute_store(t *testing.T) {
	o := newOffline(t)
	path := o.acme + "/connectivity/mutes"
	// Open before the mute: it stays in the inbox.
	o.episode(riverPumpOne, "opened", 1)
	made := object(t, o.mute(pumpMute, "device", riverPumpOne, 10*time.Minute, http.StatusCreated)["data"])
	if target := object(t, made["target"]); target["type"] != "device" || target["name"] != "Pump 1" || made["reason"] != "Replacing the seals" || object(t, made["created_by"])["name"] == "" || made["ended_at"] != nil {
		t.Errorf("made %v", made)
	}
	if shown := object(t, o.data(http.MethodGet, o.acme+devicePath(riverPumpOne), nil)["mute"]); shown["uuid"] != pumpMute {
		t.Errorf("the device shows the mute %v", shown)
	}
	o.shows("", "Pump 1 warning")

	// The next one opens out of sight, and is in the event log only once it is shown.
	o.episode(riverPumpOne, "cleared", 1)
	o.episode(riverPumpOne, "opened", 2)
	o.episode(riverPumpTwo, "opened", 1)
	o.shows("", "Pump 2 warning")
	o.shows("&muted=1", "Pump 1 warning")
	logged := func() string {
		return value[string](t, o.client, `select coalesce(string_agg(title || ' ' || status || ' ' || active, ', ' order by id), '') from public.notification_events where source = 'connectivity' and title like '%Pump 1'`)
	}
	if got := logged(); got != "Device offline: Pump 1 firing false, Device offline: Pump 1 resolved false" {
		t.Errorf("the event log holds %s", got)
	}

	// Sent again it is the same mute; for something else it is refused.
	o.mute(pumpMute, "device", riverPumpOne, 10*time.Minute, http.StatusOK)
	o.mute(pumpMute, "device", riverPumpTwo, 10*time.Minute, http.StatusConflict)
	if mutes := value[int64](t, o.client, `select count(*) from public.connectivity_mutes`); mutes != 1 {
		t.Errorf("%d mutes", mutes)
	}

	// Nothing is shown while it lasts; once its time has come the scheduler shows it.
	if shown, err := devices.RevealMuted(o.client.Context()); shown != 0 || err != nil {
		t.Errorf("showed %d early: %v", shown, err)
	}
	exec(t, o.client, `update public.connectivity_mutes set until = now() - interval '1 day'`)
	if shown, err := devices.RevealMuted(o.client.Context()); shown != 1 || err != nil {
		t.Errorf("showed %d: %v", shown, err)
	}
	if shown, err := devices.RevealMuted(o.client.Context()); shown != 0 || err != nil {
		t.Errorf("showed %d again: %v", shown, err)
	}
	o.shows("", "Pump 1 warning, Pump 2 warning")
	if got := logged(); !strings.HasSuffix(got, ", Device offline: Pump 1 firing true") {
		t.Errorf("the event log holds %s", got)
	}

	body := func(edit func(map[string]any)) map[string]any {
		sent := map[string]any{"uuid": "00000000-0000-4000-8000-000000018b02", "target_type": "device", "target_uuid": riverPumpOne, "until": o.client.Now().UTC().Add(time.Hour).Format(time.RFC3339)}
		edit(sent)

		return sent
	}
	for field, wrong := range map[string]any{"uuid": "x", "target_type": "site", "target_uuid": nil, "reason": strings.Repeat("a", 501), "until": "soon"} {
		refusedOn(t, o.send(o.asha, http.MethodPost, path, body(func(b map[string]any) { b[field] = wrong }), http.StatusUnprocessableEntity), field)
	}
	for _, lasting := range []time.Duration{-time.Minute, 31 * 24 * time.Hour} {
		refusedOn(t, o.mute("00000000-0000-4000-8000-000000018b02", "device", riverPumpOne, lasting, http.StatusUnprocessableEntity), "until")
	}
	for kind, target := range map[string]string{"device": dockSensor, "place": dockPlace, "profile": dockProfile, "gateway": "00000000-0000-4000-8000-00000000dead"} {
		o.mute("00000000-0000-4000-8000-000000018b02", kind, target, time.Hour, http.StatusNotFound)
	}
	o.strangers(http.MethodPost, path, body(func(map[string]any) {}))
}

// A mute of a place, a gateway or a profile covers the devices in it.
func Test_offline_mutes_cover_their_devices(t *testing.T) {
	for kind, target := range map[string]string{"place": pumpSite, "gateway": pumpGateway, "profile": pumpProfile} {
		t.Run(kind, func(t *testing.T) {
			o := newOffline(t)
			o.mute(pumpMute, kind, target, time.Hour, http.StatusCreated)
			o.episode(riverPumpOne, "opened", 1)
			o.gatewayEpisode("opened", 1, riverPumpOne, riverPumpTwo)
			o.episode(tankMeter, "opened", 1)
			want := "Tank warning"
			if kind == "profile" {
				want = ""
			}
			o.shows("", want)
			if shown := object(t, o.data(http.MethodGet, o.acme+devicePath(riverPumpTwo), nil)["mute"]); object(t, shown["target"])["type"] != kind {
				t.Errorf("the device shows the mute %v", shown)
			}
			// Cleared while muted: it is never shown.
			o.episode(riverPumpOne, "cleared", 1)
			o.data(http.MethodPost, o.acme+"/connectivity/mutes/"+pumpMute+"/end", nil)
			if got := o.inbox(""); strings.Contains(got, "Pump 1") || !strings.Contains(got, "Line gateway") || !strings.Contains(got, "Tank") {
				t.Errorf("after the mute the inbox shows %s", got)
			}
		})
	}
	// A gateway is muted when each device it lists is, and not when one is not.
	o := newOffline(t)
	o.mute(pumpMute, "device", riverPumpOne, time.Hour, http.StatusCreated)
	o.gatewayEpisode("opened", 1, riverPumpOne, riverPumpTwo)
	o.shows("", "Line gateway warning")
	o.gatewayEpisode("cleared", 1, riverPumpOne, riverPumpTwo)
	o.mute("00000000-0000-4000-8000-000000018b02", "device", riverPumpTwo, time.Hour, http.StatusCreated)
	o.gatewayEpisode("opened", 2, riverPumpOne, riverPumpTwo)
	o.shows("", "")
}

func Test_connectivityMute_index(t *testing.T) {
	o := newOffline(t)
	path := o.acme + "/connectivity/mutes"
	o.mute(pumpMute, "place", pumpSite, 2*time.Hour, http.StatusCreated)
	o.mute("00000000-0000-4000-8000-000000018b02", "device", tankMeter, time.Hour, http.StatusCreated)
	o.mute("00000000-0000-4000-8000-000000018b03", "profile", pumpProfile, time.Hour, http.StatusCreated)
	o.data(http.MethodPost, path+"/00000000-0000-4000-8000-000000018b03/end", nil)
	named := func(query string) string {
		names := []string{}
		for _, one := range list(t, o.send(o.asha, http.MethodGet, path+query, nil, http.StatusOK)["data"]) {
			names = append(names, object(t, object(t, one)["target"])["name"].(string))
		}

		return strings.Join(names, ", ")
	}
	for query, want := range map[string]string{"": "Tank, River site", "?target_type=place&target_uuid=" + pumpSite: "River site", "?target_type=device&target_uuid=" + riverPumpOne: "",
		"?target_type=profile&target_uuid=" + pumpProfile + "&include_ended=1": "Pump monitor", "?include_ended=1": "River site, Tank, Pump monitor"} {
		if got := named(query); got != want {
			t.Errorf("%q lists %s, want %s", query, got, want)
		}
	}
	refusedOn(t, o.send(o.asha, http.MethodGet, path+"?target_type=device", nil, http.StatusUnprocessableEntity), "target_uuid")
	o.send(o.asha, http.MethodGet, path+"?target_type=device&target_uuid="+dockSensor, nil, http.StatusNotFound)
	o.strangers(http.MethodGet, path, nil)
	// Harbour Shop's own list knows nothing of Acme's.
	if theirs := list(t, o.send(o.asha, http.MethodGet, o.harbour+"/connectivity/mutes", nil, http.StatusOK)["data"]); len(theirs) != 0 {
		t.Errorf("Harbour Shop lists %v", theirs)
	}
}

func Test_connectivityMute_end(t *testing.T) {
	o := newOffline(t)
	path := o.acme + "/connectivity/mutes/" + pumpMute + "/end"
	o.mute(pumpMute, "device", riverPumpOne, time.Hour, http.StatusCreated)
	o.episode(riverPumpOne, "opened", 1)
	o.shows("", "")
	o.strangers(http.MethodPost, path, nil)
	o.send(o.asha, http.MethodPost, o.acme+"/connectivity/mutes/00000000-0000-4000-8000-00000000dead/end", nil, http.StatusNotFound)

	ended := o.data(http.MethodPost, path, nil)
	if ended["ended_at"] == nil {
		t.Errorf("ended %v", ended)
	}
	o.shows("", "Pump 1 warning")
	if again := o.data(http.MethodPost, path, nil); again["ended_at"] != ended["ended_at"] {
		t.Errorf("ended again at %v", again["ended_at"])
	}
	log := value[string](t, o.client, `select string_agg(event || ' ' || subject_name, ', ' order by id) from public.activity_log where event like 'offline_alerts.%'`)
	if log != "offline_alerts.muted Pump 1, offline_alerts.unmuted Pump 1" {
		t.Errorf("the activity log holds %s", log)
	}
}

// A data source deployed with another poll interval tells the runtime of its devices: how
// long each may be silent counts it. The first recorded deploy of the building server reads
// every minute, here after one that did every 15. It starts its device's configuration
// again after, which sends the settings once more.
func Test_offline_settings_follow_the_poll_interval(t *testing.T) {
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{
		"IOT_ADAPTERS_ENABLED": "true", "QUEUE_CONNECTION": "database", "IOT_ADAPTER_QUEUE_CONNECTION": "database", "IOT_BUILDING_WRITES_ENABLED": "true",
		"DEVICE_MQTT_URL":     "ssl://mqtt.example.test:8883",
		"DEVICE_MQTT_CA_FILE": filepath.Join(tests.Root(), "contracts", "firmware", "fixtures", "settings", "test-ca.crt"),
	})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-servers-deploys.setup"))
	asha := tests.NewBrowser(t, client.Client)
	asha.Clock, asha.Runtime = func(at time.Time) { client.TravelTo(at) }, runtime
	asha.Replay("adapter-servers-deploys.login.admin.csrf-cookie")
	asha.Replay("adapter-servers-deploys.login.admin")
	told := func() string {
		return value[string](t, client, `select coalesce(string_agg(concat_ws(' ', payload ->> 'device_uuid', payload ->> 'style', payload ->> 'poll_interval_seconds'), ',' order by payload ->> 'device_uuid'), '')
			from public.device_outbox x where type = 'device.connectivity-settings.v1'
			and not exists (select 1 from public.device_outbox started where started.type = 'device.activate.v1' and started.id < x.id)`)
	}
	fed := value[string](t, client, `select coalesce(string_agg(d.uuid::text || ' connects_to_report 60', ',' order by d.uuid), '') from public.device_installations i join public.devices d on d.id = i.device_id
		join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id where c.device_adapter_id = 970044 and i.ended_at is null`)
	if fed == "" || told() != "" {
		t.Fatalf("the data source feeds %q and the runtime was told %q before the deploy", fed, told())
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-servers-deploys.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	for _, name := range order {
		example := tests.Recorded(t, name)
		if example.Request.Method == "SQL" {
			exec(t, client, recordedSQL(t, name))

			continue
		}
		if example.Request.Method != "JOB" {
			if !strings.Contains(name, ".viewer.") {
				asha.Replay(name)
			}

			continue
		}
		exec(t, client, `insert into public.device_adapter_revisions (uuid, device_adapter_id, revision, content_hash, definition, secret_snapshot, created_by)
			select '00000000-0000-4000-8000-000000018f03', device_adapter_id, 0, repeat('f', 64), '{"source":{"type":"poll","interval_seconds":900}}', secret_snapshot, created_by
			from public.device_adapter_revisions where device_adapter_id = 970044 order by id limit 1`)
		exec(t, client, `update public.device_adapters set applied_revision_uuid = '00000000-0000-4000-8000-000000018f03' where id = 970044`)
		runtime.Expect(name, example.Runtimes)
		deployment := adapters.DeployAdapter{Operation: value[int64](t, client,
			`select max(id) from public.device_adapter_operations where device_adapter_id = 970044 and status = 'queued'`)}
		if err := deployment.Handle(client.Context()); err != nil {
			t.Fatal(err)
		}
		runtime.Done()

		break
	}
	if got := told(); got != fed {
		t.Errorf("the runtime was told %q, want %q", got, fed)
	}
}

// The assistant and a person's own AI app read a device's offline settings, where each
// comes from, and its mute with its health.
func Test_offline_settings_in_device_health(t *testing.T) {
	agent, _, acme, _ := reachSetup(t)
	health := func() map[string]any {
		t.Helper()
		answer := agent.call("get_device_health", map[string]any{"organization_uuid": acme, "device_uuid": boardMeter})
		if answer.failed {
			t.Fatalf("the device's health: %+v", answer)
		}

		return object(t, answer.Data["connectivity"])
	}
	plain := health()
	if object(t, plain["settings_from"])["severity"] != "default" || plain["mute"] != nil || plain["suggested_offline_after_seconds"] != nil {
		t.Errorf("without settings of its own it answers %v", plain)
	}

	exec(t, agent.client, `update public.devices set connectivity_overrides = '{"severity":"critical","offline_after_seconds":7200}' where uuid = ?`, boardMeter)
	exec(t, agent.client, `insert into public.connectivity_mutes (uuid, organization_id, target_type, target_id, until, reason, created_by, created_at, updated_at)
		select gen_random_uuid(), d.organization_id, 'device', d.id, ?::timestamp, 'Replacing the seals', (select id from public.users order by id limit 1), now(), now() from public.devices d where d.uuid = ?`,
		agent.client.Now().UTC().Add(time.Hour).Format(time.DateTime), boardMeter)
	set := health()
	settings, from, mute := object(t, set["settings"]), object(t, set["settings_from"]), object(t, set["mute"])
	if settings["severity"] != "critical" || settings["offline_after_seconds"] != float64(7200) || from["severity"] != "device" || from["grace_seconds"] != "default" {
		t.Errorf("its settings answer %v from %v", settings, from)
	}
	if mute["reason"] != "Replacing the seals" || object(t, mute["target"])["type"] != "device" || mute["created_by"] != nil {
		t.Errorf("its mute answers %v", mute)
	}
}
