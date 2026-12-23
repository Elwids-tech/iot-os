package feature_test

import (
	"encoding/json"
	"testing"

	"go.laravel.com/laraveltest"

	"app/domain/assistant"
	"app/support/php"
	"app/tests"
)

// helpRepliesEnvironment is the deployment the worker's Ask Help replies were
// recorded in.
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
