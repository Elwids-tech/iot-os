package billing

import (
	"fmt"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/rules"
)

// An owner's card and online payments (spec 029 US7; OwnedPaymentController). Both happen
// on Stripe's Checkout pages, so these routes only hand back a page's address. An account
// the person does not own, or any of these while payments are off, answers 404.

// payingAccount is OwnedPaymentController::account.
func payingAccount(r *web.Request) (*accountRow, *web.Response) {
	if !config(r).PaymentsEnabled() {
		return nil, api.Message(http.StatusNotFound, "")
	}
	id, refused := ownedAccountRow(r)
	if refused != nil {
		return nil, refused
	}
	account, err := accountByID(r, *id, false)
	if err != nil {
		return nil, web.Fail(err)
	}

	return account, nil
}

// payingInvoice is an issued invoice of the account, while payments are on.
func payingInvoice(r *web.Request) (*invoiceRow, *web.Response) {
	if !config(r).PaymentsEnabled() {
		return nil, api.Message(http.StatusNotFound, "")
	}

	return ownedInvoice(r)
}

func pageAnswer(url string, err error) *web.Response {
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": map[string]any{"url": url}})
}

// PaymentMethodCheckout opens a Stripe page to save a card, which then becomes the
// account's card for its invoices (`v1.billing-accounts.payment-method.checkout`).
func PaymentMethodCheckout(r *web.Request) *web.Response {
	account, refused := payingAccount(r)
	if refused != nil {
		return refused
	}

	return pageAnswer(checkoutForPaymentMethod(r, account))
}

// RemovePaymentMethod forgets the saved card (`v1.billing-accounts.payment-method.destroy`).
func RemovePaymentMethod(r *web.Request) *web.Response {
	account, refused := payingAccount(r)
	if refused != nil {
		return refused
	}
	if err := removePaymentMethod(r, account, authentication.Current(r).ID); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// InvoiceCheckout opens a Stripe page to pay what is still owed on an issued invoice;
// 409 when nothing is, while a payment is processing, or when it is less than Stripe
// charges (`v1.billing-accounts.invoices.checkout`).
func InvoiceCheckout(r *web.Request) *web.Response {
	invoice, refused := payingInvoice(r)
	if refused != nil {
		return refused
	}
	number := textOrEmpty(invoice.Number)
	if invoice.Outstanding <= 0 {
		return api.Message(http.StatusConflict, fmt.Sprintf("Nothing is owed on invoice %s.", number))
	}
	pending, err := db.SelectOne[bool](r, `select exists (select 1 from public.billing_payments where invoice_id = ? and status = 'pending')`, invoice.ID)
	if err != nil {
		return web.Fail(err)
	}
	if pending {
		return api.Message(http.StatusConflict, fmt.Sprintf("A payment for invoice %s is still being processed.", number))
	}
	if invoice.Outstanding < cardMinimum(r) {
		return api.Message(http.StatusConflict, fmt.Sprintf("What is owed on invoice %s, %s, is less than the smallest card payment. Pay it as agreed with the platform operator.",
			number, moneyFormat(invoice.Outstanding)))
	}

	return pageAnswer(checkoutForInvoice(r, invoice))
}

// InvoiceCheckoutReturned is the owner back from Stripe's page with the session's id: it
// records the payment as Stripe has it, before its event arrives
// (`v1.billing-accounts.invoices.checkout.returned`).
func InvoiceCheckoutReturned(r *web.Request) *web.Response {
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"session", "required|string|starts_with:cs_|max:255"}}); invalid.Any() {
		return invalid.Response()
	}
	invoice, refused := payingInvoice(r)
	if refused != nil {
		return refused
	}
	session, _ := fields.Values["session"].(string)
	if err := checkoutReturned(r, invoice, session); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// ReconcileInvoice asks Stripe about payments still pending and applies what it says;
// 404 while payments are off (`v1.admin.billing.invoices.reconcile`).
func ReconcileInvoice(r *web.Request) *web.Response {
	invoice, refused := platformInvoice(r)
	if refused != nil {
		return refused
	}
	if !config(r).PaymentsEnabled() {
		return api.Message(http.StatusNotFound, "")
	}
	if err := Reconcile(r, invoice.ID); err != nil {
		return web.Fail(err)
	}
	fresh, err := reloaded(r, invoice.ID)
	if err != nil {
		return web.Fail(err)
	}

	return platformInvoiceAnswer(r, fresh, http.StatusOK)
}
