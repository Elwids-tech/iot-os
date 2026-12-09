package feature_test

import (
	"strings"
	"testing"

	"app/tests"
)

// A device's measurements in the portal (spec 041, Part 12g): history at observed time,
// stored records, a state parameter's durations and a counter's increase, for a moved
// device joined across its moves, replayed in the order the PHP application was asked
// with the runtime answering each way it may.
func Test_v1_organizations_devices_measurements(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	exec(t, client, recordedSQL(t, "apps.telemetry-moves-setup"))
	exec(t, client, recordedSQL(t, "measurements.setup"))

	open := func() *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Runtime = runtime

		return browser
	}
	admin, nobody, guest := open(), open(), open()
	for _, name := range []string{"measurements.login.admin.csrf-cookie", "measurements.login.admin"} {
		admin.Replay(name)
	}
	for _, name := range []string{"measurements.login.nobody.csrf-cookie", "measurements.login.nobody"} {
		nobody.Replay(name)
	}
	guest.Replay("measurements.csrf-cookie")
	order := recordedOrder(t, "measurements.order")
	if len(order) < 40 {
		t.Fatalf("only %d recorded measurement reads to replay", len(order))
	}
	for _, name := range order {
		browser := admin
		switch {
		case strings.HasSuffix(name, ".guest"):
			browser = guest
		case strings.HasSuffix(name, ".no-permission"):
			browser = nobody
		}
		browser.Replay(name)
	}
}
