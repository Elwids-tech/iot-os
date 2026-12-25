package devices

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/domain/moves"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// An organization's automations (spec 008, 011, 031, 040): the PHP application's
// WorkflowController and DagController. A geofence workflow is schema v1 and answers
// as WorkflowController shows it; an automation is schema v2 and answers as
// DagController does, with what its editor needs to know about its deployments.

// workflowArchived is DagAuthoring::ARCHIVED.
const workflowArchived = "This automation is archived. Restore it before making changes."

// automationsOff is DagAuthorization::OFF.
const automationsOff = "Automations are turned off in this organization."

// errNotAWorkflow is a stored graph PHP cannot read as the array it expects.
var errNotAWorkflow = errors.New("a stored automation is not the array PHP expects")

// workflowRow is one automation as the views read it.
type workflowRow struct {
	ID                   int64
	UUID                 string
	OrganizationID       int64
	Name                 string
	DraftRevision        int64
	Workflow             string
	DefinitionHash       string
	DeploymentGeneration int64
	DeploymentStatus     string
	Desired              *string
	Applied              *string
	Pending              *string
	Layout               *string
	LayoutRevision       int64
	ArchivedAt           *time.Time
	ArchivedBy           *int64
	ArchiverName         *string
	ArchivedByMoveID     *int64
	AlertsMutedAt        *time.Time
	AlertsMutedUntil     *time.Time
	AlertsMutedBy        *int64
	MuterName            *string
}

const workflowColumns = `w.id, w.uuid::text as uuid, w.organization_id, w.name, w.draft_revision, w.workflow::text as workflow, w.definition_hash,
	w.deployment_generation, w.deployment_status, w.desired_deployment_uuid::text as desired, w.applied_deployment_uuid::text as applied,
	w.pending_operation_uuid::text as pending, w.layout::text as layout, w.layout_revision, w.archived_at, w.archived_by,
	archiver.name as archiver_name, w.archived_by_move_id, w.alerts_muted_at, w.alerts_muted_until, w.alerts_muted_by,
	(select muter.name from public.users muter where muter.id = w.alerts_muted_by) as muter_name`

func loadWorkflow(ctx context.Context, id int64) (workflowRow, error) {
	return db.SelectOne[workflowRow](ctx, `select `+workflowColumns+` from public.automation_workflows w
		left join public.users archiver on archiver.id = w.archived_by where w.id = ?`, id)
}

// graph is the stored graph as PHP's `array` cast reads it.
func (w workflowRow) graph() (*php.Object, error) {
	decoded, isJSON := php.Decode([]byte(w.Workflow))
	graph, isArray := php.ObjectOf(decoded)
	if !isJSON || !isArray {
		return nil, errNotAWorkflow
	}

	return graph, nil
}

// automation is whether the workflow is a DAG automation (schema v2), not a geofence.
func (w workflowRow) automation() bool {
	graph, err := w.graph()
	if err != nil {
		return false
	}
	version, _ := graph.Get("schema_version")

	return version == "automation-workflow.v2"
}

// jsonColumn is a json column as PHP's `array` cast reads it, or null.
func jsonColumn(text *string) php.Value {
	if text == nil {
		return nil
	}
	decoded, _ := php.Decode([]byte(*text))

	return decoded
}

// workflowAllowed is DagAuthorization::authorize for the path's automation: another
// organization's is not found, then the permission is asked for.
func workflowAllowed(r *web.Request, permission string) (*access.Context, *web.Response) {
	in := access.In(r.Context())
	if in.Workflow != nil && in.Workflow.OrganizationID != in.OrganizationID {
		return nil, api.Message(http.StatusNotFound, "")
	}
	if refused := access.Authorize(r.Context(), permission); refused != nil {
		return nil, refused
	}

	return in, nil
}

// automationsEnabled is DagAuthorization::enabled: authoring, simulating and
// activating need automations turned on in the organization.
func automationsEnabled(ctx context.Context, organization int64) (*web.Response, error) {
	on, err := db.Select[int](ctx, `select 1 from public.automation_settings where organization_id = ? and enabled = true limit 1`, organization)
	if err != nil || len(on) > 0 {
		return nil, err
	}

	return api.Message(http.StatusForbidden, automationsOff), nil
}

