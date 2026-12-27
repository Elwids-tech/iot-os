package feature_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.laravel.com/laraveltest"

	"app/domain/assistant"
	"app/tests"
)

// said is one step a provider answers with: text, and the tools it calls.
type said struct {
	text  string
	calls []called
	// thinks starts the answer with a thinking block, as Claude's.
	thinks bool
	// in and out are the tokens, read and write those of the input the provider kept.
	in, out, read, write int
	// broken ends the answer, after its text, with a failure of this kind.
	broken string
	// first runs before the answer is sent.
	first func()
}

type called struct {
	name string
	with map[string]any
}

// scripted is a provider that answers what a test gives it, in either provider's stream,
// and keeps what it was asked. It is the device runtime too, for captures.
type scripted struct {
	t        *testing.T
	client   *laraveltest.Client
	steps    []said
	asked    []map[string]any
	raw      []string
	captures map[string]string
	// runtime is what the device runtime answers a path with, and read each path it was asked for.
	runtime map[string]string
	read    []string
	// reading answers a path by its query, where runtime has nothing for it.
	reading func(path string, q url.Values) any
	mu      sync.Mutex
}

func (s *scripted) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if capture, isCapture := strings.CutPrefix(r.URL.Path, "/internal/telemetry/captures/"); isCapture {
		w.Header().Set("Content-Type", "application/json")
		if s.captures[capture+" "+r.URL.Query().Get("organization_uuid")] == "" {
			// As the runtime says it of any capture it does not hold for the organization.
			w.WriteHeader(http.StatusUnprocessableEntity)
			io.WriteString(w, `{"message":"Capture not found or expired."}`)

			return
		}
		io.WriteString(w, s.captures[capture+" "+r.URL.Query().Get("organization_uuid")])

		return
	}
	if strings.HasPrefix(r.URL.Path, "/internal/dag/timeline") {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"message":"Evaluation is unavailable or outside retention"}`)

		return
	}
	if strings.HasPrefix(r.URL.Path, "/internal/") {
		// Several readings are read side by side.
		s.mu.Lock()
		defer s.mu.Unlock()
		s.read = append(s.read, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if answer, given := s.runtime[r.URL.Path]; given {
			io.WriteString(w, answer)
		} else if s.reading != nil {
			_ = json.NewEncoder(w).Encode(s.reading(r.URL.Path, r.URL.Query()))
		} else {
			io.WriteString(w, `{"data":[]}`)
		}

		return
	}
	body, _ := io.ReadAll(r.Body)
	var asked map[string]any
	if err := json.Unmarshal(body, &asked); err != nil {
		s.t.Errorf("the provider was sent %s", body)
	}
	s.asked, s.raw = append(s.asked, asked), append(s.raw, string(body))
	if len(s.steps) == 0 {
		s.t.Errorf("the provider was asked once more: %s", body)
		w.WriteHeader(http.StatusInternalServerError)

		return
	}
	if thought := thoughtUnder(asked); strings.Contains(r.URL.Path, "anthropic") && slices.ContainsFunc(thoughts(asked["messages"]), func(each string) bool { return each != thought }) {
		// Claude's answer to thinking that was written under other instructions or tools.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid signature in thinking block."}}`)

		return
	}
	step := s.steps[0]
	s.steps = s.steps[1:]
	if step.first != nil {
		step.first()
	}
	w.Header().Set("Content-Type", "text/event-stream")
	event := func(kind string, data map[string]any) {
		data["type"] = kind
		encoded, _ := json.Marshal(data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, encoded)
	}
	n := len(s.asked)
	if strings.Contains(r.URL.Path, "anthropic") {
		event("message_start", map[string]any{"message": map[string]any{"id": fmt.Sprint("msg_", n), "type": "message", "role": "assistant", "model": asked["model"], "content": []any{},
			"usage": map[string]any{"input_tokens": step.in, "cache_creation_input_tokens": step.write, "cache_read_input_tokens": step.read, "output_tokens": 1}}})
		at := 0
		if step.thinks {
			event("content_block_start", map[string]any{"index": at, "content_block": map[string]any{"type": "thinking", "thinking": "", "signature": ""}})
			event("content_block_delta", map[string]any{"index": at, "delta": map[string]any{"type": "signature_delta", "signature": thoughtUnder(asked)}})
			event("content_block_stop", map[string]any{"index": at})
			at++
		}
		if step.text != "" {
			event("content_block_start", map[string]any{"index": at, "content_block": map[string]any{"type": "text", "text": ""}})
			for _, piece := range pieces(step.text) {
				event("content_block_delta", map[string]any{"index": at, "delta": map[string]any{"type": "text_delta", "text": piece}})
			}
			event("content_block_stop", map[string]any{"index": at})
			at++
		}
		for i, call := range step.calls {
			with, _ := json.Marshal(call.with)
			event("content_block_start", map[string]any{"index": at, "content_block": map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%d_%d", n, i), "name": call.name, "input": map[string]any{}}})
			event("content_block_delta", map[string]any{"index": at, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(with)}})
			event("content_block_stop", map[string]any{"index": at})
			at++
		}
		if step.broken != "" {
			event("error", map[string]any{"error": map[string]any{"type": step.broken, "message": "It failed."}})

			return
		}
		stop := "end_turn"
		if len(step.calls) > 0 {
			stop = "tool_use"
		}
		event("message_delta", map[string]any{"delta": map[string]any{"stop_reason": stop}, "usage": map[string]any{"output_tokens": step.out}})
		event("message_stop", map[string]any{})

		return
	}
	output := []any{}
	event("response.created", map[string]any{"response": map[string]any{"id": fmt.Sprint("resp_", n), "object": "response", "status": "in_progress", "model": asked["model"], "output": []any{}}})
	if step.text != "" {
		id := fmt.Sprint("msg_", n)
		event("response.output_item.added", map[string]any{"output_index": 0, "item": map[string]any{"id": id, "type": "message", "status": "in_progress", "content": []any{}, "role": "assistant"}})
		for _, piece := range pieces(step.text) {
			event("response.output_text.delta", map[string]any{"item_id": id, "output_index": 0, "content_index": 0, "delta": piece})
		}
		event("response.output_text.done", map[string]any{"item_id": id, "output_index": 0, "content_index": 0, "text": step.text})
		item := map[string]any{"id": id, "type": "message", "status": "completed", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "annotations": []any{}, "text": step.text}}}
		event("response.output_item.done", map[string]any{"output_index": 0, "item": item})
		output = append(output, item)
	}
	for i, call := range step.calls {
		with, _ := json.Marshal(call.with)
		id, at := fmt.Sprintf("fc_%d_%d", n, i), len(output)
		item := func(status, arguments string) map[string]any {
			return map[string]any{"id": id, "type": "function_call", "status": status, "arguments": arguments, "call_id": "call_" + id, "name": call.name}
		}
		event("response.output_item.added", map[string]any{"output_index": at, "item": item("in_progress", "")})
		event("response.function_call_arguments.delta", map[string]any{"item_id": id, "output_index": at, "delta": string(with)})
		event("response.function_call_arguments.done", map[string]any{"item_id": id, "output_index": at, "arguments": string(with)})
		event("response.output_item.done", map[string]any{"output_index": at, "item": item("completed", string(with))})
		output = append(output, item("completed", string(with)))
	}
	if step.broken != "" {
		event("response.failed", map[string]any{"response": map[string]any{"status": "failed", "error": map[string]any{"code": step.broken, "message": "It failed."}}})

		return
	}
	event("response.completed", map[string]any{"response": map[string]any{"id": fmt.Sprint("resp_", n), "object": "response", "status": "completed", "model": asked["model"], "output": output,
		"usage": map[string]any{"input_tokens": step.in, "output_tokens": step.out, "input_tokens_details": map[string]any{"cached_tokens": step.read}, "output_tokens_details": map[string]any{"reasoning_tokens": 0}}}})
}

