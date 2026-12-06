package feature_test

import (
	"net/http"
	"testing"

	"app/tests"
)

// The platform's people (spec 041, T051), replayed against what the PHP application
// answered: Mona reads the directory, and Cara, a super administrator, reads the
// platform team and makes Vik a platform administrator and a super administrator, then
// takes both away.
func Test_v1_admin_platform_people(t *testing.T) {
	client := tests.New(t)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	for _, name := range []string{
		"platform-users.index.guest", "platform-team.index.guest", "platform-team.update.guest",
		"super-administrators.update.guest", "super-administrators.destroy.guest",
	} {
		guest.Replay(name)
	}

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("platform-people.login.admin.csrf-cookie")
	asha.Replay("platform-people.login.admin")
	for _, name := range []string{
		"platform-users.index.admin", "platform-team.index.admin", "platform-team.update.admin", "platform-team.update.admin.invalid",
		"platform-team.update.admin.unknown", "super-administrators.update.admin", "super-administrators.destroy.admin",
	} {
		asha.Replay(name)
	}

	mona := tests.NewBrowser(t, client.Client)
	mona.Replay("platform-people.login.manager.csrf-cookie")
	mona.Replay("platform-people.login.manager")
	tests.Matches(t, "platform-people.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	for _, name := range []string{
		"platform-users.index", "platform-users.index.search", "platform-users.index.search.email", "platform-users.index.search.case",
		"platform-users.index.search.wild", "platform-users.index.search.blank", "platform-users.index.organization", "platform-users.index.organization.search",
		"platform-users.index.organization.unknown", "platform-users.index.organization.not-a-uuid", "platform-users.index.per-page.big",
		"platform-users.index.per-page.zero", "platform-users.index.per-page.text",
		"platform-team.index.manager", "platform-team.update.manager", "super-administrators.update.manager", "super-administrators.destroy.manager",
	} {
		mona.Replay(name)
	}

	cara := tests.NewBrowser(t, client.Client)
	cara.Replay("platform-people.login.chief.csrf-cookie")
	cara.Replay("platform-people.login.chief")
	tests.Matches(t, "platform-people.login.chief.two-step", cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil))
	for _, name := range []string{
		"platform-users.index.chief",
		"platform-team.index", "platform-team.index.search", "platform-team.index.search.email", "platform-team.index.page-2",
		"platform-team.index.per-page.big", "platform-team.index.per-page.zero",
		"platform-team.update.check.empty", "platform-team.update.check.text", "platform-team.update.check.list", "platform-team.update.check.two",
		"platform-team.update.check.null", "platform-team.update.unknown", "platform-team.update.not-a-number",
		"platform-team.update", "platform-team.update.again", "platform-team.update.revoke", "platform-team.update.revoke.again", "platform-team.update.grant.number",
		"super-administrators.update.unknown", "super-administrators.update.not-a-number", "super-administrators.update", "super-administrators.update.again",
		"platform-team.index.after", "super-administrators.destroy.self", "super-administrators.destroy.unknown",
		"super-administrators.destroy", "super-administrators.destroy.again", "platform-team.update.last",
	} {
		cara.Replay(name)
	}
	organizationEffects(t, client, "platform-people.effects")
}
