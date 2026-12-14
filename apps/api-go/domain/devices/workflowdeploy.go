package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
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
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// Turning automations on and off (spec 008, 031, 040): the PHP application's
// DagDeployment for an automation and WorkflowDeploymentService for a geofence
// workflow. A deployment is asked for once under its operation UUID; asking again with
// the same request answers the deployment already made.

// deployRequest is a deployment request as the controller validated it.
type deployRequest struct {
	operation string
	target    string
	revision  php.Value
	expected  php.Value
	grants    php.Value
	// reason is why a deactivation stops the automation, such as a device move (spec
	// 031), or empty.
	reason string
}

// stoppedReason is the deployment's `stopped_reason`: the reason of a deactivation.
func (d deployRequest) stoppedReason() php.Value {
	if d.target != "inactive" || d.reason == "" {
		return nil
	}

	return d.reason
}

// DeployWorkflow answers POST /v1/organizations/{organization}/workflows/{workflow}/deployments.
func DeployWorkflow(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return web.Fail(err)
	}
	fields := draftFields(r)
	automation := w.automation()
	written := [][2]string{
		{"operation_uuid", "required|uuid"},
		{"target_state", "required|in:active,inactive"},
		{"draft_revision", "required|integer|min:1"},
		{"expected_generation", "required|integer|min:0"},
	}
	if automation {
		if _, refused := workflowAllowed(r, authorization.WorkflowActivate); refused != nil {
			return refused
		}
		written = append(written, [2]string{"command_grants", "sometimes|array|max:100"})
	} else if _, refused := ownedAllowed(r, w.OrganizationID, authorization.DeviceActivate); refused != nil {
		return refused
	}
	if invalid := rules.Validate(fields, written); invalid.Any() {
		return invalid.Response()
	}
	operation, _ := fields.Get("operation_uuid")
	target, _ := fields.Get("target_state")
	request := deployRequest{operation: rules.String(operation), target: rules.String(target)}
	request.revision, _ = fields.Get("draft_revision")
	request.expected, _ = fields.Get("expected_generation")
	var grants php.Value = php.List{}
	if sent, has := fields.Get("command_grants"); has {
		grants = sent
	}
	request.grants = grants
	var deployment php.Value
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.SelectOne[int64](ctx, `select id from public.automation_workflows where id = ? for update`, w.ID); err != nil {
			return err
		}
		locked, err := loadWorkflow(ctx, w.ID)
		if err != nil {
			return err
		}
		if automation {
			deployment, err = deployAutomation(ctx, in, locked, request)
		} else {
			deployment, err = deployGeofence(ctx, deployerOf(in), locked, request)
		}

		return err
	})
	if answer := answerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}
	fresh, err := loadWorkflow(ctx, w.ID)
	if err != nil {
		return web.Fail(err)
	}
	var view *php.Object
	if automation {
		view, err = dagView(ctx, fresh)
	} else {
		view, err = geofenceView(fresh)
	}
	if err != nil {
		return web.Fail(err)
	}
	answer := data(view)
	answer.Set("deployment", deployment)

	return runtime.JSON(answer).WithStatus(http.StatusAccepted)
}

// deploymentRow is a row of `automation_deployments` as a model read from the database
// holds it: the times as PostgreSQL's text, `commands_held` as stored text.
type deploymentRow struct {
	ID                   int64
	UUID                 string
	AutomationWorkflowID int64
	Generation           int64
	DraftRevision        int64
	Target               string
	Definition           *string
	DefinitionHash       *string
	Status               string
	StoppedReason        *string
	Diagnostic           *string
	CreatedBy            *int64
	CreatedAt            time.Time
	CompletedAt          *time.Time
	CommandGrants        *string
	CommandsHeld         *string
}

