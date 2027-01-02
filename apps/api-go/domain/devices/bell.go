package devices

import (
	"context"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// The bell (spec 022): the signed-in person's alert notifications in one organization,
// as the PHP application's AlertNotificationController and AlertInbox answer. Only the
// person's own rows are read or changed; someone who is not a current member with
// Device.view there (a super administrator browsing, a member who lost view) sees
// nothing and marks nothing.

const bellPerPage = 20

// bellAllowed is AlertInbox::allowed: a current member who may view devices.
func bellAllowed(ctx context.Context, in *access.Context) (bool, error) {
	member, err := db.Select[int](ctx, `select 1 from public.organization_user where user_id = ? and organization_id = ? limit 1`, in.User.ID, in.OrganizationID)
	if err != nil {
		return false, err
	}

	return len(member) > 0 && in.Can(authorization.DeviceView), nil
}

// bellRows is the person's alert notifications in the organization, by the index the
// PHP migration made for them.
const bellRows = `from public.notifications n where n.notifiable_type = ? and n.notifiable_id = ? and n.type = 'alert' and (n.data->>'organization_uuid') = ?`

func bellArgs(in *access.Context, more ...any) []any {
	return append([]any{php.User, in.User.ID, in.OrganizationUUID}, more...)
}

type bellSummary struct {
	Unread int     `json:"unread"`
	Newest *string `json:"newest_unread_activation_id"`
	// Waiting is how many of the person's own alerts are active and nobody has acknowledged.
	Waiting int `json:"waiting"`
}

func summarizeBell(ctx context.Context, in *access.Context) (bellSummary, error) {
	summary := bellSummary{}
	if allowed, err := bellAllowed(ctx, in); err != nil || !allowed {
		return summary, err
	}
	newest, err := db.Select[string](ctx, `select n.id::text `+bellRows+` and n.read_at is null and (n.data->>'transition') = 'activated' order by n.id desc limit 1`, bellArgs(in)...)
	if err != nil {
		return summary, err
	}
	if len(newest) > 0 {
		summary.Newest = &newest[0]
	}
	if summary.Unread, err = db.SelectOne[int](ctx, `select count(*) `+bellRows+` and n.read_at is null`, bellArgs(in)...); err != nil {
		return summary, err
	}
	no := false
	where, args, err := alertConditions(ctx, in.OrganizationID, alertFilter{condition: "active", acknowledged: &no, muted: &no, forMe: in})
	if err != nil {
		return summary, err
	}
	summary.Waiting, err = db.SelectOne[int](ctx, `select count(*) from public.automation_alerts a where `+where, args...)

	return summary, err
}

type bellRow struct {
	ID        string
	Data      string
	CreatedAt time.Time
	ReadAt    *time.Time
}

// bellNotification is AlertNotificationResource: names as they were when it arrived,
// the alert's condition as it is now.
type bellNotification struct {
	ID         string       `json:"id"`
	Transition string       `json:"transition"`
	OccurredAt string       `json:"occurred_at"`
	CreatedAt  string       `json:"created_at"`
	ReadAt     *string      `json:"read_at"`
	Alert      bellAlert    `json:"alert"`
	Kind       string       `json:"kind"`
	Subject    *bellSubject `json:"subject"`
	Workflow   *bellNamed   `json:"workflow"`
	Device     *bellNamed   `json:"device"`
}

type bellAlert struct {
	UUID      string `json:"uuid"`
	Episode   int64  `json:"episode"`
	Condition string `json:"condition"`
}

type bellSubject struct {
	Type string `json:"type"`
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

type bellNamed struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

func bellData(row bellRow) *php.Object {
	decoded, _ := php.Decode([]byte(row.Data))
	if data, isArray := php.ObjectOf(decoded); isArray {
		return data
	}

	return php.NewObject()
}

func bellItem(row bellRow, conditions map[string]string) bellNotification {
	data := bellData(row)
	get := func(key string) php.Value { value, _ := data.Get(key); return value }

	item := bellNotification{
		ID: row.ID, Transition: "cleared", OccurredAt: rules.String(get("occurred_at")),
		CreatedAt: zulu(row.CreatedAt), Kind: "workflow",
		Alert: bellAlert{UUID: rules.String(get("alert_uuid")), Episode: rules.Whole(get("episode")), Condition: "cleared"},
	}
	if get("transition") == "activated" {
		item.Transition = "activated"
	}
	if row.ReadAt != nil {
		at := zulu(*row.ReadAt)
		item.ReadAt = &at
	}
	if conditions[item.Alert.UUID] == "active" {
		item.Alert.Condition = "active"
	}
	// Notifications written before spec 018 carry no kind; they are all workflow alerts.
	if named, isText := get("kind").(string); isText {
		switch named {
		case "device_offline", "gateway_offline", "connection_lost", "override_unreleased":
			item.Kind = named
		}
	}
	if about, isArray := get("subject").(*php.Object); isArray {
		if named, _ := about.Get("type"); named == "device" || named == "gateway" || named == "adapter" {
			uuid, _ := about.Get("uuid")
			name, _ := about.Get("name")
			item.Subject = &bellSubject{named.(string), rules.String(uuid), rules.String(name)}
		}
	}
	if get("workflow_uuid") != nil {
		item.Workflow = &bellNamed{rules.String(get("workflow_uuid")), rules.String(get("workflow_name"))}
	}
	if get("device_uuid") != nil && get("device_name") != nil {
		item.Device = &bellNamed{rules.String(get("device_uuid")), rules.String(get("device_name"))}
	}

	return item
}

// AlertNotifications answers GET /v1/organizations/{organization}/alert-notifications:
// the person's alert notifications, newest first, 20 a page, with the unread count.
func AlertNotifications(r *web.Request) *web.Response {
	in := access.In(r.Context())
	fields := php.NewObject()
	for name, value := range api.Query(r) {
		if listed, isList := value.([]any); isList {
			list := php.List{}
			for _, item := range listed {
				list = append(list, item)
			}
			fields.Set(name, list)

			continue
		}
		fields.Set(name, value)
	}
	if invalid := rules.Validate(fields, [][2]string{{"page", "sometimes|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	page := 1
	if asked, sent := fields.Get("page"); sent {
		page = int(rules.Whole(asked))
	}
	ctx := r.Context()
	allowed, err := bellAllowed(ctx, in)
	if err != nil {
		return web.Fail(err)
	}
	var total int
	var found []bellRow
	if allowed {
		if total, err = db.SelectOne[int](ctx, `select count(*) `+bellRows, bellArgs(in)...); err != nil {
			return web.Fail(err)
		}
		found, err = db.Select[bellRow](ctx, `select n.id::text as id, n.data::text as data, n.created_at, n.read_at `+bellRows+
			` order by n.id desc limit ? offset ?`, bellArgs(in, bellPerPage, (page-1)*bellPerPage)...)
		if err != nil {
			return web.Fail(err)
		}
	}
	alertUUIDs := []string{}
	for _, row := range found {
		uuid, _ := bellData(row).Get("alert_uuid")
		alertUUIDs = append(alertUUIDs, rules.String(uuid))
	}
	conditions := map[string]string{}
	if len(alertUUIDs) > 0 {
		alerts, err := db.Select[struct {
			UUID    string
			Cleared bool
		}](ctx, `select uuid::text as uuid, cleared_at is not null as cleared from public.automation_alerts where organization_id = ? and uuid::text in (?)`, in.OrganizationID, many(alertUUIDs))
		if err != nil {
			return web.Fail(err)
		}
		for _, alert := range alerts {
			conditions[alert.UUID] = "active"
			if alert.Cleared {
				conditions[alert.UUID] = "cleared"
			}
		}
	}
	items := make([]bellNotification, 0, len(found))
	for _, row := range found {
		items = append(items, bellItem(row, conditions))
	}
	summary, err := summarizeBell(ctx, in)
	if err != nil {
		return web.Fail(err)
	}
	paged := api.PaginateBare(r, items, total, page, bellPerPage)

	return web.JSON(struct {
		Data  []bellNotification `json:"data"`
		Links api.PageLinks      `json:"links"`
		Meta  bellMeta           `json:"meta"`
	}{paged.Data, paged.Links, bellMeta{paged.Meta, summary.Unread}})
}

// bellMeta is the paginator's meta with the unread count after it.
type bellMeta struct {
	api.PaginationMeta
	Unread int `json:"unread"`
}

// AlertNotificationSummary answers GET .../alert-notifications/summary: what the bell polls.
func AlertNotificationSummary(r *web.Request) *web.Response {
	summary, err := summarizeBell(r.Context(), access.In(r.Context()))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": summary})
}

// ReadAlertNotifications answers POST .../alert-notifications/read: mark read the
// chosen notifications, every one up to the newest shown, or every one for an alert.
// Ids that are not the person's are ignored; one already read keeps its first read time.
func ReadAlertNotifications(r *web.Request) *web.Response {
	in := access.In(r.Context())
	fields := commandFields(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"ids", "required_without_all:up_to,alert_uuid|prohibits:up_to,alert_uuid|array|min:1|max:100"},
		{"ids.*", "required|string|uuid|distinct"},
		{"up_to", "required_without_all:ids,alert_uuid|prohibits:ids,alert_uuid|string|uuid"},
		{"alert_uuid", "required_without_all:ids,up_to|prohibits:ids,up_to|string|uuid"},
	}); invalid.Any() {
		return invalid.Response()
	}
	ctx := r.Context()
	allowed, err := bellAllowed(ctx, in)
	if err != nil {
		return web.Fail(err)
	}
	if allowed {
		now := date.Now(ctx).UTC().Format(time.DateTime)
		update := `update public.notifications n set read_at = ?::timestamp, updated_at = ?::timestamp where n.notifiable_type = ? and n.notifiable_id = ? and n.type = 'alert' and (n.data->>'organization_uuid') = ? and n.read_at is null`
		args := []any{now, now, php.User, in.User.ID, in.OrganizationUUID}
		if ids, sent := fields.Get("ids"); sent {
			list, _ := php.ObjectOf(ids)
			chosen := []string{}
			for _, key := range list.Keys {
				chosen = append(chosen, rules.String(list.Values[key]))
			}
			_, err = db.Exec(ctx, update+` and n.id in (?)`, append(args, many(chosen))...)
		} else if upTo, sent := fields.Get("up_to"); sent {
			_, err = db.Exec(ctx, update+` and n.id <= ?::uuid`, append(args, rules.String(upTo))...)
		} else {
			alertUUID, _ := fields.Get("alert_uuid")
			_, err = db.Exec(ctx, update+` and (n.data->>'alert_uuid') = ?`, append(args, rules.String(alertUUID))...)
		}
		if err != nil {
			return web.Fail(err)
		}
	}
	summary, err := summarizeBell(ctx, in)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": summary})
}