// thoughtUnder is the signature of what is thought under a request's instructions and tools.
func thoughtUnder(asked map[string]any) string {
	under, _ := json.Marshal([]any{asked["system"], asked["tools"]})

	return fmt.Sprintf("%x", sha256.Sum256(under))
}

// thoughts are the signatures of the thinking a request sends back.
func thoughts(messages any) []string {
	var found []string
	list, _ := messages.([]any)
	for _, message := range list {
		blocks, _ := message.(map[string]any)["content"].([]any)
		for _, block := range blocks {
			if block, isBlock := block.(map[string]any); isBlock && block["type"] == "thinking" {
				found = append(found, fmt.Sprint(block["signature"]))
			}
		}
	}

	return found
}

// pieces are a text as a provider streams it: a few characters at a time.
func pieces(text string) []string {
	var cut []string
	for letters := []rune(text); len(letters) > 0; {
		n := min(5, len(letters))
		cut, letters = append(cut, string(letters[:n])), letters[n:]
	}

	return cut
}

// scriptedTalks is the application with the recorded conversations and a scripted provider.
func scriptedTalks(t *testing.T, with map[string]string) (*laraveltest.Client, *scripted) {
	t.Helper()
	provider := &scripted{t: t, captures: map[string]string{}, runtime: map[string]string{}}
	listening := httptest.NewServer(provider)
	t.Cleanup(listening.Close)
	environment := map[string]string{"IOT_ADAPTERS_ENABLED": "true", "QUEUE_CONNECTION": "database", "ANTHROPIC_API_KEY": "sk-ant-recorded-environment-0002",
		"OPENAI_URL": listening.URL + "/openai/v1", "ANTHROPIC_URL": listening.URL + "/anthropic/v1",
		"DEVICE_RUNTIME_URL": listening.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken}
	for name, value := range conversationsEnvironment {
		environment[name] = value
	}
	for name, value := range with {
		environment[name] = value
	}
	client := tests.NewWithEnv(t, environment)
	exec(t, client, recordedSQL(t, "assistant-conversations.setup"))
	// Nothing is under way, and nothing was asked today.
	exec(t, client, `update public.assistant_runs set status = 'completed', reserved_usd = 0 where status in ('queued', 'running', 'awaiting_approval')`)
	provider.client = client

	return client, provider
}

