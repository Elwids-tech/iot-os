package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"

	"app/domain/billing"
	"app/tests"
)

// Billing rules only the PHP application's tests checked (specs 028 and 029): what usage
// owes, trials, retention reductions, and who a billing account lets in.

const (
	acmeAccount   = `(select billing_account_id from public.organizations where slug = 'acme-manufacturing')`
	beaconAccount = `(select billing_account_id from public.organizations where slug = 'beacon-labs')`
)

// reportUsage reports one organization's readings of one hour as the runtime does.
func reportUsage(t *testing.T, client *laraveltest.Client, organization string, hour time.Time, count int) {
	t.Helper()
	at := hour.UTC().Format(time.RFC3339)
	res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/devices/events", map[string]any{
		"uuid": value[string](t, client, `select gen_random_uuid()::text`), "type": "usage.data_points.v1", "payload": map[string]any{
			"schema_version": 1, "generated_at": at, "final_through": at,
			"buckets": []any{map[string]any{"organization_uuid": organization, "hour": at, "count": count, "final": false}},
		}}, asRuntime)
	if res.Status != http.StatusOK {
		t.Fatalf("usage of %d answers %d %s", count, res.Status, res.Body)
	}
}

// managerIn signs Mona, who manages organizations and billing, in past her second step.
func managerIn(t *testing.T, client *laraveltest.Client) *tests.Browser {
	t.Helper()
	mona := tests.NewBrowser(t, client.Client)
	mona.SignIn("manager@example.test")
	if res := mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, billingManagerSecret, 0)}, nil); res.Status != http.StatusOK {
		t.Fatalf("the second step answers %d %s", res.Status, res.Body)
	}

	return mona
}

// says runs a command and checks a line of what it says.
func says(t *testing.T, client *laraveltest.Client, command, line string) {
	t.Helper()
	if result := client.Command(command).AssertSuccessful(); !strings.Contains(result.Stdout+result.Stderr, line) {
		t.Errorf("%s said %q, not %q", command, result.Stdout+result.Stderr, line)
	}
}

// organizationUUID is a cast organization's UUID.
func organizationUUID(t *testing.T, client *laraveltest.Client, slug string) string {
	t.Helper()

	return value[string](t, client, `select uuid::text from public.organizations where slug = ?`, slug)
}

func Test_kept_billing_OwnersHearOfUsageOncePerThresholdAndMonth(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	jobs, mails := queuetest.New(client), mailtest.New(client)
	client.TravelTo(time.Date(2026, 11, 7, 20, 41, 0, 0, time.UTC))
	exec(t, client, `insert into public.billing_allowance_overrides (billing_account_id, kind, value, note) values (`+acmeAccount+`, 'data_points', 100, 'Tested.'), (`+beaconAccount+`, 'data_points', 100, 'Tested.')`)
	acme, beacon := organizationUUID(t, client, "acme-manufacturing"), organizationUUID(t, client, "beacon-labs")
	hour := time.Date(2026, 11, 7, 20, 0, 0, 0, time.UTC)
	notices := func() string {
		return value[string](t, client, `select coalesce(string_agg(billing_account_id || ' ' || kind || ' ' || key, ', ' order by id), '') from public.billing_notices`)
	}

	for _, step := range []struct {
		count  int
		emails int
	}{{79, 0}, {80, 1}, {90, 1}, {100, 2}, {130, 2}} {
		reportUsage(t, client, acme, hour, step.count)
		if queued := len(jobs.Pushed[billing.DeliverBillingEmail]()); queued != step.emails {
			t.Errorf("at %d of 100 %d emails are queued, not %d", step.count, queued, step.emails)
		}
	}
	if got := notices(); got != "1 usage_threshold data_points:2026-11:80, 1 usage_threshold data_points:2026-11:100" {
		t.Errorf("the notices are %q", got)
	}
	if got := value[string](t, client, `select count || '/' || overage from public.billing_usage where billing_account_id = `+acmeAccount); got != "130/30" {
		t.Errorf("the usage is %s", got)
	}

	// An account nobody owns tells nobody, and its usage is counted all the same.
	reportUsage(t, client, beacon, hour, 150)
	// The next month starts over.
	client.TravelTo(time.Date(2026, 12, 2, 9, 5, 0, 0, time.UTC))
	reportUsage(t, client, acme, time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC), 85)
	if got := notices(); strings.Contains(got, "2 usage") || !strings.HasSuffix(got, "1 usage_threshold data_points:2026-12:80") {
		t.Errorf("the notices are %q", got)
	}

	queued := jobs.Pushed[billing.DeliverBillingEmail]()
	if len(queued) != 3 {
		t.Fatalf("%d emails are queued", len(queued))
	}
	if err := queued[1].Job.Handle(client.Context()); err != nil {
		t.Fatal(err)
	}
	sent := mails.Emails()
	if len(sent) != 1 || sent[0].To[0].Email != "admin@example.test" || !strings.Contains(sent[0].Text, "Acme Group") || !strings.Contains(sent[0].Text, "/billing?account=") {
		t.Fatalf("sent %+v", sent)
	}
	// Someone who stopped owning the account before the worker got to it hears nothing.
	exec(t, client, `delete from public.billing_account_owners`)
	if err := queued[2].Job.Handle(client.Context()); err != nil {
		t.Fatal(err)
	}
	if len(mails.Emails()) != 1 {
		t.Errorf("a former owner was emailed: %+v", mails.Emails())
	}
}

