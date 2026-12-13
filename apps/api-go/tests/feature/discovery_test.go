package feature_test

import (
	"strings"
	"testing"

	"app/tests"
)

// Discovery (spec 041, T065): an organization's Sparkplug connections, gateways and
// the sources they reported, one source, and a source's review, replayed in the order
// the PHP application answered them; what the reviews left is compared at the end.
func Test_discovery_connections_gateways_candidates_candidate_review(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "discovery.setup"))
	open := func(person string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.SignIn(person)

		return browser
	}
	asha, vik, nora, guest := open("admin@example.test"), open("viewer@example.test"), open("nobody@example.test"), tests.NewBrowser(t, client.Client)
	order := recordedOrder(t, "discovery.order")
	if len(order) < 60 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		browser := asha
		switch {
		case strings.HasPrefix(name, "discovery.guest."):
			browser = guest
		case strings.HasPrefix(name, "discovery.viewer."):
			browser = vik
		case strings.HasPrefix(name, "discovery.nobody."):
			browser = nora
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "discovery.effects")
}
