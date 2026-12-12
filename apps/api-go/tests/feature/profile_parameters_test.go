package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// What a person changes of a device type's parameters (spec 041, Part 12l-3c), replayed
// in the order the PHP application answered it. A parameter a request made has a UUID
// of this build's own, so the order request that names it names this build's; what the
// requests left is compared at the end.
func Test_device_profile_parameters(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "profile-parameters.setup"))

	made := map[string]string{}
	open := func(person string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Rewrite = made
		browser.SignIn(person)

		return browser
	}
	vik, asha := open("viewer@example.test"), open("admin@example.test")
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "profile-parameters.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 45 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	madeBy := map[string]string{
		"profile-parameters.store":                `select uuid::text from public.profile_parameters where device_profile_id = 982001 and key = 'energy'`,
		"profile-parameters.store.plain":          `select uuid::text from public.profile_parameters where device_profile_id = 982001 and key = 'note'`,
		"profile-parameters.store.boolean-states": `select uuid::text from public.profile_parameters where device_profile_id = 982001 and key = 'pump_on'`,
	}
	for _, name := range order {
		browser := asha
		if strings.HasPrefix(name, "profile-parameters.viewer.") {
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
	organizationEffects(t, client, "profile-parameters.effects")
}
