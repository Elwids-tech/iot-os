package assistant

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/storage"

	"app/support/finfo"
	"app/support/php"
	"app/support/rules"
)

// The conversation an agent with memory keeps with the provider (Laravel AI's
// DatabaseConversationStore): every turn is a row of `agent_conversation_messages`, an
// assistant's with the steps it took, the tools each called and what they answered. A
// row waiting for a person's approval is `paused` and continued in place. Rows the PHP
// application wrote are read the same way.

const (
	statusCompleted = "completed"
	statusPaused    = "paused"
	statusFailed    = "failed"

	notApproved      = "This tool call was not executed because it was not approved before the conversation continued."
	interruptedCall  = "This tool call was interrupted before a result was recorded, so it may or may not have run."
	rejectedCall     = "The user rejected this tool call."
	localImageType   = "local-image"
	localDocument    = "local-document"
	sourcesDirectory = "assistant/"
)

// chatFile is a picture or document given with a message: where it is kept on the
// local disk, and what it is called.
type chatFile struct {
	Kind, Name, Path string
}

// chatMessage is one message as the provider is given it: a person's, the assistant's
// with the tools it called, or those tools' results.
type chatMessage struct {
	Role  string
	Text  string
	Files []chatFile
	Calls []toolCall
	// Replay is the provider's own output for this step; when there is any it is sent
	// back as it came.
	Replay         php.List
	ReplayProvider php.Value
	Results        []toolOutcome
	// Note is what the platform tells the model with its tools' results. It is not kept.
	Note string
}

const (
	roleUser      = "user"
	roleAssistant = "assistant"
	roleTool      = "tool_result"
)

// toolOutcome is what a tool call answered.
type toolOutcome struct {
	Call           toolCall
	Result         php.Value
	Denied, Failed bool
}

// text is ToolResult::text.
func (t toolOutcome) text() string {
	if isArray(t.Result) {
		return php.EncodeFlags(t.Result, true, true)
	}

	return rules.String(t.Result)
}

// array is ToolResult::toArray.
func (t toolOutcome) array() *php.Object {
	out := object("id", t.Call.ID, "name", t.Call.Name, "arguments", t.Call.Arguments, "result", t.Result, "result_id", resultID(t.Call))
	if t.Denied {
		out.Set("denied", true)
	}
	if t.Failed {
		out.Set("failed", true)
	}

	return out
}

func resultID(call toolCall) php.Value {
	if call.ResultID == "" {
		return nil
	}

	return call.ResultID
}

// encodedMessages is `json_encode($messages)`, for its length.
func encodedMessages(messages []chatMessage) string {
	list := php.List{}
	for _, m := range messages {
		switch m.Role {
		case roleUser:
			list = append(list, object("role", roleUser, "content", m.Text, "attachments", php.List{}))
		case roleTool:
			results := php.List{}
			for _, result := range m.Results {
				results = append(results, result.array())
			}
			list = append(list, object("role", roleTool, "content", nil, "toolResults", results))
		default:
			calls := php.List{}
			for _, call := range m.Calls {
				calls = append(calls, object("id", call.ID, "name", call.Name, "arguments", call.Arguments, "result_id", resultID(call),
					"reasoning_id", nil, "reasoning_summary", nil, "reasoning_encrypted_content", nil, "thought_signature", nil))
			}
			list = append(list, object("role", roleAssistant, "content", m.Text, "toolCalls", calls, "replayBlocks", php.List{}, "replayBlocksProvider", nil))
		}
	}

	return php.EncodeFlags(list, false, false)
}

/* ------------------------------------------------- the providers' own forms */

