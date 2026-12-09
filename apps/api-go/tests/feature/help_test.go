package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// replayHelp replays the Help library's recorded requests in order (tooling/api-go/record/help.php):
// those under `help.adapters.` in a deployment with data sources switched on, the rest
// with them off.
func replayHelp(t *testing.T) {
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "help.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 100 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, group := range []string{"off", "on"} {
		t.Run(group, func(t *testing.T) {
			env := map[string]string{"IOT_ADAPTERS_ENABLED": "false"}
			if group == "on" {
				env["IOT_ADAPTERS_ENABLED"] = "true"
			}
			client := tests.NewWithEnv(t, env)
			browsers := map[string]*tests.Browser{}
			for _, name := range order {
				if strings.HasPrefix(name, "help.adapters.") != (group == "on") {
					continue
				}
				// help.login.admin, help.admin.page.devices, help.adapters.admin.index: the
				// person is the part before the request's own name.
				person := strings.TrimPrefix(strings.TrimPrefix(name, "help.adapters."), "help.")
				person = strings.TrimPrefix(person, "login.")
				person, _, _ = strings.Cut(person, ".")
				browser := browsers[person]
				if browser == nil {
					browser = tests.NewBrowser(t, client.Client)
					browsers[person] = browser
				}
				browser.Replay(name)
			}
		})
	}
}

func Test_v1_organizations_help(t *testing.T) { replayHelp(t) }
