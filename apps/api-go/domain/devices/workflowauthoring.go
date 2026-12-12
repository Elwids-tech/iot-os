package devices

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// Writing automations (spec 008, 040): the PHP application's DagAuthoring and the
// store, update, validate and simulate actions of WorkflowController and DagController.
// A draft is compiled by the runtime before it is kept; a geofence workflow is schema
// v1 and an automation schema v2, and each is kept as its own controller keeps it.

// maxWorkflowBytes is DagAuthoring::MAX_WORKFLOW_BYTES: the largest graph the runtime compiles.
const maxWorkflowBytes = 262144

const (
	schemaAutomation = "automation-workflow.v2"
	noDevice         = `No query results for model [App\Domain\Devices\Models\Device].`
	noConfiguration  = `No query results for model [App\Domain\Devices\Models\DeviceConfiguration].`
)

// dagRules are the rules DagAuthoring::compile checks a graph against.
var dagRules = [][2]string{
	{"workflow", "required|array:schema_version,uuid,version_uuid,organization_uuid,bindings,nodes,edges"},
	{"workflow.schema_version", "required|in:automation-workflow.v2"},
	{"workflow.bindings", "present|array|max:32"},
	{"workflow.bindings.*", "required|array:role,device_uuid,configuration_uuid,generation,parameter_uuid,data_type,unit,fresh_seconds"},
	{"workflow.bindings.*.device_uuid", "required|uuid"},
	{"workflow.bindings.*.configuration_uuid", "required|uuid"},
	{"workflow.bindings.*.parameter_uuid", "required|uuid"},
	{"workflow.nodes", "required|array|min:2|max:100"},
	{"workflow.edges", "present|array|max:200"},
}

// geofenceRules are the rules WorkflowController::compile checks a geofence workflow against.
var geofenceRules = [][2]string{
	{"name", "required|string|max:255"},
	{"workflow", "required|array:schema_version,uuid,version_uuid,nodes,edges"},
	{"workflow.schema_version", "required|in:automation-workflow.v1"},
	{"workflow.nodes", "required|array|size:4"},
	{"workflow.nodes.*", "required|array:id,type,config"},
	{"workflow.nodes.*.id", "required|string|max:64|distinct"},
	{"workflow.nodes.*.type", "required|string|max:64|distinct"},
	{"workflow.nodes.*.config", "present|array"},
	{"workflow.edges", "required|array|size:3"},
	{"workflow.edges.*", "required|array:source,target"},
	{"workflow.edges.*.source", "required|string|max:64"},
	{"workflow.edges.*.target", "required|string|max:64"},
}

// draftFields are the request's fields with PHP's limits on a body: an automation of
// a hundred nodes or a simulation of a thousand steps has far more fields than the
// framework's form limit, and PHP counts fields in forms only (max_input_vars).
func draftFields(r *web.Request) *php.Object {
	limits := r.Limits()
	limits.Fields, limits.Body = web.NoLimit, runtimeBodyLimit
	r.SetLimits(limits)

	return commandFields(r)
}

// listOf is a PHP array's values in order, or nil for anything else.
func listOf(value php.Value) []php.Value {
	object, isArray := php.ObjectOf(value)
	if !isArray {
		return nil
	}
	values := make([]php.Value, 0, len(object.Keys))
	for _, key := range object.Keys {
		values = append(values, object.Values[key])
	}

	return values
}

// arrayKey is the key PHP files a value under in an array: text as it is (an integer
// key when it reads as one), a whole number as its digits, null as empty text.
func arrayKey(value php.Value) (string, bool) {
	switch value := value.(type) {
	case nil:
		return "", true
	case string:
		return value, true
	case php.Int:
		return strconv.FormatInt(int64(value), 10), true
	case bool:
		if value {
			return "1", true
		}

		return "0", true
	case php.Float:
		return strconv.FormatInt(int64(value), 10), true
	}

	return "", false
}

