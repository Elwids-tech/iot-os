package integrations

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/devices"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// grant is ApplicationGrant: the devices an application may see now, as SQL over the
// devices aliased `d`, in the organization.
func grant(application *Application) (string, []any) {
	if len(application.DeviceUUIDs) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?, ", len(application.DeviceUUIDs)), ", ")
		args := []any{application.OrganizationID}
		for _, uuid := range application.DeviceUUIDs {
			args = append(args, uuid)
		}

		return `d.organization_id = ? and d.uuid::text in (` + marks + `)`, args
	}
	branch, args := branchQuery(application)

	return `d.organization_id = ? and (d.entity_id in (` + branch + `) or (d.entity_id is null and d.site_id in (` + branch + `)))`,
		append(append([]any{application.OrganizationID}, args...), args...)
}

// GrantedDevices is ApplicationGrant::deviceQuery for another domain: the devices a grant
// of a device list, or else of a scope of entities, covers now, as SQL over the devices
// aliased `d`, in the organization.
func GrantedDevices(organization int64, deviceUUIDs, entityUUIDs []string) (string, []any) {
	return grant(&Application{OrganizationID: organization, DeviceUUIDs: deviceUUIDs, EntityUUIDs: entityUUIDs})
}

// scopedQuery is the active scoped entities of the organization, as an id subquery;
// none for a device list or an empty scope.
func scopedQuery(application *Application) (string, []any) {
	if len(application.DeviceUUIDs) > 0 || len(application.EntityUUIDs) == 0 {
		return `select id from public.entities where 0 = 1`, nil
	}
	args := []any{application.OrganizationID}
	for _, uuid := range application.EntityUUIDs {
		args = append(args, uuid)
	}

	return `select id from public.entities where organization_id = ? and archived_at is null and uuid::text in (` +
		strings.TrimSuffix(strings.Repeat("?, ", len(application.EntityUUIDs)), ", ") + `)`, args
}

// branchQuery is every entity in a scoped branch, the scoped ones included.
func branchQuery(application *Application) (string, []any) {
	scoped, args := scopedQuery(application)

	return `select descendant_id from public.entity_closure where ancestor_id in (` + scoped + `)`, args
}

// page is the integration API's `page` and `per_page`, checked as ReadController checks
// them.
type page struct{ number, size int }

func pagination(r *web.Request) (page, *web.Response) {
	fields, query := php.NewObject(), api.Query(r)
	for _, name := range []string{"page", "per_page"} {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}
	if invalid := rules.Validate(fields, [][2]string{{"page", "sometimes|integer|min:1|max:100000"}, {"per_page", "sometimes|integer|min:1|max:100"}}); invalid.Any() {
		return page{}, invalid.Response()
	}
	asked := page{number: 1, size: 25}
	if value, sent := fields.Get("page"); sent {
		asked.number = int(rules.Whole(value))
	}
	if value, sent := fields.Get("per_page"); sent {
		asked.size = int(rules.Whole(value))
	}

	return asked, nil
}

// meta is a page's place among the others, as ReadController::meta writes it.
func (p page) meta(total int64) *php.Object {
	last := max((total+int64(p.size)-1)/int64(p.size), 1)
	meta := php.NewObject()
	meta.Set("current_page", php.Int(p.number))
	meta.Set("last_page", php.Int(last))
	meta.Set("total", php.Int(total))

	return meta
}

func paged(data php.List, meta *php.Object) *web.Response {
	answer := php.NewObject()
	answer.Set("data", data)
	answer.Set("meta", meta)

	return runtime.JSON(answer)
}