// providerMessages are the messages as the provider reads them (MapsMessages): the
// input of the Responses API, its instructions first, or the Messages API's messages.
func providerMessages(ctx context.Context, provider, instructions string, storeOff bool, messages []chatMessage) (php.List, error) {
	out := php.List{}
	if provider != "anthropic" && filled(instructions) {
		out = append(out, object("role", "system", "content", instructions))
	}
	for _, m := range messages {
		switch m.Role {
		case roleUser:
			files, err := providerFiles(ctx, provider, m.Files)
			if err != nil {
				return nil, err
			}
			content := append(files, object("type", "text", "text", m.Text))
			if provider != "anthropic" {
				content = append(php.List{object("type", "input_text", "text", m.Text)}, files...)
			}
			out = append(out, object("role", roleUser, "content", content))
		case roleTool:
			results := php.List{}
			for _, result := range m.Results {
				call := result.Call
				if provider == "anthropic" {
					call.ResultID = call.ID
				}
				results = append(results, toolResult(provider, call, result.text()))
			}
			if provider == "anthropic" {
				if m.Note != "" {
					results = append(results, object("type", "text", "text", m.Note))
				}
				out = append(out, object("role", roleUser, "content", results))
			} else {
				out = append(out, results...)
				if m.Note != "" {
					out = append(out, object("role", "system", "content", m.Note))
				}
			}
		default:
			if len(m.Replay) > 0 {
				out = append(out, assistantTurn(provider, storeOff, &stepResult{Replay: m.Replay})...)
			} else {
				out = append(out, writtenTurn(provider, m)...)
			}
		}
	}

	return out, nil
}

// writtenTurn is an assistant's message made again from its text and calls.
func writtenTurn(provider string, m chatMessage) php.List {
	out, content := php.List{}, php.List{}
	if provider == "anthropic" {
		if filled(m.Text) {
			content = append(content, object("type", "text", "text", m.Text))
		}
		for _, call := range m.Calls {
			content = append(content, object("type", "tool_use", "id", call.ID, "name", call.Name, "input", argumentsObject(call.Arguments)))
		}
		if len(content) == 0 {
			return nil
		}

		return php.List{object("role", roleAssistant, "content", content)}
	}
	for _, call := range m.Calls {
		item := php.NewObject()
		if call.ResultID != "" {
			item.Set("call_id", call.ResultID)
		}
		item.Set("type", "function_call")
		item.Set("name", call.Name)
		item.Set("arguments", php.EncodeFlags(argumentsObject(call.Arguments), false, false))
		out = append(out, item)
	}
	if filled(m.Text) {
		out = append(out, object("role", roleAssistant, "content", php.List{object("type", "output_text", "text", m.Text)}))
	}

	return out
}

// argumentsObject is `$arguments ?: (object) []`.
func argumentsObject(arguments php.Value) php.Value {
	if empty(arguments) {
		return php.NewObject()
	}

	return arguments
}

// providerFiles are a message's files as each API takes them (MapsAttachments).
func providerFiles(ctx context.Context, provider string, files []chatFile) (php.List, error) {
	parts := php.List{}
	for _, file := range files {
		content, err := storage.Use(sourcesDisk).Get(ctx, file.Path)
		if err != nil {
			return nil, err
		}
		mime, err := finfo.MimeType(ctx, content)
		if err != nil {
			return nil, err
		}
		data := base64.StdEncoding.EncodeToString(content)
		image := file.Kind == localImageType
		switch {
		case provider == "anthropic" && image:
			parts = append(parts, object("type", "image", "source", object("type", "base64", "media_type", mime, "data", data)))
		case provider == "anthropic":
			parts = append(parts, object("type", "document", "source", object("type", "base64", "media_type", "application/pdf", "data", data), "title", file.Name))
		case image:
			parts = append(parts, object("type", "input_image", "image_url", "data:"+mime+";base64,"+data))
		default:
			parts = append(parts, object("type", "input_file", "file_data", "data:"+mime+";base64,"+data, "filename", file.Name))
		}
	}

	return parts, nil
}

/* ----------------------------------------------------------- tools not run */

// answeredCalls are the ids of the calls the messages hold a result for.
func answeredCalls(messages []chatMessage) map[string]bool {
	answered := map[string]bool{}
	for _, m := range messages {
		for _, result := range m.Results {
			answered[result.Call.ID] = true
		}
	}

	return answered
}

// latestTurn is the index of the latest assistant message, or how many there are.
func latestTurn(messages []chatMessage) int {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == roleAssistant {
			return i
		}
	}

	return len(messages)
}

