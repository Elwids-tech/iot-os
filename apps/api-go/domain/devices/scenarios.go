package devices

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// An automation's scenarios (ScenarioController, ScenarioSimulation): saved runs of
// readings and clock ticks with what each step should do, run against the draft by the
// runtime's side-effect-free simulator. Reading them works while automations are off;
// saving and running does not.

const scenarioClass = `App\Domain\Automation\Models\Scenario`

// scenarioRow is a row of `automation_scenarios`, in its columns' order.
type scenarioRow struct {
	ID                   int64
	UUID                 string
	AutomationWorkflowID int64
	Name                 string
	Revision             int64
	DraftRevision        int64
	Definition           string
	UpdatedBy            *int64
	CreatedAt            *time.Time
	UpdatedAt            *time.Time
}

const scenarioColumns = `id, uuid::text as uuid, automation_workflow_id, name, revision, draft_revision, definition::text as definition,
	updated_by, created_at, updated_at`

// view is the scenario as its model serializes: every column, its definition decoded.
func (s scenarioRow) view() *php.Object {
	definition, _ := php.Decode([]byte(s.Definition))

	return pairs("id", php.Int(s.ID), "uuid", s.UUID, "automation_workflow_id", php.Int(s.AutomationWorkflowID), "name", s.Name,
		"revision", php.Int(s.Revision), "draft_revision", php.Int(s.DraftRevision), "definition", definition, "updated_by", intOrNull(s.UpdatedBy),
		"created_at", stampOrNull(s.CreatedAt), "updated_at", stampOrNull(s.UpdatedAt))
}

// scenarioAllowed is ScenarioController::authorize: reading needs Workflow.view and
// anything else Workflow.manage with automations on; only a v2 automation has
// scenarios, and the scenario named (bound before, as the route binds it) must be one
// of its own.
func scenarioAllowed(r *web.Request, scenario *scenarioRow) (*access.Context, workflowRow, *web.Response) {
	ctx := r.Context()
	permission := authorization.WorkflowManage
	if r.Method == http.MethodGet {
		permission = authorization.WorkflowView
	}
	in, refused := workflowAllowed(r, permission)
	if refused != nil {
		return nil, workflowRow{}, refused
	}
	if r.Method != http.MethodGet {
		if off, err := automationsEnabled(ctx, in.OrganizationID); err != nil {
			return nil, workflowRow{}, web.Fail(err)
		} else if off != nil {
			return nil, workflowRow{}, off
		}
	}
	w, err := loadWorkflow(ctx, in.Workflow.ID)
	if err != nil {
		return nil, workflowRow{}, web.Fail(err)
	}
	if refused := v2Only(w, "Scenarios require a v2 workflow."); refused != nil {
		return nil, workflowRow{}, refused
	}
	if scenario != nil && scenario.AutomationWorkflowID != w.ID {
		return nil, workflowRow{}, api.Message(http.StatusNotFound, "")
	}

	return in, w, nil
}

// boundScenario is the scenario the route names, found by its UUID as the route binds it.
func boundScenario(r *web.Request) (*scenarioRow, *web.Response) {
	key := r.PathValue("scenario")
	found, err := db.Select[scenarioRow](r.Context(), `select `+scenarioColumns+` from public.automation_scenarios where uuid::text = ?`, key)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(found) == 0 {
		return nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+scenarioClass+"] "+key))
	}

	return &found[0], nil
}

// ScenarioIndex answers GET .../workflows/{workflow}/scenarios: the automation's
// scenarios, the last changed first.
func ScenarioIndex(r *web.Request) *web.Response {
	_, w, refused := scenarioAllowed(r, nil)
	if refused != nil {
		return refused
	}
	rows, err := db.Select[scenarioRow](r.Context(), `select `+scenarioColumns+` from public.automation_scenarios
		where automation_workflow_id = ? order by updated_at desc`, w.ID)
	if err != nil {
		return web.Fail(err)
	}
	list := php.List{}
	for _, row := range rows {
		list = append(list, row.view())
	}

	return runtime.JSON(data(list))
}

