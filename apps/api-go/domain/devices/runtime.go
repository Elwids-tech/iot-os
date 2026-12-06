package devices

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// The device runtime's own routes (the PHP application's RuntimeController): the
// snapshot it reconciles against and the outbox it claims and acknowledges. They are
// outside the public contract; the runtime is their only caller.

// Runtime lets only the device runtime in (AuthenticateDeviceRuntime): the bearer
// token is the deployment's runtime token, which is at least 32 characters. An outbox
// row the path names is looked for first, as the PHP application binds a route's
// records before the route's own middleware runs.
type Runtime struct{}

func (Runtime) Handle(r *web.Request, next web.Next) *web.Response {
	if named := r.PathValue("event"); named != "" {
		found, err := db.SelectOne[bool](r.Context(), `select exists (select 1 from public.device_outbox where uuid = ?)`, named)
		if err != nil {
			return web.Fail(err)
		}
		if !found {
			return api.Message(http.StatusNotFound, "No query results for model ["+php.DeviceOutbox+"] "+named)
		}
	}
	token := settings.From(r.Context()).RuntimeToken
	if len(token) < 32 || subtle.ConstantTimeCompare([]byte(token), []byte(bearer(r.Header.Get("Authorization")))) != 1 {
		return api.Message(http.StatusUnauthorized, "")
	}
	// The runtime's batches are JSON of many small events. PHP counts fields in forms
	// only (max_input_vars) and takes a body up to its post_max_size, so the runtime is
	// held to the same here: a 413 is an answer it gives a report up for.
	limits := r.Limits()
	limits.Fields, limits.Body = web.NoLimit, runtimeBodyLimit
	r.SetLimits(limits)

	return next(r)
}

// runtimeBodyLimit is the PHP build's post_max_size (deploy/docker/api/uploads.ini).
const runtimeBodyLimit = 26 << 20

// bearer is Laravel's Request::bearerToken: what follows the last "Bearer " of the
// header, up to a comma.
func bearer(header string) string {
	at := strings.LastIndex(strings.ToLower(header), "bearer ")
	if at < 0 {
		return ""
	}
	token, _, _ := strings.Cut(header[at+len("bearer "):], ",")

	return token
}

// leaseSeconds is how long a claimed row is the claimer's before another claim may
// take it.
const leaseSeconds = 30

// claimLimit is the most rows one claim takes.
const claimLimit = 100

// ClaimOutbox answers POST /internal/devices/outbox/claim: the oldest rows that are
// neither published nor held by a running lease, each with a new lease. One statement
// takes and stamps them, where the PHP application writes each row in turn.
func ClaimOutbox(r *web.Request) *web.Response {
	now := date.Now(r.Context()).UTC()
	rows, err := db.Select[struct {
		ID         int64
		UUID       string
		Type       string
		Payload    string
		LeaseToken string
	}](r.Context(), `
		with due as (
		    select id from public.device_outbox
		     where published_at is null and (leased_until is null or leased_until < ?)
		     order by id limit ? for update)
		update public.device_outbox claimed
		   set lease_token = gen_random_uuid(), leased_until = ?
		  from due where claimed.id = due.id
		returning claimed.id, claimed.uuid::text as uuid, claimed.type, claimed.payload::text as payload, claimed.lease_token::text as lease_token`,
		now, claimLimit, now.Add(leaseSeconds*time.Second))
	if err != nil {
		return web.Fail(err)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })

	data := make(php.List, len(rows))
	for i, row := range rows {
		// The payload as the PHP application passes it on: decoded and written again.
		payload, _ := php.Decode([]byte(row.Payload))
		claimed := php.NewObject()
		claimed.Set("uuid", row.UUID)
		claimed.Set("type", row.Type)
		claimed.Set("payload", payload)
		claimed.Set("lease_token", row.LeaseToken)
		data[i] = claimed
	}
	answer := php.NewObject()
	answer.Set("data", data)

	return raw(answer)
}

// raw answers with a document written as PHP writes it.
func raw(value php.Value) *web.Response {
	return web.Text(string(php.Encode(value))).WithHeader("Content-Type", "application/json")
}

// leaseToken is the `uuid` rule on a lease token: text in a UUID's shape.
func leaseToken(value any) (string, bool) {
	text, isText := value.(string)

	return text, isText && api.IsUUID(text)
}