// emptyConfigs gives each node whose config is an empty array an empty object, as
// the runtime reads it.
func emptyConfigs(graph *php.Object) {
	nodes, _ := graph.Get("nodes")
	list, isArray := php.ObjectOf(nodes)
	if !isArray {
		return
	}
	for _, key := range list.Keys {
		node, isNode := php.ObjectOf(list.Values[key])
		if !isNode {
			continue
		}
		if config, _ := node.Get("config"); emptyArray(config) {
			node.Set("config", php.NewObject())
			list.Values[key] = node
		}
	}
	graph.Set("nodes", php.Array(list))
}

// compileAutomation is DagAuthoring::compile: the graph checked against the devices it
// binds, then compiled by the runtime. It returns the runtime's answer, or the response
// that refuses the graph.
func compileAutomation(ctx context.Context, in *access.Context, sent php.Value, uuid, version string) (php.Value, *web.Response, error) {
	fields := php.NewObject()
	fields.Set("workflow", sent)
	if invalid := rules.Validate(fields, dagRules); invalid.Any() {
		return nil, invalid.Response(), nil
	}
	graph, _ := php.ObjectOf(sent)
	if len(php.EncodeStored(graph, false)) > maxWorkflowBytes {
		return nil, api.Message(http.StatusUnprocessableEntity, "Workflow is too large."), nil
	}
	graph.Set("uuid", uuid)
	if version == "" {
		version = str.UUID()
	}
	graph.Set("version_uuid", version)
	graph.Set("organization_uuid", in.OrganizationUUID)
	nodes, _ := graph.Get("nodes")
	commandValues := map[string][]php.Value{}
	for _, item := range listOf(nodes) {
		node, isNode := php.ObjectOf(item)
		if !isNode {
			return nil, nil, errNotAWorkflow
		}
		if kind, _ := node.Get("type"); kind != "action.command.v1" {
			continue
		}
		config, _ := node.Get("config")
		commands, err := commandConfigurations(config)
		if answer := refusalOf(err); answer != nil {
			return nil, answer, nil
		} else if err != nil {
			return nil, nil, err
		}
		for _, command := range commands {
			object, _ := php.ObjectOf(command)
			binding, _ := object.Get("binding")
			key, _ := arrayKey(binding)
			value, _ := object.Get("value")
			commandValues[key] = append(commandValues[key], value)
		}
	}
	bindings, _ := graph.Get("bindings")
	for _, item := range listOf(bindings) {
		binding, _ := php.ObjectOf(item)
		deviceUUID, _ := binding.Get("device_uuid")
		configurationUUID, _ := binding.Get("configuration_uuid")
		parameterUUID, _ := binding.Get("parameter_uuid")
		devices, err := db.Select[int64](ctx, `select id from public.devices where organization_id = ? and uuid = ? limit 1`, in.OrganizationID, deviceUUID)
		if err != nil {
			return nil, nil, err
		}
		if len(devices) == 0 {
			return nil, api.Message(http.StatusNotFound, noDevice), nil
		}
		configurations, err := db.Select[struct {
			Profile  *string
			Mappings *string
		}](ctx, `select definition->>'profile_canonical_json' as profile, (definition->'mappings')::text as mappings
			from public.device_configurations where device_id = ? and uuid = ? limit 1`, devices[0], configurationUUID)
		if err != nil {
			return nil, nil, err
		}
		if len(configurations) == 0 {
			return nil, api.Message(http.StatusNotFound, noConfiguration), nil
		}
		text, _ := parameterUUID.(string)
		parameter := firstWhere(parametersOf(configurations[0].Profile), "uuid", text)
		if parameter == nil {
			return nil, api.Message(http.StatusUnprocessableEntity, "Parameter does not belong to configuration."), nil
		}
		role, has := binding.Get("role")
		if !has {
			return nil, nil, errNotAWorkflow
		}
		key, _ := arrayKey(role)
		values, commanded := commandValues[key]
		if !commanded {
			continue
		}
		mapping := firstWhere(decodedList(configurations[0].Mappings), "parameter_uuid", text)
		var metric php.Value
		if mapping != nil {
			metric, _ = mapping.Get("command_metric")
		}
		if !truthyKey(parameter, "accepts_command") || !truthyKey(parameter, "reports_state") || !rules.Truthy(metric) {
			return nil, api.Message(http.StatusUnprocessableEntity, "Setting has no approved command mapping."), nil
		}
		for _, value := range values {
			if !validParameterValue(parameter, value) {
				return nil, answerOf(invalidValue("value", "The requested value does not satisfy the applied profile’s type, format or validation rule.")), nil
			}
		}
	}
	emptyConfigs(graph)
	fields = php.NewObject()
	fields.Set("workflow", graph)
	answer, refused, err := runtime.Post(ctx, "/internal/dag/compile", fields)

	return answer, refused, err
}