// dagView is DagController::view: the automation, where it stands, and what its
// editor names about it.
func dagView(ctx context.Context, w workflowRow) (*php.Object, error) {
	graph, err := w.graph()
	if err != nil {
		return nil, err
	}
	view := php.NewObject()
	view.Set("uuid", w.UUID)
	view.Set("name", w.Name)
	view.Set("draft_revision", php.Int(w.DraftRevision))
	view.Set("workflow", graph)
	view.Set("definition_hash", w.DefinitionHash)
	view.Set("layout", jsonColumn(w.Layout))
	view.Set("layout_revision", php.Int(w.LayoutRevision))
	view.Set("deployment_generation", php.Int(w.DeploymentGeneration))
	view.Set("deployment_status", w.DeploymentStatus)
	view.Set("desired_deployment_uuid", textOrNull(w.Desired))
	view.Set("applied_deployment_uuid", textOrNull(w.Applied))
	view.Set("pending_operation_uuid", textOrNull(w.Pending))
	archiveState(view, w)

	var movedTo php.Value
	if w.ArchivedByMoveID != nil {
		names, err := moves.AutomationsMovedTo(ctx, []int64{w.ID})
		if err != nil {
			return nil, err
		}
		if name, found := names[w.ID]; found {
			movedTo = name
		}
	}
	view.Set("moved_to", movedTo)
	moved, err := moves.Among(ctx, w.OrganizationID, boundDevices(graph))
	if err != nil {
		return nil, err
	}
	view.Set("moved_devices", moved)

	latest, err := db.Select[struct{ Diagnostic *string }](ctx, `select diagnostic from public.automation_deployments
		where automation_workflow_id = ? order by generation desc limit 1`, w.ID)
	if err != nil {
		return nil, err
	}
	var diagnostic *string
	if len(latest) > 0 {
		diagnostic = latest[0].Diagnostic
	}
	described, err := describeDiagnostic(ctx, diagnostic, graph, w.OrganizationID)
	if err != nil {
		return nil, err
	}
	view.Set("deployment_diagnostic", described)

	// The draft revision that runs (or is being applied), and why its commands are held.
	var active, held php.Value
	if w.Desired != nil {
		desired, err := db.Select[struct {
			DraftRevision int64
			CommandsHeld  *string
		}](ctx, `select draft_revision, commands_held::text as commands_held from public.automation_deployments where uuid = ? limit 1`, *w.Desired)
		if err != nil {
			return nil, err
		}
		if len(desired) > 0 {
			active = php.Int(desired[0].DraftRevision)
			if desired[0].CommandsHeld != nil && *desired[0].CommandsHeld != "" {
				held = jsonColumn(desired[0].CommandsHeld)
			}
		}
	}
	view.Set("active_revision", active)
	view.Set("commands_held", held)
	view.Set("alert_mute", alertMute(ctx, w))

	return view, nil
}

// archiveState is Archivable::archiveState.
func archiveState(view *php.Object, w workflowRow) {
	var at, by php.Value
	if w.ArchivedAt != nil {
		at = api.Stamp(*w.ArchivedAt)
		if w.ArchivedBy != nil {
			archiver := php.NewObject()
			archiver.Set("user_id", php.Int(*w.ArchivedBy))
			archiver.Set("name", textOrNull(w.ArchiverName))
			by = archiver
		}
	}
	view.Set("archived_at", at)
	view.Set("archived_by", by)
}

