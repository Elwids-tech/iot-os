package assistant

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/agents"
	"app/domain/devices"
	"app/domain/profiles"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// The assistant's tools for a person's own agent, over MCP (ADR-078). toolsFor is the one
// list: what it gives the assistant is offered to agents as well, but for what is named
// below with its reason. The same code runs, with the same checks.
//
// A tool that works on something needs a place to keep what it tested and proposed, and the
// person needs a place to decide. Both are a conversation of the assistant's, one for each
// agent connection and organization. A call is a reply there that no model writes. What
// it proposes waits for the person in the portal, where they approve or dismiss it as they do
// the assistant's own.

// sameElsewhere are the assistant's tools that agents have under another name.
var sameElsewhere = map[string]string{
	compareTool:        "compare_measurements",
	draftDashboardTool: "save_dashboard",
	draftReportTool:    "save_report",
}

// notOutside are the tools and actions agents do not get, and why.
var notOutside = map[string]string{
	applyToolName:    "The person approves a section on its card in the portal. No call of an agent saves one.",
	decideDraftTool:  "Agents save dashboards directly (ADR-064), so there is no draft to decide.",
	decideReportTool: "Agents save a report's draft directly (ADR-070), so there is no other draft to decide.",
	switchToolName:   "An agent names what a call works on in the call itself.",
	showPanelTool:    "It draws a chart under a reply in the portal. An agent has the figures and shows them itself.",
	unmetToolName:    "It offers a feature request under a reply in the portal.",
	tourToolName:     "It starts a tour of the portal's own pages under a reply.",

	profileToolName + ".ask_questions":    "The answers go to the portal's assistant. An agent asks the person itself.",
	profileToolName + ".source":           "It reads a file attached in the portal. An agent reads the person's files itself.",
	onboardingToolName + ".ask_questions": "The answers go to the portal's assistant. An agent asks the person itself.",
	onboardingToolName + ".read_source":   "It reads a file attached in the portal. An agent reads the person's files itself.",
}

// outsideNames are what agents know a tool as, where the assistant's own name says little
// to them, with the permission it needs.
var outsideNames = map[string]struct{ name, title, permission, uuid string }{
	profileToolName: {"work_on_device_profile", "Work On Device Profile", "DeviceProfile.view",
		"The device profile to work on. Leave out for a new one."},
	onboardingToolName: {"work_on_data_source", "Work On Data Source", "Device.manage",
		"The data source (adapter) to work on. Leave out for a new one."},
	workflowToolName: {"work_on_automation", "Work On Automation", "Workflow.manage",
		"The automation to work on. Leave out for a new one."},
	guidesToolName:        {"search_guides", "Search Guides", "", ""},
	findItemsTool:         {findItemsTool, "Find Items", "", ""},
	readThresholdsTool:    {readThresholdsTool, "Read Thresholds", "Device.view", ""},
	proposeThresholdsTool: {proposeThresholdsTool, "Propose Thresholds", "Threshold.manage", ""},
}

// outsideWords put a description written for the assistant in an agent's terms.
var outsideWords = strings.NewReplacer(
	"below your answer the person sees", "at portal_url the person sees",
	"below your answer", "at portal_url",
	"an alerts panel or switch_work", "an alerts panel or work_on_automation",
	` Items the person tagged come with their uuid in "mentions" already.`, "",
	", each with the citation_id to cite", "",
	" Use ApplyProfileSection afterward to request human approval.", " The person approves it at portal_url.",
	"source for an attached file (with source_id)", "source for a file you read (say which in note)",
	"when connection_uuid is left out and the conversation has no OPC UA data source", "when connection_uuid is left out and no OPC UA data source is being worked on",
	"need the conversation to be bound to an adapter (after a reuse or create proposal is applied)", "need uuid, the data source (after a reuse or create proposal is applied)",
)

