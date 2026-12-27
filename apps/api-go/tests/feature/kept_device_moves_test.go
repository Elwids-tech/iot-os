package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/domain/moves"
	"app/tests"
)

// Rules of device moves (spec 031) the recorded cases do not reach: a move that cannot
// finish, the device limit, what ends at the cutover, and what each side sees after
// it. The fixture is the cutover's (cutover.setup): Acme's running valve, a tap and a
// meter behind Acme's gateway, moved to Harbour Shop by Asha.

const (
	movedPump  = "00000000-0000-4000-8000-000000993101"
	movedGauge = "00000000-0000-4000-8000-000000993102"
	movedValve = "00000000-0000-4000-8000-000000993103"
	movedStay  = "00000000-0000-4000-8000-000000993104"
	movedLamp  = "00000000-0000-4000-8000-000000993105"
	movedTap   = "00000000-0000-4000-8000-000000993106"
	movedMeter = "00000000-0000-4000-8000-000000993107"
)

type keptMoves struct {
	t                     *testing.T
	client                *laraveltest.Client
	asha                  *tests.Browser
	acme, harbour, beacon string
	sent                  int
}

func newKeptMoves(t *testing.T) *keptMoves {
	t.Helper()

	return keptMovesOn(t, tests.NewWithEnv(t, keptMovesEnv(t)))
}

func keptMovesEnv(t *testing.T) map[string]string {
	t.Helper()

	return map[string]string{"QUEUE_CONNECTION": "database", "DEVICE_RUNTIME_URL": agreeingRuntime(t), "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken}
}

func keptMovesOn(t *testing.T, client *laraveltest.Client) *keptMoves {
	t.Helper()
	exec(t, client, recordedSQL(t, "cutover.setup"))
	exec(t, client, `update public.devices d set reserved_source_uuid = c.uuid from public.device_discovery_candidates c where c.id = d.device_discovery_candidate_id and d.code like 'cut%'`)
	m := &keptMoves{t: t, client: client}
	for slug, uuid := range map[string]*string{"acme-manufacturing": &m.acme, "harbour-shop": &m.harbour, "beacon-labs": &m.beacon} {
		*uuid = value[string](t, client, `select uuid::text from public.organizations where slug = ?`, slug)
	}
	m.asha = m.signIn("admin@example.test")

	return m
}

// agreeingRuntime is a runtime that finds every configuration and command valid and
// holds no captures and no readings.
func agreeingRuntime(t *testing.T) string {
	t.Helper()

	return runtimeSaying(t, func() string { return `{"valid":true}` })
}

// runtimeSaying is a runtime that answers every check with what check says, and every
// read with nothing.
func runtimeSaying(t *testing.T, check func() string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.Write([]byte(check()))

			return
		}
		w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(server.Close)

	return server.URL
}

func (m *keptMoves) signIn(email string) *tests.Browser {
	m.t.Helper()
	browser := tests.NewBrowser(m.t, m.client.Client)
	if res := browser.SignIn(email); res.Status != http.StatusOK {
		m.t.Fatalf("%s is not signed in: %d %s", email, res.Status, res.Body)
	}

	return browser
}

