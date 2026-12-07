package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"app/tests"
)

// The bell (spec 041, T070): a person's alert notifications in one organization, the
// unread count and marking them read, replayed against what the PHP application answered.
func Test_v1_alert_notifications(t *testing.T) {
	client := tests.New(t)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "bell.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("bell.csrf-cookie")
	for _, name := range []string{"index", "summary", "read"} {
		guest.Replay("bell." + name + ".guest")
	}

	nora := tests.NewBrowser(t, client.Client)
	nora.Replay("bell.login.nobody.csrf-cookie")
	nora.Replay("bell.login.nobody")
	nora.Replay("bell.index.nobody")

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("bell.login.admin.csrf-cookie")
	asha.Replay("bell.login.admin")
	for _, name := range []string{"admin", "page", "beyond", "check.zero", "check.text", "check.list", "harbour"} {
		asha.Replay("bell.index." + name)
	}
	asha.Replay("bell.summary.admin")
	for _, name := range []string{"empty", "two", "all", "none", "text", "rows", "numbers", "many", "up-to", "alert", "blank"} {
		asha.Replay("bell.read.check." + name)
	}
	for _, name := range []string{"read.ids", "read.alert", "read.up-to", "index.after"} {
		asha.Replay("bell." + name)
	}

	vik := tests.NewBrowser(t, client.Client)
	vik.Replay("bell.login.viewer.csrf-cookie")
	vik.Replay("bell.login.viewer")
	vik.Replay("bell.summary.viewer")
	vik.Replay("bell.read.viewer")

	cara := tests.NewBrowser(t, client.Client)
	cara.Replay("bell.login.chief.csrf-cookie")
	cara.Replay("bell.login.chief")
	tests.Matches(t, "bell.login.chief.two-step", cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil))
	for _, name := range []string{"index.super", "summary.super", "read.super"} {
		cara.Replay("bell." + name)
	}
	organizationEffects(t, client, "bell.effects")
}