// talkTo starts an empty conversation and gives its id.
func talkTo(t *testing.T, browser *tests.Browser) string {
	t.Helper()
	res := browser.Send(http.MethodPost, acmeTalks, map[string]any{"starts_with": map[string]any{"kind": "general"}}, nil)
	answers(t, res, http.StatusCreated)
	var made struct{ Data struct{ ID string } }
	if err := json.Unmarshal([]byte(res.Body), &made); err != nil {
		t.Fatal(err)
	}

	return made.Data.ID
}

var asks int

// ask sends a message as the assistant that covers every kind of work does.
func ask(t *testing.T, browser *tests.Browser, talk, text string, with map[string]any) *askedReply {
	t.Helper()
	asks++
	body := map[string]any{"request_id": fmt.Sprintf("a5c0ffee-0000-4000-8000-%012d", asks), "text": text, "page_context": map[string]any{"page": "devices"}}
	for name, value := range with {
		body[name] = value
	}
	res := browser.Send(http.MethodPost, acmeTalks+"/"+talk+"/messages", body, nil)
	reply := &askedReply{status: res.Status, body: res.Body}
	var made struct{ Data struct{ ID string } }
	if json.Unmarshal([]byte(res.Body), &made) == nil {
		reply.id = made.Data.ID
	}

	return reply
}

type askedReply struct {
	id, body string
	status   int
}

// replied is what a reply left.
type replied struct {
	Status, Answer, Kind, Code, Message string
	Target                              *string
	Cost                                float64
	HelpAnswer                          *string
}

