package devices

import (
	"context"
	"math"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// Who an automation's alerts reach (spec 018, 022): the PHP application's
// NotificationSettingsController. People who manage devices choose up to 20 verified
// members who may view devices; the alert projector reads the same settings.

// recipientsPerPage is the page size of the recipient picker.
const recipientsPerPage = 50

// NotificationSettings answers GET /v1/organizations/{organization}/workflows/{workflow}/notifications.
func NotificationSettings(r *web.Request) *web.Response {
	in, refused := workflowAllowed(r, authorization.DeviceManage)
	if refused != nil {
		return refused
	}
	view, err := notificationView(r.Context(), in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(data(view))
}

// UpdateNotificationSettings answers PUT /v1/organizations/{organization}/workflows/{workflow}/notifications.
func UpdateNotificationSettings(r *web.Request) *web.Response {
	in, refused := workflowAllowed(r, authorization.DeviceManage)
	if refused != nil {
		return refused
	}
	fields := commandFields(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"revision", "required|integer|min:0"},
		{"enabled", "required|boolean"},
		{"notify_on_clear", "required|boolean"},
		{"recipient_ids", "present|array|max:20"},
		{"recipient_ids.*", "required|integer|distinct|min:1"},
	}); invalid.Any() {
		return invalid.Response()
	}
	ctx := r.Context()
	revision, _ := fields.Get("revision")
	enabledValue, _ := fields.Get("enabled")
	onClearValue, _ := fields.Get("notify_on_clear")
	listed, _ := fields.Get("recipient_ids")
	ids := []int64{}
	if object, isArray := php.ObjectOf(listed); isArray {
		for _, key := range object.Keys {
			ids = append(ids, rules.Whole(object.Values[key]))
		}
	}
	enabled := boolOf(enabledValue)
	if enabled && len(ids) == 0 {
		return api.Message(http.StatusUnprocessableEntity, "Select at least one recipient.")
	}
	for _, id := range ids {
		may, err := MayReceiveAlerts(ctx, in.OrganizationID, id)
		if err != nil {
			return web.Fail(err)
		}
		if !may {
			return api.Message(http.StatusUnprocessableEntity, "Recipients must be verified members with device viewing access.")
		}
	}
	recipients := php.List{}
	for _, id := range ids {
		recipients = append(recipients, php.Int(id))
	}
	settings := php.NewObject()
	settings.Set("enabled", enabled)
	settings.Set("notify_on_clear", boolOf(onClearValue))
	settings.Set("recipient_ids", recipients)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		current, err := db.SelectOne[struct {
			UUID                 string
			OrganizationID       int64
			NotificationRevision int64
		}](ctx, `select uuid::text as uuid, organization_id, notification_revision from public.automation_workflows where id = ? for update`, in.Workflow.ID)
		if err != nil {
			return err
		}
		if current.NotificationRevision != rules.Whole(revision) {
			return refuse(api.Message(http.StatusConflict, "Notification settings changed. Reload before saving."))
		}
		if _, err := db.Exec(ctx, `update public.automation_workflows set notification_settings = ?::json, notification_revision = ?, updated_at = ? where id = ?`,
			php.EncodeStored(settings, false), current.NotificationRevision+1, date.Now(ctx).UTC().Truncate(time.Second).Format(time.DateTime), in.Workflow.ID); err != nil {
			return err
		}
		ids := make([]any, 0, len(recipients))
		for _, id := range recipients {
			ids = append(ids, int64(id.(php.Int)))
		}
		organization := current.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "workflow.notifications_updated", Organization: &organization, Actor: &in.User.ID, SubjectUUID: current.UUID,
			Details: map[string]any{"enabled": enabled, "notify_on_clear": boolOf(onClearValue), "recipient_ids": ids}})
	})
	if answer := answerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}
	view, err := notificationView(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(data(view))
}

