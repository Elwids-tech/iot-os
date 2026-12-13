package feature_test

import (
	"net/http"
	"strings"
	"testing"

	"app/tests"
)

// Telemetry captures (spec 041, T065): captures listed, started, shown, stopped,
// suspended and resumed, with the device runtime faked as the PHP application's was,
// replayed in the order PHP was asked; then the activity they left held against PHP's.

func Test_telemetryCapture_index_store_show_update(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	asha, vik, nora, guest := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	for _, person := range []struct {
		browser *tests.Browser
		email   string
	}{{asha, "admin@example.test"}, {vik, "viewer@example.test"}, {nora, "nobody@example.test"}} {
		if res := person.browser.SignIn(person.email); res.Status != http.StatusOK {
			t.Fatalf("%s is not signed in: %d %s", person.email, res.Status, res.Body)
		}
		person.browser.Runtime = runtime
	}
	order := recordedOrder(t, "captures.order")
	if len(order) == 0 {
		t.Fatal("no recorded request to replay")
	}
	for _, name := range order {
		browser := asha
		switch {
		case strings.HasPrefix(name, "captures.guest."):
			browser = guest
		case strings.HasPrefix(name, "captures.vik."):
			browser = vik
		case strings.HasPrefix(name, "captures.nora."):
			browser = nora
		}
		browser.Replay(name)
	}
	t.Logf("%d recorded requests replayed", len(order))
	organizationEffects(t, client, "captures.effects")
}
