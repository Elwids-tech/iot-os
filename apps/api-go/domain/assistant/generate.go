package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/support/php"
	"app/support/settings"
)

// turn is one earlier message of a conversation an agent is given (Laravel AI's
// UserMessage and AssistantMessage).
type turn struct {
	Role, Text string
}

// generation is one structured prompt to a provider, as Laravel AI's agents send it
// with `prompt()`: instructions, the conversation so far, the prompt, the answer's
// schema and the agent's options.
type generation struct {
	Provider, Model, Key string
	Instructions         string
	History              []turn
	Prompt               string
	// Schema is the answer's JSON Schema for each provider, as the gateway writes it.
	Schema    map[string]*php.Object
	MaxTokens int
	// Options are the agent's provider options for each provider (HasProviderOptions).
	Options map[string]*php.Object
	Timeout time.Duration
}

// usage is Laravel AI's TextUsage.
type usage struct {
	Input, Output                    int64
	CacheRead, CacheWrite, Reasoning *int64
	// each is the requests a sum was made of, as each has its own price.
	each []usage
}

// requests are the requests the usage is of.
func (u usage) requests() []usage {
	if len(u.each) > 0 {
		return u.each
	}

	return []usage{u}
}

// array is TextUsage::toArray.
func (u usage) array() *php.Object {
	optional := func(value *int64) php.Value {
		if value == nil {
			return nil
		}

		return php.Int(*value)
	}

	return object("input_tokens", php.Int(u.Input), "output_tokens", php.Int(u.Output),
		"cache_read_input_tokens", optional(u.CacheRead), "cache_write_input_tokens", optional(u.CacheWrite), "reasoning_tokens", optional(u.Reasoning))
}

// generated is what the provider answered: the structured answer and what it used.
type generated struct {
	Structured php.Value
	Usage      usage
}

// generate sends a structured prompt and reads its answer, as Laravel AI's gateways
// do, with the same retry of a short Retry-After and the same failures.
func generate(ctx context.Context, g generation) (*generated, error) {
	config, listed := settings.From(ctx).Assistant.Providers[g.Provider]
	if !listed {
		return nil, &Failure{message: "Provider [" + g.Provider + "] is not supported."}
	}
	name := onDemandName(config, g.Key)
	path, headers := "/responses", http.Header{}
	var body *php.Object
	switch g.Provider {
	case "anthropic":
		path, body = "/messages", anthropicGeneration(g)
		headers.Set("x-api-key", g.Key)
		headers.Set("anthropic-version", "2023-06-01")
		headers.Set("anthropic-beta", "web-fetch-2025-09-10")
	default:
		body = openAIGeneration(config, g)
		headers.Set("Authorization", "Bearer "+g.Key)
	}

	ctx, cancel := context.WithTimeout(ctx, g.Timeout)
	defer cancel()
	var status int
	var answer []byte
	var retryAfter string
	for attempt := 1; ; attempt++ {
		var err error
		status, answer, retryAfter, err = send(ctx, config.URL+path, headers, php.Encode(body))
		if err != nil {
			return nil, &Failure{message: "Could not connect to AI provider [" + name + "]."}
		}
		wait, retries := shortRetry(g.Provider, status, retryAfter)
		if attempt >= 2 || !retries {
			break
		}
		select {
		case <-time.After(time.Duration(wait) * time.Second):
		case <-ctx.Done():
			return nil, &Failure{message: "Could not connect to AI provider [" + name + "]."}
		}
	}

	decoded, _ := php.Decode(answer)
	if status >= 400 {
		return nil, &ProviderError{Failure: Failure{message: statusFailure(g.Provider, name, status, decoded)}, Status: status, Body: decoded}
	}
	if failure := validate(g.Provider, decoded); failure != nil {
		return nil, failure
	}
	if g.Provider == "anthropic" {
		return anthropicAnswer(decoded), nil
	}

	return openAIAnswer(decoded), nil
}

// ProviderError is a provider's refusal with its status: Laravel's RequestException,
// whose response the job logs.
type ProviderError struct {
	Failure
	Status int
	Body   php.Value
}

// statusFailure is the exception a gateway throws for a refused request.
func statusFailure(provider, name string, status int, decoded php.Value) string {
	message, _ := lookup(decoded, "error", "message").(string)
	switch {
	case status == http.StatusTooManyRequests:
		return "Application rate limited by AI provider [" + name + "]."
	case status == http.StatusPaymentRequired:
		return "AI provider [" + name + "] has insufficient credits or quota."
	case slices.Contains(overloaded(provider), status):
		return "AI provider [" + name + "] is overloaded."
	}
	for _, pattern := range creditPatterns(provider) {
		if strings.Contains(strings.ToLower(message), pattern) {
			return "AI provider [" + name + "] has insufficient credits or quota."
		}
	}

	return "HTTP request returned status code " + http.StatusText(status)
}