func existingDeployment(ctx context.Context, operation string) (*deploymentRow, error) {
	found, err := db.Select[deploymentRow](ctx, `select id, uuid::text as uuid, automation_workflow_id, generation, draft_revision, target,
		definition::text as definition, definition_hash, status, stopped_reason, diagnostic, created_by, created_at, completed_at,
		command_grants::text as command_grants, commands_held::text as commands_held
		from public.automation_deployments where uuid = ? limit 1`, operation)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// sameRequest is whether an operation UUID already used names this request.
func (d deploymentRow) sameRequest(w workflowRow, request deployRequest) bool {
	return d.AutomationWorkflowID == w.ID && d.Generation == rules.Whole(request.expected)+1 &&
		strictInt(request.revision, d.DraftRevision) && d.Target == request.target
}

// array is the deployment as `toArray()` gives a model read from the database.
func (d deploymentRow) array() *php.Object {
	whole := func(number *int64) php.Value {
		if number == nil {
			return nil
		}

		return php.Int(*number)
	}
	row := php.NewObject()
	row.Set("id", php.Int(d.ID))
	row.Set("uuid", d.UUID)
	row.Set("automation_workflow_id", php.Int(d.AutomationWorkflowID))
	row.Set("generation", php.Int(d.Generation))
	row.Set("draft_revision", php.Int(d.DraftRevision))
	row.Set("target", d.Target)
	row.Set("definition", jsonColumn(d.Definition))
	row.Set("definition_hash", textOrNull(d.DefinitionHash))
	row.Set("status", d.Status)
	row.Set("stopped_reason", textOrNull(d.StoppedReason))
	row.Set("diagnostic", textOrNull(d.Diagnostic))
	row.Set("created_by", whole(d.CreatedBy))
	row.Set("created_at", textOrNull(pgText(&d.CreatedAt)))
	row.Set("completed_at", textOrNull(pgText(d.CompletedAt)))
	row.Set("command_grants", jsonColumn(d.CommandGrants))
	row.Set("commands_held", textOrNull(d.CommandsHeld))

	return row
}

// view is WorkflowController::deploymentView of a deployment read from the database.
func (d deploymentRow) view() *php.Object {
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

	return view
}

// deployAutomation is DagDeployment::request, inside the transaction that locked the automation.
func deployAutomation(ctx context.Context, in *access.Context, w workflowRow, request deployRequest) (php.Value, error) {
	grants := request.grants
	existing, err := existingDeployment(ctx, request.operation)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		var stored php.Value = php.List{}
		if held := jsonColumn(existing.CommandGrants); held != nil {
			stored = held
		}
		if !existing.sameRequest(w, request) || !identical(stored, grants) {
			return nil, refuse(api.Message(http.StatusConflict, "Operation identity belongs to another request."))
		}

		return existing.array(), nil
	}
	if !strictInt(request.revision, w.DraftRevision) || !strictInt(request.expected, w.DeploymentGeneration) || w.Pending != nil {
		return nil, refuse(api.Message(http.StatusConflict, "Workflow changed or deployment pending."))
	}
	var definition, hash php.Value
	grantList := listOf(grants)
	if request.target == "active" {
		if w.ArchivedAt != nil {
			return nil, refuse(api.Message(http.StatusConflict, "This automation is archived. Restore it before turning it on."))
		}
		graph, err := w.graph()
		if err != nil {
			return nil, err
		}
		moved, err := moves.Among(ctx, w.OrganizationID, boundDevices(graph))
		if err != nil {
			return nil, err
		}
		if object, isArray := php.ObjectOf(moved); isArray && len(object.Keys) > 0 {
			return nil, refuse(api.Message(http.StatusConflict, movedMessage(object)))
		}
		if off, err := automationsEnabled(ctx, w.OrganizationID); err != nil {
			return nil, err
		} else if off != nil {
			return nil, refuse(off)
		}
		stopped, err := db.SelectOne[bool](ctx, `select stopped from public.automation_settings where organization_id = ? for update`, w.OrganizationID)
		if err != nil {
			return nil, err
		}
		if stopped {
			return nil, refuse(api.Message(http.StatusConflict, "Organization automation is stopped."))
		}
		answer, refused, err := compileAutomation(ctx, in, graph, w.UUID, request.operation)
		if err != nil {
			return nil, err
		}
		if refused != nil {
			return nil, refuse(refused)
		}
		compiled, _ := php.ObjectOf(answer)
		if compiled == nil {
			compiled = php.NewObject()
		}
		if valid, _ := compiled.Get("valid"); !rules.Truthy(valid) {
			return nil, refuse(api.Message(http.StatusUnprocessableEntity, "Workflow no longer compiles."))
		}
		definition, _ = compiled.Get("definition")
		hash, _ = compiled.Get("definition_hash")
		compiledGraph, _ := php.ObjectOf(definition)
		if compiledGraph == nil {
			return nil, errNotAWorkflow
		}
		bindings, _ := compiledGraph.Get("bindings")
		for _, item := range listOf(bindings) {
			binding, _ := php.ObjectOf(item)
			if binding == nil {
				return nil, errNotAWorkflow
			}
			if refusal, err := bindingCurrent(ctx, w.OrganizationID, binding, "All bindings must use the currently applied device configuration."); err != nil || refusal != nil {
				if refusal != nil {
					return nil, refuse(refusal)
				}

				return nil, err
			}
		}
		commands, refusal, err := commandNodes(compiledGraph)
		if err != nil || refusal != nil {
			if refusal != nil {
				return nil, refuse(refusal)
			}

			return nil, err
		}
		if len(grantList) != len(commands) {
			return nil, refuse(api.Message(http.StatusUnprocessableEntity, "Approve exactly one grant per selected setting."))
		}
		now := date.Now(ctx)
		holder := php.NewObject()
		holder.Set("grants", grants)
		if invalid := rules.ValidateAt(now, holder, [][2]string{
			{"grants.*", "array:node_id,binding,value,cooldown_seconds,max_per_minute,expires_at,override_duration"},
			{"grants.*.override_duration", "sometimes|nullable|string|in:" + strings.Join(overrideDurations, ",")},
			{"grants.*.node_id", "required|string"},
			{"grants.*.binding", "required|string"},
			{"grants.*.value", "present"},
			{"grants.*.cooldown_seconds", "required|integer|min:1|max:86400"},
			{"grants.*.max_per_minute", "required|integer|min:1|max:60"},
			{"grants.*.expires_at", "nullable|date|after:now|before:" + now.UTC().AddDate(1, 0, 0).Format("2006-01-02T15:04:05-07:00")},
		}); invalid.Any() {
			return nil, refuse(invalid.Response())
		}
		for _, command := range commands {
			if refusal, err := grantAllowed(ctx, w.OrganizationID, compiledGraph, command, grantList); err != nil || refusal != nil {
				if refusal != nil {
					return nil, refuse(refusal)
				}

				return nil, err
			}
		}
	} else if len(grantList) > 0 {
		return nil, refuse(api.Message(http.StatusUnprocessableEntity, "Disable does not accept command grants."))
	}

	return requestDeployment(ctx, deployerOf(in), w, request, definition, hash, true)
}

