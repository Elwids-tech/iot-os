package feature_test

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
)

// What a reply costs (spec 045, research R2).
func Test_assistant_reply_marks_what_the_provider_keeps(t *testing.T) {
	client, provider := scriptedTalks(t, map[string]string{"IOT_ASSISTANT_PROVIDER": "anthropic", "IOT_ASSISTANT_MODEL": "claude-opus-5-5"})
	admin := signedInPerson(t, client, "admin@example.test")
	talk := talkTo(t, admin)
	search := said{calls: []called{{"search_guides", map[string]any{"query": "share a dashboard"}}}, in: 1000, out: 100, write: 4000}

	left := provider.writes(ask(t, admin, talk, "How do I share a dashboard?", nil), search, said{text: "Open it. [guide:none]", in: 200, out: 300, read: 4000, write: 500})
	// In, five-minute writes, reads and out, in USD per million tokens: 4, 5, 0.20 and 20.
	if want := (1200*4 + 4500*5 + 4000*0.20 + 400*20) / 1e6; left.Status != "completed" || math.Abs(left.Cost-want) > 1e-6 {
		t.Errorf("the reply is %+v, and should cost %v", left, want)
	}
	marks := func(request int) int {
		return strings.Count(provider.raw[request], `"cache_control":{"type":"ephemeral"}`)
	}
	for i := range provider.asked {
		system := provider.asked[i]["system"].([]any)
		messages := provider.asked[i]["messages"].([]any)
		last := messages[len(messages)-1].(map[string]any)["content"].([]any)
		if marks(i) != 2 || system[len(system)-1].(map[string]any)["cache_control"] == nil || last[len(last)-1].(map[string]any)["cache_control"] == nil {
			t.Errorf("request %d has %d marks: %s", i, marks(i), provider.raw[i])
		}
	}

	// Another question, on another page, starts with the same bytes.
	first := provider.asked[0]
	provider.writes(ask(t, admin, talkTo(t, admin), "What is a site?", map[string]any{"page_context": map[string]any{"page": "dashboards"}}), said{text: "A place.", in: 10, out: 5})
	for _, part := range []string{"tools", "system"} {
		one, _ := json.Marshal(first[part])
		two, _ := json.Marshal(provider.asked[0][part])
		if string(one) != string(two) {
			t.Errorf("the %s of two replies differ:\n%s\n%s", part, one, two)
		}
	}
	if !reflect.DeepEqual(first["model"], provider.asked[0]["model"]) {
		t.Error("the model differs")
	}
}

func Test_assistant_reply_is_told_to_finish_and_stopped(t *testing.T) {
	const told = "used most of what it may cost or take"
	search := func(in int) said {
		return said{text: "Looking.", calls: []called{{"search_guides", map[string]any{"query": "devices"}}}, in: in, out: 10}
	}
	for _, provider := range []string{"openai", "anthropic"} {
		t.Run(provider, func(t *testing.T) {
			model, price := "gpt-5.4-mini-2026-03-17", 0.75
			if provider == "anthropic" {
				model, price = "claude-opus-5-5", 4.0
			}
			client, script := scriptedTalks(t, map[string]string{"IOT_ASSISTANT_PROVIDER": provider, "IOT_ASSISTANT_MODEL": model})
			admin := signedInPerson(t, client, "admin@example.test")
			// The limit is $0.25: 72% of it, then a little.
			most := int(0.72 * 0.25 / price * 1e6)
			talk := talkTo(t, admin)
			left := script.writes(ask(t, admin, talk, "Tell me all", nil), search(10), search(most), search(10), said{text: "That is what I have.", in: 10, out: 5})
			if left.Status != "completed" {
				t.Errorf("the reply is %+v", left)
			}
			for i, want := range []bool{false, false, true, true} {
				// Told once: the last request repeats the note of the one before it.
				if got := strings.Count(script.raw[i], told); got > 1 || (got == 1) != want {
					t.Errorf("request %d was told %d times", i, got)
				}
			}
			// The note is not remembered as said by anyone.
			script.writes(ask(t, admin, talk, "And?", nil), said{text: "No more.", in: 10, out: 5})
			if strings.Contains(script.raw[0], told) {
				t.Error("the note is remembered")
			}

			over := ask(t, admin, talk, "Again", nil)
			left = script.writes(over, search(int(1.1*0.25/price*1e6)))
			if left.Status != "failed" || left.Code != "assistant.run_budget" || left.Answer != "Looking." || left.Cost < 0.27 {
				t.Errorf("over its limit the reply is %+v", left)
			}
		})
	}
}
