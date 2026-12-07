package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"app/tests"
)

// A person's notification settings (spec 041, T070): the email grid, the events list
// and push settings, replayed against what the PHP application answered.
func Test_v1_notifications(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"WEBPUSH_VAPID_PUBLIC_KEY": "BRecordedPublicKey", "WEBPUSH_VAPID_PRIVATE_KEY": "recorded-private-key"})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "notifications.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	for _, name := range []string{"preferences", "preferences.update", "events", "push", "push.update", "push.organization"} {
		guest.Replay("notifications." + name + ".guest")
	}

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("notifications.login.admin.csrf-cookie")
	asha.Replay("notifications.login.admin")
	asha.Replay("notifications.preferences.admin")
	for _, name := range []string{"empty", "text", "missing", "extra", "level"} {
		asha.Replay("notifications.preferences.check." + name)
	}
	for _, name := range []string{"stale", "service", "reordered", "save", "save.text", "save.again", "after"} {
		asha.Replay("notifications.preferences." + name)
	}
	for _, name := range []string{"all", "page", "far", "source", "severity", "active", "cleared", "resolved", "organization", "other",
		"search", "search.case", "combined", "invalid", "long", "list"} {
		asha.Replay("notifications.events.admin." + name)
	}
	asha.Replay("notifications.push.admin")
	for _, name := range []string{"empty", "text", "missing", "extra"} {
		asha.Replay("notifications.push.check." + name)
	}
	for _, name := range []string{"stale", "save", "organization.off", "organization.off.again", "organization.invalid", "organization.not-hers",
		"organization.unknown", "organization.on", "admin.after"} {
		asha.Replay("notifications.push." + name)
	}

	vik := tests.NewBrowser(t, client.Client)
	vik.Replay("notifications.login.viewer.csrf-cookie")
	vik.Replay("notifications.login.viewer")
	for _, name := range []string{"events.viewer", "push.viewer", "push.organization.viewer"} {
		vik.Replay("notifications." + name)
	}

	nora := tests.NewBrowser(t, client.Client)
	nora.Replay("notifications.login.nobody.csrf-cookie")
	nora.Replay("notifications.login.nobody")
	nora.Replay("notifications.events.nobody")
	nora.Replay("notifications.push.nobody")

	sam := tests.NewBrowser(t, client.Client)
	sam.Replay("notifications.login.super.csrf-cookie")
	sam.Replay("notifications.login.super")
	sam.Replay("notifications.preferences.owed")

	cara := tests.NewBrowser(t, client.Client)
	cara.Replay("notifications.login.chief.csrf-cookie")
	cara.Replay("notifications.login.chief")
	tests.Matches(t, "notifications.login.chief.two-step", cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil))
	for _, name := range []string{"preferences.super", "preferences.super.save", "events.super.all", "events.super.organization", "events.super.page",
		"events.super.unknown", "push.super", "push.organization.super"} {
		cara.Replay("notifications." + name)
	}
	organizationEffects(t, client, "notifications.effects")
}
