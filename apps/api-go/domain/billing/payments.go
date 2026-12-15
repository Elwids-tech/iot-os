package billing

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/str"

	"app/domain/audit"
	"app/support/api"
	"app/support/settings"
	"app/support/stripe"
)

// Card payments through Stripe (PHP's Payments; spec 029 US7, ADR-037,
// specs/029-billing-module/contracts/stripe-webhooks.md). Owners save a card and pay on
// Stripe's Checkout pages, so card numbers never reach the platform; the account keeps
// the brand, last four digits and expiry. Issued invoices are charged off-session with
// one idempotency key per attempt. A payment's status only moves forward, an invoice is
// paid once its payments cover what credit notes left, and nothing is ever restricted
// when payment fails (FR-043).

// How a payment was made, and how it stands.
const (
	cardPayment     = "card"
	checkoutPayment = "checkout"

	paymentPending   = "pending"
	paymentSucceeded = "succeeded"
	paymentFailed    = "failed"
)

const (
	// searchLag is how long Stripe's search may take to show a new PaymentIntent.
	searchLag = 10 * time.Minute
	// checkoutOpen is how long an invoice's Checkout page stays open: Stripe's minimum.
	checkoutOpen = 30 * time.Minute
)

// stripeClient is Cashier::stripe(): the API with the deployment's key.
func stripeClient(ctx context.Context) stripe.Client {
	return stripe.Client{Secret: config(ctx).StripeSecret, URL: config(ctx).StripeURL}
}

// stripeCurrency is the deployment's currency as Stripe writes it.
func stripeCurrency(ctx context.Context) string { return strings.ToLower(config(ctx).Currency) }

// cardMinimum is Payments::minimum: the smallest card payment, in minor units.
func cardMinimum(ctx context.Context) int64 { return int64(max(1, config(ctx).CardMinimum)) }

type paymentRow struct {
	ID                int64
	UUID              string
	InvoiceID         int64
	Amount            int64
	Method            string
	ProviderReference *string
	Attempt           int
	Status            string
	CreatedAt         time.Time
}

const paymentColumns = `payment.id, payment.uuid::text as uuid, payment.invoice_id, payment.amount, payment.method, payment.provider_reference,
	payment.attempt, payment.status, payment.created_at`

