package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/domain/devices"
	"app/tests"
)

// Moving a profile's devices to its latest version (spec 042, ADR-060): only this build
// serves it, so these tests assert the bodies themselves. The fixture is the device
// configuration one (device-config.setup) with a second revision of "Config meter"
// published: Config 42 can move; Config 45 has a draft it has not activated; Config 46's
// source has a new birth certificate.

const (
	migrationProfile = "00000000-0000-4000-8000-0000000d2001"
	config42         = "00000000-0000-4000-8000-0000000d2062"
	config45         = "00000000-0000-4000-8000-0000000d2065"
	config46         = "00000000-0000-4000-8000-0000000d2066"
	migrationRun     = "00000000-0000-4000-8000-00000042e001"
)

// migrating is the fixture, a signed-in admin and viewer, and the organization's paths.
type migrating struct {
	t       *testing.T
	client  *laraveltest.Client
	runtime *tests.Runtime
	asha    *tests.Browser
	vik     *tests.Browser
	base    string
	reports int
}

func newMigrating(t *testing.T) *migrating {
	t.Helper()
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"QUEUE_CONNECTION": "database"})
	exec(t, client, recordedSQL(t, "device-config.setup"))
	// Revision 2: Temperature relabelled, the other reported parameters dropped, Serial kept.
	exec(t, client, `do $$
		declare
			profile bigint := (select id from public.device_profiles where uuid = '00000000-0000-4000-8000-0000000d2001');
			asha bigint := (select id from public.users where email = 'admin@example.test');
		begin
			update public.device_profile_artifacts set status = 'retired' where device_profile_id = profile;
			insert into public.device_profile_artifacts (uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, compiled_by, created_at, updated_at)
			values ('00000000-0000-4000-8000-00000042a002', profile, 2, repeat('d', 64), '{"name": "Config meter", "parameters": [
				{"uuid": "00000000-0000-4000-8000-0000000d2021", "key": "temperature", "label": "Probe temperature", "kind": "measurement", "data_type": "number", "reports_state": true, "accepts_command": false, "ingress_conversion": null},
				{"uuid": "00000000-0000-4000-8000-0000000d2026", "key": "serial", "label": "Serial", "kind": "attribute", "data_type": "string", "reports_state": false}]}',
				'active', '2026-01-11 09:00:00+00', asha, '2026-01-11 09:00:00+00', '2026-01-11 09:00:00+00');
			update public.device_profiles set revision = 2 where id = profile;
			-- Config 45 has saved a draft with another mapping and not activated it.
			update public.devices set draft = '{"artifact_uuid": "00000000-0000-4000-8000-0000000d2011", "candidate_uuid": "00000000-0000-4000-8000-0000000d2055",
				"birth_revision": 1, "mappings": [{"parameter_uuid": "00000000-0000-4000-8000-0000000d2021", "metric": "setpoint"}]}'
			where code = 'cfg-45';
		end $$`)
	m := &migrating{t: t, client: client, runtime: runtime, asha: tests.NewBrowser(t, client.Client), vik: tests.NewBrowser(t, client.Client)}
	for email, browser := range map[string]*tests.Browser{"admin@example.test": m.asha, "viewer@example.test": m.vik} {
		if res := browser.SignIn(email); res.Status != http.StatusOK {
			t.Fatalf("%s is not signed in: %d %s", email, res.Status, res.Body)
		}
	}
	org := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	m.base = "/api/v1/organizations/" + org + "/device-profiles/" + migrationProfile + "/migrations"

	return m
}

func (m *migrating) send(browser *tests.Browser, method, path string, body any) (int, map[string]any) {
	m.t.Helper()
	res := browser.Send(method, m.base+path, body, nil)
	var decoded map[string]any
	if len(res.Body) > 0 {
		if err := json.Unmarshal([]byte(res.Body), &decoded); err != nil {
			m.t.Fatalf("%s %s answered %d with a body that is not JSON: %s", method, path, res.Status, res.Body)
		}
	}

	return res.Status, decoded
}

