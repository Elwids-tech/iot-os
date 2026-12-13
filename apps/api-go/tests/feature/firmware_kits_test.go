package feature_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// Firmware kits and connection settings (spec 041, Part 13f-2), replayed in the order
// the PHP application answered them, each at the time it was answered, with
// broker-admin the fake runtime: a direct device's settings and kit, a gateway's, and
// the refusals. Each download's zip holds PHP's files; the gateways' saved selections
// and the audit events are compared at the end.
func Test_v1_firmware_kits(t *testing.T) {
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{
		"IOT_FIRMWARE_PATH":      filepath.Join(tests.Root(), "firmware"),
		"IOT_CONTRACTS_PATH":     filepath.Join(tests.Root(), "contracts"),
		"DEVICE_MQTT_PUBLIC_URL": "ssl://mqtt.example.test:8883",
		"DEVICE_MQTT_CA_FILE":    filepath.Join(tests.Root(), "contracts", "firmware", "fixtures", "settings", "test-ca.crt"),
	})
	exec(t, client, recordedSQL(t, "firmware-kits.setup"))

	clock := func(at time.Time) { client.TravelTo(at) }
	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Clock = clock
		browser.Runtime = runtime
		browser.Replay(login + ".csrf-cookie")
		browser.Replay(login)

		return browser
	}
	asha, vik := open("firmware-kits.login.admin"), open("firmware-kits.login.viewer")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "firmware-kits.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 30 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		browser := asha
		if strings.HasPrefix(strings.TrimPrefix(name, "firmware-kits."), "viewer.") {
			browser = vik
		}
		res := browser.Replay(name)
		if tests.Recorded(t, name).Response.Status == 200 {
			sameArchive(t, name, []byte(res.Body), tests.Recorded(t, name).Response.Body)
		}
	}
	organizationEffects(t, client, "firmware-kits.effects")
}