// admin makes a person an administrator of one more organization.
func (m *keptMoves) admin(email, slug string) {
	m.t.Helper()
	exec(m.t, m.client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select r.id, 'App\Domain\Shared\Models\User', u.id, o.id from public.organizations o join public.roles r on r.organization_id = o.id and r.name = 'organization-admin', public.users u
		where o.slug = ? and u.email = ?`, slug, email)
	exec(m.t, m.client, `insert into public.organization_user (organization_id, user_id) select o.id, u.id from public.organizations o, public.users u
		where o.slug = ? and u.email = ? on conflict do nothing`, slug, email)
}

// ask sends a request and fails the test unless it answers with the status.
func (m *keptMoves) ask(browser *tests.Browser, status int, method, path string, body any) map[string]any {
	m.t.Helper()
	res := browser.Send(method, path, body, nil)
	if res.Status != status {
		m.t.Fatalf("%s %s answered %d, not %d: %s", method, path, res.Status, status, res.Body)
	}
	var decoded map[string]any
	if strings.HasPrefix(res.Body, "{") {
		if err := json.Unmarshal([]byte(res.Body), &decoded); err != nil {
			m.t.Fatal(err)
		}
	}

	return decoded
}

func (m *keptMoves) in(organization string) string { return "/api/v1/organizations/" + organization }

// review previews a move of Acme's devices to Harbour Shop.
func (m *keptMoves) review(extra map[string]any, devices ...string) map[string]any {
	m.t.Helper()
	body := map[string]any{"target_organization_uuid": m.harbour, "device_uuids": devices}
	for key, value := range extra {
		body[key] = value
	}

	return m.ask(m.asha, http.StatusOK, http.MethodPost, m.in(m.acme)+"/device-moves/preview", body)
}

// confirm reviews a move and confirms it as reviewed; it answers the move.
func (m *keptMoves) confirm(extra map[string]any, devices ...string) map[string]any {
	m.t.Helper()
	m.sent++
	body := map[string]any{"target_organization_uuid": m.harbour, "device_uuids": devices, "confirmed_archives": []any{},
		"operation_uuid": fmt.Sprintf("00000000-0000-4000-8000-0000009d1%03d", m.sent), "preview_hash": m.review(extra, devices...)["preview_hash"]}
	for key, value := range extra {
		body[key] = value
	}

	return m.ask(m.asha, http.StatusAccepted, http.MethodPost, m.in(m.acme)+"/device-moves", body)["data"].(map[string]any)
}

// show is a move as a side sees it.
func (m *keptMoves) show(browser *tests.Browser, organization string, move map[string]any) map[string]any {
	m.t.Helper()

	return m.ask(browser, http.StatusOK, http.MethodGet, m.in(organization)+"/device-moves/"+move["uuid"].(string), nil)["data"].(map[string]any)
}

// report is what the runtime says of a device's latest request.
func (m *keptMoves) report(device, kind string, extra map[string]any) {
	m.t.Helper()
	if status, body := m.reported(device, kind, extra); status != http.StatusOK || body != `{"ok":true}` {
		m.t.Fatalf("the runtime's %s answered %d %s", kind, status, body)
	}
}

// reported is report, with what it is answered.
func (m *keptMoves) reported(device, kind string, extra map[string]any) (int, string) {
	m.t.Helper()
	state := value[string](m.t, m.client, `select json_build_object('organization_uuid', o.uuid, 'device_uuid', d.uuid, 'generation', d.deployment_generation,
			'operation_uuid', op.uuid, 'configuration_uuid', d.desired_configuration_uuid)::text
		from public.devices d join public.organizations o on o.id = d.organization_id
		join public.device_operations op on op.device_id = d.id and op.generation = d.deployment_generation where d.uuid = ?::uuid`, device)
	var payload map[string]any
	if err := json.Unmarshal([]byte(state), &payload); err != nil {
		m.t.Fatal(err)
	}
	if kind != "device.applied.v1" {
		delete(payload, "configuration_uuid")
	}
	for key, value := range extra {
		payload[key] = value
	}
	m.sent++
	report := map[string]any{"uuid": fmt.Sprintf("00000000-0000-4000-8000-0000009d2%03d", m.sent), "type": kind, "payload": payload}
	res := tests.NewBrowser(m.t, m.client.Client).Send(http.MethodPost, "/api/internal/devices/events", report, asRuntime)

	return res.Status, res.Body
}

func (m *keptMoves) stopped(device string) {
	m.t.Helper()
	m.report(device, "device.deactivated.v1", nil)
}

// work runs the queued ContinueDeviceMove jobs, as the worker would.
func (m *keptMoves) work() {
	m.t.Helper()
	const queued = `from api_go.jobs where payload::text like '%ContinueDeviceMove%'`
	if value[int64](m.t, m.client, `select count(*) `+queued) == 0 {
		m.t.Fatal("no ContinueDeviceMove was queued")
	}
	exec(m.t, m.client, `delete `+queued)
	m.again()
}

// again runs the job for the latest move.
func (m *keptMoves) again() {
	m.t.Helper()
	if err := (moves.ContinueDeviceMove{Move: value[int64](m.t, m.client, `select max(id) from public.device_moves`)}).Handle(m.client.Context()); err != nil {
		m.t.Fatal(err)
	}
}

// moved carries a move of running devices out.
func (m *keptMoves) moved(extra map[string]any, devices ...string) map[string]any {
	m.t.Helper()
	move := m.confirm(extra, devices...)
	for _, device := range devices {
		m.stopped(device)
	}
	m.work()
	if move = m.show(m.asha, m.acme, move); move["status"] != "completed" {
		m.t.Fatalf("the move is %s: %v", move["status"], move["failure_reason"])
	}

	return move
}

func (m *keptMoves) successor(device string) string {
	m.t.Helper()

	return value[string](m.t, m.client, `select s.uuid::text from public.device_links l join public.devices s on s.id = l.successor_device_id
		join public.devices p on p.id = l.predecessor_device_id where p.uuid = ?::uuid`, device)
}

func (m *keptMoves) is(want, query string, args ...any) {
	m.t.Helper()
	if got := value[string](m.t, m.client, query, args...); got != want {
		m.t.Errorf("got  %s\nwant %s\nfrom %s", got, want, query)
	}
}

// usage is the account's device count and this month's peak.
const accountUsage = `select (select count(*) from public.devices d join public.organizations o on o.id = d.organization_id where o.billing_account_id = 1 and d.limit_place_at is not null)
	|| ' ' || coalesce((select max(peak) from public.billing_device_peaks where billing_account_id = 1), 0)`

func (m *keptMoves) nothingMoved() {
	m.t.Helper()
	m.is("0 0 0", `select (select count(*) from public.device_links l join public.devices p on p.id = l.predecessor_device_id where p.code like 'cut%') || ' ' || (select count(*) from public.device_profile_copies) || ' ' ||
		(select count(*) from public.devices d join public.organizations o on o.id = d.organization_id where o.slug = 'harbour-shop' and d.code like 'cut%')`)
}

const requested = `select d.deployment_status || ' ' || d.lifecycle || ' ' || op.kind || ' ' || op.target_state || ' ' || coalesce(op.actor_id::text, 'system') || ' ' ||
	(d.desired_configuration_uuid = d.last_applied_configuration_uuid)::text || ' ' || (d.limit_place_at is not null)::text
	from public.devices d join public.device_operations op on op.device_id = d.id and op.generation = d.deployment_generation where d.uuid = ?::uuid`

func Test_device_move_a_refused_stop_fails_it_and_resumes_what_stopped(t *testing.T) {
	m := newKeptMoves(t)
	usage := value[string](t, m.client, accountUsage)
	move := m.confirm(nil, movedTap, movedValve)
	m.stopped(movedTap)
	m.work()
	if status := m.show(m.asha, m.acme, move)["status"]; status != "stopping" {
		t.Fatalf("with one device still stopping the move is %s", status)
	}
	m.report(movedValve, "device.failed.v1", map[string]any{"diagnostic": "The source is busy."})
	m.work()

	failed := m.show(m.asha, m.acme, move)
	if failed["status"] != "failed" || failed["failure_reason"] != "The runtime could not stop Cutover Valve 993: The source is busy." {
		t.Errorf("the move is %s: %v", failed["status"], failed["failure_reason"])
	}
	// The tap is asked for its last applied configuration again, by the system; the valve never stopped.
	m.is("pending deactivated resume active system true true", requested, movedTap)
	m.is("active true", `select lifecycle || ' ' || (applied_configuration_uuid is not null)::text from public.devices where uuid = ?::uuid`, movedValve)
	m.is("0", `select count(*)::text from public.device_move_devices where outstanding_key is not null`)
	m.is("acme-manufacturing, harbour-shop", `select string_agg(o.slug, ', ' order by o.slug) from public.activity_log a join public.organizations o on o.id = a.organization_id where a.event = 'device_move.failed'`)
	m.nothingMoved()
	m.report(movedTap, "device.applied.v1", map[string]any{"presence": "online"})
	m.is("active", `select lifecycle from public.devices where uuid = ?::uuid`, movedTap)
	m.is(usage, accountUsage)
	// The tap can move again.
	if m.review(nil, movedTap)["can_confirm"] != true {
		t.Error("the resumed tap cannot move again")
	}
}

func Test_device_move_a_late_stop_after_it_failed_resumes_the_device(t *testing.T) {
	m := newKeptMoves(t)
	move := m.confirm(nil, movedTap, movedValve)
	m.report(movedValve, "device.failed.v1", map[string]any{"diagnostic": "The source is busy."})
	m.work()
	if status := m.show(m.asha, m.acme, move)["status"]; status != "failed" {
		t.Fatalf("the move is %s", status)
	}
	// The tap stays in the move until the runtime answers its stop.
	m.is(movedTap, `select string_agg(d.uuid::text, ' ') from public.device_move_devices r join public.devices d on d.id = r.predecessor_device_id where r.outstanding_key is not null`)
	m.stopped(movedTap)
	m.work()
	m.is("pending deactivated resume active system true true", requested, movedTap)
	m.is("0", `select count(*)::text from public.device_move_devices where outstanding_key is not null`)
	m.nothingMoved()
}

func Test_device_move_fails_when_the_target_left_the_account(t *testing.T) {
	m := newKeptMoves(t)
	move := m.confirm(nil, movedTap)
	exec(t, m.client, `update public.organizations set billing_account_id = 2 where slug = 'harbour-shop'`)
	m.stopped(movedTap)
	m.work()
	failed := m.show(m.asha, m.acme, move)
	if failed["status"] != "failed" || failed["failure_reason"] != "The organizations are no longer in one billing account." {
		t.Errorf("the move is %s: %v", failed["status"], failed["failure_reason"])
	}
	m.is("pending deactivated resume active system true true", requested, movedTap)
	m.nothingMoved()
}

// The device in a move is neither moved again nor changed, and its organization keeps
// its billing account and is not deleted, until the move ends.
func Test_device_move_holds_the_organizations_in_the_account(t *testing.T) {
	m := newKeptMoves(t)
	m.confirm(nil, movedValve)
	mona := tests.NewBrowser(t, m.client.Client)
	mona.SignIn("manager@example.test")
	m.ask(mona, http.StatusOK, http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, m.client, billingManagerSecret, 0)})
	elsewhere := value[string](t, m.client, `select uuid::text from public.billing_accounts where id = 2`)
	leave := func(slug, organization string) string {
		res := mona.Send(http.MethodPut, "/api/v1/admin/organizations/"+organization+"/billing-account", map[string]any{"billing_account_uuid": elsewhere}, nil)
		if res.Status != http.StatusConflict {
			t.Errorf("%s leaves the account during a move: %d %s", slug, res.Status, res.Body)
		}

		return res.Body
	}
	for slug, organization := range map[string]string{"acme": m.acme, "harbour": m.harbour} {
		if body := leave(slug, organization); !strings.Contains(body, `"Cutover Valve 993"`) {
			t.Errorf("%s is refused with %s", slug, body)
		}
	}
	// Once moved, the tap reports through Acme's gateway, which holds both sides too.
	m.stopped(movedValve)
	m.work()
	m.moved(nil, movedTap)
	for slug, organization := range map[string]string{"acme": m.acme, "harbour": m.harbour} {
		if body := leave(slug, organization); !strings.Contains(body, `"Cutover Tap 993"`) {
			t.Errorf("%s is refused with %s", slug, body)
		}
		deletion := m.ask(mona, http.StatusOK, http.MethodGet, "/api/v1/admin/organizations/"+organization+"/deletion", nil)["data"].(map[string]any)
		blockers, _ := json.Marshal(deletion["blockers"])
		if deletion["deletable"] != false || !strings.Contains(string(blockers), `"key":"hosted_devices"`) {
			t.Errorf("%s can be deleted: %s", slug, blockers)
		}
	}
}

// At the billing account's device limit a running device still moves: its successor takes
// its place, so neither the count nor the month's peak rises.
func Test_device_move_keeps_the_device_limit_place(t *testing.T) {
	m := newKeptMoves(t)
	exec(t, m.client, recordedSQL(t, "cutover.meter.granted"))
	exec(t, m.client, `insert into public.billing_allowance_overrides (billing_account_id, kind, value, note)
		select 1, 'devices', count(*), 'At the limit.' from public.devices d join public.organizations o on o.id = d.organization_id where o.billing_account_id = 1 and d.limit_place_at is not null`)
	usage := value[string](t, m.client, accountUsage)
	m.moved(nil, movedMeter)
	successor := m.successor(movedMeter)
	m.is("pending registered true", `select deployment_status || ' ' || lifecycle || ' ' || (limit_place_at is not null)::text from public.devices where uuid = ?::uuid`, successor)
	m.report(successor, "device.applied.v1", map[string]any{"presence": "online"})
	m.is("active", `select lifecycle from public.devices where uuid = ?::uuid`, successor)
	m.is("archived false", `select lifecycle || ' ' || (limit_place_at is not null)::text from public.devices where uuid = ?::uuid`, movedMeter)
	m.is(usage, accountUsage)
}

// A move carried out twice, or answered late, moves nothing twice.
func Test_device_move_runs_its_cutover_once(t *testing.T) {
	m := newKeptMoves(t)
	m.moved(nil, movedValve)
	before := value[string](t, m.client, `select (select count(*) from public.devices) || ' ' || (select count(*) from public.device_outbox) || ' ' || (select count(*) from public.activity_log)`)
	m.again()
	m.is(before, `select (select count(*) from public.devices) || ' ' || (select count(*) from public.device_outbox) || ' ' || (select count(*) from public.activity_log)`)
	// The archived device cannot move again.
	if m.review(nil, movedValve)["can_confirm"] != false {
		t.Error("an archived device can move")
	}
}

// What does not move ends at the cutover: open alerts of the device, its outstanding
// commands and its geofence assignments. A gateway's alert that still lists a device
// that stays is left open, and an application's grant stays with the archived device.
func Test_device_move_ends_what_does_not_move(t *testing.T) {
	m := newKeptMoves(t)
	exec(t, m.client, `do $$
		declare
			acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
			asha bigint := (select id from public.users where email = 'admin@example.test');
			alert bigint;
			binding bigint;
			fence bigint;
			workflow bigint;
		begin
			insert into public.automation_alerts (uuid, organization_id, kind, severity, episode, episode_key, subject_device_id, subject_gateway_id, activated_at, activation_transition_id, created_at, updated_at) values
				(gen_random_uuid(), acme, 'device_offline', 'warning', 1, 'kept-valve', 993103, null, now(), gen_random_uuid(), now(), now()),
				(gen_random_uuid(), acme, 'gateway_offline', 'warning', 1, 'kept-line', null, 993161, now(), gen_random_uuid(), now(), now()),
				(gen_random_uuid(), acme, 'gateway_offline', 'warning', 2, 'kept-valve-line', null, 993161, now(), gen_random_uuid(), now(), now()),
				(gen_random_uuid(), acme, 'device_offline', 'warning', 1, 'kept-stay', 993104, null, now(), gen_random_uuid(), now(), now());
			insert into public.automation_alert_devices (automation_alert_id, device_id)
				select a.id, d.id from public.automation_alerts a, public.devices d
				where (a.episode_key, d.id) in (('kept-valve', 993103), ('kept-line', 993103), ('kept-line', 993107), ('kept-valve-line', 993103), ('kept-stay', 993104));
			insert into public.device_commands (uuid, device_id, device_configuration_id, parameter_uuid, idempotency_key, value, status, outstanding_key, created_by, expires_at, created_at, updated_at) values
				('00000000-0000-4000-8000-0000009d3001', 993103, 993113, gen_random_uuid(), gen_random_uuid(), '1', 'prepared', 'kept-1', asha, now() + interval '1 hour', now(), now()),
				('00000000-0000-4000-8000-0000009d3002', 993103, 993113, gen_random_uuid(), gen_random_uuid(), '1', 'pending', 'kept-2', asha, now() + interval '1 hour', now(), now()),
				('00000000-0000-4000-8000-0000009d3003', 993103, 993113, gen_random_uuid(), gen_random_uuid(), '1', 'pending', 'kept-3', asha, now() + interval '1 hour', now(), now());
			insert into public.device_location_bindings (uuid, organization_id, device_id, configuration_uuid, generation, latitude_parameter_uuid, longitude_parameter_uuid, max_age_seconds, max_future_skew_seconds, allow_unknown_accuracy, revision, updated_by, created_at, updated_at)
				values (gen_random_uuid(), acme, 993103, '00000000-0000-4000-8000-000000993113', 1, gen_random_uuid(), gen_random_uuid(), 600, 30, true, 1, asha, now(), now()) returning id into binding;
			insert into public.geofences (uuid, organization_id, name, geometry, revision, created_by, updated_by, created_at, updated_at)
				values (gen_random_uuid(), acme, 'Kept yard', '{"type":"Polygon","coordinates":[[[0,0],[0,1],[1,1],[0,0]]]}', 1, asha, asha, now(), now()) returning id into fence;
			insert into public.automation_workflows (uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, updated_by, created_at, updated_at)
				values (gen_random_uuid(), acme, 'Kept yard - Valve', 1, '{"schema_version":"automation-workflow.v1","nodes":[],"edges":[]}', '{}', repeat('a', 64), asha, now(), now()) returning id into workflow;
			insert into public.geofence_assignments (uuid, organization_id, geofence_id, device_location_binding_id, automation_workflow_id, policy, desired_geofence_revision, applied_geofence_revision, status, created_at, updated_at)
				values (gen_random_uuid(), acme, fence, binding, workflow, '{"uncertainty_metres":10,"outside_for_seconds":60,"max_gap_seconds":120,"minimum_samples":2}', 1, 1, 'active', now(), now());
			insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, created_at, updated_at)
				values (gen_random_uuid(), acme, 'Kept export', '["telemetry:read"]', '["00000000-0000-4000-8000-000000993103"]', now(), now());
		end $$`)
	ends, _ := json.Marshal(m.review(nil, movedValve)["ends"])
	if string(ends) != `{"alerts":2,"application_grants":[{"devices":1,"name":"Kept export"}],"geofence_assignments":1}` {
		t.Errorf("the review ends %s", ends)
	}

	m.confirm(nil, movedValve)
	m.report(movedValve, "device.deactivated.v1", map[string]any{"uncertain_command_uuids": []string{"00000000-0000-4000-8000-0000009d3003"}})
	m.work()

	m.is("kept-line open, kept-stay open, kept-valve device_moved, kept-valve-line device_moved", `select string_agg(episode_key || ' ' || case when cleared_at is null then 'open' else stopped_reason end, ', ' order by episode_key)
		from public.automation_alerts where episode_key like 'kept-%'`)
	m.is("cancelled, cancelled, uncertain", `select string_agg(status, ', ' order by uuid) from public.device_commands where device_id = 993103 and uuid::text like '00000000-0000-4000-8000-0000009d3%'`)
	m.is("inactive "+movedValve, `select i.target || ' ' || i.device_uuid from public.geofence_activation_items i join public.geofence_assignments a on a.id = i.geofence_assignment_id
		join public.geofences g on g.id = a.geofence_id where g.name = 'Kept yard'`)
	m.is("true", `select (status <> 'active')::text from public.geofence_assignments a join public.geofences g on g.id = a.geofence_id where g.name = 'Kept yard'`)
	// Nobody is given the move's activation to read: the runtime's answer ends the assignment.
	stopped := func(column string) string {
		return value[string](t, m.client, `select `+column+`::text from public.automation_deployments d join public.automation_workflows w on w.id = d.automation_workflow_id where w.name = 'Kept yard - Valve'`)
	}
	m.report(movedValve, "workflow.deployment.v1", map[string]any{"operation_uuid": stopped("d.uuid"), "rule_uuid": stopped("w.uuid"), "generation": 1, "target": "inactive", "status": "succeeded"})
	m.is("0 succeeded", `select (select count(*) from public.geofence_assignments where geofence_id = g.id) || ' ' || b.status from public.geofences g
		join public.geofence_activation_batches b on b.geofence_id = g.id where g.name = 'Kept yard'`)
	m.is(`["`+movedValve+`"]`, `select device_uuids::text from public.integration_applications where name = 'Kept export'`)
}

// After the move each side reaches its own device only: the target nothing of the
// gateway the device reports through, the source nothing of the new device, an
// organization outside the account nothing at all.
func Test_device_move_keeps_each_side_to_its_own(t *testing.T) {
	m := newKeptMoves(t)
	exec(t, m.client, recordedSQL(t, "cutover.meter.granted"))
	exec(t, m.client, `update public.device_discovery_candidates set status = 'approved' where id = 993171`)
	move := m.moved(nil, movedMeter)
	theirs := m.successor(movedMeter)
	exec(t, m.client, `update public.sparkplug_gateways set runtime_seen_at = now() where id = 993161`)
	m.report(theirs, "device.applied.v1", map[string]any{"presence": "online"})
	m.admin("nobody@example.test", "harbour-shop")
	m.admin("reset@example.test", "beacon-labs")
	nora, vik, rory := m.signIn("nobody@example.test"), m.signIn("viewer@example.test"), m.signIn("reset@example.test")
	const connection, gateway = "00000000-0000-4000-8000-000000993160", "00000000-0000-4000-8000-000000993161"
	const source, otherSource = "00000000-0000-4000-8000-000000993173", "00000000-0000-4000-8000-000000993171"

	// Harbour Shop: its device, and only the name of what it reports through.
	device := m.ask(nora, http.StatusOK, http.MethodGet, m.in(m.harbour)+"/devices/"+theirs, nil)["data"].(map[string]any)
	pipe, _ := json.Marshal(device["pipe"])
	if string(pipe) != `{"hosted":true,"kind":"gateway","name":"Cutover line 993","online":true,"owner_organization_name":"Acme Manufacturing"}` {
		t.Errorf("Harbour Shop's device reports through %s", pipe)
	}
	whole, _ := json.Marshal(device)
	for _, secret := range []string{gateway, connection, "cutover-993-host", m.acme, movedMeter} {
		if strings.Contains(string(whole), secret) {
			t.Errorf("Harbour Shop's device shows %s", secret)
		}
	}
	for _, path := range []string{"/gateways", "/sparkplug-connections", "/discovery-candidates"} {
		if list, _ := json.Marshal(m.ask(nora, http.StatusOK, http.MethodGet, m.in(m.harbour)+path, nil)["data"]); strings.Contains(string(list), "00000000-0000-4000-8000-000000993") {
			t.Errorf("Harbour Shop's %s lists %s", path, list)
		}
	}
	for _, probe := range [][2]string{
		{http.MethodPost, "/gateways/" + gateway + "/provision"}, {http.MethodPost, "/gateways/" + gateway + "/connection-settings"}, {http.MethodPost, "/gateways/" + gateway + "/firmware-kit"},
		{http.MethodPost, "/sparkplug-connections/" + connection + "/provision"}, {http.MethodGet, "/discovery-candidates/" + source}, {http.MethodPatch, "/discovery-candidates/" + source},
		{http.MethodGet, "/devices/" + movedMeter}, {http.MethodGet, "/devices/" + movedTap},
	} {
		m.ask(nora, http.StatusNotFound, probe[0], m.in(m.harbour)+probe[1], map[string]any{"target": "linux", "status": "rejected", "birth_revision": 1})
	}
	m.ask(nora, http.StatusForbidden, http.MethodGet, m.in(m.acme)+"/gateways", nil)
	// Its device keeps the source it has: not another of Acme's, nor on another device.
	draft := func(device, candidate string) map[string]any {
		var body map[string]any
		if err := json.Unmarshal([]byte(value[string](t, m.client, `select draft::text from public.devices where uuid = ?::uuid`, theirs)), &body); err != nil {
			t.Fatal(err)
		}
		body["candidate_uuid"] = candidate
		body["draft_revision"] = value[int64](t, m.client, `select draft_revision from public.devices where uuid = ?::uuid`, device)

		return body
	}
	m.ask(nora, http.StatusNotFound, http.MethodPut, m.in(m.harbour)+"/devices/"+theirs+"/configuration", draft(theirs, otherSource))
	probe := m.ask(nora, http.StatusCreated, http.MethodPost, m.in(m.harbour)+"/devices", map[string]any{"name": "Probe", "code": "probe"})["data"].(map[string]any)["uuid"].(string)
	m.ask(nora, http.StatusNotFound, http.MethodPut, m.in(m.harbour)+"/devices/"+probe+"/configuration", draft(probe, source))
	seen := m.show(nora, m.harbour, move)
	if from, _ := json.Marshal(seen["source"]); string(from) != `{"name":"Acme Manufacturing","uuid":null}` || seen["devices"].([]any)[0].(map[string]any)["predecessor_uuid"] != nil {
		t.Errorf("Harbour Shop sees the move from %s with %v", from, seen["devices"])
	}

	// Acme: where its source is in use, and nothing of the device.
	exec(t, m.client, `insert into public.model_has_permissions (permission_id, model_type, model_id, organization_id)
		select p.id, 'App\Domain\Shared\Models\User', 2, 1 from public.permissions p where p.name = 'Device.move' and p.guard_name = 'web'`)
	m.ask(vik, http.StatusNotFound, http.MethodGet, m.in(m.acme)+"/devices/"+theirs, nil)
	m.ask(vik, http.StatusNotFound, http.MethodGet, m.in(m.acme)+"/devices/"+theirs+"/measurements/latest", nil)
	m.ask(vik, http.StatusForbidden, http.MethodGet, m.in(m.harbour)+"/devices/"+theirs, nil)
	if list, _ := json.Marshal(m.ask(m.asha, http.StatusOK, http.MethodGet, m.in(m.acme)+"/devices?per_page=100", nil)); strings.Contains(string(list), theirs) {
		t.Error("Acme's devices list Harbour Shop's")
	}
	candidate := m.ask(m.asha, http.StatusOK, http.MethodGet, m.in(m.acme)+"/discovery-candidates/"+source, nil)["data"].(map[string]any)
	if used, _ := json.Marshal(candidate["in_use_in"]); string(used) != `{"organization_name":"Harbour Shop"}` || candidate["assigned_device_uuid"] != nil {
		t.Errorf("Acme's source is in use in %s by %v", used, candidate["assigned_device_uuid"])
	}
	seen = m.show(vik, m.acme, move)
	if to, _ := json.Marshal(seen["target"]); string(to) != `{"name":"Harbour Shop","uuid":null}` || seen["devices"].([]any)[0].(map[string]any)["successor_uuid"] != nil {
		t.Errorf("Acme sees the move to %s with %v", to, seen["devices"])
	}

	// Beacon Labs, outside the account.
	m.ask(rory, http.StatusNotFound, http.MethodGet, m.in(m.beacon)+"/device-moves/"+move["uuid"].(string), nil)
	m.ask(rory, http.StatusForbidden, http.MethodGet, m.in(m.acme)+"/device-moves/"+move["uuid"].(string), nil)
	m.ask(rory, http.StatusNotFound, http.MethodPost, m.in(m.beacon)+"/device-moves/preview", map[string]any{"target_organization_uuid": m.acme, "device_uuids": []string{theirs}})
	m.ask(rory, http.StatusNotFound, http.MethodPost, m.in(m.beacon)+"/device-moves", map[string]any{"target_organization_uuid": m.harbour, "device_uuids": []string{theirs},
		"operation_uuid": "00000000-0000-4000-8000-0000009d1999", "preview_hash": strings.Repeat("a", 64)})
	probe = m.ask(rory, http.StatusCreated, http.MethodPost, m.in(m.beacon)+"/devices", map[string]any{"name": "Probe", "code": "probe"})["data"].(map[string]any)["uuid"].(string)
	m.ask(rory, http.StatusNotFound, http.MethodPut, m.in(m.beacon)+"/devices/"+probe+"/configuration", draft(probe, source))

	// The runtime stores the source for Harbour Shop only.
	exec(t, m.client, `update public.sparkplug_connections set password = (select password from public.sparkplug_connections where password like 'eyJ%' limit 1) where id = 993160`)
	res := tests.NewBrowser(t, m.client.Client).Send(http.MethodGet, "/api/internal/devices/state", nil, asRuntime)
	if res.Status != http.StatusOK {
		t.Fatalf("the state answered %d %s", res.Status, res.Body)
	}
	var state struct {
		Devices []struct {
			UUID             string `json:"uuid"`
			OrganizationUUID string `json:"organization_uuid"`
		} `json:"devices"`
	}
	if err := json.Unmarshal([]byte(res.Body), &state); err != nil {
		t.Fatal(err)
	}
	owner := ""
	for _, device := range state.Devices {
		if device.UUID == movedMeter {
			t.Error("the runtime still stores for the archived device")
		}
		if device.UUID == theirs {
			owner = device.OrganizationUUID
		}
	}
	if owner != m.harbour {
		t.Errorf("the runtime stores the device for %q", owner)
	}
}

// Someone in only one of a move's organizations reads the names of what moved, and the
// address only of what is on their side.
func Test_device_move_names_only_a_readers_own_dashboards_and_automations(t *testing.T) {
	m := newKeptMoves(t)
	m.admin("nobody@example.test", "harbour-shop")
	m.admin("reset@example.test", "acme-manufacturing")
	move := m.confirm(nil, movedPump, movedGauge)
	m.stopped(movedPump)
	m.work()
	nora, rory := m.signIn("nobody@example.test"), m.signIn("reset@example.test")
	const board, mix, pair, watch = "00000000-0000-4000-8000-000000993501", "00000000-0000-4000-8000-000000993502", "00000000-0000-4000-8000-000000993402", "00000000-0000-4000-8000-000000993401"
	copied := value[string](t, m.client, `select uuid::text from public.dashboards where name = 'Cutover mix 993' and uuid <> ?::uuid`, mix)

	items := func(browser *tests.Browser, organization string) string {
		t.Helper()
		var lines []string
		for _, item := range m.show(browser, organization, move)["items"].([]any) {
			fields := item.(map[string]any)
			lines = append(lines, fmt.Sprintf("%v %v %v", fields["name"], fields["source_uuid"], fields["target_uuid"]))
		}

		return strings.Join(lines, "\n")
	}
	if got, want := items(nora, m.harbour), "Cutover board 993 <nil> "+board+"\nCutover mix 993 <nil> "+copied+"\nCutover pair 993 <nil> <nil>\nCutover watch 993 <nil> <nil>"; got != want {
		t.Errorf("Harbour Shop reads\n%s\nnot\n%s", got, want)
	}
	if got, want := items(rory, m.acme), "Cutover board 993 <nil> <nil>\nCutover mix 993 "+mix+" <nil>\nCutover pair 993 "+pair+" <nil>\nCutover watch 993 "+watch+" <nil>"; got != want {
		t.Errorf("Acme reads\n%s\nnot\n%s", got, want)
	}
	m.ask(nora, http.StatusNotFound, http.MethodGet, m.in(m.harbour)+"/dashboards/"+mix, nil)
	m.ask(nora, http.StatusNotFound, http.MethodGet, m.in(m.harbour)+"/workflows/"+watch, nil)
	m.ask(rory, http.StatusNotFound, http.MethodGet, m.in(m.acme)+"/dashboards/"+board, nil)
	m.ask(rory, http.StatusNotFound, http.MethodGet, m.in(m.acme)+"/dashboards/"+copied, nil)
}

// The new device stands where the mover chose, with that site's time zone; the archived
// one keeps its last place, ended by the move (spec 009, spec 031). It may be commanded
// from its own organization only.
func Test_device_move_places_the_successor_and_ends_the_predecessors_place(t *testing.T) {
	m := newKeptMoves(t)
	hall := value[string](t, m.client, `select uuid::text from public.entities where name = 'Packaging hall'`)
	m.ask(m.asha, http.StatusOK, http.MethodPut, m.in(m.acme)+"/devices/"+movedValve+"/placement", map[string]any{"entity_uuid": hall})
	m.admin("nobody@example.test", "harbour-shop")
	nora := m.signIn("nobody@example.test")
	quay := m.ask(nora, http.StatusCreated, http.MethodPost, m.in(m.harbour)+"/sites", map[string]any{"name": "Quay", "timezone": "Europe/Berlin"})["data"].(map[string]any)["uuid"].(string)

	placed := func(entity string) map[string]any {
		return map[string]any{"devices": []any{map[string]any{"uuid": movedValve, "entity_uuid": entity}}}
	}
	// A place of the source is not one of the target's.
	body := map[string]any{"target_organization_uuid": m.harbour, "device_uuids": []any{movedValve}, "devices": placed(hall)["devices"]}
	m.ask(m.asha, http.StatusUnprocessableEntity, http.MethodPost, m.in(m.acme)+"/device-moves/preview", body)

	m.moved(placed(quay), movedValve)
	theirs := m.successor(movedValve)
	m.is("Quay Quay true", `select e.name || ' ' || s.name || ' ' || exists (select 1 from public.entity_placements p where p.device_id = d.id and p.entity_id = e.id and p.ended_at is null)::text
		from public.devices d join public.entities e on e.id = d.entity_id join public.entities s on s.id = d.site_id where d.uuid = ?::uuid`, theirs)
	m.is("archived Packaging hall moved_out 0", `select d.lifecycle || ' ' || e.name || ' ' || p.end_reason || ' ' || (select count(*) from public.entity_placements o where o.device_id = d.id and o.ended_at is null)
		from public.devices d join public.entities e on e.id = d.entity_id join public.entity_placements p on p.device_id = d.id where d.uuid = ?::uuid`, movedValve)
	for organization, device := range map[string]string{m.harbour: theirs, m.acme: movedValve} {
		browser, zone := nora, "Europe/Berlin"
		if organization == m.acme {
			browser, zone = m.asha, "America/Toronto"
		}
		if shown := m.ask(browser, http.StatusOK, http.MethodGet, m.in(organization)+"/devices/"+device, nil)["data"].(map[string]any); shown["reporting_timezone"] != zone {
			t.Errorf("the device in %s reports in %v, not %s", organization, shown["reporting_timezone"], zone)
		}
	}
	m.ask(m.asha, http.StatusNotFound, http.MethodGet, m.in(m.acme)+"/devices/"+theirs+"/commands", nil)
	m.ask(nora, http.StatusNotFound, http.MethodGet, m.in(m.harbour)+"/devices/"+movedValve+"/commands", nil)
}
