package feature_test

import (
	"encoding/json"
	"testing"

	"app/tests"
)

// Saving dashboards (spec 041, T072): a new dashboard and the checks its document
// passes, saving over one at the version it was read at, copying one with its shares
// and restoring a kept version, replayed against what the PHP application answered, in
// the order it answered.
func Test_v1_dashboards_saving(t *testing.T) {
	client := tests.New(t)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "boards.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("boards.csrf-cookie")
	guest.Replay("boards.store.guest")

	vik := tests.NewBrowser(t, client.Client)
	vik.Replay("boards.login.viewer.csrf-cookie")
	vik.Replay("boards.login.viewer")
	for _, name := range []string{"store.viewer", "update.viewer", "update.shared", "duplicate.viewer", "restore.viewer"} {
		vik.Replay("boards." + name)
	}

	// The UUID this build made in place of PHP's, for the path that names it.
	made := map[string]string{}
	asha := tests.NewBrowser(t, client.Client)
	asha.Rewrite = made
	asha.Replay("boards.login.admin.csrf-cookie")
	asha.Replay("boards.login.admin")
	for _, check := range []string{"empty", "types", "defaults", "range-order", "range-long", "range-relative", "range-preset", "range-mode",
		"widget-shape", "widget-needs", "widget-config", "sources", "layouts", "layouts-list", "tags", "tags-blank", "settings", "text-sources",
		"health-foreign", "health-twice", "health-sources", "gauge-range", "gauge-many", "gauge-boolean",
		"location-sources", "location-none", "location-twice", "location-foreign", "location-fence", "location-workflow",
		"alerts-none", "alerts-foreign", "alerts-sources", "parameter-none", "parameter-workflow", "columns",
		"source-twice", "source-unknown", "source-foreign", "source-case",
		"controls-unapplied", "controls-derived", "controls-unmapped", "controls-reading",
		"consumption-reading", "consumption-many", "consumption-bucket", "consumption-units",
		"state-number", "colour-plain", "thresholds-text", "timeseries-boolean", "state-colours", "state-text", "state-twice",
		"thresholds-twice", "thresholds-infinite", "layout-missing", "layout-outside", "layout-extra", "layout-twice"} {
		asha.Replay("boards.store.check." + check)
	}
	res := asha.Replay("boards.store")
	var ours, theirs struct{ Data struct{ UUID string } }
	if err := json.Unmarshal([]byte(res.Body), &ours); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(tests.Recorded(t, "boards.store").Response.Body, &theirs); err != nil {
		t.Fatal(err)
	}
	made[theirs.Data.UUID] = ours.Data.UUID

	for _, name := range []string{"store.harbour", "update.check.revision", "update.check.revision-text", "update.check.invalid",
		"update.stale", "update.archived", "update.elsewhere", "update.missing", "update", "update.same", "update.prune", "update.made",
		"duplicate.check", "duplicate.check.long", "duplicate.check.blank", "duplicate.check.list",
		"duplicate", "duplicate.archived", "duplicate.saved", "duplicate.elsewhere",
		"restore.check", "restore.check.zero", "restore.stale", "restore.missing", "restore.invalid", "restore.archived",
		"restore", "restore.latest", "revisions"} {
		asha.Replay("boards." + name)
	}
	organizationEffects(t, client, "boards.effects")
}
