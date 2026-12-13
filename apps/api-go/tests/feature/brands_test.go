package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// A billing account's brand (spec 041, Part 13c), replayed in the order the PHP
// application answered them, each at the time it was answered: what its owners read and
// change, and what platform staff read and change for any account. What the requests
// left is compared at the end.
func Test_v1_billing_accounts_brand(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "brands.setup"))

	clock := func(at time.Time) { client.TravelTo(at) }
	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Clock = clock
		browser.Replay(login + ".csrf-cookie")
		browser.Replay(login)

		return browser
	}
	vik, stef, mona, asha := open("brands.login.viewer"), open("brands.login.staff"), open("brands.login.manager"), open("brands.login")
	// Platform staff pass their second step before administration opens.
	tests.Matches(t, "brands.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "brands.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 50 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		step := strings.TrimPrefix(name, "brands.")
		switch {
		case strings.Contains(step, ".viewer."):
			vik.Replay(name)
		case strings.HasPrefix(step, "platform.staff."):
			stef.Replay(name)
		case strings.HasPrefix(step, "platform.admin."), strings.HasPrefix(step, "owned."):
			asha.Replay(name)
		default:
			mona.Replay(name)
		}
	}
	organizationEffects(t, client, "brands.effects")
}
