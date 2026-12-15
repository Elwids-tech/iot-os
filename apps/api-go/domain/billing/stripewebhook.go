package billing

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/stripe"
)

// cashierHandled are the events Cashier has a handler for, which the PHP application
// switches off: it answers them "Webhook Handled", and any other with an empty body.
var cashierHandled = map[string]bool{
	"customer.subscription.created": true, "customer.subscription.updated": true, "customer.subscription.deleted": true,
	"customer.updated": true, "customer.deleted": true, "payment_method.automatically_updated": true,
	"invoice.payment_action_required": true, "invoice.payment_succeeded": true,
}

// StripeWebhook takes Stripe's signed events (`stripe.webhook`, spec 029 FR-041): 403
// for one whose `Stripe-Signature` does not hold, 404 while payments are off. An event
// that cannot be applied, such as when Stripe does not answer, fails and is kept
// nowhere, so Stripe sends it again.
func StripeWebhook(r *web.Request) *web.Response {
	settings := config(r)
	payload, err := io.ReadAll(r.Body)
	if err != nil {
		return web.Fail(err)
	}
	if settings.StripeWebhookSecret != "" {
		tolerance := time.Duration(settings.StripeWebhookTolerance) * time.Second
		if err := stripe.Verify(payload, r.Header.Get("Stripe-Signature"), settings.StripeWebhookSecret, tolerance, date.Now(r)); err != nil {
			return api.Message(http.StatusForbidden, err.Error())
		}
	}
	if !settings.PaymentsEnabled() {
		return api.Message(http.StatusNotFound, "")
	}
	var event stripe.Object
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if err := decoder.Decode(&event); err != nil {
		return web.Fail(err)
	}
	if err := stripeEvent(r, event); err != nil {
		return web.Fail(err)
	}
	answer := ""
	if cashierHandled[event.Text("type")] {
		answer = "Webhook Handled"
	}

	return web.Text(answer).WithHeader("Content-Type", "text/html; charset=utf-8")
}

// stripeEvent is the StripeEvents listener: each event id goes into
// `billing_provider_events` first and is acted on only when it was new, in the same
// transaction, so a replayed or duplicated event changes nothing. Other types are
// ignored.
func stripeEvent(ctx context.Context, event stripe.Object) error {
	id, isText := event["id"].(string)
	data := event.Object("data")
	object := data.Object("object")
	var apply func(ctx context.Context) error
	switch event.Text("type") {
	case "checkout.session.completed":
		apply = func(ctx context.Context) error { return completedCheckout(ctx, object) }
	case "payment_intent.succeeded", "payment_intent.payment_failed":
		apply = func(ctx context.Context) error { return applyIntent(ctx, object) }
	case "payment_method.detached":
		apply = func(ctx context.Context) error { return detachedCard(ctx, object, data.Object("previous_attributes")) }
	}
	if apply == nil || !isText {
		return nil
	}

	return changed(ctx, func(ctx context.Context) error {
		result, err := db.Exec(ctx, `insert into public.billing_provider_events (provider_event_id, type, received_at) values (?, ?, ?) on conflict do nothing`,
			id, event.Text("type"), laravelNow(ctx))
		if err != nil {
			return err
		}
		if inserted, err := result.RowsAffected(); err != nil || inserted == 0 {
			return err
		}

		return apply(ctx)
	})
}
