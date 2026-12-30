package assistant

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/storage"

	"app/domain/access"
	"app/domain/firmware"
	"app/domain/profiles"
	"app/support/api"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
	"app/support/settings"
)

// A reply of the assistant, whatever it works on: streamed to the person a quarter of a
// second at a time, with tools that read the workspace and make proposals. The kind of
// work picks the prompt, the tools and the limits. A reply may go on with other work once
// (switching.go). Saving a profile section waits for a person: the reply stops there, and
// their decision starts the next one.

// replyTime is what a reply has for everything it does, and settling what is left of its
// job then, for the reply to say that it ran out of time.
const (
	replyTime = 105 * time.Second
	settling  = 15 * time.Second
)

// Past finishing of what a reply may cost or take, the model is told to finish.
const finishing = 0.7

// correctFigures asks for an answer without the figures nothing confirms.
const correctFigures = "Platform note: no tool returned these figures: %s. Write your whole answer again, in the same language and with the same citations. Give a figure only as a tool returned it, or look it up now; leave the others out. A limit you suggest is no figure: say that it is a suggestion. Do not mention this note."

const finishNow = "Platform note: this reply has used most of what it may cost or take. Answer now with what you have, without calling more tools, and say what you left out."

// workspaceReply is one reply the worker writes.
type workspaceReply struct{ automationReply }

// workspaceAgent is what differs between the kinds of work.
type workspaceAgent struct {
	// Class names the agent on the remembered messages. The automation assistant has none:
	// it is given the text of earlier replies instead, and remembers nothing.
	Class     string
	MaxSteps  int
	MaxTokens int
	Timeout   time.Duration
	Options   map[string]*php.Object
	Tools     []tool
	// Messages are the earlier messages the provider is given. The conversation it
	// remembers them in is "" until there is one.
	Messages func(ctx context.Context, conversation string) ([]chatMessage, error)
	// Instructions are the prompt in the account's name and the workspace's data.
	Instructions func(ctx context.Context, c *conversation, brand string) (string, error)
}

//go:embed profile_prompt.txt
var profilePrompt string

//go:embed onboarding_prompt.txt
var onboardingPrompt string

var (
	anthropicToolOptions = object("output_config", object("effort", "low"), "max_tokens", php.Int(8000), "tool_choice", object("type", "auto", "disable_parallel_tool_use", true))
	profileOptions       = map[string]*php.Object{"openai": object("parallel_tool_calls", false, "reasoning", object("effort", "low")), "anthropic": anthropicToolOptions}
	onboardingOptions    = map[string]*php.Object{"openai": object("parallel_tool_calls", false), "anthropic": anthropicToolOptions}
)

// generalOptions let the model think a little. Without it, it answers a question about last
// week from the latest values instead of going on to read the week (research R13).
var generalOptions = profileOptions

func (a *workspaceReply) agent(in *access.Context) (*workspaceAgent, error) {
	var agent *workspaceAgent
	remembered := func(limit int, read func(context.Context, string, int) ([]chatMessage, error)) func(context.Context, string) ([]chatMessage, error) {
		return func(ctx context.Context, conversation string) ([]chatMessage, error) {
			if conversation == "" {
				return nil, nil
			}

			return read(ctx, conversation, limit)
		}
	}
	switch a.conversation.Scope {
	case "help":
		// A dashboard of twenty panels with their colour ranges is written in one call.
		agent = &workspaceAgent{Class: generalClass, MaxSteps: 14, MaxTokens: 8000, Timeout: 90 * time.Second,
			Options: generalOptions, Messages: a.generalMessages, Instructions: a.generalInstructions}
	case "profile":
		agent = &workspaceAgent{Class: `App\Domain\Assistant\Agents\ProfileAssistant`, MaxSteps: 5, MaxTokens: 1800, Timeout: 90 * time.Second,
			Options: profileOptions, Messages: remembered(24, profileMessages), Instructions: a.profileInstructions}
	case "onboarding":
		agent = &workspaceAgent{Class: `App\Domain\Assistant\Agents\OnboardingAssistant`, MaxSteps: 12, MaxTokens: 3000, Timeout: 90 * time.Second,
			Options:  onboardingOptions,
			Messages: remembered(16, rememberedMessages), Instructions: a.onboardingInstructions}
	case "automation":
		agent = &workspaceAgent{MaxSteps: 8, MaxTokens: 8000, Timeout: 90 * time.Second, Options: workflowOptions,
			Messages: a.workflowMessages, Instructions: a.workflowInstructions}
	default:
		return nil, errors.New("Unknown assistant scope.")
	}
	agent.Tools = toolsFor(a, a.conversation.Scope, a.unified())
	if a.unified() && a.conversation.Scope != "automation" {
		agent.Instructions = andAlso(agent.Instructions, thresholdsPrompt)
	}
	if a.conversation.Scope == "help" && a.showsReports(in) {
		agent.Tools = append(agent.Tools, reportToolsOf(a)...)
		agent.Instructions = andAlso(agent.Instructions, reportsPrompt)
	}
	for i := range agent.Tools {
		agent.Tools[i] = a.recorded(agent.Tools[i])
	}

	return agent, nil
}

