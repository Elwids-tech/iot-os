package feature_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"app/domain/agents"
	"app/domain/assistant"
	"app/tests"
)

// Evidence is what the server reads with the person's permissions (spec 045, T020).
func Test_assistant_message_fetches_its_evidence(t *testing.T) {
	const (
		capture = "a5c0ffee-0000-4000-8000-00000000ca01"
		sample  = "a5c0ffee-0000-4000-8000-00000000ca02"
		acme    = "5e4df502-c1d7-437b-a9a5-0a82240b21dc"
	)
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	provider.captures[capture+" "+acme] = `{"data":{"id":"` + capture + `","samples":[{"id":"` + sample + `","topic":"line/1","outcome":"rejected","wire_base64":"c2VjcmV0"},
		{"id":"a5c0ffee-0000-4000-8000-00000000ca03","outcome":"stored","topic":"` + strings.Repeat("x", 25000) + `"}]}}`
	provider.captures["a5c0ffee-0000-4000-8000-00000000ca04 273b9281-7968-4d18-bac3-c5c9c9bedf5b"] = `{"data":{"samples":[{"id":"` + sample + `"}]}}`
	about := func(capture, message string) map[string]any {
		// What the browser says the sample holds is not read.
		return map[string]any{"evidence": map[string]any{"kind": "capture", "capture_uuid": capture, "message_id": message, "sample": "stored, I promise"}}
	}
	talk := talkTo(t, admin)
	reply := ask(t, admin, talk, "Why was this rejected?", about(capture, sample))
	if left := provider.writes(reply, said{text: "It was rejected.", in: 10, out: 5}); left.Status != "completed" || left.Kind != "general" {
		t.Errorf("the reply is %+v", left)
	}
	if asked := provider.raw[0]; !strings.Contains(asked, `line/1`) || strings.Contains(asked, "c2VjcmV0") || strings.Contains(asked, "I promise") || strings.Contains(asked, "xxxxx") {
		t.Errorf("the provider was sent %s", asked)
	}
	if kept := value[string](t, client, `select evidence::text from public.assistant_runs where id = ?::uuid`, reply.id); !strings.Contains(kept, "line/1") || strings.Contains(kept, "c2VjcmV0") {
		t.Errorf("kept as %s", kept)
	}
	if n := value[int](t, client, `select count(*)::int from public.activity_log a where strpos(a::text, 'telemetry.capture.diagnosed') > 0`); n != 1 {
		t.Errorf("%d audit records", n)
	}
	for name, each := range map[string]struct {
		with   map[string]any
		status int
	}{
		"another organization's":       {about("a5c0ffee-0000-4000-8000-00000000ca04", sample), http.StatusUnprocessableEntity},
		"a sample that is gone":        {about(capture, "a5c0ffee-0000-4000-8000-00000000ca09"), http.StatusUnprocessableEntity},
		"a sample that is too long":    {about(capture, "a5c0ffee-0000-4000-8000-00000000ca03"), http.StatusUnprocessableEntity},
		"an execution without its own": {map[string]any{"evidence": map[string]any{"kind": "execution", "id": 1}}, http.StatusUnprocessableEntity},
		"an execution that is not there": {map[string]any{"evidence": map[string]any{"kind": "execution", "id": 999999}, "work": map[string]any{"kind": "automation", "uuid": pumpWatch}},
			http.StatusServiceUnavailable},
	} {
		if reply := ask(t, admin, talk, "And this?", each.with); reply.status != each.status {
			t.Errorf("%s answered %d: %s", name, reply.status, reply.body)
		}
	}
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name like 'Device%')`)
	if reply := ask(t, admin, talk, "And now?", about(capture, sample)); reply.status != http.StatusForbidden {
		t.Errorf("without the permission it answered %d: %s", reply.status, reply.body)
	}
}

// A reply ends inside its job, and says that it ran out of time.
func Test_assistant_reply_runs_out_of_time(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	reply := ask(t, admin, talk, "Tell me all", nil)
	// The job has 15 seconds more than the reply.
	ctx, stop := context.WithTimeout(client.Context(), 15*time.Second+600*time.Millisecond)
	defer stop()
	provider.steps = []said{{text: "There are two ways.\n\nLooking.", calls: []called{{"search_guides", map[string]any{"query": "devices"}}}, in: 1000, out: 10},
		{text: "Late.", first: func() { time.Sleep(900 * time.Millisecond) }}}
	if err := (assistant.RunAssistant{Run: reply.id}).Handle(ctx); err != nil {
		t.Fatal(err)
	}
	left := provider.left(reply.id)
	if left.Status != "failed" || left.Code != "assistant.out_of_time" || !strings.Contains(left.Message, "ran out of time") || left.Answer != "There are two ways.\n\nLooking." || left.Cost < 0.0007 {
		t.Errorf("the reply is %+v", left)
	}
	// The next one knows how far it got.
	provider.writes(ask(t, admin, talk, "Go on", nil), said{text: "Here.", in: 10, out: 5})
	if !strings.Contains(provider.raw[0], "There are two ways.") {
		t.Errorf("the next reply was sent %s", provider.raw[0])
	}
}

// A decision goes on as the reply that asked for it did.
func Test_assistant_decision_goes_on_with_the_same_assistant(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	provider.writes(ask(t, admin, talk, "Add a group", map[string]any{"work": map[string]any{"kind": "profile", "uuid": meterProfile}}), said{text: "Which?", in: 10, out: 5})
	subject := value[string](t, client, `select id::text from public.assistant_subjects where conversation_id = ?::uuid and kind = 'profile'`, talk)
	exec(t, client, `insert into public.assistant_proposals (id, conversation_id, subject_id, section, status, summary, draft_revision, content_hash, changes, before, evidence, created_at, updated_at)
		values ('a5c0ffee-0000-4000-8000-0000000004fa', ?::uuid, ?::uuid, 'groups', 'pending', 'Add a group', 1, repeat('7', 64), '[]', '{}', '[]', now(), now())`, talk, subject)
	answers(t, admin.Send(http.MethodPost, acmeTalks+"/"+talk+"/proposals/a5c0ffee-0000-4000-8000-0000000004fa/decision",
		map[string]any{"decision": "reject", "content_hash": strings.Repeat("7", 64), "request_id": "a5c0ffee-0000-4000-8000-0000000002f8"}, nil), http.StatusOK)
	run := value[string](t, client, `select id::text from public.assistant_runs where request_id = 'a5c0ffee-0000-4000-8000-0000000002f8'`)
	if left := provider.writes(&askedReply{id: run, status: http.StatusAccepted}, said{text: "What instead?", in: 10, out: 5}); left.Kind != "profile" || !strings.Contains(provider.tools(0), "switch_work") {
		t.Errorf("the reply is %+v with %s", left, provider.tools(0))
	}
}

// An approval changes what the instructions say of the workspace, so Claude's thinking from
// before it is not sent back: Claude would refuse the whole request.
func Test_assistant_goes_on_after_an_approval_with_claude(t *testing.T) {
	client, provider := scriptedTalks(t, map[string]string{"IOT_ASSISTANT_PROVIDER": "anthropic"})
	exec(t, client, `delete from public.assistant_settings`)
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	propose := called{"ProfileAssistantTools", map[string]any{"action": "preview_section", "arguments_json": `{"section":"identity","summary":"A profile for zone boxes",
		"changes":[{"operation":"upsert","uuid":null,"values":{"name":"Zone box","code":"zone-box"}}],"evidence":[]}`}}
	apply, hash := map[string]any{}, ""
	reads := func() {
		var proposal struct{ ID, Hash string }
		if _, err := fmt.Sscan(value[string](t, client, `select id::text || ' ' || content_hash from public.assistant_proposals where conversation_id = ?::uuid`, talk), &proposal.ID, &proposal.Hash); err != nil {
			t.Fatal(err)
		}
		apply["proposal_id"], apply["content_hash"], hash = proposal.ID, proposal.Hash, proposal.Hash
	}
	left := provider.writes(ask(t, admin, talk, "Collect our zone boxes", map[string]any{"work": map[string]any{"kind": "onboarding"}}),
		said{thinks: true, calls: []called{propose}, in: 10, out: 5}, said{thinks: true, calls: []called{{"ApplyProfileSection", apply}}, first: reads, in: 10, out: 5})
	if left.Status != "awaiting_approval" || len(thoughts(provider.asked[1]["messages"])) != 1 {
		t.Fatalf("the reply is %+v, sent %s", left, provider.raw[1])
	}

	answers(t, admin.Send(http.MethodPost, acmeTalks+"/"+talk+"/proposals/"+apply["proposal_id"].(string)+"/decision",
		map[string]any{"decision": "approve", "content_hash": hash, "request_id": "a5c0ffee-0000-4000-8000-0000000002fa"}, nil), http.StatusOK)
	run := value[string](t, client, `select id::text from public.assistant_runs where request_id = 'a5c0ffee-0000-4000-8000-0000000002fa'`)
	left = provider.writes(&askedReply{id: run, status: http.StatusAccepted}, said{text: "It is saved.", in: 10, out: 5})
	if left.Status != "completed" || left.Answer != "It is saved." {
		t.Errorf("after the approval the reply is %+v", left)
	}
	// The calls and what they answered are sent back all the same.
	if sent := thoughts(provider.asked[0]["messages"]); len(sent) != 0 || !strings.Contains(provider.raw[0], `"tool_use"`) || len(provider.results(0)) != 2 {
		t.Errorf("after the approval %d thoughts were sent back: %s", len(sent), provider.raw[0])
	}
}

// What the assistant did is kept as long as what agents did.
func Test_assistant_activity_is_pruned(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_AGENTS_ACTIVITY_DAYS": "30"})
	exec(t, client, `insert into public.assistant_activity (organization_id, user_id, tool, outcome, duration_ms, created_at)
		select o.id, u.id, tool, 'answered', 1, now() - days * interval '1 day' from (select id from public.organizations limit 1) o, (select id from public.users limit 1) u,
			(values ('old', 31), ('new', 29)) as kept (tool, days)`)
	if _, _, _, err := agents.Prune(client.Context()); err != nil {
		t.Fatal(err)
	}
	if left := value[string](t, client, `select string_agg(tool, ' ') from public.assistant_activity`); left != "new" {
		t.Errorf("left is %s", left)
	}
}
