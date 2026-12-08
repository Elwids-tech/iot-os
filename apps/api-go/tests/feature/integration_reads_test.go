package feature_test

import (
	"encoding/json"
	"strconv"
	"testing"

	"app/tests"
)

// What an integration application reads with its token (spec 041, T032): the token
// guard, the sixty a minute for each application, and the devices, alerts, sites and
// entities its grant covers by device list and by entity scope, one device with its
// place, and the event feed, replayed against what the PHP application answered, in the
// order it answered.
func Test_integration_reads(t *testing.T) {
	client := tests.New(t)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "apps.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	reader := tests.NewBrowser(t, client.Client)
	for _, name := range []string{"no-token", "not-bearer", "long", "wrong", "unknown", "bare", "bare-unknown", "expired", "no-expiry", "revoked", "person",
		"elsewhere", "harbour", "no-organization", "no-organization.no-token", "malformed", "lower-case", "two",
		"application-lacks", "token-lacks", "application-lacks.entities",
		"devices", "devices.per_page-2", "devices.per_page-2.page-2", "devices.page-9", "devices.per_page-0", "devices.per_page-101", "devices.page-abc",
		"devices.page-100001", "devices.per_page-2.5", "devices.scope", "devices.nothing", "devices.harbour",
		"alerts", "alerts.condition-active", "alerts.condition-cleared", "alerts.condition-open", "alerts.condition-active.per_page-1.page-2", "alerts.per_page-x",
		"alerts.scope", "alerts.harbour",
		"alert.1", "alert.2", "alert.3", "alert.4", "alert.5", "alert.6", "alert.7", "alert.8", "alert.f", "alert.scope.1", "alert.scope.3", "alert.not-a-uuid",
		"sites", "sites.scope", "entities", "entities.scope", "entities.nothing", "entities.after", "entities.bad-cursor", "entities.long-cursor", "entities.wrong-cursor"} {
		reader.Replay("apps." + name)
	}
	// One device, with its profile, site, parameters and place (Part 11e).
	exec(t, client, recordedSQL(t, "apps.device-setup"))
	for _, name := range []string{"device", "device.token-lacks", "device.scope", "device.devices-only", "device.pump", "device.last-applied",
		"device.outside", "device.scope-outside", "device.unknown", "device.not-a-uuid", "device.no-token", "device.harbour", "device.person-token"} {
		reader.Replay("apps." + name)
	}

	// The event feed (Part 11f).
	exec(t, client, recordedSQL(t, "apps.events-setup"))
	for _, name := range []string{"events.checkpoint", "events.checkpoint.scope", "events", "events.limit-2", "events.limit-2.after-2", "events.limit-1.after-6",
		"events.after-head", "events.cursor-empty", "events.scope", "events.limit-0", "events.limit-101", "events.limit-x", "events.limit-2.5", "events.cursor-long",
		"events.cursor-list", "events.cursor-nope", "events.cursor-version-2", "events.cursor-after-text", "events.cursor-after-float", "events.cursor-negative",
		"events.cursor-json-list", "events.cursor-not-json", "events.cursor-serialized", "events.cursor-other", "events.cursor-organization-text",
		"events.cursor-revision", "events.cursor-revision-text", "events.beyond-head", "events.without-alerts", "events.lacks", "events.no-token"} {
		reader.Replay("apps." + name)
	}

	busy := tests.NewBrowser(t, client.Client)
	for i := 1; i <= 61; i++ {
		busy.Replay("apps.busy." + strconv.Itoa(i))
	}
	other := tests.NewBrowser(t, client.Client)
	other.Replay("apps.busy.elsewhere")
	other.Replay("apps.busy.other")
	organizationEffects(t, client, "apps.effects")
}