// toolsFor are the tools for a kind of work. People's own agents get them too, over MCP
// (outsidetools.go): a tool added here reaches both.
func toolsFor(a *workspaceReply, scope string, unified bool) []tool {
	var tools []tool
	switch scope {
	case "help":
		tools = []tool{guidesTool(a)}
		if unified {
			tools = slices.Concat(tools, readingToolsOf(a), viewToolsOf(a), dashboardToolsOf(a))
		}
	case "profile":
		tools = []tool{profileTool(a), applyTool(a)}
	case "onboarding":
		tools = []tool{onboardingTool(a), profileTool(a), applyTool(a)}
	case "automation":
		tools = []tool{workflowTool(&a.automationReply)}
	}
	if unified {
		if scope != "automation" {
			tools = append(tools, thresholdToolsOf(a)...)
		}
		tools = append(tools, switchTool(a))
	}

	return tools
}

// andAlso adds a paragraph to the instructions.
func andAlso(instructions func(context.Context, *conversation, string) (string, error), more string) func(context.Context, *conversation, string) (string, error) {
	return func(ctx context.Context, c *conversation, brand string) (string, error) {
		said, err := instructions(ctx, c, brand)

		return said + "\n\n" + more, err
	}
}

// unified is whether the message came from the assistant that covers every kind of work
// (spec 045). Until PR 5 the portal's four assistants still send theirs, and each of them
// can show only its own kind.
func (a *workspaceReply) unified() bool { return a.run.PageContext != nil }

// write writes the reply the worker has claimed, and settles what it cost.
func (a *workspaceReply) write(ctx context.Context) error {
	if failure := a.reply(ctx); failure != nil {
		if err := a.fail(ctx, failure); err != nil {
			return err
		}
	}

	return finish(ctx, a.run.ID, costOf(a.usage, a.model, a.resolved))
}

// streamed is the reply's text on its way to the person.
type streamed struct {
	reply     assistantReply
	buffer    string
	lastFlush time.Time
	// held is how a step's text begins, until it is clear that it is not a note.
	held []piece
	size int
	open bool
	// spare and aside are what was written before a tool the answer went on after, short
	// or shown already: it is the answer only when nothing follows.
	spare []piece
	aside *setAside
}

type setAside struct {
	reply  assistantReply
	answer string
}

type piece struct{ message, delta string }

// noteLength is the most a model writes to itself before it looks something up.
const noteLength = 300

// lookups are the tools that only read, and those that work on a draft. A line written
// before one of them is the model's note to itself ("same profile, so check the other"),
// never its answer: that comes after.
var lookups = []string{guidesToolName, "get_overview", findDevicesTool, "get_device_health", "get_measurements", "get_ingestion_diagnostics", "list_alerts",
	listSitesTool, listPlacesTool, findReadingsTool, compareTool, totalUsageTool, groupFiguresTool, listDashboardsTool, getDashboardTool, draftDashboardTool, decideDraftTool, findItemsTool,
	readThresholdsTool, proposeThresholdsTool, listReportsTool, getReportTool, draftReportTool, decideReportTool}

// wholeAnswer goes with what a tool that is often the last one answers. Claude's API keeps
// what the model writes between two tool calls to itself, so it is not in the answer.
const wholeAnswer = "Your whole answer, now. What you wrote before this call did not reach the person."

