package assistant

import (
	"testing"

	"app/support/settings"
)

// A saved model the provider no longer lists gives way to the provider's default, as
// AssistantProvider::model does; a listed one, or the environment's, stands.
func TestModelInEffect(t *testing.T) {
	text := func(value string) *string { return &value }
	cases := []struct {
		name    string
		setting *saved
		env     settings.Assistant
		want    string
	}{
		{"listed", &saved{Provider: text("anthropic"), Model: text("claude-sonnet-5-5")}, settings.Assistant{}, "claude-sonnet-5-5"},
		{"unlisted", &saved{Provider: text("openai"), Model: text("gpt-5.4-mini")}, settings.Assistant{}, "gpt-5.4-mini-2026-03-17"},
		{"another provider's", &saved{Provider: text("anthropic"), Model: text("gpt-5.4-mini-2026-03-17")}, settings.Assistant{}, "claude-opus-5-5"},
		{"none saved", &saved{Provider: text("anthropic")}, settings.Assistant{}, "claude-opus-5-5"},
		{"environment", nil, settings.Assistant{Provider: "openai", Model: "gpt-5.4-mini-2026-03-17"}, "gpt-5.4-mini-2026-03-17"},
	}
	for _, c := range cases {
		resolved := &Resolved{env: c.env, setting: c.setting}
		if got := resolved.Model(); got != c.want {
			t.Errorf("%s: the model in effect was %q, not %q", c.name, got, c.want)
		}
	}
}
