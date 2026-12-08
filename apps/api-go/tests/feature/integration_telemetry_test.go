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


// Stored readings and history an application reads (spec 041, Part 11h): a window of
// one parameter, a page at a time or bucketed, and for a moved device the readings from
// before each move its history was shared across, under the parameter each profile copy
// mapped.
func Test_integration_telemetry_records_and_history(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	exec(t, client, recordedSQL(t, "apps.telemetry-moves-setup"))

	reader := tests.NewBrowser(t, client.Client)
	reader.Runtime = runtime
	for _, name := range []string{"records.moved", "records.moved.full-page", "records.moved.earlier-page", "records.moved.earlier-cursor",
		"records.moved.older-part", "records.moved.past-parts", "records.moved.limit", "records.moved.own-cursor", "records.moved.other-parameter",
		"records.stopped", "records.moved.cursor.consumed the whole limit", "records.moved.cursor.a count that is no number",
		"records.moved.cursor.hops that are no number", "records.moved.cursor.nothing after the prefix", "records.runtime-500", "records.runtime-422",
		"records.outside", "records.invalid.no-parameter", "records.invalid.date-only", "records.invalid.backwards", "records.invalid.long",
		"records.invalid.offset", "records.invalid.limit-zero", "records.invalid.limit-text", "records.invalid.page-size", "records.invalid.cursor-long",
		"history.moved", "history.moved.max-points", "history.moved.too-many", "history.other-parameter", "history.stopped", "history.runtime-504",
		"history.runtime-422", "history.outside", "history.invalid.max-points-low", "history.invalid.max-points-high", "history.invalid.long",
		"history.invalid.no-to"} {
		reader.Replay("apps.telemetry." + name)
	}
}