// hold keeps a piece back while the step may still turn out to be a note, and answers
// whether it did.
func (s *streamed) hold(message, delta string) bool {
	if s.open {
		return false
	}
	s.held, s.size = append(s.held, piece{message, delta}), s.size+len(delta)
	said := strings.Builder{}
	for _, one := range s.held {
		said.WriteString(one.delta)
	}

	return s.size <= noteLength && !strings.Contains(strings.TrimLeft(said.String(), " \n"), "\n")
}

// reply writes the answer, or says why it stopped.
func (a *workspaceReply) reply(ctx context.Context) error {
	a.started = time.Now()
	a.until = a.started.Add(replyTime)
	if ends, set := ctx.Deadline(); set && ends.Add(-settling).Before(a.until) {
		a.until = ends.Add(-settling)
	}
	resolved, err := Resolve(ctx)
	if err != nil {
		return err
	}
	a.resolved = resolved
	if !resolved.Configured() {
		return errors.New("Assistant unavailable.")
	}
	a.model = resolved.Model()
	stored, err := db.Select[*string](ctx, `select decisions::text from public.assistant_runs where id = ?::uuid`, a.run.ID)
	if err != nil || len(stored) == 0 {
		return cmpErr(err)
	}
	decided := decisionsOf(decoded(stored[0]))
	out := &streamed{lastFlush: time.Now()}
	for first := true; ; first = false {
		taken, err := a.converse(ctx, out, decided, first)
		if err != nil {
			return err
		}
		if a.next == nil {
			return a.complete(ctx, out, taken)
		}
		a.conversation, a.next, decided = a.next, nil, nil
	}
}

func (a *workspaceReply) flush(ctx context.Context, out *streamed, all bool) error {
	if out.buffer == "" || !all && time.Since(out.lastFlush) < flushEvery {
		return nil
	}
	if !all {
		if _, err := db.Exec(ctx, `update public.assistant_runs set answer = ?, updated_at = ? where id = ?::uuid`, a.answer, date.Now(ctx).UTC().Truncate(time.Second), a.run.ID); err != nil {
			return err
		}
	}
	if err := emit(ctx, a.conversation.ID, &a.run.ID, "text_delta", object("delta", out.buffer)); err != nil {
		return err
	}
	out.buffer, out.lastFlush = "", time.Now()

	return nil
}

// spent is what the steps so far cost, held to what the reply reserved.
func (a *workspaceReply) spent(before usage) func(usage) (string, error) {
	told := false

	return func(used usage) (string, error) {
		a.usage = used
		if len(before.each) > 0 {
			a.usage = before.add(used)
		}
		cost := costOf(a.usage, a.model, a.resolved)
		if cost > a.run.ReservedUSD {
			return "", errRunBudget
		}
		if told || cost < finishing*a.run.ReservedUSD && time.Since(a.started) < time.Duration(finishing*float64(a.until.Sub(a.started))) {
			return "", nil
		}
		told = true

		return finishNow, nil
	}
}

