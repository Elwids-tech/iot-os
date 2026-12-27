package devices

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/moves"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// What an organization's automation pages read (spec 041, Part 14b): the automation
// directory (DagController::index with DagDirectory's columns), the alert limits of
// applied automations on a set of devices, and an automation's execution history
// (DagTimeline's series and timeline).

// zuluAt is Carbon's toIso8601ZuluString of a time PostgreSQL wrote, or null.
func zuluAt(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return zulu(*at)
}

// latestDeployment is a workflow's newest deployment as DagDirectory reads it.
type latestDeployment struct {
	WorkflowID    int64
	Target        string
	Status        string
	DraftRevision int64
	Diagnostic    *string
	StoppedReason *string
	CreatedAt     time.Time
	CompletedAt   *time.Time
}

func (d latestDeployment) at() php.Value {
	if d.CompletedAt != nil {
		return zuluAt(d.CompletedAt)
	}

	return zuluAt(&d.CreatedAt)
}

// describeBrief is DagDiagnostic::describe with the device names given.
func describeWith(reason *string, graph *php.Object, names map[string]string, brief bool) php.Value {
	if reason == nil {
		return nil
	}
	if !strings.HasPrefix(*reason, reviewRequired) {
		return *reason
	}
	subject := "A bound device"
	if device := reviewedDevice(*reason, graph); device != nil {
		if name, found := names[*device]; found {
			subject = `Device "` + name + `"`
		}
	}
	if brief {
		return subject + " needs review: its source no longer announces its approved metrics. Activate again once it does or the device is reactivated."
	}

	return subject + " needs review because its source stopped announcing the metrics its configuration was approved for." +
		" Review clears when the source announces them again or when you activate the device’s configuration." +
		" Then activate this automation again."
}

// reviewedDevice is DagDiagnostic::device: the device UUID of the binding a review names.
func reviewedDevice(reason string, graph *php.Object) *string {
	role := strings.Trim(reason[len(reviewRequired):], ": ")
	for _, item := range limitValues(graph.Values["bindings"]) {
		binding, isBinding := php.ObjectOf(item)
		if !isBinding {
			continue
		}
		if named := binding.Values["role"]; named != nil && rules.String(named) == role {
			if uuid, isText := binding.Values["device_uuid"].(string); isText {
				return &uuid
			}

			return nil
		}
	}

	return nil
}

// directorySource is a parameter source node of an automation with its binding.
type directorySource struct {
	nodeID  php.Value
	binding *php.Object
}

// directorySources is DagDirectory::sources: the device parameters read by source
// nodes, the readings that start an evaluation.
func directorySources(graph *php.Object) []directorySource {
	bindings := map[string]*php.Object{}
	for _, item := range limitValues(graph.Values["bindings"]) {
		if binding, isBinding := php.ObjectOf(item); isBinding {
			bindings[limitKey(binding.Values["role"])] = binding
		}
	}
	sources := []directorySource{}
	for _, item := range limitValues(graph.Values["nodes"]) {
		node, isNode := php.ObjectOf(item)
		if !isNode || node.Values["type"] != "source.parameter.v1" {
			continue
		}
		var role php.Value = ""
		if config, isConfig := php.ObjectOf(node.Values["config"]); isConfig && config.Values["binding"] != nil {
			role = config.Values["binding"]
		}
		if binding := bindings[limitKey(role)]; binding != nil {
			sources = append(sources, directorySource{nodeID: node.Values["id"], binding: binding})
		}
	}

	return sources
}

