package devices

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/administration"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// What a workflow's pages read (spec 041, Part 14a): the PHP application's
// WorkflowController lists and overviews, DagController's archive and restore, and
// the runtime's tenant-safe status.

// queryOf is the named query values as Laravel's validator reads them.
func queryOf(r *web.Request, names ...string) *php.Object {
	fields, query := php.NewObject(), api.Query(r)
	for _, name := range names {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}

	return fields
}

// filledText is `$request->filled($name)`'s text, or "" when it is not filled.
func filledText(fields *php.Object, name string) string {
	text, isText := fields.Values[name].(string)
	if !isText || strings.TrimSpace(text) == "" {
		return ""
	}

	return text
}

// archiveFilter is Archivable::scopeArchiveFilter as SQL.
func archiveFilter(filter php.Value) string {
	switch filter {
	case "only":
		return " and w.archived_at is not null"
	case "include":
		return ""
	}

	return " and w.archived_at is null"
}

// lastPage is LengthAwarePaginator::lastPage.
func lastPage(total, perPage int) int {
	return max((total+perPage-1)/perPage, 1)
}

// WorkflowIndex answers GET /v1/organizations/{organization}/workflows: the geofence
// workflows, or every automation with `kind=all`, by id, 25 a page unless `per_page`
// says otherwise. Archived ones are left out unless asked for.
func WorkflowIndex(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return refused
	}
	fields := queryOf(r, "page", "per_page", "search", "kind", "archived")
	if invalid := rules.Validate(fields, [][2]string{
		{"page", "sometimes|integer|min:1"}, {"per_page", "sometimes|integer|min:1|max:100"},
		{"search", "sometimes|nullable|string|max:255"}, {"kind", "sometimes|in:geofence,all"},
		{"archived", "sometimes|nullable|in:only,include"},
	}); invalid.Any() {
		return invalid.Response()
	}
	in := access.In(ctx)
	matching, args := ` from public.automation_workflows w left join public.users archiver on archiver.id = w.archived_by where w.organization_id = ? and (w.workflow->>'schema_version') in (?`, []any{in.OrganizationID, "automation-workflow.v1"}
	if kind, _ := fields.Get("kind"); kind == "all" {
		matching += `, ?`
		args = append(args, "automation-workflow.v2")
	}
	matching += `)`
	if search := filledText(fields, "search"); search != "" {
		matching += ` and w.name like ?`
		args = append(args, "%"+search+"%")
	}
	filter, _ := fields.Get("archived")
	listed := matching + archiveFilter(filter)
	perPage := 25
	if value, sent := fields.Get("per_page"); sent && value != nil {
		perPage = int(rules.Whole(value))
	}
	page := api.PageNumber(r)
	total, err := db.SelectOne[int](ctx, `select count(*)`+listed, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[workflowRow](ctx, `select `+workflowColumns+listed+` order by w.id limit ? offset ?`, append(append([]any{}, args...), perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	archived, err := db.SelectOne[int](ctx, `select count(*)`+matching+` and w.archived_at is not null`, args...)
	if err != nil {
		return web.Fail(err)
	}
	items := php.List{}
	for _, row := range rows {
		view, err := geofenceView(row)
		if err != nil {
			return web.Fail(err)
		}
		archiveState(view, row)
		kind := "geofence"
		if row.automation() {
			kind = "automation"
		}
		view.Set("kind", kind)
		items = append(items, view)
	}
	answer := data(items)
	answer.Set("meta", pairs("current_page", php.Int(page), "last_page", php.Int(lastPage(total, perPage)), "total", php.Int(total),
		"archived_count", php.Int(archived)))

	return runtime.JSON(answer)
}

// WorkflowNodeTypes answers GET /v1/organizations/{organization}/workflows/node-types:
// the runtime's geofence workflow nodes, for someone who manages devices.
func WorkflowNodeTypes(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceManage); refused != nil {
		return refused
	}
	types, refused, err := runtime.Get(ctx, "/internal/rules/node-types", nil)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}

	return runtime.JSON(data(types))
}

