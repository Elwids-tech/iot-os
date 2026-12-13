package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// A profile assistant's proposals (spec 041, T077, Part 12l-4), replayed against what
// the PHP application answered: where a proposal may be made and what it must hold, a
// trial write that leaves the draft as it was, the same section superseding the first,
// then decisions: refused, dismissed, approved and saved to the draft (once, then the
// same result again), a draft that moved on, a profile made from an identity and an
// approval the provider was waiting on; then what the requests changed and how many
// replies were queued.
func Test_assistant_proposals(t *testing.T) {
	var names []string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-proposals.order").Request.Body, &names); err != nil {
		t.Fatal(err)
	}
	environment := map[string]string{"IOT_ADAPTERS_ENABLED": "false", "QUEUE_CONNECTION": "database"}
	for name, value := range conversationsEnvironment {
		environment[name] = value
	}
	client := tests.NewWithEnv(t, environment)
	sql := func(name string) {
		var query string
		if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &query); err != nil {
			t.Fatal(err)
		}
		exec(t, client, query)
	}
	sql("assistant-proposals.setup")

	var browser *tests.Browser
	learned := map[string]string{}
	for _, name := range names {
		if tests.Recorded(t, name).Request.Method == "SQL" {
			sql(name)
			continue
		}
		if strings.HasSuffix(name, ".csrf-cookie") || browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			browser.Learn = true
			browser.Rewrite = map[string]string{}
			for recorded, made := range learned {
				browser.Rewrite[recorded] = made
			}
		}
		browser.Replay(name)
		for recorded, made := range browser.Rewrite {
			learned[recorded] = made
		}
	}
	organizationEffects(t, client, "assistant-proposals.effects")

	var queued int
	if err := json.Unmarshal(tests.Recorded(t, "assistant-proposals.jobs").Response.Body, &queued); err != nil {
		t.Fatal(err)
	}
	if got := value[int](t, client, `select count(*)::int from api_go.jobs where queue = 'assistant'`); got != queued {
		t.Errorf("%d replies were queued for the worker, the PHP application queued %d", got, queued)
	}
}