// paymentWhere is the first payment that matches, or nil.
func paymentWhere(ctx context.Context, where string, args ...any) (*paymentRow, error) {
	rows, err := db.Select[paymentRow](ctx, `select `+paymentColumns+` from public.billing_payments payment where `+where, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

// canMoveTo is Payment::canMoveTo: a status only moves forward, a late success after a
// failure included.
func (p *paymentRow) canMoveTo(status string) bool {
	switch p.Status {
	case paymentPending:
		return status != paymentPending
	case paymentFailed:
		return status == paymentSucceeded
	}

	return false
}

// startPayment records a payment as pending.
func startPayment(ctx context.Context, invoice, amount int64, method string, reference *string, attempt int) (*paymentRow, error) {
	now := laravelNow(ctx)
	id, err := db.SelectOne[int64](ctx, `insert into public.billing_payments
			(uuid, invoice_id, amount, method, provider_reference, attempt, status, status_at, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?) returning id`, str.UUID(), invoice, amount, method, reference, attempt, now, now, now)
	if err != nil {
		return nil, err
	}

	return paymentWhere(ctx, `payment.id = ?`, id)
}

// referTo keeps the PaymentIntent a payment is at Stripe.
func referTo(ctx context.Context, payment *paymentRow, intent string) error {
	payment.ProviderReference = &intent
	_, err := db.Exec(ctx, `update public.billing_payments set provider_reference = ?, updated_at = ? where id = ?`, intent, laravelNow(ctx), payment.ID)

	return err
}

// accountByID is a billing account by its key; a deleted one only withDeleted, as an
// invoice's account is read.
func accountByID(ctx context.Context, id int64, withDeleted bool) (*accountRow, error) {
	rows, err := db.Select[accountRow](ctx, `select `+accountColumns+` from public.billing_accounts account
		where account.id = ? and (account.deleted_at is null or ?)`, id, withDeleted)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

// stripeID is the account's Stripe customer, or empty.
func stripeID(ctx context.Context, account int64) (string, error) {
	id, err := db.SelectOne[*string](ctx, `select stripe_id from public.billing_accounts where id = ?`, account)

	return textOrEmpty(id), err
}

// stripeCustomer is Cashier's createOrGetStripeCustomer: the account's customer, made
// with its name and contact the first time, else read to see that Stripe still has it.
func stripeCustomer(ctx context.Context, account *accountRow) (string, error) {
	customer, err := stripeID(ctx, account.ID)
	if err != nil {
		return "", err
	}
	if customer != "" {
		_, err := stripeClient(ctx).Get(ctx, stripe.Path("/v1/customers", customer), nil)

		return customer, err
	}
	params := stripe.Params{{Name: "metadata", Value: stripe.Params{{Name: "billing_account_uuid", Value: account.UUID}}}, {Name: "name", Value: account.Name}}
	if email := textOrEmpty(account.ContactEmail); email != "" {
		params = append(params, stripe.Param{Name: "email", Value: email})
	}
	made, err := stripeClient(ctx).Post(ctx, "/v1/customers", params)
	if err != nil {
		return "", err
	}

	return made.Text("id"), keepCustomer(ctx, account.ID, made.Text("id"))
}

func keepCustomer(ctx context.Context, account int64, customer string) error {
	_, err := db.Exec(ctx, `update public.billing_accounts set stripe_id = ?, updated_at = ? where id = ?`, customer, laravelNow(ctx), account)

	return err
}

// defaultPaymentMethod is the customer's default payment method at Stripe, or empty.
func defaultPaymentMethod(ctx context.Context, account int64) (string, error) {
	customer, err := stripeID(ctx, account)
	if err != nil || customer == "" {
		return "", err
	}
	found, err := stripeClient(ctx).Get(ctx, stripe.Path("/v1/customers", customer), nil)
	if err != nil {
		return "", err
	}
	defaults := found.Object("invoice_settings")
	if expanded := defaults.Object("default_payment_method"); expanded != nil {
		return expanded.Text("id"), nil
	}

	return defaults.Text("default_payment_method"), nil
}

// billingPage is the account's page in the platform's portal, where Stripe sends the
// owner back to.
func billingPage(ctx context.Context, account, more string) string {
	return strings.TrimRight(settings.From(ctx).Portal, "/") + "/billing?account=" + url.QueryEscape(account) + more
}

// checkoutForPaymentMethod is a Stripe Checkout page in setup mode where an owner saves
// a card.
func checkoutForPaymentMethod(ctx context.Context, account *accountRow) (string, error) {
	customer, err := stripeCustomer(ctx, account)
	if err != nil {
		return "", err
	}
	session, err := stripeClient(ctx).Post(ctx, "/v1/checkout/sessions", stripe.Params{
		{Name: "mode", Value: "setup"},
		{Name: "customer", Value: customer},
		{Name: "payment_method_types", Value: []any{"card"}},
		{Name: "metadata", Value: stripe.Params{{Name: "billing_account_uuid", Value: account.UUID}}},
		{Name: "success_url", Value: billingPage(ctx, account.UUID, "&card=saved")},
		{Name: "cancel_url", Value: billingPage(ctx, account.UUID, "")},
	})

	return session.Text("url"), err
}

// checkoutForInvoice is a Stripe Checkout page that pays what is still owed on an issued
// invoice. It expires after Stripe's minimum of 30 minutes, and sooner once another
// payment for the invoice starts or settles it (ExpireCheckouts). The caller has checked
// that the invoice can be paid.
func checkoutForInvoice(ctx context.Context, invoice *invoiceRow) (string, error) {
	account, err := accountByID(ctx, invoice.AccountID, true)
	if err != nil {
		return "", err
	}
	customer, err := stripeCustomer(ctx, account)
	if err != nil {
		return "", err
	}
	metadata := stripe.Params{{Name: "invoice_uuid", Value: invoice.UUID}}
	session, err := stripeClient(ctx).Post(ctx, "/v1/checkout/sessions", stripe.Params{
		{Name: "mode", Value: "payment"},
		{Name: "customer", Value: customer},
		{Name: "line_items", Value: []any{stripe.Params{
			{Name: "quantity", Value: 1},
			{Name: "price_data", Value: stripe.Params{
				{Name: "currency", Value: stripeCurrency(ctx)},
				{Name: "unit_amount", Value: invoice.Outstanding},
				{Name: "product_data", Value: stripe.Params{{Name: "name", Value: "Invoice " + textOrEmpty(invoice.Number)}}},
			}},
		}}},
		{Name: "metadata", Value: metadata},
		{Name: "payment_intent_data", Value: stripe.Params{{Name: "metadata", Value: append(metadata, stripe.Param{Name: "method", Value: checkoutPayment})}}},
		{Name: "expires_at", Value: date.Now(ctx).Add(checkoutOpen).Unix()},
		// Stripe fills in the session's id, so the page can ask how the payment stands.
		{Name: "success_url", Value: billingPage(ctx, account.UUID, "&invoice="+invoice.UUID+"&paid=1&session={CHECKOUT_SESSION_ID}")},
		{Name: "cancel_url", Value: billingPage(ctx, account.UUID, "&invoice="+invoice.UUID)},
	})

	return session.Text("url"), err
}

// checkoutReturned is the owner back from Stripe's page (US7/AC7): it asks Stripe how
// the session's payment stands and records it as its event would. A session for another
// invoice or customer changes nothing, and if Stripe cannot say, its event settles the
// payment later.
func checkoutReturned(ctx context.Context, invoice *invoiceRow, sessionID string) error {
	session, err := stripeClient(ctx).Get(ctx, stripe.Path("/v1/checkout/sessions", sessionID), stripe.Params{{Name: "expand", Value: []any{"payment_intent"}}})
	var refused *stripe.Error
	if errors.As(err, &refused) {
		return nil
	}
	if err != nil {
		return err
	}
	customer, err := stripeID(ctx, invoice.AccountID)
	if err != nil {
		return err
	}
	intent := session.Object("payment_intent")
	if intent == nil || session.Object("metadata").Text("invoice_uuid") != invoice.UUID || customer == "" || session.Text("customer") != customer {
		return nil
	}

	return applyIntent(ctx, intent)
}

// removePaymentMethod detaches the saved card from the Stripe customer and forgets it.
func removePaymentMethod(ctx context.Context, account *accountRow, actor int64) error {
	saved, err := defaultPaymentMethod(ctx, account.ID)
	if err != nil {
		return err
	}
	if saved != "" {
		if _, err := stripeClient(ctx).Post(ctx, stripe.Path("/v1/payment_methods", saved, "/detach"), nil); err != nil {
			return err
		}
	}

	return forgetCard(ctx, account, &actor)
}

func forgetCard(ctx context.Context, account *accountRow, actor *int64) error {
	return changed(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `update public.billing_accounts set pm_type = null, pm_last_four = null, pm_expires = null, pm_saved_at = null, updated_at = ?
			where id = ?`, laravelNow(ctx), account.ID); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_account.payment_method_removed", Actor: actor, Subject: account.subject()})
	})
}

// completedCheckout is Stripe's `checkout.session.completed`: a card saved in setup mode
// becomes the customer's default, replacing the old one; a paid session records its
// payment.
func completedCheckout(ctx context.Context, session stripe.Object) error {
	metadata := session.Object("metadata")
	switch session.Text("mode") {
	case "setup":
		named := metadata.Text("billing_account_uuid")
		if !api.IsUUID(named) || session.Text("setup_intent") == "" {
			return nil
		}
		account, err := accountByUUID(ctx, named)
		if err != nil || account == nil {
			return err
		}
		customer, err := stripeID(ctx, account.ID)
		if err != nil {
			return err
		}
		if customer == "" && session.Text("customer") != "" {
			if err := keepCustomer(ctx, account.ID, session.Text("customer")); err != nil {
				return err
			}
		}

		return savePaymentMethod(ctx, account, session.Text("setup_intent"))
	case "payment":
		if session.Text("payment_status") != "paid" || session.Text("payment_intent") == "" {
			return nil
		}

		return applyIntent(ctx, stripe.Object{
			"id": session.Text("payment_intent"), "status": "succeeded",
			"amount": session["amount_total"], "amount_received": session["amount_total"],
			"metadata": map[string]any{"invoice_uuid": metadata["invoice_uuid"], "method": checkoutPayment},
		})
	}

	return nil
}

// detachedCard is Stripe's `payment_method.detached`: the stored card is forgotten once
// the customer has no default left, for a card removed on Stripe's side.
func detachedCard(ctx context.Context, method, previous stripe.Object) error {
	customer := previous.Text("customer")
	if previous["customer"] == nil {
		customer = method.Text("customer")
	}
	if customer == "" {
		return nil
	}
	rows, err := db.Select[accountRow](ctx, `select `+accountColumns+` from public.billing_accounts account
		where account.stripe_id = ? and account.deleted_at is null limit 1`, customer)
	if err != nil || len(rows) == 0 || rows[0].PmType == nil {
		return err
	}
	saved, err := defaultPaymentMethod(ctx, rows[0].ID)
	if err != nil || saved != "" {
		return err
	}

	return forgetCard(ctx, &rows[0], nil)
}

// savePaymentMethod saves a completed setup's card as the customer's default, detaching
// the old one.
func savePaymentMethod(ctx context.Context, account *accountRow, setupIntent string) error {
	client := stripeClient(ctx)
	setup, err := client.Get(ctx, stripe.Path("/v1/setup_intents", setupIntent), stripe.Params{{Name: "expand", Value: []any{"payment_method"}}})
	if err != nil {
		return err
	}
	method := setup.Object("payment_method")
	if method.Text("id") == "" {
		return nil
	}
	old, err := defaultPaymentMethod(ctx, account.ID)
	if err != nil {
		return err
	}
	customer, err := stripeID(ctx, account.ID)
	if err != nil {
		return err
	}
	if _, err := client.Post(ctx, stripe.Path("/v1/customers", customer), stripe.Params{
		{Name: "invoice_settings", Value: stripe.Params{{Name: "default_payment_method", Value: method.Text("id")}}}}); err != nil {
		return err
	}
	if old != "" && old != method.Text("id") {
		if _, err := client.Post(ctx, stripe.Path("/v1/payment_methods", old, "/detach"), nil); err != nil {
			return err
		}
	}

	card := method.Object("card")
	brand := card.Text("brand")
	if brand == "" {
		brand = method.Text("type")
	}
	if brand == "" {
		brand = cardPayment
	}
	var lastFour, expires *string
	if digits := card.Text("last4"); digits != "" {
		lastFour = &digits
	}
	year, hasYear := card.Whole("exp_year")
	month, hasMonth := card.Whole("exp_month")
	if hasYear && hasMonth {
		text := fmt.Sprintf("%04d-%02d", year, month)
		expires = &text
	}

	return changed(ctx, func(ctx context.Context) error {
		now := laravelNow(ctx)
		if _, err := db.Exec(ctx, `update public.billing_accounts set pm_type = ?, pm_last_four = ?, pm_expires = ?, pm_saved_at = ?, updated_at = ? where id = ?`,
			brand, lastFour, expires, now, now, account.ID); err != nil {
			return err
		}
		if err := audit.Record(ctx, audit.Entry{Action: "billing_account.payment_method_changed", Subject: account.subject(),
			Details: map[string]any{"brand": brand, "last_four": lastFour}}); err != nil {
			return err
		}

		return paymentMethodAdded(ctx, account)
	})
}

// ChargeInvoice is the PHP job of that name: it charges an issued invoice to its
// account's saved card, attempt 1 at issue, 2 on the due date and 3 seven days after.
// Stripe's idempotency key per attempt makes a retry safe. PHP queues one job per
// invoice and attempt at a time (ShouldBeUnique); here a second one waits its turn, and
// finds the attempt made.
type ChargeInvoice struct {
	Invoice int64 `json:"invoice_id"`
	Attempt int   `json:"attempt"`
}

func (ChargeInvoice) JobOptions() queue.Options {
	return queue.Options{Queue: "default", Tries: 3, Backoff: []time.Duration{time.Minute, 10 * time.Minute}, Timeout: time.Minute}
}

// errChargeRunning puts off a job while another makes the same charge.
var errChargeRunning = errors.New("another job is making this charge")

func (j ChargeInvoice) Handle(ctx context.Context) error {
	// Held no longer than the job may run, so a worker that died does not block the retry.
	ran, err := cache.Lock(fmt.Sprintf("billing.charge.%d.%d", j.Invoice, j.Attempt), 65*time.Second).Run(ctx, func(ctx context.Context) error {
		return Charge(ctx, j.Invoice, j.Attempt)
	})
	if err == nil && !ran {
		return errChargeRunning
	}

	return err
}

// Charge charges what is still owed on an issued invoice to the saved card, off-session.
// The pending payment is recorded before Stripe is asked, with the attempt's idempotency
// key, so a charge whose answer is lost still blocks the next attempt and Check with
// Stripe (Reconcile) finds it; a retried job sends the same request again and Stripe
// answers with what it did the first time. A decline answers at once and fails the
// payment. An error is one whose charge may have gone through: the payment stays
// pending, for the job's retry.
func Charge(ctx context.Context, invoiceID int64, attempt int) error {
	found, err := invoicesWhere(ctx, `invoice.id = ?`, invoiceID)
	if err != nil || len(found) == 0 || !config(ctx).PaymentsEnabled() {
		return err
	}
	invoice := found[0]
	account, err := accountByID(ctx, invoice.AccountID, true)
	if err != nil || account == nil || account.PmType == nil {
		return err
	}
	method, err := defaultPaymentMethod(ctx, account.ID)
	if err != nil || method == "" {
		return err
	}

	var payment *paymentRow
	err = changed(ctx, func(ctx context.Context) error {
		payment, err = chargeable(ctx, invoice.ID, attempt)

		return err
	})
	if err != nil || payment == nil {
		return err
	}
	if err := ExpireCheckouts(ctx, invoice.ID); err != nil {
		return err
	}

	customer, err := stripeID(ctx, account.ID)
	if err != nil {
		return err
	}
	intent, err := stripeClient(ctx).PostOnce(ctx, "/v1/payment_intents", stripe.Params{
		{Name: "amount", Value: payment.Amount},
		{Name: "currency", Value: stripeCurrency(ctx)},
		{Name: "customer", Value: customer},
		{Name: "payment_method", Value: method},
		{Name: "off_session", Value: true},
		{Name: "confirm", Value: true},
		{Name: "description", Value: "Invoice " + textOrEmpty(invoice.Number)},
		{Name: "metadata", Value: stripe.Params{{Name: "invoice_uuid", Value: invoice.UUID}, {Name: "method", Value: cardPayment},
			{Name: "attempt", Value: attempt}, {Name: "payment_uuid", Value: payment.UUID}}},
	}, fmt.Sprintf("invoice:%s:%d", invoice.UUID, attempt))
	var refused *stripe.Error
	switch {
	case err == nil:
	case errors.As(err, &refused) && refused.Declined():
		if intent = refused.Body.Object("payment_intent"); intent == nil {
			return err
		}
	case errors.As(err, &refused) && !refused.Unsettled():
		// Refused outright, so nothing was charged: the payment fails with Stripe's reason.
		return failPending(ctx, `payment.id = ?`, payment.ID, refused.Message)
	default:
		return err
	}
	if err := referTo(ctx, payment, intent.Text("id")); err != nil {
		return err
	}

	return applyIntent(ctx, intent)
}

// chargeable is the payment an attempt charges, recorded pending under the invoice's
// lock, or nil when there is nothing to charge. While a payment is pending only this
// attempt's own charge, with its answer lost, is sent again.
func chargeable(ctx context.Context, invoiceID int64, attempt int) (*paymentRow, error) {
	if _, err := db.Select[int64](ctx, `select id from public.billing_invoices where id = ? for update`, invoiceID); err != nil {
		return nil, err
	}
	locked, err := reloaded(ctx, invoiceID)
	if err != nil {
		return nil, err
	}
	pending, err := paymentWhere(ctx, `payment.invoice_id = ? and payment.status = 'pending' order by payment.created_at, payment.id limit 1`, invoiceID)
	if err != nil {
		return nil, err
	}
	if pending != nil {
		if pending.Method == cardPayment && pending.Attempt == attempt && pending.ProviderReference == nil {
			return pending, nil
		}

		return nil, nil
	}
	// Less than Stripe charges is left for an administrator to record (FR-044).
	if locked.Status != "issued" || locked.Outstanding < cardMinimum(ctx) {
		return nil, nil
	}
	tried, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.billing_payments where invoice_id = ? and method = 'card' and attempt = ?)`, invoiceID, attempt)
	if err != nil || tried {
		return nil, err
	}

	return startPayment(ctx, invoiceID, locked.Outstanding, cardPayment, nil, attempt)
}

// failPending fails a payment that is still pending once its row is locked.
func failPending(ctx context.Context, where string, payment int64, reason string) error {
	return changed(ctx, func(ctx context.Context) error {
		locked, err := paymentWhere(ctx, where+` for update`, payment)
		if err != nil || locked == nil || locked.Status != paymentPending {
			return err
		}

		return failPayment(ctx, locked, &reason)
	})
}

// applyIntent applies a PaymentIntent's state to its payment, creating the payment from
// the intent's metadata when Stripe's event comes first. Status only moves forward.
func applyIntent(ctx context.Context, intent stripe.Object) error {
	id := intent.Text("id")
	if id == "" {
		return nil
	}
	status := paymentPending
	switch intent.Text("status") {
	case "succeeded":
		status = paymentSucceeded
	case "requires_payment_method", "canceled":
		status = paymentFailed
	}
	metadata := intent.Object("metadata")

	return changed(ctx, func(ctx context.Context) error {
		payment, err := paymentWhere(ctx, `payment.provider_reference = ? limit 1 for update`, id)
		if err != nil {
			return err
		}
		// A charge recorded before Stripe answered carries the payment's uuid.
		if named := metadata.Text("payment_uuid"); payment == nil && api.IsUUID(named) {
			payment, err = paymentWhere(ctx, `payment.uuid = ?::uuid and payment.provider_reference is null for update`, named)
			if err != nil {
				return err
			}
			if payment != nil {
				if err := referTo(ctx, payment, id); err != nil {
					return err
				}
			}
		}
		if payment == nil {
			// A payment the platform did not start carries no invoice.
			named := metadata.Text("invoice_uuid")
			if !api.IsUUID(named) {
				return nil
			}
			invoices, err := invoicesWhere(ctx, `invoice.uuid = ?::uuid and invoice.status = 'issued'`, named)
			if err != nil || len(invoices) == 0 {
				return err
			}
			method := metadata.Text("method")
			if method != checkoutPayment {
				method = cardPayment
			}
			amount, _ := intent.Whole("amount")
			attempt, _ := metadata.Whole("attempt")
			if payment, err = startPayment(ctx, invoices[0].ID, amount, method, &id, int(attempt)); err != nil {
				return err
			}
		}
		if status == paymentPending || !payment.canMoveTo(status) {
			return nil
		}
		if status == paymentFailed {
			var reason *string
			if text, given := intent.Object("last_payment_error")["message"].(string); given {
				reason = &text
			}

			return failPayment(ctx, payment, reason)
		}
		received, given := intent.Whole("amount_received")
		if !given {
			if received, given = intent.Whole("amount"); !given {
				received = payment.Amount
			}
		}

		return succeedPayment(ctx, payment, received)
	})
}

// paymentInvoice is a payment's invoice, under its lock.
func paymentInvoice(ctx context.Context, payment *paymentRow) (invoiceRow, error) {
	if _, err := db.Select[int64](ctx, `select id from public.billing_invoices where id = ? for update`, payment.InvoiceID); err != nil {
		return invoiceRow{}, err
	}

	return reloaded(ctx, payment.InvoiceID)
}

func succeedPayment(ctx context.Context, payment *paymentRow, received int64) error {
	// What was still owed before this payment. Anything beyond it was paid twice: a
	// Checkout page completed late, or a credit note or payment recorded while this one
	// was pending. It becomes account credit for the next invoice (FR-035, FR-040).
	invoice, err := paymentInvoice(ctx, payment)
	if err != nil {
		return err
	}
	owed, now := invoice.Outstanding, laravelNow(ctx)
	record := func(action string, details map[string]any) error {
		return audit.Record(ctx, audit.Entry{Action: "billing_invoice." + action, Subject: invoiceSubject(invoice), Details: details})
	}

	// A different amount is kept as received and left for an administrator to review.
	if received != payment.Amount {
		if err := record("payment_amount_mismatch", map[string]any{"expected": payment.Amount, "received": received}); err != nil {
			return err
		}
	}
	if _, err := db.Exec(ctx, `update public.billing_payments set status = 'succeeded', amount = ?, failure_reason = null, status_at = ?, updated_at = ? where id = ?`,
		received, now, now, payment.ID); err != nil {
		return err
	}
	if received > owed {
		if _, err := db.Exec(ctx, `insert into public.billing_account_credits (billing_account_id, amount, invoice_id, created_at) values (?, ?, ?, ?)`,
			invoice.AccountID, received-owed, invoice.ID, now); err != nil {
			return err
		}
		if err := record("overpaid", map[string]any{"amount": received - owed, "method": payment.Method}); err != nil {
			return err
		}
	}
	if err := settle(ctx, invoice.ID); err != nil {
		return err
	}
	if err := record("payment_succeeded", map[string]any{"amount": received, "method": payment.Method}); err != nil {
		return err
	}
	_, err = sendNotice(ctx, invoice.AccountID, "receipt", "payment:"+payment.UUID, paymentMail("receipt", invoice, received))

	return err
}

func failPayment(ctx context.Context, payment *paymentRow, reason *string) error {
	invoice, err := paymentInvoice(ctx, payment)
	if err != nil {
		return err
	}
	now := laravelNow(ctx)
	if _, err := db.Exec(ctx, `update public.billing_payments set status = 'failed', failure_reason = ?, status_at = ?, updated_at = ? where id = ?`,
		reason, now, now, payment.ID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.billing_invoices set payment_status = 'failed', updated_at = ?
		where id = ? and payment_status not in ('paid', 'paid_outside', 'credited', 'failed')`, now, invoice.ID); err != nil {
		return err
	}
	if err := audit.Record(ctx, audit.Entry{Action: "billing_invoice.payment_failed", Subject: invoiceSubject(invoice),
		Details: map[string]any{"amount": payment.Amount, "reason": reason}}); err != nil {
		return err
	}
	message := paymentMail("payment_failed", invoice, payment.Amount)
	message.Reason, message.Method = reason, payment.Method
	_, err = sendNotice(ctx, invoice.AccountID, "payment_failed", "payment:"+payment.UUID, message)

	return err
}

