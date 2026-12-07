package feature_test

import (
	"encoding/json"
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
	// The PHP worker took the alerts and events; its commands are the next test's.
	for _, id := range ticked {
		if err := devices.TickAction(client.Context(), id); err != nil {
			t.Errorf("action %s: %v", id, err)
		}
	}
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

// An automation's commands (DagActions::tick for action.command.v1), ticked in the order
// the PHP worker ticked them, each with what it asked the runtime: sent, suppressed by
// the target's cooldown and rate, refused on the way, held for an approver who lost
// the permission or a building's write switch, and those already sent followed to
// their outcome. A tick the PHP worker threw on leaves its action for the next pass.
func Test_automation_worker_sends_commands(t *testing.T) {
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_BUILDING_WRITES_ENABLED": "true"})
	exec(t, client, recordedSQL(t, "automation-commands.setup"))
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "automation-commands.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 20 {
		t.Fatalf("only %d ticks were recorded", len(order))
	}
	for _, name := range order {
		example := tests.Recorded(t, name)
		runtime.Expect(name, example.Runtimes)
		err := devices.TickAction(client.Context(), example.Request.Path)
		runtime.Done()
		if threw := example.Response.Status == 500; threw != (err != nil) {
			t.Errorf("%s: the PHP worker threw %v; this tick returned %v", name, threw, err)
		}
	}
	organizationEffects(t, client, "automation-commands.effects")
}

// An alert that pushes to someone writes their push delivery beside the email, in the
// action's transaction.
func Test_automation_worker_queues_pushes(t *testing.T) {
	client := tests.NewWithEnv(t, pushing)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "worker.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	exec(t, client, `update public.automation_workflows set notification_settings = json_build_object('enabled', true, 'recipient_ids', json_build_array((select id from public.users where email = 'admin@example.test')))
		where uuid = '00000000-0000-4000-8000-0000000f0002'`)
	pushTo(t, client, "admin@example.test")
	if err := devices.TickAction(client.Context(), "a1"+strings.Repeat("0", 62)); err != nil {
		t.Errorf("the alert ticks with %v", err)
	}
	if left := value[string](t, client, `select (select status from public.automation_actions where id like 'a1%') || ' ' ||
		(select string_agg(channel || ' ' || status, ', ' order by channel) from public.automation_alert_deliveries)`); left != "succeeded email cancelled, push cancelled" {
		t.Errorf("the action left %s", left)
	}
}
