package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"app/tests"
)

// assistantEnvironment is the deployment tooling/api-go/record/assistant-settings.php
// records the admin AI assistant page in.
var assistantEnvironment = map[string]string{
	"IOT_ASSISTANT_ENABLED": "true", "IOT_HELP_AI_ENABLED": "false",
	"IOT_ASSISTANT_PROVIDER": "openai", "IOT_ASSISTANT_DAILY_BUDGET_USD": "5", "IOT_ASSISTANT_RUN_BUDGET_USD": "0.25",
	"OPENAI_API_KEY": "sk-recorded-environment-openai-0001",
}

// replayAssistantSettings replays one recorded order of the admin AI assistant page:
// each sign-in starts the person's browser, and a second step sends the code for
// `steps` windows on.
func replayAssistantSettings(t *testing.T, order string, steps int64) {
	t.Helper()
	var names []string
	if err := json.Unmarshal(tests.Recorded(t, order).Request.Body, &names); err != nil {
		t.Fatal(err)
	}
	client, runtime := tests.NewWithProviders(t, assistantEnvironment)
	var budgets string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-settings.budgets").Request.Body, &budgets); err != nil {
		t.Fatal(err)
	}
	exec(t, client, budgets)

	var browser *tests.Browser
	for _, name := range names {
		switch {
		case strings.HasSuffix(name, ".csrf-cookie"), browser == nil:
			browser = tests.NewBrowser(t, client.Client)
			browser.Runtime = runtime
		}
		if strings.HasSuffix(name, ".two-step") {
			tests.Matches(t, name, browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, steps)}, nil))

			continue
		}
		browser.Replay(name)
		runtime.Done()
	}
	if order == "assistant-settings.order" {
		organizationEffects(t, client, "assistant-settings.effects")
	}
}

// The admin AI assistant page (spec 041, T077, Part 13a), replayed against what the
// PHP application answered: its settings, keys and connection tests.
func Test_v1_admin_assistant_settings(t *testing.T) {
	replayAssistantSettings(t, "assistant-settings.order", 0)
}

// A second minute of connection tests, after the first minute's six.
func Test_v1_admin_assistant_settings_tests(t *testing.T) {
	replayAssistantSettings(t, "assistant-settings.second.order", 1)
}