// paymentMail is PaymentMail's plain values for an invoice.
func paymentMail(kind string, invoice invoiceRow, amount int64) BillingMail {
	return BillingMail{Kind: kind, AccountUUID: invoice.AccountUUID, AccountName: invoice.AccountName, InvoiceUUID: invoice.UUID,
		InvoiceNumber: textOrEmpty(invoice.Number), Currency: invoice.Currency, Amount: amount}
}

// Reconcile asks Stripe for each pending payment's PaymentIntent and applies what it
// says. A card charge whose answer was lost is looked up by the payment's uuid; once
// Stripe's search has had time to see it, finding none means the card was never charged,
// and the payment fails so the invoice can be paid.
func Reconcile(ctx context.Context, invoiceID int64) error {
	pending, err := db.Select[paymentRow](ctx, `select `+paymentColumns+` from public.billing_payments payment
		where payment.invoice_id = ? and payment.status = 'pending' and payment.method <> 'outside' order by payment.created_at, payment.id`, invoiceID)
	if err != nil {
		return err
	}
	for _, payment := range pending {
		if payment.ProviderReference != nil {
			intent, err := stripeClient(ctx).Get(ctx, stripe.Path("/v1/payment_intents", *payment.ProviderReference), nil)
			if err == nil {
				err = applyIntent(ctx, intent)
			}
			if err != nil {
				return err
			}

			continue
		}
		found, err := stripeClient(ctx).Get(ctx, "/v1/payment_intents/search", stripe.Params{
			{Name: "query", Value: "metadata['payment_uuid']:'" + payment.UUID + "'"}, {Name: "limit", Value: 1}})
		if err != nil {
			return err
		}
		if intents := found.Objects("data"); len(intents) > 0 {
			err = applyIntent(ctx, intents[0])
		} else if payment.CreatedAt.Before(date.Now(ctx).Add(-searchLag)) {
			err = failPending(ctx, `payment.id = ? and payment.provider_reference is null`, payment.ID, "The charge never reached Stripe; the card was not charged.")
		}
		if err != nil {
			return err
		}
	}

	return nil
}