// converse is the reply as far as it goes in one kind of work: to its end, to a call that
// waits for a person, or to other work.
func (a *workspaceReply) converse(ctx context.Context, out *streamed, decided *decisions, first bool) (*turnTaken, error) {
	x, c := a.run, a.conversation
	in, refused, err := workerAccess(ctx, c)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return nil, errors.New("the conversation's person may no longer use it: " + string(refused.Body))
	}
	ctx = access.With(ctx, in)
	provider, resolved := a.resolved.Provider(), a.resolved
	if first {
		if err := emit(ctx, c.ID, &x.ID, "status", object("status", "running")); err != nil {
			return nil, err
		}
	}
	if c.Scope == "help" && x.Evidence == nil && !platformsettings.Effective(ctx).AssistantHelp {
		return nil, errors.New("Ask Help unavailable.")
	}
	agent, err := a.agent(in)
	if err != nil {
		return nil, err
	}
	prompt := &chatMessage{Role: roleUser}
	if x.Prompt != nil {
		prompt.Text = *x.Prompt
	}
	if prompt.Files, err = a.attached(ctx); err != nil {
		return nil, err
	}
	if err := a.running(ctx); err != nil {
		return nil, err
	}
	kept := &memory{agent: agent.Class, user: c.UserID}
	if agent.Class != "" && c.SDKConversationID != nil {
		kept.conversation = *c.SDKConversationID
	}
	messages, err := agent.Messages(ctx, kept.conversation)
	if err != nil {
		return nil, err
	}
	// The provider's own output goes back only to the provider that wrote it.
	name := onDemandName(settings.From(ctx).Assistant.Providers[provider], resolved.Key(provider))
	for i := range messages {
		if by := messages[i].ReplayProvider; by != nil && by != php.Value(name) {
			messages[i].Replay = nil
		}
		messages[i].Replay = withoutThinking(messages[i].Replay)
	}
	var waiting []toolCall
	if decided == nil {
		said, err := a.context(ctx, c)
		if err != nil {
			return nil, err
		}
		prompt.Text += said
		messages = append(messages, *prompt)
	} else {
		prompt = nil
		if waiting, err = validDecisions(messages, agent.Tools, decided); err != nil {
			return nil, err
		}
	}
	brand, err := brandName(ctx, c.OrganizationID)
	if err != nil {
		return nil, err
	}
	instructions, err := agent.Instructions(ctx, c, brand)
	if err != nil {
		return nil, err
	}

	tick := func() error {
		if err := a.running(ctx); err != nil {
			return err
		}

		return a.flush(ctx, out, false)
	}
	say := func(message, delta string) {
		shown := out.reply.add(message, delta)
		a.answer = out.reply.text
		if !a.correcting {
			out.buffer += shown
		}
	}
	general := c.Scope == "help" && a.unified()
	// settle ends a step. What was written before a tool is not the answer: the model is
	// told to give the whole answer after its last one.
	settle := func() error {
		switch {
		case !general || !a.called:
			for _, one := range out.held {
				say(one.message, one.delta)
			}
		case out.open:
			// The person has read it: it stays on the screen until the new one is complete.
			if err := a.flush(ctx, out, true); err != nil {
				return err
			}
			out.aside = &setAside{out.reply, a.answer}
			out.reply, a.answer, a.correcting = assistantReply{}, "", true
		case !a.lookedUp && len(out.held) > 0:
			out.spare = out.held
		}
		out.held, out.size, out.open, a.called, a.lookedUp = nil, 0, false, false, false

		return nil
	}
	// settled ends the last step.
	settled := func(failed bool) error {
		if err := settle(); err != nil {
			return err
		}
		if out.aside != nil && (failed || a.answer == "") {
			out.reply, a.answer = out.aside.reply, out.aside.answer
		}
		if a.answer == "" {
			for _, one := range out.spare {
				say(one.message, one.delta)
			}
		}
		out.aside, out.spare = nil, nil

		return nil
	}
	talk := chat{
		streaming: streaming{
			generation: generation{Provider: provider, Model: a.model, Key: resolved.Key(provider), Instructions: instructions,
				MaxTokens: agent.MaxTokens, Options: agent.Options, Timeout: agent.Timeout},
			Tools: agent.Tools, MaxSteps: agent.MaxSteps,
			// Each provider step (text, tool call, more text) starts a new paragraph.
			Step: func() error {
				if err := settle(); err != nil {
					return err
				}
				out.reply.step()

				return tick()
			},
			Text: func(message, delta string) error {
				if err := a.running(ctx); err != nil {
					return err
				}
				if c.Scope == "help" {
					delta = a.cited.text(delta)
				}
				if general {
					if out.hold(message, delta) {
						return nil
					}
					if !out.open {
						// It is longer than a note, so it is the answer and is shown as it comes.
						held := out.held
						out.held, out.open = nil, true
						for _, one := range held {
							say(one.message, one.delta)
						}

						return a.flush(ctx, out, false)
					}
				}
				say(message, delta)

				return a.flush(ctx, out, false)
			},
			Tick: tick,
		},
		Messages: messages, Decisions: decided, Waiting: waiting, Answered: kept.answerApprovals,
		Until: a.until, Spent: a.spent(a.usage), Ended: func() bool { return a.next != nil },
	}
	if general {
		talk.Recheck, talk.Restore = a.recheck(ctx, out, len(messages))
		check, restore := talk.Recheck, talk.Restore
		talk.Restore = func() {
			out.held = nil
			restore()
		}
		talk.Recheck = func(messages []chatMessage, again bool) (string, error) {
			if err := settled(false); err != nil {
				return "", err
			}

			return check(messages, again)
		}
	}
	taken, err := converse(ctx, talk)
	if failed := settled(err != nil); err == nil && failed != nil {
		return nil, failed
	}
	title := ""
	if x.Prompt != nil {
		title = *x.Prompt
	}
	if err != nil {
		var stopped stoppedBy
		if errors.As(err, &stopped) {
			return nil, err
		}
		if agent.Class != "" && taken != nil && (len(taken.steps) > 0 || decided != nil) {
			// The turn is remembered as far as it got, so the next reply knows of it.
			if kept.open(ctx, prompt, title) == nil {
				remembered := kept.remember(ctx, taken)
				if remembered == nil && a.unified() && c.SDKConversationID == nil {
					// The first reply on this work: the next one finds it here.
					remembered = a.waitFor(ctx, kept.conversation, nil)
				}
				if remembered != nil {
					return nil, errors.Join(err, remembered)
				}
			}
		}

		return nil, err
	}
	if err := a.running(ctx); err != nil {
		return nil, err
	}
	// What was said before the work changed belongs to the work it changed to. Only a
	// turn that answered a call is finished where the call was made.
	if agent.Class == "" || a.next != nil && decided == nil {
		return taken, nil
	}
	if err := a.flush(ctx, out, false); err != nil {
		return nil, err
	}
	if err := kept.open(ctx, prompt, title); err != nil {
		return nil, err
	}
	if err := kept.remember(ctx, taken); err != nil {
		return nil, err
	}

	return taken, a.waitFor(ctx, kept.conversation, taken.pending)
}

