package assistant

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"app/support/php"
	"app/support/settings"
)

// One step of a streamed agent with tools (converse runs the steps): one streamed request,
// which sends the conversation with the provider's own output of the steps before and what
// their tools answered. The
// replayed output is the provider's JSON as PHP decoded it and wrote it again, so an
// empty object in it goes back as an empty list, as it does from PHP.

// tool is a tool an agent offers: its definition and what runs it. Handle returns the
// tool's result as text; an error fails the reply.
type tool struct {
	Name, Description string
	Properties        *php.Object
	Required          php.List
	Handle            func(ctx context.Context, arguments php.Value) (string, error)
	// Approval is whether a person decides before each call runs.
	Approval bool
	// Read is the same tool for an agent outside (outsidetools.go), of a tool that only reads
	// and needs no conversation.
	Read reads
}

// streaming is a streamed prompt: the generation, its tools, how many steps it may take,
// and what is told of it as it streams.
type streaming struct {
	generation
	Tools    []tool
	MaxSteps int
	// Step is called when a step's stream starts (StreamStart), Text with each piece of
	// text and the message it belongs to, and Tick between other events; an error any
	// of them returns ends the reply with it.
	Step func() error
	Text func(message, delta string) error
	Tick func() error
}

// StreamError is Laravel AI's StreamErrorException: the provider said in its stream that
// the step failed, or ended it without completing the step.
type StreamError struct {
	Failure
	// Busy is whether the provider said that it could not keep up, not that the request is wrong.
	Busy bool
}

// busyWait is how long a step waits before its second try at a provider that is busy.
const busyWait = 2 * time.Second

// busy are the kinds of failure a provider streams when it is overloaded or broke down.
func busy(kind string) bool {
	return slices.Contains([]string{"server_is_overloaded", "slow_down", "server_error", "overloaded_error", "api_error"}, kind)
}

// maxStepsReached is what a tool call of the last step answers: it is not run.
const maxStepsReached = "The agent reached its maximum number of steps without running this tool call."

// finish reasons, as Laravel AI's FinishReason values.
const (
	finishStop      = "stop"
	finishToolCalls = "tool_calls"
	finishContinue  = "continue"
	finishLength    = "length"
	finishFilter    = "content_filter"
	finishError     = "error"
	finishUnknown   = "unknown"
)

// toolCall is a call a step asked for: its id, the id its result answers, its name and
// its decoded arguments.
type toolCall struct {
	ID, ResultID, Name string
	Arguments          php.Value
}

// stepResult is what one step streamed.
type stepResult struct {
	// Text is all the step's streamed text.
	Text    string
	Calls   []toolCall
	Finish  string
	Usage   usage
	Replay  php.List
	Started bool
	// Reasoning is what the model showed of its thinking. StartModel is the model the
	// stream said it is when it started, and Model the one its answer names.
	Reasoning, StartModel, Model string
}

// streamedBy is the provider a streamed prompt goes to: its settings, the name failures
// give it, the path and the headers of a step.
func streamedBy(ctx context.Context, s streaming) (settings.AIProvider, string, string, http.Header, error) {
	config, listed := settings.From(ctx).Assistant.Providers[s.Provider]
	if !listed {
		return config, "", "", nil, &Failure{message: "Provider [" + s.Provider + "] is not supported."}
	}
	path, headers := "/responses", http.Header{}
	if s.Provider == "anthropic" {
		path = "/messages"
		headers.Set("x-api-key", s.Key)
		headers.Set("anthropic-version", "2023-06-01")
		headers.Set("anthropic-beta", "web-fetch-2025-09-10")
	} else {
		headers.Set("Authorization", "Bearer "+s.Key)
	}

	return config, onDemandName(config, s.Key), path, headers, nil
}

