package feature_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/domain/devices"
	"app/tests"
)

// Bulk onboarding (spec 041, Part 13g-2), replayed in the order the PHP application
// answered it, each request at the time it was answered: the refusals, a run held at
// the billing account's device limit, the run read back, and its retry once the limit
// is lifted, with the runtime checking each configuration. A run's job goes on the
// database queue, as PHP's does; it runs as the worker would, where PHP's ran. The
// devices a run makes have UUIDs of their own here; the browsers learn them from the
// answers.
func Test_v1_bulk_onboarding(t *testing.T) {
	// A run's job is queued, as on the PHP deployment: kept, then run by the test.
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"QUEUE_CONNECTION": "database"})
	exec(t, client, recordedSQL(t, "bulk.setup"))

	clock := func(at time.Time) { client.TravelTo(at) }
	rewrite := map[string]string{}
	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Clock = clock
		browser.Runtime = runtime
		browser.Learn, browser.Rewrite = true, rewrite
		browser.Replay(login + ".csrf-cookie")
		browser.Replay(login)

		return browser
	}
	asha, vik := open("bulk.login.admin"), open("bulk.login.viewer")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "bulk.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 30 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		if strings.HasSuffix(name, ".sql") {
			exec(t, client, recordedSQL(t, name))

			continue
		}
		if strings.HasPrefix(name, "bulk.job.") {
			replayBulkJob(t, client, runtime, name)

			continue
		}
		browser := asha
		if strings.HasPrefix(strings.TrimPrefix(name, "bulk."), "viewer.") {
			browser = vik
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "bulk.effects")
}

// replayBulkJob runs the run's one queued job, at the time PHP's worker ran it, against
// a fake runtime that expects what PHP's asked it.
func replayBulkJob(t *testing.T, client *laraveltest.Client, runtime *tests.Runtime, name string) {
	t.Helper()
	example := tests.Recorded(t, name)
	var job struct {
		Run string `json:"run"`
	}
	if err := json.Unmarshal(example.Request.Body, &job); err != nil {
		t.Fatal(err)
	}
	queued := `from api_go.jobs where payload::text like '%OnboardDiscoveredSources%'`
	if count := value[int64](t, client, `select count(*) `+queued); count != 1 {
		t.Fatalf("%s: %d bulk onboarding jobs were queued, not one", name, count)
	}
	exec(t, client, `delete `+queued)
	at, err := time.Parse(time.RFC3339, example.At)
	if err != nil {
		t.Fatal(err)
	}
	client.TravelTo(at)
	exchanges := example.Runtimes
	if example.Runtime != nil {
		exchanges = []tests.RuntimeExchange{*example.Runtime}
	}
	runtime.Expect(name, exchanges)
	run := value[int64](t, client, `select id from public.device_bulk_onboardings where uuid = ?::uuid`, job.Run)
	if err := (devices.OnboardDiscoveredSources{Run: run}).Handle(client.Context()); err != nil {
		t.Fatal(err)
	}
	runtime.Done()
}
