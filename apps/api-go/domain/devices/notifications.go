package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// A person's notification settings (spec 033): the email grid, the events list and
// push, personal and across organizations, so no organization in the path.

// notificationSources and notificationLevels are Preferences::SOURCES and LEVELS.
var (
	notificationSources = []string{"workflow", "service", "watchdog"}
	notificationLevels  = []string{"critical", "warning", "info", "recovery"}
	// eventSources is EventRecorder::SOURCES: the events list also shows connectivity.
	eventSources = []string{"workflow", "service", "watchdog", "connectivity"}
)

// preferenceRow is a person's notification_preferences row.
type preferenceRow struct {
	EmailEnabled bool
	Revision     int64
	Grid         string
	TicketEmail  bool
	ReportEmail  bool
	PushEnabled  bool
	PushLevels   *string
	PushRevision int64
}

func preferencesOf(ctx context.Context, user int64, lock bool) (*preferenceRow, error) {
	query := `select email_enabled, revision, grid::text as grid, ticket_email, report_email, push_enabled, push_levels::text as push_levels, push_revision
		from public.notification_preferences where user_id = ?`
	if lock {
		query += ` for update`
	}
	rows, err := db.Select[preferenceRow](ctx, query, user)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

// defaultGrid is what a person without a row has: every workflow level on, the
// platform's own sources off (existing workflow opt-ins continue until opted out).
func defaultGrid() *php.Object {
	grid := php.NewObject()
	for _, source := range notificationSources {
		levels := php.NewObject()
		for _, level := range notificationLevels {
			levels.Set(level, source == "workflow")
		}
		grid.Set(source, levels)
	}

	return grid
}

// emailPreferences is Preferences::view.
type emailPreferences struct {
	revision     int64
	emailEnabled bool
	grid         php.Value
	ticketEmail  bool
	// reportEmail is what a report's schedule sends (spec 046).
	reportEmail bool
}

func emailPreferencesOf(row *preferenceRow) emailPreferences {
	if row == nil {
		return emailPreferences{emailEnabled: true, grid: defaultGrid(), ticketEmail: true, reportEmail: true}
	}
	grid, _ := php.Decode([]byte(row.Grid))

	return emailPreferences{revision: row.Revision, emailEnabled: row.EmailEnabled, grid: grid, ticketEmail: row.TicketEmail, reportEmail: row.ReportEmail}
}

func (p emailPreferences) view(user *authentication.User) map[string]any {
	return map[string]any{
		"revision": p.revision, "email_enabled": p.emailEnabled, "grid": json.RawMessage(php.Encode(p.grid)),
		"ticket_email": p.ticketEmail, "report_email": p.reportEmail, "operations_access": user.IsSuperAdmin,
	}
}

// preferencesRow is Preferences::row: the person's row, made now with the defaults
// view() reports when they have none, and locked for this transaction.
func preferencesRow(ctx context.Context, user int64) (*preferenceRow, error) {
	current, err := preferencesOf(ctx, user, false)
	if err != nil {
		return nil, err
	}
	view := emailPreferencesOf(current)
	now := utcNow(ctx)
	if _, err := db.Exec(ctx, `insert into public.notification_preferences (user_id, email_enabled, grid, ticket_email, report_email, revision, created_at, updated_at)
		values (?, ?, ?, ?, ?, 0, ?, ?) on conflict do nothing`, user, view.emailEnabled, php.EncodeStored(view.grid, false), view.ticketEmail, view.reportEmail, now, now); err != nil {
		return nil, err
	}

	return preferencesOf(ctx, user, true)
}

// notificationFields is what Laravel validates: the JSON body, then the query for any
// name the body does not have, trimmed as the middleware leaves them.
func notificationFields(r *web.Request) *php.Object {
	fields := commandFields(r)
	for name, value := range api.Query(r) {
		if _, given := fields.Get(name); !given {
			fields.Set(name, rules.From(value))
		}
	}

	return fields
}

// NotificationPreferences answers GET /v1/notifications/preferences.
func NotificationPreferences(r *web.Request) *web.Response {
	user := authentication.Current(r)
	row, err := preferencesOf(r.Context(), user.ID, false)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": emailPreferencesOf(row).view(user)})
}

// UpdateNotificationPreferences answers PUT /v1/notifications/preferences: the email
// grid, saved only over the revision the person saw. Only the platform's operators
// change the service and watchdog rows.
func UpdateNotificationPreferences(r *web.Request) *web.Response {
	user := authentication.Current(r)
	fields := notificationFields(r)
	written := [][2]string{{"revision", "required|integer|min:0"}, {"email_enabled", "required|boolean"}, {"ticket_email", "sometimes|boolean"}, {"report_email", "sometimes|boolean"},
		{"grid", "required|array:" + strings.Join(notificationSources, ",")}}
	for _, source := range notificationSources {
		written = append(written, [2]string{"grid." + source, "required|array:" + strings.Join(notificationLevels, ",")})
		for _, level := range notificationLevels {
			written = append(written, [2]string{"grid." + source + "." + level, "required|boolean"})
		}
	}
	if invalid := rules.Validate(fields, written); invalid.Any() {
		return invalid.Response()
	}
	given := func(name string) php.Value {
		value, _ := fields.Get(name)

		return value
	}
	grid, _ := php.ObjectOf(given("grid"))
	var refused *web.Response
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		// Serialize initial creation and concurrent saves with a stable user lock.
		if _, err := db.Exec(ctx, `select id from public.users where id = ? for update`, user.ID); err != nil {
			return err
		}
		row, err := preferencesOf(ctx, user.ID, false)
		if err != nil {
			return err
		}
		current := emailPreferencesOf(row)
		// PHP compares with ===: a revision written as text or a fraction is never the saved one.
		if revision, isInt := given("revision").(php.Int); !isInt || int64(revision) != current.revision {
			refused = api.Message(http.StatusConflict, "Preferences changed elsewhere. Refresh and try again.")

			return nil
		}
		if !user.IsSuperAdmin {
			stored, _ := php.ObjectOf(current.grid)
			for _, source := range []string{"service", "watchdog"} {
				was, _ := stored.Get(source)
				now, _ := grid.Get(source)
				if !identical(now, was) {
					refused = api.Message(http.StatusForbidden, "")

					return nil
				}
			}
		}
		ticket := current.ticketEmail
		if value, present := fields.Get("ticket_email"); present && value != nil {
			ticket = rules.Truthy(value)
		}
		report := current.reportEmail
		if value, present := fields.Get("report_email"); present && value != nil {
			report = rules.Truthy(value)
		}
		now := utcNow(ctx)
		values := []any{rules.Truthy(given("email_enabled")), php.EncodeStored(grid, false), ticket, report, current.revision + 1, now, now}
		if row == nil {
			_, err = db.Exec(ctx, `insert into public.notification_preferences (email_enabled, grid, ticket_email, report_email, revision, created_at, updated_at, user_id)
				values (?, ?, ?, ?, ?, ?, ?, ?)`, append(values, user.ID)...)
		} else {
			_, err = db.Exec(ctx, `update public.notification_preferences set email_enabled = ?, grid = ?, ticket_email = ?, report_email = ?, revision = ?, created_at = ?, updated_at = ?
				where user_id = ?`, append(values, user.ID)...)
		}

		return err
	})
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}

	return NotificationPreferences(r)
}

