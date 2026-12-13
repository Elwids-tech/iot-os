package adapters

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"time"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/manager"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// A webhook source's signing secrets (spec 041, T065): WebhookController::create and
// ::revoke over WebhookRoutes. A secret is stored encrypted as PHP's `encrypted` cast
// stores it, and the receiver is told the active ones through the adapter manager; when
// it cannot be told, the change stays and SyncWebhookRoute tells it later.

// unconfirmed is WebhookController::unconfirmed's answer.
const unconfirmed = "Saved, but the webhook receiver has not confirmed the change yet. It is retried automatically."

// webhookState is WebhookRoutes::state: what the receiver does with deliveries.
func webhookState(ctx context.Context, a *adapterRow) (string, *php.Object, error) {
	applied, err := appliedDefinition(ctx, a)
	if err != nil {
		return "", nil, err
	}
	var appliedType string
	if applied != nil {
		if appliedSource, isObject := get(applied, "source").(*php.Object); isObject && appliedSource != nil {
			appliedType, _ = get(appliedSource, "type").(string)
		}
	}
	if appliedType == "webhook" {
		if a.Status == "paused" {
			return "paused", applied, nil
		}

		return "running", applied, nil
	}
	if a.sourceType() == "webhook" {
		return "sampling", nil, nil
	}

	return "removed", nil, nil
}

// appliedDefinition is the definition of the revision the adapter runs, or nil.
func appliedDefinition(ctx context.Context, a *adapterRow) (*php.Object, error) {
	if a.Applied == nil {
		return nil, nil
	}
	found, err := db.Select[*string](ctx, `select definition::text from public.device_adapter_revisions where device_adapter_id = ? and uuid = ? limit 1`, a.ID, *a.Applied)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return stored(found[0]), nil
}

// syncWebhook is WebhookRoutes::sync: the receiver told the route's state, how it
// authenticates and its active secrets. A refusal is what PHP's AdapterManager aborts
// with.
func syncWebhook(ctx context.Context, a *adapterRow) (*web.Response, error) {
	if a.IngestID == nil || *a.IngestID == "" {
		return nil, nil
	}
	state, applied, err := webhookState(ctx, a)
	if err != nil {
		return nil, err
	}
	found, refused, err := tenant(ctx, a.OrganizationID)
	if refused != nil || err != nil {
		return refused, err
	}
	payload, err := found.payload(ctx)
	if err != nil {
		return nil, err
	}
	var auth php.Value
	source := a.source()
	if applied != nil {
		if appliedSource, isObject := get(applied, "source").(*php.Object); isObject && appliedSource != nil {
			source = appliedSource
		}
	}
	if source != nil {
		auth = get(source, "auth")
	}
	if auth == nil {
		hmac := php.NewObject()
		hmac.Set("mode", "hmac")
		auth = hmac
	}
	secrets := php.List{}
	if state != "removed" {
		active, err := db.Select[struct {
			UUID      string
			Secret    string
			ExpiresAt *time.Time
		}](ctx, `select uuid::text as uuid, secret, expires_at from public.device_adapter_webhook_secrets
			where device_adapter_id = ? and revoked_at is null and (expires_at is null or expires_at > ?)
			order by created_at, id limit 2`, a.ID, wall(nowIn(ctx)))
		if err != nil {
			return nil, err
		}
		for _, secret := range active {
			value, err := crypt.DecryptString(ctx, secret.Secret)
			if err != nil {
				return nil, err
			}
			told := php.NewObject()
			told.Set("uuid", secret.UUID)
			told.Set("value", value)
			told.Set("expires_at", isoOrNull(secret.ExpiresAt))
			secrets = append(secrets, told)
		}
	}
	body := php.NewObject()
	body.Set("tenant", payload)
	body.Set("adapter_uuid", a.UUID)
	body.Set("ingest_id", *a.IngestID)
	body.Set("state", state)
	body.Set("auth", auth)
	body.Set("secrets", secrets)
	if _, refused, err := manager.Post(ctx, "/webhook", body); refused != nil || err != nil {
		return refused, err
	}
	if state == "removed" {
		now := wall(nowIn(ctx))
		if _, err := db.Exec(ctx, `update public.device_adapter_webhook_secrets set revoked_at = ?, updated_at = ?
			where device_adapter_id = ? and revoked_at is null`, now, now, a.ID); err != nil {
			return nil, err
		}
	}

	return nil, nil
}