// geofenceView is WorkflowController::view: a geofence workflow, whose nodes with no
// settings show an empty object as the runtime reads them.
func geofenceView(w workflowRow) (*php.Object, error) {
	graph, err := w.graph()
	if err != nil {
		return nil, err
	}
	if nodes, found := graph.Get("nodes"); found {
		if list, isArray := php.ObjectOf(nodes); isArray {
			for _, key := range list.Keys {
				node, isNode := php.ObjectOf(list.Values[key])
				if !isNode {
					continue
				}
				if config, has := node.Get("config"); has && emptyArray(config) {
					node.Set("config", php.NewObject())
					list.Values[key] = node
				}
			}
			graph.Set("nodes", php.Array(list))
		}
	}
	view := php.NewObject()
	view.Set("uuid", w.UUID)
	view.Set("name", w.Name)
	view.Set("status", "draft")
	view.Set("draft_revision", php.Int(w.DraftRevision))
	view.Set("workflow", graph)
	view.Set("definition_hash", w.DefinitionHash)
	view.Set("deployment_generation", php.Int(w.DeploymentGeneration))
	view.Set("deployment_status", w.DeploymentStatus)
	view.Set("desired_deployment_uuid", textOrNull(w.Desired))
	view.Set("applied_deployment_uuid", textOrNull(w.Applied))
	view.Set("pending_operation_uuid", textOrNull(w.Pending))

	return view, nil
}

func emptyArray(value php.Value) bool {
	switch value := value.(type) {
	case php.List:
		return len(value) == 0
	case *php.Object:
		return len(value.Keys) == 0
	}

	return false
}