// Devices answers `GET /integration/v1/organizations/{organization}/devices`: the
// granted devices, by id, a page at a time.
func Devices(r *web.Request) *web.Response {
	application, _ := Asking(r.Context())
	asked, refused := pagination(r)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	where, args := grant(application)
	counted, err := db.SelectOne[struct{ Total int64 }](ctx, `select count(*) as total from public.devices d where `+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[struct {
		UUID, Code, Name, Lifecycle, Presence string
		LastSeenAt, RuntimeSeenAt             *time.Time
	}](ctx, `select d.uuid::text as uuid, d.code, d.name, d.lifecycle, d.presence, d.last_seen_at, d.runtime_seen_at
		from public.devices d where `+where+` order by d.id limit ? offset ?`, append(args, asked.size, (asked.number-1)*asked.size)...)
	if err != nil {
		return web.Fail(err)
	}
	now := date.Now(ctx)
	data := php.List{}
	for _, row := range rows {
		device := php.NewObject()
		device.Set("uuid", row.UUID)
		device.Set("code", row.Code)
		device.Set("name", row.Name)
		device.Set("lifecycle", row.Lifecycle)
		device.Set("last_seen_at", stamp(row.LastSeenAt))
		// DeviceView::presence: online without a runtime report in the last 20 seconds is unknown.
		presence := row.Presence
		if presence == "online" && (row.RuntimeSeenAt == nil || row.RuntimeSeenAt.Before(now.Add(-20*time.Second))) {
			presence = "unknown"
		}
		device.Set("presence", presence)
		data = append(data, device)
	}

	return paged(data, asked.meta(counted.Total))
}

// seenAlerts is ApplicationGrant::alertQuery over the organization's workflow alerts
// aliased `a`.
func seenAlerts(application *Application) (string, []any) {
	seen, args := seenCondition(application)

	return `a.organization_id = ? and a.kind = 'workflow' and ` + seen, append([]any{application.OrganizationID}, args...)
}

// seenCondition is whether the grant may see the workflow alert aliased `a`: one whose
// rule has a single binding is seen when that device is granted; one whose automation
// reads several, when it lists devices and every one is granted.
func seenCondition(application *Application) (string, []any) {
	granted, args := grant(application)
	where := `(
		exists (select 1 from public.automation_deployments dep where dep.id = a.automation_deployment_id
			and (dep.definition->'binding'->>'device_uuid') in (select cast(d.uuid as varchar) from public.devices d where ` + granted + `))
		or (exists (select 1 from public.automation_deployments dep where dep.id = a.automation_deployment_id and (dep.definition->'binding'->>'device_uuid') is null)
			and exists (select 1 from public.automation_alert_devices ad where ad.automation_alert_id = a.id)
			and not exists (select 1 from public.automation_alert_devices ad where ad.automation_alert_id = a.id
				and ad.device_id not in (select d.id from public.devices d where ` + granted + `))))`

	return where, append(append([]any{}, args...), args...)
}

type alertRow struct {
	ID                                     int64
	UUID                                   string
	Episode                                int64
	ActivatedAt, ClearedAt, AcknowledgedAt *time.Time
	WorkflowUUID, WorkflowName             *string
	Definition, StoppedReason              *string
}

const selectAlerts = `select a.id, a.uuid::text as uuid, a.episode, a.activated_at, a.cleared_at, a.acknowledged_at,
	w.uuid::text as workflow_uuid, w.name as workflow_name, dep.definition::text as definition, dep.stopped_reason
	from public.automation_alerts a
	left join public.automation_workflows w on w.id = a.automation_workflow_id
	left join public.automation_deployments dep on dep.id = a.automation_deployment_id`

// snapshots are AlertSnapshot::of for each alert.
func snapshots(ctx context.Context, alerts []alertRow) (php.List, error) {
	listed := map[int64][]string{}
	if len(alerts) > 0 {
		ids := make([]any, len(alerts))
		for i, alert := range alerts {
			ids[i] = alert.ID
		}
		rows, err := db.Select[struct {
			AlertID int64
			UUID    string
		}](ctx, `select ad.automation_alert_id as alert_id, d.uuid::text as uuid from public.automation_alert_devices ad
			join public.devices d on d.id = ad.device_id where ad.automation_alert_id in (`+strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")+`)`, ids...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			listed[row.AlertID] = append(listed[row.AlertID], row.UUID)
		}
	}
	data := php.List{}
	for _, alert := range alerts {
		var definition php.Value
		if alert.Definition != nil {
			definition, _ = php.Decode([]byte(*alert.Definition))
		}
		snapshot := php.NewObject()
		snapshot.Set("uuid", alert.UUID)
		snapshot.Set("episode", php.Int(alert.Episode))
		snapshot.Set("activated_at", stamp(alert.ActivatedAt))
		snapshot.Set("cleared_at", stamp(alert.ClearedAt))
		snapshot.Set("acknowledged_at", stamp(alert.AcknowledgedAt))
		condition := "active"
		if alert.ClearedAt != nil {
			condition = "cleared"
		}
		snapshot.Set("condition", condition)
		snapshot.Set("workflow_uuid", text(alert.WorkflowUUID))
		snapshot.Set("workflow_name", text(alert.WorkflowName))
		snapshot.Set("device_uuid", device(definition, listed[alert.ID]))
		snapshot.Set("execution_stopped_reason", text(alert.StoppedReason))
		data = append(data, snapshot)
	}

	return data, nil
}

// device is the one device a snapshot names: a rule's single binding; else the first
// device the automation reads, in binding order, among those the alert lists; else its
// first binding.
func device(definition php.Value, listed []string) php.Value {
	binding, _ := key(definition, "binding")
	if single, found := key(binding, "device_uuid"); found {
		return single
	}
	for _, uuid := range devices.ReadDevices(definition) {
		for _, one := range listed {
			if one == uuid {
				return uuid
			}
		}
	}
	bindings, _ := key(definition, "bindings")
	first, _ := key(bindings, "0")
	bound, _ := key(first, "device_uuid")

	return bound
}

func key(value php.Value, name string) (php.Value, bool) {
	object, isArray := php.ObjectOf(value)
	if !isArray {
		return nil, false
	}

	return object.Get(name)
}

// Alerts answers `GET /integration/v1/organizations/{organization}/alerts`: the workflow
// alerts the grant may see, active or cleared, by id, a page at a time.
func Alerts(r *web.Request) *web.Response {
	application, _ := Asking(r.Context())
	asked, refused := pagination(r)
	if refused != nil {
		return refused
	}
	fields := php.NewObject()
	condition, sent := api.Query(r)["condition"]
	if sent {
		fields.Set("condition", rules.From(condition))
	}
	if invalid := rules.Validate(fields, [][2]string{{"condition", "sometimes|in:active,cleared"}}); invalid.Any() {
		return invalid.Response()
	}
	ctx := r.Context()
	where, args := seenAlerts(application)
	if chosen, _ := fields.Get("condition"); chosen == "active" {
		where += ` and a.cleared_at is null`
	} else if chosen == "cleared" {
		where += ` and a.cleared_at is not null`
	}
	counted, err := db.SelectOne[struct{ Total int64 }](ctx, `select count(*) as total from public.automation_alerts a where `+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[alertRow](ctx, selectAlerts+` where `+where+` order by a.id limit ? offset ?`, append(args, asked.size, (asked.number-1)*asked.size)...)
	if err != nil {
		return web.Fail(err)
	}
	data, err := snapshots(ctx, rows)
	if err != nil {
		return web.Fail(err)
	}

	return paged(data, asked.meta(counted.Total))
}

// Alert answers `GET /integration/v1/organizations/{organization}/alerts/{uuid}`: one
// alert the grant may see.
func Alert(r *web.Request) *web.Response {
	application, _ := Asking(r.Context())
	ctx := r.Context()
	where, args := seenAlerts(application)
	rows, err := db.Select[alertRow](ctx, selectAlerts+` where `+where+` and a.uuid = ? limit 1`, append(args, r.PathValue("uuid"))...)
	if err != nil {
		return web.Fail(err)
	}
	if len(rows) == 0 {
		return api.Message(http.StatusNotFound, "No query results for model ["+php.Alert+"].")
	}
	data, err := snapshots(ctx, rows)
	if err != nil {
		return web.Fail(err)
	}
	answer := php.NewObject()
	answer.Set("data", data[0])

	return runtime.JSON(answer)
}

// Sites answers `GET /integration/v1/organizations/{organization}/sites`: every site of
// the organization by name, with how many of its devices the grant covers.
func Sites(r *web.Request) *web.Response {
	application, _ := Asking(r.Context())
	ctx := r.Context()
	where, args := grant(application)
	rows, err := db.Select[struct {
		UUID, Name, Timezone string
		Address              *string
		Latitude, Longitude  *float64
		Granted              int64
	}](ctx, `select s.uuid::text as uuid, s.name, s.timezone, s.address, s.latitude::float8 as latitude, s.longitude::float8 as longitude,
		coalesce((select count(*) from public.devices d where `+where+` and d.site_id = s.id), 0) as granted
		from public.entities s
		where s.organization_id = ? and s.archived_at is null and s.entity_type_id in (select id from public.entity_types where key = 'site')
		order by s.name`, append(args, application.OrganizationID)...)
	if err != nil {
		return web.Fail(err)
	}
	data := php.List{}
	for _, row := range rows {
		site := php.NewObject()
		site.Set("uuid", row.UUID)
		site.Set("name", row.Name)
		site.Set("timezone", row.Timezone)
		site.Set("address", text(row.Address))
		site.Set("latitude", float(row.Latitude))
		site.Set("longitude", float(row.Longitude))
		site.Set("granted_devices_count", php.Int(row.Granted))
		data = append(data, site)
	}
	answer := php.NewObject()
	answer.Set("data", data)

	return runtime.JSON(answer)
}

// entitiesPerPage is EntityReadController::PER_PAGE.
const entitiesPerPage = 100

// Entities answers `GET /integration/v1/organizations/{organization}/entities`: the
// entities the application may see, by path, 100 at a time after a cursor: a scope's
// branches and the ancestors that complete their paths, or for a device list the places
// of its devices and theirs.
func Entities(r *web.Request) *web.Response {
	application, _ := Asking(r.Context())
	fields := php.NewObject()
	cursor, sent := api.Query(r)["cursor"]
	if sent {
		fields.Set("cursor", rules.From(cursor))
	}
	if invalid := rules.Validate(fields, [][2]string{{"cursor", "sometimes|string|max:2048"}}); invalid.Any() {
		return invalid.Response()
	}
	var after []any
	if value, sent := fields.Get("cursor"); sent {
		path, id, valid := decodeCursor(rules.String(value))
		if !valid {
			return api.Refused("cursor", "The cursor is not valid.")
		}
		after = []any{path, id}
	}
	ctx := r.Context()
	visible, args := visibleEntities(application)
	query := `select e.id, e.uuid::text as uuid, e.name, e.path, t.key as type_key, p.uuid::text as parent_uuid, v.in_scope
		from public.entities e
		join (` + visible + `) v on v.entity_id = e.id
		join public.entity_types t on t.id = e.entity_type_id
		left join public.entities p on p.id = e.parent_id
		where e.organization_id = ? and e.archived_at is null`
	args = append(args, application.OrganizationID)
	if after != nil {
		query += ` and (e.path, e.id) > (?, ?)`
		args = append(args, after...)
	}
	rows, err := db.Select[struct {
		ID                        int64
		UUID, Name, Path, TypeKey string
		ParentUUID                *string
		InScope                   bool
	}](ctx, query+` order by e.path, e.id limit ?`, append(args, entitiesPerPage+1)...)
	if err != nil {
		return web.Fail(err)
	}
	more := len(rows) > entitiesPerPage
	if more {
		rows = rows[:entitiesPerPage]
	}
	data := php.List{}
	for _, row := range rows {
		entity := php.NewObject()
		entity.Set("uuid", row.UUID)
		entity.Set("name", row.Name)
		entity.Set("path", row.Path)
		entity.Set("type_key", row.TypeKey)
		entity.Set("parent_uuid", text(row.ParentUUID))
		entity.Set("in_scope", row.InScope)
		data = append(data, entity)
	}
	answer := php.NewObject()
	answer.Set("schema_version", "integration-entities.v1")
	answer.Set("data", data)
	var next php.Value
	if more && len(rows) > 0 {
		last := rows[len(rows)-1]
		next = strings.TrimRight(base64.URLEncoding.EncodeToString(php.Encode(php.List{last.Path, php.Int(last.ID)})), "=")
	}
	answer.Set("next_cursor", next)

	return runtime.JSON(answer)
}

// visibleEntities is EntityReadController::visible: entity ids with whether a scope
// covers them.
func visibleEntities(application *Application) (string, []any) {
	if len(application.DeviceUUIDs) > 0 {
		granted, args := grant(application)

		return `select ancestor_id as entity_id, false as in_scope from public.entity_closure
			where descendant_id in (select d.entity_id from public.devices d where ` + granted + ` and d.entity_id is not null)
			group by ancestor_id`, args
	}
	scoped, args := scopedQuery(application)

	return `select entity_id, bool_or(in_scope) as in_scope from (
			select descendant_id as entity_id, true as in_scope from public.entity_closure where ancestor_id in (` + scoped + `)
			union all
			select ancestor_id as entity_id, false as in_scope from public.entity_closure where descendant_id in (` + scoped + `)
		) as u group by entity_id`, append(args, args...)
}

// decodeCursor reads a cursor as PHP does: URL-safe base64 of `[path, id]`, the id a
// whole number.
func decodeCursor(cursor string) (string, int64, bool) {
	raw, err := base64.StdEncoding.DecodeString(padded(strings.NewReplacer("-", "+", "_", "/").Replace(cursor)))
	if err != nil {
		return "", 0, false
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var pair []any
	if decoder.Decode(&pair) != nil || len(pair) < 2 {
		return "", 0, false
	}
	path, isText := pair[0].(string)
	number, isNumber := pair[1].(json.Number)
	if !isText || !isNumber {
		return "", 0, false
	}
	id, err := number.Int64()
	if err != nil {
		return "", 0, false
	}

	return path, id, true
}

func padded(text string) string {
	if missing := len(text) % 4; missing > 0 {
		return text + strings.Repeat("=", 4-missing)
	}

	return text
}

func stamp(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return api.Stamp(*at)
}

func text(value *string) php.Value {
	if value == nil {
		return nil
	}

	return *value
}

func float(value *float64) php.Value {
	if value == nil {
		return nil
	}

	return php.Float(*value)
}
