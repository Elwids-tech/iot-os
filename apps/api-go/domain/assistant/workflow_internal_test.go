package assistant

import (
	"strings"
	"testing"

	"app/support/php"
)

// AssistantReply: each provider message is a paragraph, a message that repeats the
// start of an earlier one is left out until it differs, and each piece returned is
// what the reply grew by.
func TestAReplyShowsEachMessageOnceAsAParagraph(t *testing.T) {
	var reply assistantReply
	reply.step()
	var streamed strings.Builder
	for _, piece := range []struct{ message, delta string }{
		{"a", "Let me "}, {"a", "look."}, {"b", "Let me"}, {"b", " look."},
	} {
		streamed.WriteString(reply.add(piece.message, piece.delta))
	}
	reply.step()
	streamed.WriteString(reply.add("a", "  Found it. "))
	if reply.text != "Let me look.\n\nFound it." || streamed.String() != reply.text {
		t.Errorf("reply %q, streamed %q", reply.text, streamed.String())
	}
}

// json_decode with a depth of 64 refuses 64 nested arrays and reads 63.
func TestToolArgumentsNestAsDeepAsPHPReadsThem(t *testing.T) {
	for depth, refused := range map[int]bool{63: false, 64: true} {
		decoded, _ := php.Decode([]byte(strings.Repeat("[", depth) + strings.Repeat("]", depth)))
		if got := nesting(decoded) >= toolJSONDepth; got != refused {
			t.Errorf("%d nested arrays: refused %v, want %v", depth, got, refused)
		}
	}
}

// ParsesServerSentEvents: each data line's JSON in order, lines that are not JSON
// skipped, and nothing after [DONE].
func TestServerSentEventsAreReadAsLaravelAIReadsThem(t *testing.T) {
	body := "event: a\ndata: {\"type\":\"one\"}\n\ndata: not json\n\n: comment\ndata: {\"type\":\"two\"}\ndata: [DONE]\ndata: {\"type\":\"three\"}\n"
	var seen []string
	if err := serverSentEvents(strings.NewReader(body), func(data php.Value) error {
		seen = append(seen, stringOf(lookup(data, "type")))

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(seen, ",") != "one,two" {
		t.Errorf("read %v", seen)
	}
}

// extractFinishReason: tools run only when the last output item is a completed call.
func TestAResponsesStepFinishesAsLaravelAISays(t *testing.T) {
	for body, want := range map[string]string{
		`{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}`: finishLength,
		`{"status":"incomplete"}`: finishUnknown,
		`{"status":"completed","output":[{"type":"message","status":"completed"},{"type":"function_call","status":"completed"}]}`: finishToolCalls,
		`{"status":"completed","output":[{"type":"function_call","status":"completed"},{"type":"message","status":"completed"}]}`: finishStop,
		`{"status":"completed","output":[{"type":"web_search_call","status":"completed"}]}`:                                       finishToolCalls,
		`{"status":"completed","output":[{"type":"reasoning"}]}`:                                                                  finishUnknown,
	} {
		decoded, _ := php.Decode([]byte(body))
		if got := openAIFinish(decoded); got != want {
			t.Errorf("%s: %s, want %s", body, got, want)
		}
	}
}

// Anthropic's stop reasons as finish reasons: a paused turn continues without tools.
func TestAMessagesStepFinishesAsLaravelAISays(t *testing.T) {
	for stop, want := range map[string]string{"end_turn": finishStop, "tool_use": finishToolCalls, "pause_turn": finishContinue, "max_tokens": finishLength, "": finishUnknown} {
		if got := anthropicFinish(stop); got != want {
			t.Errorf("%q: %s, want %s", stop, got, want)
		}
	}
}