// refusalOf is the response a refused command configuration answers with.
func refusalOf(err error) *web.Response {
	if refusal, isEvent := err.(*eventError); isEvent {
		return api.Message(refusal.status, refusal.message)
	}

	return nil
}

// ValidateWorkflow answers POST /v1/organizations/{organization}/workflows/dag/validate:
// what the runtime makes of a graph, without keeping it.
func ValidateWorkflow(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := workflowAllowed(r, authorization.WorkflowManage)
	if refused != nil {
		return refused
	}
	if off, err := automationsEnabled(ctx, in.OrganizationID); err != nil {
		return web.Fail(err)
	} else if off != nil {
		return off
	}
	fields := draftFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"workflow", "required|array"}}); invalid.Any() {
		return invalid.Response()
	}
	graph, _ := fields.Get("workflow")
	answer, refused, err := compileAutomation(ctx, in, graph, str.UUID(), "")
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}

	return runtime.JSON(answer)
}

// StoreWorkflow answers POST /v1/organizations/{organization}/workflows: a new draft,
// an automation when its graph says so and a geofence workflow otherwise.
func StoreWorkflow(r *web.Request) *web.Response {
	fields := draftFields(r)
	sent, _ := fields.Get("workflow")
	if graph, isArray := php.ObjectOf(sent); isArray {
		if version, _ := graph.Get("schema_version"); version == schemaAutomation {
			return saveAutomation(r, fields, nil)
		}
	}
	ctx := r.Context()
	in, refused := ownedAllowed(r, access.In(ctx).OrganizationID, authorization.DeviceManage)
	if refused != nil {
		return refused
	}
	compiled, refused, err := compileGeofence(ctx, in, fields, str.UUID())
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	var id int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second).Format(time.DateTime)
		uuid, _ := compiled.graph.Get("uuid")
		id, err = db.SelectOne[int64](ctx, `insert into public.automation_workflows
			(name, workflow, definition, definition_hash, uuid, organization_id, draft_revision, updated_by, updated_at, created_at)
			values (?, ?::json, ?::json, ?, ?, ?, 1, ?, ?, ?) returning id`,
			compiled.name, php.EncodeStored(compiled.graph, false), php.EncodeStored(compiled.definition, false), compiled.hash,
			uuid, in.OrganizationID, in.User.ID, now, now)
		if err != nil {
			return err
		}

		return recordGeofence(ctx, id, in.User.ID)
	})
	if err != nil {
		return web.Fail(err)
	}
	w, err := loadWorkflow(ctx, id)
	if err != nil {
		return web.Fail(err)
	}
	view, err := geofenceView(w)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(data(view)).WithStatus(http.StatusCreated)
}

