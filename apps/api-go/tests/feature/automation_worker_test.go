package feature_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"app/domain/devices"
	"app/tests"
)

// The automation worker and the runtime's command check (spec 041, T068): one pass of
// the worker over the recorded actions, then every check the PHP application was
// asked, and what they left behind.
func Test_automation_worker_and_command_check(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "worker.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	var ticked []string
	if err := json.Unmarshal(tests.Recorded(t, "worker.ticks").Request.Body, &ticked); err != nil {
		t.Fatal(err)
	}
	if len(ticked) < 9 {
		t.Fatalf("only %d actions were recorded", len(ticked))
	}
	if err := devices.WorkAutomations(client.Context(), func(id string, err error) { t.Errorf("action %s: %v", id, err) }); err != nil {
		t.Fatal(err)
	}
	// The pass took what the PHP worker took, and nothing is left waiting but commands.
	if waiting := value[string](t, client, `select coalesce(string_agg(id, ',' order by id), '') from public.automation_actions
		where status in ('accepted', 'dispatched') and kind <> 'action.command.v1'`); waiting != "" {
		t.Errorf("the pass left %s waiting", waiting)
	}

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "command-check.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	runtime := tests.NewBrowser(t, client.Client)
	for _, name := range order {
		if name == "command-check.stopped" {
			exec(t, client, `update public.automation_settings set stopped = true where organization_id = (select id from public.organizations where slug = 'acme-manufacturing')`)
		}
		runtime.Replay(name)
	}
	exec(t, client, `update public.automation_settings set stopped = false where organization_id = (select id from public.organizations where slug = 'acme-manufacturing')`)
	organizationEffects(t, client, "worker.effects")
}

// An action that sends a device command is not taken on this build: the pass leaves
// it as it was for the device commands to come.
func Test_automation_worker_leaves_commands(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "worker.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	exec(t, client, `delete from public.automation_actions where kind <> 'action.command.v1'`)
	exec(t, client, `update public.automation_actions set command_uuid = null where id like 'c1%'`)
	before := value[string](t, client, `select string_agg(id || status || updated_at::text, ',' order by id) from public.automation_actions`)
	if err := devices.WorkAutomations(client.Context(), func(id string, err error) { t.Errorf("action %s: %v", id, err) }); err != nil {
		t.Fatal(err)
	}
	if err := devices.TickAction(client.Context(), "c1"+strings.Repeat("0", 62)); !errors.Is(err, devices.ErrCommandAction) {
		t.Errorf("a command action ticks with %v", err)
	}
	if after := value[string](t, client, `select string_agg(id || status || updated_at::text, ',' order by id) from public.automation_actions`); after != before {
		t.Errorf("the command actions changed: %s", after)
	}
}

// An alert that owes people a notification is held, as the runtime's transitions are,
// until the alerts worker is ported: the action stays waiting.
func Test_automation_worker_holds_notifications(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "worker.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	exec(t, client, `update public.automation_workflows set notification_settings = json_build_object('enabled', true, 'recipient_ids', json_build_array((select min(id) from public.users)))
		where uuid = '00000000-0000-4000-8000-0000000f0002'`)
	err := devices.TickAction(client.Context(), "a1"+strings.Repeat("0", 62))
	if err == nil || !strings.Contains(err.Error(), "an alert's notifications") {
		t.Errorf("the alert ticks with %v", err)
	}
	if left := value[string](t, client, `select (select status from public.automation_actions where id like 'a1%') || ' ' ||
		(select count(*) from public.automation_alerts where automation_workflow_id is not null)`); left != "accepted 0" {
		t.Errorf("the held action left %s", left)
	}
}
