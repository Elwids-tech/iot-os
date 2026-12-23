package feature_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"

	"app/domain/billing"
	"app/support/stripe"
	"app/tests"
)

// Card payments through Stripe (spec 041, T078, Part 13k): the recorded steps are sent in
// the order the PHP application was asked, with a fake Stripe that answers what PHP's fake
// did and compares what it is asked, then the rows and emails they left are compared.

const stripeRecordedSecret = "whsec_recorded_only"

// fakeStripe answers the exchanges recorded for a step, in order.
type fakeStripe struct {
	sync.Mutex
	t      *testing.T
	server *httptest.Server
	step   string
	left   []tests.StripeExchange
}

func newFakeStripe(t *testing.T) *fakeStripe {
	fake := &fakeStripe{t: t}
	fake.server = httptest.NewUnstartedServer(fake)
	// Go sends a request with an idempotency key again when a kept connection drops, before
	// the job would; a new connection for each shows what one try asks.
	fake.server.Config.SetKeepAlivesEnabled(false)
	fake.server.Start()
	t.Cleanup(fake.server.Close)

	return fake
}

// The parts of a request that name what was made while answering: when a page expires, and
// the UUID of a payment just started.
var (
	stripeExpiry  = regexp.MustCompile(`expires_at=\d+`)
	stripePayment = regexp.MustCompile(`(payment_uuid(?:%5D|%27%5D%3A%27|\]|%27\]%3A%27)=?)[0-9a-f-]{36}`)
)

func stripeComparable(params string) string {
	return stripePayment.ReplaceAllString(stripeExpiry.ReplaceAllString(params, "expires_at=<30 minutes>"), "$1<payment>")
}

func (f *fakeStripe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	body, _ := io.ReadAll(r.Body)
	params := string(body)
	if r.Method == http.MethodGet {
		params = r.URL.RawQuery
	}
	if len(f.left) == 0 {
		f.t.Errorf("%s: asked Stripe %s %s %s, which PHP did not", f.step, r.Method, r.URL.Path, params)
		w.WriteHeader(http.StatusTeapot)

		return
	}
	want := f.left[0]
	f.left = f.left[1:]
	if r.Method != want.Method || r.URL.Path != want.Path || stripeComparable(params) != stripeComparable(want.Params) {
		f.t.Errorf("%s: asked Stripe %s %s\n%s\nPHP asked   %s %s\n%s", f.step, r.Method, r.URL.Path, params, want.Method, want.Path, want.Params)
	}
	key := ""
	if want.Key != nil {
		key = *want.Key
	}
	if got := r.Header.Get("Idempotency-Key"); got != key {
		f.t.Errorf("%s: the idempotency key is %q, PHP sends %q", f.step, got, key)
	}
	if r.Header.Get("Authorization") != "Bearer sk_test_recorded_only" || r.Header.Get("Stripe-Version") != stripe.Version {
		f.t.Errorf("%s: asked Stripe with the headers %v", f.step, r.Header)
	}
	if want.Status == 0 {
		panic(http.ErrAbortHandler)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(want.Status)
	_, _ = io.WriteString(w, want.Body)
}

func (f *fakeStripe) expect(step string, exchanges []tests.StripeExchange) {
	f.Lock()
	defer f.Unlock()
	f.step, f.left = step, exchanges
}

func (f *fakeStripe) done() {
	f.Lock()
	defer f.Unlock()
	for _, want := range f.left {
		f.t.Errorf("%s: did not ask Stripe %s %s, as PHP did", f.step, want.Method, want.Path)
	}
	f.left = nil
}

// stripeGroup replays a recorded group and compares the rows it left.
func stripeGroup(t *testing.T, group string, env map[string]string) (*laraveltest.Client, *queuetest.Fake, *mailtest.Fake) {
	t.Helper()
	fake := newFakeStripe(t)
	variables := map[string]string{"STRIPE_API_URL": fake.server.URL, "APP_DEBUG": "false"}
	for name, value := range env {
		variables[name] = value
	}
	client := tests.NewWithEnv(t, variables)
	// Stripe failing while a page waits for it is a 500 on both builds.
	tests.ExpectServerError(t)
	jobs, mails := queuetest.New(client), mailtest.New(client)
	exec(t, client, recordedSQL(t, group+".setup"))
	people := billingBrowsers{guest: tests.NewBrowser(t, client.Client), asha: tests.NewBrowser(t, client.Client), mona: tests.NewBrowser(t, client.Client)}
	for browser, who := range map[*tests.Browser]string{people.asha: "admin", people.mona: "manager"} {
		browser.Replay(group + ".login." + who + ".csrf-cookie")
		browser.Replay(group + ".login." + who)
	}
	for _, name := range recordedOrder(t, group+".order") {
		example := tests.Recorded(t, name)
		fake.expect(name, example.Stripe)
		switch {
		case strings.HasSuffix(name, ".two-step"):
			tests.Matches(t, name, people.mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, billingManagerSecret, 0)}, nil))
		case example.Request.Method == "JOB":
			stripeCharge(t, client, name, example)
		case strings.Contains(name, ".webhook."):
			stripeEvent(t, client, name, example)
		default:
			browser := people.of(name)
			if strings.Contains(name, ".manager") {
				browser = people.mona
			}
			browser.Replay(name)
		}
		fake.done()
	}
	organizationEffects(t, client, group+".effects")

	return client, jobs, mails
}

// stripeEvent sends an event as Stripe does: signed for the bytes sent and the time it is,
// where PHP was sent a real signature.
func stripeEvent(t *testing.T, client *laraveltest.Client, name string, example tests.Example) {
	t.Helper()
	headers := map[string]string{}
	if signature := example.Request.Headers["Stripe-Signature"]; signature != "" {
		headers["Stripe-Signature"] = signature
	}
	if example.Signed != nil {
		headers["Stripe-Signature"] = stripe.Header(example.Request.Body, stripeRecordedSecret, client.Now().Add(-time.Duration(*example.Signed)*time.Second))
	}
	tests.Matches(t, name, tests.NewBrowser(t, client.Client).Send(http.MethodPost, example.Request.Path, example.Request.Body, headers))
}

// stripeCharge runs the charge job once, as the worker does.
func stripeCharge(t *testing.T, client *laraveltest.Client, name string, example tests.Example) {
	t.Helper()
	var job struct {
		Invoice int64
		Attempt int
	}
	var ran struct{ Failed bool }
	if err := json.Unmarshal(example.Request.Body, &job); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(example.Response.Body, &ran); err != nil {
		t.Fatal(err)
	}
	if err := (billing.ChargeInvoice{Invoice: job.Invoice, Attempt: job.Attempt}).Handle(client.Context()); (err != nil) != ran.Failed {
		t.Errorf("%s: the job said %v; PHP's failed: %v", name, err, ran.Failed)
	}
}

// An owner saves a card and pays on Stripe's pages, Stripe's events and the owner's return
// settle it, invoices are charged with one key per attempt, and staff check with Stripe.
func Test_v1_billing_accounts_card_payments(t *testing.T) {
	client, jobs, mails := stripeGroup(t, "stripe-payments", map[string]string{"STRIPE_SECRET": "sk_test_recorded_only", "STRIPE_WEBHOOK_SECRET": stripeRecordedSecret})
	sendBillingEmails(t, client, jobs, mails, "stripe-payments.mails")
}

// With no Stripe keys every one of these answers 404.
func Test_v1_billing_accounts_card_payments_off(t *testing.T) {
	stripeGroup(t, "stripe-off", map[string]string{"STRIPE_SECRET": "", "STRIPE_WEBHOOK_SECRET": ""})
}
