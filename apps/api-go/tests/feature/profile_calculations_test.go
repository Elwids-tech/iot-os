package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// A device type's calculations, and checking, compiling and publishing its draft (spec
// 041, Part 12l-3d), replayed in the order the PHP application answered it. An output a
// request made has a UUID of this build's own; the profiles compiled and published hold
// only fixture UUIDs, so their definitions and hashes are compared as they are. What the
// requests left is compared at the end.
func Test_device_profile_calculations(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "profile-calculations.setup"))

	made := map[string]string{}
	open := func(person string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Rewrite = made
		browser.SignIn(person)

		return browser
	}
	vik, asha := open("viewer@example.test"), open("admin@example.test")
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "profile-calculations.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 55 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	madeBy := map[string]string{
		"profile-calculations.store":         `select uuid::text from public.profile_parameters where device_profile_id = 983001 and key = 'doubled'`,
		"profile-calculations.store.integer": `select uuid::text from public.profile_parameters where device_profile_id = 983001 and key = 'count'`,
	}
	for _, name := range order {
		browser := asha
		if strings.HasPrefix(name, "profile-calculations.viewer.") {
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
	organizationEffects(t, client, "profile-calculations.effects")
}
