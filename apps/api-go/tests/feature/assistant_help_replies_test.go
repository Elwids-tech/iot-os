package feature_test

import (
	"encoding/json"
	"testing"

	"go.laravel.com/laraveltest"

	"app/domain/assistant"
	"app/support/php"
	"app/tests"
)

// helpRepliesEnvironment is the deployment tooling/api-go/record/assistant-help-replies.php
// records the worker's Ask Help replies in.
var helpRepliesEnvironment = map[string]string{
	"IOT_ASSISTANT_ENABLED": "true", "IOT_HELP_AI_ENABLED": "true", "IOT_ASSISTANT_PROVIDER": "openai",
	"IOT_ASSISTANT_RUN_BUDGET_USD": "0.25", "IOT_ASSISTANT_DAILY_BUDGET_USD": "5",
	"OPENAI_API_KEY": "sk-recorded-environment-openai-0001", "ANTHROPIC_API_KEY": "sk-ant-recorded-environment-0002",
}

// replayJob runs a reply the PHP worker took, against a fake provider that expects
// what PHP asked it and answers what it was answered. A job that fails is failed, as
// the queue does with a job of one try.
func replayJob(t *testing.T, client *laraveltest.Client, runtime *tests.Runtime, name string) {
	t.Helper()
	example := tests.Recorded(t, name)
	var job struct {
		Run string `json:"run"`
	}
	if err := json.Unmarshal(example.Request.Body, &job); err != nil {
		t.Fatal(err)
	}
	exchanges := example.Runtimes
	if example.Runtime != nil {
		exchanges = []tests.RuntimeExchange{*example.Runtime}
	}
	runtime.Expect(name, exchanges)
	reply := assistant.RunAssistant{Run: job.Run}
	if err := reply.Handle(client.Context()); err != nil {
		if err := reply.Failed(client.Context(), err); err != nil {
			t.Fatal(err)
		}
	}
	runtime.Done()
}

// sameText fails the test unless what the replies left reads back, key for key and in
// order, as PHP left it: what a client is later sent is the stored JSON as it is.
func sameText(t *testing.T, client *laraveltest.Client, name string) {
	t.Helper()
	effects := tests.Recorded(t, name)
	var query string
	if err := json.Unmarshal(effects.Request.Body, &query); err != nil {
		t.Fatal(err)
	}
	want, _ := php.Decode(effects.Response.Body)
	got, _ := php.Decode([]byte(value[string](t, client, query)))
	if string(php.Encode(got)) != string(php.Encode(want)) {
		organizationEffects(t, client, name)
		if !t.Failed() {
			t.Errorf("%s: the same values in another order\nthis build: %s\nPHP:        %s", name, php.Encode(got), php.Encode(want))
		}
	}
}

// The worker writing Ask Help replies (spec 041, T077, Part 12l), replayed against
// what the PHP worker did: supported, unsupported and invented answers, history,
// a provider failure and a rate limit, the per-reply limit, Anthropic, a cancelled
// reply and a page the person may not read.
func Test_assistant_help_replies(t *testing.T) {
	client, runtime := tests.NewWithProviders(t, helpRepliesEnvironment)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-help-replies.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	var names []string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-help-replies.order").Request.Body, &names); err != nil {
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
	sameText(t, client, "assistant-help-replies.effects")
}

// A reply queued while Ask Help was on fails once it is switched off.
func Test_assistant_help_reply_when_help_is_off(t *testing.T) {
	environment := map[string]string{}
	for name, value := range helpRepliesEnvironment {
		environment[name] = value
	}
	environment["IOT_HELP_AI_ENABLED"] = "false"
	client, runtime := tests.NewWithProviders(t, environment)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-help-replies.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	replayJob(t, client, runtime, "assistant-help-replies.disabled")
	sameText(t, client, "assistant-help-replies.disabled.effects")
}
