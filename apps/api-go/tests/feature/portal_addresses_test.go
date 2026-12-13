package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// A billing account's portal addresses (spec 041, Part 13d), replayed in the order the
// PHP application answered them, each at the time it was answered, with addresses on
// under the recorded domain and the DNS check off: what platform staff list, suspend,
// restore and change, and what the account's owners claim, check and give up. What the
// requests left is compared at the end.
func Test_v1_portal_addresses(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{
		"PORTAL_ADDRESSES": "on", "PORTAL_ADDRESSES_DOMAIN": "portal.example.test", "PORTAL_ADDRESSES_DNS_CHECK": "off",
	})
	exec(t, client, recordedSQL(t, "addresses.setup"))

	clock := func(at time.Time) { client.TravelTo(at) }
	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Clock = clock
		browser.Replay(login + ".csrf-cookie")
		browser.Replay(login)

		return browser
	}
	vik, stef, mona := open("addresses.login.viewer"), open("addresses.login.staff"), open("addresses.login.manager")
	// Platform staff pass their second step before administration opens.
	tests.Matches(t, "addresses.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	asha := open("addresses.login")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "addresses.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 60 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		step := strings.TrimPrefix(name, "addresses.")
		switch {
		case strings.Contains(step, ".viewer."):
			vik.Replay(name)
		case strings.HasPrefix(step, "platform.staff."):
			stef.Replay(name)
		case strings.HasPrefix(step, "owned."):
			asha.Replay(name)
		default:
			mona.Replay(name)
		}
	}
	organizationEffects(t, client, "addresses.effects")
}
