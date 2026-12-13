package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// Where a device is in the hierarchy (spec 041, Part 13e), replayed in the order the
// PHP application answered it: placed under leaf names, moved, taken out, its history,
// and the devices at an entity or in its branch. What the requests left is compared at
// the end.
func Test_entity_placements(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "placements.setup"))

	vik := tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test")
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "placements.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	for _, name := range order {
		if strings.HasPrefix(name, "placements.viewer.") {
			vik.Replay(name)
		} else {
			asha.Replay(name)
		}
	}
	organizationEffects(t, client, "placements.effects")
}
