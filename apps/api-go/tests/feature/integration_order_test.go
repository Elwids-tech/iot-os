package feature_test

import (
	"net/http"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// Events are numbered in the order they commit, so a reader that has seen event n has
// missed nothing before it: a second writer of an organization waits for the first to end,
// what the first has not committed is not to be seen, and one that rolls back leaves no gap.
func Test_integration_events_AreNumberedAsTheyCommit(t *testing.T) {
	const journal = `select coalesce((select sequence from public.integration_streams where organization_id = 1), 0)`
	// Every client's requests are in a transaction of its own, rolled back when its test
	// ends. Each has an alert of an automation of its own to acknowledge.
	begin := func(t *testing.T, name string) (*laraveltest.Client, func() int) {
		t.Helper()
		client := tests.New(t)
		browser := signedInPersonIntegrations(t, client, "admin@example.test")
		alert := value[string](t, client, `with workflow as (
				insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, created_at, updated_at)
				values (gen_random_uuid(), 1, ?, '{}', '{}', repeat('a', 64), now(), now()) returning id),
			deployment as (
				insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, status, definition_hash, definition, created_at)
				select gen_random_uuid(), id, 1, 1, 'active', 'applied', repeat('a', 64),
					json_build_object('binding', json_build_object('device_uuid', (select uuid from public.devices where organization_id = 1 order by id limit 1))), now()
				from workflow returning id, automation_workflow_id)
			insert into public.automation_alerts (uuid, organization_id, automation_workflow_id, automation_deployment_id, episode, activated_at, created_at, updated_at)
			select gen_random_uuid(), 1, automation_workflow_id, id, 1, now(), now(), now() from deployment returning uuid::text`, name)

		return client, func() int {
			return browser.Send(http.MethodPost, acmeManagedPath+"/alerts/"+alert+"/acknowledge", map[string]any{}, nil).Status
		}
	}
	probe := tests.New(t)
	before := value[int64](t, probe, journal)

	second, acknowledgeSecond := begin(t, "Written second")
	answered := make(chan int, 1)
	t.Run("the first writer", func(t *testing.T) {
		first, acknowledgeFirst := begin(t, "Written first")
		if status := acknowledgeFirst(); status != http.StatusOK {
			t.Fatalf("the first acknowledgement answered %d", status)
		}
		if got := value[int64](t, first, journal); got != before+1 {
			t.Fatalf("the first writer numbered its event %d after %d", got, before)
		}
		go func() { answered <- acknowledgeSecond() }()
		waiting := false
		for until := time.Now().Add(10 * time.Second); !waiting && time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
			// A transaction sees the activity of its first look until it is told to look again.
			exec(t, probe, `select pg_stat_clear_snapshot()`)
			waiting = value[bool](t, probe, `select exists (select 1 from pg_stat_activity
				where datname = current_database() and wait_event_type = 'Lock' and query like '%integration_streams%')`)
		}
		if !waiting {
			t.Error("the second writer does not wait for the first one's number")
		}
		select {
		case status := <-answered:
			t.Fatalf("the second writer answered %d before the first ended", status)
		default:
		}
		if got := value[int64](t, probe, journal); got != before {
			t.Errorf("a reader sees event %d, which is not committed", got)
		}
	})

	// The first rolled back: its number is the second's.
	select {
	case status := <-answered:
		if status != http.StatusOK {
			t.Fatalf("the second acknowledgement answered %d", status)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the second writer still waits after the first ended")
	}
	if got := value[int64](t, second, journal); got != before+1 {
		t.Errorf("the second writer numbered its event %d after %d", got, before)
	}
}