// settled is settleAbandonedToolCalls: a call nobody answered, before bound, is told it
// did not run, as a provider refuses a call with no result.
func settled(messages []chatMessage, bound int) []chatMessage {
	answered := answeredCalls(messages)
	var out []chatMessage
	for i := 0; i < len(messages); i++ {
		m := messages[i]
		out = append(out, m)
		if i >= bound || m.Role != roleAssistant {
			continue
		}
		var results []toolOutcome
		for _, call := range m.Calls {
			if !answered[call.ID] {
				results = append(results, toolOutcome{Call: call, Result: notApproved, Denied: true})
			}
		}
		if len(results) == 0 {
			continue
		}
		if i+1 < len(messages) && messages[i+1].Role == roleTool {
			next := messages[i+1]
			next.Results = append(slices.Clone(next.Results), results...)
			out = append(out, next)
			i++
		} else {
			out = append(out, chatMessage{Role: roleTool, Results: results})
		}
	}

	return out
}

/* ---------------------------------------------------------------- the rows */

// storedTurn is an `agent_conversation_messages` row.
type storedTurn struct {
	ID, Role, Content, Attachments, Steps, Usage, Meta, Status string
}

const storedTurnColumns = `id, role, content, attachments, steps, usage, meta, status from public.agent_conversation_messages`

// storedStep is one step of an assistant's row: its calls as they are written.
type storedStep struct {
	Content   string
	Calls     []*php.Object
	Reasoning string
	Replay    php.List
	Provider  php.List
}

// steps reads the row's steps as decodedSteps does.
func (t *storedTurn) steps() []storedStep {
	var steps []storedStep
	for _, value := range values(decoded(&t.Steps)) {
		step := storedStep{Content: rules.String(lookup(value, "content")), Reasoning: rules.String(lookup(value, "reasoning")),
			Replay: values(lookup(value, "replay_blocks")), Provider: values(lookup(value, "provider_tool_calls"))}
		for _, call := range values(lookup(value, "tool_calls")) {
			if fields, isArray := php.ObjectOf(call); isArray {
				step.Calls = append(step.Calls, fields)
			}
		}
		steps = append(steps, step)
	}

	return steps
}

// values is `array_values($value ?? [])`.
func values(value php.Value) php.List {
	list := php.List{}
	if inside, isArray := php.ObjectOf(value); isArray {
		for _, key := range inside.Keys {
			list = append(list, inside.Values[key])
		}
	}

	return list
}

func encodedSteps(steps []storedStep) string {
	list := php.List{}
	for _, step := range steps {
		calls := php.List{}
		for _, call := range step.Calls {
			calls = append(calls, call)
		}
		replay, provider := step.Replay, step.Provider
		if replay == nil {
			replay = php.List{}
		}
		if provider == nil {
			provider = php.List{}
		}
		list = append(list, object("content", step.Content, "tool_calls", calls, "reasoning", step.Reasoning, "replay_blocks", replay, "provider_tool_calls", provider))
	}

	return php.EncodeFlags(list, false, false)
}

func has(fields *php.Object, key string) bool {
	_, present := fields.Get(key)

	return present
}

// storedCall reads a call of a row.
func storedCall(fields *php.Object) toolCall {
	arguments := fields.Values["arguments"]
	if arguments == nil {
		arguments = php.List{}
	}

	return toolCall{ID: rules.String(fields.Values["id"]), Name: rules.String(fields.Values["name"]), Arguments: arguments, ResultID: rules.String(fields.Values["result_id"])}
}

// waiting is PendingApproval::isPending of a call of a row.
func waiting(call *php.Object) bool { return has(call, "approval_reason") && !has(call, "result") }

// waitingFor are the ids of the row's calls a person has not decided, and gated those
// that ever needed a decision.
func callIDs(steps []storedStep, which func(*php.Object) bool) map[string]bool {
	ids := map[string]bool{}
	for _, step := range steps {
		for _, call := range step.Calls {
			if which(call) {
				ids[rules.String(call.Values["id"])] = true
			}
		}
	}

	return ids
}

