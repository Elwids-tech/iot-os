package devices

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/input"
	"app/support/outbox"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// What the platform's own monitoring reports (MonitoringIngestController): alerts
// Alertmanager sends, the host watchdog's, and the operator's watchdog settings the
// watchdog reads. All three ask for the deployment's ingest token.

// ingestAllowed checks the bearer against the ingest token, which must have 32
// characters or more.
func ingestAllowed(r *web.Request) bool {
	token := settings.From(r.Context()).IngestToken

	return len(token) >= 32 && subtle.ConstantTimeCompare([]byte(token), []byte(api.Bearer(r.Header.Get("Authorization")))) == 1
}

// ingestFields is what Laravel validates: the JSON body, then the query for any name
// the body does not have.
func ingestFields(r *web.Request) *php.Object {
	fields := input.JSON(r)
	for name, value := range api.Query(r) {
		if _, given := fields.Get(name); !given {
			fields.Set(name, rules.From(value))
		}
	}

	return fields
}

var alertmanagerRules = [][2]string{
	{"alerts", "required|array|max:100"}, {"alerts.*.status", "required|in:firing,resolved"},
	{"alerts.*.fingerprint", "required|string|max:128"}, {"alerts.*.startsAt", "required|date"},
	{"alerts.*.endsAt", "sometimes|date"}, {"alerts.*.labels", "required|array"},
	{"alerts.*.labels.alertname", "required|string|max:255"}, {"alerts.*.annotations", "sometimes|array"},
	{"alerts.*.annotations.summary", "sometimes|string|max:4000"},
	{"alerts.*.annotations.description", "sometimes|string|max:8000"},
	{"alerts.*.labels.severity", "sometimes|string|max:20"},
	{"alerts.*.labels.service", "sometimes|string|max:255"},
	{"alerts.*.labels.environment", "sometimes|string|max:255"},
}

// keptLabels are the labels an alert keeps, in the order of their rules.
var keptLabels = []string{"alertname", "severity", "service", "environment"}

// Alertmanager answers POST /internal/notifications/alertmanager: each alert is an
// envelope of the service's incident, emailed to the operator when their settings ask.
func Alertmanager(r *web.Request) *web.Response {
	if !ingestAllowed(r) {
		return api.Message(http.StatusUnauthorized, "")
	}
	ctx := r.Context()
	fields := ingestFields(r)
	if invalid := rules.ValidateAt(date.Now(ctx), fields, alertmanagerRules); invalid.Any() {
		return invalid.Response()
	}
	alerts, _ := php.ObjectOf(field(fields, "alerts"))
	for _, key := range alerts.Keys {
		alert, _ := php.ObjectOf(alerts.Values[key])
		if err := db.Transaction(ctx, func(ctx context.Context) error { return ingestAlert(ctx, alert) }); err != nil {
			return web.Fail(err)
		}
	}

	return web.JSON(map[string]any{"accepted": len(alerts.Keys)})
}

func ingestAlert(ctx context.Context, alert *php.Object) error {
	given, _ := php.ObjectOf(field(alert, "labels"))
	// Laravel's validated input lists them in the order of the rules.
	labels := php.NewObject()
	for _, kept := range keptLabels {
		if value, found := given.Get(kept); found {
			labels.Set(kept, value)
		}
	}
	text := func(object *php.Object, key string) (string, bool) {
		value, found := object.Get(key)
		written, isText := value.(string)

		return written, found && isText
	}
	status, _ := text(alert, "status")
	fingerprint, _ := text(alert, "fingerprint")
	startsAt, _ := text(alert, "startsAt")
	incident := fingerprint + ":" + startsAt
	severity := "warning"
	if level, _ := text(labels, "severity"); level == "critical" || level == "warning" || level == "info" {
		severity = level
	}
	title, _ := text(labels, "alertname")
	summary := "Service monitoring alert."
	if annotations, isArray := php.ObjectOf(field(alert, "annotations")); isArray {
		if description, found := text(annotations, "description"); found {
			summary = description
		} else if short, found := text(annotations, "summary"); found {
			summary = short
		}
	}
	occurred := wallTime(startsAt)
	if status == "resolved" {
		occurred = date.Now(ctx).UTC().Format("2006-01-02 15:04:05")
		if endsAt, found := text(alert, "endsAt"); found {
			occurred = wallTime(endsAt)
		}
	}
	optional := func(key string) *string {
		if written, found := text(labels, key); found {
			return &written
		}

		return nil
	}
	n := notice{source: "service", event: incident + ":" + status, incident: incident, severity: severity, status: status, title: title, summary: summary,
		service: optional("service"), environment: optional("environment"), labels: labels, occurred: occurred}

	return recordAndEmail(ctx, n, true)
}

