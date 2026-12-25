package feature_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// What a reply works on (spec 045, research R1): chosen from what the person did, most
// telling first, and corrected by the model once at most.
func Test_assistant_message_chooses_what_it_is_about(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	fine := said{text: "Fine.", in: 10, out: 5}
	about := func(name string, reply *askedReply, kind, target string) {
		t.Helper()
		left := provider.writes(reply, fine)
		got := ""
		if left.Target != nil {
			got = *left.Target
		}
		if left.Status != "completed" || left.Kind != kind || got != target {
			t.Errorf("%s: the reply is %+v about %q, not %s %q", name, left, got, kind, target)
		}
		if kind == "general" {
			return
		}
		if !strings.Contains(reply.body, `"subject_kind":"`+kind+`"`) {
			t.Errorf("%s: the message answered %s", name, reply.body)
		}
		if event := provider.events(reply.id, "subject"); !strings.Contains(event, `"kind":"`+kind+`"`) && !strings.Contains(event, `"kind": "`+kind+`"`) {
			t.Errorf("%s: the subject event is %s", name, event)
		}
	}
	item := func(kind, uuid string) map[string]any {
		return map[string]any{"page_context": map[string]any{"page": "devices", "item": map[string]any{"kind": kind, "uuid": uuid}}}
	}
	work := func(kind string, uuid any) map[string]any {
		return map[string]any{"work": map[string]any{"kind": kind, "uuid": uuid}}
	}

	talk := talkTo(t, admin)
	about("nothing said", ask(t, admin, talk, "Hello", nil), "general", "")
	about("the last work, not the page", ask(t, admin, talk, "And this?", item("profile", meterProfile)), "general", "")

	talk = talkTo(t, admin)
	about("the page, on a new conversation", ask(t, admin, talk, "What is this?", item("profile", meterProfile)), "profile", meterProfile)
	about("the last work", ask(t, admin, talk, "Add a group", nil), "profile", meterProfile)
	about("the open editor", ask(t, admin, talk, "Alert me", map[string]any{"draft": draftPump(nil, "Night watch")}), "automation", "")
	about("the chosen work over the editor", ask(t, admin, talk, "Connect it", map[string]any{"draft": draftPump(nil, "Night watch"), "work": map[string]any{"kind": "onboarding"}}), "onboarding", "")
	about("the chosen thing", ask(t, admin, talk, "Why did it run?", work("automation", pumpWatch)), "automation", pumpWatch)
	about("general, chosen", ask(t, admin, talk, "How do I share?", work("general", nil)), "general", "")
	profile := value[string](t, client, `select id::text from public.assistant_subjects where conversation_id = ?::uuid and kind = 'profile'`, talk)
	about("the subject answered", ask(t, admin, talk, "The second one", map[string]any{"subject_id": profile}), "profile", meterProfile)
	if subjects := value[int](t, client, `select count(*)::int from public.assistant_subjects where conversation_id = ?::uuid`, talk); subjects != 5 {
		t.Errorf("the conversation has %d subjects, not 5: general, a profile, an onboarding and two automations", subjects)
	}

	// A page is a hint: what cannot be opened, or is not shared, is no work.
	about("a page's thing that is not there", ask(t, admin, talkTo(t, admin), "What is this?", item("profile", "a5c0ffee-0000-4000-8000-00000000dead")), "general", "")
	about("a page's device", ask(t, admin, talkTo(t, admin), "What is this?", item("device", meterProfile)), "general", "")
	hidden := talkTo(t, admin)
	answers(t, admin.Send(http.MethodPatch, acmeTalks+"/"+hidden, map[string]any{"share_page": false}, nil), http.StatusOK)
	about("a page that is not shared", ask(t, admin, hidden, "What is this?", item("profile", meterProfile)), "general", "")

	// Twenty messages a minute is the limit.
	client.TravelTo(tests.RecordedAt(t).Add(2 * time.Minute))
	// What the person chose is refused when it is not theirs.
	for name, with := range map[string]map[string]any{"another's subject": {"subject_id": helpTalk}, "no such profile": work("profile", "a5c0ffee-0000-4000-8000-00000000dead")} {
		if reply := ask(t, admin, talk, "Go on", with); reply.status != http.StatusNotFound {
			t.Errorf("%s answered %d: %s", name, reply.status, reply.body)
		}
	}
	for name, with := range map[string]map[string]any{"no page": {"page_context": map[string]any{}}, "an unknown kind": work("device", nil), "today's draft": {"target": draftPump(nil, "x")},
		"evidence without its id": {"evidence": map[string]any{"kind": "capture"}}, "a draft without nodes": {"draft": map[string]any{"name": "x"}}} {
		if reply := ask(t, admin, talk, "Go on", with); reply.status != http.StatusUnprocessableEntity {
			t.Errorf("%s answered %d: %s", name, reply.status, reply.body)
		}
	}
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Workflow.manage')`)
	if reply := ask(t, admin, talk, "Alert me", work("automation", nil)); reply.status != http.StatusForbidden {
		t.Errorf("an automation without its permission answered %d: %s", reply.status, reply.body)
	}
	// What it last worked on is closed to them now, so it goes on with what is not.
	exec(t, client, `update public.assistant_subjects set last_used_at = now() + interval '1 hour' where conversation_id = ?::uuid and kind = 'automation'`, talk)
	about("the last work, now closed", ask(t, admin, talk, "Go on", nil), "general", "")
}

