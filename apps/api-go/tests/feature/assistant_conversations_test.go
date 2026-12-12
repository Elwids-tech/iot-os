package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// conversationsEnvironment is the deployment tooling/api-go/record/assistant-conversations.php
// records the assistant's conversations in.
var conversationsEnvironment = map[string]string{
	"IOT_ASSISTANT_ENABLED": "true", "IOT_HELP_AI_ENABLED": "true",
	"IOT_ASSISTANT_PROVIDER": "openai", "IOT_ASSISTANT_DAILY_BUDGET_USD": "5", "IOT_ASSISTANT_RUN_BUDGET_USD": "0.25",
	"OPENAI_API_KEY": "sk-recorded-environment-openai-0001",
}

// replayConversations replays one recorded order of the assistant's conversations from
// the recorded tables, then checks what it changed.
func replayConversations(t *testing.T, order, effects string, adapters bool) {
	t.Helper()
	var names []string
	if err := json.Unmarshal(tests.Recorded(t, order).Request.Body, &names); err != nil {
		t.Fatal(err)
	}
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-conversations.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	environment := map[string]string{"IOT_ADAPTERS_ENABLED": "false"}
	if adapters {
		environment["IOT_ADAPTERS_ENABLED"] = "true"
	}
	for name, value := range conversationsEnvironment {
		environment[name] = value
	}
	client := tests.NewWithEnv(t, environment)
	exec(t, client, setup)

	var browser *tests.Browser
	for _, name := range names {
		if strings.HasSuffix(name, ".csrf-cookie") || browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			browser.Learn = true
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, effects)
}

// The assistant's conversations (spec 041, T077, Part 12j), replayed against what the
// PHP application answered: the panel's settings, the list, starting, opening,
// following, stopping a reply and deleting, for the profile, Help and automation
// assistants and for a member; then what the requests changed.
func Test_assistant_conversations(t *testing.T) {
	replayConversations(t, "assistant-conversations.order", "assistant-conversations.effects", false)
}

// The device onboarding assistant's conversations, with data sources switched on.
func Test_assistant_conversations_onboarding(t *testing.T) {
	replayConversations(t, "assistant-conversations.adapters.order", "assistant-conversations.adapters.effects", true)
}
