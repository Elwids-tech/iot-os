package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// Stopping the readings from before a move being shared (spec 031; spec 041, Part 13j),
// replayed in the order the PHP application was asked, then what it left compared.
func Test_domain_devices_link_history(t *testing.T) {
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "device-links.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "device-links.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 10 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	client := tests.New(t)
	exec(t, client, setup)
	browsers := map[string]*tests.Browser{}
	for _, name := range order {
		person := "admin@example.test"
		if strings.HasPrefix(strings.TrimPrefix(name, "device-links."), "viewer.") {
			person = "viewer@example.test"
		}
		browser := browsers[person]
		if browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			browser.SignIn(person)
			browsers[person] = browser
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "device-links.effects")
}