// runJob runs the queued migration jobs, oldest first, as the worker would, with the
// runtime checking each configuration it is asked to.
func (m *migrating) runJob(validations int) {
	m.t.Helper()
	queued := `from api_go.jobs where payload::text like '%MigrateProfileDevices%'`
	jobs, err := db.Select[struct {
		ID      int64
		Payload string
	}](m.client.Context(), `select id, payload::text as payload `+queued+` order by id`)
	if err != nil || len(jobs) == 0 {
		m.t.Fatalf("no migration job was queued: %v", err)
	}
	exec(m.t, m.client, `delete `+queued)
	var exchanges []tests.RuntimeExchange
	for range validations {
		var exchange tests.RuntimeExchange
		exchange.Request.Method, exchange.Request.Path = http.MethodPost, "/internal/validate"
		exchange.Response.Status, exchange.Response.Body = http.StatusOK, `{"data": {"valid": true}}`
		exchanges = append(exchanges, exchange)
	}
	m.runtime.Expect("migration job", exchanges)
	for _, queuedJob := range jobs {
		var envelope struct {
			Data devices.MigrateProfileDevices `json:"data"`
		}
		if err := json.Unmarshal([]byte(queuedJob.Payload), &envelope); err != nil || envelope.Data.Run == 0 {
			m.t.Fatalf("the queued job is %s", queuedJob.Payload)
		}
		job := envelope.Data
		if err := job.Handle(m.client.Context()); err != nil {
			m.t.Fatal(err)
		}
	}
	m.runtime.Done()
}

// answer reports what the runtime made of a device's activation.
func (m *migrating) answer(device, kind string) {
	m.t.Helper()
	state := value[string](m.t, m.client, `select json_build_object('organization_uuid', o.uuid, 'device_uuid', d.uuid, 'generation', d.deployment_generation,
			'operation_uuid', op.uuid, 'configuration_uuid', d.desired_configuration_uuid, 'presence', 'online', 'diagnostic', 'The probe is unplugged.')::text
		from public.devices d join public.organizations o on o.id = d.organization_id
		join public.device_operations op on op.device_id = d.id and op.generation = d.deployment_generation where d.uuid = ?::uuid`, device)
	var payload map[string]any
	if err := json.Unmarshal([]byte(state), &payload); err != nil {
		m.t.Fatal(err)
	}
	if kind == "device.applied.v1" {
		delete(payload, "diagnostic")
	}
	m.reports++
	report := map[string]any{"uuid": fmt.Sprintf("00000000-0000-4000-8000-00000042f%03d", m.reports), "type": kind, "payload": payload}
	runtime := tests.NewBrowser(m.t, m.client.Client)
	if res := runtime.Send(http.MethodPost, "/api/internal/devices/events", report, asRuntime); res.Status != http.StatusOK {
		m.t.Fatalf("the runtime's %s answered %d %s", kind, res.Status, res.Body)
	}
}

func Test_profile_migration_preview(t *testing.T) {
	m := newMigrating(t)
	status, body := m.send(m.asha, http.MethodPost, "/preview", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("the preview answered %d %v", status, body)
	}
	data := body["data"].(map[string]any)
	if data["target_revision"] != float64(2) || data["ready"] != float64(1) || data["this_run"] != float64(1) || data["can_confirm"] != true {
		t.Errorf("the preview counts %v", data)
	}
	skipped, _ := json.Marshal(data["skipped"])
	if !strings.Contains(string(skipped), `"reason":"needs_review"`) || !strings.Contains(string(skipped), `"reason":"draft_differs"`) {
		t.Errorf("the preview skips %s", skipped)
	}
	versions, _ := json.Marshal(data["versions"])
	for _, want := range []string{`"devices":3`, `"revision":1`, `{"change":"changed","fields":["label"],"key":"temperature"`, `{"change":"removed","fields":[],"key":"setpoint"`} {
		if !strings.Contains(string(versions), want) {
			t.Errorf("the versions %s lack %s", versions, want)
		}
	}
	devicesShown, _ := json.Marshal(data["devices"])
	if !strings.Contains(string(devicesShown), `{"name":"Config 42","reason":null,"revision":1,"uuid":"`+config42+`"}`) {
		t.Errorf("the devices are %s", devicesShown)
	}
	if count := value[int64](t, m.client, `select count(*) from public.device_profile_migrations`); count != 0 {
		t.Errorf("the preview made %d runs", count)
	}

	// Only the latest version is a target, and only older versions are sources.
	if status, body := m.send(m.asha, http.MethodPost, "/preview", map[string]any{"target_revision": 1}); status != http.StatusUnprocessableEntity {
		t.Errorf("an older target answered %d %v", status, body)
	}
	if status, body := m.send(m.asha, http.MethodPost, "/preview", map[string]any{"from_revisions": []int{2}}); status != http.StatusUnprocessableEntity {
		t.Errorf("the latest version as a source answered %d %v", status, body)
	}
	// A person who may not activate devices cannot ask.
	if status, _ := m.send(m.vik, http.MethodPost, "/preview", map[string]any{}); status != http.StatusForbidden {
		t.Errorf("the viewer's preview answered %d", status)
	}

	// A version that adds a reading the device has no mapping for does not fit it: the
	// device is skipped before anything is written, not refused at activation.
	exec(t, m.client, `update public.device_profile_artifacts set definition = jsonb_set(definition, '{parameters}', definition->'parameters' || '[{"uuid": "00000000-0000-4000-8000-0000000d2029", "key": "humidity", "label": "Humidity", "kind": "measurement", "data_type": "number", "reports_state": true, "accepts_command": false, "ingress_conversion": null}]'::jsonb)
		where uuid = '00000000-0000-4000-8000-00000042a002'`)
	_, body = m.send(m.asha, http.MethodPost, "/preview", map[string]any{})
	data = body["data"].(map[string]any)
	devicesShown, _ = json.Marshal(data["devices"])
	if data["ready"] != float64(0) || data["can_confirm"] != false || !strings.Contains(string(devicesShown), `{"name":"Config 42","reason":"does_not_fit"`) {
		t.Errorf("a version that does not fit previews %v", data)
	}
}