// ScenarioSave answers POST .../scenarios (a new scenario, 201) and PUT
// .../scenarios/{scenario} (an edit): both need the draft and the scenario unchanged
// since the client read them, and steps that still fit the draft.
func ScenarioSave(r *web.Request) *web.Response {
	ctx := r.Context()
	var scenario *scenarioRow
	if r.PathValue("scenario") != "" {
		bound, refused := boundScenario(r)
		if refused != nil {
			return refused
		}
		scenario = bound
	}
	in, w, refused := scenarioAllowed(r, scenario)
	if refused != nil {
		return refused
	}
	fields := draftFields(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"name", "required|string|max:120"}, {"draft_revision", "required|integer|min:1"}, {"revision", "required|integer|min:0"},
		{"definition", "required|array:steps"},
	}); invalid.Any() {
		return invalid.Response()
	}
	name, _ := fields.Get("name")
	draftRevision, _ := fields.Get("draft_revision")
	revision, _ := fields.Get("revision")
	definition, _ := fields.Get("definition")
	if len(php.Encode(definition)) > 262144 {
		return api.Message(http.StatusUnprocessableEntity, "Scenario is too large.")
	}

	var saved scenarioRow
	var created bool
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.SelectOne[int64](ctx, `select draft_revision from public.automation_workflows where id = ? for update`, w.ID)
		if err != nil {
			return err
		}
		if !strictInt(draftRevision, locked) {
			return refuse(api.Message(http.StatusConflict, "Workflow changed. Reload before saving this scenario."))
		}
		current := int64(0)
		if scenario != nil {
			row, err := db.SelectOne[scenarioRow](ctx, `select `+scenarioColumns+` from public.automation_scenarios where id = ? for update`, scenario.ID)
			if err != nil {
				return err
			}
			current = row.Revision
		}
		if !strictInt(revision, current) {
			return refuse(api.Message(http.StatusConflict, "Scenario changed. Reload before saving."))
		}
		if scenario == nil {
			count, err := db.SelectOne[int64](ctx, `select count(*) from public.automation_scenarios where automation_workflow_id = ?`, w.ID)
			if err != nil {
				return err
			}
			if count >= 50 {
				return refuse(api.Message(http.StatusUnprocessableEntity, "A workflow supports up to 50 scenarios."))
			}
		}
		w.DraftRevision = locked
		if _, refused, err := scenarioSteps(definition, w); err != nil || refused != nil {
			if refused != nil {
				return refuse(refused)
			}

			return err
		}
		stored := php.EncodeStored(definition, false)
		actor := in.User.ID
		now := date.Now(ctx)
		if scenario == nil {
			created = true
			saved, err = db.SelectOne[scenarioRow](ctx, `insert into public.automation_scenarios (uuid, automation_workflow_id, name, revision, draft_revision,
				definition, updated_by, created_at, updated_at) values (?::uuid, ?, ?, 1, ?, ?::json, ?, ?, ?) returning `+scenarioColumns,
				uuid.NewString(), w.ID, name, rules.Whole(draftRevision), stored, actor, now.Truncate(time.Second), now.Truncate(time.Second))
		} else {
			saved, err = db.SelectOne[scenarioRow](ctx, `update public.automation_scenarios set name = ?, revision = ?, draft_revision = ?, definition = ?::json,
				updated_by = ?, updated_at = ? where id = ? returning `+scenarioColumns,
				name, current+1, rules.Whole(draftRevision), stored, actor, now.Truncate(time.Second), scenario.ID)
		}
		saved.UpdatedAt = &now
		if created {
			saved.CreatedAt = &now
		}

		return err
	})
	if refused := answerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}
	if !created {
		return runtime.JSON(data(saved.view()))
	}
	// A new model serializes in the order its attributes were set: the workflow and
	// revision it was made with, what was filled, the UUID made on creating, the
	// timestamps, then the id.
	definitionValue, _ := php.Decode([]byte(saved.Definition))
	view := pairs("automation_workflow_id", php.Int(saved.AutomationWorkflowID), "revision", php.Int(saved.Revision), "name", saved.Name,
		"draft_revision", php.Int(saved.DraftRevision), "definition", definitionValue, "updated_by", intOrNull(saved.UpdatedBy), "uuid", saved.UUID,
		"updated_at", stampOrNull(saved.UpdatedAt), "created_at", stampOrNull(saved.CreatedAt), "id", php.Int(saved.ID))

	return runtime.JSON(data(view)).WithStatus(http.StatusCreated)
}