// onTrial puts Acme Group on a limited trial of a plan with 3 data points a month, at
// 31.00 a month and 0.07 for each data point past them.
func onTrial(t *testing.T, client *laraveltest.Client, started, ends time.Time) {
	t.Helper()
	exec(t, client, `insert into public.billing_plans (id, uuid, name, created_at, updated_at) values (77001, '00000000-0000-4000-8000-000000077001', 'Plan A', ?, ?)`, started, started)
	exec(t, client, `insert into public.billing_plan_allowances (billing_plan_id, kind, value) values (77001, 'data_points', 3)`)
	exec(t, client, `insert into public.billing_plan_prices (billing_plan_id, effective_from, base_price, data_point_overage_price, data_point_block_size) values (77001, '2026-01-01', 3100, 7, 1)`)
	exec(t, client, `insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at, trial_ends_at)
		values ('00000000-0000-4000-8000-000000077002', `+acmeAccount+`, 77001, 'trial', ?, ?)`, started, ends)
}

const (
	savedCard = `update public.billing_accounts set pm_type = 'visa', pm_last_four = '4242', pm_expires = '2030-12', pm_saved_at = ? where id = ` + acmeAccount
	// The account's plan assignments, oldest first.
	assignmentRows = `select coalesce(string_agg(kind || ' ' || coalesce(to_char(ended_at at time zone 'UTC', 'MM-DD HH24:MI'), 'open') || ' ' || coalesce(end_reason, '-'), ', ' order by id), '')
		from public.billing_plan_assignments where billing_account_id = ` + acmeAccount
	// October's invoice lines for days and data points.
	octoberLines = `select coalesce(string_agg(line.kind || ' ' || line.quantity::float || ' ' || line.amount || ' ' || coalesce(line.note, '-'), ', ' order by line.position), '')
		from public.billing_invoice_lines line join public.billing_invoices invoice on invoice.id = line.invoice_id
		where invoice.billing_account_id = ` + acmeAccount + ` and invoice.month = '2026-10-01' and line.kind in ('trial', 'base_price', 'data_point_overage')`
)

// draftOctober drafts October's invoices once its usage is final.
func draftOctober(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	exec(t, client, `insert into public.billing_usage_watermarks (source, final_through, reported_at) values ('runtime', '2026-11-01 00:00+00', '2026-11-01 00:01+00')
		on conflict (source) do update set final_through = excluded.final_through`)
	client.TravelTo(time.Date(2026, 11, 2, 2, 10, 0, 0, time.UTC))
	client.Command("billing:draft-invoices").AssertSuccessful()
}

func Test_kept_billing_OveragePastATrialsEndEndsItFirstAndIsCharged(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	queuetest.New(client)
	onTrial(t, client, time.Date(2026, 9, 20, 8, 0, 0, 0, time.UTC), time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC))
	exec(t, client, savedCard, "2026-09-20 08:00:00+00")
	acme := organizationUUID(t, client, "acme-manufacturing")

	// One data point past the allowance in the trial's last hour is the trial's.
	client.TravelTo(time.Date(2026, 10, 20, 23, 58, 0, 0, time.UTC))
	reportUsage(t, client, acme, time.Date(2026, 10, 20, 23, 0, 0, 0, time.UTC), 4)
	if got := value[string](t, client, assignmentRows); got != "trial open -" {
		t.Fatalf("the plan assignments are %q", got)
	}
	// One more after the end, before the hourly run at 00:05, ends the trial first.
	client.TravelTo(time.Date(2026, 10, 21, 0, 2, 0, 0, time.UTC))
	reportUsage(t, client, acme, time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC), 1)
	if got := value[string](t, client, assignmentRows); got != "trial 10-21 00:00 trial_reached_end, paid open -" {
		t.Errorf("the plan assignments are %q", got)
	}
	client.TravelTo(time.Date(2026, 10, 21, 0, 5, 0, 0, time.UTC))
	says(t, client, "billing:end-trials", "Ended 0 trials and sent 0 trial reminders.")

	draftOctober(t, client)
	if got := value[string](t, client, octoberLines); got != "trial 20 0 -, base_price 11 1100 -, data_point_overage 1 0 Not charged during trial, data_point_overage 1 7 -" {
		t.Errorf("October's lines are %q", got)
	}
}

func Test_kept_billing_UsageWithinTheAllowanceEndsNoTrial(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	queuetest.New(client)
	onTrial(t, client, time.Date(2026, 9, 20, 8, 0, 0, 0, time.UTC), time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC))
	client.TravelTo(time.Date(2026, 10, 21, 0, 2, 0, 0, time.UTC))
	reportUsage(t, client, organizationUUID(t, client, "acme-manufacturing"), time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC), 1)
	if got := value[string](t, client, assignmentRows); got != "trial open -" {
		t.Errorf("the plan assignments are %q", got)
	}
}

func Test_kept_billing_ACardSavedBetweenATrialsEndAndTheRunIsChargedFromTheNextDay(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client)
	onTrial(t, client, time.Date(2026, 9, 20, 8, 0, 0, 0, time.UTC), time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC))
	exec(t, client, savedCard, "2026-10-21 00:03:00+00")
	client.TravelTo(time.Date(2026, 10, 21, 0, 5, 0, 0, time.UTC))
	client.Command("billing:end-trials").AssertSuccessful()

	if got := value[string](t, client, assignmentRows); got != "trial 10-21 00:00 trial_reached_end, trial_unpaid 10-21 00:03 payment_method_added, paid open -" {
		t.Errorf("the plan assignments are %q", got)
	}
	if got := value[int64](t, client, `select count(*) from public.billing_notices where kind = 'trial_ended'`); got != 1 {
		t.Errorf("%d emails say the trial ended", got)
	}
	draftOctober(t, client)
	if got := value[string](t, client, octoberLines); got != "trial 20 0 -, trial 1 0 -, base_price 10 1000 -" {
		t.Errorf("October's lines are %q", got)
	}
}

func Test_kept_billing_DraftingEndsATrialTheHourlyRunMissed(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client)
	onTrial(t, client, time.Date(2026, 9, 20, 8, 0, 0, 0, time.UTC), time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC))
	exec(t, client, savedCard, "2026-09-20 08:00:00+00")
	draftOctober(t, client)
	if got := value[string](t, client, assignmentRows); got != "trial 10-21 00:00 trial_reached_end, paid open -" {
		t.Errorf("the plan assignments are %q", got)
	}
	if got := value[string](t, client, octoberLines); got != "trial 20 0 -, base_price 11 1100 -" {
		t.Errorf("October's lines are %q", got)
	}
}

