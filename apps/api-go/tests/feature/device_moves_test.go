package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// Moving devices to another organization of the billing account (spec 041, Part 13h):
// where a person may move devices, the review of a move (refusals, blockers, codes,
// places, history, the dashboards and automations that come along) and a move's status
// on either side, replayed in the order the PHP application answered them, with the
// recorded changes to permissions and settings made between them.
func Test_v1_device_moves(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "device-moves.setup"))

	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Replay(login + ".csrf-cookie")
		browser.Replay(login)

		return browser
	}
	asha, vik, nora := open("device-moves.login"), open("device-moves.login.viewer"), open("device-moves.login.nobody")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "device-moves.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 40 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		if tests.Recorded(t, name).Request.Method == "SQL" {
			exec(t, client, recordedSQL(t, name))

			continue
		}
		browser := asha
		switch rest := strings.TrimPrefix(name, "device-moves."); {
		case strings.HasPrefix(rest, "viewer."):
			browser = vik
		case strings.HasPrefix(rest, "nobody."):
			browser = nora
		}
		browser.Replay(name)
	}
}
