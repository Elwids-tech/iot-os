package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"app/tests"
)

// What an adapter runtime reports (spec 041): every report the PHP application was
// sent, in the order it was sent them, and then what they left behind.
func Test_internal_adapters_events(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true"})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "adapters.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapters.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 60 {
		t.Fatalf("only %d reports were recorded", len(order))
	}

	runtime := tests.NewBrowser(t, client.Client)
	for _, name := range order {
		runtime.Replay(name)
	}
	organizationEffects(t, client, "adapters.effects")
}

// Where adapters are off there is no such route, whoever asks.
func Test_internal_adapters_events_where_adapters_are_off(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "false"})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "adapters.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	tests.NewBrowser(t, client.Client).Replay("adapters.event.off")
}

// A report longer than the PHP application takes finds no route either.
func Test_internal_adapters_events_too_long(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true"})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "adapters.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	sent := tests.Recorded(t, "adapters.event.health")
	runtime := tests.NewBrowser(t, client.Client)

	for _, padding := range []string{strings.Repeat("a", 1<<20), string(make([]byte, 1<<20))} {
		long := map[string]any{"kind": "health", "padding": padding}
		if res := runtime.Send(http.MethodPost, "/api/internal/adapters/events", long, sent.Request.Headers); res.Status != http.StatusNotFound {
			t.Errorf("a report over the limit answers %d %s", res.Status, res.Body)
		}
	}
}

// A failed message is kept as the adapter sent it: its fields in their order, and
// written as the PHP application writes them, with `/` as it is and other alphabets
// escaped.
func Test_internal_adapters_events_keep_a_failed_message_as_sent(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true"})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "adapters.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	sent := tests.Recorded(t, "adapters.event.failure")
	var report map[string]any
	if err := json.Unmarshal(sent.Request.Body, &report); err != nil {
		t.Fatal(err)
	}
	report["report_id"] = "kept-as-sent"
	report["input"] = map[string]any{"topic": "café/7", "payload_base64": "e30=", "http": map[string]any{"path": "/hooks/a"}}
	res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/adapters/events", report, sent.Request.Headers)
	if res.Status != http.StatusNoContent {
		t.Fatalf("the report answers %d %s", res.Status, res.Body)
	}
	// The test's client writes a map's keys in alphabetical order.
	want := `{"http":{"path":"/hooks/a"},"payload_base64":"e30=","topic":"caf\u00e9/7"}`
	if kept := value[string](t, client, `select input::text from public.device_adapter_deliveries where report_id = 'runtime:kept-as-sent'`); kept != want {
		t.Errorf("the message is kept as %s, not %s", kept, want)
	}
	if size := value[int64](t, client, `select size from public.device_adapter_deliveries where report_id = 'runtime:kept-as-sent'`); size != 2 {
		t.Errorf("the message's size is %d", size)
	}
}