// A draft made while the trial ran is out of date once the trial ended: issuing ends an
// overdue trial first, and refuses the draft until it is calculated again.
func Test_kept_billing_ADraftFromBeforeATrialEndedIsIssuedOnlyOnceRecalculated(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client)
	mailtest.New(client)
	exec(t, client, `update public.billing_settings set legal_name = 'Example Operator', address = '1 Example Street'`)
	onTrial(t, client, time.Date(2026, 9, 20, 8, 0, 0, 0, time.UTC), time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC))
	exec(t, client, savedCard, "2026-09-20 08:00:00+00")
	account := value[string](t, client, `select uuid::text from public.billing_accounts where id = `+acmeAccount)

	// The usage is final either way, so only the trial's end makes the draft stale.
	exec(t, client, `insert into public.billing_usage_watermarks (source, final_through, reported_at) values ('runtime', '2026-11-01 00:00+00', '2026-11-01 00:01+00')`)
	client.TravelTo(time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC))
	drafted := managerIn(t, client).Send(http.MethodPost, "/api/v1/admin/billing-accounts/"+account+"/invoices", map[string]any{"month": "2026-10", "note": "A preview."}, nil)
	var body struct{ Data struct{ UUID string } }
	if err := json.Unmarshal([]byte(drafted.Body), &body); err != nil || body.Data.UUID == "" {
		t.Fatalf("the draft answers %d %s", drafted.Status, drafted.Body)
	}

	client.TravelTo(time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC))
	mona := managerIn(t, client)
	invoice := "/api/v1/admin/billing/invoices/" + body.Data.UUID
	for range 2 {
		res := mona.Send(http.MethodPost, invoice+"/issue", nil, nil)
		if res.Status != http.StatusConflict || !strings.Contains(res.Body, "records changed since this draft was calculated") {
			t.Fatalf("issuing the stale draft answers %d %s", res.Status, res.Body)
		}
	}
	if got := value[string](t, client, assignmentRows); got != "trial 10-21 00:00 trial_reached_end, paid open -" {
		t.Errorf("the plan assignments are %q", got)
	}
	if res := mona.Send(http.MethodPost, invoice+"/recalculate", nil, nil); res.Status != http.StatusOK {
		t.Fatalf("recalculating answers %d %s", res.Status, res.Body)
	}
	if res := mona.Send(http.MethodPost, invoice+"/issue", nil, nil); res.Status != http.StatusOK || !strings.Contains(res.Body, `"status":"issued"`) {
		t.Fatalf("issuing answers %d %s", res.Status, res.Body)
	}
	if got := value[string](t, client, octoberLines); got != "trial 20 0 -, base_price 11 1100 -" {
		t.Errorf("October's lines are %q", got)
	}
}

// A failure while the notice is made leaves nothing issued, so asking again does it once:
// no invoice without its email and charge, and no second credit note.
func Test_v1_admin_billing_invoices_AFailedNoticeIssuesNothing(t *testing.T) {
	failure := &interruption{}
	client := tests.New(t, failure)
	tests.ExpectServerError(t)
	queuetest.New(client)
	mailtest.New(client)
	exec(t, client, `update public.billing_settings set legal_name = 'Example Operator', address = '1 Example Street'`)
	onTrial(t, client, time.Date(2026, 9, 20, 8, 0, 0, 0, time.UTC), time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC))
	exec(t, client, savedCard, "2026-09-20 08:00:00+00")
	account := value[string](t, client, `select uuid::text from public.billing_accounts where id = `+acmeAccount)
	exec(t, client, `insert into public.billing_usage_watermarks (source, final_through, reported_at) values ('runtime', '2026-11-01 00:00+00', '2026-11-01 00:01+00')`)
	client.TravelTo(time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC))
	mona := managerIn(t, client)
	drafted := mona.Send(http.MethodPost, "/api/v1/admin/billing-accounts/"+account+"/invoices", map[string]any{"month": "2026-10", "note": "October."}, nil)
	var body struct{ Data struct{ UUID string } }
	if err := json.Unmarshal([]byte(drafted.Body), &body); err != nil || body.Data.UUID == "" {
		t.Fatalf("the draft answers %d %s", drafted.Status, drafted.Body)
	}
	invoice := "/api/v1/admin/billing/invoices/" + body.Data.UUID
	broken := func() { failure.next("insert into public.billing_notices", func() { panic("the notice fails") }) }

	broken()
	answers(t, mona.Send(http.MethodPost, invoice+"/issue", nil, nil), http.StatusInternalServerError)
	client.AssertDatabaseHas("public.billing_invoices", map[string]any{"uuid": body.Data.UUID, "status": "draft", "number": nil})
	answers(t, mona.Send(http.MethodPost, invoice+"/issue", nil, nil), http.StatusOK, `"status":"issued"`)

	credit := map[string]any{"amount": 100, "reason": "A day without readings."}
	broken()
	answers(t, mona.Send(http.MethodPost, invoice+"/credit-notes", credit, nil), http.StatusInternalServerError)
	if notes := value[int64](t, client, `select count(*) from public.billing_credit_notes`); notes != 0 {
		t.Errorf("a failed request left %d credit notes", notes)
	}
	answers(t, mona.Send(http.MethodPost, invoice+"/credit-notes", credit, nil), http.StatusCreated)
}