// WorkflowTransitions answers GET /v1/organizations/{organization}/workflows/{workflow}/transitions:
// what the runtime reported of the workflow's deployments, newest first, as reported.
func WorkflowTransitions(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := ownedAllowed(r, access.In(ctx).Workflow.OrganizationID, authorization.DeviceView)
	if refused != nil {
		return refused
	}
	fields := queryOf(r, "page", "per_page")
	if invalid := rules.Validate(fields, [][2]string{{"page", "sometimes|integer|min:1"}, {"per_page", "sometimes|integer|min:1|max:100"}}); invalid.Any() {
		return invalid.Response()
	}
	perPage := 25
	if value, sent := fields.Get("per_page"); sent && value != nil {
		perPage = int(rules.Whole(value))
	}
	page := api.PageNumber(r)
	where := ` from public.automation_transitions where automation_deployment_id in (select id from public.automation_deployments where automation_workflow_id = ?)`
	total, err := db.SelectOne[int](ctx, `select count(*)`+where, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[string](ctx, `select transition::text`+where+` order by received_at desc, id limit ? offset ?`, in.Workflow.ID, perPage, (page-1)*perPage)
	if err != nil {
		return web.Fail(err)
	}
	items := php.List{}
	for _, row := range rows {
		decoded, _ := php.Decode([]byte(row))
		items = append(items, decoded)
	}
	answer := data(items)
	answer.Set("meta", pairs("current_page", php.Int(page), "last_page", php.Int(lastPage(total, perPage)), "total", php.Int(total)))

	return runtime.JSON(answer)
}

// WorkflowExecution answers GET /v1/organizations/{organization}/workflows/{workflow}/execution:
// what the runtime says of the deployment that runs, or null when none does. An
// automation's stopped reason is described for the person who can fix it.
func WorkflowExecution(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	automation := w.automation()
	if automation {
		_, refused := workflowAllowed(r, authorization.WorkflowView)
		if refused != nil {
			return refused
		}
	} else if _, refused := ownedAllowed(r, w.OrganizationID, authorization.DeviceView); refused != nil {
		return refused
	}
	if w.Applied == nil {
		return runtime.JSON(data(nil))
	}
	path := "/internal/workflows/execution"
	if automation {
		path = "/internal/dag/execution"
	}
	execution, refused, err := runtime.Get(ctx, path, []runtime.Param{{Name: "operation_uuid", Value: w.Applied}, {Name: "organization_uuid", Value: &in.OrganizationUUID}})
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	if !automation {
		answer := pairs("operation_uuid", *w.Applied)
		answer.Set("data", execution)

		return runtime.JSON(answer)
	}
	if object, isArray := php.ObjectOf(execution); isArray {
		if reason, isText := object.Values["stopped_reason"].(string); isText {
			graph, err := w.graph()
			if err != nil {
				return web.Fail(err)
			}
			described, err := describeDiagnostic(ctx, &reason, graph, w.OrganizationID)
			if err != nil {
				return web.Fail(err)
			}
			object.Set("stopped_reason", described)
			execution = php.Array(object)
		}
	}

	return runtime.JSON(data(execution))
}

// WorkflowLocationOverview answers GET /v1/organizations/{organization}/workflows/{workflow}/location-overview:
// the workflow, where it stands, and the runtime's snapshot of the device it follows
// while a deployment runs.
func WorkflowLocationOverview(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := ownedAllowed(r, access.In(ctx).Workflow.OrganizationID, authorization.DeviceView)
	if refused != nil {
		return refused
	}
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	var snapshot php.Value
	if w.Applied != nil {
		found, err := db.Select[struct{ Definition *string }](ctx, `select definition::text as definition from public.automation_deployments
			where automation_workflow_id = ? and uuid = ? limit 1`, w.ID, *w.Applied)
		if err != nil {
			return web.Fail(err)
		}
		if len(found) == 0 {
			return api.Message(http.StatusNotFound, "No query results for model ["+php.Deployment+"].")
		}
		// `$definition['binding']['device_uuid'] ?? ''`, compared with a uuid column.
		device := ""
		if definition, isArray := php.ObjectOf(jsonColumn(found[0].Definition)); isArray {
			if binding, isBinding := php.ObjectOf(definition.Values["binding"]); isBinding {
				if uuid := binding.Values["device_uuid"]; uuid != nil {
					device = rules.String(uuid)
				}
			}
		}
		devices, err := db.Select[int64](ctx, `select id from public.devices where organization_id = ? and uuid = ?::uuid limit 1`, w.OrganizationID, device)
		if err != nil {
			return web.Fail(err)
		}
		if len(devices) == 0 {
			return api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"].")
		}
		retention, err := administration.EffectiveRetentionOf(ctx, w.OrganizationID)
		if err != nil {
			return web.Fail(err)
		}
		days := strconv.Itoa(retention.Days)
		answer, refused, err := runtime.Get(ctx, "/internal/workflows/location-overview", []runtime.Param{
			{Name: "operation_uuid", Value: w.Applied}, {Name: "organization_uuid", Value: &in.OrganizationUUID}, {Name: "retention_days", Value: &days}})
		if err != nil {
			return web.Fail(err)
		}
		if refused != nil {
			return refused
		}
		snapshot = answer
	}
	status := w.DeploymentStatus
	if status == "" {
		status = "inactive"
	}

	return runtime.JSON(data(pairs("workflow_uuid", w.UUID, "workflow_name", w.Name, "deployment_status", status,
		"operation_uuid", textOrNull(w.Applied), "snapshot", snapshot)))
}

