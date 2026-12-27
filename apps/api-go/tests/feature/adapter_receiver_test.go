package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"app/tests"
)

// A delivery without a body, such as a vendor's ping, is sampled with an empty
// body_base64. The report it is in is for every adapter, so refusing it would lose all.
func Test_internal_adapters_receiver_reports_keep_a_sample_without_a_body(t *testing.T) {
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
	report["report_id"] = "rcv-empty"
	entry := report["reports"].([]any)[1].(map[string]any)
	sample := entry["samples"].([]any)[0].(map[string]any)
	sample["size"], sample["body_base64"] = 0, ""
	res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/adapters/receiver-reports", report, sent.Request.Headers)
	if res.Status != http.StatusNoContent {
		t.Fatalf("the report answers %d %s", res.Status, res.Body)
	}
	if kept := value[int64](t, client, `select count(*) from public.device_adapter_deliveries where report_id like 'rcv-empty:%' and kind = 'sample' and size = 0 and input::text like '%"payload_base64":""%'`); kept != 1 {
		t.Errorf("%d samples without a body were kept", kept)
	}
}
