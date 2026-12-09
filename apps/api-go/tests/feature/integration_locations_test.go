package feature_test

import (
	"testing"

	"app/tests"
)

// The location bindings an application reads, and one location event under a version
// of one (spec 041, Part 11k): every applied version of a device's binding, as it was
// stored, and the runtime faked as the PHP application's was.
func Test_integration_locations(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	exec(t, client, recordedSQL(t, "apps.telemetry-setup"))
	exec(t, client, recordedSQL(t, "apps.locations-setup"))

	reader := tests.NewBrowser(t, client.Client)
	reader.Runtime = runtime
	for _, name := range []string{"bindings", "bindings.page", "bindings.past", "bindings.other-device", "bindings.none", "bindings.upper-case",
		"bindings.scope", "bindings.invalid.per-page-zero", "bindings.invalid.per-page-high", "bindings.invalid.page-text", "bindings.invalid.page-zero",
		"bindings.outside", "bindings.unknown", "bindings.not-a-uuid", "bindings.lacks", "bindings.no-token",
		"show", "show.newer", "show.scope", "show.not-found", "show.found-text", "show.runtime-null", "show.runtime-list", "show.runtime-422",
		"show.runtime-500", "show.runtime-refused", "show.no-version", "show.bad-version", "show.failed-version", "show.elsewhere-version",
		"show.other-device-version", "show.outside", "show.outside.no-version", "show.not-an-event", "show.lacks", "show.no-token"} {
		reader.Replay("apps.locations." + name)
	}
}

func Test_integration_locations_NeedsARuntime(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.telemetry-setup"))
	exec(t, client, recordedSQL(t, "apps.locations-setup"))
	tests.NewBrowser(t, client.Client).Replay("apps.locations.show.not-configured")
}