// notificationEvent is a NotificationEvent as the model writes it.
type notificationEvent struct {
	ID             int64           `json:"id"`
	UUID           string          `json:"uuid"`
	Source         string          `json:"source"`
	EventKey       string          `json:"event_key"`
	IncidentKey    string          `json:"incident_key"`
	OrganizationID *int64          `json:"organization_id"`
	Severity       string          `json:"severity"`
	Status         string          `json:"status"`
	Active         bool            `json:"active"`
	Title          string          `json:"title"`
	Summary        string          `json:"summary"`
	Service        *string         `json:"service"`
	Environment    *string         `json:"environment"`
	Link           *string         `json:"link"`
	Labels         json.RawMessage `json:"labels" db:"-"`
	LabelsText     *string         `json:"-" db:"labels"`
	OccurredAt     time.Time       `json:"-"`
	LastSeenAt     time.Time       `json:"-"`
	Occurred       string          `json:"occurred_at" db:"-"`
	LastSeen       string          `json:"last_seen_at" db:"-"`
	Occurrences    int64           `json:"occurrences"`
	CreatedAt      *time.Time      `json:"-"`
	UpdatedAt      *time.Time      `json:"-"`
	Created        *string         `json:"created_at" db:"-"`
	Updated        *string         `json:"updated_at" db:"-"`
}

