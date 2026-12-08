package integrations

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// The event feed (spec 030, ADR-032): an organization's journal of what happened to the
// devices an application may see, read a page at a time after a cursor. The cursor is
// sealed with the application key, as EventController seals it, so a cursor the PHP
// application gave keeps working here and the other way round. It names the application,
// its organization and the revision of its grant, and the last sequence the application
// has passed: a grant that changed since makes the application start again from a fresh
// checkpoint.

const eventsPerPage = 100

// EventCheckpoint answers `GET /integration/v1/organizations/{organization}/events/checkpoint`:
// a cursor at the head of the journal, so an application that has just read the current
// state starts after it.
func EventCheckpoint(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	head, err := streamHead(ctx, application.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	cursor, err := sealCursor(ctx, application, head)
	if err != nil {
		return web.Fail(err)
	}
	answer := php.NewObject()
	answer.Set("cursor", cursor)

	return runtime.JSON(answer)
}

// Events answers `GET /integration/v1/organizations/{organization}/events`: the events
// after a cursor (from the start without one) that the grant covers now, up to `limit`
// (100). The next cursor passes the events the grant does not cover too.
func Events(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	fields, query := php.NewObject(), api.Query(r)
	for _, name := range []string{"cursor", "limit"} {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}
	if invalid := rules.Validate(fields, [][2]string{{"cursor", "sometimes|nullable|string|max:4096"}, {"limit", "sometimes|integer|min:1|max:100"}}); invalid.Any() {
		return invalid.Response()
	}
	head, err := streamHead(ctx, application.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	var after int64
	if value, sent := fields.Get("cursor"); sent && value != nil {
		position, refused := openCursor(ctx, application, rules.String(value))
		if refused != nil {
			return refused
		}
		after = position
	}
	if after > head {
		return api.Message(http.StatusConflict, "Event history changed. Rebuild the projection from a fresh checkpoint.")
	}
	limit := eventsPerPage
	if value, sent := fields.Get("limit"); sent {
		limit = int(rules.Whole(value))
	}

	scope, args := eventScope(application)
	rows, err := db.Select[eventRow](ctx, `select `+eventColumns+` from public.integration_events e
		where `+scope+` and e.sequence > ? and e.sequence <= ?
		order by e.sequence limit ?`, append(args, after, head, limit+1)...)
	if err != nil {
		return web.Fail(err)
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	data := php.List{}
	for _, row := range rows {
		event, err := row.envelope()
		if err != nil {
			return web.Fail(err)
		}
		data = append(data, event)
	}
	// Past the events the grant does not cover too; a grant that changes makes this
	// cursor refused.
	next := head
	if more {
		next = rows[len(rows)-1].Sequence
	}
	cursor, err := sealCursor(ctx, application, next)
	if err != nil {
		return web.Fail(err)
	}
	answer := php.NewObject()
	answer.Set("data", data)
	answer.Set("next_cursor", cursor)
	answer.Set("has_more", more)

	return runtime.JSON(answer)
}

// eventScope is ApplicationGrant::eventQuery over `integration_events e`: the
// organization's events of the devices the grant covers, an alert's only where the
// grant may see the alert.
func eventScope(application *Application) (string, []any) {
	granted, args := grant(application)
	seen, seenArgs := seenCondition(application)

	return `e.organization_id = ?
			and e.device_uuid in (select d.uuid from public.devices d where ` + granted + `)
			and not exists (select 1 from public.automation_alerts a where a.uuid = e.resource_uuid and a.kind = 'workflow' and not ` + seen + `)`,
		append(append([]any{application.OrganizationID}, args...), seenArgs...)
}

type eventRow struct {
	ID                     int64
	UUID                   string
	Sequence               int64
	Type                   string
	OccurredAt, RecordedAt time.Time
	Snapshot               string
}

const eventColumns = `e.id, e.uuid::text as uuid, e.sequence, e.type, e.occurred_at, e.recorded_at, e.snapshot::text as snapshot`

// envelope is an event as the feed and a webhook tell it.
func (row eventRow) envelope() (*php.Object, error) {
	snapshot, decoded := php.Decode([]byte(row.Snapshot))
	if !decoded {
		return nil, errUnreadableSnapshot
	}
	event := php.NewObject()
	event.Set("id", row.UUID)
	event.Set("schema_version", "integration-event.v1")
	event.Set("type", row.Type)
	event.Set("occurred_at", iso(row.OccurredAt))
	event.Set("recorded_at", iso(row.RecordedAt))
	event.Set("data", snapshot)

	return event, nil
}

type eventError string

func (e eventError) Error() string { return string(e) }

const errUnreadableSnapshot = eventError("an integration event's snapshot is not JSON")

// streamHead is the organization's last committed sequence, 0 before its first event.
func streamHead(ctx context.Context, organization int64) (int64, error) {
	rows, err := db.Select[struct{ Sequence int64 }](ctx, `select sequence from public.integration_streams where organization_id = ?`, organization)
	if err != nil || len(rows) == 0 {
		return 0, err
	}

	return rows[0].Sequence, nil
}

// sealCursor is EventController::cursor: the position, encrypted as Crypt::encryptString
// encrypts it.
func sealCursor(ctx context.Context, application *Application, after int64) (string, error) {
	value := php.NewObject()
	value.Set("version", php.Int(1))
	value.Set("application", application.UUID)
	value.Set("organization", php.Int(application.OrganizationID))
	value.Set("grant_revision", php.Int(application.GrantRevision))
	value.Set("after", php.Int(after))

	return crypt.EncryptString(ctx, string(php.Encode(value)))
}

// openCursor is EventController::position: the sequence a cursor holds, or the refusal
// PHP gives for one that is not this application's, not readable, or from before its
// grant changed.
func openCursor(ctx context.Context, application *Application, cursor string) (int64, *web.Response) {
	invalid := api.Message(http.StatusUnprocessableEntity, "Invalid event cursor.")
	plain, err := crypt.DecryptString(ctx, cursor)
	if err != nil {
		return 0, invalid
	}
	decoded, ok := php.Decode([]byte(plain))
	if !ok {
		return 0, invalid
	}
	// Only an object holds the fields; a list or a scalar holds none, and is refused.
	field := func(name string) php.Value {
		if object, isObject := decoded.(*php.Object); isObject {
			value, _ := object.Get(name)

			return value
		}

		return nil
	}
	version, isInt := field("version").(php.Int)
	after, whole := field("after").(php.Int)
	if !isInt || version != 1 || !whole || after < 0 {
		return 0, invalid
	}
	uuid, isText := field("application").(string)
	organization, isWhole := field("organization").(php.Int)
	if !isText || uuid != application.UUID || !isWhole || int64(organization) != application.OrganizationID {
		return 0, api.Message(http.StatusUnprocessableEntity, "Cursor belongs to a different application.")
	}
	if revision, isWhole := field("grant_revision").(php.Int); !isWhole || int64(revision) != application.GrantRevision {
		return 0, api.Message(http.StatusConflict, "Application grants changed. Rebuild the projection from a fresh checkpoint.")
	}

	return int64(after), nil
}

// iso is Carbon's toIso8601String in the application's time zone, UTC.
func iso(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05-07:00")
}