// deployer is who asks for a deployment, if anybody (a geofence an application saved
// names nobody), and the organization of the automation.
type deployer struct {
	actor        *int64
	organization string
}

func deployerOf(in *access.Context) deployer {
	return deployer{actor: &in.User.ID, organization: in.OrganizationUUID}
}

// requestDeployment writes the deployment, points the automation at it, cancels what
// its deployments were still to do and hands it to the runtime.
func requestDeployment(ctx context.Context, by deployer, w workflowRow, request deployRequest, definition, hash php.Value, automation bool) (php.Value, error) {
	at := date.Now(ctx)
	now := at.UTC().Truncate(time.Second).Format(time.DateTime)
	var stored *string
	if definition != nil {
		text := php.EncodeStored(definition, false)
		stored = &text
	}
	generation := w.DeploymentGeneration + 1
	var grantsText *string
	if automation {
		text := php.EncodeStored(request.grants, false)
		grantsText = &text
	}
	id, err := db.SelectOne[int64](ctx, `insert into public.automation_deployments
		(uuid, automation_workflow_id, generation, draft_revision, target, definition, definition_hash, command_grants, status, stopped_reason, created_by, created_at)
		values (?, ?, ?, ?, ?, ?::json, ?, ?::json, 'pending', ?, ?, ?) returning id`,
		request.operation, w.ID, generation, w.DraftRevision, request.target, stored, hash, grantsText, request.stoppedReason(), by.actor, now)
	if err != nil {
		return nil, err
	}
	var desired *string
	if request.target == "active" {
		desired = &request.operation
	}
	if _, err := db.Exec(ctx, `update public.automation_workflows set deployment_generation = ?, deployment_status = 'pending', pending_operation_uuid = ?,
		desired_deployment_uuid = ?, updated_at = ? where id = ?`, generation, request.operation, desired, now, w.ID); err != nil {
		return nil, err
	}
	kind := "workflow.deploy.v1"
	details := map[string]any{"operation_uuid": request.operation, "generation": generation, "target": request.target}
	if automation {
		if _, err := db.Exec(ctx, `update public.automation_actions set status = 'cancelled', diagnostic = 'Deployment replaced or disabled.', updated_at = ?
			where automation_deployment_id in (select id from public.automation_deployments where automation_workflow_id = ?) and status = 'accepted'`, now, w.ID); err != nil {
			return nil, err
		}
		kind = "workflow.deploy.v2"
		details = map[string]any{"operation_uuid": request.operation, "command_grants": json.RawMessage(php.EncodeStored(request.grants, false))}
	}
	payload := php.NewObject()
	payload.Set("operation_uuid", request.operation)
	payload.Set("rule_uuid", w.UUID)
	payload.Set("organization_uuid", by.organization)
	payload.Set("generation", php.Int(generation))
	payload.Set("target", request.target)
	payload.Set("definition", definition)
	if _, err := db.Exec(ctx, `insert into public.device_outbox (uuid, type, payload, created_at) values (gen_random_uuid(), ?, ?::jsonb, ?)`,
		kind, php.EncodeStored(payload, false), now); err != nil {
		return nil, err
	}
	organization := w.OrganizationID
	if err := audit.Record(ctx, audit.Entry{Action: "workflow.deployment_requested", Organization: &organization, Actor: by.actor, SubjectUUID: w.UUID,
		Details: details}); err != nil {
		return nil, err
	}
	// The model just created, as `toArray()` and `only()` give it: the attributes in the
	// order they were filled, the key last, and the time as Carbon writes it.
	if !automation {
		view := php.NewObject()
		view.Set("uuid", request.operation)
		view.Set("generation", php.Int(generation))
		view.Set("draft_revision", php.Int(w.DraftRevision))
		view.Set("target", request.target)
		view.Set("definition_hash", hash)
		view.Set("status", "pending")
		view.Set("stopped_reason", nil)
		view.Set("diagnostic", nil)
		view.Set("created_at", *carbonJSON(&at))
		view.Set("completed_at", nil)

		return view, nil
	}
	created := php.NewObject()
	created.Set("uuid", request.operation)
	created.Set("automation_workflow_id", php.Int(w.ID))
	created.Set("generation", php.Int(generation))
	created.Set("draft_revision", php.Int(w.DraftRevision))
	created.Set("target", request.target)
	created.Set("definition", definition)
	created.Set("definition_hash", hash)
	if grants, isJSON := php.Decode([]byte(*grantsText)); isJSON {
		created.Set("command_grants", grants)
	}
	created.Set("status", "pending")
	created.Set("stopped_reason", request.stoppedReason())
	created.Set("created_by", php.Int(*by.actor))
	created.Set("created_at", *carbonJSON(&at))
	created.Set("id", php.Int(id))

	return created, nil
}