// The two actions only agents have: they hold no prompt, so they ask for what the
// assistant is given with one.
const (
	rulesAction = "rules"
	briefAction = "brief"
	workText    = "Call rules {} once before you start: how to do this work well, with examples. brief {} tells what is being worked on now, with its uuid, its saved draft and what became of your latest proposals. Give the same uuid in every call about the same thing. Something new has no uuid until the person has applied it: brief or find_items gives it then. To propose something new while a proposal for something else new waits, say so with replaces. Nothing here saves, deploys, publishes or activates: a proposal waits for the person at portal_url.\n\n"
	rulesNote   = "These are the rules the portal's own assistant follows for this work. You do it from outside: ask the person yourself where they say ask_questions, read files yourself where they speak of attached sources, and where they say ApplyProfileSection or a card, give the person portal_url, where they approve or dismiss what you proposed. After they decided, call brief."
)

// replacesKey says what a proposal for something new does with one that waits. Without it
// a second new profile would take the place of the first, which the person was just asked
// to approve.
const (
	replacesKey  = "replaces"
	replacesNone = "none"
	replacesText = "Only without uuid, for preview_section and preview_workflow, while a proposal for something new still waits for the person: that proposal's id when this one corrects it, or none when this is another new thing, and both then wait."
)

// newOutside are the actions that propose something new and take the place of what waits.
var newOutside = map[string]bool{profileToolName + ".preview_section": true, workflowToolName + ".preview_workflow": true}

// everyTool is each tool of the assistant with the kind of work it belongs to: the first
// that has it, general before the others.
func everyTool(a *workspaceReply) (tools []tool, scopes []string) {
	for _, scope := range []string{"help", "profile", "onboarding", "automation"} {
		for _, each := range toolsFor(a, scope, true) {
			if !slices.ContainsFunc(tools, func(known tool) bool { return known.Name == each.Name }) {
				tools, scopes = append(tools, each), append(scopes, scope)
			}
		}
	}

	return tools, scopes
}

// shared are the tools offered, as the application started with them.
var shared []agents.SharedTool

func init() {
	shared = outsideTools()
	agents.Share(shared)
}

// outsideCatalogue is what contracts/agents/assistant-tools.json holds.
func outsideCatalogue() []*php.Object {
	catalogue := make([]*php.Object, len(shared))
	for i := range shared {
		catalogue[i] = shared[i].Described()
	}

	return catalogue
}

// outsideTools are the assistant's tools that agents do not have yet, as they get them. One
// nothing is said of is offered too: with its own name, to a connection that may draft.
func outsideTools() []agents.SharedTool {
	var offered []agents.SharedTool
	tools, scopes := everyTool(&workspaceReply{automationReply{run: &run{}, conversation: &conversation{}}})
	for i, each := range tools {
		if notOutside[each.Name] != "" || sameElsewhere[each.Name] != "" || agents.Serves(each.Name) {
			continue
		}
		offered = append(offered, outsideTool(each, scopes[i]))
	}

	return offered
}

func outsideTool(t tool, scope string) agents.SharedTool {
	known := outsideNames[t.Name]
	if known.name == "" {
		known.name, known.title = t.Name, t.Name
	}
	made := agents.SharedTool{Name: known.name, Title: known.title, Level: "draft", Permission: known.permission, Description: outsideWords.Replace(t.Description)}
	required := slices.Clone(t.Required)
	properties := php.NewObject()
	if scope != "help" {
		properties.Set("uuid", object("description", known.uuid, "format", "uuid", "type", "string"))
	}
	for _, key := range t.Properties.Keys {
		properties.Set(key, t.Properties.Values[key])
	}
	actions := actionsOf(t)
	if actions != nil {
		offered := php.List{rulesAction, briefAction}
		for _, action := range actions {
			if notOutside[t.Name+"."+action] == "" {
				offered = append(offered, action)
			}
		}
		made.Description = workText + outsideWords.Replace(withoutActions(t.Description, t.Name, actions))
		properties.Set("action", object("enum", offered, "type", "string"))
		properties.Delete("arguments_json")
		properties.Set("arguments", object("description", "The action's arguments. Leave out when there are none.", "type", "object"))
		if scope == "profile" || scope == "automation" {
			properties.Set(replacesKey, object("description", replacesText, "type", "string"))
		}
		required = php.List{"action"}
		made.OpenWorld = scope == "onboarding"
		made.Activity = func(arguments *php.Object) string {
			// An action is the agent's text, so only one there is is kept.
			if action, _ := arguments.Values["action"].(string); slices.Contains(offered, php.Value(action)) {
				return known.name + "." + action
			}

			return known.name
		}
	}
	made.Schema = object("properties", properties, "required", required, "type", "object")
	if len(required) == 0 {
		made.Schema.Delete("required")
	}
	if t.Read != nil {
		made.Level, made.ReadOnly = "read", true
		made.Run = func(ctx context.Context, connection int64, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
			return readOutside(ctx, connection, in, t.Name, arguments)
		}

		return made
	}
	made.Run = func(ctx context.Context, connection int64, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
		return workOutside(ctx, connection, in, t.Name, scope, arguments)
	}

	return made
}