// recheck finds figures nothing confirms in a finished answer, and has the model write it
// again once (FR-022). What the person saw stays on screen until the new one is complete.
func (a *workspaceReply) recheck(ctx context.Context, out *streamed, earlier int) (check func([]chatMessage, bool) (string, error), restore func()) {
	var before struct {
		reply       assistantReply
		answer      string
		cited       []string
		unconfirmed []string
	}
	check = func(messages []chatMessage, again bool) (string, error) {
		doubted, err := db.Select[string](ctx, `select jsonb_array_elements_text(unconfirmed) from public.assistant_runs where conversation_id = ?::uuid and unconfirmed is not null`, a.conversation.ID)
		if err != nil {
			return "", err
		}
		a.unconfirmed = unconfirmedIn(a.answer, messages, earlier, doubted, date.Now(ctx))
		if len(a.unconfirmed) == 0 {
			return "", nil
		}
		slog.InfoContext(ctx, "An answer gives figures nothing confirms.", "run_id", a.run.ID, "figures", len(a.unconfirmed), "again", again)
		spent, passed := costOf(a.usage, a.model, a.resolved), time.Since(a.started)
		if !again || spent > finishing*a.run.ReservedUSD || passed > time.Duration(finishing*float64(a.until.Sub(a.started))) {
			return "", nil
		}
		if err := a.flush(ctx, out, true); err != nil {
			return "", err
		}
		if err := emit(ctx, a.conversation.ID, &a.run.ID, "tool", object("name", "check_figures", "label", "Checking the figures")); err != nil {
			return "", err
		}
		before.reply, before.answer, before.cited, before.unconfirmed = out.reply, a.answer, a.cited.ids, a.unconfirmed
		out.reply, a.answer, a.cited.ids, a.cited.held, a.correcting = assistantReply{}, "", nil, "", true

		return fmt.Sprintf(correctFigures, strings.Join(a.unconfirmed, ", ")), nil
	}
	restore = func() {
		out.reply, a.answer, a.cited.ids, a.cited.held, a.unconfirmed = before.reply, before.answer, before.cited, "", before.unconfirmed
	}

	return check, restore
}