// wallTime is a time as Eloquent stores one it was given as text: the clock as written,
// in its own offset, without the zone.
func wallTime(text string) string {
	at, ok := rules.ParseTime(text)
	if !ok {
		return text
	}

	return at.Format("2006-01-02 15:04:05")
}

var watchdogRules = [][2]string{
	{"event_id", "required|string|max:128"}, {"incident_id", "required|string|max:128"},
	{"status", "required|in:firing,resolved"}, {"occurred_at", "required|date"}, {"summary", "required|string|max:8000"},
}

// Watchdog answers POST /internal/notifications/watchdog: the application host's
// watchdog, critical while it fires. It sends no email; the watchdog emails itself.
func Watchdog(r *web.Request) *web.Response {
	if !ingestAllowed(r) {
		return api.Message(http.StatusUnauthorized, "")
	}
	ctx := r.Context()
	fields := ingestFields(r)
	if invalid := rules.ValidateAt(date.Now(ctx), fields, watchdogRules); invalid.Any() {
		return invalid.Response()
	}
	value := func(key string) string { written, _ := field(fields, key).(string); return written }
	service, environment := "application-host", "staging"
	n := notice{source: "watchdog", event: value("event_id"), incident: value("incident_id"), status: value("status"), severity: "critical",
		title: "Application host watchdog", summary: value("summary"), service: &service, environment: &environment, occurred: wallTime(value("occurred_at"))}
	if err := db.Transaction(ctx, func(ctx context.Context) error { return recordAndEmail(ctx, n, false) }); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"accepted": true})
}

// WatchdogPreferences answers GET /internal/notifications/watchdog-preferences: whether
// the operator wants the watchdog's emails, and at which levels.
func WatchdogPreferences(r *web.Request) *web.Response {
	if !ingestAllowed(r) {
		return api.Message(http.StatusUnauthorized, "")
	}
	ctx := r.Context()
	enabled := false
	var grid php.Value = offLevels()
	operator, err := operatorOf(ctx)
	if err != nil {
		return web.Fail(err)
	}
	if operator != 0 {
		row, err := preferencesOf(ctx, operator, false)
		if err != nil {
			return web.Fail(err)
		}
		view := emailPreferencesOf(row)
		enabled = view.emailEnabled
		if sources, isArray := php.ObjectOf(view.grid); isArray {
			if watchdog, found := sources.Get("watchdog"); found && watchdog != nil {
				grid = watchdog
			}
		}
	}
	answer := php.NewObject()
	answer.Set("email_enabled", enabled)
	answer.Set("grid", grid)

	return web.JSON(json.RawMessage(php.Encode(answer)))
}

// offLevels is every level switched off.
func offLevels() *php.Object {
	levels := php.NewObject()
	for _, level := range notificationLevels {
		levels.Set(level, false)
	}

	return levels
}

// operatorOf is Preferences::operator: the super administrator the operator address
// names, or 0.
func operatorOf(ctx context.Context) (int64, error) {
	email := settings.From(ctx).OperatorEmail
	if email == "" {
		return 0, nil
	}
	found, err := db.Select[int64](ctx, `select id from public.users where email = ? and is_super_admin limit 1`, email)
	if err != nil || len(found) == 0 {
		return 0, err
	}

	return found[0], nil
}

// operatorAllows is Preferences::allows: email on, and the source's level ticked.
func operatorAllows(ctx context.Context, user int64, source, level string) (bool, error) {
	row, err := preferencesOf(ctx, user, false)
	if err != nil {
		return false, err
	}
	view := emailPreferencesOf(row)
	if !view.emailEnabled {
		return false, nil
	}
	sources, _ := php.ObjectOf(view.grid)
	levels, _ := php.ObjectOf(field(sources, source))
	if levels == nil {
		return false, nil
	}
	ticked, _ := levels.Get(level)

	return rules.Truthy(ticked), nil
}