// A credit note that leaves nothing owed closes the invoice's open Checkout pages, as a
// payment does, so nobody pays a page left open; one that leaves some owed closes none.
func Test_v1_admin_billing_invoices_ACreditNoteForAllThatIsOwedClosesOpenCheckouts(t *testing.T) {
	const invoice = "00000000-0000-4000-8000-0000000b1c01"
	expired := []string{}
	stripeAnswers := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, isExpiry := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/v1/checkout/sessions/"), "/expire"); isExpiry {
			expired = append(expired, id)
		}
		fmt.Fprint(w, `{"object":"list","data":[{"id":"cs_other","metadata":{"invoice_uuid":"00000000-0000-4000-8000-0000000b1c02"}},{"id":"cs_this","metadata":{"invoice_uuid":"`+invoice+`"}}]}`)
	}))
	t.Cleanup(stripeAnswers.Close)
	client := tests.NewWithEnv(t, map[string]string{"STRIPE_API_URL": stripeAnswers.URL, "STRIPE_SECRET": "sk_test_credit", "STRIPE_WEBHOOK_SECRET": "whsec_credit"})
	queuetest.New(client)
	mailtest.New(client)
	exec(t, client, `update public.billing_accounts set stripe_id = 'cus_credit' where id = `+acmeAccount)
	exec(t, client, `insert into public.billing_invoices (uuid, billing_account_id, month, status, number, currency, subtotal, total, amount_due, payment_status, drafted_at, issued_at, due_at, created_at, updated_at)
		values (?, `+acmeAccount+`, '2026-10-01', 'issued', 'INV-2026-9001', 'USD', 1000, 1000, 1000, 'pending', now(), now(), now() + interval '14 days', now(), now())`, invoice)
	mona := managerIn(t, client)
	for _, note := range []struct {
		amount int
		closes []string
	}{{400, []string{}}, {600, []string{"cs_this"}}} {
		answers(t, mona.Send(http.MethodPost, "/api/v1/admin/billing/invoices/"+invoice+"/credit-notes", map[string]any{"amount": note.amount, "reason": "Two days without readings."}, nil), http.StatusCreated)
		if !slices.Equal(expired, note.closes) {
			t.Errorf("a credit note of %d closed the pages %v, not %v", note.amount, expired, note.closes)
		}
	}
	client.AssertDatabaseHas("public.billing_invoices", map[string]any{"uuid": invoice, "payment_status": "credited"})
}

func Test_kept_billing_TrialRemindersGoOutOnceEachSevenDaysAndOneDayBefore(t *testing.T) {
	client := tests.New(t)
	jobs := queuetest.New(client)
	onTrial(t, client, time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC), time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC))
	client.TravelTo(time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC))
	for _, run := range []struct{ at, sent string }{
		{"2026-10-23 00:05", "0"}, {"2026-10-24 00:05", "1"}, {"2026-10-25 00:05", "0"}, {"2026-10-30 00:05", "1"}, {"2026-10-30 12:00", "0"},
	} {
		says(t, client, "billing:end-trials --now='"+run.at+"'", "Ended 0 trials and sent "+run.sent+" trial reminders.")
	}
	queued := jobs.Pushed[billing.DeliverBillingEmail]()
	if len(queued) != 2 || queued[0].Job.Mail.LastDay != "30 October 2026" || queued[0].Job.Mail.Card != "" {
		t.Errorf("queued %+v", queued)
	}
	// Extended after both reminders, the new end is reminded of too.
	exec(t, client, `update public.billing_plan_assignments set trial_ends_at = '2026-11-14 00:00+00'`)
	says(t, client, "billing:end-trials --now='2026-11-07 00:05'", "sent 1 trial reminders.")
}

// Readings count for the billing account their organization was on at that hour, also
// after it moved or was deleted, under the plan in force then.
func Test_kept_billing_LateReadingsCountForTheAccountAndPlanOfTheirHour(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	queuetest.New(client)
	acme := organizationUUID(t, client, "acme-manufacturing")
	exec(t, client, `update public.billing_account_assignments set started_at = '2026-10-01 00:00+00', ended_at = '2026-11-05 12:00+00' where organization_uuid = ?::uuid`, acme)
	exec(t, client, `insert into public.billing_account_assignments (billing_account_id, organization_id, organization_uuid, organization_name, started_at)
		select `+beaconAccount+`, id, uuid, name, '2026-11-05 12:00+00' from public.organizations where uuid = ?::uuid`, acme)
	exec(t, client, `update public.organizations set billing_account_id = `+beaconAccount+` where uuid = ?::uuid`, acme)
	exec(t, client, `insert into public.billing_plans (id, uuid, name) values (77011, gen_random_uuid(), 'November'), (77012, gen_random_uuid(), 'December')`)
	exec(t, client, `insert into public.billing_plan_allowances (billing_plan_id, kind, value) values (77011, 'data_points', 100), (77012, 'data_points', 1000)`)
	exec(t, client, `insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at, ended_at) values
		(gen_random_uuid(), `+beaconAccount+`, 77011, 'paid', '2026-11-01 00:00+00', '2026-12-01 00:00+00'),
		(gen_random_uuid(), `+beaconAccount+`, 77012, 'paid', '2026-12-01 00:00+00', null)`)
	usage := func() string {
		return value[string](t, client, `select coalesce(string_agg(account.name || ' ' || usage.month || ' ' || usage.count || '/' || usage.overage, ', ' order by account.id, usage.month), '')
			from public.billing_usage usage join public.billing_accounts account on account.id = usage.billing_account_id`)
	}

	client.TravelTo(time.Date(2026, 11, 7, 20, 41, 0, 0, time.UTC))
	reportUsage(t, client, acme, time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC), 10)
	reportUsage(t, client, acme, time.Date(2026, 11, 5, 14, 0, 0, 0, time.UTC), 20)
	if got := usage(); got != "Acme Group 2026-11-01 10/0, Beacon Holdings 2026-11-01 20/0" {
		t.Errorf("the usage is %q", got)
	}

	// November's last hour arrives after midnight, once December's plan is in force.
	client.TravelTo(time.Date(2026, 12, 1, 0, 0, 30, 0, time.UTC))
	reportUsage(t, client, acme, time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC), 150)
	if got := usage(); got != "Acme Group 2026-11-01 10/0, Beacon Holdings 2026-11-01 170/70" {
		t.Errorf("the usage is %q", got)
	}

	// Its assignments remember an organization that is gone.
	zenith := organizationUUID(t, client, "zenith-depot")
	exec(t, client, `update public.billing_account_assignments set started_at = '2026-10-01 00:00+00', organization_id = null where organization_uuid = ?::uuid`, zenith)
	exec(t, client, `update public.organizations set uuid = gen_random_uuid() where uuid = ?::uuid`, zenith)
	reportUsage(t, client, zenith, time.Date(2026, 11, 30, 22, 0, 0, 0, time.UTC), 25)
	if got := value[string](t, client, `select organization_name || ' ' || count || ' ' || (organization_id is null) from public.billing_usage_shares where organization_uuid = ?::uuid`, zenith); got != "Zenith Depot 25 true" {
		t.Errorf("the deleted organization's share is %q", got)
	}
}

