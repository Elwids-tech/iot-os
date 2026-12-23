package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/devices"
	"app/domain/geospatial"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// The automation assistant's one tool (WorkflowAssistantTools): it reads the schema,
// devices and geofences the editor reads, with the person's permissions, and previews
// a workflow as a review proposal. It never saves, activates or sends a command.

const (
	workflowToolName        = "WorkflowAssistantTools"
	workflowToolDescription = "Automation draft tools: discover {device_search?:string,control_search?:string,geofence_search?:string} fetches schema and named resources in ONE call; prefer it when building a workflow. schema {}, find_devices {search?:string,page?:integer,controllable?:boolean,device_uuid?:uuid}, find_geofences {search?:string,page?:integer}, preview_workflow {summary:string,workflow:object}. Searches use the same organization and permissions as the editor; pagination metadata indicates more results. No tool saves or activates a workflow or sends device commands."
	// maxContextCharacters is assistant.max_context_characters: a tool's result longer
	// than this is not shown to the model.
	maxContextCharacters = 60000
	// maxToolArguments is the longest arguments_json the tool reads.
	maxToolArguments = 262144
	// toolJSONDepth is json_decode's depth for the arguments.
	toolJSONDepth = 64
	// commandRules explain the example command to the model.
	commandRules = "The example settings keys alarm_enabled and alarm_volume are binding roles, NOT parameter keys or UUIDs. Include one graph.bindings entry for each setting role using the selected device and parameter UUID. config.settings is a JSON object of role:scalar_value, never an array or a JSON string. In a multi-setting node, OMIT config.binding and config.value entirely, even null or empty values. All selected settings must belong to one device. Legacy nodes may use binding/value instead of settings, never both."
	// defaultFreshSeconds, maxFreshSeconds and maxDeliveryDelay size a binding's
	// freshness: the editor's default, a day, and the latest a reading may arrive and
	// still say something of the device's rhythm.
	defaultFreshSeconds = 120
	maxFreshSeconds     = 86400
	maxDeliveryDelay    = 3600
)

// workflowTool is the tool as the provider is offered it.
func workflowTool(reply *automationReply) tool {
	return tool{
		Name: workflowToolName, Description: workflowToolDescription,
		Properties: object(
			"action", object("enum", php.List{"discover", "schema", "find_devices", "find_geofences", "preview_workflow"}, "type", "string"),
			"arguments_json", object("description", "JSON object with arguments for the selected action.", "type", "string"),
		),
		Required: php.List{"action", "arguments_json"},
		Handle:   reply.handleTool,
	}
}

// toolRefusal is why an action was not done, as the model is told it: the validation
// messages by field, and an HTTP refusal's message. Neither is set for any other
// failure.
type toolRefusal struct {
	Details php.Value
	Reason  php.Value
	cause   string
}

func (r *toolRefusal) Error() string { return r.cause }

// refusedWith is the refusal of an answer that refused: its validation messages, or
// the message of the HTTP exception it was. A row that was not found is a
// ModelNotFoundException in PHP, which is no HTTP exception.
func refusedWith(answer *web.Response) *toolRefusal {
	decoded, _ := php.Decode(answer.Body)
	if errs := lookup(decoded, "errors"); errs != nil {
		return &toolRefusal{Details: errs, cause: string(answer.Body)}
	}
	message := rules.String(lookup(decoded, "message"))
	if answer.Status == http.StatusNotFound && strings.HasPrefix(message, "No query results for model") {
		return &toolRefusal{cause: message}
	}

	return &toolRefusal{Reason: message, cause: message}
}

// refusedAs is an HTTP exception's refusal.
func refusedAs(message string) *toolRefusal { return &toolRefusal{Reason: message, cause: message} }

// invalidAs is a ValidationException's refusal.
func invalidAs(field string, messages ...string) *toolRefusal {
	errs := php.List{}
	for _, message := range messages {
		errs = append(errs, message)
	}

	return &toolRefusal{Details: object(field, errs), cause: strings.Join(messages, " ")}
}

// toolFailed is any other failure: the model is told nothing of it.
func toolFailed(err error) *toolRefusal { return &toolRefusal{cause: err.Error()} }

