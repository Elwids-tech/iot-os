package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/domain/assistant"
	"app/tests"
)

// Sending the assistant a message (spec 041, T077, Part 12k), replayed against what the
// PHP application answered: what a message must hold, a reply queued for the worker
// with the day's allowance held, the same request answered by the same reply, Help's
// pages, the automation editor's draft kept as it was sent, a member's question and a
// spent day; then what the requests changed and how many replies were queued.
func Test_assistant_message(t *testing.T) {
	var names []string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-messages.order").Request.Body, &names); err != nil {
		t.Fatal(err)
	}
	// Replies go to the database queue, as a deployment's do.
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
	sql("assistant-messages.setup")

	var browser *tests.Browser
	for _, name := range names {
		if tests.Recorded(t, name).Request.Method == "SQL" {
			sql(name)
			continue
		}
		if strings.HasSuffix(name, ".csrf-cookie") || browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			browser.Learn = true
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "assistant-messages.effects")

	var queued int
	if err := json.Unmarshal(tests.Recorded(t, "assistant-messages.jobs").Response.Body, &queued); err != nil {
		t.Fatal(err)
	}
	if got := value[int](t, client, `select count(*)::int from api_go.jobs where queue = 'assistant'`); got != queued {
		t.Errorf("%d replies were queued for the worker, the PHP application queued %d", got, queued)
	}
	// Each job names a reply this build made.
	if lost := value[int](t, client, `select count(*)::int from api_go.jobs j where queue = 'assistant'
		and not exists (select 1 from public.assistant_runs r where strpos(j.payload, r.id::text) > 0)`); lost != 0 {
		t.Errorf("%d queued jobs name no reply", lost)
	}
}

// Until the Go worker writes a profile's replies, such a reply fails at once and gives
// back the allowance it held, as PHP's job does when its worker stops.
func Test_assistant_profile_reply_fails_until_its_agent_is_ported(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `insert into public.assistant_budgets (day, spent_usd, reserved_usd) values (current_date, 1, 0.25)`)
	exec(t, client, `insert into public.assistant_conversations (id, organization_id, user_id, title, scope, created_at, updated_at)
		select 'b5c0ffee-0000-4000-8000-0000000000c1', o.id, u.id, 'Meter', 'profile', now(), now()
		from public.organizations o, public.users u where o.slug = 'acme-manufacturing' and u.email = 'admin@example.test'`)
	exec(t, client, `insert into public.assistant_runs (id, conversation_id, request_id, status, prompt, reserved_usd, created_at, updated_at)
		values ('b5c0ffee-0000-4000-8000-0000000001b1', 'b5c0ffee-0000-4000-8000-0000000000c1', 'b5c0ffee-0000-4000-8000-0000000002c1', 'queued', 'Hi', 0.25, now(), now())`)
	job := assistant.RunAssistant{Run: "b5c0ffee-0000-4000-8000-0000000001b1"}
	if err := job.Handle(client.Context()); err == nil {
		t.Fatal("the job wrote a reply")
	}
	if err := job.Failed(client.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if got := value[string](t, client, `select status || ' ' || error_code || ' ' || reserved_usd::float8 || ' ' || cost_usd::float8 from public.assistant_runs`); got != "failed assistant.worker_stopped 0 0.25" {
		t.Errorf("the reply is %q", got)
	}
	if got := value[string](t, client, `select spent_usd::float8 || ' ' || reserved_usd::float8 from public.assistant_budgets`); got != "1.25 0" {
		t.Errorf("the day's allowance is %q", got)
	}
}