// openAIGeneration is the Responses API request (BuildsTextRequests): the
// instructions and the conversation as input, the schema as the text format, the
// agent's options over them, then `store` and encrypted reasoning.
func openAIGeneration(config settings.AIProvider, g generation) *php.Object {
	input := php.List{}
	if filled(g.Instructions) {
		input = append(input, object("role", "system", "content", g.Instructions))
	}
	for _, t := range append(slices.Clone(g.History), turn{"user", g.Prompt}) {
		switch {
		case t.Role == "user":
			input = append(input, object("role", "user", "content", php.List{object("type", "input_text", "text", t.Text)}))
		case filled(t.Text):
			input = append(input, object("role", "assistant", "content", php.List{object("type", "output_text", "text", t.Text)}))
		}
	}
	body := object("model", g.Model, "input", input)
	if schema := g.Schema["openai"]; schema != nil {
		body.Set("text", object("format", schema))
	}
	if g.MaxTokens > 0 {
		body.Set("max_output_tokens", php.Int(g.MaxTokens))
	}
	merge(body, g.Options["openai"])
	if stateless(config) {
		body.Set("store", false)
	}
	if reasoningModel(g.Model) {
		include, _ := body.Values["include"].(php.List)
		if !slices.Contains(include, php.Value("reasoning.encrypted_content")) {
			include = append(slices.Clone(include), "reasoning.encrypted_content")
		}
		body.Set("include", include)
	}

	return body
}

// anthropicGeneration is the Messages API request: native structured output, the
// agent's options over it, `output_config` merged.
func anthropicGeneration(g generation) *php.Object {
	messages := php.List{}
	for _, t := range append(slices.Clone(g.History), turn{"user", g.Prompt}) {
		switch {
		case t.Role == "user":
			messages = append(messages, object("role", "user", "content", php.List{object("type", "text", "text", t.Text)}))
		case filled(t.Text):
			messages = append(messages, object("role", "assistant", "content", php.List{object("type", "text", "text", t.Text)}))
		}
	}
	maxTokens := 64000
	if g.MaxTokens > 0 {
		maxTokens = g.MaxTokens
	}
	body := object("model", g.Model, "messages", messages, "max_tokens", php.Int(maxTokens))
	if filled(g.Instructions) {
		body.Set("system", g.Instructions)
	}
	if schema := g.Schema["anthropic"]; schema != nil {
		body.Set("output_config", object("format", object("type", "json_schema", "schema", schema)))
	}
	options := g.Options["anthropic"]
	if options != nil {
		options = clone(options)
		if existing, has := body.Values["output_config"].(*php.Object); has {
			if extra, isObject := options.Values["output_config"].(*php.Object); isObject {
				merged := clone(existing)
				merge(merged, extra)
				options.Set("output_config", merged)
			}
		}
	}
	merge(body, options)

	return body
}

// merge is array_merge of string keys: later values replace, new keys go last.
func merge(into, from *php.Object) {
	if from == nil {
		return
	}
	for _, key := range from.Keys {
		into.Set(key, from.Values[key])
	}
}

// clone copies an object's top level.
func clone(from *php.Object) *php.Object {
	out := php.NewObject()
	merge(out, from)

	return out
}

// openAIAnswer reads a Responses API answer: the last output item's first text, as
// structured output, and its usage.
func openAIAnswer(decoded php.Value) *generated {
	output, _ := lookup(decoded, "output").(php.List)
	text := ""
	if len(output) > 0 {
		if last, isObject := output[len(output)-1].(*php.Object); isObject {
			content, _ := last.Values["content"].(php.List)
			if len(content) > 0 {
				text, _ = lookup(content[0], "text").(string)
			}
		}
	}

	return &generated{Structured: structured(text), Usage: usage{
		Input: integer(lookup(decoded, "usage", "input_tokens")), Output: integer(lookup(decoded, "usage", "output_tokens")),
		CacheRead:  optionalInteger(lookup(decoded, "usage", "input_tokens_details", "cached_tokens")),
		CacheWrite: optionalInteger(lookup(decoded, "usage", "input_tokens_details", "cache_write_tokens")),
		Reasoning:  optionalInteger(lookup(decoded, "usage", "output_tokens_details", "reasoning_tokens")),
	}}
}

