package feature_test

import "testing"

// Invoices and credit notes as PDF (spec 041, T079): for platform staff, drafts too, and
// for an account's owner, with who is refused. The text of each document is PHP's.
func Test_v1_admin_billing_invoices_pdf(t *testing.T) {
	billingGroup(t, "invoice-documents", true)
}
