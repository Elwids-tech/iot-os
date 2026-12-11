package assistant

import (
	"testing"

	"app/support/settings"
)

// The provider Laravel AI builds for a test is named by the MD5 of its configuration as
// json_encode writes it: these are PHP's own hashes (php -r 'echo md5(json_encode([...]));').
func TestOnDemandName(t *testing.T) {
	openAI := settings.AIProvider{Config: []settings.ConfigEntry{{Name: "driver", Value: "openai"}, {Name: "key", Value: nil},
		{Name: "url", Value: "http://runtime.test:8081/openai/v1"}, {Name: "store", Value: false}}}
	if got := onDemandName(openAI, "sk-recorded/é<&>"); got != "ondemand_743c900ce03d9bc1b571441e5aabcd1b" {
		t.Errorf("OpenAI is named %s", got)
	}
	anthropic := settings.AIProvider{Config: []settings.ConfigEntry{{Name: "driver", Value: "anthropic"}, {Name: "key", Value: ""},
		{Name: "url", Value: "https://api.anthropic.com/v1"}}}
	if got := onDemandName(anthropic, "sk-ant-recorded-tested-key-0006"); got != "ondemand_97d7e8d16eba0b20025ec1e38fd990c2" {
		t.Errorf("Anthropic is named %s", got)
	}
}

// A short Retry-After is waited for once; a long one, a date or another status is not.
func TestShortRetry(t *testing.T) {
	for _, c := range []struct {
		provider, after string
		status, wait    int
		retries         bool
	}{
		{"openai", "3", 429, 3, true},
		{"openai", "10", 503, 10, true},
		{"openai", "11", 429, 0, false},
		{"openai", "", 429, 0, false},
		{"openai", "Wed, 21 Oct 2026 07:28:00 GMT", 429, 0, false},
		{"openai", "2", 529, 0, false},
		{"anthropic", "2", 529, 2, true},
		{"anthropic", "2", 500, 0, false},
	} {
		wait, retries := shortRetry(c.provider, c.status, c.after)
		if wait != c.wait || retries != c.retries {
			t.Errorf("%s %d after %q: waits %d, retries %v", c.provider, c.status, c.after, wait, retries)
		}
	}
}