// anthropicAnswer reads a Messages API answer: the structured output tool's input, or
// the text blocks as structured output, and its usage with the cache buckets counted
// in the input.
func anthropicAnswer(decoded php.Value) *generated {
	content, _ := lookup(decoded, "content").(php.List)
	var text strings.Builder
	afterTool := false
	var tool php.Value
	for _, block := range content {
		kind, _ := lookup(block, "type").(string)
		switch {
		case kind == "text":
			piece, _ := lookup(block, "text").(string)
			if afterTool && text.Len() > 0 && !strings.HasSuffix(text.String(), "\n") && !strings.HasPrefix(piece, "\n") {
				text.WriteString("\n\n")
			}
			text.WriteString(piece)
			afterTool = false
		case kind == "server_tool_use" || strings.HasSuffix(kind, "_tool_result"):
			afterTool = true
		case kind == "tool_use" && lookup(block, "name") == "output_structured_data" && tool == nil:
			tool = lookup(block, "input")
			if tool == nil {
				tool = php.List{}
			}
		}
	}
	answer := tool
	if empty(answer) && text.Len() > 0 {
		answer = structured(text.String())
	}
	read := optionalInteger(lookup(decoded, "usage", "cache_read_input_tokens"))
	written := optionalInteger(lookup(decoded, "usage", "cache_creation_input_tokens"))
	input := integer(lookup(decoded, "usage", "input_tokens"))
	if read != nil {
		input += *read
	}
	if written != nil {
		input += *written
	}

	return &generated{Structured: answer, Usage: usage{Input: input, Output: integer(lookup(decoded, "usage", "output_tokens")),
		CacheRead: read, CacheWrite: written, Reasoning: optionalInteger(lookup(decoded, "usage", "output_tokens_details", "thinking_tokens"))}}
}

// empty is PHP's empty() of an array.
func empty(value php.Value) bool {
	switch value := value.(type) {
	case nil:
		return true
	case php.List:
		return len(value) == 0
	case *php.Object:
		return len(value.Keys) == 0
	}

	return false
}

func integer(value php.Value) int64 {
	if number, isInt := value.(php.Int); isInt {
		return int64(number)
	}

	return 0
}

func optionalInteger(value php.Value) *int64 {
	if number, isInt := value.(php.Int); isInt {
		n := int64(number)

		return &n
	}

	return nil
}

var codeFence = regexp.MustCompile("(?is)```(?:json)?\\s*(.*?)\\s*```")

// structured is DecodesStructuredOutput::decodeStructuredOutput: the text as JSON,
// else the JSON in its first code fence, else that with quotes inside object keys
// escaped; an empty array when none is an array.
func structured(text string) php.Value {
	trimmed := strings.Trim(text, " \t\n\r\x00\x0b")
	if trimmed == "" {
		return php.List{}
	}
	if value, isArray := arrayJSON(trimmed); isArray {
		return value
	}
	fenced, hasFence := "", false
	if match := codeFence.FindStringSubmatch(trimmed); match != nil {
		fenced, hasFence = strings.Trim(match[1], " \t\n\r\x00\x0b"), true
	}
	if value, isArray := arrayJSON(fenced); isArray {
		return value
	}
	if !hasFence {
		fenced = trimmed
	}
	if value, isArray := arrayJSON(escapeQuotesInObjectKeys(fenced)); isArray {
		return value
	}

	return php.List{}
}

// arrayJSON is `json_decode($text, true)` when it gives an array.
func arrayJSON(text string) (php.Value, bool) {
	if !json.Valid([]byte(text)) {
		return nil, false
	}
	value, decodes := php.Decode([]byte(text))
	if !decodes {
		return nil, false
	}
	switch value.(type) {
	case php.List, *php.Object:
		return value, true
	}

	return nil, false
}

var (
	toQuote     = regexp.MustCompile(`^([^"]*)"`)
	brackets    = regexp.MustCompile(`[{}\[\]]`)
	keyEnd      = regexp.MustCompile(`[{,]\s*$`)
	keyString   = regexp.MustCompile(`(?s)^"((?:\\.|[^\\])*?)"\s*:`)
	valueString = regexp.MustCompile(`(?s)^"((?:\\.|[^"\\])*)"`)
	escapes     = regexp.MustCompile(`(?s)\\.|"`)
)

// escapeQuotesInObjectKeys is DecodesStructuredOutput's repair of keys a model wrote
// with bare quotes inside them.
func escapeQuotesInObjectKeys(text string) string {
	var result strings.Builder
	var containers []string
	offset := 0
	for {
		match := toQuote.FindStringSubmatch(text[offset:])
		if match == nil {
			break
		}
		structure := match[1]
		for _, bracket := range brackets.FindAllString(structure, -1) {
			if bracket == "{" || bracket == "[" {
				containers = append(containers, bracket)
			} else if len(containers) > 0 {
				containers = containers[:len(containers)-1]
			}
		}
		isKey := len(containers) > 0 && containers[len(containers)-1] == "{" && keyEnd.MatchString(structure)
		rest := text[offset+len(structure):]
		var whole, contents string
		if isKey {
			found := keyString.FindStringSubmatchIndex(rest)
			if found == nil {
				break
			}
			// The lookahead `(?=\s*:)` is not part of the match.
			inner := rest[found[2]:found[3]]
			whole = rest[:found[3]+1]
			contents = escapes.ReplaceAllStringFunc(inner, func(token string) string {
				if token == `"` {
					return `\"`
				}

				return token
			})
		} else {
			found := valueString.FindStringSubmatch(rest)
			if found == nil {
				break
			}
			whole, contents = found[0], found[1]
		}
		result.WriteString(structure + `"` + contents + `"`)
		offset += len(structure) + len(whole)
	}

	return result.String() + text[offset:]
}
