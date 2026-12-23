package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"app/domain/assistant"
	"app/tests"
)

// Access lost between asking the assistant and its answer: the reply a person may no
// longer have is never asked of the provider, and an answer from a guide they may no
// longer read is hidden.

func recordedRun(t *testing.T, name string) string {
	t.Helper()
	var job struct {
		Run string `json:"run"`
	}
	if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &job); err != nil {
		t.Fatal(err)
	}

	return job.Run
}

func Test_assistant_reply_stops_when_access_is_lost(t *testing.T) {
	const (
		ownedBy        = ` where user_id = (select c.user_id from public.assistant_conversations c join public.assistant_runs r on r.conversation_id = c.id where r.id = ?::uuid)`
		withoutMember  = `delete from public.organization_user` + ownedBy
		withoutDevices = `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name in ('Device.view', 'Workflow.manage')) and ?::uuid is not null`
	)
	for _, each := range []struct{ name, setup, reply, change string }{
		{"help, removed member", "assistant-help-replies.setup", "assistant-help-replies.supported", withoutMember},
		{"help, lost permission", "assistant-help-replies.setup", "assistant-help-replies.supported", withoutDevices},
		{"automation, removed member", "assistant-automation-replies.setup", "assistant-automation-replies.drafted", withoutMember},
		{"automation, lost permission", "assistant-automation-replies.setup", "assistant-automation-replies.drafted", withoutDevices},
	} {
		t.Run(each.name, func(t *testing.T) {
			client, provider := tests.NewWithProviders(t, helpRepliesEnvironment)
			exec(t, client, recordedSQL(t, each.setup))
			run := recordedRun(t, each.reply)
			exec(t, client, each.change, run)
			// No question is expected, so one fails the test.
			provider.Expect(each.reply, nil)
			if err := (assistant.RunAssistant{Run: run}).Handle(client.Context()); err != nil {
				t.Fatal(err)
			}
			provider.Done()
			if left := value[string](t, client, `select status || ' ' || cost_usd::float8 || ' ' || coalesce(answer, '') from public.assistant_runs where id = ?::uuid`, run); left != "failed 0 " {
				t.Errorf("the reply is left: %s", left)
			}
		})
	}
}

func Test_assistant_answer_is_hidden_when_its_guide_is_not_allowed(t *testing.T) {
	client, provider := tests.NewWithProviders(t, helpRepliesEnvironment)
	exec(t, client, recordedSQL(t, "assistant-help-replies.setup"))
	replayJob(t, client, provider, "assistant-help-replies.supported")
	run := recordedRun(t, "assistant-help-replies.supported")
	owner := tests.NewBrowser(t, client.Client)
	owner.SignIn("admin@example.test")
	path := value[string](t, client, `select '/api/v1/organizations/' || o.uuid || '/assistant/conversations/' || c.id from public.assistant_runs r
		join public.assistant_conversations c on c.id = r.conversation_id join public.organizations o on o.id = c.organization_id where r.id = ?::uuid`, run)
	shown := func() (answer any, title string) {
		t.Helper()
		res := owner.Send(http.MethodGet, path, nil, nil)
		var body struct {
			Data struct {
				Runs []struct {
					ID          string
					HelpAnswer  any                    `json:"help_answer"`
					HelpContext struct{ Title string } `json:"help_context"`
				}
			}
		}
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil || res.Status != http.StatusOK {
			t.Fatalf("the conversation: %d %s", res.Status, res.Body)
		}
		for _, each := range body.Data.Runs {
			if each.ID == run {
				return each.HelpAnswer, each.HelpContext.Title
			}
		}
		t.Fatalf("the reply is not listed: %s", res.Body)

		return nil, ""
	}
	if answer, title := shown(); answer == nil || title != "Devices" {
		t.Fatalf("the answer is %v, about %s", answer, title)
	}
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view')`)
	if answer, title := shown(); answer != nil || title != "Unavailable section" {
		t.Errorf("without Device.view the answer is %v, about %s", answer, title)
	}
}
