package feature_test

import (
	"encoding/json"
	"testing"

	"app/tests"
)

// An organization's dashboards beyond the show (spec 041, T072): the list and its
// archive filter, stars, archiving and restoring, deleting, the versions kept, who a
// dashboard is open to and the Share dialog's people and roles, replayed against what
// the PHP application answered, in the order it answered.
func Test_v1_dashboards(t *testing.T) {
	client := tests.New(t)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "dashboards.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("dashboards.csrf-cookie")
	guest.Replay("dashboards.index.guest")
	guest.Replay("dashboards.targets.guest")

	nora := tests.NewBrowser(t, client.Client)
	nora.Replay("dashboards.login.nobody.csrf-cookie")
	nora.Replay("dashboards.login.nobody")
	for _, name := range []string{"index.outsider", "index.no-permission", "targets.no-permission", "star.no-permission"} {
		nora.Replay("dashboards." + name)
	}

	vik := tests.NewBrowser(t, client.Client)
	vik.Replay("dashboards.login.viewer.csrf-cookie")
	vik.Replay("dashboards.login.viewer")
	for _, name := range []string{"index.viewer", "index.viewer.archived", "star.viewer.off", "star.viewer.on", "star.viewer.hidden", "archive.viewer",
		"destroy.viewer", "access.viewer.owned", "access.viewer", "targets.viewer", "revisions.viewer", "revisions.viewer.hidden"} {
		vik.Replay("dashboards." + name)
	}

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("dashboards.login.admin.csrf-cookie")
	asha.Replay("dashboards.login.admin")
	for _, name := range []string{"index.all", "index.only", "index.include", "index.empty", "index.check.unknown", "index.check.list", "index.harbour",
		"star.check.missing", "star.check.text", "star.check.null", "star.on", "star.off", "star.archived", "star.elsewhere", "star.unknown",
		"revisions", "revisions.none", "revision.1", "revision.2", "revision.3", "revision.9", "revision.0",
		"access", "access.open"} {
		asha.Replay("dashboards." + name)
	}
	for _, name := range []string{"nothing", "access", "no-shares", "shares-text", "too-many", "rows"} {
		asha.Replay("dashboards.access.check." + name)
	}
	for _, name := range []string{"access.foreign-role", "access.foreign-user", "access.archived", "access.saved", "access.same", "access.opened", "access.after",
		"targets.all", "targets.search", "targets.email", "targets.role", "targets.none", "targets.empty", "targets.wildcard", "targets.check.long", "targets.check.list",
		"targets.harbour", "archive", "archive.again", "archive.already", "unarchive", "unarchive.again", "archive.elsewhere",
		"destroy", "destroy.again", "destroy.elsewhere", "access.harbour.owned", "access.harbour", "archive.harbour", "destroy.harbour", "unarchive.harbour.owned"} {
		asha.Replay("dashboards." + name)
	}
	organizationEffects(t, client, "dashboards.effects")
}

// A version's number is at most nine digits, as the PHP route has it: a longer one is no
// route at all.
func Test_v1_dashboards_AVersionNumberOfTenDigitsIsNoRoute(t *testing.T) {
	path := "api/v1/organizations/00000000-0000-4000-8000-000000000001/dashboards/00000000-0000-4000-8000-000000000002/revisions/1234567890"
	tests.New(t).Get("/" + path).AssertNotFound().AssertJSON(map[string]any{"message": "The route " + path + " could not be found."})
}
