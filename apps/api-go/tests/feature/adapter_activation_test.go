package feature_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"app/domain/adapters"
	"app/tests"
)

// A data source's sources activated (spec 041, Part 16c): one at a time and in a batch,
// replayed in the order the PHP application answered them, and the ActivateSources job
// its worker ran for the batch run here against a fake runtime that expects what PHP
// asked. The batch is the one this application queued: its uuid is learnt from the
// answer. What they left is compared at the end.
func Test_domain_deviceAdapters_activation(t *testing.T) {
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{
		"IOT_ADAPTERS_ENABLED": "true", "QUEUE_CONNECTION": "database", "IOT_ADAPTER_QUEUE_CONNECTION": "database",
	})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-sources-activate.setup"))

	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Runtime = runtime
		browser.Learn = true
		browser.Replay(login + ".csrf-cookie")
		browser.Replay(login)

		return browser
	}
	asha, vik := open("adapter-sources-activate.login.admin"), open("adapter-sources-activate.login.viewer")
	// Either names the batch Asha's answer made.
	if asha.Rewrite == nil {
		asha.Rewrite = map[string]string{}
	}
	vik.Rewrite = asha.Rewrite

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-sources-activate.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 20 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		example := tests.Recorded(t, name)
		switch example.Request.Method {
		case "SQL":
			exec(t, client, recordedSQL(t, name))
		case "JOB":
			var job struct {
				Batch   string                 `json:"batch"`
				Sources []adapters.BatchSource `json:"sources"`
			}
			if err := json.Unmarshal(example.Request.Body, &job); err != nil {
				t.Fatal(err)
			}
			batch, learnt := asha.Rewrite[job.Batch]
			if !learnt {
				t.Fatalf("%s: the batch %s was not answered here", name, job.Batch)
			}
			if at, err := time.Parse(time.RFC3339, example.At); err == nil {
				client.TravelTo(at)
			}
			runtime.Expect(name, example.Runtimes)
			run := adapters.ActivateSources{Batch: batch, Sources: job.Sources,
				Adapter: value[int64](t, client, `select id from public.device_adapters where uuid = '00000000-0000-4000-8000-0000000ad020'`),
				Actor:   value[int64](t, client, `select id from public.users where email = 'admin@example.test'`)}
			if err := run.Handle(client.Context()); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			runtime.Done()
		default:
			browser := asha
			if strings.HasPrefix(strings.TrimPrefix(name, "adapter-sources-activate."), "viewer.") {
				browser = vik
			}
			browser.Replay(name)
		}
	}
	organizationEffects(t, client, "adapter-sources-activate.effects")
	// The deployments and the batch went on the device-adapters queue as PHP's did.
	var queued int
	if err := json.Unmarshal(tests.Recorded(t, "adapter-sources-activate.jobs").Response.Body, &queued); err != nil {
		t.Fatal(err)
	}
	if got := value[int](t, client, `select count(*)::int from api_go.jobs where queue = 'device-adapters'`); got != queued {
		t.Errorf("%d jobs were queued, PHP queued %d", got, queued)
	}
	// The batches are kept in the cache table the API and the adapter worker share, as
	// ActivateSources::cache keeps them, though this client's CACHE_STORE is `memory`:
	// a worker whose container set none kept its progress where the API never read it.
	if got := value[int](t, client, `select count(*)::int from api_go.cache where key like '%adapter-activation-batches:adapter-activation:%'`); got == 0 {
		t.Error("no batch is in the shared cache table")
	}
}