// add is TextUsage::add: the counts summed, an optional count missing only when both are.
func (u usage) add(other usage) usage {
	sum := func(a, b *int64) *int64 {
		if a == nil && b == nil {
			return nil
		}
		var total int64
		if a != nil {
			total += *a
		}
		if b != nil {
			total += *b
		}

		return &total
	}

	return usage{Input: u.Input + other.Input, Output: u.Output + other.Output,
		CacheRead: sum(u.CacheRead, other.CacheRead), CacheWrite: sum(u.CacheWrite, other.CacheWrite), Reasoning: sum(u.Reasoning, other.Reasoning),
		each: append(slices.Clone(u.requests()), other.requests()...)}
}

func toolNamed(tools []tool, name string) *tool {
	for i := range tools {
		if tools[i].Name == name {
			return &tools[i]
		}
	}

	return nil
}

// toolDefinitions are the tools as each API declares them (MapsTools).
func toolDefinitions(provider string, tools []tool) php.List {
	definitions := php.List{}
	for _, t := range tools {
		properties := php.Value(t.Properties)
		if t.Properties == nil || len(t.Properties.Keys) == 0 {
			properties = php.NewObject()
		}
		if provider == "anthropic" {
			definitions = append(definitions, object("name", t.Name, "description", t.Description,
				"input_schema", object("type", "object", "properties", properties, "required", t.Required)))

			continue
		}
		definitions = append(definitions, object("type", "function", "name", t.Name, "description", t.Description, "strict", false,
			"parameters", object("type", "object", "properties", properties, "required", t.Required, "additionalProperties", false)))
	}

	return definitions
}

// openAIStreamBody is the Responses API request of a step: the whole conversation each
// time (the store is off), the tools before the token limit, the agent's options, then
// `store`, encrypted reasoning and `stream`.
func openAIStreamBody(config settings.AIProvider, s streaming, input php.List) *php.Object {
	body := object("model", s.Model, "input", input, "tool_choice", "auto", "tools", toolDefinitions("openai", s.Tools))
	if s.MaxTokens > 0 {
		body.Set("max_output_tokens", php.Int(s.MaxTokens))
	}
	merge(body, s.Options["openai"])
	if stateless(config) {
		body.Set("store", false)
	}
	if reasoningModel(s.Model) {
		include, _ := body.Values["include"].(php.List)
		if !slices.Contains(include, php.Value("reasoning.encrypted_content")) {
			include = append(slices.Clone(include), "reasoning.encrypted_content")
		}
		body.Set("include", include)
	}
	body.Set("stream", true)

	return body
}

// anthropicStreamBody is the Messages API request of a step: the system prompt, the
// tools and `auto` tool choice, the agent's options over them, then `stream`. Two marks
// have the provider keep what it read for the next request, which starts the same way: the
// tools and instructions, and the conversation so far (spec 045, research R2).
func anthropicStreamBody(s streaming, messages php.List) *php.Object {
	maxTokens := 64000
	if s.MaxTokens > 0 {
		maxTokens = s.MaxTokens
	}
	body := object("model", s.Model, "messages", cachedToHere(messages), "max_tokens", php.Int(maxTokens))
	if filled(s.Instructions) {
		body.Set("system", php.List{object("type", "text", "text", s.Instructions, "cache_control", ephemeral())})
	}
	body.Set("tools", toolDefinitions("anthropic", s.Tools))
	body.Set("tool_choice", object("type", "auto"))
	merge(body, s.Options["anthropic"])
	body.Set("stream", true)

	return body
}

func ephemeral() *php.Object { return object("type", "ephemeral") }

// cachedToHere marks the last block of the last message.
func cachedToHere(messages php.List) php.List {
	if len(messages) == 0 {
		return messages
	}
	last, isObject := messages[len(messages)-1].(*php.Object)
	if !isObject {
		return messages
	}
	content, isList := last.Values["content"].(php.List)
	if !isList || len(content) == 0 {
		return messages
	}
	block, isObject := content[len(content)-1].(*php.Object)
	if !isObject {
		return messages
	}
	block, last, content, messages = clone(block), clone(last), slices.Clone(content), slices.Clone(messages)
	block.Set("cache_control", ephemeral())
	content[len(content)-1] = block
	last.Set("content", content)
	messages[len(messages)-1] = last

	return messages
}