// handleTool is WorkflowAssistantTools::handle: the action's result as JSON, or what
// refused it. A refusal is the model's to correct, so it never fails the reply.
func (a *automationReply) handleTool(ctx context.Context, arguments php.Value) (string, error) {
	result, refusal := a.act(ctx, arguments)
	if refusal == nil {
		encoded := php.EncodeFlags(result, true, false)
		if len(encoded) > maxContextCharacters {
			return `{"error":"Too many resource details. Search for one specific device or geofence by name."}`, nil
		}

		return encoded, nil
	}
	slog.InfoContext(ctx, "Automation assistant tool refused", "run", a.run.ID, "action", lookup(arguments, "action"), "errors", refusal.cause)
	details := refusal.Details
	if details == nil {
		details = php.List{}
	}

	return php.EncodeFlags(object("error", "The automation operation was not completed.", "details", details, "reason", refusal.Reason), false, false), nil
}

// act runs the action the model asked for.
func (a *automationReply) act(ctx context.Context, arguments php.Value) (php.Value, *toolRefusal) {
	status, err := db.Select[string](ctx, `select status from public.assistant_runs where id = ?::uuid`, a.run.ID)
	if err != nil {
		return nil, toolFailed(err)
	}
	if len(status) == 0 || status[0] != "running" {
		return nil, refusedAs("This response is no longer active.")
	}
	c, in, refusal := a.allowed(ctx)
	if refusal != nil {
		return nil, refusal
	}
	ctx = access.With(ctx, in)
	if c.Scope != "automation" {
		return nil, refusedAs("")
	}
	raw, has := objectKey(arguments, "arguments_json")
	if !has {
		return nil, toolFailed(errors.New(`Undefined array key "arguments_json"`))
	}
	text, isText := raw.(string)
	if !isText {
		return nil, toolFailed(errors.New("arguments_json is not a string"))
	}
	if len(text) > maxToolArguments {
		return nil, refusedAs("Tool arguments are too large.")
	}
	decodedArguments, valid := php.Decode([]byte(text))
	if !valid || nesting(decodedArguments) >= toolJSONDepth {
		return nil, toolFailed(errors.New("arguments_json is not JSON"))
	}
	if !isArray(decodedArguments) {
		return nil, refusedAs("")
	}
	fields, _ := php.ObjectOf(decodedArguments)
	action, has := objectKey(arguments, "action")
	if !has {
		return nil, toolFailed(errors.New(`Undefined array key "action"`))
	}
	switch action {
	case "discover":
		return a.discover(ctx, fields)
	case "schema":
		return a.schema(ctx)
	case "find_devices":
		return a.devices(ctx, fields)
	case "find_geofences":
		return result(geospatial.GeofenceList(ctx, fields))
	case "preview_workflow":
		return a.preview(ctx, c, fields)
	}

	return nil, toolFailed(errors.New("Unhandled match case"))
}

// nesting is how deep arrays nest in a value, as json_decode counts its depth.
func nesting(value php.Value) int {
	deepest := 0
	switch v := value.(type) {
	case php.List:
		for _, item := range v {
			deepest = max(deepest, nesting(item))
		}

		return deepest + 1
	case *php.Object:
		for _, key := range v.Keys {
			deepest = max(deepest, nesting(v.Values[key]))
		}

		return deepest + 1
	}

	return 0
}

// result is a shared lookup's answer as an action's.
func result(answer *php.Object, refused *web.Response, err error) (php.Value, *toolRefusal) {
	switch {
	case err != nil:
		return nil, toolFailed(err)
	case refused != nil:
		return nil, refusedWith(refused)
	}

	return answer, nil
}

// allowed is AssistantAccess::conversation of the reply's conversation as it is now.
func (a *automationReply) allowed(ctx context.Context) (*conversation, *access.Context, *toolRefusal) {
	c, err := conversationByID(ctx, a.conversation.ID)
	if err != nil {
		return nil, nil, toolFailed(err)
	}
	if c == nil {
		return nil, nil, toolFailed(errors.New("the conversation is gone"))
	}
	in, refused, err := workerAccess(ctx, c)
	switch {
	case err != nil:
		return nil, nil, toolFailed(err)
	case refused != nil:
		return nil, nil, refusedWith(refused)
	}

	return c, in, nil
}

