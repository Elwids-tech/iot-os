package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// What a person changes of a device type's own record and its parameter groups (spec
// 041, Part 12l-3b), replayed in the order the PHP application answered it. A profile
// or group a request made has a UUID of this build's own, so later requests that name
// it name this build's; what the requests left is compared at the end.
func Test_device_profile_writes(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "profile-writes.setup"))

	made := map[string]string{}
	open := func(person string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Rewrite = made
		browser.SignIn(person)

		return browser
	}
	vik, asha := open("viewer@example.test"), open("admin@example.test")
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "profile-writes.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 60 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	madeBy := map[string]string{
		"profile-writes.store":         `select uuid::text from public.device_profiles where code = 'heat-pump.v2'`,
		"profile-writes.store.plain":   `select uuid::text from public.device_profiles where code = 'plain'`,
		"profile-writes.group":         `select uuid::text from public.profile_parameter_groups where device_profile_id = 981001 and code = 'power'`,
		"profile-writes.group.ordered": `select uuid::text from public.profile_parameter_groups where device_profile_id = 981001 and code = 'gas'`,
	}
	for _, name := range order {
		browser := asha
		if strings.HasPrefix(name, "profile-writes.viewer.") {
			browser = vik
		}
		browser.Replay(name)
		if query, has := madeBy[name]; has {
			var answer struct{ Data struct{ UUID string } }
			if err := json.Unmarshal(tests.Recorded(t, name).Response.Body, &answer); err != nil {
				t.Fatal(err)
			}
			made[answer.Data.UUID] = value[string](t, client, query)
		}
	}
	organizationEffects(t, client, "profile-writes.effects")
}