func Test_assistant_reply_changes_work_once(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	to := func(kind, uuid string) said {
		with := map[string]any{"kind": kind, "reason": "It is about that."}
		if uuid != "" {
			with["uuid"] = uuid
		}

		return said{calls: []called{{"switch_work", with}}, in: 1000, out: 10}
	}
	provider.writes(ask(t, admin, talk, "How do I add a device?", nil),
		said{calls: []called{{"search_guides", map[string]any{"query": "add a device"}}}, in: 10, out: 5}, said{text: "Open Devices.", in: 10, out: 5})

	reply := ask(t, admin, talk, "Add a pressure group to the meter", nil)
	left := provider.writes(reply, to("profile", meterProfile), to("automation", ""), said{text: "Which unit?", in: 1000, out: 10})
	if left.Status != "completed" || left.Kind != "profile" || left.Target == nil || *left.Target != meterProfile || left.Answer != "Which unit?" {
		t.Errorf("the reply is %+v", left)
	}
	if first, then := provider.tools(0), provider.tools(1); first != generalTools || then != "ProfileAssistantTools ApplyProfileSection read_thresholds propose_thresholds switch_work" {
		t.Errorf("the tools were %s, then %s", first, then)
	}
	// The other work is told what was said, never what its tools were asked or answered.
	if asked := provider.raw[1]; !strings.Contains(asked, "How do I add a device?") || !strings.Contains(asked, "Open Devices.") || !strings.Contains(asked, "Add a pressure group to the meter") ||
		strings.Contains(asked, "call_fc") || strings.Contains(asked, "excerpts") {
		t.Errorf("after the switch the provider was sent %s", asked)
	}
	if asked := provider.raw[2]; !strings.Contains(asked, "already changed once") {
		t.Errorf("a second switch was not refused: %s", asked)
	}
	// 3,000 tokens in and 30 out: both parts of the reply are paid for.
	if want := 3000*0.75e-6 + 30*4.5e-6; left.Cost < want-1e-6 || left.Cost > want+1e-6 {
		t.Errorf("the reply cost %v, not %v", left.Cost, want)
	}
	if events := provider.events(reply.id, "subject"); strings.Count(events, "\n") != 1 || !strings.Contains(events[strings.Index(events, "\n"):], "profile") {
		t.Errorf("the subject events are %s", events)
	}
	// The other work remembers what it was told, and is not told again.
	provider.writes(ask(t, admin, talk, "In bar", nil), said{text: "Done.", in: 10, out: 5})
	if asked := provider.raw[0]; !strings.Contains(asked, "Which unit?") || strings.Count(asked, "Open Devices.") != 1 {
		t.Errorf("the next reply was sent %s", asked)
	}

	// Automations being off is said as that, not as a permission the person lacks.
	exec(t, client, `update public.automation_settings set enabled = false`)
	provider.writes(ask(t, admin, talk, "Alert me", nil), to("automation", ""), said{text: "They are off.", in: 10, out: 5})
	if refused := provider.results(1); !strings.Contains(refused[len(refused)-1], `"switched_off"`) || !strings.Contains(refused[len(refused)-1], "Automations are turned off") {
		t.Errorf("with automations off it was answered %s", refused[len(refused)-1])
	}
	exec(t, client, `update public.automation_settings set enabled = true`)

	// Refused without changing anything.
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Workflow.manage')`)
	for name, each := range map[string]struct {
		step said
		code string
	}{
		"not permitted":     {to("automation", ""), "permission"},
		"not there":         {to("profile", "a5c0ffee-0000-4000-8000-00000000dead"), "not_found"},
		"the same work":     {to("profile", meterProfile), "conflict"},
		"an invented kind":  {to("dashboards", ""), "invalid_input"},
		"not an identifier": {to("profile", "the meter"), "invalid_input"},
	} {
		reply := ask(t, admin, talk, "Go on", nil)
		left := provider.writes(reply, each.step, said{text: "I stay here.", in: 10, out: 5})
		if left.Status != "completed" || left.Kind != "profile" || !strings.Contains(provider.raw[1], `\"code\":\"`+each.code+`\"`) {
			t.Errorf("%s: the reply is %+v, told %s", name, left, provider.raw[1])
		}
		if kept := value[string](t, client, `select outcome || ' ' || reason from public.assistant_activity where run_id = ?::uuid`, reply.id); kept != "refused "+each.code {
			t.Errorf("%s: kept as %s", name, kept)
		}
	}
}

