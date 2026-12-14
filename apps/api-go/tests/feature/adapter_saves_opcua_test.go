package feature_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"app/tests"
)

// OPC UA data sources saved (spec 041, Part 16b), replayed in the order the PHP
// application was asked, with the adapter manager faked as it was and the organization
// held to five points; then the data source, its revisions, the device types published
// for its commands and the events held against PHP's.
func Test_domain_deviceAdapters_opcua_saves(t *testing.T) {
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-saves-opcua.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 10 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true", "IOT_OPCUA_MAX_POINTS": "5", "QUEUE_CONNECTION": "database",
		"IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts")})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-saves-opcua.setup"))
	browser := tests.NewBrowser(t, client.Client)
	browser.SignIn("admin@example.test")
	browser.Runtime = runtime
	for _, name := range order {
		if tests.Recorded(t, name).Request.Method == "SQL" {
			exec(t, client, recordedSQL(t, name))

			continue
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "adapter-saves-opcua.effects")
}