// DagIndex answers GET /v1/organizations/{organization}/workflows/dag: the
// organization's automations, newest first, 25 a page, each with where it stands,
// what starts it and its latest problem. Archived ones are left out unless asked for.
func DagIndex(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := workflowAllowed(r, authorization.WorkflowView)
	if refused != nil {
		return refused
	}
	fields := queryOf(r, "page", "search", "archived")
	if invalid := rules.Validate(fields, [][2]string{
		{"page", "sometimes|integer|min:1"}, {"search", "sometimes|nullable|string|max:255"}, {"archived", "sometimes|nullable|in:only,include"},
	}); invalid.Any() {
		return invalid.Response()
	}
	matching, args := ` from public.automation_workflows w left join public.users archiver on archiver.id = w.archived_by
		where w.organization_id = ? and (w.workflow->>'schema_version') = 'automation-workflow.v2'`, []any{in.OrganizationID}
	if search := filledText(fields, "search"); search != "" {
		matching += ` and w.name like ?`
		args = append(args, "%"+search+"%")
	}
	filter, _ := fields.Get("archived")
	listed := matching + archiveFilter(filter)
	const perPage = 25
	page := api.PageNumber(r)
	total, err := db.SelectOne[int](ctx, `select count(*)`+listed, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[struct {
		workflowRow
		UpdatedAt *time.Time
	}](ctx, `select `+workflowColumns+`, w.updated_at`+listed+` order by w.id desc limit ? offset ?`, append(append([]any{}, args...), perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	archived, err := db.SelectOne[int](ctx, `select count(*)`+matching+` and w.archived_at is not null`, args...)
	if err != nil {
		return web.Fail(err)
	}
	workflows := make([]workflowRow, len(rows))
	updated := make([]*time.Time, len(rows))
	for i := range rows {
		workflows[i], updated[i] = rows[i].workflowRow, rows[i].UpdatedAt
	}
	summaries, err := summarize(ctx, in.OrganizationID, workflows, updated)
	if err != nil {
		return web.Fail(err)
	}
	ids := []int64{}
	for _, w := range workflows {
		if w.ArchivedByMoveID != nil {
			ids = append(ids, w.ID)
		}
	}
	movedTo, err := moves.AutomationsMovedTo(ctx, ids)
	if err != nil {
		return web.Fail(err)
	}
	items := php.List{}
	for i, w := range workflows {
		graph, err := w.graph()
		if err != nil {
			return web.Fail(err)
		}
		item := pairs("uuid", w.UUID, "name", w.Name, "draft_revision", php.Int(w.DraftRevision), "workflow", graph, "definition_hash", w.DefinitionHash,
			"layout", jsonColumn(w.Layout), "layout_revision", php.Int(w.LayoutRevision), "deployment_generation", php.Int(w.DeploymentGeneration),
			"deployment_status", w.DeploymentStatus, "desired_deployment_uuid", textOrNull(w.Desired), "applied_deployment_uuid", textOrNull(w.Applied),
			"pending_operation_uuid", textOrNull(w.Pending))
		archiveState(item, w)
		var moved php.Value
		if name, found := movedTo[w.ID]; found {
			moved = name
		}
		item.Set("moved_to", moved)
		item.Set("alert_mute", alertMute(ctx, w))
		for _, key := range summaries[i].Keys {
			item.Set(key, summaries[i].Values[key])
		}
		items = append(items, item)
	}
	answer := data(items)
	answer.Set("meta", pairs("current_page", php.Int(page), "last_page", php.Int(lastPage(total, perPage)), "total", php.Int(total),
		"archived_count", php.Int(archived)))

	return runtime.JSON(answer)
}

// summarize is DagDirectory::summarize: the directory's columns for one page of
// automations, in a fixed number of queries.
func summarize(ctx context.Context, organization int64, workflows []workflowRow, updated []*time.Time) ([]*php.Object, error) {
	summaries := make([]*php.Object, len(workflows))
	if len(workflows) == 0 {
		return summaries, nil
	}
	ids := make([]int64, len(workflows))
	for i, w := range workflows {
		ids[i] = w.ID
	}
	latest, err := db.Select[latestDeployment](ctx, `select d.automation_workflow_id as workflow_id, d.target, d.status, d.draft_revision, d.diagnostic, d.stopped_reason,
			d.created_at, d.completed_at
		from public.automation_deployments d join (select automation_workflow_id, max(generation) as generation from public.automation_deployments
			where automation_workflow_id in (?) group by automation_workflow_id) l on d.automation_workflow_id = l.automation_workflow_id and d.generation = l.generation`, db.In(ids))
	if err != nil {
		return nil, err
	}
	latestOf := map[int64]latestDeployment{}
	for _, d := range latest {
		latestOf[d.WorkflowID] = d
	}
	lastActions, err := db.Select[struct {
		WorkflowID int64
		At         *time.Time
	}](ctx, `select d.automation_workflow_id as workflow_id, max(a.created_at) as at from public.automation_actions a
		join public.automation_deployments d on d.id = a.automation_deployment_id
		where a.organization_id = ? and d.automation_workflow_id in (?) group by d.automation_workflow_id`, organization, db.In(ids))
	if err != nil {
		return nil, err
	}
	lastActionOf := map[int64]*time.Time{}
	for _, action := range lastActions {
		lastActionOf[action.WorkflowID] = action.At
	}
	problems, err := db.Select[struct {
		WorkflowID int64
		Status     string
		Diagnostic *string
		UpdatedAt  *time.Time
	}](ctx, `select workflow_id, status, diagnostic, updated_at from (select d.automation_workflow_id as workflow_id, a.status, a.diagnostic, a.updated_at,
			row_number() over (partition by d.automation_workflow_id order by a.updated_at desc, a.id desc) as position
		from public.automation_actions a join public.automation_deployments d on d.id = a.automation_deployment_id
		where a.organization_id = ? and d.automation_workflow_id in (?) and a.status in ('failed', 'uncertain', 'expired')) p where position = 1`,
		organization, db.In(ids))
	if err != nil {
		return nil, err
	}
	problemOf := map[int64]int{}
	for i, problem := range problems {
		problemOf[problem.WorkflowID] = i
	}

	graphs := make([]*php.Object, len(workflows))
	sources := make([][]directorySource, len(workflows))
	bound, configurations := []string{}, []string{}
	seenDevice, seenConfiguration := map[string]bool{}, map[string]bool{}
	for i, w := range workflows {
		graph, err := w.graph()
		if err != nil {
			return nil, err
		}
		graphs[i] = graph
		sources[i] = directorySources(graph)
		for _, source := range sources[i] {
			if uuid := limitKey(source.binding.Values["configuration_uuid"]); !seenConfiguration[uuid] {
				seenConfiguration[uuid] = true
				configurations = append(configurations, uuid)
			}
		}
		for _, item := range limitValues(graph.Values["bindings"]) {
			binding, _ := php.ObjectOf(item)
			if binding == nil {
				continue
			}
			uuid := binding.Values["device_uuid"]
			if uuid == nil || uuid == "" || uuid == false {
				continue
			}
			if text := rules.String(uuid); !seenDevice[text] {
				seenDevice[text] = true
				bound = append(bound, text)
			}
		}
	}
	names := map[string]string{}
	if len(bound) > 0 {
		devices, err := db.Select[struct {
			UUID string
			Name string
		}](ctx, `select uuid::text as uuid, name from public.devices where organization_id = ? and uuid in (?)`, organization, db.In(bound))
		if err != nil {
			return nil, err
		}
		for _, device := range devices {
			names[device.UUID] = device.Name
		}
	}
	movedList, err := moves.Among(ctx, organization, bound)
	if err != nil {
		return nil, err
	}
	moved := php.NewObject()
	for _, item := range limitValues(movedList) {
		if device, isDevice := php.ObjectOf(item); isDevice {
			moved.Set(rules.String(device.Values["device_uuid"]), item)
		}
	}
	labels := map[string]map[string]string{}
	if len(configurations) > 0 {
		found, err := db.Select[struct {
			UUID       string
			Definition *string
		}](ctx, `select c.uuid::text as uuid, c.definition::text as definition from public.device_configurations c join public.devices d on d.id = c.device_id
			where c.uuid in (?) and d.organization_id = ?`, db.In(configurations), organization)
		if err != nil {
			return nil, err
		}
		for _, configuration := range found {
			labels[configuration.UUID] = parameterLabels(configuration.Definition, true)
		}
	}

	for i, w := range workflows {
		graph := graphs[i]
		summary := php.NewObject()
		deployment, deployed := latestOf[w.ID]
		var diagnostic *string
		if deployed {
			diagnostic = deployment.Diagnostic
		}
		type issue struct {
			source, message string
			at              php.Value
		}
		issues := []issue{}
		if deployed {
			switch reason := deployment.StoppedReason; {
			case deployment.Status == "failed":
				message := describeWith(deployment.Diagnostic, graph, names, true)
				text, _ := message.(string)
				if text == "" {
					text = "Deployment failed."
				}
				issues = append(issues, issue{"deployment", text, deployment.at()})
			case reason != nil && *reason == "binding_changed":
				issues = append(issues, issue{"deployment", "Suspended: a bound device configuration changed. Review the bindings and reactivate.", deployment.at()})
			case reason != nil && *reason == "evaluation_failed":
				issues = append(issues, issue{"deployment", "Suspended: it could not be evaluated. Review the automation and reactivate.", deployment.at()})
			case reason != nil && *reason == "device_moved":
				gone := php.NewObject()
				for _, key := range moved.Keys {
					for _, device := range boundDevices(graph) {
						if device == key {
							gone.Set(key, moved.Values[key])
						}
					}
				}
				message := "a device it uses moved to another organization."
				if len(gone.Keys) > 0 {
					message = movedMessage(gone)
				}
				issues = append(issues, issue{"deployment", "Suspended: " + message, deployment.at()})
			case reason != nil && *reason == reviewRequired:
				review := reviewRequired
				brief, _ := describeWith(&review, graph, nil, true).(string)
				issues = append(issues, issue{"deployment", "Suspended: " + strings.ToLower(brief[:1]) + brief[1:], deployment.at()})
			}
		}
		if index, found := problemOf[w.ID]; found {
			problem := problems[index]
			message := ""
			if problem.Diagnostic != nil {
				message = *problem.Diagnostic
			}
			if message == "" || message == "0" {
				message = "Action " + strings.ReplaceAll(problem.Status, "_", " ") + "."
			}
			issues = append(issues, issue{"action", message, zuluAt(problem.UpdatedAt)})
		}
		sort.SliceStable(issues, func(a, b int) bool { return phpString(issues[a].at) > phpString(issues[b].at) })

		summary.Set("deployment_diagnostic", describeWith(diagnostic, graph, names, false))
		summary.Set("updated_at", zuluAt(updated[i]))
		triggers := php.List{}
		for _, source := range sources[i] {
			device := source.binding.Values["device_uuid"]
			var deviceName php.Value
			if name, found := names[limitKey(device)]; found {
				deviceName = name
			}
			var parameter php.Value = strings.ReplaceAll(phpString(source.binding.Values["role"]), "_", " ")
			if label, found := labels[limitKey(source.binding.Values["configuration_uuid"])][limitKey(source.binding.Values["parameter_uuid"])]; found {
				parameter = label
			}
			triggers = append(triggers, pairs("node_id", source.nodeID, "device_uuid", device, "device_name", deviceName, "parameter", parameter))
		}
		summary.Set("triggers", triggers)
		summary.Set("last_action_at", zuluAt(lastActionOf[w.ID]))
		var last php.Value
		if deployed {
			last = pairs("target", deployment.Target, "status", deployment.Status, "at", deployment.at(), "draft_revision", php.Int(deployment.DraftRevision))
		}
		summary.Set("last_deployment", last)
		var lastIssue php.Value
		if len(issues) > 0 {
			lastIssue = pairs("source", issues[0].source, "message", issues[0].message, "at", issues[0].at)
		}
		summary.Set("last_issue", lastIssue)
		summaries[i] = summary
	}

	return summaries, nil
}

// parameterLabels is what a configuration's profile calls each parameter, by UUID:
// its label, else (when named) its name, else its key.
func parameterLabels(definition *string, named bool) map[string]string {
	labels := map[string]string{}
	stored, _ := php.ObjectOf(jsonColumn(definition))
	if stored == nil {
		return labels
	}
	canonical, _ := stored.Values["profile_canonical_json"].(string)
	if canonical == "" {
		canonical = "{}"
	}
	profile, _ := php.Decode([]byte(canonical))
	object, _ := php.ObjectOf(profile)
	if object == nil {
		return labels
	}
	for _, item := range limitValues(object.Values["parameters"]) {
		parameter, _ := php.ObjectOf(item)
		if parameter == nil {
			continue
		}
		label := parameter.Values["label"]
		if label == nil && named {
			label = parameter.Values["name"]
		}
		if label == nil {
			label = parameter.Values["key"]
		}
		labels[limitKey(parameter.Values["uuid"])] = phpString(label)
	}

	return labels
}

// WorkflowAlertLimits answers GET /v1/organizations/{organization}/workflows/alert-limits:
// each value at which an applied automation raises or clears an alert on a parameter
// of the devices asked for, worked out from the applied deployments only.
func WorkflowAlertLimits(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return refused
	}
	fields := queryOf(r, "device")
	if invalid := rules.Validate(fields, [][2]string{{"device", "required|array|min:1|max:100"}, {"device.*", "uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	in := access.In(ctx)
	checked := date.Now(ctx)
	sent, _ := fields.Get("device")
	asked := []string{}
	for _, uuid := range limitValues(sent) {
		asked = append(asked, rules.String(uuid))
	}
	found, err := db.Select[string](ctx, `select uuid::text from public.devices where organization_id = ? and uuid in (?)`, in.OrganizationID, db.In(asked))
	if err != nil {
		return web.Fail(err)
	}
	ours := map[string]bool{}
	for _, uuid := range found {
		ours[uuid] = true
	}
	type row struct {
		workflowUUID, workflowName, state string
		limit                             alertLimit
	}
	rows := []row{}
	if len(ours) > 0 {
		applied, err := db.Select[struct {
			UUID             string
			Name             string
			DeploymentStatus string
			Definition       *string
			StoppedReason    *string
		}](ctx, `select w.uuid::text as uuid, w.name, w.deployment_status, d.definition::text as definition, d.stopped_reason
			from public.automation_workflows w join public.automation_deployments d on d.uuid = w.applied_deployment_uuid
			where w.organization_id = ? and w.archived_at is null order by d.id`, in.OrganizationID)
		if err != nil {
			return web.Fail(err)
		}
		for _, deployment := range applied {
			state := "running"
			if deployment.StoppedReason != nil || deployment.DeploymentStatus == "suspended" {
				state = "suspended"
			}
			for _, limit := range alertLimitsOf(jsonColumn(deployment.Definition)) {
				if ours[limit.DeviceUUID] {
					rows = append(rows, row{deployment.UUID, deployment.Name, state, limit})
				}
			}
		}
	}
	sort.SliceStable(rows, func(a, b int) bool {
		x, y := rows[a], rows[b]
		if x.limit.DeviceUUID != y.limit.DeviceUUID {
			return x.limit.DeviceUUID < y.limit.DeviceUUID
		}
		if x.limit.ParameterUUID != y.limit.ParameterUUID {
			return x.limit.ParameterUUID < y.limit.ParameterUUID
		}
		if x.workflowName != y.workflowName {
			return x.workflowName < y.workflowName
		}
		v, _ := rules.Numeric(x.limit.Value)
		w, _ := rules.Numeric(y.limit.Value)
		if v != w {
			return v < w
		}
		if x.workflowUUID != y.workflowUUID {
			return x.workflowUUID < y.workflowUUID
		}

		return x.limit.Role < y.limit.Role
	})
	items := php.List{}
	for _, row := range rows {
		item := pairs("workflow_uuid", row.workflowUUID, "workflow_name", row.workflowName, "state", row.state)
		limit := row.limit.object()
		for _, key := range limit.Keys {
			item.Set(key, limit.Values[key])
		}
		items = append(items, item)
	}
	answer := data(items)
	answer.Set("meta", pairs("checked_at", iso8601(&checked)))

	return runtime.JSON(answer)
}

// v2Only refuses an execution history of a geofence workflow.
func v2Only(w workflowRow, message string) *web.Response {
	if w.automation() {
		return nil
	}

	return api.Message(http.StatusUnprocessableEntity, message)
}

// timelineDeployment is a deployment of the automation an execution history names.
type timelineDeployment struct {
	ID            int64
	UUID          string
	Generation    int64
	DraftRevision int64
	Definition    *string
}

func timelineDeployments(ctx context.Context, workflow int64, uuids []string) (map[string]timelineDeployment, error) {
	found := map[string]timelineDeployment{}
	if len(uuids) == 0 {
		return found, nil
	}
	rows, err := db.Select[timelineDeployment](ctx, `select id, uuid::text as uuid, generation, draft_revision, definition::text as definition
		from public.automation_deployments where automation_workflow_id = ? and uuid in (?)`, workflow, db.In(uuids))
	for _, row := range rows {
		found[row.UUID] = row
	}

	return found, err
}

// deviceNames is the names of the organization's devices among the UUIDs, by UUID.
func deviceNames(ctx context.Context, organization int64, uuids []string) (map[string]string, error) {
	names := map[string]string{}
	if len(uuids) == 0 {
		return names, nil
	}
	rows, err := db.Select[struct {
		UUID string
		Name string
	}](ctx, `select uuid::text as uuid, name from public.devices where organization_id = ? and uuid in (?)`, organization, db.In(uuids))
	for _, row := range rows {
		names[row.UUID] = row.Name
	}

	return names, err
}

// bindingLabels is what the organization's configurations the bindings name call
// each parameter, by parameter UUID.
func bindingLabels(ctx context.Context, organization int64, bindings []*php.Object) (map[string]string, error) {
	uuids := []string{}
	for _, binding := range bindings {
		if uuid := binding.Values["configuration_uuid"]; uuid != nil {
			uuids = append(uuids, rules.String(uuid))
		}
	}
	labels := map[string]string{}
	if len(uuids) == 0 {
		return labels, nil
	}
	found, err := db.Select[struct{ Definition *string }](ctx, `select c.definition::text as definition from public.device_configurations c
		join public.devices d on d.id = c.device_id where c.uuid in (?) and d.organization_id = ? order by c.id`, db.In(uuids), organization)
	if err != nil {
		return nil, err
	}
	for _, configuration := range found {
		for uuid, label := range parameterLabels(configuration.Definition, false) {
			labels[uuid] = label
		}
	}

	return labels, nil
}

// bindingsByRole is `collect($definition['bindings'])->keyBy('role')`, in order.
func bindingsByRole(definition *php.Object) (map[string]*php.Object, []*php.Object) {
	byRole := map[string]*php.Object{}
	list := []*php.Object{}
	for _, item := range limitValues(definition.Values["bindings"]) {
		binding, _ := php.ObjectOf(item)
		if binding == nil {
			continue
		}
		byRole[limitKey(binding.Values["role"])] = binding
		list = append(list, binding)
	}

	return byRole, list
}

// DagSeries answers GET /v1/organizations/{organization}/workflows/{workflow}/series:
// the last hours of an automation's evaluations as compact points, with the deployed
// steps they refer to. Points of a deployment that is not this automation's are dropped.
func DagSeries(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := workflowAllowed(r, authorization.WorkflowView)
	if refused != nil {
		return refused
	}
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	if refused := v2Only(w, "Execution history requires a v2 workflow."); refused != nil {
		return refused
	}
	fields := queryOf(r, "hours")
	if invalid := rules.Validate(fields, [][2]string{{"hours", "sometimes|integer|min:1|max:168"}}); invalid.Any() {
		return invalid.Response()
	}
	hours := "6"
	if value, sent := fields.Get("hours"); sent {
		hours = phpString(php.Int(rules.Whole(value)))
	}
	answer, refused, err := runtime.Get(ctx, "/internal/dag/series", []runtime.Param{
		{Name: "organization_uuid", Value: &in.OrganizationUUID}, {Name: "workflow_uuid", Value: &w.UUID}, {Name: "hours", Value: &hours}})
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	result, _ := php.ObjectOf(answer)
	if result == nil {
		result = php.NewObject()
	}
	points := limitValues(result.Values["data"])
	uuids := []string{}
	for _, item := range points {
		point, _ := php.ObjectOf(item)
		if point == nil {
			return web.Fail(errNotAWorkflow)
		}
		if uuid := point.Values["operation_uuid"]; uuid != nil && uuid != "" {
			uuids = append(uuids, rules.String(uuid))
		}
	}
	if w.Applied != nil {
		uuids = append(uuids, *w.Applied)
	}
	deployments, err := timelineDeployments(ctx, w.ID, uuids)
	if err != nil {
		return web.Fail(err)
	}
	kept := php.List{}
	last := ""
	for _, item := range points {
		point, _ := php.ObjectOf(item)
		uuid := limitKey(point.Values["operation_uuid"])
		if deployment, found := deployments[uuid]; found {
			point.Set("generation", php.Int(deployment.Generation))
			kept = append(kept, php.Array(point))
			last = uuid
		}
	}
	if len(kept) == 0 && w.Applied != nil {
		last = *w.Applied
	}
	nodes := php.List{}
	if deployment, found := deployments[last]; found && last != "" {
		definition, _ := php.ObjectOf(jsonColumn(deployment.Definition))
		if definition == nil {
			definition = php.NewObject()
		}
		byRole, list := bindingsByRole(definition)
		devices := []string{}
		for _, binding := range list {
			devices = append(devices, rules.String(binding.Values["device_uuid"]))
		}
		names, err := deviceNames(ctx, in.OrganizationID, devices)
		if err != nil {
			return web.Fail(err)
		}
		labels, err := bindingLabels(ctx, in.OrganizationID, list)
		if err != nil {
			return web.Fail(err)
		}
		for _, item := range limitValues(definition.Values["nodes"]) {
			node, _ := php.ObjectOf(item)
			if node == nil {
				return web.Fail(errNotAWorkflow)
			}
			config, _ := php.ObjectOf(node.Values["config"])
			if config == nil {
				config = php.NewObject()
			}
			step := pairs("id", node.Values["id"], "type", node.Values["type"])
			// Only what the tab draws: a duration's length and an alert's title.
			if node.Values["type"] == "sustained.v1" {
				step.Set("seconds", php.Int(rules.Whole(config.Values["seconds"])))
			}
			if node.Values["type"] == "action.alert.v1" {
				step.Set("title", phpString(config.Values["title"]))
			}
			role := config.Values["binding"]
			if role == nil {
				role = ""
			}
			if binding := byRole[limitKey(role)]; binding != nil {
				device := rules.String(binding.Values["device_uuid"])
				var name php.Value
				if found, has := names[device]; has {
					name = found
				}
				var label php.Value = binding.Values["role"]
				if found, has := labels[limitKey(binding.Values["parameter_uuid"])]; has {
					label = found
				}
				unit := binding.Values["unit"]
				if unit == nil {
					unit = ""
				}
				step.Set("binding", pairs("role", binding.Values["role"], "device_uuid", binding.Values["device_uuid"], "device_name", name,
					"parameter_label", label, "unit", unit, "data_type", binding.Values["data_type"], "fresh_seconds", binding.Values["fresh_seconds"]))
			}
			nodes = append(nodes, step)
		}
	}

	return runtime.JSON(pairs("from", result.Values["from"], "to", result.Values["to"], "data", kept, "nodes", nodes))
}

// DagTimeline answers GET /v1/organizations/{organization}/workflows/{workflow}/timeline
// and .../timeline/{evaluation}: an automation's evaluations as the runtime recorded
// them, newest first, each with the deployment it ran; one evaluation with its steps
// as deployed and the actions it asked for.
func DagTimeline(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := workflowAllowed(r, authorization.WorkflowView)
	if refused != nil {
		return refused
	}
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	if refused := v2Only(w, "Execution timelines require a v2 workflow."); refused != nil {
		return refused
	}
	fields := queryOf(r, "before")
	if invalid := rules.Validate(fields, [][2]string{{"before", "sometimes|integer|min:1|max:9223372036854775807"}}); invalid.Any() {
		return invalid.Response()
	}
	evaluation := r.PathValue("evaluation")
	if evaluation != "" {
		if invalid := rules.Validate(pairs("evaluation", evaluation), [][2]string{{"evaluation", "required|integer|min:1|max:9223372036854775807"}}); invalid.Any() {
			return invalid.Response()
		}
	}
	var before *string
	if value, sent := fields.Get("before"); sent {
		text := rules.String(value)
		before = &text
	}
	result, refused, err := timelineOf(ctx, in.OrganizationID, in.OrganizationUUID, w.ID, w.UUID, before, evaluation)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}

	return runtime.JSON(php.Array(result))
}

// Evaluation is one evaluation of an automation as its timeline shows it, for the
// assistant's evidence (DagTimeline::read).
func Evaluation(ctx context.Context, organization int64, organizationUUID string, workflow int64, workflowUUID, evaluation string) (*php.Object, *web.Response, error) {
	result, refused, err := timelineOf(ctx, organization, organizationUUID, workflow, workflowUUID, nil, evaluation)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	entry, _ := php.ObjectOf(result.Values["data"])

	return entry, nil, nil
}

// timelineOf is DagTimeline::read: the automation's evaluations before one, or the one
// evaluation named, or the answer refusing them.
func timelineOf(ctx context.Context, organization int64, organizationUUID string, workflow int64, workflowUUID string, before *string, evaluation string) (*php.Object, *web.Response, error) {
	query := []runtime.Param{{Name: "organization_uuid", Value: &organizationUUID}, {Name: "workflow_uuid", Value: &workflowUUID}, {Name: "before", Value: before}}
	if evaluation != "" {
		query = append(query, runtime.Param{Name: "evaluation_id", Value: &evaluation})
	}
	answer, refused, err := runtime.Get(ctx, "/internal/dag/timeline", query)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	result, _ := php.ObjectOf(answer)
	if result == nil {
		result = php.NewObject()
	}
	var items []php.Value
	if evaluation != "" {
		items = []php.Value{result.Values["data"]}
	} else {
		items = limitValues(result.Values["data"])
	}
	operations, sources := []string{}, []string{}
	objects := make([]*php.Object, len(items))
	for i, raw := range items {
		item, _ := php.ObjectOf(raw)
		if item == nil {
			return nil, nil, errNotAWorkflow
		}
		objects[i] = item
		operations = append(operations, rules.String(item.Values["operation_uuid"]))
		if source, isSource := php.ObjectOf(item.Values["source"]); isSource {
			if uuid := source.Values["device_uuid"]; uuid != nil && uuid != "" {
				sources = append(sources, rules.String(uuid))
			}
		}
	}
	deployments, err := timelineDeployments(ctx, workflow, operations)
	if err != nil {
		return nil, nil, err
	}
	names, err := deviceNames(ctx, organization, sources)
	if err != nil {
		return nil, nil, err
	}
	read := php.List{}
	for _, item := range objects {
		deployment, found := deployments[limitKey(item.Values["operation_uuid"])]
		// Data without a matching deployment of this automation is never shown.
		if !found {
			return nil, api.Message(http.StatusNotFound, "Deployment history is unavailable."), nil
		}
		item.Set("generation", php.Int(deployment.Generation))
		item.Set("draft_revision", php.Int(deployment.DraftRevision))
		if source, isSource := php.ObjectOf(item.Values["source"]); isSource {
			var name php.Value
			if found, has := names[limitKey(source.Values["device_uuid"])]; has {
				name = found
			}
			source.Set("device_name", name)
			item.Set("source", php.Array(source))
		}
		if evaluation != "" {
			if err := traceOf(ctx, organization, deployment, item); err != nil {
				return nil, nil, err
			}
		}
		read = append(read, php.Array(item))
	}
	if evaluation != "" {
		result.Set("data", read[0])
	} else {
		result.Set("data", read)
	}

	return result, nil, nil
}

// traceOf adds to one evaluation its steps as deployed and the actions it asked for.
func traceOf(ctx context.Context, organization int64, deployment timelineDeployment, item *php.Object) error {
	definition, _ := php.ObjectOf(jsonColumn(deployment.Definition))
	if definition == nil {
		definition = php.NewObject()
	}
	nodes := map[string]*php.Object{}
	for _, raw := range limitValues(definition.Values["nodes"]) {
		if node, isNode := php.ObjectOf(raw); isNode {
			nodes[limitKey(node.Values["id"])] = node
		}
	}
	byRole, list := bindingsByRole(definition)
	devices := []string{}
	for _, binding := range list {
		devices = append(devices, rules.String(binding.Values["device_uuid"]))
	}
	targets, err := deviceNames(ctx, organization, devices)
	if err != nil {
		return err
	}
	labels, err := bindingLabels(ctx, organization, list)
	if err != nil {
		return err
	}
	described := func(binding *php.Object) *php.Object {
		described, _ := php.ObjectOf(php.Array(binding))
		var name php.Value
		if found, has := targets[rules.String(binding.Values["device_uuid"])]; has {
			name = found
		}
		described.Set("device_name", name)
		var label php.Value = binding.Values["role"]
		if found, has := labels[limitKey(binding.Values["parameter_uuid"])]; has {
			label = found
		}
		described.Set("parameter_label", label)

		return described
	}
	trace := php.List{}
	for _, raw := range limitValues(item.Values["trace"]) {
		step, _ := php.ObjectOf(raw)
		if step == nil {
			return errNotAWorkflow
		}
		node := nodes[limitKey(step.Values["node_id"])]
		var kind php.Value = "unknown"
		var config php.Value = php.List{}
		var role php.Value = ""
		if node != nil {
			if node.Values["type"] != nil {
				kind = node.Values["type"]
			}
			if node.Values["config"] != nil {
				config = node.Values["config"]
			}
			if settings, isArray := php.ObjectOf(node.Values["config"]); isArray && settings.Values["binding"] != nil {
				role = settings.Values["binding"]
			}
		}
		step.Set("node_type", kind)
		step.Set("config", config)
		if binding := byRole[limitKey(role)]; binding != nil {
			step.Set("binding", php.Array(described(binding)))
		}
		trace = append(trace, php.Array(step))
	}
	item.Set("trace", trace)

	ids := []string{}
	for _, id := range limitValues(item.Values["intent_ids"]) {
		ids = append(ids, rules.String(id))
	}
	type actionRow struct {
		ID                   string
		NodeID               string
		Kind                 string
		Status               string
		Diagnostic           *string
		Intent               string
		CommandUUID          *string
		CreatedAt            *time.Time
		UpdatedAt            *time.Time
		ExpiresAt            *time.Time
		DispatchAuthorizedAt *time.Time
	}
	actions := map[string]actionRow{}
	if len(ids) > 0 {
		rows, err := db.Select[actionRow](ctx, `select id, node_id, kind, status, diagnostic, intent::text as intent, command_uuid::text as command_uuid,
			created_at, updated_at, expires_at, dispatch_authorized_at from public.automation_actions
			where organization_id = ? and automation_deployment_id = ? and id in (?)`, organization, deployment.ID, db.In(ids))
		if err != nil {
			return err
		}
		for _, row := range rows {
			actions[row.ID] = row
		}
	}
	commandUUIDs := []string{}
	for _, action := range actions {
		if action.CommandUUID != nil {
			commandUUIDs = append(commandUUIDs, *action.CommandUUID)
		}
	}
	type commandRow struct {
		UUID        string
		Status      string
		SentAt      *time.Time
		ConfirmedAt *time.Time
		CompletedAt *time.Time
		Diagnostic  *string
	}
	commands := map[string]commandRow{}
	if len(commandUUIDs) > 0 {
		rows, err := db.Select[commandRow](ctx, `select c.uuid::text as uuid, c.status, c.sent_at, c.confirmed_at, c.completed_at, c.diagnostic
			from public.device_commands c join public.devices d on d.id = c.device_id where c.uuid in (?) and d.organization_id = ?`, db.In(commandUUIDs), organization)
		if err != nil {
			return err
		}
		for _, row := range rows {
			commands[row.UUID] = row
		}
	}
	read := php.List{}
	for _, raw := range limitValues(item.Values["intent_ids"]) {
		id := rules.String(raw)
		action, found := actions[id]
		if !found {
			read = append(read, pairs("id", raw, "status", "awaiting_dispatch", "diagnostic", "The runtime requested this action; the action worker has not recorded it yet."))

			continue
		}
		intent, isJSON := php.Decode([]byte(action.Intent))
		if !isJSON {
			return errNotAWorkflow
		}
		intentObject, _ := php.ObjectOf(intent)
		if intentObject == nil {
			intentObject = php.NewObject()
		}
		config, _ := php.ObjectOf(intentObject.Values["config"])
		if config == nil {
			config = php.NewObject()
		}
		role := config.Values["binding"]
		if role == nil {
			role = ""
		}
		binding := byRole[limitKey(role)]
		var device, deviceName, label php.Value
		if binding != nil {
			device = binding.Values["device_uuid"]
			if found, has := targets[rules.String(device)]; has {
				deviceName = found
			}
			label = binding.Values["role"]
			if found, has := labels[limitKey(binding.Values["parameter_uuid"])]; has {
				label = found
			}
		}
		var command php.Value
		if action.CommandUUID != nil {
			if found, has := commands[*action.CommandUUID]; has {
				command = pairs("uuid", found.UUID, "status", found.Status, "sent_at", textOrNull(api.StampOrNull(found.SentAt)),
					"confirmed_at", textOrNull(api.StampOrNull(found.ConfirmedAt)), "completed_at", textOrNull(api.StampOrNull(found.CompletedAt)),
					"diagnostic", textOrNull(found.Diagnostic))
			}
		}
		read = append(read, pairs("id", raw, "node_id", action.NodeID, "kind", action.Kind, "status", action.Status, "diagnostic", textOrNull(action.Diagnostic),
			"requested_at", intentObject.Values["occurred_at"], "accepted_at", iso8601(action.CreatedAt), "updated_at", iso8601(action.UpdatedAt),
			"expires_at", iso8601(action.ExpiresAt), "dispatch_authorized_at", iso8601(action.DispatchAuthorizedAt),
			"binding", config.Values["binding"], "value", config.Values["value"], "device_uuid", device, "device_name", deviceName,
			"parameter_label", label, "command", command))
	}
	item.Set("actions", read)

	return nil
}
