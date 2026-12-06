package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"app/tests"
)

// Deleting an organization, for the platform (spec 041, T051), replayed against what
// the PHP application answered.
func Test_v1_admin_organization_deletion(t *testing.T) {
	client := tests.New(t)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "platform-deletion.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("platform-deletion.show.guest")
	guest.Replay("platform-deletion.destroy.guest")

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("platform-deletion.login.admin.csrf-cookie")
	asha.Replay("platform-deletion.login.admin")
	asha.Replay("platform-deletion.show.admin")
	asha.Replay("platform-deletion.destroy.admin")

	mona := tests.NewBrowser(t, client.Client)
	mona.Replay("platform-deletion.login.manager.csrf-cookie")
	mona.Replay("platform-deletion.login.manager")
	tests.Matches(t, "platform-deletion.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	for _, name := range []string{"unknown", "not-a-uuid", "acme", "harbour", "beacon", "doomed"} {
		mona.Replay("platform-deletion.show." + name)
	}
	mona.Replay("platform-deletion.destroy.unknown")
	for _, check := range []string{"empty", "null", "blank", "number", "list", "other", "case"} {
		mona.Replay("platform-deletion.destroy.check." + check)
	}
	for _, name := range []string{"blocked", "", "again"} {
		if name != "" {
			name = "." + name
		}
		mona.Replay("platform-deletion.destroy" + name)
	}
	organizationEffects(t, client, "platform-deletion.effects")
}
