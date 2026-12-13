package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// The device onboarding assistant's proposals (spec 041, Part 13h), replayed against
// what the PHP application answered: decisions refused, a data source reused, made or
// changed from a proposal (once, then the same result again), a proposal rejected or
// dismissed, an outdated change made again against today's draft and applied, one the
// draft moved past; then what the requests changed and how many replies were queued.
func Test_assistant_adapter_proposals(t *testing.T) {
	var names []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-proposals.order").Request.Body, &names); err != nil {
		t.Fatal(err)
	}
	if len(names) < 30 {
		t.Fatalf("only %d requests were recorded", len(names))
	}
	environment := map[string]string{"IOT_ADAPTERS_ENABLED": "true", "QUEUE_CONNECTION": "database"}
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
	sql("adapter-reads.setup")
	sql("adapter-proposals.setup")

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
	organizationEffects(t, client, "adapter-proposals.effects")

	var queued int
	if err := json.Unmarshal(tests.Recorded(t, "adapter-proposals.jobs").Response.Body, &queued); err != nil {
		t.Fatal(err)
	}
	if got := value[int](t, client, `select count(*)::int from api_go.jobs where queue = 'assistant'`); got != queued {
		t.Errorf("%d replies were queued for the worker, the PHP application queued %d", got, queued)
	}
}