// actionsOf are the actions of a tool that has several, in the order it lists them.
func actionsOf(t tool) []string {
	if _, has := t.Properties.Get("arguments_json"); !has {
		return nil
	}
	var actions []string
	for _, action := range values(lookup(t.Properties.Values["action"], "enum")) {
		actions = append(actions, rules.String(action))
	}

	return actions
}

// withoutActions is a tool's description without what it says of the actions agents do not
// get: from an action's name to the next one's.
func withoutActions(description, tool string, actions []string) string {
	starts, from := make([]int, len(actions)), 0
	for i, action := range actions {
		starts[i] = -1
		for _, after := range []string{" {", " (", ","} {
			if at := strings.Index(description[from:], " "+action+after); at >= 0 && (starts[i] < 0 || from+at < starts[i]) {
				starts[i] = from + at
			}
		}
		if starts[i] >= 0 {
			from = starts[i] + 1
		}
	}
	for i := len(actions) - 2; i >= 0; i-- {
		if notOutside[tool+"."+actions[i]] != "" && starts[i] >= 0 && starts[i+1] >= 0 {
			description = description[:starts[i]] + description[starts[i+1]:]
		}
	}

	return description
}

// outsideReply is a call of an agent as the assistant's tools see it.
func outsideReply(c *conversation, x *run) *workspaceReply {
	return &workspaceReply{automationReply{run: x, conversation: c}}
}

func (a *workspaceReply) toolOutside(name string) *tool {
	tools, _ := everyTool(a)

	return toolNamed(tools, name)
}

// readOutside runs a tool that only reads. It needs no conversation, and makes none.
func readOutside(ctx context.Context, connection int64, in *access.Context, name string, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	c := &conversation{ID: uuid.Nil.String(), OrganizationID: in.OrganizationID, UserID: in.User.ID, Scope: "help"}
	known, err := conversationOutside(ctx, connection, in)
	if err != nil {
		return nil, nil, err
	}
	if known != "" {
		c.ID = known
	}

	return outsideReply(c, &run{}).toolOutside(name).Read(access.With(ctx, in), in, arguments)
}

// conversationOutside is the id of the conversation that holds a connection's work in an
// organization, or "".
func conversationOutside(ctx context.Context, connection int64, in *access.Context) (string, error) {
	found, err := db.Select[string](ctx, `select id::text from public.assistant_conversations where agent_connection_id = ? and organization_id = ? and user_id = ?`,
		connection, in.OrganizationID, in.User.ID)
	if err != nil || len(found) == 0 {
		return "", err
	}

	return found[0], nil
}

// workOutside runs a tool that works on something: in the connection's conversation, on
// the subject the call names.
func workOutside(ctx context.Context, connection int64, in *access.Context, name, scope string, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	ctx = access.With(ctx, in)
	var named *string
	if given, has := arguments.Get("uuid"); has && scope != "help" {
		if invalid := rules.Validate(arguments, [][2]string{{"uuid", "nullable|uuid"}}); invalid.Any() {
			return nil, &devices.AgentRefusal{Invalid: invalid}, nil
		}
		if text, _ := given.(string); text != "" {
			named = &text
		}
	}
	replaces := ""
	if action, _ := arguments.Values["action"].(string); named == nil && newOutside[name+"."+action] {
		replaces, _ = arguments.Values[replacesKey].(string)
	}
	if replaces != "" && replaces != replacesNone && !api.IsUUID(replaces) {
		return nil, &devices.AgentRefusal{Status: http.StatusUnprocessableEntity, Message: "replaces is the id of a proposal that waits, or none."}, nil
	}
	ctx = context.WithValue(ctx, outsideCall{}, replaces)
	x, c, refused, err := startOutside(ctx, connection, in, scope, named, replaces)
	if err != nil {
		return nil, nil, err
	}
	if refused != nil {
		return nil, refusalOutside(refused), nil
	}
	// The call may be cut off: its row goes, or is closed, all the same.
	var result *devices.AgentResult
	var refusal *devices.AgentRefusal
	ran := func() (err error) {
		defer func() {
			kept, failure := endOutside(context.WithoutCancel(ctx), c, x)
			if err = errors.Join(err, failure); err == nil && kept && result != nil {
				result.Data.Set("portal_url", addressOutside(ctx, in, c))
			}
		}()
		result, refusal, err = runOutside(ctx, in, outsideReply(c, x), name, arguments)

		return err
	}()
	if ran != nil {
		return nil, nil, ran
	}
	if refusal == nil {
		result.Targets = targetsOutside(arguments)
	}

	return result, refusal, nil
}