// ScenarioDestroy answers DELETE .../scenarios/{scenario}: gone when the revision sent
// is still the scenario's.
func ScenarioDestroy(r *web.Request) *web.Response {
	scenario, refused := boundScenario(r)
	if refused != nil {
		return refused
	}
	if _, _, refused := scenarioAllowed(r, scenario); refused != nil {
		return refused
	}
	fields := input.All(r)
	if invalid := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	revision, _ := fields.Get("revision")
	gone, err := db.Exec(r.Context(), `delete from public.automation_scenarios where id = ? and revision = ?`, scenario.ID, rules.Whole(revision))
	if err != nil {
		return web.Fail(err)
	}
	if deleted, err := gone.RowsAffected(); err != nil {
		return web.Fail(err)
	} else if deleted != 1 {
		return api.Message(http.StatusConflict, "Scenario changed.")
	}

	return runtime.JSON(pairs("deleted", true))
}

// ScenarioRun answers POST .../scenarios/{scenario}/runs: the scenario's steps run
// against the draft by the runtime's simulator, checked against what each step expects,
// and kept with the last 20 runs.
func ScenarioRun(r *web.Request) *web.Response {
	ctx := r.Context()
	scenario, refused := boundScenario(r)
	if refused != nil {
		return refused
	}
	in, w, refused := scenarioAllowed(r, scenario)
	if refused != nil {
		return refused
	}
	fields := draftFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:1"}, {"draft_revision", "required|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	revision, _ := fields.Get("revision")
	draftRevision, _ := fields.Get("draft_revision")
	if !strictInt(revision, scenario.Revision) || !strictInt(draftRevision, w.DraftRevision) {
		return api.Message(http.StatusConflict, "Workflow or scenario changed. Reload before running.")
	}
	definition, _ := php.Decode([]byte(scenario.Definition))
	steps, refused, err := scenarioSteps(definition, w)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	graph, err := w.graph()
	if err != nil {
		return web.Fail(err)
	}
	output, refused, err := runtime.Post(ctx, "/internal/dag/simulate", pairs("workflow", graph, "steps", steps))
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	result := evaluateScenario(definition, graph, output)
	hash, err := db.SelectOne[*string](ctx, `select definition_hash from public.automation_workflows where id = ?`, w.ID)
	if err != nil {
		return web.Fail(err)
	}
	actor := in.User.ID
	now := date.Now(ctx).UTC()
	run := pairs("uuid", uuid.NewString(), "automation_scenario_id", php.Int(scenario.ID), "scenario_revision", php.Int(scenario.Revision),
		"draft_revision", php.Int(w.DraftRevision), "definition_hash", textOrNull(hash), "scenario", definition, "result", result,
		"created_by", php.Int(actor), "created_at", now.Format("2006-01-02T15:04:05-07:00"))
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Select[int64](ctx, `select id from public.automation_scenarios where id = ? for update`, scenario.ID); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.automation_scenario_runs (uuid, automation_scenario_id, scenario_revision, draft_revision,
			definition_hash, scenario, result, created_by, created_at) values (?::uuid, ?, ?, ?, ?, ?, ?, ?, ?)`,
			run.Values["uuid"], scenario.ID, scenario.Revision, w.DraftRevision, hash, php.EncodeStored(definition, false),
			php.EncodeStored(result, false), actor, now.Truncate(time.Second)); err != nil {
			return err
		}
		_, err := db.Exec(ctx, `delete from public.automation_scenario_runs where automation_scenario_id = ? and id not in
			(select id from public.automation_scenario_runs where automation_scenario_id = ? order by id desc limit 20)`, scenario.ID, scenario.ID)

		return err
	})
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(data(run))
}

// ScenarioHistory answers GET .../scenarios/{scenario}/runs: the last 20 runs, newest
// first, as the database holds them.
func ScenarioHistory(r *web.Request) *web.Response {
	scenario, refused := boundScenario(r)
	if refused != nil {
		return refused
	}
	if _, _, refused := scenarioAllowed(r, scenario); refused != nil {
		return refused
	}
	runs, err := db.Select[struct {
		ID                   int64
		UUID                 string
		AutomationScenarioID int64
		ScenarioRevision     int64
		DraftRevision        int64
		DefinitionHash       *string
		Scenario             string
		Result               string
		CreatedBy            *int64
		CreatedAt            string
	}](r.Context(), `select id, uuid::text as uuid, automation_scenario_id, scenario_revision, draft_revision, definition_hash,
		scenario::text as scenario, result::text as result, created_by, created_at::text as created_at
		from public.automation_scenario_runs where automation_scenario_id = ? order by id desc limit 20`, scenario.ID)
	if err != nil {
		return web.Fail(err)
	}
	list := php.List{}
	for _, run := range runs {
		scenarioValue, _ := php.Decode([]byte(run.Scenario))
		result, _ := php.Decode([]byte(run.Result))
		list = append(list, pairs("id", php.Int(run.ID), "uuid", run.UUID, "automation_scenario_id", php.Int(run.AutomationScenarioID),
			"scenario_revision", php.Int(run.ScenarioRevision), "draft_revision", php.Int(run.DraftRevision), "definition_hash", textOrNull(run.DefinitionHash),
			"scenario", scenarioValue, "result", result, "created_by", intOrNull(run.CreatedBy), "created_at", run.CreatedAt))
	}

	return runtime.JSON(data(list))
}

// scenarioEpoch is where a scenario's clock starts: 2030-01-01T00:00:00Z.
const scenarioEpoch = 1893456000

func scenarioAt(offset int64) string {
	return time.Unix(scenarioEpoch+offset, 0).UTC().Format("2006-01-02T15:04:05Z")
}

// scenarioSteps is ScenarioSimulation::steps: the definition checked against the draft
// and turned into the simulator's steps, each a time and the telemetry event committed
// then (none for a clock tick).
func scenarioSteps(definition php.Value, w workflowRow) (php.List, *web.Response, error) {
	fields, _ := php.ObjectOf(definition)
	if fields == nil {
		fields = php.NewObject()
	}
	if invalid := rules.Validate(fields, [][2]string{
		{"steps", "required|array|min:1|max:100"},
		{"steps.*", "array:label,at_seconds,device_uuid,readings,expected_actions,expected_outputs"},
		{"steps.*.label", "required|string|max:120"},
		{"steps.*.at_seconds", "required|integer|min:0|max:604800"},
		{"steps.*.device_uuid", "nullable|uuid"},
		{"steps.*.readings", "present|array|max:100"},
		{"steps.*.readings.*", "array:binding,value,quality,age_seconds"},
		{"steps.*.readings.*.binding", "required|string|max:120"},
		{"steps.*.readings.*.value", "present"},
		{"steps.*.readings.*.quality", "required|in:good,bad"},
		{"steps.*.readings.*.age_seconds", "required|integer|min:0|max:604800"},
		{"steps.*.expected_actions", "present|array|max:100"},
		{"steps.*.expected_actions.*", "integer|min:0|max:100"},
		{"steps.*.expected_outputs", "present|array|max:100"},
		{"steps.*.expected_outputs.*", "array:node_id,port,known,value"},
		{"steps.*.expected_outputs.*.node_id", "required|string|max:120"},
		{"steps.*.expected_outputs.*.port", "required|string|max:120"},
		{"steps.*.expected_outputs.*.known", "required|boolean"},
		{"steps.*.expected_outputs.*.value", "present"},
	}); invalid.Any() {
		return nil, invalid.Response(), nil
	}
	graph, err := w.graph()
	if err != nil {
		return nil, nil, err
	}
	nodeList, _ := graph.Get("nodes")
	nodes := map[string]*php.Object{}
	roles := map[string]bool{}
	for _, item := range listOf(nodeList) {
		node, _ := php.ObjectOf(item)
		if node == nil {
			continue
		}
		id, _ := node.Get("id")
		nodes[rules.String(id)] = node
		if kind, _ := node.Get("type"); kind == "source.parameter.v1" {
			config, _ := node.Get("config")
			if object, _ := php.ObjectOf(config); object != nil {
				if binding, found := object.Get("binding"); found {
					roles[rules.String(binding)] = true
				}
			}
		}
	}
	// The bound sources by role, in the order they first appear, the last of a role kept.
	bindingList, _ := graph.Get("bindings")
	var order []string
	bindings := map[string]*php.Object{}
	for _, item := range listOf(bindingList) {
		binding, _ := php.ObjectOf(item)
		if binding == nil {
			continue
		}
		role, _ := binding.Get("role")
		key := rules.String(role)
		if !roles[key] {
			continue
		}
		if _, seen := bindings[key]; !seen {
			order = append(order, key)
		}
		bindings[key] = binding
	}
	organization, _ := graph.Get("organization_uuid")
	stepsValue, _ := fields.Get("steps")
	previous := int64(-1)
	result := php.List{}
	for i, item := range listOf(stepsValue) {
		step, _ := php.ObjectOf(item)
		fail := func(message string) (php.List, *web.Response, error) {
			invalid := &api.Invalid{}
			invalid.Add("definition.steps."+strconv.Itoa(i), message)

			return nil, invalid.Response(), nil
		}
		at, _ := step.Get("at_seconds")
		seconds := rules.Whole(at)
		if (i == 0 && !identical(at, php.Int(0))) || seconds <= previous {
			return fail("Start at 0 seconds and use strictly increasing step times.")
		}
		previous = seconds
		actions, _ := step.Get("expected_actions")
		if object, _ := php.ObjectOf(actions); object != nil {
			for _, id := range object.Keys {
				kind, _ := nodeType(nodes, id)
				if !strings.HasPrefix(kind, "action.") {
					return fail("Action node " + id + " no longer exists.")
				}
			}
		} else {
			for id := range listOf(actions) {
				kind, _ := nodeType(nodes, strconv.Itoa(id))
				if !strings.HasPrefix(kind, "action.") {
					return fail("Action node " + strconv.Itoa(id) + " no longer exists.")
				}
			}
		}
		outputs, _ := step.Get("expected_outputs")
		for _, item := range listOf(outputs) {
			check, _ := php.ObjectOf(item)
			node, _ := check.Get("node_id")
			if _, found := nodes[rules.String(node)]; !found {
				return fail("An expected node no longer exists.")
			}
			known, _ := check.Get("known")
			value, _ := check.Get("value")
			if rules.Truthy(known) && !scalar(value) {
				return fail("Known output expectations require a scalar value.")
			}
		}
		deviceValue, _ := step.Get("device_uuid")
		device := ""
		if deviceValue != nil {
			device = rules.String(deviceValue)
		}
		var deviceBindings []*php.Object
		for _, role := range order {
			bound, _ := bindings[role].Get("device_uuid")
			if looselyEqualText(bound, deviceValue) {
				deviceBindings = append(deviceBindings, bindings[role])
			}
		}
		readingsValue, _ := step.Get("readings")
		if rules.Truthy(deviceValue) && len(deviceBindings) == 0 {
			return fail("Select a source device bound to this workflow.")
		}
		if !rules.Truthy(deviceValue) && rules.Truthy(readingsValue) {
			return fail("Clock steps cannot include readings.")
		}
		readings := php.List{}
		seen := map[string]bool{}
		for _, item := range listOf(readingsValue) {
			reading, _ := php.ObjectOf(item)
			role, _ := reading.Get("binding")
			var bound *php.Object
			for _, candidate := range deviceBindings {
				if name, _ := candidate.Get("role"); rules.String(name) == rules.String(role) {
					bound = candidate
				}
			}
			var parameter string
			if bound != nil {
				value, _ := bound.Get("parameter_uuid")
				parameter = rules.String(value)
			}
			if bound == nil || seen[parameter] {
				return fail("Readings must use distinct source parameters from the selected device.")
			}
			seen[parameter] = true
			value, _ := reading.Get("value")
			dataType, _ := bound.Get("data_type")
			var valid bool
			switch rules.String(dataType) {
			case "number", "integer":
				_, isInt := value.(php.Int)
				_, isFloat := value.(php.Float)
				valid = isInt || isFloat
			case "boolean":
				_, valid = value.(bool)
			default:
				_, valid = value.(string)
			}
			if value != nil && !valid {
				roleName, _ := bound.Get("role")
				return fail("Invalid value type for " + rules.String(roleName) + ".")
			}
			if text, isText := value.(string); isText && len(text) > 1024 {
				return fail("Reading values are too long.")
			}
			unit, _ := bound.Get("unit")
			var unitValue php.Value
			if rules.Truthy(unit) {
				unitValue = unit
			}
			parameterValue, _ := bound.Get("parameter_uuid")
			quality, _ := reading.Get("quality")
			age, _ := reading.Get("age_seconds")
			readings = append(readings, pairs("parameter_uuid", parameterValue, "data_type", dataType, "unit", unitValue, "value", value,
				"quality", quality, "observed_at", scenarioAt(previous-rules.Whole(age))))
		}
		var event php.Value
		if device != "" && rules.Truthy(deviceValue) {
			first := deviceBindings[0]
			configuration, _ := first.Get("configuration_uuid")
			generation, _ := first.Get("generation")
			event = pairs("schema_version", "telemetry.committed.v1", "event_id", uuid.NewString(), "organization_uuid", organization,
				"device_uuid", deviceValue, "configuration_uuid", configuration, "generation", generation, "readings", readings)
		}
		result = append(result, pairs("at", scenarioAt(previous), "event", event))
	}

	return result, nil, nil
}

func nodeType(nodes map[string]*php.Object, id string) (string, bool) {
	node, found := nodes[id]
	if !found {
		return "", false
	}
	kind, _ := node.Get("type")
	text, _ := kind.(string)

	return text, true
}

// looselyEqualText is a collection's `where` (`==`) between a binding's device and the
// step's: two texts the same, or both empty.
func looselyEqualText(a, b php.Value) bool {
	if a == nil || b == nil {
		return !rules.Truthy(a) && !rules.Truthy(b) || a == b
	}

	return rules.String(a) == rules.String(b)
}

// evaluateScenario is ScenarioSimulation::evaluate: each step's evidence, action
// requests and expected outputs checked against what the simulator reported.
func evaluateScenario(definition php.Value, graph *php.Object, simulation php.Value) *php.Object {
	nodeList, _ := graph.Get("nodes")
	var actions []string
	for _, item := range listOf(nodeList) {
		node, _ := php.ObjectOf(item)
		if node == nil {
			continue
		}
		kind, _ := node.Get("type")
		if strings.HasPrefix(rules.String(kind), "action.") {
			id, _ := node.Get("id")
			actions = append(actions, rules.String(id))
		}
	}
	output, _ := php.ObjectOf(simulation)
	var simulated []php.Value
	if output != nil {
		stepsValue, _ := output.Get("steps")
		simulated = listOf(stepsValue)
	}
	definitionObject, _ := php.ObjectOf(definition)
	stepsValue, _ := definitionObject.Get("steps")
	steps := listOf(stepsValue)
	checks := php.List{}
	allPassed := true
	add := func(check *php.Object) {
		if passed, _ := check.Get("passed"); passed != true {
			allPassed = false
		}
		checks = append(checks, check)
	}
	for i, item := range steps {
		step, _ := php.ObjectOf(item)
		var result *php.Object
		if i < len(simulated) {
			result, _ = php.ObjectOf(simulated[i])
		}
		complete := false
		if result != nil {
			truncated, found := result.Get("trace_truncated")
			complete = found && truncated != nil && !rules.Truthy(truncated)
		}
		add(pairs("step", php.Int(i), "node_id", nil, "label", "Complete simulation evidence", "expected", true, "actual", complete, "passed", complete))
		var intents []php.Value
		if result != nil {
			value, _ := result.Get("intents")
			intents = listOf(value)
		}
		counts := map[string]int64{}
		var counted []string
		for _, item := range intents {
			intent, _ := php.ObjectOf(item)
			if intent == nil {
				continue
			}
			id, found := intent.Get("node_id")
			if !found {
				continue
			}
			key := rules.String(id)
			if _, seen := counts[key]; !seen {
				counted = append(counted, key)
			}
			counts[key]++
		}
		expectedActions, _ := step.Get("expected_actions")
		expectations, _ := php.ObjectOf(expectedActions)
		seen := map[string]bool{}
		for _, id := range append(append([]string{}, actions...), counted...) {
			if seen[id] {
				continue
			}
			seen[id] = true
			var expected php.Value = php.Int(0)
			if expectations != nil {
				if value, found := expectations.Get(id); found && value != nil {
					expected = value
				}
			}
			actual := php.Int(counts[id])
			add(pairs("step", php.Int(i), "node_id", id, "label", "Action requests", "expected", expected, "actual", actual,
				"passed", complete && identical(actual, expected)))
		}
		trace := map[string]*php.Object{}
		if result != nil {
			value, _ := result.Get("trace")
			for _, item := range listOf(value) {
				entry, _ := php.ObjectOf(item)
				if entry == nil {
					continue
				}
				id, _ := entry.Get("node_id")
				trace[rules.String(id)] = entry
			}
		}
		outputs, _ := step.Get("expected_outputs")
		for _, item := range listOf(outputs) {
			check, _ := php.ObjectOf(item)
			nodeID, _ := check.Get("node_id")
			port, _ := check.Get("port")
			var actual php.Value
			if entry := trace[rules.String(nodeID)]; entry != nil {
				outs, _ := entry.Get("outputs")
				if object, _ := php.ObjectOf(outs); object != nil {
					actual, _ = object.Get(rules.String(port))
				}
			}
			knownValue, _ := check.Get("known")
			known := rules.Truthy(knownValue)
			actualObject, _ := php.ObjectOf(actual)
			same := false
			if actual != nil && actualObject != nil {
				reported, _ := actualObject.Get("known")
				same = reported == known
			}
			expectedValue, _ := check.Get("value")
			if same && known {
				reported, _ := actualObject.Get("value")
				same = identical(reported, expectedValue) || numbersEqual(reported, expectedValue)
			}
			var shown php.Value
			if known {
				shown = expectedValue
			}
			add(pairs("step", php.Int(i), "node_id", nodeID, "label", "Output "+rules.String(port), "expected", pairs("known", known, "value", shown),
				"actual", actual, "passed", complete && same))
		}
	}
	summaries := php.List{}
	for _, item := range simulated {
		step, _ := php.ObjectOf(item)
		trace, intents, truncated := php.Value(php.List{}), php.Value(php.List{}), php.Value(true)
		if step != nil {
			if value, found := step.Get("trace"); found && value != nil {
				trace = value
			}
			if value, found := step.Get("intents"); found && value != nil {
				intents = value
			}
			if value, found := step.Get("trace_truncated"); found && value != nil {
				truncated = value
			}
		}
		summaries = append(summaries, pairs("trace", trace, "intents", intents, "trace_truncated", truncated))
	}

	return pairs("passed", len(simulated) == len(steps) && allPassed, "checks", checks, "steps", summaries, "mode", "side-effect-free")
}

// numbersEqual is the evaluation's numeric comparison: two numbers equal as floats.
func numbersEqual(a, b php.Value) bool {
	x, aNumber := number(a)
	y, bNumber := number(b)

	return aNumber && bNumber && x == y && !math.IsNaN(x)
}

func number(value php.Value) (float64, bool) {
	switch value := value.(type) {
	case php.Int:
		return float64(value), true
	case php.Float:
		return float64(value), true
	}

	return 0, false
}
