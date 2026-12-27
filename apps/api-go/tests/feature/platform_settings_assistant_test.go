package feature_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"app/support/platformsettings"
	"app/tests"
)

// The assistant and its answers about the portal on the Platform features page (spec 049, US2).

// lacks is whether the setting cannot be turned on for that reason.
func (s platformSetting) lacks(reason string) bool {
	return !s.Available && s.Reason != nil && *s.Reason == reason
}

func refuses(t *testing.T, super *tests.Browser, key, said string) {
	t.Helper()
	res := super.Send(http.MethodPut, platformSettings+"/"+key, map[string]any{"value": true, "revision": settingsOf(t, super)[key].Revision}, nil)
	if res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, said) {
		t.Errorf("turning %s on answered %d: %s", key, res.Status, res.Body)
	}
}

// A saved switch decides on the next request, with no restart, and nothing is lost while the
// assistant is off.
func Test_v1_admin_platformSetting_assistant_off_and_on(t *testing.T) {
	client, provider := scriptedTalks(t, map[string]string{"IOT_ASSISTANT_ENABLED": "false", "IOT_HELP_AI_ENABLED": "false"})
	mona, admin := superIn(t, client), signedInPerson(t, client, "admin@example.test")
	first := settingsOf(t, mona)
	if on := first["assistant"]; on.Value || !on.Available || !on.Working || len(on.Effects) != 0 {
		t.Errorf("the assistant, off with a key: %+v", on)
	}
	if help := first["assistant_help"]; help.Value || !help.lacks("assistant_off") || !help.Working {
		t.Errorf("answers about the portal, with the assistant off: %+v", help)
	}
	refuses(t, mona, "assistant_help", "The assistant is off")

	talk := talkTo(t, admin)
	question := func() *askedReply { return ask(t, admin, talk, "How do I share?", nil) }
	off := question()
	if off.status != http.StatusServiceUnavailable {
		t.Fatalf("a message while the server has the assistant off answered %d: %s", off.status, off.body)
	}

	turn(t, mona, "assistant", true)
	// On, but not for questions about the portal.
	if reply := question(); reply.status != http.StatusServiceUnavailable || !strings.Contains(reply.body, "Ask Help is unavailable") {
		t.Errorf("a question with only the assistant on answered %d: %s", reply.status, reply.body)
	}
	if help := settingsOf(t, mona)["assistant_help"]; !help.Available || help.Reason != nil {
		t.Errorf("answers about the portal, with the assistant on: %+v", help)
	}
	turn(t, mona, "assistant_help", true)
	if left := provider.writes(question(), said{text: "Open the dashboard, then Share.", in: 10, out: 5}); left.Status != "completed" {
		t.Errorf("the reply left %+v", left)
	}
	kept := count(t, client, "agent_conversation_messages", "true")

	turn(t, mona, "assistant", false)
	if reply := question(); reply.status != off.status || reply.body != off.body {
		t.Errorf("turned off, a message answered %d %s, and %d %s while the server had it off", reply.status, reply.body, off.status, off.body)
	}
	if now := count(t, client, "agent_conversation_messages", "true"); now != kept || kept == 0 {
		t.Errorf("%d messages kept of %d", now, kept)
	}
	if res := admin.Send(http.MethodGet, acmeTalks+"/"+talk, nil, nil); res.Status != http.StatusOK || !strings.Contains(res.Body, "then Share.") {
		t.Errorf("the conversation answered %d: %s", res.Status, res.Body)
	}
	// Its answers about the portal stay on, and say that they do not work.
	if help := settingsOf(t, mona)["assistant_help"]; !help.Value || help.Working || !help.lacks("assistant_off") {
		t.Errorf("answers about the portal, once the assistant is off: %+v", help)
	}
	turn(t, mona, "assistant", true)
	if left := provider.writes(question(), said{text: "As before.", in: 10, out: 5}); left.Status != "completed" {
		t.Errorf("turned on again, the reply left %+v", left)
	}
	if got, want := settingEntries(t, client), []string{"assistant false true saved", "assistant_help false true saved", "assistant true false saved", "assistant false true saved"}; !reflect.DeepEqual(got, want) {
		t.Errorf("recorded %q, want %q", got, want)
	}
}

