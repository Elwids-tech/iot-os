package tests

import "testing"

// WithoutCacheMarks is a request to Anthropic as it was before replies marked what the
// provider may keep (spec 045, research R2): the instructions as text again, and no mark
// on the conversation. A request without exactly those two marks fails the test. Any other
// body is left as it is.
func WithoutCacheMarks(t testing.TB, body any) any {
	request, isObject := body.(map[string]any)
	if !isObject {
		return body
	}
	system, isList := request["system"].([]any)
	messages, _ := request["messages"].([]any)
	if !isList || len(messages) == 0 {
		return body
	}
	unmark := func(block any) {
		marked, _ := block.(map[string]any)
		mark, _ := marked["cache_control"].(map[string]any)
		if len(mark) != 1 || mark["type"] != "ephemeral" {
			t.Errorf("a request to Anthropic does not mark %v", block)
		}
		delete(marked, "cache_control")
	}
	if len(system) != 1 {
		t.Errorf("the instructions are %d blocks", len(system))
	}
	unmark(system[0])
	request["system"] = system[0].(map[string]any)["text"]
	content, _ := messages[len(messages)-1].(map[string]any)["content"].([]any)
	if len(content) == 0 {
		t.Error("the conversation so far is not marked")

		return body
	}
	unmark(content[len(content)-1])

	return body
}
