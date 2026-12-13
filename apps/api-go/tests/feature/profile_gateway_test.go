package feature_test

import (
	"encoding/json"
	"testing"

	"app/tests"
)

// The gateway health profile (spec 041, Part 12l-3g), replayed in the order the PHP
// application answered it: made and published once, the same one after, a deleted
// draft holding the code making way. What the requests left is compared at the end.
func Test_device_profile_gateway_health(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "profile-gateway.setup"))

	vik := tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test")
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "profile-gateway.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) != 3 {
		t.Fatalf("%d requests were recorded, not 3", len(order))
	}
	vik.Replay(order[0])
	asha.Replay(order[1])
	asha.Replay(order[2])
	organizationEffects(t, client, "profile-gateway.effects")
}