func addressOutside(ctx context.Context, in *access.Context, c *conversation) string {
	return strings.TrimRight(settings.From(ctx).Portal, "/") + "/organizations/" + in.OrganizationUUID + "/assistant/" + c.ID
}

func targetsOutside(arguments *php.Object) []string {
	var targets []string
	for _, target := range targetsOf(arguments) {
		targets = append(targets, rules.String(target))
	}

	return targets
}

// startOutside opens the conversation of the connection, on what the call works on, and
// begins the call there.
func startOutside(ctx context.Context, connection int64, in *access.Context, scope string, named *string, replaces string) (x *run, about *conversation, refused *web.Response, err error) {
	err = db.Transaction(ctx, func(ctx context.Context) error {
		// Two first calls at once make one conversation.
		agent, err := db.SelectOne[string](ctx, `select client.name from public.agent_connections c join public.oauth_clients client on client.id = c.oauth_client_id
			where c.id = ? for update of c`, connection)
		if err != nil {
			return err
		}
		id, err := conversationOutside(ctx, connection, in)
		if err != nil {
			return err
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if id == "" {
			made, err := uuid.NewV7()
			if err != nil {
				return err
			}
			id = made.String()
			first := &conversation{ID: id, OrganizationID: in.OrganizationID, UserID: in.User.ID, Scope: "help"}
			// Named as if by the person: a profile saved from it does not rename it.
			if _, err := db.Exec(ctx, `insert into public.assistant_conversations (id, organization_id, user_id, title, titled_by_person, scope, agent_connection_id, created_at, updated_at)
				values (?::uuid, ?, ?, ?, true, 'help', ?, ?, ?)`, id, in.OrganizationID, in.User.ID, runes("Prepared by "+agent, 120), connection, now, now); err != nil {
				return err
			}
			if err := begin(ctx, first, true); err != nil {
				return err
			}
		}
		if err := lockConversation(ctx, id); err != nil {
			return err
		}
		c, err := conversationByID(ctx, id)
		if err != nil || c == nil {
			return cmpErr(err)
		}
		if replaces == "" {
			about, refused, err = workOn(ctx, in, c, scope, named)
		} else {
			about, refused, err = workOnNew(ctx, in, c, scope, replaces)
		}
		if err != nil {
			return err
		}
		if refused == nil {
			refused, err = about.savedDraft(ctx)
		}
		if err != nil {
			return err
		}
		if refused != nil {
			return errRolledBack
		}
		if err := about.used(ctx); err != nil {
			return err
		}
		if err := about.mirror(ctx, false); err != nil {
			return err
		}
		runID, err := uuid.NewV7()
		if err != nil {
			return err
		}
		x = &run{ID: runID.String(), ConversationID: c.ID, RequestID: runID.String(), Status: "running", SubjectID: &about.SubjectID, Agent: &agent}
		_, err = db.Exec(ctx, `insert into public.assistant_runs (id, conversation_id, request_id, status, prompt, agent, subject_id, started_at, created_at, updated_at)
			values (?::uuid, ?::uuid, ?::uuid, 'running', '', ?, ?::uuid, ?, ?, ?)`, x.ID, c.ID, x.RequestID, agent, about.SubjectID, now, now, now)

		return err
	})
	if errors.Is(err, errRolledBack) {
		return nil, nil, refused, nil
	}

	return x, about, nil, err
}

// workOnNew is the subject of something new: the one whose waiting proposal is replaced, or
// one on which nothing waits.
func workOnNew(ctx context.Context, in *access.Context, c *conversation, scope, replaces string) (*conversation, *web.Response, error) {
	if _, _, refused, err := opening(ctx, in, scope, nil); refused != nil || err != nil {
		return nil, refused, err
	}
	views, err := throughEach(ctx, c.ID)
	if err != nil {
		return nil, nil, err
	}
	for i := range views {
		view := &views[i]
		if view.Scope != scope || view.aimedAt() != nil || view.removed() {
			continue
		}
		waits, err := waitingOn(ctx, view)
		if err != nil {
			return nil, nil, err
		}
		fits := len(waits) == 0 && lookup(decoded(view.OnboardingState), "target") == nil
		if replaces != replacesNone {
			fits = slices.ContainsFunc(waits, func(one waitingProposal) bool { return one.ID == strings.ToLower(replaces) })
		}
		if fits {
			refused, err := allowed(ctx, in, view)

			return view, refused, err
		}
	}
	if replaces != replacesNone {
		return nil, api.Message(http.StatusConflict, "No proposal for something new waits with that id. brief {} lists the latest ones."), nil
	}
	made := &conversation{ID: c.ID, OrganizationID: c.OrganizationID, UserID: c.UserID, Scope: scope}
	if err := begin(ctx, made, false); err != nil {
		return nil, nil, err
	}
	fresh, err := made.again(ctx)
	if err != nil || fresh == nil {
		return nil, nil, cmpErr(err)
	}

	return fresh, nil, nil
}

type waitingProposal struct{ ID, Summary string }

func waitingOn(ctx context.Context, c *conversation) ([]waitingProposal, error) {
	return db.Select[waitingProposal](ctx, `select id::text as id, summary from public.assistant_proposals where conversation_id = ?::uuid and subject_id = ?::uuid
		and status = 'pending' and section <> ? order by created_at, id`, c.ID, c.SubjectID, thresholdsSection)
}

// outsideCall is the key a context has the call's `replaces` under, when an agent works.
type outsideCall struct{}

// mustSayWhich is why an agent's proposal for something new may not take the place of one
// that waits: it did not say that it does. "" is go on. The caller holds the
// conversation's lock, so of two calls at once the second is told of the first.
func mustSayWhich(ctx context.Context, c *conversation) (string, error) {
	replaces, outside := ctx.Value(outsideCall{}).(string)
	if !outside || c.aimedAt() != nil || replaces != "" && replaces != replacesNone {
		return "", nil
	}
	waits, err := waitingOn(ctx, c)
	if err != nil || len(waits) == 0 {
		return "", err
	}

	return "Nothing was proposed. A proposal for something new still waits for the person: \"" + waits[0].Summary + "\", id " + waits[0].ID +
		". Call again with replaces: that id when yours corrects it, or replaces: \"none\" when yours is another new thing.", nil
}

// endOutside ends a call: it stays in the conversation when it left the person something to
// look at, and answers whether it did.
func endOutside(ctx context.Context, c *conversation, x *run) (bool, error) {
	kept, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.assistant_proposals where run_id = ?::uuid)
		or exists (select 1 from public.assistant_events where run_id = ?::uuid and type in ('proposal', 'adapter_proposal', 'firmware_offer', 'onboarding_path', 'next_step'))`, x.ID, x.ID)
	if err != nil {
		return false, err
	}
	if !kept {
		_, err := db.Exec(ctx, `delete from public.assistant_runs where id = ?::uuid`, x.ID)

		return false, err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.assistant_runs set status = 'completed', finished_at = ?, updated_at = ? where id = ?::uuid and status = 'running'`, now, now, x.ID); err != nil {
		return false, err
	}
	if err := touch(ctx, c.ID); err != nil {
		return false, err
	}

	return true, emit(ctx, c.ID, &x.ID, "status", object("status", "completed"))
}

