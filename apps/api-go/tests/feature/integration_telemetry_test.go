package feature_test

import (
	"testing"

	"app/tests"
)

// The latest telemetry an application reads (spec 041, Part 11g): one device's readings
// and up to 100 devices' at once, with the device runtime faked as the PHP application's
// was, replayed against what it answered, in the order it answered.
func Test_integration_telemetry_latest(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	exec(t, client, recordedSQL(t, "apps.telemetry-setup"))

	reader := tests.NewBrowser(t, client.Client)
	reader.Runtime = runtime
	for _, name := range []string{"latest", "latest.last-applied", "latest.nulls", "latest.runtime-null", "latest.runtime-list", "latest.runtime-422",
		"latest.runtime-500", "latest.runtime-refused", "latest.outside", "latest.unknown", "latest.not-a-uuid", "latest.scope", "latest.lacks", "latest.no-token",
		"batch.two", "batch.keyed", "batch.runtime-list", "batch.outside", "batch.unknown", "batch.duplicate", "batch.empty", "batch.missing", "batch.text",
		"batch.not-a-uuid", "batch.too-many", "batch.runtime-504", "batch.scope", "batch.lacks"} {
		reader.Replay("apps.telemetry." + name)
	}
}

func Test_integration_telemetry_latest_NeedsARuntime(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.telemetry-setup"))
	tests.NewBrowser(t, client.Client).Replay("apps.telemetry.latest.not-configured")
}