// rememberedMessages is getLatestConversationMessages: the conversation's latest rows,
// oldest first, as messages.
func rememberedMessages(ctx context.Context, conversation string, limit int) ([]chatMessage, error) {
	rows, err := db.Select[storedTurn](ctx, `select `+storedTurnColumns+` where conversation_id = ? order by id desc limit ?`, conversation, limit)
	if err != nil {
		return nil, err
	}
	var messages []chatMessage
	for i := len(rows) - 1; i >= 0; i-- {
		row := &rows[i]
		if row.Role == roleUser {
			files, err := storedFiles(row.Attachments)
			if err != nil {
				return nil, err
			}
			messages = append(messages, chatMessage{Role: roleUser, Text: row.Content, Files: files})

			continue
		}
		steps := row.steps()
		pending := callIDs(steps, waiting)
		unfinished := row.Status == statusFailed
		provider := lookup(decoded(&row.Meta), "provider")
		for _, step := range steps {
			var calls []toolCall
			var results []toolOutcome
			for _, fields := range step.Calls {
				call := storedCall(fields)
				answered := has(fields, "result")
				if !unfinished && !answered && !pending[call.ID] {
					continue
				}
				calls = append(calls, call)
				switch {
				case answered:
					results = append(results, toolOutcome{Call: call, Result: fields.Values["result"], Denied: rules.Truthy(fields.Values["denied"]), Failed: rules.Truthy(fields.Values["failed"])})
				case unfinished:
					results = append(results, toolOutcome{Call: call, Result: interruptedCall})
				}
			}
			replay := step.Replay
			if len(calls) != len(step.Calls) {
				replay = nil
			}
			if step.Content != "" || len(calls) > 0 || len(replay) > 0 {
				messages = append(messages, chatMessage{Role: roleAssistant, Text: step.Content, Calls: calls, Replay: replay, ReplayProvider: provider})
			}
			if len(results) > 0 {
				messages = append(messages, chatMessage{Role: roleTool, Results: results})
			}
		}
	}

	return messages, nil
}

// storedFiles reads a message's files; one is kept under `assistant/` on the local
// disk, wherever the disk was when the row was written.
func storedFiles(attachments string) ([]chatFile, error) {
	decodedFiles, _ := php.Decode([]byte(attachments))
	list, isList := decodedFiles.(php.List)
	if !isList {
		return nil, errors.New("Stored conversation attachments must be a JSON array.")
	}
	var files []chatFile
	for _, entry := range list {
		path := rules.String(lookup(entry, "path"))
		if at := strings.LastIndex(path, "/"+sourcesDirectory); at >= 0 {
			path = path[at+1:]
		}
		files = append(files, chatFile{Kind: rules.String(lookup(entry, "type")), Name: rules.String(lookup(entry, "name")), Path: path})
	}

	return files, nil
}

/* --------------------------------------------------------- a turn is stored */

// memory is where one reply is remembered: its conversation, or none yet, and whose.
type memory struct {
	conversation string
	agent        string
	user         int64
}

func (m *memory) now(ctx context.Context) time.Time {
	return date.Now(ctx).UTC().Truncate(time.Second)
}

func (m *memory) touch(ctx context.Context) error {
	_, err := db.Exec(ctx, `update public.agent_conversations set updated_at = ? where id = ?`, m.now(ctx), m.conversation)

	return err
}