// toolResult is a call's result as the next request carries it.
func toolResult(provider string, call toolCall, output string) *php.Object {
	if provider == "anthropic" {
		return object("type", "tool_result", "tool_use_id", call.ResultID, "content", output)
	}

	return object("type", "function_call_output", "call_id", call.ResultID, "output", output)
}

// assistantTurn is what a step said, as the next request replays it: the Responses
// API's output items as they came, or one assistant message of the Messages API's
// content blocks, each tool call's input an object.
func assistantTurn(provider string, storeOff bool, result *stepResult) php.List {
	if provider == "anthropic" {
		blocks := php.List{}
		for _, block := range result.Replay {
			if object, isObject := block.(*php.Object); isObject {
				kind, _ := object.Values["type"].(string)
				if kind == "tool_use" || kind == "server_tool_use" {
					object = clone(object)
					if input, isList := object.Values["input"].(php.List); isList && len(input) == 0 {
						object.Set("input", php.NewObject())
					}
				}
				block = object
			}
			blocks = append(blocks, block)
		}

		return php.List{object("role", "assistant", "content", blocks)}
	}
	if len(result.Replay) == 0 {
		// No output to replay: the step's text, as an assistant message.
		if result.Text == "" {
			return nil
		}

		return php.List{object("role", "assistant", "content", php.List{object("type", "output_text", "text", result.Text)})}
	}
	items := php.List{}
	for _, item := range result.Replay {
		// With the store off a file search's call cannot be resolved by its id.
		if storeOff && lookup(item, "type") == "file_search_call" {
			continue
		}
		items = append(items, item)
	}

	return items
}

// streamStep sends one step and reads its stream. A step the provider was too busy to finish
// is sent once more, unless some of its text was already passed on: the person has read that.
func streamStep(ctx context.Context, s streaming, name, url string, headers http.Header, body *php.Object) (*stepResult, error) {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	encoded := php.Encode(body)
	said := false
	if text := s.Text; text != nil {
		s.Text = func(message, delta string) error {
			said = true

			return text(message, delta)
		}
	}
	result, err := streamOnce(ctx, s, name, url, headers, encoded)
	var failure *StreamError
	if said || !errors.As(err, &failure) || !failure.Busy {
		return result, err
	}
	slog.InfoContext(ctx, "The AI provider was busy: the step is sent once more.", "provider", s.Provider, "error", err.Error())
	select {
	case <-time.After(busyWait):
	case <-ctx.Done():
		return nil, err
	}

	return streamOnce(ctx, s, name, url, headers, encoded)
}

// streamOnce sends a step and reads its stream, trying a short Retry-After once.
func streamOnce(ctx context.Context, s streaming, name, url string, headers http.Header, encoded []byte) (*stepResult, error) {
	var response *http.Response
	for attempt := 1; ; attempt++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(encoded))
		if err != nil {
			return nil, err
		}
		request.Header = headers.Clone()
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("User-Agent", "GuzzleHttp/8")
		response, err = client.Do(request)
		if err != nil {
			return nil, &Failure{message: "Could not connect to AI provider [" + name + "]."}
		}
		if response.StatusCode < 400 {
			break
		}
		wait, retries := shortRetry(s.Provider, response.StatusCode, response.Header.Get("Retry-After"))
		if attempt >= 2 || !retries {
			answer, _ := io.ReadAll(io.LimitReader(response.Body, 8<<20))
			response.Body.Close()
			decoded, _ := php.Decode(answer)

			return nil, &ProviderError{Failure: Failure{message: statusFailure(s.Provider, name, response.StatusCode, decoded)}, Status: response.StatusCode, Body: decoded}
		}
		response.Body.Close()
		select {
		case <-time.After(time.Duration(wait) * time.Second):
		case <-ctx.Done():
			return nil, &Failure{message: "Could not connect to AI provider [" + name + "]."}
		}
	}
	defer response.Body.Close()

	var reader streamReader
	if s.Provider == "anthropic" {
		reader = &anthropicStream{s: s}
	} else {
		reader = &openAIStream{s: s}
	}
	err := serverSentEvents(response.Body, func(data php.Value) error { return reader.read(data) })
	if err != nil {
		var failure *StreamError
		if errors.As(err, &failure) || ctx.Err() == nil {
			return nil, err
		}

		return nil, &Failure{message: "Could not connect to AI provider [" + name + "]."}
	}

	return reader.result()
}