// UpdateWorkflow answers PUT /v1/organizations/{organization}/workflows/{workflow}: the
// draft replaced, when nobody changed it since it was read.
func UpdateWorkflow(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	fields := draftFields(r)
	if w.automation() {
		return saveAutomation(r, fields, &w)
	}
	if _, refused := ownedAllowed(r, w.OrganizationID, authorization.DeviceManage); refused != nil {
		return refused
	}
	if invalid := rules.Validate(fields, [][2]string{{"draft_revision", "required|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	revision, _ := fields.Get("draft_revision")
	const changed = "The workflow draft has changed. Reload before editing."
	if !strictInt(revision, w.DraftRevision) {
		return api.Message(http.StatusConflict, changed)
	}
	compiled, refused, err := compileGeofence(ctx, in, fields, w.UUID)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		current, err := db.SelectOne[int64](ctx, `select draft_revision from public.automation_workflows where id = ? for update`, w.ID)
		if err != nil {
			return err
		}
		if !strictInt(revision, current) {
			return refuse(api.Message(http.StatusConflict, changed))
		}
		if _, err := db.Exec(ctx, `update public.automation_workflows set name = ?, workflow = ?::json, definition = ?::json, definition_hash = ?,
			draft_revision = ?, updated_by = ?, updated_at = ? where id = ?`,
			compiled.name, php.EncodeStored(compiled.graph, false), php.EncodeStored(compiled.definition, false), compiled.hash,
			current+1, in.User.ID, date.Now(ctx).UTC().Truncate(time.Second).Format(time.DateTime), w.ID); err != nil {
			return err
		}

		return recordGeofence(ctx, w.ID, in.User.ID)
	})
	if answer := answerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}
	w, err = loadWorkflow(ctx, w.ID)
	if err != nil {
		return web.Fail(err)
	}
	view, err := geofenceView(w)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(data(view))
}

// geofenceDraft is a geofence workflow WorkflowController::compile accepted.
type geofenceDraft struct {
	name       php.Value
	graph      *php.Object
	definition php.Value
	hash       php.Value
}

// compileGeofence is WorkflowController::compile: the workflow checked against the
// device its location source binds, then compiled by the runtime.
func compileGeofence(ctx context.Context, in *access.Context, fields *php.Object, uuid string) (geofenceDraft, *web.Response, error) {
	if invalid := rules.Validate(fields, geofenceRules); invalid.Any() {
		return geofenceDraft{}, invalid.Response(), nil
	}
	name, _ := fields.Get("name")
	sent, _ := fields.Get("workflow")
	graph, _ := php.ObjectOf(sent)
	if len(php.EncodeStored(graph, false)) > maxWorkflowBytes {
		return geofenceDraft{}, api.Message(http.StatusUnprocessableEntity, "Workflow is too large."), nil
	}
	nodes, _ := graph.Get("nodes")
	var binding php.Value = php.List{}
	for _, item := range listOf(nodes) {
		node, _ := php.ObjectOf(item)
		if kind, _ := node.Get("type"); kind == "location.source.v1" {
			config, _ := node.Get("config")
			if object, isArray := php.ObjectOf(config); isArray {
				if found, has := object.Get("binding"); has && found != nil {
					binding = found
				}
			}

			break
		}
	}
	location, isArray := php.ObjectOf(binding)
	if !isArray {
		return geofenceDraft{}, api.Message(http.StatusUnprocessableEntity, "Location binding must be an object."), nil
	}
	if invalid := rules.Validate(location, [][2]string{
		{"organization_uuid", "required|uuid"},
		{"device_uuid", "required|uuid"},
		{"configuration_uuid", "required|uuid"},
	}); invalid.Any() {
		return geofenceDraft{}, invalid.Response(), nil
	}
	if organization, _ := location.Get("organization_uuid"); organization != in.OrganizationUUID {
		return geofenceDraft{}, api.Message(http.StatusUnprocessableEntity, "Location binding must belong to this organization."), nil
	}
	deviceUUID, _ := location.Get("device_uuid")
	devices, err := db.Select[int64](ctx, `select id from public.devices where organization_id = ? and uuid = ? limit 1`, in.OrganizationID, deviceUUID)
	if err != nil {
		return geofenceDraft{}, nil, err
	}
	if len(devices) == 0 {
		return geofenceDraft{}, api.Message(http.StatusNotFound, noDevice), nil
	}
	configurationUUID, _ := location.Get("configuration_uuid")
	owned, err := db.Select[int](ctx, `select 1 from public.device_configurations where device_id = ? and uuid = ? limit 1`, devices[0], configurationUUID)
	if err != nil {
		return geofenceDraft{}, nil, err
	}
	if len(owned) == 0 {
		return geofenceDraft{}, api.Message(http.StatusUnprocessableEntity, "Select a configuration belonging to this device."), nil
	}
	graph.Set("uuid", uuid)
	graph.Set("version_uuid", str.UUID())
	emptyConfigs(graph)
	body := php.NewObject()
	body.Set("workflow", graph)
	answer, refused, err := runtime.Post(ctx, "/internal/workflows/compile", body)
	if err != nil || refused != nil {
		return geofenceDraft{}, refused, err
	}
	compiled, _ := php.ObjectOf(answer)
	if compiled == nil {
		compiled = php.NewObject()
	}
	valid, _ := compiled.Get("valid")
	definition, _ := compiled.Get("definition")
	hash, _ := compiled.Get("definition_hash")
	if !rules.Truthy(valid) || definition == nil || hash == nil {
		return geofenceDraft{}, api.Message(http.StatusServiceUnavailable, "The runtime did not return a compiled workflow."), nil
	}

	return geofenceDraft{name: name, graph: graph, definition: definition, hash: hash}, nil, nil
}

