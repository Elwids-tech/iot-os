package integrations

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/httpclient"

	"app/support/php"
	"app/support/settings"
)

// The webhook worker (`integrations:webhooks-work`): the PHP application's
// WebhookDispatch, WebhookDestination and WebhookTransport. Each pass takes one step
// for each enabled webhook: it settles which event is next and keeps that delivery,
// body and all, before anything goes over the network, so a crash retries the same
// delivery; then, under the application's lock, it sends it once, signed, and keeps the
// attempt. A receiver that answers 2xx has it; 408, 425, 429, 5xx or no answer is
// tried again after 10, 30, 120 and 600 seconds, up to the delivery's limit and within
// a day; anything else fails it.

// localSink is the Docker-only receiver local verification names.
const localSink = "http://webhook-sink:8080/events"

var (
	errDestination = errors.New("Webhook requires an operator-approved HTTPS host on port 443 without credentials, query or fragment.")
	errUnresolved  = errors.New("Webhook destination did not resolve to permitted IPv4 addresses.")
	errNotPublic   = errors.New("Webhook destination resolves to a non-public address.")
	hostPattern    = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?$`)
	unsafeURL      = regexp.MustCompile(`[\x00-\x20\\]`)
	// Resolve is how a webhook's host is looked up; tests may stand in for DNS.
	Resolve = func(ctx context.Context, host string) ([]string, error) {
		addresses, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
		out := make([]string, 0, len(addresses))
		for _, address := range addresses {
			out = append(out, address.String())
		}

		return out, err
	}
)

// target is where a delivery goes: the host, and the address it was checked at, which
// the connection keeps to.
type target struct {
	host, ip string
	local    bool
}

// webhookTarget is WebhookDestination::target.
func webhookTarget(ctx context.Context, raw string) (target, error) {
	options := settings.From(ctx)
	if options.WebhookLocalSink && raw == localSink {
		return target{host: "webhook-sink", local: true}, nil
	}
	parts, err := url.Parse(raw)
	if err != nil {
		return target{}, errDestination
	}
	host := strings.ToLower(parts.Hostname())
	port := 443
	if text := parts.Port(); text != "" {
		if port, err = strconv.Atoi(text); err != nil {
			return target{}, errDestination
		}
	}
	_, isAddress := netip.ParseAddr(host)
	valid := parts.Scheme == "https" && port == 443 && parts.User == nil && parts.RawQuery == "" && !parts.ForceQuery && parts.Fragment == "" &&
		!strings.Contains(raw, "#") && len(host) >= 1 && len(host) <= 253 && hostPattern.MatchString(host) && strings.Contains(host, ".") &&
		isAddress != nil && !unsafeURL.MatchString(raw)
	if !valid || !slices.Contains(options.WebhookHosts, host) {
		return target{}, errDestination
	}
	addresses, err := Resolve(ctx, host)
	if err != nil || len(addresses) == 0 || len(addresses) > 32 {
		return target{}, errUnresolved
	}
	for _, address := range addresses {
		if !publicIPv4(address) {
			return target{}, errNotPublic
		}
	}

	return target{host: host, ip: addresses[0]}, nil
}

// notPublic are the IPv4 ranges a webhook never reaches: PHP's private and reserved
// ranges, and those WebhookDestination names besides.
var notPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, text := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "0.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "240.0.0.0/4",
		"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4"} {
		out = append(out, netip.MustParsePrefix(text))
	}

	return out
}()

func publicIPv4(text string) bool {
	address, err := netip.ParseAddr(text)
	if err != nil || !address.Is4() {
		return false
	}
	for _, prefix := range notPublic {
		if prefix.Contains(address) {
			return false
		}
	}

	return true
}

// sendWebhook is WebhookTransport::send: the body posted once, signed, to the address
// the host was checked at, with no proxy and no redirect followed. No answer is nil.
func sendWebhook(ctx context.Context, address string, to target, body, id, secret string) *int {
	timestamp := strconv.FormatInt(date.Now(ctx).Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "." + id + "." + body))
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, where string) (net.Conn, error) {
			// The address checked, never a second lookup.
			if !to.local {
				where = net.JoinHostPort(to.ip, "443")
			}

			return dialer.DialContext(ctx, "tcp4", where)
		},
		TLSHandshakeTimeout: 3 * time.Second,
	}
	response, err := httpclient.Transport(transport).
		CheckRedirect(func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }).
		Timeout(5*time.Second).
		Body([]byte(body), "application/json").
		Header("X-Iot-Delivery-Id", id).
		Header("X-Iot-Timestamp", timestamp).
		Header("X-Iot-Signature", "v1="+hex.EncodeToString(mac.Sum(nil))).
		Post(ctx, address)
	if err != nil {
		return nil
	}
	status := response.Status

	return &status
}

// webhookDelays are the waits before each try after the first of a round.
var webhookDelays = []int{10, 30, 120, 600}

// TickWebhook is WebhookDispatch::tick for one webhook.
func TickWebhook(ctx context.Context, id int64) error {
	references, err := db.Select[webhook](ctx, `select `+webhookColumns+` from public.integration_webhooks where id = ?`, id)
	if err != nil || len(references) == 0 {
		return err
	}
	reference := references[0]
	var next string
	err = db.Transaction(ctx, func(ctx context.Context) error {
		app, hook, err := lockedWebhook(ctx, reference)
		if err != nil || hook == nil {
			return err
		}
		if eligible, err := webhookEligible(ctx, app, *hook); err != nil || !eligible {
			return err
		}
		moment := date.Now(ctx)
		if hook.NextDispatchAt != nil && hook.NextDispatchAt.After(moment) {
			return nil
		}
		pending, err := db.Select[string](ctx, `select uuid::text from public.integration_webhook_deliveries
			where integration_webhook_id = ? and status = 'pending' order by id limit 1`, hook.ID)
		if err != nil {
			return err
		}
		if len(pending) > 0 {
			next = pending[0]

			return nil
		}
		head, err := streamHead(ctx, app.OrganizationID)
		if err != nil {
			return err
		}
		scope, args := eventScope(applicationOf(app))
		events, err := db.Select[eventRow](ctx, `select `+eventColumns+` from public.integration_events e
			where `+scope+` and e.organization_id = ? and e.sequence > ? and e.sequence <= ? order by e.sequence limit 1`,
			append(args, app.OrganizationID, hook.Cursor, head)...)
		if err != nil {
			return err
		}
		cursor := head
		if len(events) > 0 {
			cursor = events[0].Sequence
		}
		// Eloquent writes the cursor, and the time it changed, only when it moves.
		if cursor != hook.Cursor {
			if _, err := db.Exec(ctx, `update public.integration_webhooks set cursor = ?, updated_at = ? where id = ?`, cursor, now(ctx), hook.ID); err != nil {
				return err
			}
		}
		if len(events) == 0 {
			return nil
		}
		envelope, err := events[0].envelope()
		if err != nil {
			return err
		}
		body := php.EncodeStored(envelope, true)
		at := now(ctx)
		if _, err := db.Exec(ctx, `insert into public.integration_webhook_deliveries (uuid, integration_webhook_id, integration_event_id, webhook_revision, body,
			next_attempt_at, expires_at, created_at, updated_at) values (gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, ?)
			on conflict (integration_webhook_id, integration_event_id) do nothing`,
			hook.ID, events[0].ID, hook.Revision, body, at, at.AddDate(0, 0, 1), at, at); err != nil {
			return err
		}
		next, err = db.SelectOne[string](ctx, `select uuid::text from public.integration_webhook_deliveries where integration_webhook_id = ? and integration_event_id = ?`,
			hook.ID, events[0].ID)

		return err
	})
	if err != nil || next == "" {
		return err
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		app, hook, err := lockedWebhook(ctx, reference)
		if err != nil || hook == nil {
			return err
		}
		records, err := db.Select[delivery](ctx, `select `+deliveryColumns+` from public.integration_webhook_deliveries where uuid = ? limit 1 for update`, next)
		if err != nil || len(records) == 0 || records[0].Status != "pending" {
			return err
		}
		record := records[0]
		if eligible, err := webhookEligible(ctx, app, *hook); err != nil || !eligible {
			return err
		}
		finish := func(status, diagnostic string) error {
			_, err := db.Exec(ctx, `update public.integration_webhook_deliveries set status = ?, diagnostic = ?, updated_at = ? where id = ?`, status, diagnostic, now(ctx), record.ID)

			return err
		}
		scope, args := eventScope(applicationOf(app))
		granted, err := db.Select[int64](ctx, `select e.id from public.integration_events e where `+scope+` and e.id = ?`, append(args, record.Event)...)
		if err != nil {
			return err
		}
		if record.WebhookRevision != hook.Revision || len(granted) == 0 {
			return finish("cancelled", "Endpoint or device grant changed.")
		}
		moment := date.Now(ctx)
		if record.ExpiresAt.Before(moment) {
			return finish("failed", "Retry deadline expired.")
		}
		if record.NextAttemptAt.After(moment) || (hook.NextDispatchAt != nil && hook.NextDispatchAt.After(moment)) {
			return nil
		}
		to, err := webhookTarget(ctx, hook.URL)
		// A lookup that fails may pass, so it spends a try as no answer does. Only a
		// destination that is not permitted stops the webhook.
		unresolved := errors.Is(err, errUnresolved)
		if err != nil && !unresolved {
			if err := finish("failed", "Destination is no longer permitted."); err != nil {
				return err
			}
			_, err := db.Exec(ctx, `update public.integration_webhooks set enabled = false, diagnostic = ?, updated_at = ? where id = ?`,
				"Destination is no longer permitted.", now(ctx), hook.ID)

			return err
		}
		secret, err := crypt.DecryptString(ctx, hook.Secret)
		if err != nil {
			return err
		}
		// The application stays locked through the bounded send: a revocation waits for
		// it, then stops every later one.
		var status *int
		if !unresolved {
			status = sendWebhook(ctx, hook.URL, to, record.Body, record.UUID, secret)
		}
		attempts := record.Attempts + 1
		success := status != nil && *status >= 200 && *status < 300
		retryable := status == nil || slices.Contains([]int{408, 425, 429}, *status) || *status >= 500
		outcome, state := "unconfirmed", "failed"
		switch {
		case success:
			outcome, state = "accepted", "delivered"
		case retryable && attempts < record.AttemptLimit:
			state = "pending"
		}
		if unresolved {
			outcome = "unsent"
		}
		at := now(ctx)
		delay := webhookDelays[max(0, min(int(attempts-(record.AttemptLimit-5)-1), 3))]
		var delivered *time.Time
		var diagnostic *string
		if success {
			delivered = &at
		} else {
			text := "Receiver did not confirm delivery; outcome may be uncertain."
			// The text stands for the delivery, not this try: one that was sent before may
			// have arrived.
			if unresolved {
				sent, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.integration_webhook_attempts
					where integration_webhook_delivery_id = ? and outcome <> 'unsent')`, record.ID)
				if err != nil {
					return err
				}
				if !sent {
					text = "The host name did not resolve, so nothing was sent."
				}
			}
			diagnostic = &text
		}
		if _, err := db.Exec(ctx, `update public.integration_webhook_deliveries set status = ?, attempts = ?, next_attempt_at = ?, delivered_at = ?,
			diagnostic = ?, updated_at = ? where id = ?`, state, attempts, at.Add(time.Duration(delay)*time.Second), delivered, diagnostic, at, record.ID); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.integration_webhook_attempts (integration_webhook_delivery_id, attempt, http_status, outcome, created_at)
			values (?, ?, ?, ?, ?)`, record.ID, attempts, status, outcome, at); err != nil {
			return err
		}
		_, err = db.Exec(ctx, `update public.integration_webhooks set next_dispatch_at = ?, updated_at = ? where id = ?`, at.Add(time.Second), at, hook.ID)

		return err
	})
}

// lockedWebhook locks the webhook's application, then the webhook; either gone is nil.
func lockedWebhook(ctx context.Context, reference webhook) (managed, *webhook, error) {
	apps, err := db.Select[managed](ctx, `select `+managedColumns+` from public.integration_applications where id = ? for update`, reference.Application)
	if err != nil || len(apps) == 0 {
		return managed{}, nil, err
	}
	hooks, err := db.Select[webhook](ctx, `select `+webhookColumns+` from public.integration_webhooks where id = ? for update`, reference.ID)
	if err != nil || len(hooks) == 0 {
		return managed{}, nil, err
	}

	return apps[0], &hooks[0], nil
}

// webhookEligible is WebhookDispatch::eligible: an enabled webhook of an application
// that still grants what it did; when that changed, its webhook stops.
func webhookEligible(ctx context.Context, app managed, hook webhook) (bool, error) {
	if !hook.Enabled {
		return false, nil
	}
	exists, err := db.Select[int64](ctx, `select id from public.organizations where id = ?`, app.OrganizationID)
	if err != nil {
		return false, err
	}
	if app.RevokedAt != nil || app.GrantRevision != hook.GrantRevision || !grantsEvents(app) || len(exists) == 0 {
		return false, cancelWebhooks(ctx, app.ID, "Application access changed.")
	}

	return true, nil
}

// applicationOf is the grant an application's row holds.
func applicationOf(app managed) *Application {
	devices, _ := php.Decode([]byte(deref(app.DeviceUUIDs)))
	entities, _ := php.Decode([]byte(deref(app.EntityUUIDs)))
	abilities, _ := php.Decode([]byte(deref(app.Abilities)))

	return &Application{ID: app.ID, UUID: app.UUID, OrganizationID: app.OrganizationID, Abilities: textsOf(abilities),
		DeviceUUIDs: textsOf(devices), EntityUUIDs: textsOf(entities), GrantRevision: app.GrantRevision}
}

// WorkWebhooks is one pass of the worker over the enabled webhooks, fifty at a time,
// from after the last it took; it answers the last, or 0 when it reached the end.
func WorkWebhooks(ctx context.Context, after int64, report func(error)) (int64, error) {
	ids, err := db.Select[int64](ctx, `select id from public.integration_webhooks where enabled and id > ? order by id limit 50`, after)
	if err != nil {
		return after, err
	}
	last := after
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if err := TickWebhook(ctx, id); err != nil {
			report(err)
		}
		last = id
	}
	if len(ids) < 50 {
		last = 0
	}

	return last, nil
}