// bindingCurrent refuses a binding whose device does not run the configuration and
// generation the binding names, or is not active.
func bindingCurrent(ctx context.Context, organization int64, binding *php.Object, refusal string) (*web.Response, error) {
	uuid, _ := binding.Get("device_uuid")
	found, err := db.Select[struct {
		Lifecycle                string
		DeploymentStatus         string
		AppliedConfigurationUUID *string
		AppliedGeneration        *int64
	}](ctx, `select lifecycle, deployment_status, applied_configuration_uuid::text as applied_configuration_uuid, applied_generation
		from public.devices where organization_id = ? and uuid::text = ? limit 1 for update`, organization, rules.String(uuid))
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, noDevice), nil
	}
	device := found[0]
	configuration, _ := binding.Get("configuration_uuid")
	generation, _ := binding.Get("generation")
	current := device.Lifecycle == "active" && (device.DeploymentStatus == "applied" || device.DeploymentStatus == "failed") &&
		device.AppliedConfigurationUUID != nil && configuration == *device.AppliedConfigurationUUID
	if whole, isInt := generation.(php.Int); !isInt || device.AppliedGeneration == nil || int64(whole) != *device.AppliedGeneration {
		current = false
	}
	if !current {
		return api.Message(http.StatusUnprocessableEntity, refusal), nil
	}

	return nil, nil
}