// ExpireCheckouts expires the invoice's Checkout pages still open, so a page left open
// cannot pay it a second time (FR-040). Trouble with Stripe here is reported and leaves
// them to expire on their own. Call it after the change that settled the invoice
// commits (`later`).
func ExpireCheckouts(ctx context.Context, invoiceID int64) error {
	if !config(ctx).PaymentsEnabled() {
		return nil
	}
	found, err := db.Select[struct {
		UUID     string
		Customer *string
	}](ctx, `select invoice.uuid::text as uuid, account.stripe_id as customer from public.billing_invoices invoice
		join public.billing_accounts account on account.id = invoice.billing_account_id where invoice.id = ?`, invoiceID)
	if err != nil || len(found) == 0 || found[0].Customer == nil {
		return err
	}
	client := stripeClient(ctx)
	open, err := client.Get(ctx, "/v1/checkout/sessions", stripe.Params{{Name: "customer", Value: *found[0].Customer}, {Name: "status", Value: "open"}, {Name: "limit", Value: 100}})
	if err != nil {
		laravel.Report(ctx, err)

		return nil
	}
	for _, session := range open.Objects("data") {
		if session.Object("metadata").Text("invoice_uuid") != found[0].UUID {
			continue
		}
		if _, err := client.Post(ctx, stripe.Path("/v1/checkout/sessions", session.Text("id"), "/expire"), nil); err != nil {
			laravel.Report(ctx, err)

			return nil
		}
	}

	return nil
}