// schema is WorkflowAssistantTools::descriptionData: the runtime's node types, an
// example of a command that sets several values, and the rules for one.
func (a *automationReply) schema(ctx context.Context) (php.Value, *toolRefusal) {
	if refused := access.Authorize(ctx, authorization.WorkflowView); refused != nil {
		return nil, refusedWith(refused)
	}
	registry, refusal := result(devices.AutomationRegistry(ctx))
	if refusal != nil {
		return nil, refusal
	}
	described, _ := php.ObjectOf(registry)
	described.Set("multi_setting_command_example", object("id", "alarm", "type", "action.command.v1",
		"config", object("settings", object("alarm_enabled", true, "alarm_volume", php.Int(20)), "cooldown_seconds", php.Int(60), "ttl_seconds", php.Int(30))))
	described.Set("command_rules", commandRules)

	return described, nil
}

// discover is the schema with the devices, the devices to control and the geofences
// the model names, in one call.
func (a *automationReply) discover(ctx context.Context, fields *php.Object) (php.Value, *toolRefusal) {
	if invalid := rules.Validate(fields, [][2]string{
		{"device_search", "sometimes|string|min:1|max:255"}, {"control_search", "sometimes|string|min:1|max:255"}, {"geofence_search", "sometimes|string|min:1|max:255"},
	}); invalid.Any() {
		return nil, refusedWith(invalid.Response())
	}
	schema, refusal := a.schema(ctx)
	if refusal != nil {
		return nil, refusal
	}
	found := object("schema", schema)
	for _, search := range [][2]string{{"device_search", "devices"}, {"control_search", "controllable_devices"}, {"geofence_search", "geofences"}} {
		named := fields.Values[search[0]]
		if named == nil {
			continue
		}
		scoped := object("search", named, "controllable", search[0] == "control_search")
		var listed php.Value
		if search[0] == "geofence_search" {
			listed, refusal = result(geospatial.GeofenceList(ctx, scoped))
		} else {
			listed, refusal = a.devices(ctx, scoped)
		}
		if refusal != nil {
			return nil, refusal
		}
		found.Set(search[1], listed)
	}

	return found, nil
}

// devices is the editor's devices with what sizes a binding's freshness: the poll
// interval, the learned reporting interval and how late the newest reading arrived,
// and for each parameter the freshness those add up to.
func (a *automationReply) devices(ctx context.Context, fields *php.Object) (php.Value, *toolRefusal) {
	if refused := access.Authorize(ctx, authorization.WorkflowView); refused != nil {
		return nil, refusedWith(refused)
	}
	listed, refused, err := devices.AutomationResourceList(ctx, fields)
	switch {
	case err != nil:
		return nil, toolFailed(err)
	case refused != nil:
		return nil, refusedWith(refused)
	}
	items, _ := listed.Values["data"].(php.List)
	uuids := make([]string, 0, len(items))
	for _, item := range items {
		uuids = append(uuids, rules.String(lookup(item, "device_uuid")))
	}
	reported := connectivityOf(ctx, access.In(ctx).OrganizationUUID, uuids)
	enriched := php.List{}
	for _, item := range items {
		device, _ := php.ObjectOf(item)
		state := reported[rules.String(device.Values["device_uuid"])]
		var reporting php.Value
		if interval := lookup(state, "reporting_interval_seconds"); interval != nil {
			reporting = php.Int(rules.Whole(interval))
		}
		device.Set("reporting_interval_seconds", reporting)
		delay := deliveryDelay(state)
		device.Set("delivery_delay_seconds", delay)
		// Freshness counts from the observed time, so a reading must outlive its own
		// trip to the runtime and then last until the next one: two of each gap.
		rhythm := 2 * max(rules.Whole(device.Values["poll_interval_seconds"]), rules.Whole(reporting), rules.Whole(delay))
		parameters := php.List{}
		for _, entry := range arrayCast(device.Values["parameters"]) {
			staleAfter := rules.Whole(lookup(entry.Value, "reporting", "stale_after_seconds"))
			parameter := php.NewObject()
			if given, isObject := php.ObjectOf(entry.Value); isObject {
				for _, key := range given.Keys {
					switch key {
					case "uuid", "key", "label", "kind", "data_type", "unit", "accepts_command", "reports_state", "format", "validation":
						parameter.Set(key, given.Values[key])
					}
				}
			}
			basis := "unknown"
			switch {
			case rhythm > 0:
				basis = "device"
			case staleAfter > 0:
				basis = "profile"
			}
			parameter.Set("suggested_fresh_seconds", php.Int(min(maxFreshSeconds, max(defaultFreshSeconds, staleAfter, rhythm))))
			parameter.Set("fresh_seconds_basis", basis)
			parameters = append(parameters, parameter)
		}
		device.Set("parameters", parameters)
		enriched = append(enriched, device)
	}
	listed.Set("data", enriched)

	return listed, nil
}