func textOrNull(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

// boundDevices is WorkflowRewrite::devices: the device UUIDs the bindings name, each
// once, in order.
func boundDevices(graph *php.Object) []string {
	bindings, _ := graph.Get("bindings")
	list, isArray := php.ObjectOf(bindings)
	if !isArray {
		return nil
	}
	var uuids []string
	seen := map[string]bool{}
	for _, key := range list.Keys {
		binding, isBinding := php.ObjectOf(list.Values[key])
		if !isBinding {
			continue
		}
		if uuid, isText := binding.Values["device_uuid"].(string); isText && !seen[uuid] {
			seen[uuid] = true
			uuids = append(uuids, uuid)
		}
	}

	return uuids
}

// reviewRequired is DagDiagnostic::REVIEW.
const reviewRequired = "device_review_required"

// describeDiagnostic is DagDiagnostic::forWorkflow: what an activation diagnostic or
// suspension reason means for the person who can fix it.
func describeDiagnostic(ctx context.Context, reason *string, graph *php.Object, organization int64) (php.Value, error) {
	if reason == nil {
		return nil, nil
	}
	if !strings.HasPrefix(*reason, reviewRequired) {
		return *reason, nil
	}
	role := strings.Trim((*reason)[len(reviewRequired):], ": ")
	var device *string
	bindings, _ := graph.Get("bindings")
	if list, isArray := php.ObjectOf(bindings); isArray {
		// firstWhere compares loosely; a role is text on both sides.
		for _, key := range list.Keys {
			binding, isBinding := php.ObjectOf(list.Values[key])
			if !isBinding {
				continue
			}
			if named, _ := binding.Get("role"); named != nil && rules.String(named) == role {
				if uuid, isText := binding.Values["device_uuid"].(string); isText {
					device = &uuid
				}

				break
			}
		}
	}
	subject := "A bound device"
	if device != nil {
		names, err := db.Select[string](ctx, `select name from public.devices where organization_id = ? and uuid::text = ? limit 1`, organization, *device)
		if err != nil {
			return nil, err
		}
		if len(names) > 0 {
			subject = `Device "` + names[0] + `"`
		}
	}

	return subject + " needs review because its source stopped announcing the metrics its configuration was approved for." +
		" Review clears when the source announces them again or when you activate the device’s configuration." +
		" Then activate this automation again.", nil
}

// ShowWorkflow answers GET /v1/organizations/{organization}/workflows/{workflow}.
func ShowWorkflow(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	var view *php.Object
	if w.automation() {
		if _, refused := workflowAllowed(r, authorization.WorkflowView); refused != nil {
			return refused
		}
		view, err = dagView(ctx, w)
	} else {
		if _, refused := ownedAllowed(r, in.Workflow.OrganizationID, authorization.DeviceView); refused != nil {
			return refused
		}
		view, err = geofenceView(w)
	}
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(data(view))
}

// ownedAllowed is DeviceAuthorization::authorize with a resource: another
// organization's is not found, then the permission is asked for.
func ownedAllowed(r *web.Request, owner int64, permission string) (*access.Context, *web.Response) {
	in := access.In(r.Context())
	if owner != in.OrganizationID {
		return nil, api.Message(http.StatusNotFound, "")
	}
	if refused := access.Authorize(r.Context(), permission); refused != nil {
		return nil, refused
	}

	return in, nil
}

func data(value php.Value) *php.Object {
	answer := php.NewObject()
	answer.Set("data", value)

	return answer
}

// strictInt is `$stored === $sent` for a revision: only an integer equal to it.
func strictInt(sent php.Value, stored int64) bool {
	number, isInt := sent.(php.Int)

	return isInt && int64(number) == stored
}

// boolOf is the value Laravel's `boolean` rule let through, as the database takes it.
func boolOf(value php.Value) bool { return input.Bool(value) }

// AutomationSettings answers GET and PUT /v1/organizations/{organization}/workflows/dag/settings:
// whether automations run in the organization, and the switch that stops them all.
func AutomationSettings(r *web.Request) *web.Response {
	ctx := r.Context()
	permission := authorization.WorkflowView
	if r.Method == http.MethodPut {
		permission = authorization.WorkflowActivate
	}
	in, refused := workflowAllowed(r, permission)
	if refused != nil {
		return refused
	}
	if _, err := db.Exec(ctx, `insert into public.automation_settings (organization_id) values (?) on conflict do nothing`, in.OrganizationID); err != nil {
		return web.Fail(err)
	}
	if r.Method == http.MethodPut {
		fields := commandFields(r)
		if invalid := rules.Validate(fields, [][2]string{
			{"revision", "required|integer|min:0"},
			{"enabled", "required|boolean"},
			{"stopped", "required|boolean"},
		}); invalid.Any() {
			return invalid.Response()
		}
		revision, _ := fields.Get("revision")
		enabled, _ := fields.Get("enabled")
		stopped, _ := fields.Get("stopped")
		err := db.Transaction(ctx, func(ctx context.Context) error {
			current, err := db.SelectOne[int64](ctx, `select revision from public.automation_settings where organization_id = ? for update`, in.OrganizationID)
			if err != nil {
				return err
			}
			if !strictInt(revision, current) {
				return refuse(api.Message(http.StatusConflict, "Settings changed."))
			}
			if _, err := db.Exec(ctx, `update public.automation_settings set enabled = ?, stopped = ?, revision = ? where organization_id = ?`,
				boolOf(enabled), boolOf(stopped), current+1, in.OrganizationID); err != nil {
				return err
			}
			if !boolOf(enabled) || boolOf(stopped) {
				if _, err := db.Exec(ctx, `update public.automation_actions set status = 'cancelled', diagnostic = 'Organization automation stopped.', updated_at = ?
					where organization_id = ? and status = 'accepted'`, date.Now(ctx).UTC().Truncate(time.Second), in.OrganizationID); err != nil {
					return err
				}
			}
			organization := in.OrganizationID

			return audit.Record(ctx, audit.Entry{Action: "automation.settings_changed", Organization: &organization, Actor: &in.User.ID,
				Details: map[string]any{"revision": revision, "enabled": enabled, "stopped": stopped}})
		})
		if answer := answerOf(err); answer != nil {
			return answer
		} else if err != nil {
			return web.Fail(err)
		}
	}
	settings, err := db.SelectOne[struct {
		OrganizationID int64
		Enabled        bool
		Stopped        bool
		Revision       int64
	}](ctx, `select organization_id, enabled, stopped, revision from public.automation_settings where organization_id = ?`, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	view := php.NewObject()
	view.Set("organization_id", php.Int(settings.OrganizationID))
	view.Set("enabled", settings.Enabled)
	view.Set("stopped", settings.Stopped)
	view.Set("revision", php.Int(settings.Revision))

	return runtime.JSON(data(view))
}

// WorkflowLayout answers PUT /v1/organizations/{organization}/workflows/{workflow}/layout:
// where the editor draws the nodes, its viewport and the nodes' names. None of it
// reaches the deployed definition.
func WorkflowLayout(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := workflowAllowed(r, authorization.WorkflowManage)
	if refused != nil {
		return refused
	}
	fields := commandFields(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"layout_revision", "required|integer|min:0"},
		{"layout", "required|array:positions,viewport,labels"},
		{"layout.positions", "present|array|max:100"},
		{"layout.labels", "sometimes|array|max:100"},
		{"layout.labels.*", "string|max:80"},
		{"layout.positions.*", "array:x,y"},
		{"layout.positions.*.x", "required|numeric|between:-100000,100000"},
		{"layout.positions.*.y", "required|numeric|between:-100000,100000"},
		{"layout.viewport", "sometimes|array:x,y,zoom"},
		{"layout.viewport.x", "required_with:layout.viewport|numeric"},
		{"layout.viewport.y", "required_with:layout.viewport|numeric"},
		{"layout.viewport.zoom", "required_with:layout.viewport|numeric|between:0.1,4"},
	}); invalid.Any() {
		return invalid.Response()
	}
	revision, _ := fields.Get("layout_revision")
	layout, _ := fields.Get("layout")
	err := db.Transaction(ctx, func(ctx context.Context) error {
		current, err := db.SelectOne[struct {
			LayoutRevision int64
			ArchivedAt     *time.Time
		}](ctx, `select layout_revision, archived_at from public.automation_workflows where id = ? for update`, in.Workflow.ID)
		if err != nil {
			return err
		}
		if current.ArchivedAt != nil {
			return refuse(api.Message(http.StatusConflict, workflowArchived))
		}
		if !strictInt(revision, current.LayoutRevision) {
			return refuse(api.Message(http.StatusConflict, "Layout changed."))
		}
		_, err = db.Exec(ctx, `update public.automation_workflows set layout = ?::json, layout_revision = ?, updated_at = ? where id = ?`,
			php.EncodeStored(layout, false), current.LayoutRevision+1, date.Now(ctx).UTC().Truncate(time.Second).Format(time.DateTime), in.Workflow.ID)

		return err
	})
	if answer := answerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	view, err := dagView(ctx, w)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(data(view))
}

