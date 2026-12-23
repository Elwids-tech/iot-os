package feature_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"app/tests"
)

// Whose readings a moved device reads (spec 031 US6, ADR-041). The fixture is the
// measurements' (apps.telemetry-moves-setup): Relay 30 of Harbour Shop came from Relay
// 29 of Acme, whose readings the mover shared, and that one from Relay 28 of Harbour
// Shop itself. The runtime is asked per organization, so what it is asked is what a
// reader reaches.
func Test_device_measurements_reach_the_source_only_while_it_shares(t *testing.T) {
	const relay28, relay29, relay30 = "00000000-0000-4000-8000-0000000ab6d8", "00000000-0000-4000-8000-0000000ab6d9", "00000000-0000-4000-8000-0000000ab6da"
	var asked []string
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("organization_uuid")+" "+r.URL.Query().Get("device_uuid"))
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/records") {
			w.Write([]byte(`{"data":[],"meta":{"from":"2026-01-01T00:00:00.000000Z","to":"2026-01-20T00:00:00.000000Z","limit":500,"page_size":50,"returned":0,"consumed":0,"next_cursor":null,"has_more":false,"limit_reached":false}}`))

			return
		}
		w.Write([]byte(`{"from":"2026-01-01T00:00:00.000000Z","to":"2026-01-20T00:00:00.000000Z","bucket_seconds":3600,"data":[]}`))
	}))
	t.Cleanup(runtime.Close)
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_URL": runtime.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, recordedSQL(t, "apps.telemetry-moves-setup"))
	exec(t, client, recordedSQL(t, "measurements.setup"))
	acme := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	harbour := value[string](t, client, `select uuid::text from public.organizations where slug = 'harbour-shop'`)
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")

	own, before, first := harbour+" "+relay30, acme+" "+relay29, harbour+" "+relay28
	reads := func(situation string, want ...string) {
		t.Helper()
		for _, read := range []string{"history", "records"} {
			asked = nil
			res := asha.Send(http.MethodGet, "/api/v1/organizations/"+harbour+"/devices/"+relay30+"/measurements/"+read+
				"?parameter_uuid=00000000-0000-4000-8000-0000000ab6f0&from=2026-01-01T00%3A00%3A00Z&to=2026-01-20T00%3A00%3A00Z", nil, nil)
			if res.Status != http.StatusOK {
				t.Fatalf("%s, the %s answered %d %s", situation, read, res.Status, res.Body)
			}
			slices.Sort(asked)
			slices.Sort(want)
			if !slices.Equal(asked, want) {
				t.Errorf("%s, the %s read %q, not %q", situation, read, asked, want)
			}
		}
	}
	reads("while shared", own, before, first)
	exec(t, client, `update public.device_links set history_stopped_at = now() where history_included`)
	reads("once stopped", own, first)
	exec(t, client, `update public.device_links set history_stopped_at = null, history_included = false where history_included`)
	reads("never shared", own, first)
	// Outside the account nothing of Acme's is read, before the link records it too.
	exec(t, client, `update public.device_links set history_included = true`)
	reads("shared again", own, before, first)
	exec(t, client, `update public.organizations set billing_account_id = 2 where slug = 'harbour-shop'`)
	reads("outside the account", own, first)

	// A page of the source's records asked for after it stopped sharing ends the pages.
	asked = nil
	res := asha.Send(http.MethodGet, "/api/v1/organizations/"+harbour+"/devices/"+relay30+
		"/measurements/records?parameter_uuid=00000000-0000-4000-8000-0000000ab6f0&from=2026-01-06T00%3A00%3A00Z&to=2026-01-20T00%3A00%3A00Z&cursor=earlier.5.1.next", nil, nil)
	if res.Status != http.StatusOK || !strings.Contains(res.Body, `"data":[]`) || !strings.Contains(res.Body, `"next_cursor":null`) || len(asked) != 0 {
		t.Errorf("a cursor from before answered %d %s, asking %q", res.Status, res.Body, asked)
	}
}
