package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// A partner application acting for the person who connected it (ADR-033, spec 041
// Part 11d), replayed in the order the PHP application was asked: Passport's check of
// the person's token, the connection's, then sending a command, reading one and
// acknowledging an alert as that person within the application's grant, and reading a
// device with what the person could command on it (Part 11e). The tokens
// were signed by the recording with a key pair of its own; this build is given its
// public half. A command's UUID is made while answering, so a later request that names
// one names the UUID this build made in its place.
func Test_partner_application_acting_for_a_person(t *testing.T) {
	var key string
	if err := json.Unmarshal(tests.Recorded(t, "partners.key").Request.Body, &key); err != nil {
		t.Fatal(err)
	}
	// Each build in a test of its own: the first lets go of what it holds before the second sets up.
	t.Run("on", func(t *testing.T) { partnersOn(t, key) })
	t.Run("deployment off", func(t *testing.T) {
		// With the deployment's switch off, nothing acts for a person.
		off, _ := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_PARTNER_CONNECTIONS_ENABLED": "false", "PASSPORT_PUBLIC_KEY": key})
		exec(t, off, recordedSQL(t, "partners.setup"))
		exec(t, off, recordedSQL(t, "partners.tokens"))
		browser := tests.NewBrowser(t, off.Client)
		browser.Replay("partners.deployment-off")
		browser.Replay("partners.read.deployment-off")
	})
}

func partnersOn(t *testing.T, key string) {
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_PARTNER_CONNECTIONS_ENABLED": "true", "PASSPORT_PUBLIC_KEY": key,
		"IOT_BUILDING_WRITES_ENABLED": "true"})
	exec(t, client, recordedSQL(t, "partners.setup"))
	exec(t, client, recordedSQL(t, "partners.tokens"))

	made := map[string]string{}
	open := func() *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Runtime, browser.Rewrite = runtime, made

		return browser
	}
	partner, busy := open(), open()

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "partners.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	for _, name := range order {
		switch {
		case tests.Recorded(t, name).Request.Method == "SQL":
			exec(t, client, recordedSQL(t, name))

			continue
		case name == "partners.deployment-off" || name == "partners.read.deployment-off":
			// Answered by a build with partner applications off, below.
			continue
		}
		browser := partner
		if strings.HasPrefix(name, "partners.busy.") && name != "partners.busy.other" {
			browser = busy
		}
		res := browser.Replay(name)
		var got, recorded struct {
			Data struct {
				UUID string `json:"uuid"`
			} `json:"data"`
		}
		json.Unmarshal([]byte(res.Body), &got)
		json.Unmarshal(tests.Recorded(t, name).Response.Body, &recorded)
		if got.Data.UUID != "" && recorded.Data.UUID != "" && got.Data.UUID != recorded.Data.UUID {
			made[recorded.Data.UUID] = got.Data.UUID
		}
	}
	organizationEffects(t, client, "partners.effects")
}