func Test_kept_billing_TheOrganizationsUsageIsForItsOwnDeviceManagers(t *testing.T) {
	client := tests.New(t)
	acme, beacon := organizationUUID(t, client, "acme-manufacturing"), organizationUUID(t, client, "beacon-labs")
	asha, vik := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	vik.SignIn("viewer@example.test")
	if res := vik.Send(http.MethodGet, "/api/v1/organizations/"+acme+"/usage", nil, nil); res.Status != http.StatusForbidden {
		t.Errorf("a member without device management gets %d %s", res.Status, res.Body)
	}
	if res := asha.Send(http.MethodGet, "/api/v1/organizations/"+beacon+"/usage", nil, nil); res.Status != http.StatusForbidden {
		t.Errorf("another organization's manager gets %d %s", res.Status, res.Body)
	}
	res := asha.Send(http.MethodGet, "/api/v1/organizations/"+acme+"/usage", nil, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("the manager gets %d %s", res.Status, res.Body)
	}
	for _, hidden := range []string{"Acme Group", "Harbour Shop", value[string](t, client, `select uuid::text from public.organizations where name = 'Harbour Shop'`)} {
		if strings.Contains(res.Body, hidden) {
			t.Errorf("the manager sees %q in %s", hidden, res.Body)
		}
	}
}

// Owning a billing account opens the account, never its organizations.
func Test_kept_billing_OwningAnAccountGivesNoAccessToItsOrganizations(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `insert into public.billing_account_owners (billing_account_id, user_id) select `+beaconAccount+`, id from public.users where email = 'nobody@example.test'`)
	account := value[string](t, client, `select uuid::text from public.billing_accounts where id = `+beaconAccount)
	beacon := organizationUUID(t, client, "beacon-labs")
	nora := tests.NewBrowser(t, client.Client)
	nora.SignIn("nobody@example.test")
	if res := nora.Send(http.MethodGet, "/api/v1/billing-accounts", nil, nil); res.Status != http.StatusOK || !strings.Contains(res.Body, account) {
		t.Fatalf("the owner's accounts answer %d %s", res.Status, res.Body)
	}
	for _, path := range []string{"/context", "/devices", "/usage"} {
		if res := nora.Send(http.MethodGet, "/api/v1/organizations/"+beacon+path, nil, nil); res.Status != http.StatusForbidden {
			t.Errorf("%s answers the owner %d %s", path, res.Status, res.Body)
		}
	}

	exec(t, client, `delete from public.billing_account_owners where billing_account_id = `+beaconAccount)
	for _, path := range []string{"/usage", "/invoices"} {
		if res := nora.Send(http.MethodGet, "/api/v1/billing-accounts/"+account+path, nil, nil); res.Status != http.StatusNotFound {
			t.Errorf("%s answers a former owner %d %s", path, res.Status, res.Body)
		}
	}
	if res := nora.Send(http.MethodPost, "/api/v1/billing-accounts/"+account+"/organizations", map[string]any{"name": "Mine Now"}, nil); res.Status != http.StatusNotFound {
		t.Errorf("creating an organization answers a former owner %d %s", res.Status, res.Body)
	}
}

func Test_kept_billing_AnAccountWithAnIssuedInvoiceStaysAndADeletedOneLosesItsDrafts(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `insert into public.billing_accounts (id, uuid, name, created_at, updated_at) values (77021, '00000000-0000-4000-8000-000000077021', 'Leaving Works', now(), now())`)
	exec(t, client, `insert into public.billing_plans (id, uuid, name) values (77022, gen_random_uuid(), 'Plan A')`)
	exec(t, client, `insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at) values (gen_random_uuid(), 77021, 77022, 'trial', now() - interval '3 days')`)
	exec(t, client, `insert into public.billing_invoices (uuid, billing_account_id, month, status, currency, drafted_at) values
		('00000000-0000-4000-8000-000000077031', 77021, '2026-10-01', 'issued', 'USD', now()), ('00000000-0000-4000-8000-000000077032', 77021, '2026-11-01', 'draft', 'USD', now())`)
	mona := managerIn(t, client)
	path := "/api/v1/admin/billing-accounts/00000000-0000-4000-8000-000000077021"
	if res := mona.Send(http.MethodDelete, path, nil, nil); res.Status != http.StatusConflict || !strings.Contains(res.Body, "has issued invoices") {
		t.Errorf("deleting it with an issued invoice answers %d %s", res.Status, res.Body)
	}
	if got := value[int64](t, client, `select count(*) from public.billing_invoices where billing_account_id = 77021`); got != 2 {
		t.Errorf("the refusal left %d invoices", got)
	}
	exec(t, client, `update public.billing_invoices set status = 'draft' where billing_account_id = 77021`)
	if res := mona.Send(http.MethodDelete, path, nil, nil); res.Status != http.StatusNoContent {
		t.Fatalf("deleting it answers %d %s", res.Status, res.Body)
	}
	if got := value[string](t, client, `select (select count(*) from public.billing_invoices where billing_account_id = 77021) || ' ' ||
		(select end_reason from public.billing_plan_assignments where billing_account_id = 77021) || ' ' ||
		(select properties::jsonb->>'reason' from public.activity_log where event = 'billing_account.trial_ended' order by id desc limit 1) || ' ' ||
		(select count(*) from public.billing_notices where billing_account_id = 77021)`); got != "0 account_deleted account_deleted 0" {
		t.Errorf("the deletion left %q", got)
	}
}

