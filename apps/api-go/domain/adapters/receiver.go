package adapters

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// What the webhook receiver reports (the PHP application's WebhookController::reports
// and AdapterReports::receiver; spec 020, ADR-022): every ten seconds, for each webhook
// source, the outcomes it counted, the secrets that were used, and a few rejections
// and samples. The receiver keeps a report that failed and sends it again, so each
// part is applied at most once: counts by the report's id, deliveries by theirs, and a
// secret's last use only ever moves forward.
//
// A report is applied whole or not at all, in one transaction, where the PHP
// application writes each part as it goes.

// receiverBodyLimit is the longest report taken.
const receiverBodyLimit = 8 << 20

// keptOfAReport is how many rejections and how many samples of one adapter are kept
// from one report.
const keptOfAReport = 20

// truncatedOver is the size past which the receiver sends only the start of a body.
const truncatedOver = 65536

var receiverRules = [][2]string{
	{"schema_version", "required|in:receiver-report.v1"}, {"report_id", "required|string|max:64"}, {"reports", "present|array|max:1000"},
	{"reports.*.adapter_uuid", "required|uuid"}, {"reports.*.outcomes", "present|array"}, {"reports.*.secrets_used", "present|array"},
	{"reports.*.rejections", "present|array|max:100"}, {"reports.*.samples", "present|array|max:100"},
	{"reports.*.rejections.*.reason", "required|in:unauthenticated,stale_signature,too_large,rate_limited,paused,broker_unavailable,bad_request"},
	{"reports.*.rejections.*.at", "required|date"}, {"reports.*.samples.*.at", "required|date"},
	{"reports.*.samples.*.body_base64", "required|string|max:90000"},
}