// commandNode is one selected setting of a command node: the node with one setting as
// its config.
type commandNode struct {
	id     php.Value
	config *php.Object
}

// commandNodes are the compiled graph's command nodes, one per selected setting.
func commandNodes(graph *php.Object) ([]commandNode, *web.Response, error) {
	nodes, _ := graph.Get("nodes")
	var commands []commandNode
	for _, item := range listOf(nodes) {
		node, _ := php.ObjectOf(item)
		if node == nil {
			return nil, nil, errNotAWorkflow
		}
		if kind, _ := node.Get("type"); kind != "action.command.v1" {
			continue
		}
		config, _ := node.Get("config")
		configurations, err := commandConfigurations(config)
		if refusal := refusalOf(err); refusal != nil {
			return nil, refusal, nil
		} else if err != nil {
			return nil, nil, err
		}
		id, _ := node.Get("id")
		for _, one := range configurations {
			object, _ := php.ObjectOf(one)
			if object == nil {
				return nil, nil, errNotAWorkflow
			}
			commands = append(commands, commandNode{id: id, config: object})
		}
	}

	return commands, nil, nil
}

// looseText is `==` between two values the rules let through as text.
func looseText(a, b php.Value) bool {
	x, isText := a.(string)
	if !isText {
		return false
	}
	switch b := b.(type) {
	case string:
		return x == b
	case php.Int:
		return x == strconv.FormatInt(int64(b), 10)
	}

	return false
}

// grantAllowed checks the one grant approving a selected setting: the same binding,
// value and no shorter cooldown than the node's, a device the approver may command, and
// a value and duration the device takes.
func grantAllowed(ctx context.Context, organization int64, graph *php.Object, command commandNode, grants []php.Value) (*web.Response, error) {
	binding, _ := command.config.Get("binding")
	var matches []*php.Object
	for _, item := range grants {
		grant, _ := php.ObjectOf(item)
		if grant == nil {
			continue
		}
		node, _ := grant.Get("node_id")
		bound, _ := grant.Get("binding")
		if looseText(node, command.id) && looseText(bound, binding) {
			matches = append(matches, grant)
		}
	}
	if len(matches) != 1 {
		return api.Message(http.StatusUnprocessableEntity, "Approve each selected setting exactly once."), nil
	}
	grant := matches[0]
	granted, _ := grant.Get("binding")
	value, _ := grant.Get("value")
	wanted, _ := command.config.Get("value")
	cooldown, _ := grant.Get("cooldown_seconds")
	least, _ := command.config.Get("cooldown_seconds")
	long := true
	if least != nil {
		have, _ := rules.Numeric(cooldown)
		need, _ := rules.Numeric(least)
		long = have >= need
	}
	if !identical(granted, binding) || !identical(value, wanted) || !long {
		return api.Message(http.StatusUnprocessableEntity, "Command grant does not match the reviewed node."), nil
	}
	bindings, _ := graph.Get("bindings")
	var role *php.Object
	for _, item := range listOf(bindings) {
		if object, isArray := php.ObjectOf(item); isArray {
			if named, _ := object.Get("role"); looseText(granted, named) {
				role = object
				break
			}
		}
	}
	if role == nil {
		return nil, errNotAWorkflow
	}
	deviceUUID, _ := role.Get("device_uuid")
	devices, err := db.Select[struct {
		ID   int64
		Name string
	}](ctx, `select id, name from public.devices where organization_id = ? and uuid::text = ? limit 1`, organization, rules.String(deviceUUID))
	if err != nil {
		return nil, err
	}
	if len(devices) == 0 {
		return api.Message(http.StatusNotFound, noDevice), nil
	}
	if refused := access.Authorize(ctx, authorization.DeviceCommand); refused != nil {
		return refused, nil
	}

	return grantFits(ctx, devices[0].ID, devices[0].Name, role, grant)
}

