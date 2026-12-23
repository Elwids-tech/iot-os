package assistant

import (
	"context"
	_ "embed"
	"errors"
	"net/http"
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
	"app/support/rules"
	"app/support/settings"
)

// The profile and device onboarding replies (RunAssistant with ProfileAssistant or
// OnboardingAssistant): streamed as an automation reply is, over a conversation the
// provider's messages of are remembered, with tools that read the workspace and make
// proposals. Saving a profile section waits for a person: the reply stops there, and
// their decision starts the next one.

// workspaceReply is one profile or onboarding reply the worker writes.
type workspaceReply struct{ automationReply }

// workspaceAgent is what differs between the two assistants.
type workspaceAgent struct {
	// Class names the agent on the remembered messages.
	Class     string
	MaxSteps  int
	MaxTokens int
	Timeout   time.Duration
	Options   map[string]*php.Object
	Tools     []tool
	// Messages are the remembered messages the provider is given.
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

func (a *workspaceReply) agent() (*workspaceAgent, error) {
	switch a.conversation.Scope {
	case "profile":
		return &workspaceAgent{Class: `App\Domain\Assistant\Agents\ProfileAssistant`, MaxSteps: 5, MaxTokens: 1800, Timeout: 90 * time.Second,
			Options: profileOptions, Tools: []tool{profileTool(a), applyTool(a)}, Messages: profileMessages, Instructions: a.profileInstructions}, nil
	case "onboarding":
		return &workspaceAgent{Class: `App\Domain\Assistant\Agents\OnboardingAssistant`, MaxSteps: 12, MaxTokens: 3000, Timeout: 150 * time.Second,
			Options: onboardingOptions, Tools: []tool{onboardingTool(a), profileTool(a), applyTool(a)},
			Messages: func(ctx context.Context, conversation string) ([]chatMessage, error) {
				return rememberedMessages(ctx, conversation, 16)
			}, Instructions: a.onboardingInstructions}, nil
	}

	return nil, errors.New("Unknown assistant scope.")
}

// write is RunAssistant::handle for a profile or onboarding reply the worker has claimed.
func (a *workspaceReply) write(ctx context.Context) error {
	if failure := a.reply(ctx); failure != nil {
		if err := a.fail(ctx, failure); err != nil {
			return err
		}
	}

	return finish(ctx, a.run.ID, costOf(a.usage, a.model, a.resolved))
}

// reply streams the answer, or says why it stopped.
func (a *workspaceReply) reply(ctx context.Context) error {
	x, c := a.run, a.conversation
	in, refused, err := workerAccess(ctx, c)
	if err != nil {
		return err
	}
	if refused != nil {
		return errors.New("the conversation's person may no longer use it: " + string(refused.Body))
	}
	ctx = access.With(ctx, in)
	resolved, err := Resolve(ctx)
	if err != nil {
		return err
	}
	a.resolved = resolved
	if !resolved.Configured() {
		return errors.New("Assistant unavailable.")
	}
	provider, model := resolved.Provider(), resolved.Model()
	a.model = model
	if err := emit(ctx, c.ID, &x.ID, "status", object("status", "running")); err != nil {
		return err
	}
	agent, err := a.agent()
	if err != nil {
		return err
	}
	stored, err := db.Select[*string](ctx, `select decisions::text from public.assistant_runs where id = ?::uuid`, x.ID)
	if err != nil || len(stored) == 0 {
		return cmpErr(err)
	}
	decided := decisionsOf(decoded(stored[0]))
	prompt := &chatMessage{Role: roleUser}
	if x.Prompt != nil {
		prompt.Text = *x.Prompt
	}
	if prompt.Files, err = a.attached(ctx); err != nil {
		return err
	}
	if err := a.running(ctx); err != nil {
		return err
	}
	kept := &memory{agent: agent.Class, user: c.UserID}
	var messages []chatMessage
	if c.SDKConversationID != nil && *c.SDKConversationID != "" {
		kept.conversation = *c.SDKConversationID
		if messages, err = agent.Messages(ctx, kept.conversation); err != nil {
			return err
		}
	}
	// The provider's own output goes back only to the provider that wrote it.
	name := onDemandName(settings.From(ctx).Assistant.Providers[provider], resolved.Key(provider))
	for i := range messages {
		if by := messages[i].ReplayProvider; by != nil && by != php.Value(name) {
			messages[i].Replay = nil
		}
	}
	var waiting []toolCall
	if decided == nil {
		messages = append(messages, *prompt)
	} else {
		prompt = nil
		if waiting, err = validDecisions(messages, agent.Tools, decided); err != nil {
			return err
		}
	}
	brand, err := brandName(ctx, c.OrganizationID)
	if err != nil {
		return err
	}
	instructions, err := agent.Instructions(ctx, c, brand)
	if err != nil {
		return err
	}

	var reply assistantReply
	buffer, lastFlush := "", time.Now()
	flush := func() error {
		if buffer == "" || time.Since(lastFlush) < flushEvery {
			return nil
		}
		if _, err := db.Exec(ctx, `update public.assistant_runs set answer = ?, updated_at = ? where id = ?::uuid`, a.answer, date.Now(ctx).UTC().Truncate(time.Second), x.ID); err != nil {
			return err
		}
		if err := emit(ctx, c.ID, &x.ID, "text_delta", object("delta", buffer)); err != nil {
			return err
		}
		buffer, lastFlush = "", time.Now()

		return nil
	}
	tick := func() error {
		if err := a.running(ctx); err != nil {
			return err
		}

		return flush()
	}
	taken, err := converse(ctx, chat{
		streaming: streaming{
			generation: generation{Provider: provider, Model: model, Key: resolved.Key(provider), Instructions: instructions,
				MaxTokens: agent.MaxTokens, Options: agent.Options, Timeout: agent.Timeout},
			Tools: agent.Tools, MaxSteps: agent.MaxSteps,
			// Each provider step (text, tool call, more text) starts a new paragraph.
			Step: func() error {
				reply.step()

				return tick()
			},
			Text: func(message, delta string) error {
				if err := a.running(ctx); err != nil {
					return err
				}
				buffer += reply.add(message, delta)
				a.answer = reply.text

				return flush()
			},
			Tick: tick,
		},
		Messages: messages, Decisions: decided, Waiting: waiting, Answered: kept.answerApprovals,
	})
	title := ""
	if x.Prompt != nil {
		title = *x.Prompt
	}
	if err != nil {
		var stopped stoppedBy
		if !errors.As(err, &stopped) && taken != nil && (len(taken.steps) > 0 || decided != nil) {
			// The turn is remembered as far as it got, so the next reply knows of it.
			if kept.open(ctx, prompt, title) == nil {
				if remembered := kept.remember(ctx, taken); remembered != nil {
					return errors.Join(err, remembered)
				}
			}
		}

		return err
	}
	// StreamEnd: what the reply used, held to what it reserved.
	if err := a.running(ctx); err != nil {
		return err
	}
	a.usage = taken.usage
	if costOf(a.usage, model, resolved) > x.ReservedUSD {
		return errRunBudget
	}
	if err := flush(); err != nil {
		return err
	}
	if err := kept.open(ctx, prompt, title); err != nil {
		return err
	}
	if err := kept.remember(ctx, taken); err != nil {
		return err
	}
	if err := a.waitFor(ctx, kept.conversation, taken.pending); err != nil {
		return err
	}
	if buffer != "" {
		if err := emit(ctx, c.ID, &x.ID, "text_delta", object("delta", buffer)); err != nil {
			return err
		}
	}
	if err := a.running(ctx); err != nil {
		return err
	}
	status := "completed"
	if len(taken.pending) > 0 {
		status = "awaiting_approval"
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.assistant_runs set status = ?, answer = ?, usage = ?::json, finished_at = ?, updated_at = ? where id = ?::uuid`,
		status, a.answer, php.EncodeStored(a.usage.array(), false), now, now, x.ID); err != nil {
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
func profileMessages(ctx context.Context, conversation string) ([]chatMessage, error) {
	for limit := 24; limit >= 2; limit -= 2 {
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
