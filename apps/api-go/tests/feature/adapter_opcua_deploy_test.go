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

// An OPC UA data source deployed (spec 041, Part 16e): its deploy request, the
// DeployAdapter jobs that sent its connection with the trusted certificate and the write
// sign-in and carried the device it collects to the revision's command points, and the
// connection's writing switch and certificate that redeployed it, replayed in the order
// the PHP application answered them against a fake adapter manager, broker-admin and
// device runtime that expect what PHP asked. What they left is compared at the end.
func Test_domain_deviceAdapters_opcua_deploy(t *testing.T) {
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{
		"IOT_ADAPTERS_ENABLED": "true", "QUEUE_CONNECTION": "database", "IOT_ADAPTER_QUEUE_CONNECTION": "database",
		"IOT_BUILDING_WRITES_ENABLED": "true",
		"DEVICE_MQTT_URL":             "ssl://mqtt.example.test:8883",
		"DEVICE_MQTT_CA_FILE":         filepath.Join(tests.Root(), "contracts", "firmware", "fixtures", "settings", "test-ca.crt"),
	})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-servers-deploys.setup"))

	clock := func(at time.Time) { client.TravelTo(at) }
	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Clock = clock
		browser.Runtime = runtime
		browser.Replay(login + ".csrf-cookie")
		browser.Replay(login)

		return browser
	}
	asha, vik := open("adapter-servers-deploys.login.admin"), open("adapter-servers-deploys.login.viewer")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-servers-deploys.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 10 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		example := tests.Recorded(t, name)
		switch example.Request.Method {
		case "SQL":
			exec(t, client, recordedSQL(t, name))
		case "JOB":
			at, err := time.Parse(time.RFC3339, example.At)
			if err != nil {
				t.Fatal(err)
			}
			client.TravelTo(at)
			runtime.Expect(name, example.Runtimes)
			// The data source's newest queued operation, as the recorder ran it.
			deployment := adapters.DeployAdapter{Operation: value[int64](t, client,
				`select max(id) from public.device_adapter_operations where device_adapter_id = 970044 and status = 'queued'`)}
			if err := deployment.Handle(client.Context()); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			runtime.Done()
		default:
			browser := asha
			if strings.HasPrefix(strings.TrimPrefix(name, "adapter-servers-deploys."), "viewer.") {
				browser = vik
			}
			browser.Replay(name)
		}
	}
	organizationEffects(t, client, "adapter-servers-deploys.effects")
	var queued int
	if err := json.Unmarshal(tests.Recorded(t, "adapter-servers-deploys.jobs").Response.Body, &queued); err != nil {
		t.Fatal(err)
	}
	if got := value[int](t, client, `select count(*)::int from api_go.jobs where queue = 'device-adapters'`); got != queued {
		t.Errorf("%d jobs were queued on device-adapters, PHP queued %d", got, queued)
	}
}