func Test_profile_migration_moves_devices(t *testing.T) {
	m := newMigrating(t)
	_, preview := m.send(m.asha, http.MethodPost, "/preview", map[string]any{})
	hash := preview["data"].(map[string]any)["preview_hash"]

	// A stale preview is refused with a fresh one.
	status, body := m.send(m.asha, http.MethodPost, "", map[string]any{"operation_uuid": migrationRun, "preview_hash": strings.Repeat("0", 64)})
	if status != http.StatusConflict || body["preview"] == nil {
		t.Fatalf("a stale preview answered %d %v", status, body)
	}
	status, body = m.send(m.asha, http.MethodPost, "", map[string]any{"operation_uuid": migrationRun, "preview_hash": hash})
	if status != http.StatusAccepted {
		t.Fatalf("the start answered %d %v", status, body)
	}
	run := body["data"].(map[string]any)
	if run["status"] != "queued" || run["kind"] != "migration" {
		t.Errorf("the run is %v", run)
	}
	counts, _ := json.Marshal(run["counts"])
	if string(counts) != `{"applied":0,"failed":0,"pending":1,"requested":0,"skipped":2}` {
		t.Errorf("the run counts %s", counts)
	}
	// The same request again is the same run; another run of the profile waits.
	if status, _ := m.send(m.asha, http.MethodPost, "", map[string]any{"operation_uuid": migrationRun, "preview_hash": hash}); status != http.StatusOK {
		t.Errorf("a repeated start answered %d", status)
	}
	if status, body := m.send(m.asha, http.MethodPost, "", map[string]any{"operation_uuid": "00000000-0000-4000-8000-00000042e002", "preview_hash": hash}); status != http.StatusConflict {
		t.Errorf("a second run answered %d %v", status, body)
	}

	m.runJob(1)
	activated := value[string](t, m.client, `select definition->>'profile_artifact_uuid' from public.device_configurations
		where uuid = (select desired_configuration_uuid from public.devices where uuid = ?::uuid)`, config42)
	if activated != "00000000-0000-4000-8000-00000042a002" {
		t.Errorf("Config 42 was asked to apply %s", activated)
	}
	if mapped := value[string](t, m.client, `select definition->'mappings'->0->>'metric' from public.device_configurations
		where uuid = (select desired_configuration_uuid from public.devices where uuid = ?::uuid)`, config42); mapped != "temperature" {
		t.Errorf("Config 42 keeps its mapping to %s", mapped)
	}
	if outbox := value[int64](t, m.client, `select count(*) from public.device_outbox where type = 'device.activate.v1'`); outbox != 1 {
		t.Errorf("%d activations were sent", outbox)
	}
	if left := value[string](t, m.client, `select string_agg(d.code || ' ' || coalesce(d.draft->>'artifact_uuid', '-'), ', ' order by d.code) from public.devices d
		where d.code in ('cfg-45', 'cfg-46')`); left != "cfg-45 00000000-0000-4000-8000-0000000d2011, cfg-46 -" {
		t.Errorf("the skipped devices were changed: %s", left)
	}
	// The run waits on the runtime, then settles when it answers.
	m.runJob(0)
	m.answer(config42, "device.applied.v1")
	status, body = m.send(m.asha, http.MethodGet, "/"+migrationRun, nil)
	if status != http.StatusOK {
		t.Fatalf("the run answered %d %v", status, body)
	}
	run = body["data"].(map[string]any)
	counts, _ = json.Marshal(run["counts"])
	if run["status"] != "succeeded" || string(counts) != `{"applied":1,"failed":0,"pending":0,"requested":0,"skipped":2}` {
		t.Errorf("the finished run is %s with %s", run["status"], counts)
	}
	items, _ := json.Marshal(run["items"])
	for _, want := range []string{`"device_name":"Config 42","device_uuid":"` + config42 + `","from_revision":1,"reason":null,"status":"applied"`, `"reason":"The source has a new birth certificate. Review its metrics on the device first.","status":"skipped"`} {
		if !strings.Contains(string(items), want) {
			t.Errorf("the items %s lack %s", items, want)
		}
	}
	if activity := value[string](t, m.client, `select string_agg(event, ', ' order by id) from public.activity_log where event like 'device_profile.migration.%'`); activity != "device_profile.migration.started, device_profile.migration.finished" {
		t.Errorf("the activity log says %s", activity)
	}
	// Nothing failed, so there is nothing to retry.
	if status, _ := m.send(m.asha, http.MethodPost, "/"+migrationRun+"/retry", nil); status != http.StatusConflict {
		t.Errorf("a retry with nothing failed answered %d", status)
	}
}