// AcknowledgeOne answers POST /internal/devices/outbox/{event}/ack: the row is
// published, by the lease that holds it. A row already published is acknowledged
// whatever the lease.
func AcknowledgeOne(r *web.Request) *web.Response {
	fields := authentication.Fields(r)
	token, valid := leaseToken(fields["lease_token"])
	switch {
	case !authentication.Filled(fields["lease_token"]):
		return api.Refused("lease_token", "The lease token field is required.")
	case !valid:
		return api.Refused("lease_token", "The lease token field must be a valid UUID.")
	}

	named := r.PathValue("event")
	published, err := db.SelectOne[bool](r.Context(), `select published_at is not null from public.device_outbox where uuid = ?`, named)
	if err != nil {
		return web.Fail(err)
	}
	if !published {
		changed, err := publish(r.Context(), named, token)
		if err != nil {
			return web.Fail(err)
		}
		if !changed {
			return api.Message(http.StatusConflict, "This outbox lease is no longer current.")
		}
	}

	return web.JSON(map[string]bool{"ok": true})
}

// publish marks a row published where the lease is the one that holds it.
func publish(ctx context.Context, row, lease string) (bool, error) {
	result, err := db.Exec(ctx, `update public.device_outbox set published_at = ?, leased_until = null
		where uuid = ? and lease_token = ? and published_at is null`, date.Now(ctx).UTC(), row, lease)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()

	return changed > 0, err
}

// acknowledgeLimit is the most rows one request acknowledges: a whole claim.
const acknowledgeLimit = 100

// Acknowledge answers POST /internal/devices/outbox/ack: the rows of one claim, after
// the runtime has applied them (ADR-043). A row is acknowledged by its current lease
// whatever its `leased_until`; one whose lease is no longer current was claimed again
// and is answered as not acknowledged.
func Acknowledge(r *web.Request) *web.Response {
	fields := authentication.Fields(r)
	invalid := &api.Invalid{}

	type row struct{ uuid, lease string }
	var rows []row
	names, items := entries(fields["rows"])
	_, isList := fields["rows"].([]any)
	switch given := fields["rows"]; {
	case !authentication.Filled(given):
		invalid.Add("rows", "The rows field is required.")
	default:
		if !isList {
			invalid.Add("rows", "The rows field must be a list.")
		}
		if text, isText := given.(string); isText && len([]rune(text)) > acknowledgeLimit {
			invalid.Add("rows", "The rows field must not be greater than "+strconv.Itoa(acknowledgeLimit)+" characters.")
		} else if len(items) > acknowledgeLimit {
			invalid.Add("rows", "The rows field must not have more than "+strconv.Itoa(acknowledgeLimit)+" items.")
		}
	}
	// Every row's UUID is judged before any row's lease, as the rules are written.
	rows = make([]row, len(items))
	for _, field := range []string{"uuid", "lease_token"} {
		for i, item := range items {
			var value any
			if object, isObject := item.(map[string]any); isObject {
				value = object[field]
			}
			name := "rows." + names[i] + "." + field
			text, valid := leaseToken(value)
			switch {
			case !authentication.Filled(value):
				invalid.Add(name, "The "+name+" field is required.")
			case !valid:
				invalid.Add(name, "The "+name+" field must be a valid UUID.")
			case field == "uuid":
				rows[i].uuid = text
			default:
				rows[i].lease = text
			}
		}
	}
	if invalid.Any() {
		return invalid.Response()
	}

	type result struct {
		UUID         string `json:"uuid"`
		Acknowledged bool   `json:"acknowledged"`
	}
	results := make([]result, 0, len(rows))
	err := db.Transaction(r, func(ctx context.Context) error {
		for _, row := range rows {
			acknowledged, err := publish(ctx, row.uuid, row.lease)
			if err != nil {
				return err
			}
			if !acknowledged {
				if acknowledged, err = db.SelectOne[bool](ctx, `select exists (
					select 1 from public.device_outbox where uuid = ? and published_at is not null)`, row.uuid); err != nil {
					return err
				}
			}
			results = append(results, result{row.uuid, acknowledged})
		}

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"results": results})
}

// entries is a list's items under their indexes, or an object's under its keys: what
// a rule on `rows.*` meets.
func entries(value any) (names []string, items []any) {
	switch value := value.(type) {
	case []any:
		for i, item := range value {
			names, items = append(names, strconv.Itoa(i)), append(items, item)
		}
	case map[string]any:
		for name := range value {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			items = append(items, value[name])
		}
	}

	return names, items
}

var errUnknownOrganization = errors.New("a device belongs to an organization that is not there")