// SyncWebhookRoute is the PHP job of that name on the device-adapters queue: the
// receiver told again what a change it did not confirm left.
type SyncWebhookRoute struct {
	Adapter int64 `json:"adapterId"`
}

func (SyncWebhookRoute) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "device-adapters",
		Tries:   5,
		Backoff: []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute},
		Timeout: time.Minute,
	}
}

func (j SyncWebhookRoute) Handle(ctx context.Context) error {
	adapter, err := adapterByID(ctx, j.Adapter)
	if err != nil || adapter == nil {
		return err
	}
	refused, err := syncWebhook(ctx, adapter)
	if err != nil {
		return err
	}
	if refused != nil {
		return errSyncRefused
	}

	return nil
}

var errSyncRefused = errors.New("the webhook receiver did not confirm the change")

// synced answers a change once the receiver was told: what the manager refused with
// 503 becomes PHP's "saved, but not confirmed", the receiver told later.
func synced(ctx context.Context, a *adapterRow) (*web.Response, error) {
	refused, err := syncWebhook(ctx, a)
	if err != nil || refused == nil {
		return nil, err
	}
	if refused.Status != http.StatusServiceUnavailable {
		return refused, nil
	}
	if _, err := queue.OnConnection(settings.From(ctx).AdapterQueueConnection).Dispatch(ctx, SyncWebhookRoute{Adapter: a.ID}); err != nil {
		return nil, err
	}

	return api.Message(http.StatusServiceUnavailable, unconfirmed), nil
}