// visibleOrganizations are the organizations whose devices the person may view.
func visibleOrganizations(ctx context.Context, user int64) ([]int64, error) {
	member, err := db.Select[int64](ctx, `select organization_id from public.organization_user where user_id = ? order by organization_id`, user)
	if err != nil {
		return nil, err
	}
	held, err := authorization.HeldBy(ctx, user)
	if err != nil {
		return nil, err
	}
	visible := []int64{}
	for _, organization := range member {
		if held.In(organization, authorization.DeviceView) {
			visible = append(visible, organization)
		}
	}

	return visible, nil
}

// NotificationEvents answers GET /v1/notifications/events: the events of the
// organizations the person may view (all of them for an operator), newest first, 25
// to a page, with what is active by severity and source.
func NotificationEvents(r *web.Request) *web.Response {
	user := authentication.Current(r)
	fields := notificationFields(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"source", "sometimes|in:" + strings.Join(eventSources, ",")}, {"severity", "sometimes|in:critical,warning,info"},
		{"status", "sometimes|in:active,cleared,resolved"}, {"organization", "sometimes|uuid"},
		{"search", "sometimes|string|max:100"}, {"page", "sometimes|integer|min:1"},
	}); invalid.Any() {
		return invalid.Response()
	}
	given := func(name string) (string, bool) {
		value, present := fields.Get(name)
		if !present || value == nil {
			return "", false
		}

		return rules.String(value), true
	}
	ctx := r.Context()
	where, args := []string{"true"}, []any{}
	if !user.IsSuperAdmin {
		visible, err := visibleOrganizations(ctx, user.ID)
		if err != nil {
			return web.Fail(err)
		}
		if len(visible) == 0 {
			where = append(where, "false")
		} else {
			where = append(where, "organization_id in ("+strings.TrimSuffix(strings.Repeat("?, ", len(visible)), ", ")+")")
			for _, id := range visible {
				args = append(args, id)
			}
		}
	}
	if organization, present := given("organization"); present {
		// One organization's workflow events plus the platform events the person may already see.
		where = append(where, "(organization_id is null or organization_id in (select id from public.organizations where uuid = ?::uuid))")
		args = append(args, organization)
	}
	for _, name := range []string{"source", "severity"} {
		if value, present := given(name); present {
			where = append(where, name+" = ?")
			args = append(args, value)
		}
	}
	if search, present := given("search"); present {
		where = append(where, "(title like ? or summary like ? or service like ?)")
		pattern := "%" + search + "%"
		args = append(args, pattern, pattern, pattern)
	}
	base := " from public.notification_events where " + strings.Join(where, " and ")
	counts, err := db.Select[struct {
		Critical, Warning, Info, Resolved int64
	}](ctx, `select count(*) filter (where active and severity = 'critical') as critical, count(*) filter (where active and severity = 'warning') as warning,
		count(*) filter (where active and severity = 'info') as info, count(*) filter (where status = 'resolved') as resolved`+base, args...)
	if err != nil {
		return web.Fail(err)
	}
	bySource, err := db.Select[struct {
		Source string
		Total  int64
	}](ctx, `select source, count(*) as total`+base+` and active group by source`, args...)
	if err != nil {
		return web.Fail(err)
	}
	sources := php.NewObject()
	for _, source := range eventSources {
		sources.Set(source, php.Int(0))
	}
	for _, row := range bySource {
		sources.Set(row.Source, php.Int(row.Total))
	}
	switch status, _ := given("status"); status {
	case "active":
		base += " and active"
	case "cleared":
		base += " and not active"
	case "resolved":
		base += " and status = 'resolved'"
	}
	total, err := db.SelectOne[int](ctx, `select count(*)`+base, args...)
	if err != nil {
		return web.Fail(err)
	}
	page := 1
	if asked, present := fields.Get("page"); present && asked != nil {
		page = int(rules.Whole(asked))
	}
	const perPage = 25
	events, err := db.Select[notificationEvent](ctx, `select id, uuid::text as uuid, source, event_key, incident_key, organization_id, severity, status, active,
		title, summary, service, environment, link, labels::text as labels, occurred_at, last_seen_at, occurrences, created_at, updated_at`+base+`
		order by occurred_at desc, id desc limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	for i := range events {
		event := &events[i]
		event.Labels = json.RawMessage("null")
		if event.LabelsText != nil {
			if labels, isJSON := php.Decode([]byte(*event.LabelsText)); isJSON {
				event.Labels = php.Encode(labels)
			}
		}
		event.Occurred, event.LastSeen = api.Stamp(event.OccurredAt), api.Stamp(event.LastSeenAt)
		event.Created, event.Updated = api.StampOrNull(event.CreatedAt), api.StampOrNull(event.UpdatedAt)
	}
	summary := counts[0]

	return web.JSON(map[string]any{
		"data": events,
		"summary": map[string]any{"critical": summary.Critical, "warning": summary.Warning, "info": summary.Info, "resolved": summary.Resolved,
			"sources": json.RawMessage(php.Encode(sources))},
		"meta": map[string]any{"current_page": page, "last_page": max((total+perPage-1)/perPage, 1), "total": total},
	})
}

// pushDeviceItem is what the device list shows; never the endpoint, keys or session.
type pushDeviceItem struct {
	UUID          string     `json:"uuid"`
	Label         string     `json:"label"`
	CreatedAt     time.Time  `json:"-"`
	LastReachedAt *time.Time `json:"-"`
	LastFailedAt  *time.Time `json:"-"`
	Created       string     `json:"created_at" db:"-"`
	LastReached   *string    `json:"last_reached_at" db:"-"`
	LastFailed    *string    `json:"last_failed_at" db:"-"`
}

func zuluOrNull(at *time.Time) *string {
	if at == nil {
		return nil
	}
	text := zulu(*at)

	return &text
}

// pushView is PushSettingsController::view.
func pushView(ctx context.Context, user *authentication.User) (map[string]any, error) {
	row, err := preferencesOf(ctx, user.ID, false)
	if err != nil {
		return nil, err
	}
	enabled, revision, levels := false, int64(0), json.RawMessage("null")
	if row != nil {
		enabled, revision = row.PushEnabled, row.PushRevision
		if row.PushLevels != nil {
			// jsonb reorders keys; answer in the levels' own order.
			stored, _ := php.Decode([]byte(*row.PushLevels))
			object, _ := php.ObjectOf(stored)
			ordered := php.NewObject()
			for _, level := range notificationLevels {
				value := php.Value(nil)
				if object != nil {
					value, _ = object.Get(level)
				}
				ordered.Set(level, rules.Truthy(value))
			}
			levels = php.Encode(ordered)
		}
	}
	organizations, err := db.Select[struct {
		ID      int64  `json:"-"`
		UUID    string `json:"uuid"`
		Name    string `json:"name"`
		Unmuted bool   `json:"enabled"`
	}](ctx, `select o.id, o.uuid::text as uuid, o.name,
			not exists (select 1 from public.push_organization_mutes m where m.user_id = ? and m.organization_id = o.id) as unmuted
		from public.organizations o join public.organization_user member on member.organization_id = o.id and member.user_id = ?
		order by o.name`, user.ID, user.ID)
	if err != nil {
		return nil, err
	}
	visible := organizations[:0]
	if user.IsSuperAdmin {
		visible = organizations
	} else {
		held, err := authorization.HeldBy(ctx, user.ID)
		if err != nil {
			return nil, err
		}
		for _, organization := range organizations {
			if held.In(organization.ID, authorization.DeviceView) {
				visible = append(visible, organization)
			}
		}
	}
	devices, err := db.Select[pushDeviceItem](ctx, `select uuid::text as uuid, label, created_at, last_reached_at, last_failed_at
		from public.push_devices where user_id = ? order by created_at, id`, user.ID)
	if err != nil {
		return nil, err
	}
	for i := range devices {
		device := &devices[i]
		device.Created, device.LastReached, device.LastFailed = zulu(device.CreatedAt), zuluOrNull(device.LastReachedAt), zuluOrNull(device.LastFailedAt)
	}
	vapid := settings.From(ctx)
	var publicKey *string
	if vapid.Push {
		publicKey = &vapid.VAPID.Public
	}

	return map[string]any{
		"available": vapid.Push, "public_key": publicKey, "enabled": enabled, "levels": levels, "revision": revision,
		"organizations": visible, "devices": devices,
	}, nil
}

func pushAnswer(r *web.Request) *web.Response {
	view, err := pushView(r.Context(), authentication.Current(r))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": view})
}

// PushSettings answers GET /v1/notifications/push.
func PushSettings(r *web.Request) *web.Response { return pushAnswer(r) }

// UpdatePushSettings answers PUT /v1/notifications/push: push on or off and its
// levels, saved only over the revision the person saw.
func UpdatePushSettings(r *web.Request) *web.Response {
	user := authentication.Current(r)
	fields := notificationFields(r)
	written := [][2]string{{"revision", "required|integer|min:0"}, {"enabled", "required|boolean"},
		{"levels", "required|array:" + strings.Join(notificationLevels, ",")}, {"levels.*", "boolean"}}
	for _, level := range notificationLevels {
		written = append(written, [2]string{"levels." + level, "required|boolean"})
	}
	if invalid := rules.Validate(fields, written); invalid.Any() {
		return invalid.Response()
	}
	given := func(name string) php.Value {
		value, _ := fields.Get(name)

		return value
	}
	var refused *web.Response
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		row, err := preferencesRow(ctx, user.ID)
		if err != nil {
			return err
		}
		if row.PushRevision != rules.Whole(given("revision")) {
			refused = api.Message(http.StatusConflict, "Push settings changed. Reload them before saving.")

			return nil
		}
		asked, _ := php.ObjectOf(given("levels"))
		levels := php.NewObject()
		for _, key := range asked.Keys {
			levels.Set(key, rules.Truthy(asked.Values[key]))
		}
		_, err = db.Exec(ctx, `update public.notification_preferences set push_enabled = ?, push_levels = ?, push_revision = ?, updated_at = ? where user_id = ?`,
			rules.Truthy(given("enabled")), php.EncodeStored(levels, false), row.PushRevision+1, utcNow(ctx), user.ID)

		return err
	})
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}

	return pushAnswer(r)
}

// PushOrganization answers PUT /v1/notifications/push/organizations/{organization}:
// push for one organization on or off.
func PushOrganization(r *web.Request) *web.Response {
	user := authentication.Current(r)
	ctx := r.Context()
	named := r.PathValue("organization")
	var organization int64
	member := false
	if api.IsUUID(named) {
		found, err := db.Select[struct {
			ID     int64
			Member bool
		}](ctx, `select o.id, exists (select 1 from public.organization_user m where m.organization_id = o.id and m.user_id = ?) as member
			from public.organizations o where o.uuid = ?::uuid`, user.ID, named)
		if err != nil {
			return web.Fail(err)
		}
		if len(found) > 0 {
			organization, member = found[0].ID, found[0].Member
		}
	}
	if organization == 0 {
		return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Organization+"] "+named))
	}
	if !member {
		return api.Message(http.StatusNotFound, "")
	}
	if !user.IsSuperAdmin {
		held, err := authorization.HeldBy(ctx, user.ID)
		if err != nil {
			return web.Fail(err)
		}
		if !held.In(organization, authorization.DeviceView) {
			return api.Message(http.StatusNotFound, "")
		}
	}
	fields := notificationFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"enabled", "required|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	enabled, _ := fields.Get("enabled")
	var err error
	if rules.Truthy(enabled) {
		_, err = db.Exec(ctx, `delete from public.push_organization_mutes where user_id = ? and organization_id = ?`, user.ID, organization)
	} else {
		_, err = db.Exec(ctx, `insert into public.push_organization_mutes (user_id, organization_id, created_at) values (?, ?, ?) on conflict do nothing`,
			user.ID, organization, date.Now(ctx).UTC().Truncate(time.Second))
	}
	if err != nil {
		return web.Fail(err)
	}

	return pushAnswer(r)
}