// WorkflowActions answers GET /v1/organizations/{organization}/workflows/{workflow}/actions:
// what the automation's deployments asked for, newest first, as stored.
func WorkflowActions(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := workflowAllowed(r, authorization.WorkflowView)
	if refused != nil {
		return refused
	}
	const perPage = 25
	page := api.PageNumber(r)
	where := `automation_deployment_id in (select id from public.automation_deployments where automation_workflow_id = ?)`
	total, err := db.SelectOne[int](ctx, `select count(*) from public.automation_actions where `+where, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[struct {
		ID                     string
		OrganizationID         int64
		AutomationDeploymentID int64
		NodeID                 string
		Kind                   string
		Status                 string
		Intent                 *string
		CommandUUID            *string
		Diagnostic             *string
		ExpiresAt              *time.Time
		CreatedAt              *time.Time
		UpdatedAt              *time.Time
		DispatchAuthorizedAt   *time.Time
	}](ctx, `select id, organization_id, automation_deployment_id, node_id, kind, status, intent::text as intent, command_uuid::text as command_uuid,
			diagnostic, expires_at, created_at, updated_at, dispatch_authorized_at
		from public.automation_actions where `+where+` order by created_at desc limit ? offset ?`, in.Workflow.ID, perPage, (page-1)*perPage)
	if err != nil {
		return web.Fail(err)
	}
	items := php.List{}
	for _, row := range rows {
		item := php.NewObject()
		item.Set("id", row.ID)
		item.Set("organization_id", php.Int(row.OrganizationID))
		item.Set("automation_deployment_id", php.Int(row.AutomationDeploymentID))
		item.Set("node_id", row.NodeID)
		item.Set("kind", row.Kind)
		item.Set("status", row.Status)
		item.Set("intent", textOrNull(row.Intent))
		item.Set("command_uuid", textOrNull(row.CommandUUID))
		item.Set("diagnostic", textOrNull(row.Diagnostic))
		item.Set("expires_at", textOrNull(pgText(row.ExpiresAt)))
		item.Set("created_at", textOrNull(pgText(row.CreatedAt)))
		item.Set("updated_at", textOrNull(pgText(row.UpdatedAt)))
		item.Set("dispatch_authorized_at", textOrNull(pgText(row.DispatchAuthorizedAt)))
		items = append(items, item)
	}
	meta := php.NewObject()
	meta.Set("current_page", php.Int(page))
	meta.Set("last_page", php.Int(max((total+perPage-1)/perPage, 1)))
	meta.Set("total", php.Int(total))
	answer := data(items)
	answer.Set("meta", meta)

	return runtime.JSON(answer)
}

// AutomationHealth answers GET /v1/organizations/{organization}/workflows/dag/health:
// what the runtime says of the organization's automations, with its actions counted
// by status.
func AutomationHealth(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := workflowAllowed(r, authorization.WorkflowView)
	if refused != nil {
		return refused
	}
	answer, refusedByRuntime, err := runtime.Get(ctx, "/internal/dag/health", []runtime.Param{{Name: "organization_uuid", Value: &in.OrganizationUUID}})
	if err != nil {
		return web.Fail(err)
	}
	if refusedByRuntime != nil {
		return refusedByRuntime
	}
	counts, err := db.Select[struct {
		Status string
		Count  int64
	}](ctx, `select status, count(*) as count from public.automation_actions where organization_id = ? group by status`, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	// pluck('count', 'status'): an object of counts, or an empty list when there are none.
	var actions php.Value = php.List{}
	if len(counts) > 0 {
		byStatus := php.NewObject()
		for _, count := range counts {
			byStatus.Set(count.Status, php.Int(count.Count))
		}
		actions = php.Array(byStatus)
	}
	health, isArray := php.ObjectOf(answer)
	if !isArray {
		health = php.NewObject()
	}
	health.Set("actions", actions)

	return runtime.JSON(data(php.Array(health)))
}

// WorkflowDeployment answers GET /v1/organizations/{organization}/workflows/{workflow}/deployments/{operation}:
// the automation and one of its deployments.
func WorkflowDeployment(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	if w.automation() {
		if _, refused := workflowAllowed(r, authorization.WorkflowView); refused != nil {
			return refused
		}
	} else if _, refused := ownedAllowed(r, in.Workflow.OrganizationID, authorization.DeviceView); refused != nil {
		return refused
	}
	deployment, err := deploymentViewOf(ctx, in.Workflow.ID, r.PathValue("operation"))
	if err != nil {
		return web.Fail(err)
	}
	if deployment == nil {
		return api.Message(http.StatusNotFound, "No query results for model ["+php.Deployment+"].")
	}
	var view *php.Object
	if w.automation() {
		view, err = dagView(ctx, w)
	} else {
		view, err = geofenceView(w)
	}
	if err != nil {
		return web.Fail(err)
	}
	answer := data(view)
	answer.Set("deployment", deployment)

	return runtime.JSON(answer)
}

// deploymentViewOf is WorkflowController::deploymentView of one of the automation's
// deployments, or nil when it has none by that UUID. Deployments keep no timestamps
// of their own, so their times are PostgreSQL's text.
func deploymentViewOf(ctx context.Context, workflow int64, uuid string) (*php.Object, error) {
	found, err := db.Select[struct {
		UUID           string
		Generation     int64
		DraftRevision  int64
		Target         string
		DefinitionHash *string
		Status         string
		StoppedReason  *string
		Diagnostic     *string
		CreatedAt      time.Time
		CompletedAt    *time.Time
	}](ctx, `select uuid::text as uuid, generation, draft_revision, target, definition_hash, status, stopped_reason, diagnostic, created_at, completed_at
		from public.automation_deployments where automation_workflow_id = ? and uuid::text = ? limit 1`, workflow, uuid)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	d := found[0]
	view := php.NewObject()
	view.Set("uuid", d.UUID)
	view.Set("generation", php.Int(d.Generation))
	view.Set("draft_revision", php.Int(d.DraftRevision))
	view.Set("target", d.Target)
	view.Set("definition_hash", textOrNull(d.DefinitionHash))
	view.Set("status", d.Status)
	view.Set("stopped_reason", textOrNull(d.StoppedReason))
	view.Set("diagnostic", textOrNull(d.Diagnostic))
	view.Set("created_at", textOrNull(pgText(&d.CreatedAt)))
	view.Set("completed_at", textOrNull(pgText(d.CompletedAt)))

	return view, nil
}
