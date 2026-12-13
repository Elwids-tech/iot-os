package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// Trying a device type's settings on samples (spec 041, Part 12l-3f), replayed in the
// order the PHP application answered it. Nothing is saved, so the draft revision the
// requests name stays where the fixtures put it.
func Test_device_profile_preview(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "profile-preview.setup"))

	vik := tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test")
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "profile-preview.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 40 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		browser := asha
		if strings.HasPrefix(name, "profile-preview.viewer") {
			browser = vik
		}
		browser.Replay(name)
	}
	if revision := value[int64](t, client, `select draft_revision from public.device_profiles where id = 985001`); revision != 4 {
		t.Fatalf("a preview changed the draft revision to %d", revision)
	}
}
