package assistant

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/support/php"
	"app/support/settings"
)

// Request is one prompt to a provider, as Laravel AI's agent()->prompt() sends it.
type Request struct {
	Provider, Model, Key string
	Instructions, Prompt string
	Timeout              time.Duration
}

// Failure is a prompt that did not get an answer, with the message the PHP
// application's exception carries.
type Failure struct{ message string }

func (f *Failure) Error() string { return f.message }

// client sends the providers' requests; tests replace it.
var client = &http.Client{}

// Prompt sends one prompt and reports whether the provider answered, as Laravel AI's
// gateways do: the same request body, the same retries of a short Retry-After, and
// the same exception messages.
func Prompt(ctx context.Context, request Request) *Failure {
	config, listed := settings.From(ctx).Assistant.Providers[request.Provider]
	if !listed {
		return &Failure{message: "Provider [" + request.Provider + "] is not supported."}
	}
	name := onDemandName(config, request.Key)
	path, body, headers := "/responses", []byte(nil), http.Header{}
	switch request.Provider {
	case "anthropic":
		path, body = "/messages", anthropicBody(request)
		headers.Set("x-api-key", request.Key)
		headers.Set("anthropic-version", "2023-06-01")
		headers.Set("anthropic-beta", "web-fetch-2025-09-10")
	default:
		body = openAIBody(ctx, request)
		headers.Set("Authorization", "Bearer "+request.Key)
	}

	ctx, cancel := context.WithTimeout(ctx, request.Timeout)
	defer cancel()
	var status int
	var answer []byte
	var retryAfter string
	// retry(2, ...): a second try only after a short Retry-After of a rate limit or an overload.
	for attempt := 1; ; attempt++ {
		var err error
		status, answer, retryAfter, err = send(ctx, config.URL+path, headers, body)
		if err != nil {
			return &Failure{message: "Could not connect to AI provider [" + name + "]."}
		}
		wait, retries := shortRetry(request.Provider, status, retryAfter)
		if attempt >= 2 || !retries {
			break
		}
		select {
		case <-time.After(time.Duration(wait) * time.Second):
		case <-ctx.Done():
			return &Failure{message: "Could not connect to AI provider [" + name + "]."}
		}
	}

	decoded, _ := php.Decode(answer)
	if status >= 400 {
		message, _ := lookup(decoded, "error", "message").(string)
		switch {
		case status == http.StatusTooManyRequests:
			return &Failure{message: "Application rate limited by AI provider [" + name + "]."}
		case status == http.StatusPaymentRequired:
			return &Failure{message: "AI provider [" + name + "] has insufficient credits or quota."}
		case slices.Contains(overloaded(request.Provider), status):
			return &Failure{message: "AI provider [" + name + "] is overloaded."}
		}
		for _, pattern := range creditPatterns(request.Provider) {
			if strings.Contains(strings.ToLower(message), pattern) {
				return &Failure{message: "AI provider [" + name + "] has insufficient credits or quota."}
			}
		}
		// AssistantSettings::test: the provider's error.message, else the status's reason.
		if text, isText := errorMessage(decoded); isText {
			return &Failure{message: text}
		}

		return &Failure{message: http.StatusText(status)}
	}

	return validate(request.Provider, decoded)
}

// errorMessage is `$response->json('error.message')` as text, when there is one.
func errorMessage(decoded php.Value) (string, bool) {
	switch value := lookup(decoded, "error", "message").(type) {
	case nil:
		return "", false
	case string:
		return value, true
	case bool:
		if value {
			return "1", true
		}

		return "", true
	case php.Int:
		return strconv.FormatInt(int64(value), 10), true
	case php.Float:
		return php.FormatFloat(float64(value)), true
	}

	return "Array", true
}

// validate is the gateways' validateTextResponse.
func validate(provider string, decoded php.Value) *Failure {
	// `! $data`: nothing, or an empty array.
	object, isObject := decoded.(*php.Object)
	list, isList := decoded.(php.List)
	empty := decoded == nil || (isObject && len(object.Keys) == 0) || (isList && len(list) == 0)
	text := func(value php.Value, fallback string) string {
		if text, isText := value.(string); isText {
			return text
		}

		return fallback
	}
	if provider == "anthropic" {
		if empty || lookup(decoded, "type") == "error" {
			return &Failure{message: fmt.Sprintf("Anthropic Error: [%s] %s", text(lookup(decoded, "error", "type"), "unknown"),
				text(lookup(decoded, "error", "message"), "Unknown Anthropic error."))}
		}

		return nil
	}
	if _, hasError := objectKey(decoded, "error"); empty || hasError && lookup(decoded, "error") != nil {
		return &Failure{message: fmt.Sprintf("OpenAI Error: [%s] %s", text(lookup(decoded, "error", "type"), "unknown"),
			text(lookup(decoded, "error", "message"), "Unknown OpenAI error."))}
	}
	if lookup(decoded, "status") == "failed" {
		return &Failure{message: fmt.Sprintf("OpenAI Error: [%s] %s", text(lookup(decoded, "error", "code"), "unknown"),
			text(lookup(decoded, "error", "message"), "The response failed without an error message."))}
	}

	return nil
}

func objectKey(value php.Value, key string) (php.Value, bool) {
	if list, isList := value.(php.List); isList {
		index, err := strconv.Atoi(key)
		if err != nil || index < 0 || index >= len(list) || strconv.Itoa(index) != key {
			return nil, false
		}

		return list[index], true
	}
	object, isObject := value.(*php.Object)
	if !isObject {
		return nil, false
	}

	return object.Get(key)
}

