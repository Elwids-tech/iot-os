package feature_test

import (
	"encoding/json"
	"testing"

	"app/tests"
)

// The worker writing automation editor replies (spec 041, T077, Part 12l-2b), replayed
// against what the PHP worker did: streamed text from OpenAI and Anthropic, a run's
// evidence explained, discovery and a preview kept as a proposal, refused tools, the
// eighth step's call left unrun, a stream error, a provider failure, the per-reply
// limit, a stream that never completes and a cancelled reply.
func Test_assistant_automation_replies(t *testing.T) {
	client, runtime := tests.NewWithProviders(t, helpRepliesEnvironment)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-automation-replies.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	var names []string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-automation-replies.order").Request.Body, &names); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		example := tests.Recorded(t, name)
		if example.Request.Method == "SQL" {
			var sql string
			if err := json.Unmarshal(example.Request.Body, &sql); err != nil {
				t.Fatal(err)
			}
			exec(t, client, sql)

			continue
		}
		replayJob(t, client, runtime, name)
	}
	sameText(t, client, "assistant-automation-replies.effects")
}
