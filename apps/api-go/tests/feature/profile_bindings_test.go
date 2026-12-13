package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// What a person changes of a device type's transport bindings (spec 041, Part 12l-3e),
// replayed in the order the PHP application answered it. What the requests left is
// compared at the end.
func Test_device_profile_bindings(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "profile-bindings.setup"))

	made := map[string]string{}
	open := func(person string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Rewrite = made
		browser.SignIn(person)

		return browser
	}
	vik, asha := open("viewer@example.test"), open("admin@example.test")
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "profile-bindings.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 25 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		browser := asha
		if strings.HasPrefix(name, "profile-bindings.viewer.") {
			browser = vik
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "profile-bindings.effects")
}
