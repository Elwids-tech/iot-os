package feature_test

import (
	"testing"

	"app/tests"
)

// An organization's managers make integration applications, change their grants, issue
// and revoke their tokens and make them partner applications (spec 041, Part 11i),
// replayed against what the PHP application answered, in the order it answered, then
// what it left behind. The partner part is a second manager's, so each person keeps a
// thirty a minute of their own as they did there.
func Test_integration_applications_managed(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_PARTNER_CONNECTIONS_ENABLED": "true"})
	exec(t, client, recordedSQL(t, "apps.manage-setup"))

	manager := tests.NewBrowser(t, client.Client)
	manager.Replay("apps.manage.login.csrf-cookie")
	manager.Replay("apps.manage.login")
	for _, name := range []string{"index", "store.devices", "store.scope", "store.sites", "store.invalid.empty", "store.invalid.fields",
		"store.invalid.both", "store.invalid.neither", "store.invalid.entities-and-sites", "store.invalid.foreign-device",
		"store.invalid.device-twice", "store.invalid.archived", "store.invalid.not-a-site"} {
		manager.Replay("apps.manage." + name)
	}
	exec(t, client, recordedSQL(t, "apps.manage-fill"))
	manager.Replay("apps.manage.store.limit")
	exec(t, client, recordedSQL(t, "apps.manage-empty"))
	for _, name := range []string{"update", "update.stale", "update.revoked", "update.elsewhere", "update.unknown", "update.no-revision",
		"rotate", "rotate.exceeds", "rotate.invalid", "revoke", "revoke.again", "index.after"} {
		manager.Replay("apps.manage." + name)
	}

	viewer := tests.NewBrowser(t, client.Client)
	viewer.Replay("apps.manage.viewer.login.csrf-cookie")
	viewer.Replay("apps.manage.viewer.login")
	viewer.Replay("apps.manage.viewer.index")

	partners := tests.NewBrowser(t, client.Client)
	partners.Replay("apps.manage.partner.login.csrf-cookie")
	partners.Replay("apps.manage.partner.login")
	for _, name := range []string{"partner-client", "partner-client.again", "partner-client.invalid", "partner-client.index",
		"partner-client.remove", "partner-client.remove.stale", "partner-client.remove.none", "partner-client.revoked"} {
		partners.Replay("apps.manage." + name)
	}

	organizationEffects(t, client, "apps.manage-effects")
}

// Where the platform has no partner applications, none is made.
func Test_integration_applications_WithoutPartners(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.manage-setup"))

	manager := tests.NewBrowser(t, client.Client)
	manager.Replay("apps.manage.off.login.csrf-cookie")
	manager.Replay("apps.manage.off.login")
	manager.Replay("apps.manage.partner-client.off")
}
