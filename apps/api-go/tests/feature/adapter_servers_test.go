package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// OPC UA connections saved, deleted, paused, resumed, tried and browsed (spec 041, Part
// 13f), replayed in the order the PHP application was asked with the adapter manager
// faked as it was; then the connections and their events held against PHP's.
func Test_domain_deviceAdapters_connection_writes_and_browsing(t *testing.T) {
	var setup, servers string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-reads.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(tests.Recorded(t, "adapter-servers.setup").Request.Body, &servers); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-servers.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 40 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true"})
	exec(t, client, setup)
	exec(t, client, servers)
	browsers := map[string]*tests.Browser{}
	for _, name := range order {
		person := "admin@example.test"
		switch rest := strings.TrimPrefix(name, "adapter-servers."); {
		case strings.HasPrefix(rest, "viewer."):
			person = "viewer@example.test"
		case strings.HasPrefix(rest, "guest."):
			person = ""
		}
		browser := browsers[person]
		if browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			if person != "" {
				browser.SignIn(person)
			} else {
				browser.Replay("adapter-servers.guest.csrf-cookie")
			}
			browser.Runtime = runtime
			browsers[person] = browser
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "adapter-servers.effects")
}
