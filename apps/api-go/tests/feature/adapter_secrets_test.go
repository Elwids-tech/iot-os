package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// A webhook source's signing secrets written (spec 041, T065): replayed in the order
// the PHP application was asked, on the fixtures the reads use, with the adapter
// manager faked as it was; then the secrets, events and retries left held against
// PHP's.
func Test_domain_deviceAdapters_webhook_create_and_revoke(t *testing.T) {
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-reads.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-secrets.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 15 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true", "IOT_WEBHOOK_PUBLIC_URL": "https://hooks.example.test",
		// The receiver is told again by a queued job, as on the PHP deployment: kept, not run.
		"QUEUE_CONNECTION": "database"})
	exec(t, client, setup)
	browsers := map[string]*tests.Browser{}
	for _, name := range order {
		person := "admin@example.test"
		switch rest := strings.TrimPrefix(name, "adapter-secrets."); {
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
				browser.Replay("adapter-secrets.guest.csrf-cookie")
			}
			browser.Runtime = runtime
			browsers[person] = browser
		}
		if name == "adapter-secrets.revoke.rejected" {
			made := value[string](t, client, `select uuid::text from public.device_adapter_webhook_secrets where device_adapter_id = 970042 and label = 'New console'`)
			browser.Rewrite = map[string]string{"{generated}": made}
		}
		browser.Replay(name)
		browser.Rewrite = nil
	}
	organizationEffects(t, client, "adapter-secrets.effects")
	var retries int64
	if err := json.Unmarshal(tests.Recorded(t, "adapter-secrets.retries").Response.Body, &retries); err != nil {
		t.Fatal(err)
	}
	queued := value[int64](t, client, `select count(*) from api_go.jobs where queue = 'device-adapters'`)
	if queued != retries || retries == 0 {
		t.Errorf("%d changes were queued to tell the receiver again; PHP queued %d", queued, retries)
	}
}