// recordGeofence is WorkflowController::record: the draft kept as a revision, and the
// change logged.
func recordGeofence(ctx context.Context, id, actor int64) error {
	w, err := loadWorkflow(ctx, id)
	if err != nil {
		return err
	}
	view, err := geofenceView(w)
	if err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `insert into public.automation_workflow_revisions (automation_workflow_id, revision, snapshot, created_by, created_at)
		values (?, ?, ?::json, ?, ?)`, id, w.DraftRevision, php.EncodeStored(view, false), actor,
		date.Now(ctx).UTC().Truncate(time.Second).Format(time.DateTime)); err != nil {
		return err
	}
	organization := w.OrganizationID

	return audit.Record(ctx, audit.Entry{Action: "workflow.draft_saved", Organization: &organization, Actor: &actor, SubjectUUID: w.UUID,
		Details: map[string]any{"revision": php.Int(w.DraftRevision), "definition_hash": w.DefinitionHash}})
}

// saveAutomation is DagController::store and update with DagAuthoring::save: the graph
// compiled, then kept as the next draft revision.
func saveAutomation(r *web.Request, fields *php.Object, existing *workflowRow) *web.Response {
	ctx := r.Context()
	in, refused := workflowAllowed(r, authorization.WorkflowManage)
	if refused != nil {
		return refused
	}
	if off, err := automationsEnabled(ctx, in.OrganizationID); err != nil {
		return web.Fail(err)
	} else if off != nil {
		return off
	}
	written := [][2]string{{"name", "required|string|max:255"}, {"workflow", "required|array"}}
	uuid := str.UUID()
	if existing != nil {
		if existing.ArchivedAt != nil {
			return api.Message(http.StatusConflict, workflowArchived)
		}
		written = append(written, [2]string{"draft_revision", "required|integer|min:1"})
		uuid = existing.UUID
	}
	if invalid := rules.Validate(fields, written); invalid.Any() {
		return invalid.Response()
	}
	sent, _ := fields.Get("workflow")
	answer, refused, err := compileAutomation(ctx, in, sent, uuid, "")
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	compiled, _ := php.ObjectOf(answer)
	if compiled == nil {
		compiled = php.NewObject()
	}
	if valid, _ := compiled.Get("valid"); !rules.Truthy(valid) {
		invalid := &api.Invalid{}
		diagnostics, _ := compiled.Get("diagnostics")
		for _, item := range listOf(diagnostics) {
			diagnostic, _ := php.ObjectOf(item)
			if diagnostic == nil {
				diagnostic = php.NewObject()
			}
			node, _ := diagnostic.Get("node_id")
			if node == nil {
				node = "graph"
			}
			message, _ := diagnostic.Get("message")
			invalid.Add("workflow", rules.String(node)+": "+rules.String(message))
		}
		if !invalid.Any() {
			// withMessages with an empty list still refuses, with Laravel's generic message.
			return api.Message(http.StatusUnprocessableEntity, "The given data was invalid.")
		}

		return invalid.Response()
	}
	definition, _ := compiled.Get("definition")
	hash, _ := compiled.Get("definition_hash")
	name, _ := fields.Get("name")
	revision, _ := fields.Get("draft_revision")
	var id int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second).Format(time.DateTime)
		stored := php.EncodeStored(definition, false)
		if existing != nil {
			current, err := db.SelectOne[struct {
				DraftRevision int64
				ArchivedAt    *time.Time
			}](ctx, `select draft_revision, archived_at from public.automation_workflows where id = ? for update`, existing.ID)
			if err != nil {
				return err
			}
			if current.ArchivedAt != nil {
				return refuse(api.Message(http.StatusConflict, workflowArchived))
			}
			if !strictInt(revision, current.DraftRevision) {
				return refuse(api.Message(http.StatusConflict, "The draft changed; your local edits have not been saved."))
			}
			id = existing.ID
			if _, err := db.Exec(ctx, `update public.automation_workflows set name = ?, workflow = ?::json, definition = ?::json, definition_hash = ?,
				draft_revision = ?, updated_by = ?, updated_at = ? where id = ?`,
				name, stored, stored, hash, current.DraftRevision+1, in.User.ID, now, id); err != nil {
				return err
			}
		} else {
			definitionObject, _ := php.ObjectOf(definition)
			var created php.Value
			if definitionObject != nil {
				created, _ = definitionObject.Get("uuid")
			}
			id, err = db.SelectOne[int64](ctx, `insert into public.automation_workflows
				(uuid, organization_id, draft_revision, name, workflow, definition, definition_hash, updated_by, updated_at, created_at)
				values (?, ?, 1, ?, ?::json, ?::json, ?, ?, ?, ?) returning id`,
				created, in.OrganizationID, name, stored, stored, hash, in.User.ID, now, now)
			if err != nil {
				return err
			}
		}
		snapshot, saved, err := automationSnapshot(ctx, id)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.automation_workflow_revisions (automation_workflow_id, revision, snapshot, created_by, created_at)
			values (?, ?, ?::json, ?, ?)`, id, saved.DraftRevision, snapshot, in.User.ID, now); err != nil {
			return err
		}
		organization := in.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "workflow.draft_saved", Organization: &organization, Actor: &in.User.ID, SubjectUUID: saved.UUID,
			Details: map[string]any{"revision": php.Int(saved.DraftRevision), "definition_hash": saved.DefinitionHash}})
	})
	if answer := answerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}
	w, err := loadWorkflow(ctx, id)
	if err != nil {
		return web.Fail(err)
	}
	view, err := dagView(ctx, w)
	if err != nil {
		return web.Fail(err)
	}
	if existing == nil {
		return runtime.JSON(data(view)).WithStatus(http.StatusCreated)
	}

	return runtime.JSON(data(view))
}

// automationSnapshot is `json_encode($workflow->toArray())` of a freshly read
// automation: every column in the table's order, cast as the model casts it.
func automationSnapshot(ctx context.Context, id int64) (string, workflowRow, error) {
	row, err := db.SelectOne[struct {
		ID                   int64
		UUID                 string
		OrganizationID       int64
		Name                 string
		DraftRevision        int64
		Workflow             *string
		Definition           *string
		DefinitionHash       *string
		UpdatedBy            *int64
		CreatedAt            *time.Time
		UpdatedAt            *time.Time
		DeploymentGeneration int64
		DeploymentStatus     *string
		Desired              *string
		Applied              *string
		Pending              *string
		NotificationSettings *string
		NotificationRevision int64
		Layout               *string
		LayoutRevision       int64
		ArchivedAt           *time.Time
		ArchivedBy           *int64
		ArchivedByMoveID     *int64
	}](ctx, `select id, uuid::text as uuid, organization_id, name, draft_revision, workflow::text as workflow, definition::text as definition,
		definition_hash, updated_by, created_at, updated_at, deployment_generation, deployment_status,
		desired_deployment_uuid::text as desired, applied_deployment_uuid::text as applied, pending_operation_uuid::text as pending,
		notification_settings::text as notification_settings, notification_revision, layout::text as layout, layout_revision,
		archived_at, archived_by, archived_by_move_id from public.automation_workflows where id = ?`, id)
	if err != nil {
		return "", workflowRow{}, err
	}
	whole := func(number *int64) php.Value {
		if number == nil {
			return nil
		}

		return php.Int(*number)
	}
	snapshot := php.NewObject()
	snapshot.Set("id", php.Int(row.ID))
	snapshot.Set("uuid", row.UUID)
	snapshot.Set("organization_id", php.Int(row.OrganizationID))
	snapshot.Set("name", row.Name)
	snapshot.Set("draft_revision", php.Int(row.DraftRevision))
	snapshot.Set("workflow", jsonColumn(row.Workflow))
	snapshot.Set("definition", jsonColumn(row.Definition))
	snapshot.Set("definition_hash", textOrNull(row.DefinitionHash))
	snapshot.Set("updated_by", whole(row.UpdatedBy))
	snapshot.Set("created_at", stampOrNull(row.CreatedAt))
	snapshot.Set("updated_at", stampOrNull(row.UpdatedAt))
	snapshot.Set("deployment_generation", php.Int(row.DeploymentGeneration))
	snapshot.Set("deployment_status", textOrNull(row.DeploymentStatus))
	snapshot.Set("desired_deployment_uuid", textOrNull(row.Desired))
	snapshot.Set("applied_deployment_uuid", textOrNull(row.Applied))
	snapshot.Set("pending_operation_uuid", textOrNull(row.Pending))
	snapshot.Set("notification_settings", jsonColumn(row.NotificationSettings))
	snapshot.Set("notification_revision", php.Int(row.NotificationRevision))
	snapshot.Set("layout", jsonColumn(row.Layout))
	snapshot.Set("layout_revision", php.Int(row.LayoutRevision))
	snapshot.Set("archived_at", stampOrNull(row.ArchivedAt))
	snapshot.Set("archived_by", whole(row.ArchivedBy))
	snapshot.Set("archived_by_move_id", whole(row.ArchivedByMoveID))
	hash := ""
	if row.DefinitionHash != nil {
		hash = *row.DefinitionHash
	}

	return php.EncodeStored(snapshot, false), workflowRow{ID: row.ID, UUID: row.UUID, DraftRevision: row.DraftRevision, DefinitionHash: hash}, nil
}

func stampOrNull(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return api.Stamp(*at)
}

// SimulateWorkflow answers POST /v1/organizations/{organization}/workflows/{workflow}/simulate:
// what the stored draft would do with the events given, without doing any of it.
func SimulateWorkflow(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	fields := draftFields(r)
	automation := w.automation()
	if automation {
		if _, refused := workflowAllowed(r, authorization.WorkflowManage); refused != nil {
			return refused
		}
		if off, err := automationsEnabled(ctx, in.OrganizationID); err != nil {
			return web.Fail(err)
		} else if off != nil {
			return off
		}
	} else if _, refused := ownedAllowed(r, w.OrganizationID, authorization.DeviceManage); refused != nil {
		return refused
	}
	stepRules := "array:at,event"
	if !automation {
		stepRules = "required|array:at,event"
	}
	if invalid := rules.Validate(fields, [][2]string{
		{"draft_revision", "required|integer|min:1"},
		{"steps", "required|array|min:1|max:1000"},
		{"steps.*", stepRules},
		{"steps.*.at", "required|date"},
		{"steps.*.event", "nullable|array"},
	}); invalid.Any() {
		return invalid.Response()
	}
	revision, _ := fields.Get("draft_revision")
	steps, _ := fields.Get("steps")
	graph, err := w.graph()
	if err != nil {
		return web.Fail(err)
	}
	body := php.NewObject()
	path := "/internal/dag/simulate"
	if automation {
		if !strictInt(revision, w.DraftRevision) {
			return api.Message(http.StatusConflict, "Draft changed.")
		}
		bindings, _ := graph.Get("bindings")
		for _, item := range listOf(steps) {
			step, _ := php.ObjectOf(item)
			event, _ := step.Get("event")
			if !rules.Truthy(event) {
				continue
			}
			object, _ := php.ObjectOf(event)
			organization, _ := object.Get("organization_uuid")
			device, _ := object.Get("device_uuid")
			inside := false
			for _, binding := range listOf(bindings) {
				if bound, isArray := php.ObjectOf(binding); isArray {
					if uuid, _ := bound.Get("device_uuid"); device != nil && string(php.Encode(uuid)) == string(php.Encode(device)) {
						inside = true
					}
				}
			}
			if organization != in.OrganizationUUID || !inside {
				return api.Message(http.StatusUnprocessableEntity, "Simulation event is outside this workflow.")
			}
		}
		body.Set("workflow", graph)
	} else {
		if !strictInt(revision, w.DraftRevision) {
			return api.Message(http.StatusConflict, "The workflow draft has changed. Reload before simulating.")
		}
		input := php.NewObject()
		input.Set("draft_revision", revision)
		input.Set("steps", steps)
		if len(php.EncodeStored(input, false)) > 3*1024*1024 {
			return api.Message(http.StatusUnprocessableEntity, "Simulation is too large.")
		}
		definitions, err := db.SelectOne[*string](ctx, `select definition::text from public.automation_workflows where id = ?`, w.ID)
		if err != nil {
			return web.Fail(err)
		}
		definition := jsonColumn(definitions)
		object, _ := php.ObjectOf(definition)
		if object == nil {
			return web.Fail(errNotAWorkflow)
		}
		binding, _ := object.Get("binding")
		bound, _ := php.ObjectOf(binding)
		if bound == nil {
			return web.Fail(errNotAWorkflow)
		}
		device, _ := bound.Get("device_uuid")
		for _, item := range listOf(steps) {
			step, _ := php.ObjectOf(item)
			event, _ := step.Get("event")
			if event == nil {
				continue
			}
			object, _ := php.ObjectOf(event)
			organization, _ := object.Get("organization_uuid")
			sent, _ := object.Get("device_uuid")
			if organization != in.OrganizationUUID || string(php.Encode(sent)) != string(php.Encode(device)) {
				return api.Message(http.StatusUnprocessableEntity, "Simulation events must belong to the bound device and organization.")
			}
		}
		path = "/internal/rules/simulate"
		body.Set("definition", definition)
	}
	body.Set("steps", steps)
	answer, refused, err := runtime.Post(ctx, path, body)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	result, isArray := php.ObjectOf(answer)
	if !isArray {
		result = php.NewObject()
	}
	result.Set("draft_revision", php.Int(w.DraftRevision))
	if !automation {
		result.Set("mode", "side-effect-free")
	}

	return runtime.JSON(php.Array(result))
}

// CompileAutomation is DagAuthoring::compile for the automation assistant's previews:
// the graph checked against the devices it binds, then compiled by the runtime under
// the automation's UUID and a new version.
func CompileAutomation(ctx context.Context, graph php.Value, uuid string) (php.Value, *web.Response, error) {
	return compileAutomation(ctx, access.In(ctx), graph, uuid, "")
}
