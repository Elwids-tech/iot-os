package feature_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// Discovery provisioning (spec 041, Part 13j), replayed in the order the PHP application
// answered it, each request at the time it was answered, with broker-admin the fake
// runtime: connections and gateways registered and given their broker access, given it
// again, and the refusals on the way. What a request makes has UUIDs of its own here;
// the browsers learn them from the answers.
func Test_v1_discovery_provisioning(t *testing.T) {
	client, runtime := tests.NewWithRuntimeEnv(t, nil)
	exec(t, client, recordedSQL(t, "provisioning.setup"))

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
	asha, vik := open("provisioning.login.admin"), open("provisioning.login.viewer")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "provisioning.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 30 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		browser := asha
		if strings.HasPrefix(strings.TrimPrefix(name, "provisioning."), "viewer.") {
			browser = vik
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "provisioning.effects")
}