// WorkflowAlertOverview answers GET /v1/organizations/{organization}/workflows/{workflow}/alert-overview:
// how many of the workflow's alerts are active and unacknowledged, and its ten newest.
func WorkflowAlertOverview(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := ownedAllowed(r, access.In(ctx).Workflow.OrganizationID, authorization.DeviceView)
	if refused != nil {
		return refused
	}
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	checked := date.Now(ctx)
	counts, err := db.SelectOne[struct {
		Total          int64
		Active         int64
		Unacknowledged int64
	}](ctx, `select count(*) as total, coalesce(sum(case when cleared_at is null then 1 else 0 end), 0) as active,
		coalesce(sum(case when cleared_at is null and acknowledged_at is null then 1 else 0 end), 0) as unacknowledged
		from public.automation_alerts where organization_id = ? and automation_workflow_id = ?`, in.OrganizationID, w.ID)
	if err != nil {
		return web.Fail(err)
	}
	recent, err := db.Select[struct {
		UUID           string
		Episode        int64
		ActivatedAt    *time.Time
		ClearedAt      *time.Time
		AcknowledgedAt *time.Time
	}](ctx, `select uuid::text as uuid, episode, activated_at, cleared_at, acknowledged_at from public.automation_alerts
		where organization_id = ? and automation_workflow_id = ? order by id desc limit 10`, in.OrganizationID, w.ID)
	if err != nil {
		return web.Fail(err)
	}
	alerts := php.List{}
	for _, alert := range recent {
		alerts = append(alerts, pairs("uuid", alert.UUID, "episode", php.Int(alert.Episode), "activated_at", textOrNull(api.StampOrNull(alert.ActivatedAt)),
			"cleared_at", textOrNull(api.StampOrNull(alert.ClearedAt)), "acknowledged_at", textOrNull(api.StampOrNull(alert.AcknowledgedAt))))
	}

	return runtime.JSON(data(pairs("workflow_uuid", w.UUID, "workflow_name", w.Name, "checked_at", iso8601(&checked),
		"active", php.Int(counts.Active), "unacknowledged_active", php.Int(counts.Unacknowledged), "total", php.Int(counts.Total), "recent", alerts)))
}

// runtimeStatusKey keeps the last status for ten seconds, as `devices.runtime-status`.
const runtimeStatusKey = "devices.runtime-status"

// runtimeStatus is RuntimeStatus::current's answer, in its order.
type runtimeStatus struct {
	State           string  `json:"state"`
	LiveData        string  `json:"live_data"`
	Automations     string  `json:"automations"`
	AutomationFault *string `json:"automation_fault"`
	Since           *string `json:"since"`
	CheckedAt       string  `json:"checked_at"`
}

// RuntimeStatus answers GET /v1/organizations/{organization}/runtime-status: a summary
// of the shared device runtime any member may read, kept for ten seconds. Broker and
// tenant details stay out.
func RuntimeStatus(r *web.Request) *web.Response {
	ctx := r.Context()
	status, err := currentRuntimeStatus(ctx)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": status})
}

