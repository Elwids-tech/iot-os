package feature_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/domain/adapters"
	"app/tests"
)

// A data source deployed (spec 041, Part 13j): the deploy, cursor and resume requests
// replayed in the order the PHP application answered them, each at its time, and the
// DeployAdapter jobs its worker ran after them run here against a fake adapter manager
// and broker-admin that expect what PHP asked and answer what PHP was answered. What
// they left is compared at the end.
func Test_domain_deviceAdapters_deploy_worker(t *testing.T) {
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{
		"IOT_ADAPTERS_ENABLED": "true", "QUEUE_CONNECTION": "database", "IOT_ADAPTER_QUEUE_CONNECTION": "database",
		"DEVICE_MQTT_URL":     "ssl://mqtt.example.test:8883",
		"DEVICE_MQTT_CA_FILE": filepath.Join(tests.Root(), "contracts", "firmware", "fixtures", "settings", "test-ca.crt"),
	})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-workers.setup"))

	clock := func(at time.Time) { client.TravelTo(at) }
	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Clock = clock
		browser.Runtime = runtime
		browser.Replay(login + ".csrf-cookie")
		browser.Replay(login)

		return browser
	}
	asha, vik := open("adapter-workers.login.admin"), open("adapter-workers.login.viewer")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-workers.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 25 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		example := tests.Recorded(t, name)
		switch example.Request.Method {
		case "SQL":
			exec(t, client, recordedSQL(t, name))
		case "JOB":
			var job struct {
				Operation string `json:"operation"`
			}
			if err := json.Unmarshal(example.Request.Body, &job); err != nil {
				t.Fatal(err)
			}
			at, err := time.Parse(time.RFC3339, example.At)
			if err != nil {
				t.Fatal(err)
			}
			client.TravelTo(at)
			runtime.Expect(name, example.Runtimes)
			deployment := adapters.DeployAdapter{Operation: value[int64](t, client, `select id from public.device_adapter_operations where uuid = ?::uuid`, job.Operation)}
			if err := deployment.Handle(client.Context()); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			runtime.Done()
		default:
			browser := asha
			if strings.HasPrefix(strings.TrimPrefix(name, "adapter-workers."), "viewer.") {
				browser = vik
			}
			browser.Replay(name)
		}
	}
	organizationEffects(t, client, "adapter-workers.effects")
	// Each queued operation went on the device-adapters queue once, as PHP's did.
	var queued int
	if err := json.Unmarshal(tests.Recorded(t, "adapter-workers.jobs").Response.Body, &queued); err != nil {
		t.Fatal(err)
	}
	if got := value[int](t, client, `select count(*)::int from api_go.jobs where queue = 'device-adapters'`); got != queued {
		t.Errorf("%d deployments were queued, PHP queued %d", got, queued)
	}
}
