package integrations

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"math"
	"net/http"
	"slices"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// An application's webhook (spec 030): the PHP application's WebhookController. A
// manager points it at an operator-approved HTTPS receiver and is shown its signing
// secret once; the worker (webhookworker.go) then delivers the events the application's
// grant covers, each signed. Every change runs under the application's lock and the
// webhook's revision; retrying a failed delivery names the delivery's retry revision.

const (
	webhookType  = `App\Domain\Integrations\Models\Webhook`
	deliveryType = `App\Domain\Integrations\Models\WebhookDelivery`
	// deliveriesPerPage is the page WebhookController::deliveries paginates by.
	deliveriesPerPage = 25
)

type webhook struct {
	ID             int64
	Application    int64 `db:"integration_application_id"`
	UUID           string
	URL            string `db:"url"`
	Secret         string
	Revision       int64
	GrantRevision  int64 `db:"grant_revision"`
	Enabled        bool
	Cursor         int64
	NextDispatchAt *time.Time `db:"next_dispatch_at"`
	Diagnostic     *string
}

const webhookColumns = `id, integration_application_id, uuid::text as uuid, url, secret, revision, grant_revision, enabled, cursor, next_dispatch_at, diagnostic`

// view is what a manager sees of a webhook: never its secret.
func (h webhook) view() *php.Object {
	out := php.NewObject()
	out.Set("uuid", h.UUID)
	out.Set("url", h.URL)
	out.Set("revision", php.Int(h.Revision))
	out.Set("enabled", h.Enabled)
	if h.Diagnostic == nil {
		out.Set("diagnostic", nil)
	} else {
		out.Set("diagnostic", *h.Diagnostic)
	}
	out.Set("grant_revision", php.Int(h.GrantRevision))

	return out
}

// webhookOf is the application's webhook, locked when asked; none is no error.
func webhookOf(ctx context.Context, application int64, lock bool) (*webhook, error) {
	query := `select ` + webhookColumns + ` from public.integration_webhooks where integration_application_id = ? limit 1`
	if lock {
		query += ` for update`
	}
	rows, err := db.Select[webhook](ctx, query, application)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

var errNoWebhook = refusal{api.Message(http.StatusNotFound, "No query results for model ["+webhookType+"].")}

// WebhookShow answers `GET .../applications/{application}/webhook`.
func WebhookShow(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}

	return showWebhook(r.Context())
}

func showWebhook(ctx context.Context) *web.Response {
	hook, err := webhookOf(ctx, access.In(ctx).Application.ID, false)
	if err != nil {
		return web.Fail(err)
	}
	if hook == nil {
		return runtime.JSON(object("data", nil))
	}

	return runtime.JSON(object("data", hook.view()))
}

// WebhookConfigure answers `PUT .../applications/{application}/webhook`: the webhook
// pointed at a receiver, from the event stream's head, with a new signing secret that
// is shown this once.
func WebhookConfigure(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:0"}, {"url", "required|string|max:2048"}}); invalid.Any() {
		return invalid.Response()
	}
	revision, _ := fields.Get("revision")
	address, _ := fields.Get("url")
	url := rules.String(address)
	if _, err := webhookTarget(ctx, url); err != nil {
		return api.Message(http.StatusUnprocessableEntity, err.Error())
	}
	var saved webhook
	var secret string
	err := db.Transaction(ctx, func(ctx context.Context) error {
		app, err := lockedApplication(ctx, access.In(ctx).Application.ID)
		if err != nil {
			return err
		}
		if app.RevokedAt != nil || !grantsEvents(app) {
			return refusal{api.Message(http.StatusConflict, "Application must grant event and alert access.")}
		}
		hook, err := webhookOf(ctx, app.ID, true)
		if err != nil {
			return err
		}
		current := int64(0)
		if hook != nil {
			current = hook.Revision
		}
		if current != rules.Whole(revision) {
			return refusal{api.Message(http.StatusConflict, "Webhook changed. Reload before saving.")}
		}
		if err := cancelWebhooks(ctx, app.ID, "Webhook was reconfigured."); err != nil {
			return err
		}
		random := make([]byte, 32)
		if _, err := rand.Read(random); err != nil {
			return err
		}
		secret = "whsec_" + hex.EncodeToString(random)
		sealed, err := crypt.EncryptString(ctx, secret)
		if err != nil {
			return err
		}
		head, err := streamHead(ctx, app.OrganizationID)
		if err != nil {
			return err
		}
		at := now(ctx)
		var rows []webhook
		if hook != nil {
			rows, err = db.Select[webhook](ctx, `update public.integration_webhooks set url = ?, secret = ?, enabled = true, grant_revision = ?, revision = ?,
				cursor = ?, diagnostic = null, next_dispatch_at = null, updated_at = ? where id = ? returning `+webhookColumns,
				url, sealed, app.GrantRevision, current+1, head, at, hook.ID)
		} else {
			rows, err = db.Select[webhook](ctx, `insert into public.integration_webhooks (uuid, integration_application_id, url, secret, enabled, grant_revision,
				revision, cursor, diagnostic, next_dispatch_at, created_at, updated_at)
				values (gen_random_uuid(), ?, ?, ?, true, ?, ?, ?, null, null, ?, ?) returning `+webhookColumns,
				app.ID, url, sealed, app.GrantRevision, current+1, head, at, at)
		}
		if err != nil {
			return err
		}
		saved = rows[0]

		return recordWebhook(ctx, "webhook.configured", app.OrganizationID, saved.UUID, map[string]any{"revision": saved.Revision})
	})

	return finish(err, func() *web.Response {
		data := saved.view()
		data.Set("signing_secret", secret)

		return runtime.JSON(object("data", data))
	})
}

