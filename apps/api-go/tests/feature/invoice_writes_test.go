package feature_test

import (
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"
)

// Platform staff draft a month early, recalculate a stale draft, add and remove its
// adjustments, and record payments made by transfer until the invoice is paid; each
// payment's receipt goes to the account's owner.
func Test_v1_admin_billing_invoice_writes(t *testing.T) {
	var mails *mailtest.Fake
	var jobs *queuetest.Fake
	client, _ := billingGroup(t, "invoice-writes", true, func(client *laraveltest.Client) {
		mails = mailtest.New(client)
		jobs = queuetest.New(client)
	})
	sendBillingEmails(t, client, jobs, mails, "invoice-writes.mails")
}
