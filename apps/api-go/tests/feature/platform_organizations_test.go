package feature_test

import (
	"net/http"
	"testing"

	"app/tests"
)

// The platform's organizations (spec 041, T051), replayed against what the PHP
// application answered: Mona reads every organization, renames Beacon and back, and
// narrows Zenith Depot's permission ceiling, then opens it again.
func Test_v1_admin_organizations(t *testing.T) {
	client := tests.New(t)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	for _, name := range []string{
		"platform-organizations.index.guest", "platform-organizations.update.guest", "platform-organizations.roles.guest",
		"platform-organizations.permissions.guest", "platform-organizations.permissions.update.guest",
	} {
		guest.Replay(name)
	}

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("platform-organizations.login.admin.csrf-cookie")
	asha.Replay("platform-organizations.login.admin")
	for _, name := range []string{
		"platform-organizations.index.admin", "platform-organizations.update.admin", "platform-organizations.update.admin.invalid",
		"platform-organizations.roles.admin", "platform-organizations.permissions.admin", "platform-organizations.permissions.update.admin",
	} {
		asha.Replay(name)
	}

	mona := tests.NewBrowser(t, client.Client)
	mona.Replay("platform-organizations.login.manager.csrf-cookie")
	mona.Replay("platform-organizations.login.manager")
	tests.Matches(t, "platform-organizations.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	for _, name := range []string{
		"platform-organizations.index", "platform-organizations.index.search", "platform-organizations.index.search.slug",
		"platform-organizations.index.search.case", "platform-organizations.index.search.blank", "platform-organizations.index.page-2",
		"platform-organizations.index.per-page.big", "platform-organizations.index.per-page.zero", "platform-organizations.index.per-page.text",
		"platform-organizations.update.check.empty", "platform-organizations.update.check.types", "platform-organizations.update.check.long",
		"platform-organizations.update.check.slug", "platform-organizations.update.check.taken", "platform-organizations.update.check.blank",
		"platform-organizations.update.unknown", "platform-organizations.update.not-a-uuid",
		"platform-organizations.update", "platform-organizations.update.same", "platform-organizations.update.unicode", "platform-organizations.update.back",
		"platform-organizations.roles", "platform-organizations.roles.acme", "platform-organizations.roles.unknown",
		"platform-organizations.permissions", "platform-organizations.permissions.unknown",
		"platform-organizations.permissions.update.check.empty", "platform-organizations.permissions.update.check.text",
		"platform-organizations.permissions.update.check.missing", "platform-organizations.permissions.update.check.one",
		"platform-organizations.permissions.update.check.list", "platform-organizations.permissions.update.check.items",
		"platform-organizations.permissions.update.check.null", "platform-organizations.permissions.update.check.unknown",
		"platform-organizations.permissions.update.check.platform",
		"platform-organizations.permissions.update", "platform-organizations.permissions.update.same",
		"platform-organizations.permissions.update.roles", "platform-organizations.permissions.update.open",
	} {
		mona.Replay(name)
	}
	organizationEffects(t, client, "platform-organizations.effects")

	cara := tests.NewBrowser(t, client.Client)
	cara.Replay("platform-organizations.login.chief.csrf-cookie")
	cara.Replay("platform-organizations.login.chief")
	tests.Matches(t, "platform-organizations.login.chief.two-step", cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil))
	cara.Replay("platform-organizations.index.chief")
}
