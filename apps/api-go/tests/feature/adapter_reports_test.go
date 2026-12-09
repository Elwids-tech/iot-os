package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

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

	// A connection's status reports are counted by the minute they arrive in, and the
	// recording sent them all within one. Near a minute's end, wait for the next.
	if now := time.Now(); now.Second() > 40 {
		time.Sleep(now.Truncate(time.Minute).Add(time.Minute + time.Second).Sub(now))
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

// receiverToken is the token tooling/api-go/record-examples.php gives the webhook
// receiver.
const receiverToken = "recorded-receiver-token-0123456789"

// What the webhook receiver reports (spec 041): every report the PHP application was
// sent, in the order it was sent them, and then what they left behind. The receiver
// sends a report again when it is not sure it arrived, so the last one is sent twice
// more and changes nothing.
func Test_internal_adapters_receiver_reports(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true", "IOT_WEBHOOK_RECEIVER_TOKEN": receiverToken})
	for _, name := range []string{"adapters.setup", "receiver.setup"} {
		var setup string
		if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &setup); err != nil {
			t.Fatal(err)
		}
		exec(t, client, setup)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "receiver.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 20 {
		t.Fatalf("only %d reports were recorded", len(order))
	}

	receiver := tests.NewBrowser(t, client.Client)
	for _, name := range order {
		receiver.Replay(name)
	}
	organizationEffects(t, client, "receiver.effects")
	receiver.Replay(order[len(order)-1])
	receiver.Replay(order[len(order)-1])
	organizationEffects(t, client, "receiver.effects")
}

// Where adapters are off, or the receiver has no token or a short one, there is no
// such route.
func Test_internal_adapters_receiver_reports_without_a_receiver(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"receiver.report.off":         {"IOT_ADAPTERS_ENABLED": "false", "IOT_WEBHOOK_RECEIVER_TOKEN": receiverToken},
		"receiver.report.no-token":    {"IOT_ADAPTERS_ENABLED": "true", "IOT_WEBHOOK_RECEIVER_TOKEN": ""},
		"receiver.report.short-token": {"IOT_ADAPTERS_ENABLED": "true", "IOT_WEBHOOK_RECEIVER_TOKEN": "recorded-receiver-token-short"},
	} {
		tests.NewBrowser(t, tests.NewWithEnv(t, env).Client).Replay(name)
	}
}

// A secret named by something that is no secret's name, or used at a time that cannot
// be read, is passed over and the rest of the report is kept. The PHP application
// fails there, after it has kept a part.
func Test_internal_adapters_receiver_reports_pass_over_what_names_no_secret(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true", "IOT_WEBHOOK_RECEIVER_TOKEN": receiverToken})
	for _, name := range []string{"adapters.setup", "receiver.setup"} {
		var setup string
		if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &setup); err != nil {
			t.Fatal(err)
		}
		exec(t, client, setup)
	}
	sent := tests.Recorded(t, "receiver.report.full")
	var report map[string]any
	if err := json.Unmarshal(sent.Request.Body, &report); err != nil {
		t.Fatal(err)
	}
	report["report_id"] = "rcv-secrets"
	entry := report["reports"].([]any)[1].(map[string]any)
	entry["secrets_used"] = map[string]any{"first": "2026-01-10T09:00:00Z", "00000000-0000-4000-8000-0000000b00a1": "soon"}
	res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/adapters/receiver-reports", report, sent.Request.Headers)
	if res.Status != http.StatusNoContent {
		t.Fatalf("the report answers %d %s", res.Status, res.Body)
	}
	if kept := value[int64](t, client, `select count(*) from public.device_adapter_deliveries where report_id like 'rcv-secrets:%'`); kept != 5 {
		t.Errorf("%d deliveries were kept", kept)
	}
	if used := value[int64](t, client, `select count(*) from public.device_adapter_webhook_secrets where uuid = '00000000-0000-4000-8000-0000000b00a1' and last_used_at is not null`); used != 0 {
		t.Errorf("a secret was marked used at a time that cannot be read")
	}
}