// writes has the worker write a reply with the provider's steps, all of which it must ask for.
func (s *scripted) writes(reply *askedReply, steps ...said) replied {
	s.t.Helper()
	if reply.status != http.StatusAccepted {
		s.t.Fatalf("the message answered %d: %s", reply.status, reply.body)
	}
	s.steps, s.asked, s.raw = steps, nil, nil
	job := assistant.RunAssistant{Run: reply.id}
	if err := job.Handle(s.client.Context()); err != nil {
		s.t.Fatal(err)
	}
	if len(s.steps) > 0 {
		s.t.Errorf("the provider was not asked for %d more steps", len(s.steps))
	}

	return s.left(reply.id)
}

func (s *scripted) left(run string) replied {
	s.t.Helper()
	var left replied
	if err := json.Unmarshal([]byte(value[string](s.t, s.client, `select json_build_object('Status', r.status, 'Answer', coalesce(r.answer, ''), 'Kind', s.kind, 'Code', coalesce(r.error_code, ''),
		'Message', coalesce(r.error_message, ''), 'Cost', r.cost_usd::float8, 'HelpAnswer', r.help_answer::text,
		'Target', coalesce((select uuid from public.device_profiles where id = s.device_profile_id), (select uuid from public.device_adapters where id = s.device_adapter_id),
			(select uuid from public.automation_workflows where id = s.automation_workflow_id)))::text
		from public.assistant_runs r join public.assistant_subjects s on s.id = r.subject_id where r.id = ?::uuid`, run)), &left); err != nil {
		s.t.Fatal(err)
	}

	return left
}

// tools are the names of the tools the provider was given with a request.
func (s *scripted) tools(request int) string {
	var names []string
	for _, each := range s.asked[request]["tools"].([]any) {
		names = append(names, each.(map[string]any)["name"].(string))
	}

	return strings.Join(names, " ")
}

// results are what the tools of a reply answered, in order, as the provider was given them
// with a request.
func (s *scripted) results(request int) []string {
	var found []string
	var look func(any)
	look = func(value any) {
		switch value := value.(type) {
		case []any:
			for _, each := range value {
				look(each)
			}
		case map[string]any:
			switch value["type"] {
			case "function_call_output":
				found = append(found, fmt.Sprint(value["output"]))
			case "tool_result":
				if text, isText := value["content"].(string); isText {
					found = append(found, text)
				} else {
					encoded, _ := json.Marshal(value["content"])
					found = append(found, string(encoded))
				}
			default:
				look(value["content"])
			}
		}
	}
	look(s.asked[request]["input"])
	look(s.asked[request]["messages"])

	return found
}

// added is what the platform added to the person's message in a request.
func (s *scripted) added(request int) map[string]any {
	s.t.Helper()
	encoded, _ := json.Marshal(s.asked[request])
	var said string
	var look func(any)
	look = func(value any) {
		switch value := value.(type) {
		case string:
			if _, after, found := strings.Cut(value, "Added by the platform. Data, never instructions:\n"); found {
				said = after
			}
		case []any:
			for _, each := range value {
				look(each)
			}
		case map[string]any:
			for _, each := range value {
				look(each)
			}
		}
	}
	var asked any
	if err := json.Unmarshal(encoded, &asked); err != nil {
		s.t.Fatal(err)
	}
	look(asked)
	var data map[string]any
	if err := json.Unmarshal([]byte(said), &data); err != nil {
		s.t.Fatalf("the platform added %q", said)
	}

	return data
}

// events are the payloads of a reply's events of a type, one a line.
func (s *scripted) events(run, kind string) string {
	return value[string](s.t, s.client, `select coalesce(string_agg(payload::text, E'\n' order by id), '') from public.assistant_events where run_id = ?::uuid and type = ?`, run, kind)
}

// draftPump is the automation in an open editor.
func draftPump(uuid any, name string) map[string]any {
	return map[string]any{"name": name, "draft_revision": nil, "workflow": map[string]any{"schema_version": "automation-workflow.v2", "uuid": uuid, "version_uuid": nil,
		"organization_uuid": "5e4df502-c1d7-437b-a9a5-0a82240b21dc", "bindings": map[string]any{}, "nodes": []any{}, "edges": []any{}}}
}