// grantFits is DagDeployment::ensureAllowed: a value the point of a collected device
// does not allow, or a duration on a setting that takes nothing out of automatic, is
// refused at the review.
func grantFits(ctx context.Context, device int64, name string, binding, grant *php.Object) (*web.Response, error) {
	configurationUUID, _ := binding.Get("configuration_uuid")
	parameterUUID, _ := binding.Get("parameter_uuid")
	found, err := db.Select[*string](ctx, `select definition->>'profile_canonical_json' from public.device_configurations where device_id = ? and uuid::text = ? limit 1`,
		device, rules.String(configurationUUID))
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, noConfiguration), nil
	}
	parameter := firstWhere(parametersOf(found[0]), "uuid", rules.String(parameterUUID))
	if parameter == nil {
		return nil, nil
	}
	label, _ := parameter.Get("label")
	if label == nil {
		label, _ = parameter.Get("key")
	}
	setting := name + " · " + rules.String(label)
	refuseGrant := func(message string) *web.Response {
		invalid := &api.Invalid{}
		invalid.Add("command_grants", setting+": "+message)

		return invalid.Response()
	}
	value, _ := grant.Get("value")
	if err := insidePointMap(ctx, device, parameter, value); err != nil {
		answer := answerOf(err)
		if answer == nil {
			return nil, err
		}

		return refuseGrant(messageOf(answer, "This point cannot be commanded.")), nil
	}
	if duration, _ := grant.Get("override_duration"); duration != nil {
		points, err := overridePoints(ctx, device)
		if err != nil {
			return nil, err
		}
		key, _ := parameter.Get("key")
		point, has := points[rules.String(key)]
		if !has || sameSetting(value, point.Automatic) {
			return refuseGrant("a duration is for a setting that takes equipment out of automatic."), nil
		}
	}

	return nil, nil
}

// messageOf is the first message a refusal gives: a field's first error, or its message.
func messageOf(answer *web.Response, otherwise string) string {
	decoded, _ := php.Decode(answer.Body)
	body, _ := php.ObjectOf(decoded)
	if body == nil {
		return otherwise
	}
	if errors, has := body.Get("errors"); has {
		if fields, isArray := php.ObjectOf(errors); isArray {
			for _, key := range fields.Keys {
				if messages := listOf(fields.Values[key]); len(messages) > 0 {
					return rules.String(messages[0])
				}
			}
		}
	}
	if message, has := body.Get("message"); has && message != nil {
		return rules.String(message)
	}

	return otherwise
}

// movedMessage is DagDeployment::moved: why an automation bound to moved devices
// cannot be turned on.
func movedMessage(moved *php.Object) string {
	first, _ := php.ObjectOf(moved.Values[moved.Keys[0]])
	name, _ := first.Get("name")
	organization, _ := first.Get("organization_name")
	others := len(moved.Keys) - 1
	message := rules.String(name)
	if others > 0 {
		noun := "devices"
		if others == 1 {
			noun = "device"
		}
		message += " and " + strconv.Itoa(others) + " other " + noun
	}
	message += " moved"
	if organization != nil && rules.String(organization) != "" {
		message += " to " + rules.String(organization)
	}
	pronoun := "it"
	if others > 0 {
		pronoun = "them"
	}

	return message + ". Remove " + pronoun + " from this automation before turning it on."
}