// dropStoppedCalls removes the calls a stopped process left, which would keep the person
// from deciding on what waits in the conversation.
func dropStoppedCalls(ctx context.Context) error {
	_, err := db.Exec(ctx, `delete from public.assistant_runs where agent is not null and status = 'running' and created_at < ?`, date.Now(ctx).UTC().Add(-5*time.Minute))

	return err
}

// preparedOutside is whether an agent outside prepared a proposal. The portal's assistant
// does not go on from the decision then: the work is the agent's. A proposal the person had
// made again names no call, and is the agent's where the assistant never replied.
func preparedOutside(ctx context.Context, conversation string, by *string) (bool, error) {
	if by != nil {
		return db.SelectOne[bool](ctx, `select exists (select 1 from public.assistant_runs where id = ?::uuid and agent is not null)`, *by)
	}

	return db.SelectOne[bool](ctx, `select count(*) > 0 and count(*) = count(agent) from public.assistant_runs where conversation_id = ?::uuid`, conversation)
}

// runOutside runs the tool and reads what it answers the assistant with.
func runOutside(ctx context.Context, in *access.Context, a *workspaceReply, name string, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	t := *a.toolOutside(name)
	given := clone(arguments)
	given.Delete("uuid")
	actions := actionsOf(t)
	if actions != nil {
		action, _ := arguments.Values["action"].(string)
		switch reason := notOutside[name+"."+action]; {
		case action == rulesAction:
			said, err := rulesOutside(ctx, a.conversation)

			return &devices.AgentResult{Data: said}, nil, err
		case action == briefAction:
			said, refusal, err := a.briefOutside(ctx, in)
			if err != nil || refusal != nil {
				return nil, refusal, err
			}

			return &devices.AgentResult{Data: said}, nil, nil
		case reason != "":
			return nil, &devices.AgentRefusal{Status: http.StatusUnprocessableEntity, Message: action + " is not for agents. " + reason}, nil
		case !slices.Contains(actions, action):
			return nil, &devices.AgentRefusal{Status: http.StatusUnprocessableEntity, Message: "There is no such action. The tool's schema lists them."}, nil
		}
		given = object("action", action, "arguments_json", "{}")
		switch inside := arguments.Values["arguments"].(type) {
		case nil:
		case string:
			// Some models write an object as text.
			given.Set("arguments_json", inside)
		case *php.Object:
			given.Set("arguments_json", string(php.Encode(inside)))
		case php.List:
			if len(inside) > 0 {
				return nil, &devices.AgentRefusal{Status: http.StatusUnprocessableEntity, Message: "arguments must be an object."}, nil
			}
		default:
			return nil, &devices.AgentRefusal{Status: http.StatusUnprocessableEntity, Message: "arguments must be an object."}, nil
		}
	}
	if named, has := arguments.Values["uuid"].(string); has && name == profileToolName && arguments.Values["action"] == "read_profile" {
		// The profile the call names is the one to read, unless its arguments name another.
		read, _ := php.Decode([]byte(rules.String(given.Values["arguments_json"])))
		if inside, isObject := php.ObjectOf(read); isObject && inside.Values["uuid"] == nil {
			given.Set("arguments_json", string(php.Encode(object("uuid", named))))
		}
	}
	answer, failure := t.Handle(ctx, given)
	outcome, code := outcomeOf(answer, failure)
	if failure != nil && outcome != "refused" {
		return nil, nil, failure
	}
	if failure != nil {
		return nil, &devices.AgentRefusal{Status: http.StatusUnprocessableEntity, Message: failure.Error()}, nil
	}
	said, _ := php.Decode([]byte(answer))
	if outcome != "answered" {
		return nil, refusalSaid(said, code), nil
	}
	if actions == nil {
		// A tool of the general assistant answers in an envelope of its own.
		if data, isObject := php.ObjectOf(lookup(said, "data")); isObject {
			return &devices.AgentResult{Data: data}, nil, nil
		}
	}

	return &devices.AgentResult{Data: object("result", said)}, nil, nil
}