// The worker that writes a reply is another process, which may have read the switches just
// before they were turned on.
func Test_v1_admin_platformSetting_assistant_worker_reads_the_change(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	admin := signedInPerson(t, client, "admin@example.test")
	reply := ask(t, admin, talkTo(t, admin), "How do I share?", nil)
	savePlatformSetting(t, client, "assistant", "false")
	platformsettings.Forget(client.Context())
	if platformsettings.Effective(client.Context()).Assistant {
		t.Fatal("the worker did not read that the assistant is off")
	}
	savePlatformSetting(t, client, "assistant", "true")
	if left := provider.writes(reply, said{text: "Open the dashboard, then Share.", in: 10, out: 5}); left.Status != "completed" {
		t.Errorf("the reply left %+v", left)
	}
}

// The key that counts is the chosen provider's, saved in the admin app or the server's.
func Test_v1_admin_platformSetting_assistant_needs_a_provider_key(t *testing.T) {
	env := func(more map[string]string) map[string]string {
		all := map[string]string{"IOT_ASSISTANT_ENABLED": "false", "IOT_ASSISTANT_PROVIDER": "openai", "OPENAI_API_KEY": "", "ANTHROPIC_API_KEY": "sk-ant-example-0001"}
		for name, value := range more {
			all[name] = value
		}

		return all
	}
	t.Run("another provider's does not count", func(t *testing.T) {
		client := tests.NewWithEnv(t, env(nil))
		mona := superIn(t, client)
		if got := settingsOf(t, mona)["assistant"]; got.Value || !got.lacks("no_provider_key") || !got.Working {
			t.Errorf("without a key: %+v", got)
		}
		refuses(t, mona, "assistant", "provider has no key")

		// Choosing the provider that has one is enough.
		body := map[string]any{"provider": "anthropic", "model": "claude-haiku-5-5", "daily_budget_usd": 5, "run_budget_usd": 0.25, "revision": 0}
		if res := mona.Send(http.MethodPut, "/api/v1/admin/assistant-settings", body, nil); res.Status != http.StatusOK {
			t.Fatalf("the provider was not chosen: %d %s", res.Status, res.Body)
		}
		if on := turn(t, mona, "assistant", true); !on.Value || !on.Available || !on.Working {
			t.Errorf("with a key: %+v", on)
		}
	})
	t.Run("a saved one does", func(t *testing.T) {
		client := tests.NewWithEnv(t, env(nil))
		mona := superIn(t, client)
		body := map[string]any{"provider": "openai", "model": "gpt-5.4-mini-2026-03-17", "daily_budget_usd": 5, "run_budget_usd": 0.25, "revision": 0, "api_key": "sk-example-saved-key-0001"}
		if res := mona.Send(http.MethodPut, "/api/v1/admin/assistant-settings", body, nil); res.Status != http.StatusOK {
			t.Fatalf("the key was not saved: %d %s", res.Status, res.Body)
		}
		turn(t, mona, "assistant", true)

		// One this server cannot open is no key. The page still answers, and the assistant and
		// everything else can be turned off.
		exec(t, client, `update public.assistant_provider_keys set api_key = 'unreadable'`)
		if got := settingsOf(t, mona)["assistant"]; !got.Value || got.Working || !got.lacks("no_provider_key") {
			t.Errorf("with an unreadable key: %+v", got)
		}
		turn(t, mona, "assistant", false)
		refuses(t, mona, "assistant", "provider has no key")
	})
	t.Run("on without one", func(t *testing.T) {
		client := tests.NewWithEnv(t, env(map[string]string{"IOT_ASSISTANT_ENABLED": "true"}))
		mona := superIn(t, client)
		if got := settingsOf(t, mona)["assistant"]; !got.Value || got.Working || !got.lacks("no_provider_key") {
			t.Errorf("on by the server without a key: %+v", got)
		}
		turn(t, mona, "assistant", false)
		if res := mona.Send(http.MethodDelete, platformSettings+"/assistant?revision=1", nil, nil); res.Status != http.StatusUnprocessableEntity {
			t.Errorf("following a server that has it on answered %d: %s", res.Status, res.Body)
		}
	})
}
