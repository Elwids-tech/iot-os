package feature_test

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

type citedAnswer struct {
	Answer    string
	Supported bool
	Citations []struct {
		ID string `json:"citation_id"`
	}
}

func citedIn(t *testing.T, left replied) citedAnswer {
	t.Helper()
	var answer citedAnswer
	if left.HelpAnswer == nil {
		t.Fatalf("no answer about the portal is kept: %+v", left)
	}
	if err := json.Unmarshal([]byte(*left.HelpAnswer), &answer); err != nil {
		t.Fatal(err)
	}

	return answer
}

// A model may write itself a note before it looks something up. That is no part of the
// answer, and is not shown. An answer it writes again after a tool counts once, as it was
// written last.
func Test_assistant_general_reply_leaves_out_notes(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	streamed := func(run string) string {
		return value[string](t, client, `select coalesce(string_agg(payload->>'delta', '' order by id), '') from public.assistant_events where run_id = ?::uuid and type = 'text_delta'`, run)
	}
	guides := []called{{"search_guides", map[string]any{"query": "add a device"}}}
	missing := []called{{"record_unmet", map[string]any{"wanted": "Make coffee", "nearest": "Nothing yet"}}}
	answer := said{text: "Open **Devices**. [guide:none]", in: 10, out: 5}
	long := "Devices are added in two ways.\n\nI will look up which."

	for name, one := range map[string]struct {
		steps []said
		want  string
		// shown is what was streamed, when that is not the answer.
		shown string
	}{
		"a note before a lookup":         {steps: []said{{text: "Same profile, so check the other; use its uuid.", calls: guides, in: 10, out: 5}, answer}, want: "Open **Devices**."},
		"notes before two lookups":       {steps: []said{{text: "First the one.", calls: guides, in: 10, out: 5}, {text: "Then the other.", calls: guides, in: 10, out: 5}, answer}, want: "Open **Devices**."},
		"an answer again after an offer": {steps: []said{{text: "It cannot do that yet.", calls: missing, in: 10, out: 5}, answer}, want: "Open **Devices**."},
		"nothing more after an offer":    {steps: []said{{text: "It cannot do that yet.", calls: missing, in: 10, out: 5}, {in: 10, out: 5}}, want: "It cannot do that yet."},
		"a long answer again":            {steps: []said{{text: long, calls: missing, in: 10, out: 5}, answer}, want: "Open **Devices**.", shown: long},
		"nothing more after a long one":  {steps: []said{{text: long, calls: missing, in: 10, out: 5}, {in: 10, out: 5}}, want: long},
		"an answer of a single line":     {steps: []said{answer}, want: "Open **Devices**."},
	} {
		t.Run(name, func(t *testing.T) {
			reply := ask(t, admin, talk, "How do I add a device?", nil)
			left := provider.writes(reply, one.steps...)
			if left.Status != "completed" || left.Answer != one.want {
				t.Errorf("the reply is %+v, not %q", left, one.want)
			}
			if one.shown == "" {
				one.shown = one.want
			}
			if text := streamed(reply.id); text != one.shown {
				t.Errorf("the person was streamed %q", text)
			}
		})
	}
}

// A reply that breaks off keeps the answer it had begun, without the note before it.
func Test_assistant_general_reply_breaks_off(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	reply := ask(t, admin, talkTo(t, admin), "How do I add a device?", nil)
	left := provider.writes(reply, said{text: "Check the guides first.", calls: []called{{"search_guides", map[string]any{"query": "add a device"}}}, in: 10, out: 5},
		said{text: "Open Dev", broken: "invalid_request_error"})
	if left.Status != "failed" || left.Answer != "Open Dev" {
		t.Errorf("the reply is %+v", left)
	}
}

