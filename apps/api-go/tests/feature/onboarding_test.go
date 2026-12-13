package feature_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// Device onboarding (spec 041, Part 13g), replayed in the order the PHP application
// answered it, each request at the time it was answered, with broker-admin the fake
// runtime: setups of each kind, a direct connection's broker access, its kit and zip.
// The devices, gateways and connection a setup makes have UUIDs of their own here; the
// browsers learn them from the answers.
func Test_v1_onboarding(t *testing.T) {
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{
		"IOT_FIRMWARE_PATH":      filepath.Join(tests.Root(), "firmware"),
		"IOT_CONTRACTS_PATH":     filepath.Join(tests.Root(), "contracts"),
		"DEVICE_MQTT_PUBLIC_URL": "ssl://mqtt.example.test:8883",
		"DEVICE_MQTT_CA_FILE":    filepath.Join(tests.Root(), "contracts", "firmware", "fixtures", "settings", "test-ca.crt"),
	})
	exec(t, client, recordedSQL(t, "onboarding.setup"))

	clock := func(at time.Time) { client.TravelTo(at) }
	rewrite := map[string]string{}
	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Clock = clock
		browser.Runtime = runtime
		browser.Learn, browser.Rewrite = true, rewrite
		browser.Replay(login + ".csrf-cookie")
		browser.Replay(login)

		return browser
	}
	asha, vik := open("onboarding.login.admin"), open("onboarding.login.viewer")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "onboarding.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 40 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		browser := asha
		if strings.HasPrefix(strings.TrimPrefix(name, "onboarding."), "viewer.") {
			browser = vik
		}
		res := browser.Replay(name)
		if name == "onboarding.kit" {
			sameArchive(t, name, []byte(res.Body), tests.Recorded(t, name).Response.Body)
		}
	}
	organizationEffects(t, client, "onboarding.effects")
}