// NotificationRecipients answers GET /v1/organizations/{organization}/workflows/{workflow}/notification-recipients:
// a page of 50 verified members, by id, then those who may view devices.
func NotificationRecipients(r *web.Request) *web.Response {
	in, refused := workflowAllowed(r, authorization.DeviceManage)
	if refused != nil {
		return refused
	}
	query := api.Query(r)
	fields := php.NewObject()
	for _, name := range []string{"search", "page"} {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}
	if invalid := rules.Validate(fields, [][2]string{{"search", "sometimes|nullable|string|max:255"}, {"page", "sometimes|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	page := int64(1)
	if asked, sent := fields.Get("page"); sent {
		page = rules.Whole(asked)
	}
	ctx := r.Context()
	members := `from public.users u join public.organization_user m on m.user_id = u.id
		where m.organization_id = ? and u.email_verified_at is not null`
	args := []any{in.OrganizationID}
	// `when()` skips a search PHP reads as false: none, an empty one, or "0".
	if search, _ := fields.Get("search"); rules.Truthy(search) {
		members += ` and u.name like ?`
		args = append(args, "%"+rules.String(search)+"%")
	}
	total, err := db.SelectOne[int64](ctx, `select count(*) `+members, args...)
	if err != nil {
		return web.Fail(err)
	}
	found, err := db.Select[struct {
		ID    int64
		Name  string
		Email string
	}](ctx, `select u.id, u.name, u.email `+members+` order by u.id limit ? offset ?`, append(args, recipientsPerPage, (page-1)*recipientsPerPage)...)
	if err != nil {
		return web.Fail(err)
	}
	people := php.List{}
	for _, person := range found {
		may, err := viewsDevices(ctx, in.OrganizationID, person.ID)
		if err != nil {
			return web.Fail(err)
		}
		if !may {
			continue
		}
		item := php.NewObject()
		item.Set("id", php.Int(person.ID))
		item.Set("name", person.Name)
		item.Set("email", person.Email)
		people = append(people, item)
	}
	meta := php.NewObject()
	meta.Set("current_page", php.Int(page))
	meta.Set("last_page", php.Int(max(1, int64(math.Ceil(float64(total)/recipientsPerPage)))))
	answer := php.NewObject()
	answer.Set("data", people)
	answer.Set("meta", meta)

	return runtime.JSON(answer)
}

// MayReceiveAlerts is the check on each recipient of an alert: a verified member of the
// organization who may view devices there.
func MayReceiveAlerts(ctx context.Context, organization, user int64) (bool, error) {
	verified, err := db.Select[bool](ctx, `select true from public.users u join public.organization_user m on m.user_id = u.id
		where u.id = ? and u.email_verified_at is not null and m.organization_id = ?`, user, organization)
	if err != nil || len(verified) == 0 {
		return false, err
	}

	return viewsDevices(ctx, organization, user)
}

// viewsDevices is DeviceAuthorization::capabilities()['view'] for another person.
func viewsDevices(ctx context.Context, organization, user int64) (bool, error) {
	person, err := actorOf(ctx, user)
	if err != nil || person == nil {
		return false, err
	}

	return person.may(ctx, organization, authorization.DeviceView)
}

// notificationView is NotificationSettingsController::view: the workflow, who its
// alerts reach by name, the revision to send back, then the settings as stored.
func notificationView(ctx context.Context, id int64) (*php.Object, error) {
	w, err := loadWorkflow(ctx, id)
	if err != nil {
		return nil, err
	}
	stored, err := db.SelectOne[struct {
		NotificationSettings *string
		NotificationRevision *int64
	}](ctx, `select notification_settings::text as notification_settings, notification_revision from public.automation_workflows where id = ?`, id)
	if err != nil {
		return nil, err
	}
	settings, _ := php.ObjectOf(jsonColumn(stored.NotificationSettings))
	if stored.NotificationSettings == nil || settings == nil {
		settings = php.NewObject()
		settings.Set("enabled", false)
		settings.Set("notify_on_clear", false)
		settings.Set("recipient_ids", php.List{})
	}
	named := []int64{}
	if listed, has := settings.Get("recipient_ids"); has {
		if object, isArray := php.ObjectOf(listed); isArray {
			for _, key := range object.Keys {
				if number, isInt := object.Values[key].(php.Int); isInt {
					named = append(named, int64(number))
				}
			}
		}
	}
	recipients := php.List{}
	if len(named) > 0 {
		people, err := db.Select[struct {
			ID   int64
			Name string
		}](ctx, `select id, name from public.users where id in (?) order by id`, many(named))
		if err != nil {
			return nil, err
		}
		for _, person := range people {
			item := php.NewObject()
			item.Set("id", php.Int(person.ID))
			item.Set("name", person.Name)
			recipients = append(recipients, item)
		}
	}
	kind := "geofence"
	if w.automation() {
		kind = "automation"
	}
	view := php.NewObject()
	view.Set("workflow_name", w.Name)
	view.Set("workflow_kind", kind)
	view.Set("recipients", recipients)
	revision := int64(0)
	if stored.NotificationRevision != nil {
		revision = *stored.NotificationRevision
	}
	view.Set("revision", php.Int(revision))
	for _, key := range settings.Keys {
		view.Set(key, settings.Values[key])
	}

	return view, nil
}