// ReceiveReports answers POST /internal/adapters/receiver-reports.
func ReceiveReports(r *web.Request) *web.Response {
	ctx := r.Context()
	configured := settings.From(ctx)
	body, tooLong, err := bodyOf(r, receiverBodyLimit)
	if !configured.Adapters || len(configured.ReceiverToken) < 32 || tooLong {
		return api.Message(http.StatusNotFound, "")
	}
	if err != nil {
		return web.Fail(err)
	}
	if subtle.ConstantTimeCompare([]byte(configured.ReceiverToken), []byte(api.Bearer(r.Header.Get("Authorization")))) != 1 {
		return api.Message(http.StatusUnauthorized, "")
	}
	if invalid := validate(acceptingEmptyBodies(fieldsOf(r, body)), receiverRules); invalid.Any() {
		return invalid.Response()
	}
	fields := fieldsOf(r, body)

	err = db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		report, _ := get(fields, "report_id").(string)
		entries, _ := php.ObjectOf(get(fields, "reports"))
		for _, index := range entries.Keys {
			if err := receive(ctx, report+":"+index, entries.Values[index], now); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// acceptingEmptyBodies fills in, for the rules only, each body a sample sent empty: a
// delivery without one is a delivery, blank text reads as null here, and `required`
// would refuse it and with it the report of every adapter. A sample that leaves the
// body out is still refused.
func acceptingEmptyBodies(fields *php.Object) *php.Object {
	for _, entry := range list(get(fields, "reports")) {
		for _, sample := range list(get(entry, "samples")) {
			if object, isObject := sample.(*php.Object); isObject {
				if body, sent := object.Get("body_base64"); sent && body == nil {
					object.Set("body_base64", "=")
				}
			}
		}
	}

	return fields
}

// receive applies what the receiver says about one adapter. An adapter nobody has, or
// one that takes no webhooks, is passed over.
func receive(ctx context.Context, key string, entry php.Value, now time.Time) error {
	adapters, err := db.Select[reportedAdapter](ctx, `select id, uuid::text as uuid, organization_id, source::text as source, health::text as health,
		poll_state::text as poll_state, applied_revision_uuid::text as applied, desired_revision_uuid::text as desired, adapter_connection_id as connection_id
		from public.device_adapters where uuid = ? and ingest_id is not null limit 1 for update`, get(entry, "adapter_uuid"))
	if err != nil || len(adapters) == 0 {
		return err
	}
	adapter := &adapters[0]
	outcomes := get(entry, "outcomes")
	if err := adapter.count(ctx, key, now, spread(outcomes), now); err != nil {
		return err
	}

	for n, rejection := range first(get(entry, "rejections")) {
		at, err := wallClock(get(rejection, "at"))
		if err != nil {
			return err
		}
		if err := adapter.deliver(ctx, key+":r"+strconv.Itoa(n), now, map[string]any{
			"kind": "rejected", "reason": written(get(rejection, "reason")), "received_at": at, "source_address": written(get(rejection, "address")),
			"path": written(get(rejection, "path")), "content_type": written(get(rejection, "content_type")), "size": whole(get(rejection, "size")),
		}); err != nil {
			return err
		}
	}
	for n, sample := range first(get(entry, "samples")) {
		at, err := wallClock(get(sample, "at"))
		if err != nil {
			return err
		}
		path := or(get(sample, "path"), "")
		request := php.NewObject()
		request.Set("method", "POST")
		request.Set("path", path)
		request.Set("query", or(get(sample, "query"), php.NewObject()))
		request.Set("contentType", get(sample, "content_type"))
		request.Set("headers", or(get(sample, "headers"), php.NewObject()))
		request.Set("deliveryId", get(sample, "delivery_id"))
		input := php.NewObject()
		input.Set("topic", path)
		input.Set("payload_base64", or(get(sample, "body_base64"), ""))
		input.Set("source", "webhook")
		input.Set("received_at", get(sample, "at"))
		input.Set("http", request)
		if size, isNumber := numeric(get(sample, "size")); isNumber && size > truncatedOver {
			input.Set("truncated", true)
		}
		if err := adapter.deliver(ctx, key+":s"+strconv.Itoa(n), now, map[string]any{
			"kind": "sample", "received_at": at, "path": written(path), "content_type": written(get(sample, "content_type")),
			"size": whole(get(sample, "size")), "delivery_id": written(get(sample, "delivery_id")), "input": php.EncodeStored(input, true),
		}); err != nil {
			return err
		}
	}

	// A secret's last use only moves forward. A name that is no secret's, or a time
	// that cannot be read, is passed over.
	if used, isArray := php.ObjectOf(get(entry, "secrets_used")); isArray {
		for _, secret := range used.Keys {
			var at any = now
			if said := used.Values[secret]; said != nil {
				if at, err = wallClock(said); err != nil || at == nil {
					continue
				}
			}
			if !api.IsUUID(secret) {
				continue
			}
			if _, err := db.Exec(ctx, `update public.device_adapter_webhook_secrets set last_used_at = ?, updated_at = ?
				where device_adapter_id = ? and uuid = ? and (last_used_at is null or last_used_at < ?)`, at, now, adapter.ID, secret, at); err != nil {
				return err
			}
		}
	}
	if accepted, isNumber := numeric(get(outcomes, "accepted")); isNumber && accepted > 0 {
		if err := adapter.changeHealth(ctx, now, func(health *php.Object) { health.Set("last_delivery_at", stamp(now)) }); err != nil {
			return err
		}
	}

	return adapter.trim(ctx)
}

// first is the rows of a list that are kept from one report.
func first(rows php.Value) php.List {
	kept := list(rows)
	if len(kept) > keptOfAReport {
		kept = kept[:keptOfAReport]
	}

	return kept
}

// deliver keeps one delivery the receiver saw, once, by its id.
func (a *reportedAdapter) deliver(ctx context.Context, report string, now time.Time, values map[string]any) error {
	_, err := db.Exec(ctx, `insert into public.device_adapter_deliveries
		(uuid, organization_id, device_adapter_id, report_id, kind, reason, source, received_at, source_address, path, content_type, size, delivery_id, input, created_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, 'webhook', ?, ?, ?, ?, ?, ?, ?::json, ?) on conflict do nothing`,
		a.OrganizationID, a.ID, characters(report, 80), values["kind"], values["reason"], values["received_at"], values["source_address"], values["path"],
		values["content_type"], values["size"], values["delivery_id"], values["input"], now)

	return err
}
