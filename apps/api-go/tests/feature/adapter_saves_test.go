package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// Data sources saved and deleted (spec 041, Part 13g), replayed in the order the PHP
// application was asked with the adapter manager faked as it was; then the data
// sources, their revisions and events held against PHP's.
func Test_domain_deviceAdapters_saves_and_deletes(t *testing.T) {
	var setup, saves string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-reads.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(tests.Recorded(t, "adapter-saves.setup").Request.Body, &saves); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-saves.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 50 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true", "IOT_WEBHOOK_PUBLIC_URL": "https://hooks.example.test",
		// The receiver is told by a queued job, as on the PHP deployment: kept, not run.
		"QUEUE_CONNECTION": "database"})
	exec(t, client, setup)
	exec(t, client, saves)
	browsers := map[string]*tests.Browser{}
	for _, name := range order {
		person := "admin@example.test"
		switch rest := strings.TrimPrefix(name, "adapter-saves."); {
		case strings.HasPrefix(rest, "viewer."):
			person = "viewer@example.test"
		case strings.HasPrefix(rest, "guest."):
			person = ""
		}
		browser := browsers[person]
		if browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			if person != "" {
				browser.SignIn(person)
			} else {
				browser.Replay("adapter-saves.guest.csrf-cookie")
			}
			browser.Runtime = runtime
			browsers[person] = browser
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "adapter-saves.effects")
	var syncs int64
	if err := json.Unmarshal(tests.Recorded(t, "adapter-saves.syncs").Response.Body, &syncs); err != nil {
		t.Fatal(err)
	}
	queued := value[int64](t, client, `select count(*) from api_go.jobs where queue = 'device-adapters'`)
	if queued != syncs || syncs == 0 {
		t.Errorf("%d webhook sources were queued to tell the receiver; PHP queued %d", queued, syncs)
	}
}