func Test_profile_migration_retries_a_refused_device(t *testing.T) {
	m := newMigrating(t)
	_, preview := m.send(m.asha, http.MethodPost, "/preview", map[string]any{})
	m.send(m.asha, http.MethodPost, "", map[string]any{"operation_uuid": migrationRun, "preview_hash": preview["data"].(map[string]any)["preview_hash"]})
	m.runJob(1)
	m.answer(config42, "device.failed.v1")
	_, body := m.send(m.asha, http.MethodGet, "/"+migrationRun+"?status=failed", nil)
	run := body["data"].(map[string]any)
	items, _ := json.Marshal(run["items"])
	if run["status"] != "failed" || !strings.Contains(string(items), `"reason":"The probe is unplugged.","status":"failed"`) || strings.Contains(string(items), "skipped") {
		t.Errorf("the refused run is %s with %s", run["status"], items)
	}
	// The viewer may read it, not retry it; the admin's retry moves the device again.
	if status, _ := m.send(m.vik, http.MethodPost, "/"+migrationRun+"/retry", nil); status != http.StatusForbidden {
		t.Errorf("the viewer's retry answered %d", status)
	}
	status, body := m.send(m.asha, http.MethodPost, "/"+migrationRun+"/retry", nil)
	if status != http.StatusAccepted || body["data"].(map[string]any)["status"] != "queued" {
		t.Fatalf("the retry answered %d %v", status, body)
	}
	m.runJob(1)
	m.answer(config42, "device.applied.v1")
	_, body = m.send(m.asha, http.MethodGet, "/"+migrationRun, nil)
	counts, _ := json.Marshal(body["data"].(map[string]any)["counts"])
	if string(counts) != `{"applied":1,"failed":0,"pending":0,"requested":0,"skipped":2}` {
		t.Errorf("after the retry the run counts %s", counts)
	}
}

// A run of another organization's profile, or another profile's run, is not found.
func Test_profile_migration_is_kept_to_its_organization(t *testing.T) {
	m := newMigrating(t)
	other := value[string](t, m.client, `select uuid::text from public.organizations where slug = 'harbour-shop'`)
	path := "/api/v1/organizations/" + other + "/device-profiles/" + migrationProfile + "/migrations/preview"
	if res := m.asha.Send(http.MethodPost, path, map[string]any{}, nil); res.Status != http.StatusNotFound && res.Status != http.StatusForbidden {
		t.Errorf("another organization's path answered %d %s", res.Status, res.Body)
	}
	_, preview := m.send(m.asha, http.MethodPost, "/preview", map[string]any{})
	m.send(m.asha, http.MethodPost, "", map[string]any{"operation_uuid": migrationRun, "preview_hash": preview["data"].(map[string]any)["preview_hash"]})
	retired := strings.Replace(m.base, migrationProfile, "00000000-0000-4000-8000-0000000d2002", 1)
	if res := m.asha.Send(http.MethodGet, retired+"/"+migrationRun, nil, nil); res.Status != http.StatusNotFound {
		t.Errorf("the run under another profile answered %d %s", res.Status, res.Body)
	}
}
