package feature_test

import (
	"testing"

	"app/tests"
)

// The live telemetry stream an application reads (spec 041, Part 11n): the runtime's
// frames relayed as they come, one `open` only, and a `closed` frame naming the reason
// and the last position when the runtime's answer ends; a session kept for each
// stream, the open ones counted against the limits.
func Test_integration_telemetry_stream(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	exec(t, client, recordedSQL(t, "apps.telemetry-setup"))
	exec(t, client, recordedSQL(t, "apps.stream-setup"))

	streamer := tests.NewBrowser(t, client.Client)
	streamer.Runtime = runtime
	for _, name := range []string{"invalid", "invalid.comma", "invalid.last-event-id", "not-acceptable", "outside", "nothing", "lacks",
		"whole", "resumed", "after", "reset", "fresh-empty", "runtime-422", "runtime-down"} {
		streamer.Replay("apps.stream." + name)
	}
	exec(t, client, recordedSQL(t, "apps.stream-busy"))
	streamer.Replay("apps.stream.busy")
	organizationEffects(t, client, "apps.stream-effects")
}