// refusalSaid is what a tool told the model of a refusal, for the agent.
func refusalSaid(said php.Value, code any) *devices.AgentRefusal {
	refusal := &devices.AgentRefusal{Status: http.StatusUnprocessableEntity, Message: rules.String(lookup(said, "error"))}
	if reason := rules.String(lookup(said, "reason")); reason != "" {
		refusal.Message = reason
	}
	if details, isObject := lookup(said, "details").(*php.Object); isObject && len(details.Keys) > 0 {
		refusal.Details = details
	}
	switch code {
	case "permission":
		refusal.Status = http.StatusForbidden
	case "not_found":
		refusal.Status = http.StatusNotFound
	case "conflict":
		refusal.Status = http.StatusConflict
	}

	return refusal
}

// refusalOutside is why the person may not do some work. One that says why, such as
// automations being off, is no lack of permission.
func refusalOutside(answer *web.Response) *devices.AgentRefusal {
	said, _ := php.Decode(answer.Body)
	refusal := &devices.AgentRefusal{Status: answer.Status, Message: rules.String(lookup(said, "message"))}
	switch {
	case answer.Status == http.StatusForbidden && refusal.Message != "", answer.Status == http.StatusGone:
		refusal.Status = http.StatusConflict
	case answer.Status == http.StatusNotFound:
		refusal.Message = ""
	}

	return refusal
}

