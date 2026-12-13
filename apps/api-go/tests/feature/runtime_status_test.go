package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// The shared runtime's health as a portal reads it (spec 041, T065): every answer the
// runtime may give, kept for ten seconds, read by any member. Each case is an
// application of its own, as the recorder forgot the kept answer before each; the two
// asked within ten seconds share one.
func Test_devices_runtimeStatus(t *testing.T) {
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "runtime-status.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	people := map[string]string{"admin": "admin@example.test", "viewer": "viewer@example.test", "nobody": "nobody@example.test"}
	groups, byGroup := []string{}, map[string][]string{}
	for _, name := range order {
		group := strings.TrimPrefix(name, "runtime-status.")
		if strings.HasPrefix(group, "kept.") {
			group = "kept"
		}
		if byGroup[group] == nil {
			groups = append(groups, group)
		}
		byGroup[group] = append(byGroup[group], name)
	}
	if len(groups) < 15 {
		t.Fatalf("only %d cases were recorded", len(groups))
	}
	for _, group := range groups {
		t.Run(group, func(t *testing.T) {
			var client *laraveltest.Client
			var runtime *tests.Runtime
			if group == "not-configured" {
				client = tests.New(t)
			} else {
				client, runtime = tests.NewWithRuntime(t)
			}
			for _, name := range byGroup[group] {
				person := people["admin"]
				switch {
				case name == "runtime-status.kept.again":
					person = people["viewer"]
				case strings.HasPrefix(name, "runtime-status.nobody."):
					person = people["nobody"]
				case name == "runtime-status.guest":
					person = ""
				}
				browser := tests.NewBrowser(t, client.Client)
				if person != "" {
					browser.SignIn(person)
				}
				browser.Runtime = runtime
				browser.Replay(name)
			}
		})
	}
}
