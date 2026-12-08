package feature_test

import (
	"encoding/json"
	"testing"

	"app/tests"
)

// An organization's automations (spec 041, Parts 10a to 10c): the settings that turn them on
// and stop them, one automation as its editor reads it, its layout, what it asked for,
// one deployment and the runtime's health (Part 10a), drafts checked, kept and
// simulated (Part 10b), then automations and geofence workflows turned on and off
// (Part 10c), replayed against what the PHP application answered, with the runtime
// faked on both sides.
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

	// Part 10b: drafts checked, kept and simulated.
	var drafts string
	if err := json.Unmarshal(tests.Recorded(t, "automations.drafts.setup").Request.Body, &drafts); err != nil {
		t.Fatal(err)
	}
	exec(t, client, drafts)
	vik.Replay("automations.validate.viewer")
	for _, name := range []string{"validate.empty", "validate.shape", "validate.too-large", "validate.no-device", "validate.no-configuration",
		"validate.no-parameter", "validate.no-mapping", "validate.bad-value", "validate.settings-refused", "validate.down", "validate.diagnosed"} {
		asha.Replay("automations." + name)
	}
	vik.Replay("automations.store.viewer")
	for _, name := range []string{"store.check", "store.diagnosed", "store.created",
		"update.archived", "update.elsewhere", "update.check", "update.stale", "update.text-revision", "update.saved"} {
		asha.Replay("automations." + name)
	}
	vik.Replay("automations.fence.store.viewer")
	for _, name := range []string{"fence.store.check", "fence.store.binding-text", "fence.store.binding-fields", "fence.store.elsewhere",
		"fence.store.no-device", "fence.store.wrong-configuration", "fence.store.uncompiled", "fence.store.created",
		"fence.update.check", "fence.update.stale", "fence.update.saved"} {
		asha.Replay("automations." + name)
	}
	vik.Replay("automations.simulate.viewer")
	for _, name := range []string{"simulate.check", "simulate.stale", "simulate.outside", "simulate.ran",
		"fence.simulate.stale", "fence.simulate.outside", "fence.simulate.empty-event", "fence.simulate.ran"} {
		asha.Replay("automations." + name)
	}
	organizationEffects(t, client, "automations.drafts.effects")

	// Part 10c: turned on and off.
	recordedSQL := func(name string) {
		var sql string
		if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &sql); err != nil {
			t.Fatal(err)
		}
		exec(t, client, sql)
	}
	recordedSQL("automations.deploys.setup")
	vik.Replay("automations.deploy.viewer")
	for _, name := range []string{"deploy.check", "deploy.stale", "deploy.stopped"} {
		asha.Replay("automations." + name)
	}
	recordedSQL("automations.deploys.resume")
	for _, name := range []string{"deploy.uncompiled", "deploy.no-grants", "deploy.grants-shape", "deploy.grant-mismatch", "deploy.grant-twice", "deploy.duration",
		"deploy.binding-stale", "deploy.activated", "deploy.again", "deploy.reused", "deploy.pending", "deploy.moved", "deploy.archived",
		"deploy.disable-grants", "deploy.disabled"} {
		asha.Replay("automations." + name)
	}
	vik.Replay("automations.fence.deploy.viewer")
	for _, name := range []string{"fence.deploy.check", "fence.deploy.stale", "fence.deploy.binding", "fence.deploy.uncompiled", "fence.deploy.activated",
		"fence.deploy.again", "fence.deploy.reused", "fence.deploy.pending"} {
		asha.Replay("automations." + name)
	}
	organizationEffects(t, client, "automations.deploys.effects")

	// Part 10e: who their alerts reach.
	for _, name := range []string{"show", "update", "recipients"} {
		vik.Replay("automations.notifications." + name + ".viewer")
		asha.Replay("automations.notifications." + name + ".elsewhere")
	}
	for _, name := range []string{"show.automation", "show.geofence",
		"update.check.nothing", "update.check.no-revision", "update.check.negative-revision", "update.check.text-enabled", "update.check.no-clear",
		"update.check.no-recipients", "update.check.recipients-text", "update.check.too-many", "update.check.twice", "update.check.zero", "update.check.named",
		"update.none", "update.unverified", "update.outsider", "update.unknown", "update.stale", "update.saved", "update.text", "update.off", "show.saved",
		"recipients.all", "recipients.search", "recipients.lower", "recipients.wildcard", "recipients.zero", "recipients.empty", "recipients.page",
		"recipients.check.page-zero", "recipients.check.page-text", "recipients.check.long", "recipients.check.list"} {
		asha.Replay("automations.notifications." + name)
	}
	organizationEffects(t, client, "automations.notifications.effects")
}