// rulesOutside is how to do a kind of work, as the assistant is told it.
func rulesOutside(ctx context.Context, c *conversation) (*php.Object, error) {
	brand, err := brandName(ctx, c.OrganizationID)
	if err != nil {
		return nil, err
	}
	text := map[string]string{"profile": profilePrompt, "onboarding": onboardingPrompt, "automation": workflowInstructions}[c.Scope]

	return object("note", rulesNote, "rules", strings.ReplaceAll(text, "IoT OS", brand)), nil
}

// briefOutside is what the assistant is given of the work with its prompt, and the latest
// proposals of that kind.
func (a *workspaceReply) briefOutside(ctx context.Context, in *access.Context) (*php.Object, *devices.AgentRefusal, error) {
	c := a.conversation
	refused, err := allowed(ctx, in, c)
	if err != nil {
		return nil, nil, err
	}
	if refused != nil {
		return nil, refusalOutside(refused), nil
	}
	said := object("target", c.target())
	switch c.Scope {
	case "profile":
		profile, err := profiles.ProposalSnapshot(ctx, profileOf(c))
		if err != nil {
			return nil, nil, err
		}
		said.Set("profile", profile)
		said.Set("source_facts", lastOf(lookup(decoded(c.OnboardingState), "source_facts"), 60))
	case "onboarding":
		context, err := a.onboardingContext(ctx, c)
		if err != nil {
			return nil, nil, err
		}
		for _, held := range []string{"onboarding", "sources"} {
			context.Delete(held)
		}
		merge(said, context)
	case "automation":
		target := draftTarget(c)
		outdated, err := outdatedBindings(ctx, c.OrganizationID, arrayCast(lookup(target, "workflow", "bindings")))
		if err != nil {
			return nil, nil, err
		}
		if draft, isObject := target.(*php.Object); isObject {
			target = draftPrompt(draft)
		}
		said.Set("draft", target)
		said.Set("outdated_bindings", values(outdated))
	}
	latest, err := db.Select[struct {
		ID, What, Summary, Status string
		CreatedAt                 *time.Time
		Target                    *string
	}](ctx, `select p.id, p.what, p.summary, p.status, p.created_at, coalesce((select uuid::text from public.device_profiles where id = s.device_profile_id),
			(select uuid::text from public.device_adapters where id = s.device_adapter_id), (select uuid::text from public.automation_workflows where id = s.automation_workflow_id)) as target
		from (select section as what, summary, status, created_at, subject_id, id::text as id from public.assistant_proposals where conversation_id = ?::uuid
			union all select kind, summary, status, created_at, subject_id, uuid::text from public.device_adapter_proposals where conversation_id = ?::uuid) p
		join public.assistant_subjects s on s.id = p.subject_id and s.kind = ?
		where p.what <> ? order by p.created_at desc, p.id desc limit 5`, c.ID, c.ID, kindOf(c.Scope), thresholdsSection)
	if err != nil {
		return nil, nil, err
	}
	proposals := php.List{}
	for _, one := range latest {
		proposals = append(proposals, object("id", one.ID, "proposed", one.What, "summary", one.Summary, "status", one.Status, "uuid", one.Target, "at", api.TimeOrNull(one.CreatedAt)))
	}
	said.Set("latest_proposals", proposals)
	said.Set("portal_url", addressOutside(ctx, in, c))

	return said, nil, nil
}