// The general assistant answers from the guides the person may read, and names them.
func Test_assistant_general_reply_cites_the_guides(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	search := func(query string) said {
		return said{calls: []called{{"search_guides", map[string]any{"query": query}}}, in: 10, out: 5}
	}
	// The ids the provider is given are those it may cite.
	given := func() string {
		t.Helper()
		found := regexp.MustCompile(`\\"citation_id\\":\\"([^"\\]+)\\"`).FindStringSubmatch(provider.raw[len(provider.raw)-1])
		if found == nil {
			t.Fatalf("no excerpt was given: %s", provider.raw[len(provider.raw)-1])
		}

		return found[1]
	}
	provider.writes(ask(t, admin, talk, "How do I add a device?", nil), search("add a device"), said{text: "Open **Devices**.", in: 10, out: 5})
	id := given()

	reply := ask(t, admin, talk, "How do I add a device?", nil)
	left := provider.writes(reply, search("add a device"),
		said{text: "Open **Devices** [guide:" + id + "], then see [the docs](https://elsewhere.example.com). Lists use [brackets].", in: 10, out: 5})
	answer := citedIn(t, left)
	if left.Answer != "Open **Devices**, then see the docs. Lists use [brackets]." || answer.Answer != left.Answer || !answer.Supported || len(answer.Citations) != 1 || answer.Citations[0].ID != id {
		t.Errorf("the reply is %+v with %+v", left, answer)
	}
	if shown := provider.events(reply.id, "text_delta"); strings.Contains(shown, "guide:") {
		t.Errorf("a citation was shown as text: %s", shown)
	}

	// An excerpt of an earlier reply may be named again without another search.
	if answer := citedIn(t, provider.writes(ask(t, admin, talk, "Where was that?", nil), said{text: "In **Devices**. [guide:" + id + "]", in: 10, out: 5})); !answer.Supported || len(answer.Citations) != 1 {
		t.Errorf("an earlier excerpt is cited as %+v", answer)
	}
	// What the guides do not cover is said so. The excerpts found are the nearest there is.
	if answer := citedIn(t, provider.writes(ask(t, admin, talk, "Can it make coffee?", nil), search("coffee"), said{text: "The guides do not cover that. [guide:none]", in: 10, out: 5})); answer.Supported || answer.Answer != "The guides do not cover that." {
		t.Errorf("what is not in the guides is answered as %+v", answer)
	}
	// An answer resting on an excerpt nobody gave it is not shown.
	left = provider.writes(ask(t, admin, talk, "And tea?", nil), said{text: "Press **Tea**. [guide:tea#brewing]", in: 10, out: 5})
	if answer := citedIn(t, left); answer.Supported || strings.Contains(left.Answer, "Tea") || strings.Contains(answer.Answer, "Tea") {
		t.Errorf("an invented source leaves %+v", left)
	}

	// A guide that is closed to the person is not found, named or said again.
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view')`)
	provider.writes(ask(t, admin, talk, "How do I add a device?", nil), search("add a device"), said{text: "I cannot say.", in: 10, out: 5})
	if asked := provider.raw[1]; strings.Contains(asked, id) || strings.Contains(asked, "Open **Devices**, then") {
		t.Errorf("what is closed to the person was sent: %s", asked)
	}
}

// Asking about the portal can be off by itself (IOT_HELP_AI_ENABLED).
func Test_assistant_general_reply_when_help_is_off(t *testing.T) {
	client, provider := scriptedTalks(t, map[string]string{"IOT_HELP_AI_ENABLED": "false"})
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	if reply := ask(t, admin, talk, "How do I share?", nil); reply.status != http.StatusServiceUnavailable || !strings.Contains(reply.body, "Ask Help is unavailable") {
		t.Errorf("a question answered %d: %s", reply.status, reply.body)
	}
	// A captured sample is explained all the same, as the telemetry viewer always could.
	const capture, sample = "a5c0ffee-0000-4000-8000-00000000ca01", "a5c0ffee-0000-4000-8000-00000000ca02"
	provider.captures[capture+" 5e4df502-c1d7-437b-a9a5-0a82240b21dc"] = `{"data":{"samples":[{"id":"` + sample + `","topic":"line/1"}]}}`
	about := map[string]any{"evidence": map[string]any{"kind": "capture", "capture_uuid": capture, "message_id": sample}}
	if left := provider.writes(ask(t, admin, talk, "Why was this rejected?", about), said{text: "It was too old.", in: 10, out: 5}); left.Status != "completed" || left.Answer != "It was too old." {
		t.Errorf("a sample's question left %+v", left)
	}
	left := provider.writes(ask(t, admin, talk, "Add a group", map[string]any{"work": map[string]any{"kind": "profile", "uuid": meterProfile}}),
		said{calls: []called{{"switch_work", map[string]any{"kind": "general", "reason": "A question."}}}, in: 10, out: 5}, said{text: "Which group?", in: 10, out: 5})
	if left.Status != "completed" || left.Kind != "profile" || !strings.Contains(provider.raw[1], `\"code\":\"permission\"`) {
		t.Errorf("the profile's reply is %+v, told %s", left, provider.raw[1])
	}
}

const generalTools = "search_guides get_overview find_devices get_device_health get_measurements get_ingestion_diagnostics list_alerts list_sites list_places find_readings compare total_usage group_figures show_panel list_dashboards get_dashboard find_items draft_dashboard decide_draft record_unmet offer_tour read_thresholds propose_thresholds switch_work"

