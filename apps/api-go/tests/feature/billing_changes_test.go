package feature_test

import (
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"
)

// What platform staff change on a billing account (spec 041, Part 13d): its plan, its
// allowance and price overrides and its billing details, replayed as PHP was asked.
// Moving Acme Group off its trial to a plan that keeps less owes its owner the trial's
// end, each shortened organization's retention and the device limit, once it commits.
func Test_v1_admin_billing_accounts_changes(t *testing.T) {
	var mails *mailtest.Fake
	var jobs *queuetest.Fake
	client, _ := billingGroup(t, "billing-changes", true, func(client *laraveltest.Client) {
		mails = mailtest.New(client)
		jobs = queuetest.New(client)
	})
	sendBillingEmails(t, client, jobs, mails, "billing-changes.mails")
}

// An account's usage for platform staff in this month, an earlier one and one long ago;
// for its owner, without SMS where the deployment sends none; and an organization's own
// share for its manager, with the retention in effect.
func Test_v1_admin_billing_accounts_usage_show(t *testing.T) {
	billingGroup(t, "billing-usage", true)
}