// deployGeofence is WorkflowDeploymentService::request, inside the transaction that
// locked the workflow.
func deployGeofence(ctx context.Context, by deployer, w workflowRow, request deployRequest) (php.Value, error) {
	existing, err := existingDeployment(ctx, request.operation)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		if !existing.sameRequest(w, request) {
			return nil, refuse(api.Message(http.StatusConflict, "Operation identity was already used for another request."))
		}

		return existing.view(), nil
	}
	if !strictInt(request.expected, w.DeploymentGeneration) || !strictInt(request.revision, w.DraftRevision) {
		return nil, refuse(api.Message(http.StatusConflict, "Workflow changed. Reload before deploying."))
	}
	if w.Pending != nil {
		return nil, refuse(api.Message(http.StatusConflict, "Wait for the pending deployment."))
	}
	var definition, hash php.Value
	if request.target == "active" {
		stored, err := db.SelectOne[*string](ctx, `select definition::text from public.automation_workflows where id = ?`, w.ID)
		if err != nil {
			return nil, err
		}
		current, _ := php.ObjectOf(jsonColumn(stored))
		if current == nil {
			return nil, errNotAWorkflow
		}
		bound, _ := current.Get("binding")
		binding, _ := php.ObjectOf(bound)
		if binding == nil {
			return nil, errNotAWorkflow
		}
		if refusal, err := bindingCurrent(ctx, w.OrganizationID, binding, "Activate against the currently applied device configuration and generation."); err != nil || refusal != nil {
			if refusal != nil {
				return nil, refuse(refusal)
			}

			return nil, err
		}
		graph, err := w.graph()
		if err != nil {
			return nil, err
		}
		graph.Set("version_uuid", request.operation)
		emptyConfigs(graph)
		body := php.NewObject()
		body.Set("workflow", graph)
		answer, refused, err := runtime.Post(ctx, "/internal/workflows/compile", body)
		if err != nil {
			return nil, err
		}
		if refused != nil {
			return nil, refuse(refused)
		}
		compiled, _ := php.ObjectOf(answer)
		if compiled == nil {
			compiled = php.NewObject()
		}
		valid, _ := compiled.Get("valid")
		definition, _ = compiled.Get("definition")
		hash, _ = compiled.Get("definition_hash")
		if !rules.Truthy(valid) || definition == nil || hash == nil {
			return nil, refuse(api.Message(http.StatusServiceUnavailable, "The runtime did not compile the activation snapshot."))
		}
	}

	return requestDeployment(ctx, by, w, request, definition, hash, false)
}

// RequestGeofenceDeployment is WorkflowDeploymentService::request for a geofence's
// workflow, as a geofence activation asks for it: in a transaction of its own, the
// workflow locked, on behalf of actor (nil for an application). A refusal comes back
// as an error input.AnswerOf reads.
func RequestGeofenceDeployment(ctx context.Context, workflow int64, actor *int64, operation, target string, revision, generation int64) (php.Value, error) {
	var deployment php.Value
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.Select[int64](ctx, `select id from public.automation_workflows where id = ? for update`, workflow)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return refuse(api.Message(http.StatusNotFound, "No query results for model ["+php.Workflow+"] "+strconv.FormatInt(workflow, 10)))
		}
		w, err := loadWorkflow(ctx, workflow)
		if err != nil {
			return err
		}
		organization, err := db.SelectOne[string](ctx, `select uuid::text from public.organizations where id = ?`, w.OrganizationID)
		if err != nil {
			return err
		}
		deployment, err = deployGeofence(ctx, deployer{actor: actor, organization: organization}, w,
			deployRequest{operation: operation, target: target, revision: php.Int(revision), expected: php.Int(generation)})

		return err
	})

	return deployment, err
}
