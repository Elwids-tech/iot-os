package feature_test

import (
	"encoding/json"
	"testing"

	"go.laravel.com/queuetest"

	"app/domain/devices"
	"app/tests"
)

// An organization's alerts (spec 041, T068): the inbox with each filter and by source,
// one alert with its trigger, acknowledging, assigning, comments and an alert's
// notifications, replayed against what the PHP application answered.
func Test_v1_alerts(t *testing.T) {
	client := tests.New(t)
	// The queue holds what a request queues, as PHP's waits for its worker.
	jobs := queuetest.New(client)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "alerts.api.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("alerts.csrf-cookie")
	guest.Replay("alerts.index.guest")

	nora := tests.NewBrowser(t, client.Client)
	nora.Replay("alerts.login.nobody.csrf-cookie")
	nora.Replay("alerts.login.nobody")
	nora.Replay("alerts.index.nobody")

	vik := tests.NewBrowser(t, client.Client)
	vik.Replay("alerts.login.viewer.csrf-cookie")
	vik.Replay("alerts.login.viewer")
	for _, name := range []string{"index.viewer", "show.viewer", "comments.viewer", "acknowledge.viewer", "deliveries.viewer"} {
		vik.Replay("alerts." + name)
	}

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("alerts.login.admin.csrf-cookie")
	asha.Replay("alerts.login.admin")
	for _, name := range []string{"all", "page", "far", "active", "cleared", "unacknowledged", "device", "device.listed", "device.bound", "entity",
		"entity.unknown", "workflow", "assignee", "kinds", "muted", "unmuted", "sources", "sources.page", "sources.connectivity"} {
		asha.Replay("alerts.index." + name)
	}
	for _, name := range []string{"condition", "acknowledged", "kind", "kinds", "per-page", "page", "device", "assignee", "group"} {
		asha.Replay("alerts.index.check." + name)
	}
	asha.Replay("alerts.index.harbour")
	for _, name := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "10", "elsewhere", "unknown", "not-a-uuid"} {
		asha.Replay("alerts.show." + name)
	}
	for _, name := range []string{"comments.admin", "comments.far", "comments.check", "comment.check.empty", "comment.check.text", "comment.check.long",
		"comment.new", "comment.again", "comment.changed", "comment.theirs", "deliveries.admin", "deliveries.none",
		"retry.check.empty", "retry.check.negative", "retry.check.text", "retry.failed", "retry.again", "retry.stale", "retry.sent", "retry.unknown", "retry.not-a-uuid",
		"assign.check.missing", "assign.check.text", "assign.check.stranger", "assign.viewer", "assign.nobody", "assign.again",
		"acknowledge.one", "acknowledge.again", "acknowledge.offline", "acknowledge.elsewhere"} {
		asha.Replay("alerts." + name)
	}
	for _, name := range []string{"empty", "both", "no-device", "rows", "none", "text"} {
		asha.Replay("alerts.acknowledge-many.check." + name)
	}
	for _, name := range []string{"acknowledge-many.elsewhere", "acknowledge-many.listed", "acknowledge-many.source", "acknowledge-many.listed-source", "index.after"} {
		asha.Replay("alerts." + name)
	}
	organizationEffects(t, client, "alerts.api.effects")

	// The retried email waits on the queue at its next generation; nothing else was queued.
	queued := jobs.Pushed[devices.DeliverAlertEmail]()
	if len(queued) != 1 || queued[0].Job != (devices.DeliverAlertEmail{Delivery: "00000000-0000-4000-8000-0000000a0b01", Generation: 1}) {
		t.Errorf("the retried email was queued as %+v", queued)
	}
	if pushes := jobs.Pushed[devices.DeliverAlertPush](); len(pushes) != 0 {
		t.Errorf("a push was queued: %+v", pushes)
	}
}