// connectivityOf is ConnectivityState::reported: what the runtime last heard of each
// device, by UUID; nothing when it cannot say.
func connectivityOf(ctx context.Context, organization string, uuids []string) map[string]php.Value {
	reported := map[string]php.Value{}
	if len(uuids) == 0 {
		return reported
	}
	joined := strings.Join(uuids, ",")
	answer, refused, err := runtime.Get(ctx, "/internal/connectivity", []runtime.Param{{Name: "organization", Value: &organization}, {Name: "devices", Value: &joined}})
	if err != nil || refused != nil {
		return reported
	}
	for _, entry := range arrayCast(lookup(answer, "devices")) {
		uuid, isText := lookup(entry.Value, "device_uuid").(string)
		if !isArray(entry.Value) || !isText {
			continue
		}
		for _, wanted := range uuids {
			if wanted == uuid {
				reported[uuid] = entry.Value

				break
			}
		}
	}

	return reported
}

// deliveryDelay is how long after it was observed the device's newest reading reached
// the runtime; null when that is unknown or longer than an hour (a kept or replayed
// reading).
func deliveryDelay(state php.Value) php.Value {
	heardText, heard := lookup(state, "last_heard_at").(string)
	observedText, observed := lookup(state, "last_observed_at").(string)
	if !heard || !observed {
		return nil
	}
	heardAt, err := time.Parse(time.RFC3339Nano, heardText)
	if err != nil {
		return nil
	}
	observedAt, err := time.Parse(time.RFC3339Nano, observedText)
	if err != nil {
		return nil
	}
	// Carbon's diffInSeconds is fractional; the cast drops the fraction.
	delay := max(0, int64(math.Trunc(heardAt.Sub(observedAt).Seconds())))
	if delay > maxDeliveryDelay {
		return nil
	}

	return php.Int(delay)
}

