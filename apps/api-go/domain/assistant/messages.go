package assistant

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/devices"
	"app/domain/help"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
)

// The limits of `config/assistant.php` and DagAuthoring a message is held to.
const (
	maxMessageBytes    = 26214400 // `assistant.max_message_bytes`
	maxDraftCharacters = 30000    // `assistant.max_draft_characters`
	maxWorkflowBytes   = 262144   // DagAuthoring::MAX_WORKFLOW_BYTES
)

// jobStopped is what a reply says when the worker stopped before it was written:
// RunAssistant::failed's words.
const jobStopped = "The worker stopped before this response completed. Check the saved draft before retrying."

// RunAssistant is the PHP job of that name on the assistant queue: it writes one reply.
// A reply whose worker stops fails at once, so it never waits for the recovery to find it.
type RunAssistant struct {
	Run string `json:"runId"`
}

func (RunAssistant) JobOptions() queue.Options {
	return queue.Options{Queue: "assistant", Tries: 1, Timeout: 120 * time.Second}
}

func (j RunAssistant) Handle(ctx context.Context) error {
	// The process that accepted the message may know of a change this one has not read yet:
	// the reply would fail on a switch that is on.
	platformsettings.Forget(ctx)

	return j.write(ctx)
}

// Failed is RunAssistant::failed: a reply that still holds part of the allowance fails
// and gives it back, as spent.
func (j RunAssistant) Failed(ctx context.Context, _ error) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		found, err := db.Select[run](ctx, `select `+runColumns+` where id = ?::uuid for update`, j.Run)
		if err != nil || len(found) == 0 || found[0].ReservedUSD <= 0 {
			return err
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.assistant_runs set status = 'failed', error_code = 'assistant.worker_stopped', error_message = ?,
			finished_at = ?, updated_at = ? where id = ?::uuid`, jobStopped, now, now, j.Run); err != nil {
			return err
		}

		return finish(ctx, j.Run, found[0].ReservedUSD)
	})
}

// Message is `assistant.message`: a reply to the person's message is queued for the
// worker.
func Message(r *web.Request) *web.Response {
	in, c, refused := ownConversation(r)
	if refused != nil {
		return refused
	}
	raw, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	fields := input.JSON(r)
	for name, value := range api.Query(r) {
		if _, sent := fields.Get(name); !sent {
			fields.Set(name, rules.From(value))
		}
	}
	// The assistant that covers every kind of work says where the person is, as a list. The
	// four assistants of today's portal do not, and work on what the conversation did last.
	if _, isArray := php.ObjectOf(fields.Values["page_context"]); isArray {
		return messageAnywhere(r, in, c, raw, fields)
	}
	if refused, err := allowed(r, in, c); err != nil {
		return failed(r, err)
	} else if refused != nil {
		return refused
	}
	if c.Scope == "help" {
		if invalid := rules.Validate(fields, [][2]string{
			{"request_id", "required|uuid"}, {"text", "required|string|max:8000"}, {"page_context", "required|string|max:80"},
			{"source_ids", "prohibited"}, {"answers", "prohibited"}, {"target", "prohibited"}, {"execution_id", "prohibited"},
		}); invalid.Any() {
			return invalid.Response()
		}
		pageContext := fields.Values["page_context"].(string)
		title, refused, err := help.PageTitle(r, pageContext)
		if err != nil {
			return failed(r, err)
		}
		if refused != nil {
			return refused
		}
		return queued(r, c, queuing{
			request: fields.Values["request_id"].(string), prompt: fields.Values["text"].(string),
			helpContext: object("key", pageContext, "title", title),
		})
	}
	if invalid := rules.Validate(fields, [][2]string{
		{"request_id", "required|uuid"}, {"text", "required|string|max:8000"},
		{"source_ids", "sometimes|array|max:5"}, {"source_ids.*", "uuid|distinct"},
		{"execution_id", "sometimes|nullable|integer|min:1|max:9223372036854775807"},
		{"answers", "sometimes|array|max:3"},
		{"answers.*.id", "required|string|max:80"}, {"answers.*.answer", "required|string|max:1000"},
	}); invalid.Any() {
		return invalid.Response()
	}
	execution, cites := fields.Get("execution_id")
	cites = cites && execution != nil
	if cites && c.Scope != "automation" {
		return api.Message(http.StatusUnprocessableEntity, "Execution evidence requires an automation conversation.")
	}
	sources, refused, err := chosenSources(r, c, fields)
	if err != nil {
		return failed(r, err)
	}
	if refused != nil {
		return refused
	}
	decisions, err := changesInstead(r, c, fields.Values["text"].(string))
	if err != nil {
		return failed(r, err)
	}
	var target *php.Object
	if c.Scope == "automation" {
		var refused *web.Response
		target, refused, err = draftOf(r, in.OrganizationID, raw, fields)
		if err != nil {
			return failed(r, err)
		}
		if refused != nil {
			return refused
		}
		if len(sources) > 0 {
			return api.Message(http.StatusUnprocessableEntity, draftOnly)
		}
	}
	plan := queuing{request: fields.Values["request_id"].(string), prompt: fields.Values["text"].(string), sources: sources,
		answers: values(fields.Values["answers"]), target: target, decisions: decisions}
	if cites {
		plan.evaluation = rules.String(execution)
	}

	return queued(r, c, plan)
}

const draftOnly = "Automation conversations use the current draft and authorized resources."

// messageAnywhere is a message to the assistant that covers every kind of work (spec 045):
// what it is about is chosen from what the person did (choose), and what the page says is a
// hint, checked as anything else the browser sends.
func messageAnywhere(r *web.Request, in *access.Context, c *conversation, raw []byte, fields *php.Object) *web.Response {
	invalid := rules.Validate(fields, append([][2]string{
		{"request_id", "required|uuid"}, {"text", "required|string|max:8000"},
		{"source_ids", "sometimes|array|max:5"}, {"source_ids.*", "uuid|distinct"},
		{"answers", "sometimes|array|max:3"}, {"answers.*.id", "required|string|max:80"}, {"answers.*.answer", "required|string|max:1000"},
		{"work", "nullable|array"}, {"work.kind", "required_with:work|in:general,profile,onboarding,automation"}, {"work.uuid", "nullable|uuid"},
		{"subject_id", "nullable|uuid"},
		{"evidence", "nullable|array"}, {"evidence.kind", "required_with:evidence|in:execution,capture"},
		{"evidence.id", "required_if:evidence.kind,execution|integer|min:1|max:9223372036854775807"},
		{"evidence.capture_uuid", "required_if:evidence.kind,capture|uuid"}, {"evidence.message_id", "required_if:evidence.kind,capture|uuid"},
		{"page_context.page", "required|string|max:80"},
		{"target", "prohibited"}, {"execution_id", "prohibited"},
	}, pageContextRules...))
	if !filtersNamed(lookup(fields.Values["page_context"], "filters")) {
		invalid.Add("page_context.filters", "The name of a filter must not be greater than 60 characters.")
	}
	if invalid.Any() {
		return invalid.Response()
	}
	text := func(value php.Value) string {
		given, _ := value.(string)

		return given
	}
	sources, refused, err := chosenSources(r, c, fields)
	if err != nil {
		return failed(r, err)
	}
	if refused != nil {
		return refused
	}
	by := chosen{subject: text(fields.Values["subject_id"])}
	if work := fields.Values["work"]; work != nil {
		by.kind = text(lookup(work, "kind"))
		if uuid := text(lookup(work, "uuid")); uuid != "" && by.kind != "general" {
			by.uuid = &uuid
		}
	}
	if fields.Values["draft"] != nil {
		if refused, err := mayAutomate(r, in); err != nil {
			return failed(r, err)
		} else if refused != nil {
			return refused
		}
		if by.draft, refused, err = draftIn(r, in.OrganizationID, raw, fields, "draft"); err != nil {
			return failed(r, err)
		}
		if refused != nil {
			return refused
		}
	}
	plan := queuing{request: text(fields.Values["request_id"]), prompt: text(fields.Values["text"]), sources: sources, answers: values(fields.Values["answers"]), instead: true}
	switch evidence := fields.Values["evidence"]; text(lookup(evidence, "kind")) {
	case "execution":
		plan.evaluation = rules.String(lookup(evidence, "id"))
	case "capture":
		by.capture = true
		if plan.evidence, refused = capturedSample(r, text(lookup(evidence, "capture_uuid")), text(lookup(evidence, "message_id"))); refused != nil {
			return refused
		}
	}
	// A page nobody knows, or whose guide the person may not read, is no page.
	page, title := text(lookup(fields.Values["page_context"], "page")), ""
	if title, refused, err = help.PageTitle(r, page); err != nil {
		return failed(r, err)
	} else if refused != nil {
		page, title = firstPage, firstPageTitle
	}
	plan.helpContext = object("key", page, "title", title)
	plan.pageContext = object("page", plan.helpContext)
	if err := addPage(r, in, plan.pageContext, fields.Values["page_context"], c.SharePage); err != nil {
		return failed(r, err)
	}
	if item := lookup(fields.Values["page_context"], "item"); item != nil && c.SharePage {
		by.itemKind = map[string]string{"profile": "profile", "adapter": "onboarding", "automation": "automation"}[text(lookup(item, "kind"))]
		if by.itemKind != "" {
			by.item = text(lookup(item, "uuid"))
		}
	}
	plan.choose = func(ctx context.Context, locked *conversation) (*conversation, *web.Response, error) {
		about, refused, err := choose(ctx, in, locked, by)
		if err != nil || refused != nil {
			return nil, refused, err
		}
		if about.Scope != "automation" {
			if plan.evaluation != "" {
				return nil, api.Message(http.StatusUnprocessableEntity, "Execution evidence requires an automation conversation."), nil
			}

			return about, nil, nil
		}
		if len(sources) > 0 {
			return nil, api.Message(http.StatusUnprocessableEntity, draftOnly), nil
		}
		if plan.target = by.draft; by.draft == nil {
			refused, err = about.savedDraft(ctx)
		}

		return about, refused, err
	}

	return queued(r, c, plan)
}

// chosenSources are the files a message is sent with, each of the conversation.
func chosenSources(ctx context.Context, c *conversation, fields *php.Object) (php.List, *web.Response, error) {
	sources := values(fields.Values["source_ids"])
	if len(sources) == 0 {
		return sources, nil, nil
	}
	ids := make([]string, len(sources))
	for i, id := range sources {
		ids[i] = strings.ToLower(id.(string))
	}
	found, err := db.Select[struct {
		Count int64
		Size  int64
	}](ctx, `select count(*) as count, coalesce(sum(size), 0)::bigint as size from public.assistant_sources where conversation_id = ?::uuid and id::text = any(?)`, c.ID, ids)
	switch {
	case err != nil:
		return nil, nil, err
	case found[0].Count != int64(len(sources)):
		return nil, api.Message(http.StatusUnprocessableEntity, "A selected source is unavailable."), nil
	case found[0].Size > maxMessageBytes:
		return nil, api.Message(http.StatusUnprocessableEntity, "Choose attachments totaling at most 25 MiB."), nil
	}

	return sources, nil, nil
}

// changesInstead refuses the calls that wait for a person who wrote a message instead, or
// is nil when none do.
func changesInstead(ctx context.Context, c *conversation, text string) (*php.Object, error) {
	approvals, err := pending(ctx, c)
	if err != nil || len(approvals) == 0 {
		return nil, err
	}
	decisions := php.NewObject()
	for _, approval := range approvals {
		decisions.Set(approval.Values["id"].(string), object("action", "reject", "reason", "The user requests changes instead of approving: "+text))
	}

	return decisions, nil
}

// maxCaptureCharacters is how long a captured sample may be for the assistant.
const maxCaptureCharacters = 24000

// capturedSample is a captured sample the person asks about, as the runtime holds it now:
// read with their permissions, without its raw bytes.
func capturedSample(r *web.Request, capture, message string) (*php.Object, *web.Response) {
	session, refused := devices.CaptureShown(r, capture)
	if refused != nil {
		return nil, refused
	}
	for _, sample := range captureSamples(session) {
		if id, _ := lookup(sample, "id").(string); !strings.EqualFold(id, message) {
			continue
		}
		kept := php.NewObject()
		if fields, isArray := php.ObjectOf(sample); isArray {
			for _, key := range fields.Keys {
				if key != "wire_base64" {
					kept.Set(key, fields.Values[key])
				}
			}
		}
		if len(php.EncodeStored(kept, true)) > maxCaptureCharacters {
			return nil, api.Message(http.StatusUnprocessableEntity, "This sample is too large for the assistant. Inspect it in the telemetry viewer.")
		}
		in := access.In(r.Context())
		if err := audit.Record(r.Context(), audit.Entry{Action: "telemetry.capture.diagnosed", Organization: &in.OrganizationID, Actor: &in.User.ID,
			SubjectUUID: capture, Details: map[string]any{"sample_ids": php.List{message}}}); err != nil {
			return nil, failed(r, err)
		}

		return object("kind", "capture", "capture_uuid", capture, "message_id", message, "sample", kept), nil
	}

	return nil, api.Message(http.StatusUnprocessableEntity, "The selected sample has left the capture buffer. Select a current sample.")
}

// draftOf is the editor's draft sent with an automation message, kept as it was sent:
// the editor compares a proposal's stored draft with its own byte for byte, so the body
// is read without TrimStrings and ConvertEmptyStringsToNull.
func draftOf(r *web.Request, organization int64, raw []byte, fields *php.Object) (*php.Object, *web.Response, error) {
	return draftIn(r, organization, raw, fields, "target")
}

// draftIn is draftOf of a named field.
func draftIn(r *web.Request, organization int64, raw []byte, fields *php.Object, field string) (*php.Object, *web.Response, error) {
	sent := fields.Values[field]
	if r.IsJSON() {
		sent = nil
		if decoded, isJSON := php.Decode(raw); isJSON {
			if body, isArray := php.ObjectOf(decoded); isArray {
				sent = body.Values[field]
			}
		}
	}
	wrapped := php.NewObject()
	wrapped.Set(field, sent)
	if invalid := rules.Validate(wrapped, [][2]string{
		{field, "required|array:name,workflow,draft_revision"}, {field + ".name", "required|string|max:255"},
		{field + ".draft_revision", "nullable|integer|min:1"},
		{field + ".workflow", "required|array:schema_version,uuid,version_uuid,organization_uuid,bindings,nodes,edges"},
		{field + ".workflow.schema_version", "required|in:automation-workflow.v2"},
		{field + ".workflow.nodes", "present|array|max:100"}, {field + ".workflow.edges", "present|array|max:200"},
		{field + ".workflow.bindings", "present|array|max:32"}, {field + ".workflow.bindings.*.device_uuid", "required|uuid"},
	}); invalid.Any() {
		return nil, invalid.Response(), nil
	}
	target, _ := php.ObjectOf(sent)
	workflow, _ := php.ObjectOf(target.Values["workflow"])
	if len(php.EncodeStored(workflow, false)) > maxWorkflowBytes {
		return nil, api.Message(http.StatusUnprocessableEntity, "This draft is too large to save as a workflow."), nil
	}
	if len(php.EncodeStored(draftPrompt(target), false)) > maxDraftCharacters {
		return nil, api.Message(http.StatusUnprocessableEntity, draftTooLarge), nil
	}
	bindings, _ := php.ObjectOf(workflow.Values["bindings"])
	for _, key := range bindings.Keys {
		binding, _ := php.ObjectOf(bindings.Values[key])
		role, isText := binding.Values["role"].(string)
		if !isText {
			role = "a binding"
		}
		found, err := db.Select[int64](r, `select count(*) from public.devices where organization_id = ? and uuid::text = lower(?)`, organization, binding.Values["device_uuid"])
		if err != nil {
			return nil, nil, err
		}
		if found[0] == 0 {
			return nil, api.Message(http.StatusUnprocessableEntity, "The device for "+role+" is no longer available. Rebind or remove it in the editor, then ask again."), nil
		}
	}

	return target, nil, nil
}

// draftPrompt is WorkflowDraftContext::prompt: the draft as the model sees it, each
// geofence's geometry a reference to its node with a short summary.
func draftPrompt(target *php.Object) *php.Object {
	var copied php.Value = clonedArray(target)
	for _, node := range arrayCast(lookup(copied, "workflow", "nodes")) {
		geometry, hasGeometry := lookup(node.Value, "config", "geometry").(*php.Object)
		id, named := lookup(node.Value, "id").(string)
		if !isArray(node.Value) || !hasGeometry || !named {
			continue
		}
		reference := object("draft_geometry", id)
		summary := geometrySummary(geometry)
		for _, key := range summary.Keys {
			reference.Set(key, summary.Values[key])
		}
		copied = setIn(copied, reference, "workflow", "nodes", node.Key, "config", "geometry")
	}
	out, _ := copied.(*php.Object)

	return out
}

// geometrySummary is where a boundary is without its coordinates: how many points, and
// [west, south, east, north] to six places.
func geometrySummary(geometry *php.Object) *php.Object {
	rings, _ := php.ObjectOf(geometry.Values["coordinates"])
	var ring *php.Object
	if rings != nil {
		ring, _ = php.ObjectOf(rings.Values["0"])
	}
	var longitudes, latitudes []float64
	if ring != nil {
		for _, key := range ring.Keys {
			point, isArray := php.ObjectOf(ring.Values[key])
			if !isArray {
				continue
			}
			longitude, isLongitude := rules.Numeric(point.Values["0"])
			latitude, isLatitude := rules.Numeric(point.Values["1"])
			if _, present := point.Get("0"); !present || !isLongitude || !isLatitude {
				continue
			}
			longitudes = append(longitudes, longitude)
			latitudes = append(latitudes, latitude)
		}
	}
	if len(longitudes) == 0 {
		return php.NewObject()
	}
	bounds := php.List{php.Float(round6(minOf(longitudes))), php.Float(round6(minOf(latitudes))),
		php.Float(round6(maxOf(longitudes))), php.Float(round6(maxOf(latitudes)))}

	return object("points", php.Int(int64(len(longitudes))), "bounds", bounds)
}

// round6 is PHP's round($value, 6).
func round6(value float64) float64 { return math.Round(value*1e6) / 1e6 }

func minOf(values []float64) float64 {
	low := values[0]
	for _, value := range values[1:] {
		low = min(low, value)
	}

	return low
}

func maxOf(values []float64) float64 {
	high := values[0]
	for _, value := range values[1:] {
		high = max(high, value)
	}

	return high
}

// pending is AssistantRecovery::pending: the tool calls the provider's conversation
// waits for a person to approve, kept on the conversation.
func pending(ctx context.Context, c *conversation) ([]*php.Object, error) {
	if c.SDKConversationID == nil {
		return nil, nil
	}
	steps, err := db.Select[string](ctx, `select steps::text from public.agent_conversation_messages where conversation_id = ? and status = 'paused' order by id`, *c.SDKConversationID)
	if err != nil {
		return nil, err
	}
	var found []*php.Object
	for _, text := range steps {
		decoded, _ := php.Decode([]byte(text))
		list, _ := php.ObjectOf(decoded)
		if list == nil {
			continue
		}
		for _, key := range list.Keys {
			step, _ := php.ObjectOf(list.Values[key])
			if step == nil {
				continue
			}
			calls, _ := php.ObjectOf(step.Values["tool_calls"])
			if calls == nil {
				continue
			}
			for _, callKey := range calls.Keys {
				call, _ := php.ObjectOf(calls.Values[callKey])
				if call == nil {
					continue
				}
				_, asks := call.Get("approval_reason")
				_, answered := call.Get("result")
				if asks && !answered {
					found = append(found, object("id", call.Values["id"], "tool", call.Values["name"], "arguments", call.Values["arguments"]))
				}
			}
		}
	}
	list := php.List{}
	for _, one := range found {
		list = append(list, one)
	}
	stored := string(php.EncodeStored(list, false))
	if _, err := db.Exec(ctx, `update public.assistant_conversations set sdk_pending_approvals = ?::json,
		updated_at = case when sdk_pending_approvals::text is distinct from ? then ? else updated_at end where id = ?::uuid`,
		stored, stored, date.Now(ctx).UTC().Truncate(time.Second), c.ID); err != nil {
		return nil, err
	}

	return found, nil
}

// queuing is what queueRun is given.
type queuing struct {
	request, prompt string
	sources         php.List
	decisions       *php.Object
	answers         php.List
	target          *php.Object
	helpContext     *php.Object
	// evaluation is the automation's execution the message cites, or "".
	evaluation string
	// evidence is a captured sample the message asks about.
	evidence *php.Object
	// pageContext is where the person was, for the assistant that covers every kind of
	// work, and choose the subject it is about. Without one it is the subject given.
	pageContext *php.Object
	choose      func(ctx context.Context, locked *conversation) (*conversation, *web.Response, error)
	// instead is whether the message answers a call that waits for the person.
	instead bool
	// continues is whether the reply goes on after a decision, as the one before it did.
	continues bool
}

// queued is AssistantController::queueRun: under the conversation's lock, the reply for
// the request if there is one, else a new one holding part of the day's allowance.
func queued(r *web.Request, c *conversation, plan queuing) *web.Response {
	data, refused := queueRun(r, c, plan)
	if refused != nil {
		return refused
	}

	return respondData(data, http.StatusAccepted)
}

// queueRun is queued's reply as runData shows it, or the answer refusing it: an
// HttpException in PHP, which a decision turns into a notice.
func queueRun(r *web.Request, c *conversation, plan queuing) (*php.Object, *web.Response) {
	var made *run
	var fresh bool
	var refused *web.Response
	err := db.Transaction(r, func(ctx context.Context) error {
		locked, err := c.locked(ctx)
		if err != nil {
			return err
		}
		existing, err := db.Select[run](ctx, `select `+runColumns+` where conversation_id = ?::uuid and request_id = ?::uuid`, c.ID, plan.request)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			made = &existing[0]
			return nil
		}
		resolved, err := Resolve(ctx)
		if err != nil {
			return err
		}
		if !resolved.Configured() {
			refused = api.Message(http.StatusServiceUnavailable, "The assistant is not configured on this server. You can continue editing manually.")
			return errRolledBack
		}
		if plan.choose != nil {
			about, answer, err := plan.choose(ctx, locked)
			if err != nil {
				return err
			}
			if answer != nil {
				refused = answer
				return errRolledBack
			}
			locked = about
		}
		// Explaining a captured sample needs no guides, so it does not go with them.
		if locked.Scope == "help" && plan.evidence == nil && !platformsettings.Effective(ctx).AssistantHelp {
			refused = api.Message(http.StatusServiceUnavailable, helpIsOff)
			return errRolledBack
		}
		if err := recoverAll(ctx); err != nil {
			return err
		}
		busy, err := db.Select[int64](ctx, `select count(*) from public.assistant_runs where conversation_id = ?::uuid and reserved_usd > 0`, c.ID)
		if err != nil {
			return err
		}
		if busy[0] > 0 {
			refused = api.Message(http.StatusConflict, "This conversation already has an active response or is stopping.")
			return errRolledBack
		}
		if plan.instead {
			if plan.decisions, err = changesInstead(ctx, locked, plan.prompt); err != nil {
				return err
			}
		}
		if plan.continues {
			before, err := db.Select[*string](ctx, `select page_context::text from public.assistant_runs where conversation_id = ?::uuid order by created_at desc, id desc limit 1`, c.ID)
			if err != nil {
				return err
			}
			if len(before) > 0 && before[0] != nil {
				was := decoded(before[0])
				plan.pageContext, _ = php.ObjectOf(was)
				plan.helpContext, _ = php.ObjectOf(lookup(was, "page"))
			}
		}
		reserved, answer, err := reserve(ctx, resolved)
		if err != nil {
			return err
		}
		if answer != nil {
			refused = answer
			return errRolledBack
		}
		state, isArray := php.ObjectOf(decoded(locked.OnboardingState))
		if !isArray {
			state = php.NewObject()
		}
		workflowID := locked.AutomationWorkflowID
		if plan.target != nil {
			workflow, _ := php.ObjectOf(plan.target.Values["workflow"])
			if uuid, named := workflow.Values["uuid"].(string); named && uuid != "" {
				found, err := db.Select[int64](ctx, `select id from public.automation_workflows where organization_id = ? and uuid::text = lower(?) limit 1`, locked.OrganizationID, uuid)
				if err != nil {
					return err
				}
				if len(found) == 0 {
					refused = api.Message(http.StatusNotFound, "No query results for model [App\\Domain\\Automation\\Models\\Workflow].")
					return errRolledBack
				}
				taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.assistant_subjects where conversation_id = ?::uuid and id <> ?::uuid
					and kind = 'automation' and automation_workflow_id = ?)`, c.ID, locked.SubjectID, found[0])
				if err != nil {
					return err
				}
				if workflowID != nil && *workflowID != found[0] || workflowID == nil && locked.HadTarget || taken {
					refused = api.Message(http.StatusConflict, "Start a new conversation for a different workflow.")
					return errRolledBack
				}
				workflowID = &found[0]
			}
			state.Set("target", plan.target)
			if _, err := db.Exec(ctx, `update public.assistant_proposals set status = 'superseded', updated_at = ? where conversation_id = ?::uuid and `+ofSubject+` and status = 'pending'`,
				date.Now(ctx).UTC().Truncate(time.Second), c.ID, locked.SubjectID); err != nil {
				return err
			}
		}
		if len(plan.answers) > 0 {
			merged := php.List{}
			if before, isArray := php.ObjectOf(state.Values["answers"]); isArray {
				for _, key := range before.Keys {
					merged = append(merged, before.Values[key])
				}
			}
			state.Set("answers", append(merged, plan.answers...))
		}
		state.Set("questions", php.List{})
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.assistant_subjects set state = ?::json, automation_workflow_id = ?, had_target = had_target or ?, updated_at = ?
			where id = ?::uuid`, php.EncodeStored(state, false), workflowID, workflowID != nil, now, locked.SubjectID); err != nil {
			return err
		}
		if err := locked.used(ctx); err != nil {
			return err
		}
		if err := locked.mirror(ctx, false); err != nil {
			return err
		}
		var evidence any
		if plan.evaluation != "" {
			captured, answer, err := captureEvidence(ctx, locked, workflowID, plan.evaluation)
			if err != nil {
				return err
			}
			if answer != nil {
				refused = answer
				return errRolledBack
			}
			evidence = php.EncodeStored(captured, false)
		}
		runID, err := uuid.NewV7()
		if err != nil {
			return err
		}
		sources := plan.sources
		if sources == nil {
			sources = php.List{}
		}
		var decisions, helpContext, pageContext, sample any
		if plan.decisions != nil {
			decisions = php.EncodeStored(plan.decisions, false)
		}
		if plan.helpContext != nil {
			helpContext = php.EncodeStored(plan.helpContext, false)
		}
		if plan.pageContext != nil {
			pageContext = php.EncodeStored(plan.pageContext, false)
		}
		if plan.evidence != nil {
			sample = php.EncodeStored(plan.evidence, false)
		}
		created, err := db.Select[run](ctx, `insert into public.assistant_runs (id, conversation_id, request_id, prompt, source_ids, decisions, help_context, execution_context,
			page_context, evidence, reserved_usd, subject_id, created_at, updated_at)
			values (?::uuid, ?::uuid, ?::uuid, ?, ?::json, ?::json, ?::json, ?::json, ?::jsonb, ?::jsonb, ?, ?::uuid, ?, ?)
			returning `+strings.TrimSuffix(runColumns, ` from public.assistant_runs`),
			runID.String(), c.ID, plan.request, plan.prompt, php.EncodeStored(sources, false), decisions, helpContext, evidence, pageContext, sample, reserved, locked.SubjectID, now, now)
		if err != nil {
			return err
		}
		made, fresh = &created[0], true

		if plan.pageContext != nil {
			// A conversation goes by what was asked first, until a person names it.
			if _, err := db.Exec(ctx, `update public.assistant_conversations set title = ? where id = ?::uuid and title = ? and not titled_by_person
				and not exists (select 1 from public.assistant_runs where conversation_id = ?::uuid and id <> ?::uuid)`,
				titleFrom(plan.prompt), c.ID, untitled, c.ID, made.ID); err != nil {
				return err
			}
			if err := subjectEvent(ctx, locked, made.ID); err != nil {
				return err
			}
		}

		return emit(ctx, c.ID, &made.ID, "status", object("status", "queued"))
	})
	if errors.Is(err, errRolledBack) {
		return nil, refused
	}
	if err != nil {
		return nil, failed(r, err)
	}
	if refused != nil {
		return nil, refused
	}
	if fresh {
		if _, err := queue.Dispatch(r, RunAssistant{Run: made.ID}); err != nil {
			return nil, failed(r, err)
		}
	}
	data, err := runData(r, c, made)
	if err != nil {
		return nil, failed(r, err)
	}
	if fresh {
		// The reply PHP just created holds only what it was given: the columns'
		// defaults are not read back.
		data.Set("status", nil)
		data.Set("cost_usd", nil)
	}

	return data, nil
}

// captureEvidence is ExecutionEvidence::capture: the execution a message cites as the
// automation's timeline shows it now, each step and action named for the answer to cite,
// kept with the reply. The person may still see automations: the conversation let them
// in. Evidence too long is refused rather than cut, as a decisive step could be lost.
func captureEvidence(ctx context.Context, c *conversation, workflow *int64, evaluation string) (*php.Object, *web.Response, error) {
	if c.Scope != "automation" || workflow == nil {
		return nil, api.Message(http.StatusUnprocessableEntity, "Select an execution from a saved workflow."), nil
	}
	named, err := db.SelectOne[struct {
		UUID         string
		Name         string
		Organization string
	}](ctx, `select w.uuid::text as uuid, w.name, o.uuid::text as organization from public.automation_workflows w
		join public.organizations o on o.id = w.organization_id where w.id = ? and w.organization_id = ?`, *workflow, c.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	entry, refused, err := devices.Evaluation(ctx, c.OrganizationID, named.Organization, *workflow, named.UUID, evaluation)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	entry.Set("citation", "[evaluation]")
	for list, label := range map[string]string{"trace": "step", "actions": "action"} {
		cited := php.List{}
		for i, item := range arrayCast(entry.Values[list]) {
			one, isArray := php.ObjectOf(item.Value)
			if !isArray {
				return nil, nil, errors.New("the execution's " + list + " are not a list of arrays")
			}
			one.Set("citation", "["+label+":"+strconv.Itoa(i+1)+"]")
			cited = append(cited, php.Array(one))
		}
		entry.Set(list, cited)
	}
	captured := object("workflow_uuid", named.UUID, "workflow_name", named.Name,
		"captured_at", date.Now(ctx).UTC().Format("2006-01-02T15:04:05-07:00"), "evaluation", php.Array(entry))
	if len(php.EncodeStored(captured, false)) > maxContextCharacters {
		return nil, api.Message(http.StatusUnprocessableEntity, "This execution contains too much evidence for the assistant. Inspect its node decisions in the timeline."), nil
	}

	return captured, nil, nil
}

// titleFrom is a name for the conversation that starts with prompt: its first line, cut
// after a whole word.
func titleFrom(prompt string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	words := strings.Fields(line)
	if len(words) == 0 {
		return untitled
	}
	const longest = 70
	title := ""
	for _, word := range words {
		if title != "" && utf8.RuneCountInString(title+" "+word) > longest {
			return title + "…"
		}
		title = strings.TrimSpace(title + " " + word)
	}
	if letters := []rune(title); len(letters) > longest {
		return string(letters[:longest]) + "…"
	}

	return title
}

// errRolledBack undoes what a transaction did before it refused.
var errRolledBack = errors.New("refused")

// reserve is AssistantBudget::reserve: one reply's allowance is held against the day's.
func reserve(ctx context.Context, resolved *Resolved) (float64, *web.Response, error) {
	day := date.Now(ctx).UTC().Format(time.DateOnly)
	if _, err := db.Exec(ctx, `insert into public.assistant_budgets (day) values (?::date) on conflict do nothing`, day); err != nil {
		return 0, nil, err
	}
	budget, err := db.Select[struct {
		Spent    float64
		Reserved float64
	}](ctx, `select spent_usd::float8 as spent, reserved_usd::float8 as reserved from public.assistant_budgets where day = ?::date for update`, day)
	if err != nil {
		return 0, nil, err
	}
	amount := resolved.RunBudget()
	if amount <= 0 || budget[0].Spent+budget[0].Reserved+amount > resolved.DailyBudget() {
		return 0, api.Message(http.StatusTooManyRequests, "The assistant has reached its configured daily testing allowance. Try again later or adjust the server allowance."), nil
	}
	if _, err := db.Exec(ctx, `update public.assistant_budgets set reserved_usd = reserved_usd + ? where day = ?::date`, amount, day); err != nil {
		return 0, nil, err
	}

	return amount, nil, nil
}
