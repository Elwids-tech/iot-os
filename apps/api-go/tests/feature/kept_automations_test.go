package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"app/tests"
)

// Rules of automations the recorded calls do not reach: what a refused activation leaves
// running, which devices an alert lists, who may archive, and whose bell is read.

// The runtime refuses an activation without stopping the execution that runs, so that
// one stays applied and desired, and its alerts are still sent.
func Test_automation_refused_activation_keeps_the_running_execution(t *testing.T) {
	a := newAlerting(t, 201)
	const refused = "00000000-0000-4000-8000-0000000fe001"
	exec(t, a.client, `insert into public.automation_deployments select (jsonb_populate_record(d, jsonb_build_object('id', 990001, 'uuid', '`+refused+`',
			'generation', w.deployment_generation + 1, 'status', 'pending', 'completed_at', null))).*
		from public.automation_deployments d join public.automation_workflows w on w.id = d.automation_workflow_id where d.uuid = '`+coldRoomRuns+`'`)
	exec(t, a.client, `update public.automation_workflows set pending_operation_uuid = '`+refused+`', desired_deployment_uuid = '`+refused+`',
		deployment_status = 'pending', deployment_generation = deployment_generation + 1 where uuid = '`+coldRoom+`'`)
	res := tests.NewBrowser(t, a.client.Client).Send(http.MethodPost, "/api/internal/devices/events", map[string]any{
		"uuid": "00000000-0000-4000-8000-0000000fe002", "type": "workflow.deployment.v1", "payload": map[string]any{
			"rule_uuid": coldRoom, "organization_uuid": value[string](t, a.client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`),
			"operation_uuid": refused, "generation": value[int64](t, a.client, `select deployment_generation from public.automation_workflows where uuid = '`+coldRoom+`'`),
			"target": "active", "status": "failed", "diagnostic": "binding_changed: sensor"}}, asRuntime)
	if res.Status != http.StatusOK {
		t.Fatalf("the outcome: %d %s", res.Status, res.Body)
	}
	left := value[string](t, a.client, `select concat_ws(' ', w.applied_deployment_uuid, w.desired_deployment_uuid, coalesce(w.pending_operation_uuid::text, 'none'), w.deployment_status,
			(select status from public.automation_deployments where uuid = '`+refused+`'), coalesce(d.stopped_reason, 'running'))
		from public.automation_workflows w join public.automation_deployments d on d.uuid = w.applied_deployment_uuid where w.uuid = '`+coldRoom+`'`)
	if left != coldRoomRuns+" "+coldRoomRuns+" none applied failed running" {
		t.Errorf("the automation is left: %s", left)
	}

	a.transition(coldRoomRuns, "activated", 11)
	delivery := a.delivery("push")
	if err := a.push(delivery); err != nil {
		t.Fatal(err)
	}
	if left := a.left(delivery); left != "sent" {
		t.Errorf("the running execution's alert is %s", left)
	}
}

// An alert lists every device its execution read, each once, never the one it commands
// and never another organization's.
func Test_automation_alert_lists_the_devices_it_read(t *testing.T) {
	const (
		valve   = "ecbfbdc8-83b0-44b7-afbf-2ed3486ffcda"
		pump    = "7c4510b7-a831-4a44-9d76-09ade2f4b448"
		meter   = "45038a8a-673a-4aea-abf5-bcf9f14d67dd"
		foreign = tillsDevice
	)
	source := func(binding string) map[string]any {
		return map[string]any{"id": "read-" + binding, "type": "source.parameter.v1", "config": map[string]any{"binding": binding}}
	}
	bound := func(role, device string) map[string]any { return map[string]any{"role": role, "device_uuid": device} }
	command := map[string]any{"id": "close", "type": "action.command.v1", "config": map[string]any{"binding": "valve", "value": 0}}
	for _, each := range []struct {
		name       string
		definition map[string]any
		want       string
	}{
		{"commanded first", map[string]any{"bindings": []any{bound("valve", valve), bound("a", pump), bound("b", meter)}, "nodes": []any{source("a"), source("b"), command}}, "meter-03,pump-02"},
		{"two sources of one device", map[string]any{"bindings": []any{bound("a", pump), bound("b", pump)}, "nodes": []any{source("a"), source("b")}}, "pump-02"},
		{"another organization's", map[string]any{"bindings": []any{bound("a", pump), bound("b", foreign)}, "nodes": []any{source("a"), source("b")}}, "pump-02"},
		{"no sources", map[string]any{"bindings": []any{bound("a", meter), bound("b", pump)}, "nodes": []any{}}, "meter-03"},
		{"a rule's one binding", map[string]any{"binding": map[string]any{"device_uuid": meter}}, "meter-03"},
	} {
		t.Run(each.name, func(t *testing.T) {
			a := newAlerting(t, 201)
			definition, _ := json.Marshal(each.definition)
			exec(t, a.client, `update public.automation_deployments set definition = ? where uuid = '`+coldRoomRuns+`'`, string(definition))
			a.transition(coldRoomRuns, "activated", 11)
			a.transition(coldRoomRuns, "cleared", 11)
			got := value[string](t, a.client, `select coalesce(string_agg(d.code, ',' order by d.code), '') from public.automation_alert_devices l join public.devices d on d.id = l.device_id
				where l.automation_alert_id = (select max(id) from public.automation_alerts)`)
			if got != each.want {
				t.Errorf("the alert lists %q", got)
			}
		})
	}
}

// Archiving also turns the automation off, so it needs activation beside management;
// restoring leaves it off and needs management alone.
func Test_automation_archive_needs_manage_and_activate(t *testing.T) {
	const (
		idle    = "/workflows/00000000-0000-4000-8000-0000000a6007/archive"
		shelved = "/workflows/00000000-0000-4000-8000-0000000a6008/restore"
	)
	for _, each := range []struct {
		name, path  string
		permissions []string
		want        int
	}{
		{"archive with manage", idle, []string{"Workflow.manage"}, http.StatusForbidden},
		{"archive with activate", idle, []string{"Workflow.activate"}, http.StatusForbidden},
		{"archive with both", idle, []string{"Workflow.manage", "Workflow.activate"}, http.StatusOK},
		{"restore with activate", shelved, []string{"Workflow.activate"}, http.StatusForbidden},
		{"restore with manage", shelved, []string{"Workflow.manage"}, http.StatusOK},
	} {
		t.Run(each.name, func(t *testing.T) {
			client, runtime := tests.NewWithRuntime(t)
			exec(t, client, recordedSQL(t, "workflow-reads.setup"))
			for _, permission := range each.permissions {
				exec(t, client, `insert into public.role_has_permissions (permission_id, role_id)
					select p.id, r.id from public.permissions p, public.roles r join public.organizations o on o.id = r.organization_id
					where p.name = ? and p.guard_name = r.guard_name and r.name = 'member' and o.slug = 'acme-manufacturing'`, permission)
			}
			browser := tests.NewBrowser(t, client.Client)
			browser.Runtime = runtime
			browser.SignIn("viewer@example.test")
			acme := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
			if res := browser.Send(http.MethodPost, "/api/v1/organizations/"+acme+each.path, nil, nil); res.Status != each.want {
				t.Errorf("%d %s", res.Status, res.Body)
			}
		})
	}
}

// A member who may no longer see devices has an empty bell and marks nothing read; it
// is as it was once they may again. A removed member is refused.
func Test_automation_bell_follows_device_access(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "bell.setup"))
	browser := tests.NewBrowser(t, client.Client)
	browser.SignIn("admin@example.test")
	url := "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`) + "/alert-notifications"
	unread := func() string {
		t.Helper()
		res := browser.Send(http.MethodGet, url+"/summary", nil, nil)
		if res.Status != http.StatusOK {
			t.Fatalf("the summary: %d %s", res.Status, res.Body)
		}

		return res.Body
	}
	const nothing = `{"data":{"newest_unread_activation_id":null,"unread":0,"waiting":0}}`
	before := unread()
	if jsonEqual(t, before, nothing) {
		t.Fatal("the fixture has nothing unread")
	}

	exec(t, client, `create temporary table kept on commit drop as select rp.* from public.role_has_permissions rp join public.permissions p on p.id = rp.permission_id where p.name = 'Device.view'`)
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select permission_id from kept)`)
	if got := unread(); !jsonEqual(t, got, nothing) {
		t.Errorf("without device access the bell counts %s", got)
	}
	var page struct{ Data []any }
	if res := browser.Send(http.MethodGet, url, nil, nil); json.Unmarshal([]byte(res.Body), &page) != nil || res.Status != http.StatusOK || len(page.Data) != 0 {
		t.Errorf("without device access the bell lists %d %s", res.Status, res.Body)
	}
	ids := value[string](t, client, `select json_agg(id)::text from public.notifications where read_at is null and notifiable_id = (select id from public.users where email = 'admin@example.test')`)
	if res := browser.Send(http.MethodPost, url+"/read", json.RawMessage(`{"ids":`+ids+`}`), nil); res.Status != http.StatusOK {
		t.Errorf("marking read: %d %s", res.Status, res.Body)
	}

	exec(t, client, `insert into public.role_has_permissions select * from kept`)
	if got := unread(); !jsonEqual(t, got, before) {
		t.Errorf("the bell came back as %s, it was %s", got, before)
	}

	exec(t, client, `delete from public.organization_user where user_id = (select id from public.users where email = 'admin@example.test')`)
	for _, path := range []string{url, url + "/summary"} {
		if res := browser.Send(http.MethodGet, path, nil, nil); res.Status != http.StatusForbidden {
			t.Errorf("a removed member reads %s: %d", path, res.Status)
		}
	}
}

// A device whose newer configuration was refused still runs the one applied, so an
// automation bound to that one can be turned on.
func Test_automation_activates_on_a_device_that_refused_a_newer_configuration(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	exec(t, client, recordedSQL(t, "automations.setup"))
	asha := tests.NewBrowser(t, client.Client)
	asha.Runtime = runtime
	asha.SignIn("admin@example.test")
	asha.Replay("automations.settings.on")
	exec(t, client, recordedSQL(t, "automations.drafts.setup"))
	exec(t, client, recordedSQL(t, "automations.deploys.setup"))
	exec(t, client, `update public.devices set deployment_status = 'failed', deployment_generation = applied_generation + 1 where uuid = '00000000-0000-4000-8000-0000000a1a01'`)
	asha.Replay("automations.deploy.activated")
}