// preview is WorkflowProposalService::preview: the workflow, its boundaries restored
// and its bindings completed, compiled by the runtime and kept as the conversation's
// one pending proposal.
func (a *automationReply) preview(ctx context.Context, c *conversation, fields *php.Object) (php.Value, *toolRefusal) {
	if _, _, refusal := a.allowed(ctx); refusal != nil {
		return nil, refusal
	}
	if c.Scope != "automation" {
		return nil, refusedAs("")
	}
	if invalid := rules.Validate(fields, [][2]string{{"summary", "required|string|max:255"}, {"workflow", "required|array"}}); invalid.Any() {
		return nil, refusedWith(invalid.Response())
	}
	summary, _ := fields.Values["summary"].(string)
	workflow := clonedArray(fields.Values["workflow"])
	nodes := lookup(workflow, "nodes")
	if nodes != nil && !isArray(nodes) {
		return nil, toolFailed(errors.New("foreach() argument must be of type array|object"))
	}
	for _, node := range arrayCast(nodes) {
		if lookup(node.Value, "type") == "action.command.v1" {
			if refused := access.Authorize(ctx, authorization.DeviceCommand); refused != nil {
				return nil, refusedWith(refused)
			}
		}
	}
	target := draftTarget(c)
	proposed, invalid := restoreGeometry(workflow, target)
	if invalid != nil {
		return nil, refusedWith(invalid.Response())
	}
	if bindings := lookup(proposed, "bindings"); isArray(bindings) {
		completed, err := completedBindings(ctx, c.OrganizationID, bindings)
		if err != nil {
			return nil, toolFailed(err)
		}
		proposed = setIn(proposed, completed, "bindings")
	}
	// Proposals must use the current applied configuration: each binding is named, so
	// the model can refresh it rather than retry blindly.
	outdated, err := outdatedBindings(ctx, c.OrganizationID, arrayCast(lookup(proposed, "bindings")))
	if err != nil {
		return nil, toolFailed(err)
	}
	if len(outdated.Keys) > 0 {
		messages := make([]string, 0, len(outdated.Keys))
		for _, key := range outdated.Keys {
			messages = append(messages, outdated.Values[key].(string))
		}

		return nil, invalidAs("bindings", messages...)
	}
	uuid := str.UUID()
	if c.WorkflowUUID != nil {
		uuid = *c.WorkflowUUID
	}
	compiled, refused, err := devices.CompileAutomation(ctx, proposed, uuid)
	switch {
	case err != nil:
		return nil, toolFailed(err)
	case refused != nil:
		return nil, refusedWith(refused)
	}
	diagnostics := lookup(compiled, "diagnostics")
	if diagnostics == nil {
		diagnostics = php.List{}
	}
	if !rules.Truthy(lookup(compiled, "valid")) {
		var messages []string
		for _, diagnostic := range arrayCast(diagnostics) {
			node := lookup(diagnostic.Value, "node_id")
			if node == nil {
				node = "graph"
			}
			messages = append(messages, textOf(node)+": "+textOf(lookup(diagnostic.Value, "message")))
		}
		if len(messages) == 0 {
			messages = []string{"Invalid workflow."}
		}

		return nil, invalidAs("workflow", messages...)
	}
	definition := clonedArray(lookup(compiled, "definition"))
	if object, isObject := definition.(*php.Object); isObject {
		for _, key := range []string{"uuid", "version_uuid", "organization_uuid"} {
			object.Delete(key)
		}
	}

	id, refusal := a.propose(ctx, c, summary, definition, diagnostics)
	if refusal != nil {
		return nil, refusal
	}
	// The model's attributes as `only()` reads them: the diagnostics through their cast.
	kept, _ := php.Decode(php.Encode(diagnostics))

	return object("id", id, "summary", summary, "diagnostics", kept), nil
}

// propose keeps the workflow as the conversation's pending proposal, superseding
// the one before, and tells the editor.
func (a *automationReply) propose(ctx context.Context, c *conversation, summary string, workflow, diagnostics php.Value) (string, *toolRefusal) {
	id := str.UUID7()
	stopped := errors.New("This response was stopped.")
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.Select[struct{ OnboardingState *string }](ctx,
			`select onboarding_state::text as onboarding_state from public.assistant_conversations where id = ?::uuid for update`, c.ID)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return errors.New(`No query results for model [App\Domain\Assistant\Models\AssistantConversation].`)
		}
		status, err := db.Select[string](ctx, `select status from public.assistant_runs where id = ?::uuid`, a.run.ID)
		if err != nil {
			return err
		}
		if len(status) == 0 || status[0] != "running" {
			return stopped
		}
		before := lookup(decoded(locked[0].OnboardingState), "target")
		changes := php.List{object("operation", "upsert", "values", object("workflow", workflow))}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.assistant_proposals set status = 'superseded', updated_at = ? where conversation_id = ?::uuid and status = 'pending'`, now, c.ID); err != nil {
			return err
		}
		var revision *int64
		if value := lookup(before, "draft_revision"); value != nil {
			whole := rules.Whole(value)
			revision = &whole
		}
		hash := sha256.Sum256([]byte(php.EncodeFlags(php.List{c.ID, before, changes}, false, false)))
		if _, err := db.Exec(ctx, `insert into public.assistant_proposals (id, conversation_id, run_id, section, summary, draft_revision, before, changes, evidence, diagnostics,
			content_hash, created_at, updated_at) values (?::uuid, ?::uuid, ?::uuid, 'workflow', ?, ?, ?::json, ?::json, '[]'::json, ?::json, ?, ?, ?)`,
			id, c.ID, a.run.ID, summary, revision, php.EncodeStored(before, false), php.EncodeStored(changes, false), php.EncodeStored(diagnostics, false),
			hex.EncodeToString(hash[:]), now, now); err != nil {
			return err
		}

		return emit(ctx, c.ID, &a.run.ID, "proposal", object("proposal_id", id))
	})
	switch {
	case errors.Is(err, stopped):
		return "", refusedAs(stopped.Error())
	case err != nil:
		return "", toolFailed(err)
	}

	return id, nil
}