// Two shorter plans within the 30 days step down at each one's end, and moving back
// before then deletes nothing.
func Test_kept_billing_RetentionStepsDownThirtyDaysAfterEachReduction(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	jobs := queuetest.New(client)
	client.TravelTo(time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC))
	exec(t, client, `insert into public.billing_plans (id, uuid, name, created_at, updated_at) values
		(77041, '00000000-0000-4000-8000-000000077041', 'Long', now(), now()), (77042, '00000000-0000-4000-8000-000000077042', 'Middle', now(), now()), (77043, '00000000-0000-4000-8000-000000077043', 'Short', now(), now())`)
	exec(t, client, `insert into public.billing_plan_allowances (billing_plan_id, kind, value) values (77041, 'retention_days', 90), (77042, 'retention_days', 30), (77043, 'retention_days', 7)`)
	exec(t, client, `insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at) values (gen_random_uuid(), `+acmeAccount+`, 77041, 'paid', '2026-10-01 00:00+00')`)
	exec(t, client, `delete from public.telemetry_retention_settings`)
	acme := organizationUUID(t, client, "acme-manufacturing")
	account := value[string](t, client, `select uuid::text from public.billing_accounts where id = `+acmeAccount)
	runtime := tests.NewBrowser(t, client.Client)
	cleanup := func(at time.Time, want int) {
		t.Helper()
		client.TravelTo(at)
		var state struct {
			Retention []struct {
				Organization string `json:"organization_uuid"`
				Days         int
			}
		}
		if err := json.Unmarshal([]byte(runtime.Send(http.MethodGet, "/api/internal/devices/state", nil, asRuntime).Body), &state); err != nil {
			t.Fatal(err)
		}
		for _, row := range state.Retention {
			if row.Organization == acme && row.Days != want {
				t.Errorf("at %s cleanup keeps %d days, not %d", at.Format(time.DateTime), row.Days, want)
			} else if row.Organization == acme {
				return
			}
		}
		t.Errorf("at %s cleanup is not told of Acme's retention", at.Format(time.DateTime))
	}
	assign := func(plan string, body map[string]any, status int) {
		t.Helper()
		body["plan_uuid"] = plan
		if res := managerIn(t, client).Send(http.MethodPut, "/api/v1/admin/billing-accounts/"+account+"/plan", body, nil); res.Status != status {
			t.Fatalf("the plan change answers %d %s", res.Status, res.Body)
		}
	}
	confirmed := func() map[string]any { return map[string]any{"confirm_retention": true} }

	assign("00000000-0000-4000-8000-000000077042", map[string]any{}, http.StatusConflict)
	cleanup(time.Date(2026, 11, 8, 10, 1, 0, 0, time.UTC), 90)
	client.TravelTo(time.Date(2026, 11, 8, 10, 2, 0, 0, time.UTC))
	assign("00000000-0000-4000-8000-000000077042", confirmed(), http.StatusOK)
	client.TravelTo(time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC))
	assign("00000000-0000-4000-8000-000000077043", confirmed(), http.StatusOK)
	cleanup(time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), 90)

	// Each step is warned of once, for each of the account's two organizations.
	warned := func(at, sent string) {
		t.Helper()
		says(t, client, "billing:retention-warnings --now='"+at+"'", "Warned owners about "+sent+" retention reductions.")
	}
	before := len(jobs.Pushed[billing.DeliverBillingEmail]())
	warned("2026-11-30 10:00:00", "0")
	warned("2026-12-02 11:00:00", "2")
	warned("2026-12-03 08:00:00", "0")
	warned("2026-12-07 08:00:00", "2")
	var steps []string
	for _, queued := range jobs.Pushed[billing.DeliverBillingEmail]()[before:] {
		if mail := queued.Job.Mail; mail.Organization == "Acme Manufacturing" {
			steps = append(steps, strings.Join([]string{mail.DeletionFrom, value[string](t, client, `select ?::int || '>' || ?::int`, mail.FromDays, mail.ToDays)}, " "))
		}
	}
	if got := strings.Join(steps, ", "); got != "2026-12-08T10:02:00Z 90>30, 2026-12-13T10:00:00Z 30>7" {
		t.Errorf("the warnings are %q", got)
	}
	cleanup(time.Date(2026, 12, 8, 10, 2, 1, 0, time.UTC), 30)

	// Back on the long plan before the last step, nothing shortens any more.
	client.TravelTo(time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC))
	assign("00000000-0000-4000-8000-000000077041", map[string]any{}, http.StatusOK)
	cleanup(time.Date(2026, 12, 13, 10, 0, 1, 0, time.UTC), 90)
	cleanup(time.Date(2027, 1, 30, 0, 0, 0, 0, time.UTC), 90)
}

