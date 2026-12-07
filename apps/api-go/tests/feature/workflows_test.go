package feature_test

import (
	"encoding/json"
	"testing"

	"app/tests"
)

// An organization's automations (spec 041, Part 10a): the settings that turn them on
// and stop them, one automation as its editor reads it, its layout, what it asked for,
// one deployment and the runtime's health, replayed against what the PHP application
// answered, with the runtime faked on both sides.
func Test_v1_workflows(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "automations.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	open := func() *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Runtime = runtime

		return browser
	}

	guest := open()
	guest.Replay("automations.csrf-cookie")
	guest.Replay("automations.show.guest")

	nora := open()
	nora.Replay("automations.login.nobody.csrf-cookie")
	nora.Replay("automations.login.nobody")
	nora.Replay("automations.show.nobody")

	vik := open()
	vik.Replay("automations.login.viewer.csrf-cookie")
	vik.Replay("automations.login.viewer")
	for _, name := range []string{"show", "actions", "settings", "settings.update", "layout", "health"} {
		vik.Replay("automations." + name + ".viewer")
	}

	asha := open()
	asha.Replay("automations.login.admin.csrf-cookie")
	asha.Replay("automations.login.admin")
	for _, name := range []string{"show.running", "show.archived", "show.geofence", "show.moved", "show.elsewhere", "show.unknown", "show.not-a-uuid",
		"actions.page", "actions.none", "actions.elsewhere",
		"deployment.running", "deployment.first", "deployment.geofence", "deployment.other", "deployment.elsewhere",
		"health.down", "health.admin",
		"settings.admin", "settings.check.empty", "settings.check.text", "settings.check.negative", "settings.stale", "settings.on", "settings.text-revision", "settings.stop",
		"layout.check.empty", "layout.check.shape", "layout.check.viewport", "layout.check.missing", "layout.stale", "layout.archived", "layout.elsewhere",
		"layout.moved", "layout.text-revision", "layout.cleared"} {
		asha.Replay("automations." + name)
	}
	organizationEffects(t, client, "automations.effects")
}
