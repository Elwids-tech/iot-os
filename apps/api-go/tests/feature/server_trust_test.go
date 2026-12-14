package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// A connection's server certificate accepted, its write sign-in given and taken away,
// and its writing switch (spec 041, Part 16), replayed in the order the PHP application
// was asked.
func Test_domain_deviceAdapters_server_trust(t *testing.T) {
	var setup, copies string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-reads.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(tests.Recorded(t, "server-trust.setup").Request.Body, &copies); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "server-trust.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 30 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true"})
	exec(t, client, setup)
	exec(t, client, copies)
	browsers := map[string]*tests.Browser{}
	for _, name := range order {
		person := "admin@example.test"
		if strings.HasPrefix(strings.TrimPrefix(name, "server-trust."), "viewer.") {
			person = "viewer@example.test"
		}
		browser := browsers[person]
		if browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			browser.SignIn(person)
			browser.Runtime = runtime
			browsers[person] = browser
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "server-trust.effects")
}
