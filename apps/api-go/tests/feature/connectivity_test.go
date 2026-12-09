package feature_test

import (
	"testing"

	"app/tests"
)

// A device's offline-alert settings and what the runtime's tracker says of it (spec 018;
// spec 041, Part 12f), measured against what the PHP application answered with the
// runtime faked on both sides: every tracker state, answers it cannot use, an
// adapter-fed device, devices it is never asked about, and who may look.

func connectivityBrowser(t *testing.T, who string) *tests.Browser {
	t.Helper()
	client, runtime := tests.NewWithRuntime(t)
	browser := tests.NewBrowser(t, client.Client)
	browser.Runtime = runtime
	browser.Replay("connectivity.login." + who + ".csrf-cookie")
	browser.Replay("connectivity.login." + who)

	return browser
}

func Test_device_connectivity(t *testing.T) {
	browser := connectivityBrowser(t, "admin")
	order := recordedOrder(t, "connectivity.order")
	if len(order) == 0 {
		t.Fatal("no recorded request to replay")
	}
	for _, name := range order {
		browser.Replay(name)
	}
	t.Logf("%d recorded requests replayed", len(order))
}

// With no runtime configured the tracker's state is unknown, and the page still answers.
func Test_device_connectivity_WithoutARuntime(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)
	browser.Replay("connectivity.login.admin.csrf-cookie")
	browser.Replay("connectivity.login.admin")
	browser.Replay("connectivity.not-configured")
}

func Test_device_connectivity_WhoMayLook(t *testing.T) {
	tests.NewBrowser(t, tests.New(t).Client).Replay("connectivity.guest")
	connectivityBrowser(t, "viewer").Replay("connectivity.viewer")
	connectivityBrowser(t, "nobody").Replay("connectivity.nobody")
}