// An alert past the allowance is overage and is sent all the same; one reported twice,
// or cleared, counts no more.
func Test_kept_billing_AlertsPastTheAllowanceAreCountedAndStillSent(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	jobs := queuetest.New(client)
	exec(t, client, recordedSQL(t, "workflows.setup"))
	exec(t, client, `update public.automation_workflows set notification_settings = json_build_object('enabled', true, 'recipient_ids', json_build_array((select id from public.users where email = 'admin@example.test')))
		where uuid = '00000000-0000-4000-8000-0000000f0001'`)
	exec(t, client, `insert into public.billing_allowance_overrides (billing_account_id, kind, value, note) values (`+acmeAccount+`, 'alerts', 0, 'Tested.')`)
	exec(t, client, `delete from public.billing_usage`)
	counted := func() string {
		return value[string](t, client, `select coalesce(string_agg(count || '/' || overage, ', '), '') || ' ' || (select coalesce(sum(quantity), 0) from public.billing_overage where kind = 'alerts')
			from public.billing_usage where kind = 'alerts' and billing_account_id = `+acmeAccount)
	}
	var report map[string]any
	if err := json.Unmarshal(tests.Recorded(t, "events.transition.activated").Request.Body, &report); err != nil {
		t.Fatal(err)
	}
	runtime := tests.NewBrowser(t, client.Client)
	send := func(uuid string) {
		t.Helper()
		report["uuid"] = uuid
		if res := runtime.Send(http.MethodPost, "/api/internal/devices/events", report, asRuntime); res.Status != http.StatusOK {
			t.Fatalf("the transition answers %d %s", res.Status, res.Body)
		}
	}
	send("00000000-0000-4000-8000-ffff00000041")
	if got := counted(); got != "1/1 1" {
		t.Errorf("one alert past 0 counts %q", got)
	}
	if got := value[int64](t, client, `select count(*) from public.automation_alert_deliveries where channel = 'email' and type = 'activated'`); got != 1 {
		t.Errorf("%d emails are owed for the alert", got)
	}
	if queued := len(jobs.Pushed[billing.DeliverBillingEmail]()); queued != 2 {
		t.Errorf("%d usage emails are queued, not those at 80%% and 100%%", queued)
	}
	send("00000000-0000-4000-8000-ffff00000041")
	report["payload"].(map[string]any)["transition"].(map[string]any)["type"] = "cleared"
	send("00000000-0000-4000-8000-ffff00000042")
	if got := counted(); got != "1/1 1" {
		t.Errorf("a repeat and a clear count %q", got)
	}
}

func Test_kept_billing_SMSIsShownToOwnersOnlyWhereItCanBeSent(t *testing.T) {
	for _, set := range []struct {
		env   map[string]string
		shown bool
	}{{map[string]string{"TWILIO_ACCOUNT_SID": "", "TWILIO_FROM": ""}, false}, {map[string]string{"TWILIO_ACCOUNT_SID": "ACexample", "TWILIO_FROM": "+15005550006"}, true}} {
		client := tests.NewWithEnv(t, set.env)
		asha := tests.NewBrowser(t, client.Client)
		asha.SignIn("admin@example.test")
		account := value[string](t, client, `select uuid::text from public.billing_accounts where id = `+acmeAccount)
		for _, path := range []string{"/api/v1/billing-accounts", "/api/v1/billing-accounts/" + account + "/usage", "/api/v1/organizations/" + organizationUUID(t, client, "acme-manufacturing") + "/usage"} {
			res := asha.Send(http.MethodGet, path, nil, nil)
			if res.Status != http.StatusOK || strings.Contains(res.Body, `"sms"`) != set.shown {
				t.Errorf("with SMS sent %t, %s answers %d %s", set.shown, path, res.Status, res.Body)
			}
		}
		if res := managerIn(t, client).Send(http.MethodGet, "/api/v1/admin/billing-accounts/"+account+"/usage", nil, nil); !strings.Contains(res.Body, `"sms"`) {
			t.Errorf("the platform sees no SMS: %d %s", res.Status, res.Body)
		}
	}
}

