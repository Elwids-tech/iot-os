package feature_test

import (
	"net/http"
	"strings"
	"testing"

	"app/tests"
)

// An organization's agent access settings and its connections, and a person's own
// (spec 041, Part 12c): every connection state the page shows, the switches and the
// disconnections, replayed in the order the PHP application was asked, then what they
// left behind held against what PHP left.

func Test_agent_access_and_connections(t *testing.T) {
	client := oauthBuild(t, oauthKeys(t), "true", "true", "*")
	exec(t, client, recordedSQL(t, "access.setup"))
	asha, vik, guest := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	for _, person := range []struct {
		browser *tests.Browser
		email   string
	}{{asha, "admin@example.test"}, {vik, "viewer@example.test"}} {
		if res := person.browser.SignIn(person.email); res.Status != http.StatusOK {
			t.Fatalf("%s is not signed in: %d %s", person.email, res.Status, res.Body)
		}
	}
	order := recordedOrder(t, "access.order")
	if len(order) == 0 {
		t.Fatal("no recorded request to replay")
	}
	for _, name := range order {
		browser := asha
		switch {
		case strings.HasPrefix(name, "access.guest."):
			browser = guest
		case strings.HasPrefix(name, "access.vik."):
			browser = vik
		}
		browser.Replay(name)
	}
	t.Logf("%d recorded requests replayed", len(order))
	organizationEffects(t, client, "access.effects")
}

// afterReplay is where the replay leaves the connections: these were recorded after it.
const afterReplay = `update public.agent_connections set revoked_at = now(), revoked_reason = case uuid when '00000000-0000-4000-8000-0000000ac3a1' then 'administrator' else 'person' end
	where uuid in ('00000000-0000-4000-8000-0000000ac3a1', '00000000-0000-4000-8000-0000000ac3a4')`

// Each switch alone, and neither: what the page and the person's list show, and the
// switch an administrator may not turn on.
func Test_agent_access_partners_only(t *testing.T) {
	client := oauthBuild(t, oauthKeys(t), "false", "true", "*")
	exec(t, client, recordedSQL(t, "access.setup"))
	exec(t, client, afterReplay)
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	for _, name := range []string{"access.partners-only.show", "access.partners-only.update", "access.partners-only.update.partners", "access.partners-only.mine"} {
		asha.Replay(name)
	}
}

func Test_agent_access_agents_only(t *testing.T) {
	client := oauthBuild(t, oauthKeys(t), "true", "false", "*")
	exec(t, client, recordedSQL(t, "access.setup"))
	exec(t, client, afterReplay)
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	for _, name := range []string{"access.agents-only.update", "access.agents-only.index"} {
		asha.Replay(name)
	}
}

func Test_agent_access_switched_off(t *testing.T) {
	client := oauthBuild(t, oauthKeys(t), "false", "false", "*")
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	for _, name := range []string{"access.off.show", "access.off.mine"} {
		asha.Replay(name)
	}
}
