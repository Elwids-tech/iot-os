package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// A draft's decoder tested and a data source's proposal decided from its page (spec
// 041, Part 13i), replayed in the order the PHP application was asked with the adapter
// manager faked as it was (an OPC UA draft tested by its point map's review check); then the revisions, proposals and draft held against PHP's.
func Test_domain_deviceAdapters_decoder_test_and_proposal_decision(t *testing.T) {
	sql := func(name string) string {
		var body string
		if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &body); err != nil {
			t.Fatal(err)
		}

		return body
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-tests.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 15 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true", "IOT_OPCUA_MAX_POINTS": "5"})
	exec(t, client, sql("adapter-reads.setup"))
	exec(t, client, sql("adapter-tests.setup"))
	browsers := map[string]*tests.Browser{}
	for _, name := range order {
		if tests.Recorded(t, name).Request.Method == "SQL" {
			exec(t, client, sql(name))

			continue
		}
		person := "admin@example.test"
		if strings.HasPrefix(name, "adapter-tests.viewer.") {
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
	organizationEffects(t, client, "adapter-tests.effects")
}
