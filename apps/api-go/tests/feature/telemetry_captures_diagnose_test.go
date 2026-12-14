package feature_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// diagnoseEnvironment is the assistant the recorder configured for a capture's
// diagnosis.
var diagnoseEnvironment = map[string]string{
	"IOT_ASSISTANT_ENABLED": "true", "IOT_ASSISTANT_PROVIDER": "openai",
	"IOT_ASSISTANT_RUN_BUDGET_USD": "0.25", "IOT_ASSISTANT_DAILY_BUDGET_USD": "5",
	"OPENAI_API_KEY": "sk-recorded-environment-openai-0001", "ANTHROPIC_API_KEY": "sk-ant-recorded-environment-0002",
}

// Asking the assistant about a capture's samples (spec 041, Part 13j), replayed in the
// order the PHP application was asked, against the runtime and the provider it met.
func Test_domain_devices_telemetry_captures_diagnose(t *testing.T) {
	// With no assistant configured.
	off, offRuntime := tests.NewWithRuntimeEnv(t, nil)
	disabled := tests.NewBrowser(t, off.Client)
	disabled.SignIn("admin@example.test")
	disabled.Runtime = offRuntime
	disabled.Replay("captures-diagnose.disabled")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "captures-diagnose.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 12 {
		t.Fatalf("only %d steps were recorded", len(order))
	}
	client, runtime := tests.NewWithProviders(t, diagnoseEnvironment)
	exec(t, client, recordedSQL(t, "captures-diagnose.setup"))
	browsers := map[string]*tests.Browser{}
	for _, name := range order {
		switch tests.Recorded(t, name).Request.Method {
		case "SQL":
			exec(t, client, recordedSQL(t, name))

			continue
		case "TRAVEL":
			client.Travel(61 * time.Second)

			continue
		}
		person := "admin@example.test"
		if strings.HasPrefix(strings.TrimPrefix(name, "captures-diagnose."), "viewer.") {
			person = "viewer@example.test"
		}
		browser := browsers[person]
		if browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			browser.SignIn(person)
			browser.Runtime = runtime
			browsers[person] = browser
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "captures-diagnose.effects")
}