func currentRuntimeStatus(ctx context.Context) (runtimeStatus, error) {
	if kept, found, err := cache.Get[runtimeStatus](ctx, runtimeStatusKey); err != nil || found {
		return kept, err
	}
	now := date.Now(ctx)
	status := runtimeStatus{CheckedAt: iso8601(&now).(string)}
	answer, refused, err := runtime.Get(ctx, "/internal/status", nil)
	if err != nil {
		return status, err
	}
	if refused != nil {
		status.State, status.LiveData, status.Automations = "unavailable", "unavailable", "unknown"
	} else {
		reported, _ := php.ObjectOf(answer)
		if reported == nil {
			reported = php.NewObject()
		}
		// `(array) ($status['workflows'] ?? [])`: anything else is no state and no fault.
		workflows, _ := php.ObjectOf(reported.Values["workflows"])
		if workflows == nil {
			workflows = php.NewObject()
		}
		fault, _ := php.ObjectOf(workflows.Values["fault"])
		if fault == nil {
			fault = php.NewObject()
		}
		storage, messaging := reported.Values["storage"], reported.Values["messaging"]
		status.LiveData = "unavailable"
		if storage == "ok" && messaging == "ok" {
			status.LiveData = "available"
		}
		status.Automations = "unknown"
		if state, isText := workflows.Values["state"].(string); isText && (state == "running" || state == "delayed" || state == "paused") {
			status.Automations = state
		}
		switch {
		case storage != "ok":
			status.State = "unavailable"
		case status.LiveData == "available" && status.Automations != "paused":
			status.State = "operational"
		default:
			status.State = "degraded"
		}
		if code, isText := fault.Values["code"].(string); isText {
			status.AutomationFault = &code
		}
		if since, isText := fault.Values["since"].(string); isText {
			status.Since = &since
		}
	}

	return status, cache.Put(ctx, runtimeStatusKey, status, 10*time.Second)
}

// ArchiveWorkflow answers POST /v1/organizations/{organization}/workflows/{workflow}/archive:
// the automation is turned off, then hidden from lists. Archiving is no draft edit, so
// the automation keeps when its draft last changed.
func ArchiveWorkflow(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := workflowAllowed(r, authorization.WorkflowManage)
	if refused != nil {
		return refused
	}
	if _, refused := workflowAllowed(r, authorization.WorkflowActivate); refused != nil {
		return refused
	}
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	if !w.automation() {
		return api.Message(http.StatusUnprocessableEntity, "Only automations can be archived.")
	}

	return archiving(r, in, true)
}

// RestoreWorkflow answers POST /v1/organizations/{organization}/workflows/{workflow}/restore:
// an archived automation comes back to the lists, still off.
func RestoreWorkflow(r *web.Request) *web.Response {
	in, refused := workflowAllowed(r, authorization.WorkflowManage)
	if refused != nil {
		return refused
	}

	return archiving(r, in, false)
}

func archiving(r *web.Request, in *access.Context, archive bool) *web.Response {
	ctx := r.Context()
	var after workflowRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.SelectOne[int64](ctx, `select id from public.automation_workflows where id = ? for update`, in.Workflow.ID); err != nil {
			return err
		}
		w, err := loadWorkflow(ctx, in.Workflow.ID)
		if err != nil {
			return err
		}
		action := ""
		switch {
		case archive && w.ArchivedAt == nil:
			// The runtime runs the applied deployment until a disable succeeds; a pending
			// disable is already turning it off, while a pending activation must finish first.
			if w.Pending != nil {
				if w.Desired != nil {
					return refuse(api.Message(http.StatusConflict, "This automation is being activated. Archive it once that finishes."))
				}
			} else if w.Desired != nil || w.Applied != nil {
				operation, err := db.SelectOne[string](ctx, `select gen_random_uuid()::text`)
				if err != nil {
					return err
				}
				request := deployRequest{operation: operation, target: "inactive", revision: php.Int(w.DraftRevision), expected: php.Int(w.DeploymentGeneration), grants: php.List{}}
				if _, err := requestDeployment(ctx, deployerOf(in), w, request, nil, nil, true); err != nil {
					return err
				}
			}
			if _, err := db.Exec(ctx, `update public.automation_workflows set archived_at = ?, archived_by = ? where id = ?`,
				date.Now(ctx).UTC().Truncate(time.Second), in.User.ID, w.ID); err != nil {
				return err
			}
			action = "workflow.archived"
		case !archive && w.ArchivedAt != nil:
			if _, err := db.Exec(ctx, `update public.automation_workflows set archived_at = null, archived_by = null where id = ?`, w.ID); err != nil {
				return err
			}
			action = "workflow.unarchived"
		}
		if after, err = loadWorkflow(ctx, w.ID); err != nil {
			return err
		}
		if action == "" {
			return nil
		}
		organization := in.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: action, Organization: &organization, Actor: &in.User.ID,
			Subject: &audit.Subject{Type: php.Workflow, ID: after.ID, UUID: after.UUID, Name: after.Name}})
	})
	if answer := answerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}
	state := pairs("uuid", after.UUID)
	archiveState(state, after)

	return runtime.JSON(data(state))
}
