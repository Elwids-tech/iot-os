package feature_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"app/tests"
)

// Building a point map (spec 041, Part 13j): equipment like one mapped, readings
// suggested from the server's points, the command points of a map and a device type
// made from its readings, replayed in the order the PHP application was
// asked, with the adapter manager faked as it was and asked what it was asked.
func Test_domain_deviceAdapters_point_maps(t *testing.T) {
	var setup, paused string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-reads.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(tests.Recorded(t, "point-maps.setup").Request.Body, &paused); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "point-maps.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 10 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true", "IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts")})
	exec(t, client, setup)
	exec(t, client, paused)
	browsers := map[string]*tests.Browser{}
	for _, name := range order {
		person := "admin@example.test"
		if strings.HasPrefix(strings.TrimPrefix(name, "point-maps."), "viewer.") {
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
	organizationEffects(t, client, "point-maps.effects")
}