// The tools of every kind, in full: one that publishes, activates, deploys, deletes,
// shares, changes access or sends a command must not be added unnoticed (FR-038).
func Test_assistant_tools_are_these(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	for kind, want := range map[string]string{
		"general": generalTools, "profile": "ProfileAssistantTools ApplyProfileSection read_thresholds propose_thresholds switch_work",
		"onboarding": "OnboardingTools ProfileAssistantTools ApplyProfileSection read_thresholds propose_thresholds switch_work", "automation": "WorkflowAssistantTools switch_work",
	} {
		provider.writes(ask(t, admin, talk, "Hello", map[string]any{"work": map[string]any{"kind": kind}}), said{text: "Hello.", in: 10, out: 5})
		if tools := provider.tools(0); tools != want {
			t.Errorf("%s has %s", kind, tools)
		}
	}
}

// Each call leaves one row, with what it named and how it ended (FR-040).
func Test_assistant_activity_keeps_what_was_done(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	reply := ask(t, admin, talk, "Look at the meter", nil)
	provider.writes(reply,
		said{calls: []called{{"search_guides", map[string]any{"query": "private words"}}}, in: 10, out: 5},
		said{calls: []called{{"search_guides", map[string]any{"query": ""}}}, in: 10, out: 5},
		said{calls: []called{{"switch_work", map[string]any{"kind": "profile", "uuid": meterProfile, "reason": "private reason"}}}, in: 10, out: 5},
		said{calls: []called{{"ProfileAssistantTools", map[string]any{"action": "read_profile", "arguments_json": `{"uuid":"` + meterProfile + `"}`}}}, in: 10, out: 5},
		said{calls: []called{{"ProfileAssistantTools", map[string]any{"action": "drop private tables", "arguments_json": `{}`}}}, in: 10, out: 5},
		said{text: "Done.", in: 10, out: 5})
	kept := value[string](t, client, `select string_agg(tool || ' ' || outcome || ' ' || coalesce(reason, '-') || ' ' || targets::text, E'\n' order by id) from public.assistant_activity where run_id = ?::uuid`, reply.id)
	want := "search_guides answered - []\nsearch_guides refused invalid_input []\nswitch_work answered - [\"" + meterProfile + "\"]\nProfileAssistantTools.read_profile answered - [\"" + meterProfile + "\"]\nProfileAssistantTools "
	if !strings.HasPrefix(kept, want) || strings.Count(kept, "\n") != 4 {
		t.Errorf("kept is\n%s", kept)
	}
	if all := value[string](t, client, `select string_agg(a::text, '') from public.assistant_activity a`); strings.Contains(all, "private") {
		t.Errorf("what was asked is kept: %s", all)
	}
	if events := provider.events(reply.id, "tool"); strings.Count(events, "\n") != 4 || !strings.Contains(events, "Searching the guides") || strings.Contains(events, "private") {
		t.Errorf("the tool events are %s", events)
	}
}

func Test_assistant_reply_when_the_provider_is_busy(t *testing.T) {
	for name, environment := range map[string]map[string]string{
		"openai":    {"IOT_ASSISTANT_PROVIDER": "openai", "OPENAI_API_KEY": "sk-recorded-environment-0003"},
		"anthropic": {"IOT_ASSISTANT_PROVIDER": "anthropic"},
	} {
		kind := map[string]string{"openai": "server_is_overloaded", "anthropic": "overloaded_error"}[name]
		t.Run(name, func(t *testing.T) {
			client, provider := scriptedTalks(t, environment)
			exec(t, client, `delete from public.assistant_settings`)
			admin := signedInPerson(t, client, "admin@example.test")
			talk := talkTo(t, admin)

			// Nothing of the step was shown yet, so it is sent once more, as it was.
			left := provider.writes(ask(t, admin, talk, "How do I add a device?", nil),
				said{calls: []called{{"search_guides", map[string]any{"query": "add a device"}}}, in: 10, out: 5}, said{broken: kind}, said{text: "Open **Devices**.", in: 10, out: 5})
			if left.Status != "completed" || left.Answer != "Open **Devices**." {
				t.Errorf("after a second try the reply is %+v", left)
			}
			if len(provider.raw) != 3 || provider.raw[1] != provider.raw[2] {
				t.Errorf("the step was not sent again as it was: %d requests", len(provider.raw))
			}
			// Once, not until it works.
			if left := provider.writes(ask(t, admin, talk, "And a gateway?", nil), said{broken: kind}, said{broken: kind}); left.Status != "failed" {
				t.Errorf("after two failures the reply is %+v", left)
			}
			// What the person has read is not written again, and a wrong request stays wrong.
			for _, step := range []said{{text: "Open", broken: kind}, {broken: "invalid_request_error"}} {
				if left := provider.writes(ask(t, admin, talk, "And a site?", nil), step); left.Status != "failed" {
					t.Errorf("the reply after %+v is %+v", step, left)
				}
			}
		})
	}
}
