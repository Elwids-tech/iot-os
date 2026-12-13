package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// A super administrator acting as someone else (spec 041, Part 13e), replayed in the
// order the PHP application answered it, each request at the time it was answered:
// who may start and whom, what the person's view and audit trail show while she acts
// as them, the person's required second step not asked of her, and leaving, also after
// her access went. What the requests left is compared at the end.
func Test_v1_impersonation(t *testing.T) {
	client := tests.New(t)
	clock := func(at time.Time) { client.TravelTo(at) }
	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Clock = clock
		browser.Replay(login + ".csrf-cookie")
		browser.Replay(login)

		return browser
	}
	vik, mona := open("impersonation.login.viewer"), open("impersonation.login.manager")
	tests.Matches(t, "impersonation.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	cara := open("impersonation.login.chief")
	tests.Matches(t, "impersonation.login.chief.two-step", cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil))

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "impersonation.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 25 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		step := strings.TrimPrefix(name, "impersonation.")
		switch {
		case tests.Recorded(t, name).Request.Method == "SQL":
			exec(t, client, recordedSQL(t, name))
		case strings.HasPrefix(step, "viewer."):
			vik.Replay(name)
		case strings.HasPrefix(step, "manager."):
			mona.Replay(name)
		default:
			cara.Replay(name)
		}
	}
	organizationEffects(t, client, "impersonation.effects")
}