// lookup is data_get through arrays, lists or not.
func lookup(value php.Value, path ...string) php.Value {
	for _, key := range path {
		found, has := objectKey(value, key)
		if !has {
			return nil
		}
		value = found
	}

	return value
}

func send(ctx context.Context, url string, headers http.Header, body []byte) (int, []byte, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, "", err
	}
	request.Header = headers.Clone()
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "GuzzleHttp/7")
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, "", err
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return 0, nil, "", err
	}

	return response.StatusCode, answer, response.Header.Get("Retry-After"), nil
}

// shortRetry is the gateways' retryAfterSeconds: a rate limit or an overload that asks
// to wait at most ten seconds is tried again after that wait.
func shortRetry(provider string, status int, retryAfter string) (int, bool) {
	if status != http.StatusTooManyRequests && !slices.Contains(overloaded(provider), status) {
		return 0, false
	}
	if retryAfter == "" || strings.Trim(retryAfter, "0123456789") != "" {
		return 0, false
	}
	seconds, err := strconv.Atoi(retryAfter)
	if err != nil || seconds > 10 {
		return 0, false
	}

	return seconds, true
}

// overloaded are the statuses a provider is transiently unavailable with.
func overloaded(provider string) []int {
	if provider == "anthropic" {
		return []int{529, 502, 503, 504, 520, 522, 524}
	}

	return []int{502, 503, 504, 520, 522, 524}
}

// creditPatterns are the words an Anthropic error says an account is out of credit with.
func creditPatterns(provider string) []string {
	if provider == "anthropic" {
		return []string{"credit balance", "insufficient", "quota exceeded", "exceeded your current quota", "billing", "usage limit"}
	}

	return nil
}

// onDemandName is the name Laravel AI gives a provider AssistantProvider::textProvider
// builds: `ondemand_` and the MD5 of its configuration as json_encode writes it.
func onDemandName(config settings.AIProvider, key string) string {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, entry := range config.Config {
		if i > 0 {
			out.WriteByte(',')
		}
		value := entry.Value
		if entry.Name == "key" {
			value = key
		}
		out.WriteString(phpString(entry.Name))
		out.WriteByte(':')
		switch value := value.(type) {
		case string:
			out.WriteString(phpString(value))
		case nil:
			out.WriteString("null")
		case bool:
			out.WriteString(strconv.FormatBool(value))
		}
	}
	out.WriteByte('}')
	sum := md5.Sum(out.Bytes())

	return "ondemand_" + hex.EncodeToString(sum[:])
}

// phpString is json_encode of text: `/` and characters outside ASCII escaped.
func phpString(text string) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(text)
	var out strings.Builder
	for _, r := range strings.TrimSuffix(buffer.String(), "\n") {
		switch {
		case r == '/':
			out.WriteString(`\/`)
		case r > 0x7f && r <= 0xffff:
			fmt.Fprintf(&out, `\u%04x`, r)
		case r > 0xffff:
			r -= 0x10000
			fmt.Fprintf(&out, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
		default:
			out.WriteRune(r)
		}
	}

	return out.String()
}

// openAIBody is the Responses API request of one prompt with instructions: stateless
// (`store` false in config/ai.php), so stored-only items stay out, and a reasoning
// model's encrypted reasoning is asked for.
func openAIBody(ctx context.Context, request Request) []byte {
	input := php.List{}
	if filled(request.Instructions) {
		input = append(input, object("role", "system", "content", request.Instructions))
	}
	input = append(input, object("role", "user", "content", php.List{object("type", "input_text", "text", request.Prompt)}))
	body := object("model", request.Model, "input", input)
	if stateless(settings.From(ctx).Assistant.Providers["openai"]) {
		body.Set("store", false)
	}
	if reasoningModel(request.Model) {
		body.Set("include", php.List{"reasoning.encrypted_content"})
	}

	return php.Encode(body)
}

// stateless is whether OpenAI keeps no responses: `store` is false.
func stateless(config settings.AIProvider) bool {
	for _, entry := range config.Config {
		if entry.Name != "store" {
			continue
		}
		switch value := entry.Value.(type) {
		case bool:
			return !value
		case string:
			// filter_var(..., FILTER_VALIDATE_BOOL, FILTER_NULL_ON_FAILURE) === false
			switch strings.ToLower(strings.TrimSpace(value)) {
			case "0", "false", "off", "no", "":
				return true
			}
		}

		return false
	}

	return false
}

// reasoningModel is a model that returns encrypted reasoning.
func reasoningModel(model string) bool {
	return (strings.HasPrefix(model, "gpt-5") && !strings.HasPrefix(model, "gpt-5-chat")) ||
		strings.HasPrefix(model, "gpt-6") || strings.HasPrefix(model, "o4-mini") || strings.HasPrefix(model, "o3") || strings.HasPrefix(model, "o1")
}

// anthropicBody is the Messages API request of one prompt with instructions.
func anthropicBody(request Request) []byte {
	body := object("model", request.Model,
		"messages", php.List{object("role", "user", "content", php.List{object("type", "text", "text", request.Prompt)})},
		"max_tokens", 64000)
	if filled(request.Instructions) {
		body.Set("system", request.Instructions)
	}

	return php.Encode(body)
}