// WebhookDisable answers `POST .../webhook/disable`: no more deliveries, and those
// waiting are cancelled.
func WebhookDisable(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	revision, refused := revisionOf(input.JSON(r))
	if refused != nil {
		return refused
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		app, err := lockedApplication(ctx, access.In(ctx).Application.ID)
		if err != nil {
			return err
		}
		hook, err := webhookOf(ctx, app.ID, true)
		if err != nil {
			return err
		}
		if hook == nil {
			return errNoWebhook
		}
		if hook.Revision != revision {
			return refusal{api.Message(http.StatusConflict, "Webhook changed.")}
		}
		if err := cancelWebhooks(ctx, app.ID, "Webhook disabled."); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.integration_webhooks set revision = ?, updated_at = ? where id = ?`, hook.Revision+1, now(ctx), hook.ID); err != nil {
			return err
		}

		return recordWebhook(ctx, "webhook.disabled", app.OrganizationID, hook.UUID, nil)
	})

	return finish(err, func() *web.Response { return showWebhook(ctx) })
}

// WebhookDeliveries answers `GET .../webhook/deliveries`: twenty-five at a time,
// newest first, each with its attempts.
func WebhookDeliveries(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	fields, query := php.NewObject(), api.Query(r)
	if value, sent := query["page"]; sent {
		fields.Set("page", rules.From(value))
	}
	if invalid := rules.Validate(fields, [][2]string{{"page", "sometimes|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	page := int64(1)
	if value, sent := fields.Get("page"); sent {
		page = rules.Whole(value)
	}
	hook, err := webhookOf(ctx, access.In(ctx).Application.ID, false)
	if err != nil {
		return web.Fail(err)
	}
	if hook == nil {
		return errNoWebhook.response
	}
	total, err := db.SelectOne[int64](ctx, `select count(*) from public.integration_webhook_deliveries where integration_webhook_id = ?`, hook.ID)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[struct {
		ID            int64
		UUID          string
		Status        string
		Attempts      int64
		RetryRevision int64 `db:"retry_revision"`
		Diagnostic    *string
		NextAttemptAt time.Time `db:"next_attempt_at"`
		ExpiresAt     time.Time `db:"expires_at"`
		DeliveredAt   *string   `db:"delivered_at"`
	}](ctx, `select id, uuid::text as uuid, status, attempts, retry_revision, diagnostic, next_attempt_at, expires_at, `+asStored("delivered_at")+` as delivered_at
		from public.integration_webhook_deliveries where integration_webhook_id = ? order by id desc limit ? offset ?`,
		hook.ID, deliveriesPerPage, (page-1)*deliveriesPerPage)
	if err != nil {
		return web.Fail(err)
	}
	data := php.List{}
	for _, row := range rows {
		attempts, err := db.Select[struct {
			Attempt    int64
			HTTPStatus *int64 `db:"http_status"`
			Outcome    string
			CreatedAt  string `db:"created_at"`
		}](ctx, `select attempt, http_status, outcome, `+asStored("created_at")+` as created_at
			from public.integration_webhook_attempts where integration_webhook_delivery_id = ? order by attempt`, row.ID)
		if err != nil {
			return web.Fail(err)
		}
		history := php.List{}
		for _, attempt := range attempts {
			item := php.NewObject()
			item.Set("attempt", php.Int(attempt.Attempt))
			if attempt.HTTPStatus == nil {
				item.Set("http_status", nil)
			} else {
				item.Set("http_status", php.Int(*attempt.HTTPStatus))
			}
			item.Set("outcome", attempt.Outcome)
			item.Set("created_at", attempt.CreatedAt)
			history = append(history, item)
		}
		item := php.NewObject()
		item.Set("uuid", row.UUID)
		item.Set("status", row.Status)
		item.Set("attempts", php.Int(row.Attempts))
		item.Set("retry_revision", php.Int(row.RetryRevision))
		item.Set("diagnostic", orNull(row.Diagnostic))
		item.Set("next_attempt_at", api.Stamp(row.NextAttemptAt))
		item.Set("expires_at", api.Stamp(row.ExpiresAt))
		item.Set("delivered_at", orNull(row.DeliveredAt))
		item.Set("history", history)
		data = append(data, item)
	}
	meta := php.NewObject()
	meta.Set("current_page", php.Int(page))
	meta.Set("last_page", php.Int(max(int64(1), int64(math.Ceil(float64(total)/deliveriesPerPage)))))
	meta.Set("total", php.Int(total))
	answer := object("data", data)
	answer.Set("meta", meta)

	return runtime.JSON(answer)
}

// WebhookRetry answers `POST .../webhook/deliveries/{delivery}/retry`: a failed
// delivery tried again, five more times within a day.
func WebhookRetry(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"retry_revision", "required|integer|min:0"}}); invalid.Any() {
		return invalid.Response()
	}
	asked, _ := fields.Get("retry_revision")
	err := db.Transaction(ctx, func(ctx context.Context) error {
		app, err := lockedApplication(ctx, access.In(ctx).Application.ID)
		if err != nil {
			return err
		}
		hook, err := webhookOf(ctx, app.ID, true)
		if err != nil {
			return err
		}
		if hook == nil {
			return errNoWebhook
		}
		if app.RevokedAt != nil || !hook.Enabled || hook.GrantRevision != app.GrantRevision {
			return refusal{api.Message(http.StatusConflict, "Webhook is not active under current grants.")}
		}
		records, err := db.Select[delivery](ctx, `select `+deliveryColumns+` from public.integration_webhook_deliveries
			where integration_webhook_id = ? and uuid = ? limit 1 for update`, hook.ID, r.PathValue("delivery"))
		if err != nil {
			return err
		}
		if len(records) == 0 {
			return refusal{api.Message(http.StatusNotFound, "No query results for model ["+deliveryType+"].")}
		}
		record := records[0]
		if record.Status != "failed" || record.RetryRevision != rules.Whole(asked) || record.WebhookRevision != hook.Revision {
			return refusal{api.Message(http.StatusConflict, "Delivery changed or belongs to an old endpoint revision.")}
		}
		at := now(ctx)
		if _, err := db.Exec(ctx, `update public.integration_webhook_deliveries set status = 'pending', attempt_limit = ?, retry_revision = ?,
			next_attempt_at = ?, expires_at = ?, diagnostic = null, updated_at = ? where id = ?`,
			record.Attempts+5, record.RetryRevision+1, at, at.AddDate(0, 0, 1), at, record.ID); err != nil {
			return err
		}

		return recordWebhook(ctx, "webhook.delivery_retried", app.OrganizationID, record.UUID, map[string]any{"retry_revision": record.RetryRevision + 1})
	})

	return finish(err, func() *web.Response {
		response := runtime.JSON(object("data", object("status", "pending")))
		response.Status = http.StatusAccepted

		return response
	})
}

type delivery struct {
	ID              int64
	UUID            string
	Webhook         int64 `db:"integration_webhook_id"`
	Event           int64 `db:"integration_event_id"`
	WebhookRevision int64 `db:"webhook_revision"`
	Body            string
	Status          string
	Attempts        int64
	AttemptLimit    int64     `db:"attempt_limit"`
	RetryRevision   int64     `db:"retry_revision"`
	NextAttemptAt   time.Time `db:"next_attempt_at"`
	ExpiresAt       time.Time `db:"expires_at"`
}

const deliveryColumns = `id, uuid::text as uuid, integration_webhook_id, integration_event_id, webhook_revision, body, status, attempts, attempt_limit,
	retry_revision, next_attempt_at, expires_at`

// lockedApplication is the application's row, locked.
func lockedApplication(ctx context.Context, id int64) (managed, error) {
	rows, err := db.Select[managed](ctx, `select `+managedColumns+` from public.integration_applications where id = ? for update`, id)
	if err != nil {
		return managed{}, err
	}
	if len(rows) == 0 {
		return managed{}, refusal{api.Message(http.StatusNotFound, "No query results for model ["+applicationType+"].")}
	}

	return rows[0], nil
}

// grantsEvents is whether the application reads both events and alerts, which a
// webhook tells.
func grantsEvents(app managed) bool {
	abilities, _ := php.Decode([]byte(deref(app.Abilities)))
	granted := textsOf(abilities)

	return slices.Contains(granted, "events:read") && slices.Contains(granted, "alerts:read")
}

// recordWebhook is DeviceAudit::record by the person asking, about a webhook or one of
// its deliveries.
func recordWebhook(ctx context.Context, action string, organization int64, subject string, details map[string]any) error {
	actor := access.In(ctx).User.ID

	return audit.Record(ctx, audit.Entry{Action: action, Organization: &organization, Actor: &actor, SubjectUUID: subject, Details: details})
}

// asStored is a time as PDO hands PHP a column no cast reads: PostgreSQL's text for it
// in UTC.
func asStored(column string) string {
	return `case when ` + column + ` is null then null else (` + column + ` at time zone 'UTC')::text || '+00' end`
}

func orNull(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}