// complete ends the reply.
func (a *workspaceReply) complete(ctx context.Context, out *streamed, taken *turnTaken) error {
	x, c := a.run, a.conversation
	if rest := a.cited.rest(); c.Scope == "help" && rest != "" {
		if !a.correcting {
			out.buffer += rest
		}
		a.answer += rest
	}
	if err := a.flush(ctx, out, true); err != nil {
		return err
	}
	if err := a.running(ctx); err != nil {
		return err
	}
	if c.Scope == "help" {
		// Which guides the answer may name is the person's own access.
		in, refused, err := workerAccess(ctx, c)
		if err != nil {
			return err
		}
		if refused != nil {
			return errors.New("the conversation's person may no longer use it: " + string(refused.Body))
		}
		if err := a.cite(access.With(ctx, in)); err != nil {
			return err
		}
	}
	status := "completed"
	if len(taken.pending) > 0 {
		status = "awaiting_approval"
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	var unconfirmed any
	if len(a.unconfirmed) > 0 {
		listed := php.List{}
		for _, one := range a.unconfirmed {
			listed = append(listed, one)
		}
		unconfirmed = php.EncodeStored(listed, false)
	}
	if _, err := db.Exec(ctx, `update public.assistant_runs set status = ?, answer = ?, unconfirmed = ?::jsonb, usage = ?::json, finished_at = ?, updated_at = ? where id = ?::uuid`,
		status, a.answer, unconfirmed, php.EncodeStored(a.usage.array(), false), now, now, x.ID); err != nil {
		return err
	}
	if err := touch(ctx, c.ID); err != nil {
		return err
	}

	return emit(ctx, c.ID, &x.ID, "status", object("status", status))
}

// waitFor keeps the conversation the provider knows and the calls that wait for a
// person, each named on the proposal it asks to apply.
func (a *workspaceReply) waitFor(ctx context.Context, remembered string, calls []toolCall) error {
	approvals := php.List{}
	for _, call := range calls {
		approvals = append(approvals, object("id", call.ID, "tool", call.Name, "arguments", call.Arguments, "reason", nil))
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.assistant_subjects set sdk_conversation_id = ?::uuid, updated_at = ? where id = ?::uuid`, remembered, now, a.conversation.SubjectID); err != nil {
		return err
	}
	if err := a.conversation.mirror(ctx, true); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.assistant_conversations set sdk_pending_approvals = ?::json where id = ?::uuid`, php.EncodeStored(approvals, false), a.conversation.ID); err != nil {
		return err
	}
	for _, call := range calls {
		if call.Name != applyToolName {
			continue
		}
		if _, err := db.Exec(ctx, `update public.assistant_proposals set approval_id = ?, updated_at = ? where conversation_id = ?::uuid and `+ofSubject+` and id = ?::uuid and status = 'pending'`,
			call.ID, now, a.conversation.ID, a.conversation.SubjectID, rules.String(lookup(call.Arguments, "proposal_id"))); err != nil {
			return err
		}
	}

	return nil
}

/* --------------------------------------------------------------- the files */

// source is an `assistant_sources` row.
type source struct {
	ID, Name, Path, Mime string
	Size                 int64
	Pages                *int64
}

const sourceColumns = `id::text as id, name, path, mime, size, pages from public.assistant_sources`

// readable is whether the source is text the model reads as text.
func (s *source) readable() bool {
	return strings.HasPrefix(s.Mime, "text/") || s.Mime == "application/json"
}

// text is the start of the file.
func (s *source) text(ctx context.Context, characters int) (string, error) {
	content, err := storage.Use(sourcesDisk).Get(ctx, s.Path)
	if err != nil {
		return "", err
	}

	return runes(string(content), characters), nil
}

func (s *source) view() *php.Object {
	return object("id", s.ID, "name", s.Name, "mime", s.Mime, "pages", s.Pages)
}

// selected are the sources the person chose with this message.
func (a *workspaceReply) selected(ctx context.Context) ([]source, error) {
	var chosen []source
	for _, id := range values(decoded(a.run.SourceIDs)) {
		if uuid := rules.String(id); !api.IsUUID(uuid) {
			return nil, errors.New("a selected source's id is not a UUID")
		}
	}
	all, err := db.Select[source](ctx, `select `+sourceColumns+` where conversation_id = ?::uuid order by created_at, id`, a.conversation.ID)
	if err != nil {
		return nil, err
	}
	for _, one := range all {
		if a.chose(one.ID) {
			chosen = append(chosen, one)
		}
	}

	return chosen, nil
}

func (a *workspaceReply) chose(id string) bool {
	for _, chosen := range values(decoded(a.run.SourceIDs)) {
		if strings.EqualFold(rules.String(chosen), id) {
			return true
		}
	}

	return false
}

// attached are the chosen pictures and PDFs, given to the provider as they are.
func (a *workspaceReply) attached(ctx context.Context) ([]chatFile, error) {
	chosen, err := a.selected(ctx)
	if err != nil {
		return nil, err
	}
	var files []chatFile
	for _, one := range chosen {
		switch {
		case strings.HasPrefix(one.Mime, "image/"):
			files = append(files, chatFile{Kind: localImageType, Name: one.Name, Path: one.Path})
		case one.Mime == "application/pdf":
			files = append(files, chatFile{Kind: localDocument, Name: one.Name, Path: one.Path})
		}
	}

	return files, nil
}

// sourceByID is a file of the conversation, or nil.
func sourceByID(ctx context.Context, conversation, id string) (*source, error) {
	found, err := db.Select[source](ctx, `select `+sourceColumns+` where conversation_id = ?::uuid and id = ?::uuid`, conversation, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

/* ------------------------------------------------------- the profile agent */

// profileMessages is ProfileAssistant::messages: as many of the latest messages as fit
// the context, without earlier files and the provider's own output.
func profileMessages(ctx context.Context, conversation string, most int) ([]chatMessage, error) {
	for limit := most; limit >= 2; limit -= 2 {
		messages, err := rememberedMessages(ctx, conversation, limit)
		if err != nil {
			return nil, err
		}
		for i := range messages {
			if messages[i].Role == roleUser && len(messages[i].Files) > 0 {
				messages[i].Text += " [Historical files omitted; select a source again to inspect it.]"
				messages[i].Files = nil
			}
			messages[i].Replay, messages[i].ReplayProvider = nil, nil
		}
		if len(encodedMessages(messages)) <= maxContextCharacters {
			return messages, nil
		}
	}

	return nil, nil
}

// lastOf is `array_slice($value ?? [], -$n)`.
func lastOf(value php.Value, n int) php.List {
	list := values(value)
	if len(list) > n {
		return list[len(list)-n:]
	}

	return list
}

// orList is `$value ?? []`.
func orList(value php.Value) php.Value {
	if value == nil {
		return php.List{}
	}

	return value
}

// profileInstructions is ProfileAssistant::instructions.
func (a *workspaceReply) profileInstructions(ctx context.Context, c *conversation, brand string) (string, error) {
	state := decoded(c.OnboardingState)
	target, err := profiles.ProposalSnapshot(ctx, profileOf(c))
	if err != nil {
		return "", err
	}
	recent, err := db.Select[source](ctx, `select `+sourceColumns+` where conversation_id = ?::uuid order by created_at desc, id desc limit 50`, c.ID)
	if err != nil {
		return "", err
	}
	sources := php.List{}
	for i := range recent {
		sources = append(sources, recent[i].view())
	}
	chosen, err := a.selected(ctx)
	if err != nil {
		return "", err
	}
	texts := php.List{}
	for i := range chosen {
		if !chosen[i].readable() {
			continue
		}
		excerpt, err := chosen[i].text(ctx, 12000)
		if err != nil {
			return "", err
		}
		texts = append(texts, object("id", chosen[i].ID, "name", chosen[i].Name, "text_excerpt", excerpt))
	}
	schema, _ := php.Decode(profileKnowledge)
	data := object("organization", access.In(ctx).OrganizationName, "target_profile", target, "source_facts", lastOf(lookup(state, "source_facts"), 60),
		"sources", sources, "selected_text_sources", texts,
		"onboarding", object("questions", orList(lookup(state, "questions")), "answers", lastOf(lookup(state, "answers"), 50)),
		"schema", schema, "firmware_targets", firmwareTargets(ctx))
	encoded := php.EncodeFlags(data, true, false)
	if len(encoded) > maxContextCharacters {
		summary, err := profileOnly(ctx, c, "uuid", "name", "code", "draft_revision")
		if err != nil {
			return "", err
		}
		data.Set("target_profile", summary)
		data.Set("note", "This profile is large. Ask for the relevant section and use tools for scoped inspection.")
		encoded = php.EncodeFlags(data, true, false)
	}

	return strings.ReplaceAll(profilePrompt, "IoT OS", brand) + "\n\nCurrent authorized workspace data:\n" + encoded, nil
}

// profileOf is the conversation's profile, nil when it was deleted.
func profileOf(c *conversation) *int64 {
	if c.ProfileUUID == nil {
		return nil
	}

	return c.DeviceProfileID
}

// profileOnly is `$conversation->profile?->only([...])`.
func profileOnly(ctx context.Context, c *conversation, keys ...string) (php.Value, error) {
	id := profileOf(c)
	if id == nil {
		return nil, nil
	}
	row, err := db.SelectOne[struct {
		UUID, Name, Code string
		DraftRevision    int64
	}](ctx, `select uuid::text as uuid, name, code, draft_revision from public.device_profiles where id = ?`, *id)
	if err != nil {
		return nil, err
	}
	all := object("uuid", row.UUID, "name", row.Name, "code", row.Code, "draft_revision", row.DraftRevision)
	shown := php.NewObject()
	for _, key := range keys {
		shown.Set(key, all.Values[key])
	}

	return shown, nil
}

// firmwareTargets are the targets a starter can be offered for, or none when the
// registry is unavailable.
func firmwareTargets(ctx context.Context) php.List {
	targets := php.List{}
	offered, err := firmware.Offers(ctx)
	if err != nil {
		return targets
	}
	for _, target := range offered {
		targets = append(targets, target.View())
	}

	return targets
}

/* ------------------------------------------------------ what the tools share */

const noLongerActive = "This assistant run is no longer active."

// tooled is what every tool call checks first: the reply still runs, and the person may
// still use the conversation. It reads the conversation as it is now.
func (a *workspaceReply) tooled(ctx context.Context) (context.Context, *conversation, *toolRefusal) {
	if err := a.running(ctx); err != nil {
		if errors.Is(err, errCancelled) {
			return ctx, nil, refusedAs(noLongerActive)
		}

		return ctx, nil, toolFailed(err)
	}
	c, in, refusal := a.allowed(ctx)
	if refusal != nil {
		return ctx, nil, refusal
	}

	return access.With(ctx, in), c, nil
}

// toolArguments reads arguments_json and the action a tool was called with.
func toolArguments(arguments php.Value, longest int) (string, *php.Object, *toolRefusal) {
	given, has := objectKey(arguments, "arguments_json")
	text, isText := given.(string)
	if !has || !isText {
		return "", nil, toolFailed(errors.New("arguments_json is not a string"))
	}
	if longest > 0 && len(text) > longest {
		return "", nil, refusedAs("Arguments are too large.")
	}
	read, valid := php.Decode([]byte(text))
	if !valid || nesting(read) > toolJSONDepth {
		return "", nil, toolFailed(errors.New("arguments_json is not JSON"))
	}
	fields, isArray := php.ObjectOf(read)
	if !isArray {
		return "", nil, refusedAs("Arguments must be an object.")
	}
	action, isText := lookup(arguments, "action").(string)
	if !isText {
		return "", nil, toolFailed(errors.New("the action is not named"))
	}

	return action, fields, nil
}

// checked validates a tool's arguments and gives those the rules name.
func checked(fields *php.Object, written [][2]string) (*php.Object, *toolRefusal) {
	if invalid := rules.Validate(fields, written); invalid.Any() {
		return nil, refusedWith(invalid.Response())
	}

	return rules.Validated(fields, written), nil
}

// refusalOf is what the model is told of an error of a service: its refusal, or nothing
// for a failure. A draft another author changed is no HTTP exception in PHP.
func refusalOf(err error) *toolRefusal {
	answer := answerIn(err)
	if answer == nil {
		return toolFailed(err)
	}
	if answer.Status == http.StatusConflict {
		if decoded, _ := php.Decode(answer.Body); lookup(decoded, "code") == "profile.draft_conflict" {
			return toolFailed(refusalError(answer))
		}
	}

	return refusedWith(answer)
}

// remembers changes the state of the conversation's subject as it is now.
func remembers(ctx context.Context, about *conversation, pairs ...any) error {
	c, err := about.again(ctx)
	if err != nil || c == nil {
		return cmpErr(err)
	}
	state, isArray := php.ObjectOf(decoded(c.OnboardingState))
	if !isArray {
		state = php.NewObject()
	}
	changed := object(pairs...)
	for _, key := range changed.Keys {
		state.Set(key, changed.Values[key])
	}
	if _, err := db.Exec(ctx, `update public.assistant_subjects set state = ?::json, updated_at = ? where id = ?::uuid`,
		php.EncodeStored(php.Array(state), false), date.Now(ctx).UTC().Truncate(time.Second), c.SubjectID); err != nil {
		return err
	}

	return c.mirror(ctx, true)
}

// iso is Carbon's toIso8601String of now.
func iso(ctx context.Context) string {
	return date.Now(ctx).UTC().Format("2006-01-02T15:04:05+00:00")
}
