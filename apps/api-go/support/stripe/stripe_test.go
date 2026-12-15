package stripe

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParamsAreWrittenAsStripePHPWritesThem(t *testing.T) {
	got := Params{
		{"mode", "payment"},
		{"line_items", []any{Params{{"quantity", 1}, {"price_data", Params{{"unit_amount", int64(333)}, {"product_data", Params{{"name", "Invoice INV 1"}}}}}}}},
		{"payment_method_types", []any{"card"}},
		{"off_session", true},
		{"expand", []any{}},
		{"success_url", "http://localhost:5173/billing?account=a&session={CHECKOUT_SESSION_ID}"},
	}.Encode()
	// stripe-php 21.3.3, Util::encodeParameters of the same array.
	want := "mode=payment&line_items[0][quantity]=1&line_items[0][price_data][unit_amount]=333&line_items[0][price_data][product_data][name]=Invoice+INV+1" +
		"&payment_method_types[0]=card&off_session=true&success_url=http%3A%2F%2Flocalhost%3A5173%2Fbilling%3Faccount%3Da%26session%3D%7BCHECKOUT_SESSION_ID%7D"
	if got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
}

func TestRequestsAndErrors(t *testing.T) {
	var status int
	var body string
	var asked *http.Request
	var sent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content, _ := io.ReadAll(r.Body)
		asked, sent = r, string(content)
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer server.Close()
	client := Client{Secret: "sk_test_only", URL: server.URL}

	status, body = 200, `{"id":"pi_1","amount":333,"metadata":{"attempt":"2"}}`
	intent, err := client.PostOnce(t.Context(), "/v1/payment_intents", Params{{"amount", 333}}, "invoice:x:2")
	if err != nil {
		t.Fatal(err)
	}
	amount, _ := intent.Whole("amount")
	attempt, _ := intent.Object("metadata").Whole("attempt")
	if intent.Text("id") != "pi_1" || amount != 333 || attempt != 2 {
		t.Errorf("read %v", intent)
	}
	for name, want := range map[string]string{"Authorization": "Bearer sk_test_only", "Stripe-Version": Version, "Idempotency-Key": "invoice:x:2", "Content-Type": "application/x-www-form-urlencoded"} {
		if got := asked.Header.Get(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if sent != "amount=333" {
		t.Errorf("sent %q", sent)
	}

	for _, c := range []struct {
		status              int
		declined, unsettled bool
	}{{400, false, false}, {401, false, false}, {402, true, false}, {404, false, false}, {409, false, false}, {429, false, true}, {500, false, true}, {503, false, true}} {
		status, body = c.status, `{"error":{"type":"x","message":"No."}}`
		_, err := client.Get(t.Context(), "/v1/customers/cus_1", nil)
		var refused *Error
		if !errors.As(err, &refused) || refused.Message != "No." || refused.Declined() != c.declined || refused.Unsettled() != c.unsettled {
			t.Errorf("%d: %v", c.status, err)
		}
	}

	// A body that is no answer of Stripe's says nothing about the charge.
	status, body = 502, "<html>"
	var refused *Error
	if _, err := client.Get(t.Context(), "/v1/customers/cus_1", nil); err == nil || errors.As(err, &refused) {
		t.Errorf("a broken answer gave %v", err)
	}

	// The key is not sent on to another address.
	status = http.StatusFound
	if _, err := client.Get(t.Context(), "/v1/customers/cus_1", nil); err == nil {
		t.Error("a redirect was followed")
	}

	server.Close()
	if _, err := client.Get(t.Context(), "/v1/customers/cus_1", nil); !errors.As(err, &refused) || refused.Status != 0 || !refused.Unsettled() {
		t.Errorf("no connection gave %v", err)
	}
	if got := Path("/v1/customers", "cus_1/../x", "/detach"); got != "/v1/customers/cus_1%2F..%2Fx/detach" {
		t.Errorf("path %s", got)
	}
}

func TestSignaturesAreCheckedAsStripePHPChecksThem(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	payload, secret, five := []byte(`{"id":"evt_1"}`), "whsec_test_only", 5*time.Minute
	good := Header(payload, secret, now)
	for name, c := range map[string]struct {
		header    string
		tolerance time.Duration
		want      error
	}{
		"good":               {good, five, nil},
		"one of several":     {"t=1800000000,v1=0000, v1=" + good[len("t=1800000000,v1="):] + ",v0=x", five, nil},
		"edge of tolerance":  {Header(payload, secret, now.Add(-five)), five, nil},
		"too old":            {Header(payload, secret, now.Add(-five-time.Second)), five, ErrTooOld},
		"too new":            {Header(payload, secret, now.Add(five+time.Second)), five, ErrTooOld},
		"no tolerance":       {Header(payload, secret, now.Add(-time.Hour)), 0, nil},
		"missing":            {"", five, ErrNoTimestamp},
		"time is no number":  {"t=soon,v1=00", five, ErrNoTimestamp},
		"no v1":              {"t=1800000000,v0=00", five, ErrNoSignature},
		"v1 without a value": {"t=1800000000,v1", five, ErrNoSignature},
		"wrong":              {"t=1800000000,v1=00", five, ErrMismatch},
		"another secret":     {Header(payload, "whsec_other", now), five, ErrMismatch},
		"another payload":    {Header([]byte("{}"), secret, now), five, ErrMismatch},
		// The old time cannot be swapped for a new one: it is signed too.
		"time changed": {"t=1800000001,v1=" + good[len("t=1800000000,v1="):], five, ErrMismatch},
	} {
		if got := Verify(payload, c.header, secret, c.tolerance, now); !errors.Is(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