// streamReader reads one provider's events of a step.
type streamReader interface {
	read(data php.Value) error
	result() (*stepResult, error)
}

// errStreamDone ends the reading at `[DONE]`.
var errStreamDone = errors.New("done")

// serverSentEvents is ParsesServerSentEvents: each `data:` line's JSON, in order; a line
// that is not JSON is skipped, and `[DONE]` ends the stream.
func serverSentEvents(body io.Reader, each func(data php.Value) error) error {
	reader := bufio.NewReaderSize(body, 64<<10)
	for {
		line, readErr := reader.ReadString('\n')
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimSpace(line[len("data:"):])
			if payload == "[DONE]" {
				return nil
			}
			if data, ok := php.Decode([]byte(payload)); ok && data != nil {
				if err := each(data); err != nil {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

// decodedArguments is `json_decode($arguments ?: '{}', true) ?? []`; arguments that are
// JSON but no array fail the reply, as PHP's typed ToolCall does.
func decodedArguments(text string) (php.Value, error) {
	if text == "" {
		return php.List{}, nil
	}
	decoded, ok := php.Decode([]byte(text))
	if !ok || decoded == nil {
		return php.List{}, nil
	}
	switch decoded.(type) {
	case php.List, *php.Object:
		return decoded, nil
	}

	return nil, errors.New("a tool call's arguments are not an object")
}

// stringOf is `(string) ($value ?? ”)` of text.
func stringOf(value php.Value) string {
	text, _ := value.(string)

	return text
}

// openAIStream reads a Responses API stream (HandlesTextGeneration::processTextStream).
type openAIStream struct {
	s           streaming
	started     bool
	text        string
	textStarted bool
	message     int
	pending     []*pendingCall
	calls       []toolCall
	response    php.Value
	completed   bool
	startModel  string
	reasoning   thoughts
}

// thoughts are the reasoning a step streamed, a block at a time (joinReasoning).
type thoughts struct {
	blocks []string
	ended  bool
}

func (t *thoughts) add(delta string) {
	if delta == "" {
		return
	}
	if len(t.blocks) == 0 || t.ended {
		t.blocks = append(t.blocks, "")
		t.ended = false
	}
	t.blocks[len(t.blocks)-1] += delta
}

func (t *thoughts) text() string {
	var shown []string
	for _, block := range t.blocks {
		if strings.Trim(block, " \t\n\r\x00\x0b") != "" {
			shown = append(shown, block)
		}
	}

	return strings.Join(shown, "\n\n")
}

// modelOr is the model a provider names, or the one asked for.
func modelOr(named php.Value, asked string) string {
	if model, isText := named.(string); isText {
		return model
	}

	return asked
}

type pendingCall struct {
	Index                       int64
	ID, CallID, Name, Arguments php.Value
	Text                        string
}

func (o *openAIStream) read(data php.Value) error {
	kind := stringOf(lookup(data, "type"))
	switch {
	case kind == "error" || kind == "response.failed":
		failed := lookup(data, "response", "error")
		if failed == nil {
			failed = lookup(data, "error")
		}
		if failed == nil {
			failed = data
		}
		message, isText := lookup(failed, "message").(string)
		if !isText {
			message = "Unknown error"
		}

		return &StreamError{Failure{message: message}, busy(stringOf(lookup(failed, "code"))) || busy(stringOf(lookup(failed, "type")))}
	case kind == "response.created":
		if !o.started {
			o.started = true
			o.startModel = modelOr(lookup(data, "response", "model"), o.s.Model)
			if o.s.Step != nil {
				return o.s.Step()
			}
		}

		return nil
	case kind == "response.output_text.delta":
		delta := stringOf(lookup(data, "delta"))
		o.text += delta
		if delta == "" {
			return nil
		}
		o.textStarted = true
		if o.s.Text != nil {
			return o.s.Text(messageKey(o.message), delta)
		}

		return nil
	case kind == "response.output_text.done" && o.textStarted:
		o.textStarted = false
		o.message++

		return nil
	case kind == "response.reasoning_summary_text.delta" || kind == "response.reasoning_text.delta":
		o.reasoning.add(stringOf(lookup(data, "delta")))

		return nil
	case kind == "response.output_item.done" && lookup(data, "item", "type") == "reasoning":
		o.reasoning.ended = true

		return nil
	case kind == "response.output_item.added" && lookup(data, "item", "type") == "function_call":
		index := int64(len(o.pending))
		if given := lookup(data, "output_index"); given != nil {
			index = integer(given)
		}
		call := &pendingCall{Index: index, ID: lookup(data, "item", "id"), CallID: lookup(data, "item", "call_id"), Name: lookup(data, "item", "name")}
		for i, existing := range o.pending {
			if existing.Index == index {
				o.pending[i] = call

				return o.tick()
			}
		}
		o.pending = append(o.pending, call)

		return o.tick()
	case kind == "response.function_call_arguments.delta":
		for _, call := range o.pending {
			if call.ID == lookup(data, "item_id") {
				call.Text += stringOf(lookup(data, "delta"))

				break
			}
		}

		return nil
	case kind == "response.function_call_arguments.done":
		for _, call := range o.pending {
			if call.ID != lookup(data, "item_id") {
				continue
			}
			if arguments := stringOf(lookup(data, "arguments")); arguments != "" {
				call.Text = arguments
			}
			arguments, err := decodedArguments(call.Text)
			if err != nil {
				return err
			}
			resultID, _ := call.CallID.(string)
			id, _ := call.ID.(string)
			name, _ := call.Name.(string)
			o.calls = append(o.calls, toolCall{ID: id, ResultID: resultID, Name: name, Arguments: arguments})

			return o.tick()
		}

		return nil
	case kind == "response.completed" || kind == "response.incomplete":
		o.response = lookup(data, "response")
		o.completed = true
	}

	return nil
}

func (o *openAIStream) tick() error {
	if o.s.Tick != nil {
		return o.s.Tick()
	}

	return nil
}

func (o *openAIStream) result() (*stepResult, error) {
	if !o.completed || empty(o.response) {
		return nil, &StreamError{Failure: Failure{message: "The provider ended the stream without completing the step."}}
	}
	output, _ := lookup(o.response, "output").(php.List)
	replay := php.List{}
	for _, item := range output {
		switch item.(type) {
		case php.List, *php.Object:
			replay = append(replay, item)
		}
	}

	return &stepResult{Text: o.text, Calls: o.calls, Finish: openAIFinish(o.response), Started: o.started, Replay: replay,
		Reasoning: o.reasoning.text(), StartModel: o.startModel, Model: modelOr(lookup(o.response, "model"), o.s.Model), Usage: usage{
			Input: integer(lookup(o.response, "usage", "input_tokens")), Output: integer(lookup(o.response, "usage", "output_tokens")),
			CacheRead:  optionalInteger(lookup(o.response, "usage", "input_tokens_details", "cached_tokens")),
			CacheWrite: optionalInteger(lookup(o.response, "usage", "input_tokens_details", "cache_write_tokens")),
			Reasoning:  optionalInteger(lookup(o.response, "usage", "output_tokens_details", "reasoning_tokens")),
		}}, nil
}

// openAIFinish is ParsesTextResponses::extractFinishReason: from the response's status,
// else its last output item's.
func openAIFinish(response php.Value) string {
	if lookup(response, "status") == "incomplete" {
		switch lookup(response, "incomplete_details", "reason") {
		case "max_output_tokens":
			return finishLength
		case "content_filter":
			return finishFilter
		}

		return finishUnknown
	}
	var last php.Value
	if output, isList := lookup(response, "output").(php.List); isList && len(output) > 0 {
		last = output[len(output)-1]
	}
	status := lookup(last, "status")
	if status == nil {
		status = lookup(response, "status")
	}
	kind := stringOf(lookup(last, "type"))
	switch status {
	case "incomplete":
		return finishLength
	case "failed":
		return finishError
	case "completed":
		switch {
		case kind == "function_call":
			return finishToolCalls
		case kind == "message":
			return finishStop
		case strings.HasSuffix(kind, "_call"):
			return finishToolCalls
		}
	}

	return finishUnknown
}

// anthropicStream reads a Messages API stream (HandlesTextStreaming).
type anthropicStream struct {
	s          streaming
	started    bool
	startUsage *php.Object
	usage      *usage
	stop       string
	blocks     []*anthropicBlock
	current    *anthropicBlock
	pending    []*pendingCall
	calls      []toolCall
	text       string
	thinking   string
	signature  string
	// afterTool and lastText put a paragraph break between text before and after a
	// server tool's block, as the stream reports the step as one message.
	afterTool bool
	lastText  string
	// said is all the step's text as it was streamed.
	said       string
	startModel string
	reasoning  thoughts
}

// anthropicBlock is a content block kept for the replay, by its index.
type anthropicBlock struct {
	Index php.Value
	Block *php.Object
	Kind  string
}

func (a *anthropicStream) block(index php.Value) *anthropicBlock {
	for _, block := range a.blocks {
		if block.Index == index {
			return block
		}
	}

	return nil
}

func (a *anthropicStream) read(data php.Value) error {
	kind := stringOf(lookup(data, "type"))
	switch kind {
	case "error":
		message, isText := lookup(data, "error", "message").(string)
		if !isText {
			message = "Unknown error"
		}

		return &StreamError{Failure{message: message}, busy(stringOf(lookup(data, "error", "type")))}
	case "message_start":
		if a.started {
			return nil
		}
		a.started = true
		a.startModel = modelOr(lookup(data, "message", "model"), a.s.Model)
		a.startUsage, _ = php.ObjectOf(lookup(data, "message", "usage"))
		if a.s.Step != nil {
			return a.s.Step()
		}
	case "content_block_start":
		started := lookup(data, "content_block")
		blockKind := stringOf(lookup(started, "type"))
		index := lookup(data, "index")
		if index == nil {
			index = php.Int(int64(len(a.blocks)))
		}
		a.current = &anthropicBlock{Index: index, Kind: blockKind}
		if blockKind == "server_tool_use" || strings.HasSuffix(blockKind, "_tool_result") {
			a.afterTool = true
		}
		switch blockKind {
		case "text":
			a.text = ""
		case "thinking":
			a.thinking, a.signature = "", ""
			a.reasoning.ended = true
		case "tool_use":
			a.pending = append(a.pending, &pendingCall{ID: lookup(started, "id"), Name: lookup(started, "name")})
		}
		if started != nil {
			object, isObject := php.ObjectOf(started)
			if !isObject {
				object = php.NewObject()
			}
			if existing := a.block(index); existing != nil {
				existing.Block, existing.Kind = object, blockKind
				a.current = existing
			} else {
				a.current.Block = object
				a.blocks = append(a.blocks, a.current)
			}
		}

		return a.tick()
	case "content_block_delta":
		currentKind := ""
		if a.current != nil {
			currentKind = a.current.Kind
		}
		switch stringOf(lookup(data, "delta", "type")) {
		case "text_delta":
			delta := stringOf(lookup(data, "delta", "text"))
			if delta == "" {
				return nil
			}
			separator := ""
			if a.afterTool && a.lastText != "" && !strings.HasSuffix(a.lastText, "\n") && !strings.HasPrefix(delta, "\n") {
				separator = "\n\n"
			}
			a.afterTool, a.lastText = false, delta
			a.text += delta
			a.said += separator + delta
			if a.s.Text != nil {
				return a.s.Text(messageKey(0), separator+delta)
			}
		case "thinking_delta":
			a.thinking += stringOf(lookup(data, "delta", "thinking"))
			a.reasoning.add(stringOf(lookup(data, "delta", "thinking")))
		case "signature_delta":
			a.signature += stringOf(lookup(data, "delta", "signature"))
		case "input_json_delta":
			if currentKind == "tool_use" && len(a.pending) > 0 {
				a.pending[len(a.pending)-1].Text += stringOf(lookup(data, "delta", "partial_json"))
			}
		}

		return nil
	case "content_block_stop":
		if a.current == nil {
			return nil
		}
		current := a.current
		a.current = nil
		switch current.Kind {
		case "text":
			if current.Block != nil {
				current.Block.Set("text", a.text)
			}
		case "thinking":
			if current.Block != nil {
				current.Block.Set("thinking", a.thinking)
				current.Block.Set("signature", a.signature)
			}
		case "tool_use":
			if len(a.pending) == 0 {
				return nil
			}
			call := a.pending[len(a.pending)-1]
			arguments, err := decodedArguments(call.Text)
			if err != nil {
				return err
			}
			// `$data['index'] ?? $currentToolIndex`: the block the stop names.
			index := lookup(data, "index")
			if index == nil {
				index = php.Int(int64(len(a.pending) - 1))
			}
			if block := a.block(index); block != nil && block.Block != nil {
				block.Block.Set("input", arguments)
			}
			id, _ := call.ID.(string)
			name, _ := call.Name.(string)
			a.calls = append(a.calls, toolCall{ID: id, ResultID: id, Name: name, Arguments: arguments})

			return a.tick()
		}

		return a.tick()
	case "message_delta":
		a.stop = stringOf(lookup(data, "delta", "stop_reason"))
		merged := php.NewObject()
		if a.startUsage != nil {
			merge(merged, a.startUsage)
		}
		if extra, isObject := php.ObjectOf(lookup(data, "usage")); isObject {
			merge(merged, extra)
		}
		read := optionalInteger(merged.Values["cache_read_input_tokens"])
		written := optionalInteger(merged.Values["cache_creation_input_tokens"])
		input := integer(merged.Values["input_tokens"])
		if read != nil {
			input += *read
		}
		if written != nil {
			input += *written
		}
		a.usage = &usage{Input: input, Output: integer(merged.Values["output_tokens"]), CacheRead: read, CacheWrite: written,
			Reasoning: optionalInteger(lookup(merged, "output_tokens_details", "thinking_tokens"))}
	}

	return nil
}

func (a *anthropicStream) tick() error {
	if a.s.Tick != nil {
		return a.s.Tick()
	}

	return nil
}

func (a *anthropicStream) result() (*stepResult, error) {
	replay := php.List{}
	for _, block := range a.blocks {
		if block.Block != nil {
			replay = append(replay, block.Block)
		}
	}
	spent := usage{}
	if a.usage != nil {
		spent = *a.usage
	}

	return &stepResult{Text: a.said, Calls: a.calls, Finish: anthropicFinish(a.stop), Usage: spent, Replay: replay, Started: a.started,
		Reasoning: a.reasoning.text(), StartModel: a.startModel, Model: a.s.Model}, nil
}

// anthropicFinish maps a stop reason to Laravel AI's finish reason.
func anthropicFinish(stop string) string {
	switch stop {
	case "end_turn", "stop_sequence":
		return finishStop
	case "tool_use":
		return finishToolCalls
	case "pause_turn":
		return finishContinue
	case "max_tokens", "model_context_window_exceeded":
		return finishLength
	case "refusal":
		return finishFilter
	}

	return finishUnknown
}

// messageKey names a step's message for AssistantReply.
func messageKey(n int) string { return string(rune('a'+n%26)) + strings.Repeat("+", n/26) }