// Onboarding waits while something else is asked (spec 045 US2): its questions, its proposal
// and what it remembers stay as they were, and the proposal then applies.
func Test_assistant_onboarding_waits_for_a_question_about_the_portal(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	artifact := value[string](t, client, `select a.uuid::text from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id
		join public.organizations o on o.id = p.organization_id where o.uuid = '5e4df502-c1d7-437b-a9a5-0a82240b21dc' and a.status = 'active' order by a.id desc limit 1`)
	onboards := func(action, arguments string) called {
		return called{"OnboardingTools", map[string]any{"action": action, "arguments_json": arguments}}
	}
	provider.writes(ask(t, admin, talk, "We have WM-200 water meters", map[string]any{"work": map[string]any{"kind": "onboarding"}}),
		said{calls: []called{onboards("propose_adapter", `{"mode":"create","name":"WM-200 meters","artifact_uuid":"`+artifact+`","source":{"type":"platform","topics":["meters/+/telemetry"]},"summary":"A data source for the meters"}`)}, in: 10, out: 5},
		said{calls: []called{onboards("ask_questions", `{"questions":[{"id":"units","prompt":"Which unit is the flow in?","required":true,"options":["L/min"]}]}`)}, in: 10, out: 5},
		said{text: "Is the flow in litres?", in: 10, out: 5})
	kept := func() string {
		return value[string](t, client, `select coalesce(s.state::text, '-') || ' ' || coalesce(s.sdk_conversation_id::text, '-') || ' ' || coalesce(s.device_adapter_id::text, '-') || ' ' ||
			(select string_agg(p.uuid::text || p.status || p.content_hash, ',') from public.device_adapter_proposals p where p.subject_id = s.id)
			from public.assistant_subjects s where s.conversation_id = ?::uuid and s.kind = 'onboarding'`, talk)
	}
	before := kept()
	if !strings.Contains(before, "Which unit is the flow in?") || !strings.Contains(before, "pending") {
		t.Fatalf("onboarding left %s", before)
	}

	left := provider.writes(ask(t, admin, talk, "How do I share a dashboard?", map[string]any{"work": map[string]any{"kind": "general"}}), said{text: "Open **Share**.", in: 10, out: 5})
	if left.Kind != "general" || left.Status != "completed" {
		t.Errorf("the question left %+v", left)
	}
	if after := kept(); after != before {
		t.Errorf("after the question onboarding is\n%s\nnot\n%s", after, before)
	}

	subject := value[string](t, client, `select id::text from public.assistant_subjects where conversation_id = ?::uuid and kind = 'onboarding'`, talk)
	left = provider.writes(ask(t, admin, talk, "Which unit is the flow in?\nL/min", map[string]any{"subject_id": subject, "answers": []any{map[string]any{"id": "units", "answer": "L/min"}}}),
		said{text: "Then review the data source.", in: 10, out: 5})
	if left.Kind != "onboarding" {
		t.Errorf("the answer left %+v", left)
	}
	// It goes on where it was, told of the question in between.
	if asked := provider.raw[0]; !strings.Contains(asked, "We have WM-200 water meters") || !strings.Contains(asked, "Is the flow in litres?") || !strings.Contains(asked, "How do I share a dashboard?") {
		t.Errorf("onboarding went on with %s", asked)
	}

	var proposal struct{ UUID, Hash string }
	if _, err := fmt.Sscan(value[string](t, client, `select uuid::text || ' ' || content_hash from public.device_adapter_proposals where conversation_id = ?::uuid`, talk), &proposal.UUID, &proposal.Hash); err != nil {
		t.Fatal(err)
	}
	answers(t, admin.Send(http.MethodPost, acmeTalks+"/"+talk+"/adapter-proposals/"+proposal.UUID+"/decision",
		map[string]any{"action": "apply", "content_hash": proposal.Hash, "request_id": "a5c0ffee-0000-4000-8000-0000000002e1"}, nil), http.StatusOK, `"applied"`, "WM-200 meters")
	if about := value[string](t, client, `select a.name from public.assistant_subjects s join public.device_adapters a on a.id = s.device_adapter_id where s.id = ?::uuid`, subject); about != "WM-200 meters" {
		t.Errorf("onboarding is about %s", about)
	}
}