func (m *memory) insert(ctx context.Context, role, content, attachments, steps, used, meta, status string) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	now := m.now(ctx)
	if _, err := db.Exec(ctx, `insert into public.agent_conversation_messages (id, conversation_id, participant_type, participant_id, agent, role, content,
			attachments, steps, usage, meta, status, created_at, updated_at) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id.String(), m.conversation, php.User, m.user, m.agent, role, content, attachments, steps, used, meta, status, now, now); err != nil {
		return err
	}

	return nil
}

// open is openTurn: the conversation made when there is none, and what the person said,
// unless the turn only answers an approval.
func (m *memory) open(ctx context.Context, prompt *chatMessage, title string) error {
	if m.conversation == "" {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		now := m.now(ctx)
		if _, err := db.Exec(ctx, `insert into public.agent_conversations (id, participant_type, participant_id, title, created_at, updated_at) values (?, ?, ?, ?, ?, ?)`,
			id.String(), php.User, m.user, limitWords(title, 50), now, now); err != nil {
			return err
		}
		m.conversation = id.String()
	}
	if prompt == nil {
		return nil
	}
	files := php.List{}
	for _, file := range prompt.Files {
		path, err := storage.Use(sourcesDisk).Path(ctx, file.Path)
		if err != nil {
			return err
		}
		files = append(files, object("type", file.Kind, "name", file.Name, "path", path, "mime", nil))
	}
	if err := m.insert(ctx, roleUser, prompt.Text, php.EncodeFlags(files, false, false), "[]", "[]", "[]", statusCompleted); err != nil {
		return err
	}

	return m.touch(ctx)
}

// remember is storeAssistantMessage: the turn the reply took, written on the paused row
// its approval answered or on a new one.
func (m *memory) remember(ctx context.Context, t *turnTaken) error {
	status := statusCompleted
	switch {
	case t.failure != nil:
		status = statusFailed
	case len(t.pending) > 0:
		status = statusPaused
	}
	meta := object("provider", t.provider, "model", t.model, "citations", php.List{})
	if t.failure != nil {
		meta.Set("error", t.failure.Error())
	}
	text := t.text()
	taken := t.stored()
	if t.decisions != nil {
		paused, err := m.pausedRow(ctx, t.decisions)
		if err != nil {
			return err
		}
		if paused != nil {
			return m.resume(ctx, paused, t, meta, text, taken, status)
		}
		called := false
		for _, step := range taken {
			called = called || len(step.Calls) > 0
		}
		if !filled(text) && !called {
			return nil
		}
	}
	if len(taken) == 0 {
		taken = []storedStep{{Content: text}}
	}
	if err := m.insert(ctx, roleAssistant, text, "[]", encodedSteps(taken), php.EncodeFlags(t.usage.array(), false, false), php.EncodeFlags(meta, false, false), status); err != nil {
		return err
	}
	if len(t.pending) == 0 {
		if err := m.forgetReplay(ctx); err != nil {
			return err
		}
	}

	return m.touch(ctx)
}

func (m *memory) turns(ctx context.Context, more string) ([]storedTurn, error) {
	return db.Select[storedTurn](ctx, `select `+storedTurnColumns+` where conversation_id = ? and role = 'assistant' `+more, m.conversation)
}

// pausedRow is the row the decisions answer: the newest paused one that asked for any
// of them, else the newest row when it is paused.
func (m *memory) pausedRow(ctx context.Context, decisions *decisions) (*storedTurn, error) {
	paused, err := m.turns(ctx, `and status = 'paused' order by id desc`)
	if err != nil {
		return nil, err
	}
	for i := range paused {
		for id := range callIDs(paused[i].steps(), func(call *php.Object) bool { return has(call, "approval_reason") }) {
			if decisions.of(id) != nil {
				return &paused[i], nil
			}
		}
	}
	newest, err := m.turns(ctx, `order by id desc limit 1`)
	if err != nil || len(newest) == 0 || newest[0].Status != statusPaused {
		return nil, err
	}

	return &newest[0], nil
}

// resume is resumePausedRow.
func (m *memory) resume(ctx context.Context, paused *storedTurn, t *turnTaken, meta *php.Object, text string, taken []storedStep, status string) error {
	steps := paused.steps()
	before := decoded(&paused.Meta)
	if lookup(before, "provider") != php.Value(t.provider) {
		steps = withoutReplay(steps)
	}
	steps = append(steps, taken...)
	if len(t.pending) == 0 {
		steps = withoutReplay(steps)
	}
	if !filled(text) {
		text = paused.Content
	}
	meta.Set("citations", values(lookup(before, "citations")))
	if _, err := db.Exec(ctx, `update public.agent_conversation_messages set content = ?, steps = ?, usage = ?, meta = ?, status = ?, updated_at = ? where id = ?`,
		text, encodedSteps(steps), php.EncodeFlags(usageOf(decoded(&paused.Usage)).add(t.usage).array(), false, false), php.EncodeFlags(meta, false, false),
		status, m.now(ctx), paused.ID); err != nil {
		return err
	}
	if len(t.pending) == 0 {
		if err := m.forgetReplay(ctx); err != nil {
			return err
		}
	}

	return m.touch(ctx)
}

// usageOf is TextUsage::fromArray.
func usageOf(value php.Value) usage {
	return usage{Input: integer(lookup(value, "input_tokens")), Output: integer(lookup(value, "output_tokens")),
		CacheRead: optionalInteger(lookup(value, "cache_read_input_tokens")), CacheWrite: optionalInteger(lookup(value, "cache_write_input_tokens")),
		Reasoning: optionalInteger(lookup(value, "reasoning_tokens"))}
}

func withoutReplay(steps []storedStep) []storedStep {
	out := slices.Clone(steps)
	for i := range out {
		out[i].Replay = nil
	}

	return out
}

// withoutThinking is Claude's output without its thinking. Claude refuses a thinking block
// when the instructions, tools or earlier messages differ from those it was written under,
// and the instructions tell of the workspace as it is now, which an approval has changed.
func withoutThinking(blocks php.List) php.List {
	return slices.DeleteFunc(slices.Clone(blocks), func(block php.Value) bool {
		kind := lookup(block, "type")

		return kind == "thinking" || kind == "redacted_thinking"
	})
}

// forgetReplay drops the provider's own output from the paused rows: once the
// conversation has moved on it is never sent again.
func (m *memory) forgetReplay(ctx context.Context) error {
	paused, err := db.Select[storedTurn](ctx, `select `+storedTurnColumns+` where conversation_id = ? and status = 'paused'`, m.conversation)
	if err != nil {
		return err
	}
	for i := range paused {
		steps := paused[i].steps()
		if !slices.ContainsFunc(steps, func(step storedStep) bool { return len(step.Replay) > 0 }) {
			continue
		}
		if _, err := db.Exec(ctx, `update public.agent_conversation_messages set steps = ? where id = ?`, encodedSteps(withoutReplay(steps)), paused[i].ID); err != nil {
			return err
		}
	}

	return nil
}

// answerApprovals is storeApprovalResults: what the decided calls answered, on the
// paused row that asked, before the reply goes on.
func (m *memory) answerApprovals(ctx context.Context, results []toolOutcome) error {
	if len(results) == 0 {
		return nil
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		paused, err := m.turns(ctx, `and status = 'paused' order by id desc for update`)
		if err != nil {
			return err
		}
		byID := map[string]toolOutcome{}
		for _, result := range results {
			byID[result.Call.ID] = result
		}
		for i := range paused {
			steps := paused[i].steps()
			matches := false
			for id := range callIDs(steps, waiting) {
				if _, decided := byID[id]; decided {
					matches = true
				}
			}
			if !matches {
				continue
			}
			for _, step := range steps {
				for _, call := range step.Calls {
					result, decided := byID[rules.String(call.Values["id"])]
					if !decided || has(call, "result") {
						continue
					}
					written := result.array()
					for _, key := range []string{"arguments", "result", "denied", "failed"} {
						if value, present := written.Get(key); present {
							call.Set(key, value)
						}
					}
				}
			}
			_, err := db.Exec(ctx, `update public.agent_conversation_messages set steps = ?, updated_at = ? where id = ?`, encodedSteps(steps), m.now(ctx), paused[i].ID)

			return err
		}

		return errors.New("The approval results do not match a paused conversation turn.")
	})
}

// limitWords is `Str::limit($text, $limit, preserveWords: true)`.
func limitWords(text string, limit int) string {
	if php.Width(text) <= limit {
		return text
	}
	value := strings.Trim(lineBreaks.ReplaceAllString(withoutTags(text), " "), " \t\n\r\x00\x0b")
	trimmed := php.Limit(value, limit)
	characters := []rune(value)
	if limit < len(characters) && characters[limit] == ' ' {
		return trimmed + "..."
	}
	if at := strings.LastIndexAny(trimmed, " \t\v\f"); at >= 0 {
		trimmed = trimmed[:at]
	}

	return trimmed + "..."
}

var (
	lineBreaks = regexp.MustCompile(`[\n\r]+`)
	// tags are what strip_tags takes out of ordinary text: comments and anything that
	// opens like a tag, closed or not.
	tags = regexp.MustCompile(`(?s)<!--.*?(?:-->|\z)|<[^\s<>][^>]*(?:>|\z)`)
)

func withoutTags(text string) string { return tags.ReplaceAllString(text, "") }
