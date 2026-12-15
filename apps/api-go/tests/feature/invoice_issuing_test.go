package feature_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"

	"app/domain/billing"
	"app/tests"
)

// Platform staff issue drafts and give credit notes (spec 041, T079): what is refused,
// numbers without gaps, the credit an account has taken off, and what a credit note
// leaves for the next invoice. Each is mailed once to the owner and the billing contact,
// its PDF attached. With card payments on, attempt 1 is queued for a saved card, unless
// nothing is left to pay.
func Test_v1_admin_billing_invoices_issue(t *testing.T) {
	var mails *mailtest.Fake
	var jobs *queuetest.Fake
	application := tests.NewWithEnv(t, map[string]string{"STRIPE_SECRET": "sk_test_issuing", "STRIPE_WEBHOOK_SECRET": "whsec_issuing"})
	client, _ := billingGroupOn(t, application, "invoice-issuing", true, func(client *laraveltest.Client) {
		mails = mailtest.New(client)
		jobs = queuetest.New(client)
	})
	sendBillingEmails(t, client, jobs, mails, "invoice-issuing.mails")

	var want, charges [][2]int64
	if err := json.Unmarshal(tests.Recorded(t, "invoice-issuing.charges").Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	for _, queued := range jobs.Pushed[billing.ChargeInvoice]() {
		charges = append(charges, [2]int64{queued.Job.Invoice, int64(queued.Job.Attempt)})
	}
	if len(want) == 0 || !reflect.DeepEqual(charges, want) {
		t.Errorf("queued the charges %v, PHP queued %v", charges, want)
	}
}
