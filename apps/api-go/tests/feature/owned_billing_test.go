package feature_test

import "testing"

// What an owner sees and does with the billing accounts they own (spec 041, Part 13f):
// their accounts, issued invoices and credit notes with their CSV, and a new
// organization under one, replayed as PHP answered and stored them.
func Test_v1_billing_accounts_owned(t *testing.T) {
	billingGroup(t, "owned-billing", true)
}