// recordAndEmail is EventRecorder::record: the envelope, then, for a new one that the
// operator's settings ask for, an email queued on the alerts queue. A firing envelope
// after its recovery is never emailed.
func recordAndEmail(ctx context.Context, n notice, email bool) error {
	now := date.Now(ctx)
	event, err := recordEvent(ctx, n, now)
	if err != nil || !email || !event.Created || (n.status == "firing" && !event.Active) {
		return err
	}
	operator, err := operatorOf(ctx)
	if err != nil || operator == 0 {
		return err
	}
	level := n.severity
	if n.status == "resolved" {
		level = "recovery"
	}
	if allowed, err := operatorAllows(ctx, operator, n.source, level); err != nil || !allowed {
		return err
	}
	at := now.UTC().Format("2006-01-02 15:04:05")
	ids, err := db.Select[int64](ctx, `insert into public.notification_email_deliveries (notification_event_id, user_id, status, created_at, updated_at)
		values (?, ?, 'pending', ?::timestamp, ?::timestamp) returning id`, event.ID, operator, at, at)
	if err != nil {
		return err
	}

	return outbox.Dispatch(ctx, DeliverNotificationEmail{Delivery: ids[0]})
}

// DeliverNotificationEmail is the PHP job of that name on the alerts queue: one event
// emailed to the operator, unless they may no longer have it.
type DeliverNotificationEmail struct {
	Delivery int64 `json:"deliveryId"`
}

func (DeliverNotificationEmail) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "alerts",
		Tries:   3,
		Backoff: []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute},
		Timeout: 30 * time.Second,
	}
}

func (j DeliverNotificationEmail) Handle(ctx context.Context) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		type deliveryRow struct {
			ID                  int64
			NotificationEventID int64
			UserID              int64
			Status              *string
		}
		found, err := db.Select[deliveryRow](ctx, `select id, notification_event_id, user_id, status from public.notification_email_deliveries where id = ? for update`, j.Delivery)
		if err != nil || len(found) == 0 || found[0].Status == nil || *found[0].Status != "pending" {
			return err
		}
		d := found[0]
		type eventRow struct {
			Source, Severity, Status, Title, Summary string
			Active                                   *bool
		}
		events, err := db.Select[eventRow](ctx, `select source, severity, status, title, summary, active from public.notification_events where id = ?`, d.NotificationEventID)
		if err != nil {
			return err
		}
		if len(events) == 0 {
			return errNoEvent
		}
		event := events[0]
		type userRow struct {
			Email    string
			Super    bool
			Verified bool
		}
		users, err := db.Select[userRow](ctx, `select email, is_super_admin as super, email_verified_at is not null as verified from public.users where id = ?`, d.UserID)
		if err != nil {
			return err
		}
		level := event.Severity
		if event.Status == "resolved" {
			level = "recovery"
		}
		allowed := len(users) > 0 && users[0].Super && users[0].Verified
		if allowed {
			if allowed, err = operatorAllows(ctx, d.UserID, event.Source, level); err != nil {
				return err
			}
		}
		active := event.Active != nil && *event.Active
		at := date.Now(ctx).UTC().Format("2006-01-02 15:04:05")
		if !allowed || (event.Status == "firing" && !active) {
			_, err := db.Exec(ctx, `update public.notification_email_deliveries set status = 'cancelled', updated_at = ?::timestamp where id = ?`, at, d.ID)

			return err
		}
		portal := strings.TrimRight(settings.From(ctx).Portal, "/")
		if err := mail.Send(ctx, mail.Message{To: []mail.Address{{Email: users[0].Email}},
			Subject: "[" + strings.ToUpper(event.Status) + "] Elwids: " + event.Title,
			Text:    event.Summary + "\n\nView events: " + portal + "/notifications"}); err != nil {
			return err
		}
		_, err = db.Exec(ctx, `update public.notification_email_deliveries set status = 'sent', sent_at = ?::timestamp, updated_at = ?::timestamp where id = ?`, at, at, d.ID)

		return err
	})
}

// Failed gives up on a delivery still waiting.
func (j DeliverNotificationEmail) Failed(ctx context.Context, _ error) error {
	_, err := db.Exec(ctx, `update public.notification_email_deliveries set status = 'failed', updated_at = ?::timestamp where id = ? and status = 'pending'`,
		date.Now(ctx).UTC().Format("2006-01-02 15:04:05"), j.Delivery)

	return err
}

var errNoEvent = errorString("the delivery's notification event is gone")

type errorString string

func (e errorString) Error() string { return string(e) }