// One account a scheduled run cannot deal with does not keep the others from it: the run
// fails, and the next one does what was left and nothing twice.
func Test_kept_billing_AScheduledRunGoesOnPastAnAccountThatFails(t *testing.T) {
	charged := map[string]int{}
	stripeAnswers := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/payment_intents":
			key := r.Header.Get("Idempotency-Key")
			charged[key]++
			fmt.Fprintf(w, `{"id":"pi_%d","status":"succeeded","amount":1000,"amount_received":1000,"currency":"usd","metadata":{}}`, len(charged))
		case strings.HasPrefix(r.URL.Path, "/v1/customers/"):
			fmt.Fprint(w, `{"id":"cus_runs","invoice_settings":{"default_payment_method":"pm_runs"}}`)
		default:
			fmt.Fprint(w, `{"object":"list","data":[]}`)
		}
	}))
	t.Cleanup(stripeAnswers.Close)
	client, owner := tests.NewCommitted(t, map[string]string{"STRIPE_API_URL": stripeAnswers.URL, "STRIPE_SECRET": "sk_test_runs", "STRIPE_WEBHOOK_SECRET": "whsec_runs"})
	jobs := queuetest.New(client)
	client.TravelTo(time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC))
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	acme := value[string](t, client, `select billing_account_id::text from public.organizations where slug = 'acme-manufacturing'`)
	beacon := value[string](t, client, `select billing_account_id::text from public.organizations where slug = 'beacon-labs'`)
	exec(t, client, `delete from public.billing_account_owners`)
	exec(t, client, `insert into public.billing_account_owners (billing_account_id, user_id) select account::bigint, users.id from unnest(array[?, ?]) account, public.users where email = 'admin@example.test'`, acme, beacon)
	exec(t, client, `update public.billing_accounts set stripe_id = 'cus_' || id, pm_type = 'visa', pm_last_four = '4242', pm_saved_at = '2026-10-01 00:00+00' where id in (?, ?)`, acme, beacon)
	exec(t, client, `delete from public.billing_plan_assignments`)
	exec(t, client, `insert into public.billing_plans (id, uuid, name, created_at, updated_at) values (77001, gen_random_uuid(), 'Plan A', now(), now())`)
	exec(t, client, `insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at, trial_ends_at)
		select gen_random_uuid(), account::bigint, 77001, 'trial', '2026-10-01 00:00+00', '2026-11-05 00:00+00' from unnest(array[?, ?]) with ordinality as each (account, place) order by place`, acme, beacon)
	exec(t, client, `insert into public.billing_usage_watermarks (source, final_through, reported_at) values ('runtime', '2026-11-01 00:00+00', '2026-11-01 00:01+00')
		on conflict (source) do update set final_through = excluded.final_through`)
	exec(t, client, `delete from public.billing_invoices`)
	exec(t, client, `insert into public.billing_invoices (uuid, billing_account_id, month, status, number, currency, subtotal, total, amount_due, payment_status, drafted_at, issued_at, due_at, created_at, updated_at)
		select gen_random_uuid(), account::bigint, '2026-09-01', 'issued', 'INV-2026-90' || place, 'USD', 1000, 1000, 1000, 'pending', now(), now(), '2026-11-02 00:00+00', now(), now()
		from unnest(array[?, ?]) with ordinality as each (account, place) order by place`, acme, beacon)
	exec(t, client, `delete from public.telemetry_retention_floors`)
	exec(t, client, `insert into public.telemetry_retention_floors (organization_id, days, until, reason, created_at)
		select id, 3000, '2026-11-06 00:00+00', 'plan_changed', now() from public.organizations where slug in ('acme-manufacturing', 'beacon-labs') order by slug`)
	exec(t, client, `update public.devices set limit_place_at = null`)
	exec(t, client, `update public.devices set limit_place_at = now() where id in (select min(id) from public.devices where organization_id in (select id from public.organizations where slug in ('acme-manufacturing', 'beacon-labs')) group by organization_id)`)

	owned := func(statement string) {
		t.Helper()
		if _, err := conn.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	owned(`create function public.refuse_account() returns trigger language plpgsql as $$ begin raise exception 'this account is broken'; end $$`)
	// left is the invoices, peaks and open trials after a run, and the emails: each once.
	left := func() string {
		t.Helper()
		emails := map[string]int{}
		for _, queued := range jobs.Pushed[billing.DeliverBillingEmail]() {
			emails[fmt.Sprintf("%s to %d", queued.Job.Mail.Kind, queued.Job.Account)]++
		}
		for email, times := range emails {
			if times != 1 {
				t.Errorf("%s was queued %d times", email, times)
			}
		}

		return value[string](t, client, `select concat_ws(' ', (select count(*) from public.billing_invoices where month = '2026-10-01'), (select count(*) from public.billing_device_peaks where month = '2026-11-01'),
			(select count(*) from public.billing_plan_assignments where kind = 'trial' and ended_at is null), ?::int)`, len(emails))
	}
	for _, run := range []struct {
		command, table string
		// What it says while Acme's row is refused, once it is not, and the time after.
		broken, repaired, after string
		// What the first two leave.
		without, with string
	}{
		{"billing:end-trials", "billing_notices", "sent 1 trial reminders", "sent 1 trial reminders", "sent 0 trial reminders", "0 0 2 1", "0 0 2 2"},
		{"billing:end-trials", "billing_plan_assignments", "Ended 1 trials", "Ended 1 trials", "Ended 0 trials", "0 0 1 3", "0 0 0 4"},
		{"billing:draft-invoices", "billing_invoices", "Drafted 1 invoices for October 2026", "Drafted 1 invoices for October 2026", "", "1 0 0 4", "2 0 0 4"},
		{"billing:device-peaks", "billing_device_peaks", "for 1 billing accounts", "for 2 billing accounts", "for 2 billing accounts", "2 1 0 4", "2 2 0 4"},
		{"billing:retention-warnings", "billing_notices", "Warned owners about 1 ", "Warned owners about 1 ", "Warned owners about 0 ", "2 2 0 5", "2 2 0 6"},
		{"billing:payment-reminders", "billing_notices", "Sent 1 payment reminders, queued 1 card charges", "Sent 1 payment reminders", "Sent 0 payment reminders", "2 2 0 7", "2 2 0 8"},
	} {
		if run.table == "billing_plan_assignments" {
			exec(t, client, `update public.billing_plan_assignments set trial_ends_at = '2026-11-01 00:00+00' where kind = 'trial'`)
		}
		owned(`create trigger refuse_account before insert on public.` + run.table + ` for each row when (new.billing_account_id = ` + acme + `) execute function public.refuse_account()`)
		result := client.Command(run.command).AssertFailed()
		if said := result.Stdout + result.Stderr; !strings.Contains(said, run.broken) || !strings.Contains(said, "this account is broken") {
			t.Errorf("%s says %q with one account failing", run.command, said)
		}
		if got := left(); got != run.without {
			t.Errorf("%s leaves %q with one account failing, not %q", run.command, got, run.without)
		}
		owned(`drop trigger refuse_account on public.` + run.table)
		for _, line := range []string{run.repaired, run.after} {
			says(t, client, run.command, line)
			if got := left(); got != run.with {
				t.Errorf("%s leaves %q once it is repaired, not %q", run.command, got, run.with)
			}
		}
	}

	// The worker was not running meanwhile, so each run queued the charges again: the card
	// is charged once.
	queued := jobs.Pushed[billing.ChargeInvoice]()
	for _, charge := range queued {
		if err := charge.Job.Handle(client.Context()); err != nil {
			t.Fatal(err)
		}
	}
	asked := 0
	for _, times := range charged {
		asked += times
	}
	if len(queued) < 3 || asked != 2 || len(charged) != 2 {
		t.Errorf("%d queued charges asked Stripe %d times: %v", len(queued), asked, charged)
	}
	if got := value[string](t, client, `select string_agg(payment_status, ' ') || ' ' || (select count(*) from public.billing_payments) from public.billing_invoices where month = '2026-09-01'`); got != "paid paid 2" {
		t.Errorf("the invoices are %q", got)
	}
}
