package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"app/tests"
)

// Telemetry retention, for the platform (spec 041, T051), replayed against what the
// PHP application answered.
func Test_v1_admin_telemetry_retention(t *testing.T) {
	client := tests.New(t)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "retention.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	for _, name := range []string{"show", "update", "organizations"} {
		guest.Replay("retention." + name + ".guest")
	}

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("retention.login.admin.csrf-cookie")
	asha.Replay("retention.login.admin")
	for _, name := range []string{"show.admin", "show.admin.organization", "show.admin.unknown", "update.admin", "organizations.admin"} {
		asha.Replay("retention." + name)
	}

	mona := tests.NewBrowser(t, client.Client)
	mona.Replay("retention.login.manager.csrf-cookie")
	mona.Replay("retention.login.manager")
	tests.Matches(t, "retention.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	for _, name := range []string{"platform", "acme", "harbour", "beacon", "unknown", "not-a-uuid"} {
		mona.Replay("retention.show." + name)
	}
	for _, name := range []string{"all", "search", "slug", "nothing", "page", "large", "small", "words"} {
		mona.Replay("retention.organizations." + name)
	}
	for _, name := range []string{"empty", "no-days", "no-revision", "text", "zero", "long", "fraction", "confirm", "list"} {
		mona.Replay("retention.update.check." + name)
	}
	for _, name := range []string{"unknown", "stale", "platform.longer", "platform.shorter", "platform.confirmed", "acme",
		"harbour.shorter", "acme.cleared", "beacon.same", "platform.cleared"} {
		mona.Replay("retention.update." + name)
	}
	organizationEffects(t, client, "retention.effects")
}
