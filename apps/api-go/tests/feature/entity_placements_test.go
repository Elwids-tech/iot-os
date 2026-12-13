package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// Where a device and its parameters are in the hierarchy (spec 041, Part 13c-2), replayed in the order the
// PHP application answered it: placed under leaf names, moved, taken out, its history,
// the devices at an entity or in its branch, one parameter placed apart, and the
// points at an entity with the runtime's latest readings. What the requests left is compared at
// the end.
func Test_entity_placements(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	exec(t, client, recordedSQL(t, "placements.setup"))

	vik := tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test")
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	vik.Runtime, asha.Runtime = runtime, runtime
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