// A conversation goes by its first question, until a person names it.
func Test_assistant_conversation_goes_by_its_first_question(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	called := func(talk string) string {
		return value[string](t, client, `select title from public.assistant_conversations where id = ?::uuid`, talk)
	}
	talk := talkTo(t, admin)
	provider.writes(ask(t, admin, talk, "How do I share a dashboard with the people who only work the night shift at the plant?\nThanks", nil), said{text: "Open **Share**.", in: 10, out: 5})
	if name := called(talk); name != "How do I share a dashboard with the people who only work the night…" {
		t.Errorf("the conversation is called %q", name)
	}
	provider.writes(ask(t, admin, talk, "And with everyone?", nil), said{text: "Choose **Everyone**.", in: 10, out: 5})
	if name := called(talk); !strings.HasPrefix(name, "How do I share") {
		t.Errorf("a later question renamed it to %q", name)
	}
	named := talkTo(t, admin)
	answers(t, admin.Send(http.MethodPatch, acmeTalks+"/"+named, map[string]any{"title": "New conversation"}, nil), http.StatusOK)
	provider.writes(ask(t, admin, named, "How do I invite someone?", nil), said{text: "Open **Members**.", in: 10, out: 5})
	if name := called(named); name != "New conversation" {
		t.Errorf("a person's name became %q", name)
	}
}

// Today's portal sends the page as text. Its replies stay on the conversation's own work.
func Test_assistant_reply_to_the_portal_before_does_not_change_work(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	res := admin.Send(http.MethodPost, acmeTalks+"/"+helpTalk+"/messages", map[string]any{"request_id": "a5c0ffee-0000-4000-8000-0000000002f7", "text": "How do I share?", "page_context": "dashboards"}, nil)
	answers(t, res, http.StatusAccepted)
	run := value[string](t, client, `select id::text from public.assistant_runs where request_id = 'a5c0ffee-0000-4000-8000-0000000002f7'`)
	provider.writes(&askedReply{id: run, status: res.Status}, said{text: "Open **Share**.", in: 10, out: 5})
	if tools := provider.tools(0); tools != "search_guides" {
		t.Errorf("the tools were %s", tools)
	}
	if events := provider.events(run, "subject") + provider.events(run, "tool"); events != "" {
		t.Errorf("events today's portal does not know: %s", events)
	}
}