// CreateWebhookSecret answers POST .../device-adapters/{adapter}/webhook/secrets: a
// generated secret, shown once, or the vendor's signing secret. With one active, the
// new one is a rotation and the old one works for seven more days.
func CreateWebhookSecret(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"label", "required|string|max:80"}, {"value", "nullable|string|min:16|max:512"}}); invalid.Any() {
		return invalid.Response()
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	label := fields.Values["label"].(string)
	vendor, _ := fields.Values["value"].(string)
	given := fields.Values["value"] != nil
	if adapter.sourceType() != "webhook" || adapter.IngestID == nil || *adapter.IngestID == "" {
		return api.Message(http.StatusUnprocessableEntity, "Save the adapter as a webhook source first.")
	}
	mode := "hmac"
	if named := get(get(adapter.source(), "auth"), "mode"); named != nil {
		mode, _ = named.(string)
	}
	if given && mode != "hmac" {
		return api.Message(http.StatusUnprocessableEntity, "Only HMAC signatures can use a secret issued by the vendor.")
	}
	if given && utf8.RuneCountInString(vendor) < 16 {
		return api.Message(http.StatusUnprocessableEntity, "A vendor signing secret needs at least 16 characters.")
	}
	value, origin := vendor, "vendor"
	if !given {
		random := make([]byte, 32)
		if _, err := rand.Read(random); err != nil {
			return web.Fail(err)
		}
		value, origin = base64.RawURLEncoding.EncodeToString(random), "generated"
	}
	sealed, err := crypt.EncryptString(ctx, value)
	if err != nil {
		return web.Fail(err)
	}
	actor := authentication.Current(r).ID
	var created int64
	var createdUUID string
	var rotated, full bool
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.device_adapters where id = ? for update`, adapter.ID); err != nil {
			return err
		}
		now := nowIn(ctx)
		active, err := db.Select[struct {
			ID        int64
			ExpiresAt *time.Time
		}](ctx, `select id, expires_at from public.device_adapter_webhook_secrets
			where device_adapter_id = ? and revoked_at is null and (expires_at is null or expires_at > ?)`, adapter.ID, wall(now))
		if err != nil {
			return err
		}
		if len(active) >= 2 {
			full = true

			return nil
		}
		for _, secret := range active {
			if secret.ExpiresAt == nil {
				if _, err := db.Exec(ctx, `update public.device_adapter_webhook_secrets set expires_at = ?, updated_at = ? where id = ?`,
					wall(now.Add(7*24*time.Hour)), wall(now), secret.ID); err != nil {
					return err
				}
			}
		}
		row, err := db.SelectOne[struct {
			ID   int64
			UUID string
		}](ctx, `insert into public.device_adapter_webhook_secrets (uuid, organization_id, device_adapter_id, label, origin, secret, created_by, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid`,
			adapter.OrganizationID, adapter.ID, label, origin, sealed, actor, wall(now), wall(now))
		created, createdUUID, rotated = row.ID, row.UUID, len(active) > 0

		return err
	})
	if err != nil {
		return web.Fail(err)
	}
	if full {
		return api.Message(http.StatusUnprocessableEntity, "Two secrets are active. Revoke one before creating another.")
	}
	event := "device.adapter.webhook_secret.created"
	if rotated {
		event = "device.adapter.webhook_secret.rotated"
	}
	if err := audit.Record(ctx, audit.Entry{Action: event, Organization: &adapter.OrganizationID, Actor: &actor, SubjectUUID: adapter.UUID,
		Details: map[string]any{"secret_uuid": createdUUID, "label": label, "origin": origin}}); err != nil {
		return web.Fail(err)
	}
	fresh, err := adapterByID(ctx, adapter.ID)
	if err != nil {
		return web.Fail(err)
	}
	if refused, err := synced(ctx, fresh); refused != nil || err != nil {
		if err != nil {
			return web.Fail(err)
		}

		return refused
	}
	views, err := secretViews(ctx, `s.id = ?`, []any{created}, nowIn(ctx))
	if err != nil {
		return web.Fail(err)
	}
	var shown php.Value
	token := ""
	if !given {
		shown = value
	}
	if mode == "url" {
		token = value
	}
	body := php.NewObject()
	body.Set("secret", views[0])
	body.Set("value", shown)
	body.Set("ingest_url", ingestURL(ctx, fresh, token))
	out := php.NewObject()
	out.Set("data", body)

	return answerWith(out).WithStatus(http.StatusCreated).WithHeader("Cache-Control", "no-store, private")
}

// RevokeWebhookSecret answers POST .../webhook/secrets/{secret}/revoke. Revoking one
// already revoked changes nothing but tells the receiver again.
func RevokeWebhookSecret(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	secret, err := db.SelectOne[struct {
		ID        int64
		UUID      string
		Adapter   int64
		Label     string
		RevokedAt *time.Time
	}](ctx, `select id, uuid::text as uuid, device_adapter_id as adapter, label, revoked_at from public.device_adapter_webhook_secrets where id = ?`,
		access.In(ctx).BoundAt("secret").ID)
	if err != nil {
		return web.Fail(err)
	}
	if secret.Adapter != adapter.ID {
		return api.Message(http.StatusNotFound, "")
	}
	if secret.RevokedAt == nil {
		actor := authentication.Current(r).ID
		err := db.Transaction(ctx, func(ctx context.Context) error {
			now := wall(nowIn(ctx))
			if _, err := db.Exec(ctx, `update public.device_adapter_webhook_secrets set revoked_at = ?, updated_at = ? where id = ?`, now, now, secret.ID); err != nil {
				return err
			}

			return audit.Record(ctx, audit.Entry{Action: "device.adapter.webhook_secret.revoked", Organization: &adapter.OrganizationID, Actor: &actor,
				SubjectUUID: adapter.UUID, Details: map[string]any{"secret_uuid": secret.UUID, "label": secret.Label}})
		})
		if err != nil {
			return web.Fail(err)
		}
	}
	fresh, err := adapterByID(ctx, adapter.ID)
	if err != nil {
		return web.Fail(err)
	}
	if refused, err := synced(ctx, fresh); refused != nil || err != nil {
		if err != nil {
			return web.Fail(err)
		}

		return refused
	}

	return web.JSON(map[string]any{"data": map[string]bool{"revoked": true}})
}
