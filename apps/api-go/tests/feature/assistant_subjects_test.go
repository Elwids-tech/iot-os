package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"go.laravel.com/db"

	"app/database/platform"
	"app/tests"
)

// The subjects of a conversation (spec 045, ADR-067): what the migration makes of the
// conversations there are, the rules of a subject, and who may open what.

const (
	acmeAssistant = "/api/v1/organizations/5e4df502-c1d7-437b-a9a5-0a82240b21dc/assistant"
	acmeTalks     = acmeAssistant + "/conversations"
	// Recorded conversations, by what they are about (assistant-conversations.setup).
	profileTalk    = "a5c0ffee-0000-4000-8000-0000000000a1"
	emptyTalk      = "a5c0ffee-0000-4000-8000-0000000000a2"
	helpTalk       = "a5c0ffee-0000-4000-8000-0000000000a3"
	automationTalk = "a5c0ffee-0000-4000-8000-0000000000a4"
	onboardingTalk = "a5c0ffee-0000-4000-8000-0000000000a5"
	secondSubject  = "a5c0ffee-0000-4000-8000-0000000005a1"
	meterProfile   = "1bb479ae-715a-45cb-987b-261f6db5a231"
	pumpWatch      = "a5c0ffee-0000-4000-8000-00000000f101"
	tankDecoder    = "a5c0ffee-0000-4000-8000-00000000ad01"
)

// assistantTalks is the application with the recorded conversations and data sources on.
func assistantTalks(t *testing.T) *laraveltest.Client {
	t.Helper()
	environment := map[string]string{"IOT_ADAPTERS_ENABLED": "true", "QUEUE_CONNECTION": "database"}
	for name, value := range conversationsEnvironment {
		environment[name] = value
	}
	client := tests.NewWithEnv(t, environment)
	exec(t, client, recordedSQL(t, "assistant-conversations.setup"))

	return client
}

type shownSubject struct {
	ID, Kind         string
	Target           *struct{ UUID, Name string }
	Removed, Allowed bool
	State            json.RawMessage
}

type shownTalk struct {
	ID, Title, Scope string
	SharePage        bool    `json:"share_page"`
	ProfileUUID      *string `json:"profile_uuid"`
	WorkflowUUID     *string `json:"workflow_uuid"`
	Subjects         []shownSubject
	Runs             []struct{ Prompt, Answer string }
	Proposals        []struct {
		ID, Status, Summary string
		SubjectID           string `json:"subject_id"`
		Changes             []any
		Before              any
	}
	AdapterProposals []struct {
		Summary string
		Code    *string
		Source  any
	} `json:"adapter_proposals"`
}

// openTalk opens a conversation, which must answer 200.
func openTalk(t *testing.T, browser *tests.Browser, id string) shownTalk {
	t.Helper()
	res := browser.Send(http.MethodGet, acmeTalks+"/"+id, nil, nil)
	answers(t, res, http.StatusOK)
	var body struct{ Data shownTalk }
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}

	return body.Data
}

// secondAbout gives the profile conversation a second subject, the automation, with a
// proposal of its own, last worked on.
func secondAbout(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	exec(t, client, `insert into public.assistant_subjects (id, conversation_id, kind, automation_workflow_id, had_target, state, last_used_at, created_at)
		select '`+secondSubject+`', '`+profileTalk+`', 'automation', id, true, '{"draft":"secret plan"}', '2026-01-10 10:00:00', '2026-01-10 10:00:00'
		from public.automation_workflows where uuid = '`+pumpWatch+`'`)
	exec(t, client, `insert into public.assistant_proposals (id, conversation_id, subject_id, section, status, summary, draft_revision, content_hash, changes, before, evidence, created_at, updated_at)
		values ('a5c0ffee-0000-4000-8000-0000000004f9', '`+profileTalk+`', '`+secondSubject+`', 'automation', 'pending', 'Alert on the pump', 1, repeat('7', 64),
			'[{"values":{"name":"secret change"}}]', '{"was":"secret before"}', '[]', '2026-01-10 10:00:01', '2026-01-10 10:00:01')`)
}

// A database with conversations of every kind, from before subjects.
func Test_assistant_subjects_are_made_of_the_conversations_there_are(t *testing.T) {
	conn := emptyDatabase(t, "api_go_platform_subjects")
	every := platform.All
	t.Cleanup(func() { platform.All = every })
	platform.All = nil
	if _, err := migratePlatform(conn); err != nil {
		t.Fatal(err)
	}
	ctx := conn.Context(context.Background())
	if _, err := db.Exec(ctx, `
		insert into public.billing_accounts (id, uuid, name) values (1, gen_random_uuid(), 'Acme');
		insert into public.organizations (id, uuid, name, slug, billing_account_id) values (1, gen_random_uuid(), 'Acme', 'acme', 1);
		insert into public.users (id, name, email, password) values (1, 'Asha', 'asha@example.test', 'x');
		insert into public.device_profiles (id, uuid, organization_id, code, name) values (1, gen_random_uuid(), 1, 'meter', 'Meter');
		insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, compiled_at) values (1, gen_random_uuid(), 1, 1, repeat('a', 64), '{}', now());
		insert into public.device_adapters (id, uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, created_by) values (1, gen_random_uuid(), 1, 1, 'Tank', 'x', '[]', '{}', 1);
		insert into public.automation_workflows (id, uuid, organization_id, name, workflow, definition, definition_hash) values (1, gen_random_uuid(), 1, 'Watch', '{}', '{}', repeat('b', 64));
		insert into public.assistant_conversations (id, organization_id, user_id, title, scope, device_profile_id, device_adapter_id, automation_workflow_id, onboarding_state, created_at, updated_at) values
			('00000000-0000-4000-8000-000000000001', 1, 1, 'Profile', 'profile', 1, null, null, '{"b":1,  "a":2}', '2026-01-01', '2026-01-02'),
			('00000000-0000-4000-8000-000000000002', 1, 1, 'Help', 'help', null, null, null, null, '2026-01-01', '2026-01-02'),
			('00000000-0000-4000-8000-000000000003', 1, 1, 'Automation', 'automation', null, null, 1, null, '2026-01-01', '2026-01-02'),
			('00000000-0000-4000-8000-000000000004', 1, 1, 'Onboarding', 'onboarding', 1, 1, null, '{"step":"fixtures"}', '2026-01-01', '2026-01-02');
		insert into public.assistant_runs (id, conversation_id, request_id, prompt) select gen_random_uuid(), id, gen_random_uuid(), 'Hello' from public.assistant_conversations, generate_series(1, 2);
		insert into public.assistant_sources (id, conversation_id, name, mime, path, size, sha256) values (gen_random_uuid(), '00000000-0000-4000-8000-000000000001', 'a.pdf', 'application/pdf', 'a', 1, 'x');
		insert into public.assistant_proposals (id, conversation_id, section, summary, content_hash, changes, before)
			values (gen_random_uuid(), '00000000-0000-4000-8000-000000000001', 'identity', 'Name', repeat('c', 64), '[]', '{}');
		insert into public.device_adapter_proposals (uuid, conversation_id, user_id, summary, evidence, content_hash)
			values (gen_random_uuid(), '00000000-0000-4000-8000-000000000004', 1, 'Decode', '[]', repeat('d', 64))`); err != nil {
		t.Fatal(err)
	}
	const counts = `select (select count(*) from public.assistant_conversations) || ' ' || (select count(*) from public.assistant_runs) || ' ' || (select count(*) from public.assistant_sources)
		|| ' ' || (select count(*) from public.assistant_proposals) || ' ' || (select count(*) from public.device_adapter_proposals)`
	read := func(query string) string {
		t.Helper()
		found, err := db.SelectOne[string](ctx, query)
		if err != nil {
			t.Fatal(err)
		}

		return found
	}
	before := read(counts)

	platform.All = every
	if _, err := migratePlatform(conn); err != nil {
		t.Fatal(err)
	}
	if after := read(counts); before != "4 8 1 1 1" || after != before {
		t.Errorf("before %s, after %s", before, after)
	}
	if kinds := read(`select string_agg(c.title || ':' || s.kind || ':' || s.had_target, ' ' order by c.id) from public.assistant_conversations c join public.assistant_subjects s on s.conversation_id = c.id`); kinds !=
		"Profile:profile:true Help:general:false Automation:automation:true Onboarding:onboarding:true" {
		t.Errorf("the subjects are %s", kinds)
	}
	if state := read(`select state::text from public.assistant_subjects where kind = 'profile'`); state != `{"b":1,  "a":2}` {
		t.Errorf("the state became %s", state)
	}
	if stray := read(`select count(*)::text from (select subject_id, conversation_id from public.assistant_runs union all select subject_id, conversation_id from public.assistant_proposals
		union all select subject_id, conversation_id from public.device_adapter_proposals) r left join public.assistant_subjects s on s.id = r.subject_id where s.conversation_id is distinct from r.conversation_id`); stray != "0" {
		t.Errorf("%s replies and proposals lack the subject of their conversation", stray)
	}
}

func Test_assistant_subjects_have_one_target_each(t *testing.T) {
	client := assistantTalks(t)
	admin := signedInPerson(t, client, "admin@example.test")
	for _, id := range []string{profileTalk, helpTalk} {
		openTalk(t, admin, id)
	}
	secondAbout(t, client)
	for name, statement := range map[string]string{
		"a second general subject": `insert into public.assistant_subjects (id, conversation_id, kind, last_used_at) values (gen_random_uuid(), '` + helpTalk + `', 'general', now())`,
		"a target twice": `insert into public.assistant_subjects (id, conversation_id, kind, automation_workflow_id, had_target, last_used_at)
			select gen_random_uuid(), conversation_id, kind, automation_workflow_id, true, now() from public.assistant_subjects where id = '` + secondSubject + `'`,
		"an unknown kind": `insert into public.assistant_subjects (id, conversation_id, kind, last_used_at) values (gen_random_uuid(), '` + helpTalk + `', 'billing', now())`,
	} {
		if _, err := db.Exec(client.Context(), statement); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}

	// The subject last worked on is what the older fields say; both are listed.
	talk := openTalk(t, admin, profileTalk)
	if len(talk.Subjects) != 2 || talk.Subjects[0].Kind != "profile" || talk.Subjects[1].Kind != "automation" || talk.Scope != "automation" || talk.ProfileUUID != nil || !talk.SharePage {
		t.Fatalf("the conversation is %+v", talk)
	}
	if first := talk.Subjects[0].Target; first == nil || first.UUID != meterProfile || first.Name != "Meter" {
		t.Errorf("the first subject is about %+v", first)
	}

	// A decision belongs to the proposal's subject: this one is the editor's, whichever
	// was last worked on, and no other conversation knows it.
	exec(t, client, `update public.assistant_subjects set last_used_at = '2026-01-10 11:00:00' where id = '`+profileTalk+`'`)
	decision := map[string]any{"decision": "approve", "content_hash": strings.Repeat("7", 64), "request_id": "a5c0ffee-0000-4000-8000-0000000002f1"}
	const proposal = "/proposals/a5c0ffee-0000-4000-8000-0000000004f9/decision"
	answers(t, admin.Send(http.MethodPost, acmeTalks+"/"+profileTalk+proposal, decision, nil), http.StatusUnprocessableEntity, "automation editor")
	answers(t, admin.Send(http.MethodPost, acmeTalks+"/"+emptyTalk+proposal, decision, nil), http.StatusNotFound)

	// A deleted target is shown as removed, not as none yet.
	exec(t, client, `delete from public.automation_workflows where uuid = '`+pumpWatch+`'`)
	if gone := openTalk(t, admin, profileTalk).Subjects[1]; !gone.Removed || gone.Target != nil {
		t.Errorf("the deleted automation is %+v", gone)
	}
	if none := openTalk(t, admin, emptyTalk).Subjects[0]; none.Removed || none.Target != nil {
		t.Errorf("a profile that is not made yet is %+v", none)
	}
}

func Test_assistant_subjects_open_for_their_person_only(t *testing.T) {
	client := assistantTalks(t)
	admin, viewer := signedInPerson(t, client, "admin@example.test"), signedInPerson(t, client, "viewer@example.test")
	openTalk(t, admin, profileTalk)
	secondAbout(t, client)

	// Another person of the organization, and the person in another organization.
	for _, sent := range []struct {
		method, path string
		body         any
	}{{http.MethodGet, "", nil}, {http.MethodPatch, "", map[string]any{"title": "Mine"}}, {http.MethodDelete, "", nil}, {http.MethodGet, "/events", nil}} {
		answers(t, viewer.Send(sent.method, acmeTalks+"/"+profileTalk+sent.path, sent.body, nil), http.StatusNotFound)
		elsewhere := strings.Replace(acmeTalks, "5e4df502-c1d7-437b-a9a5-0a82240b21dc", "273b9281-7968-4d18-bac3-c5c9c9bedf5b", 1)
		answers(t, admin.Send(sent.method, elsewhere+"/"+profileTalk+sent.path, sent.body, nil), http.StatusNotFound)
	}

	// Each proposal names its own work.
	for _, each := range openTalk(t, admin, profileTalk).Proposals {
		if mine := each.Summary == "Alert on the pump"; mine != (each.SubjectID == secondSubject) || !mine && each.SubjectID != profileTalk {
			t.Errorf("the proposal %q belongs to %s", each.Summary, each.SubjectID)
		}
	}

	// Without the subject's permission what was said stays, and nothing it held is shown.
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Workflow.manage')`)
	res := admin.Send(http.MethodGet, acmeTalks+"/"+profileTalk, nil, nil)
	answers(t, res, http.StatusOK, "I proposed a temperature parameter.", "Alert on the pump")
	if strings.Contains(res.Body, "secret") || strings.Contains(res.Body, pumpWatch) || strings.Contains(res.Body, "Pump watch") {
		t.Errorf("the answer holds what the person may not see: %s", res.Body)
	}
	talk := openTalk(t, admin, profileTalk)
	if !talk.Subjects[0].Allowed || talk.Subjects[1].Allowed || string(talk.Subjects[1].State) != "null" {
		t.Errorf("the subjects are %+v", talk.Subjects)
	}
	answers(t, admin.Send(http.MethodPost, acmeTalks+"/"+profileTalk+"/proposals/a5c0ffee-0000-4000-8000-0000000004f9/decision",
		map[string]any{"decision": "reject", "content_hash": strings.Repeat("7", 64), "request_id": "a5c0ffee-0000-4000-8000-0000000002f1"}, nil), http.StatusForbidden)
	answers(t, admin.Send(http.MethodPatch, acmeTalks+"/"+profileTalk, map[string]any{"title": "Still mine"}, nil), http.StatusOK, `"title":"Still mine"`)

	// An onboarding proposal without the right to make data sources.
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name like 'Device%')`)
	held := openTalk(t, admin, onboardingTalk)
	if held.Subjects[0].Allowed || len(held.AdapterProposals) == 0 {
		t.Fatalf("the onboarding is %+v", held)
	}
	for _, each := range held.AdapterProposals {
		if each.Summary == "" || each.Code != nil || each.Source != nil {
			t.Errorf("a proposal shows %+v", each)
		}
	}
}

func Test_assistant_update_names_a_conversation(t *testing.T) {
	client := assistantTalks(t)
	admin := signedInPerson(t, client, "admin@example.test")
	const path = acmeTalks + "/" + emptyTalk
	for name, body := range map[string]map[string]any{"nothing": {}, "no name": {"title": ""}, "a long name": {"title": strings.Repeat("é", 121)}, "no choice": {"share_page": nil}, "a word": {"share_page": "maybe"}} {
		if res := admin.Send(http.MethodPatch, path, body, nil); res.Status != http.StatusUnprocessableEntity {
			t.Errorf("%s answered %d: %s", name, res.Status, res.Body)
		}
	}
	answers(t, admin.Send(http.MethodPatch, path, map[string]any{"title": strings.Repeat("é", 120)}, nil), http.StatusOK, `"share_page":true`)
	answers(t, admin.Send(http.MethodPatch, path, map[string]any{"title": "Boiler house", "share_page": false}, nil), http.StatusOK, `"title":"Boiler house"`, `"share_page":false`,
		// Naming it does not move it up the list.
		`"updated_at":"2026-01-10T09:04:00+00:00"`)
	if kept := value[bool](t, client, `select titled_by_person from public.assistant_conversations where id = '`+emptyTalk+`'`); !kept {
		t.Error("the name is not marked as the person's")
	}
	if talk := openTalk(t, admin, emptyTalk); talk.Title != "Boiler house" || talk.SharePage {
		t.Errorf("the conversation is %+v", talk)
	}
	stranger := tests.NewBrowser(t, client.Client)
	stranger.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	answers(t, stranger.Send(http.MethodPatch, path, map[string]any{"title": "x"}, nil), http.StatusUnauthorized)
	answers(t, signedInPerson(t, client, "nobody@example.test").Send(http.MethodPatch, path, map[string]any{"title": "x"}, nil), http.StatusForbidden)
	admin.SendToken = false
	answers(t, admin.Send(http.MethodPatch, path, map[string]any{"title": "x"}, nil), 419)
}

func Test_assistant_destroy_deletes_what_each_subject_remembers(t *testing.T) {
	client := assistantTalks(t)
	admin := signedInPerson(t, client, "admin@example.test")
	openTalk(t, admin, profileTalk)
	secondAbout(t, client)
	exec(t, client, `insert into public.agent_conversations (id, participant_type, participant_id, title, created_at, updated_at)
		values ('a5c0ffee-0000-4000-8000-00000000a9f1', 'user', 1, 'Pump', now(), now())`)
	exec(t, client, `update public.assistant_subjects set sdk_conversation_id = 'a5c0ffee-0000-4000-8000-00000000a9f1' where id = '`+secondSubject+`'`)
	// An automation's conversation goes too, once its reply has ended.
	exec(t, client, `update public.assistant_runs set reserved_usd = 0.25 where conversation_id = '`+automationTalk+`'`)
	answers(t, admin.Send(http.MethodDelete, acmeTalks+"/"+automationTalk, nil, nil), http.StatusConflict, "Wait until the worker has stopped")
	exec(t, client, `update public.assistant_runs set reserved_usd = 0, status = 'failed'`)
	for _, id := range []string{automationTalk, profileTalk} {
		answers(t, admin.Send(http.MethodDelete, acmeTalks+"/"+id, nil, nil), http.StatusNoContent)
	}
	if left := value[int](t, client, `select (select count(*) from public.agent_conversations where id in ('a5c0ffee-0000-4000-8000-00000000a9e1', 'a5c0ffee-0000-4000-8000-00000000a9f1'))
		+ (select count(*) from public.assistant_subjects where conversation_id in ('`+profileTalk+`', '`+automationTalk+`'))`); left != 0 {
		t.Errorf("%d records of the deleted conversations are left", left)
	}
}

// The one list of the assistant (spec 045): every kind, with search, a filter and pages.
func Test_assistant_index_lists_every_kind(t *testing.T) {
	client := assistantTalks(t)
	admin := signedInPerson(t, client, "admin@example.test")
	type page struct {
		Data []struct{ ID, Scope string }
		Meta *struct {
			PerPage    int     `json:"per_page"`
			NextCursor *string `json:"next_cursor"`
		}
	}
	list := func(query string) (found page, ids string) {
		t.Helper()
		res := admin.Send(http.MethodGet, acmeTalks+query, nil, nil)
		answers(t, res, http.StatusOK)
		if err := json.Unmarshal([]byte(res.Body), &found); err != nil {
			t.Fatal(err)
		}
		for _, each := range found.Data {
			ids += each.ID[len(each.ID)-2:] + " "
		}

		return found, strings.TrimSpace(ids)
	}
	exec(t, client, `update public.assistant_conversations set title = '50% _off_' where id = '`+emptyTalk+`'`)
	for query, want := range map[string]string{
		"?scope=all":                                                     "a1 a2 a3 a4 a5 a6",
		"?scope=all&query=TEMPERATURE+parameter":                         "a1",
		"?scope=all&query=how+do+I+add":                                  "a3",
		"?scope=all&query=tank":                                          "a5",
		"?scope=all&query=0%25+_":                                        "a2",
		"?scope=all&query=%25":                                           "a2",
		"?scope=all&query=nothing+like+it":                               "",
		"?scope=all&subject_kind=general":                                "a3",
		"?scope=all&subject_kind=onboarding":                             "a5 a6",
		"?scope=all&subject_kind=onboarding&subject_uuid=" + tankDecoder: "a5",
		"?scope=all&subject_kind=profile&subject_uuid=" + meterProfile:   "a1",
		"?scope=all&subject_kind=automation&subject_uuid=" + pumpWatch:   "a4",
		"?scope=all&subject_kind=automation&subject_uuid=" + tankDecoder: "",
		// The lists of today's portal.
		"": "a1 a2", "?scope=profile": "a1 a2", "?scope=help": "a3", "?scope=automation": "a4", "?scope=onboarding": "a5 a6",
		"?scope=onboarding&adapter_uuid=" + tankDecoder: "a5",
	} {
		found, ids := list(query)
		if ids != want {
			t.Errorf("%s lists %s, not %s", query, ids, want)
		}
		if (found.Meta != nil) != strings.Contains(query, "scope=all") {
			t.Errorf("%s has the meta %+v", query, found.Meta)
		}
	}
	for _, query := range []string{"query=" + strings.Repeat("a", 201), "subject_kind=billing", "subject_uuid=" + tankDecoder, "subject_kind=profile&subject_uuid=x", "cursor=x", "cursor=e30"} {
		answers(t, admin.Send(http.MethodGet, acmeTalks+"?scope=all&"+query, nil, nil), http.StatusUnprocessableEntity)
	}

	// 120 more of one second: each is on one page.
	exec(t, client, `insert into public.assistant_conversations (id, organization_id, user_id, title, scope, created_at, updated_at)
		select gen_random_uuid(), c.organization_id, c.user_id, 'Many ' || n, 'help', '2026-01-09', '2026-01-09' from public.assistant_conversations c, generate_series(1, 120) n where c.id = '`+helpTalk+`'`)
	seen, next, sizes := map[string]bool{}, "", ""
	for {
		found, _ := list("?scope=all" + next)
		sizes += fmt.Sprint(len(found.Data), " ")
		for _, each := range found.Data {
			seen[each.ID] = true
		}
		if found.Meta.PerPage != 50 {
			t.Fatalf("a page has %d", found.Meta.PerPage)
		}
		if found.Meta.NextCursor == nil {
			break
		}
		next = "&cursor=" + *found.Meta.NextCursor
	}
	if sizes != "50 50 26 " || len(seen) != 126 {
		t.Errorf("the pages hold %s, %d in all", sizes, len(seen))
	}

	// The name of a profile is for those who may see profiles.
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'DeviceProfile.view')`)
	answers(t, admin.Send(http.MethodGet, acmeTalks+"?scope=all&query=temperature", nil, nil), http.StatusOK, `"profile_name":null`)
}

func Test_assistant_store_starts_with_a_subject(t *testing.T) {
	client := assistantTalks(t)
	admin := signedInPerson(t, client, "admin@example.test")
	for _, each := range []struct {
		body        map[string]any
		kind, title string
		about       string
	}{
		{map[string]any{"starts_with": map[string]any{"kind": "general"}}, "general", "New conversation", ""},
		{map[string]any{"starts_with": map[string]any{"kind": "general"}, "title": "Morning round"}, "general", "Morning round", ""},
		{map[string]any{"starts_with": map[string]any{"kind": "profile", "uuid": meterProfile}}, "profile", "", meterProfile},
		{map[string]any{"starts_with": map[string]any{"kind": "automation", "uuid": pumpWatch}}, "automation", "", pumpWatch},
		{map[string]any{"starts_with": map[string]any{"kind": "onboarding", "uuid": tankDecoder}}, "onboarding", "", tankDecoder},
		{map[string]any{"starts_with": map[string]any{"kind": "onboarding"}}, "onboarding", "", ""},
	} {
		res := admin.Send(http.MethodPost, acmeTalks, each.body, nil)
		answers(t, res, http.StatusCreated)
		var made struct{ Data shownTalk }
		if err := json.Unmarshal([]byte(res.Body), &made); err != nil {
			t.Fatal(err)
		}
		talk := openTalk(t, admin, made.Data.ID)
		about := ""
		if target := talk.Subjects[0].Target; target != nil {
			about = target.UUID
		}
		if len(talk.Subjects) != 1 || talk.Subjects[0].Kind != each.kind || about != each.about || (each.title != "" && talk.Title != each.title) {
			t.Errorf("%v made %+v", each.body, talk)
		}
	}
	for name, body := range map[string]map[string]any{
		"no kind":                {"starts_with": map[string]any{}},
		"a dashboard":            {"starts_with": map[string]any{"kind": "dashboard"}},
		"a thing in general":     {"starts_with": map[string]any{"kind": "general", "uuid": pumpWatch}},
		"both ways":              {"starts_with": map[string]any{"kind": "general"}, "scope": "help"},
		"the title is too long":  {"starts_with": map[string]any{"kind": "general"}, "title": strings.Repeat("a", 121)},
		"not an identifier":      {"starts_with": map[string]any{"kind": "profile", "uuid": "meter"}},
		"not said what it holds": {"starts_with": "general"},
	} {
		if res := admin.Send(http.MethodPost, acmeTalks, body, nil); res.Status != http.StatusUnprocessableEntity {
			t.Errorf("%s answered %d: %s", name, res.Status, res.Body)
		}
	}
}

// Deleting an organization deletes what its conversations' subjects remember, and what a
// conversation of an older release does.
func Test_v1_admin_organizations_destroy_DeletesWhatSubjectsRemember(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "platform-deletion.setup"))
	exec(t, client, `insert into public.agent_conversations (id, participant_type, participant_id, title, created_at, updated_at)
		select '00000000-0000-4000-8000-0000000009f' || n, 'user', 1, 'Doomed', now(), now() from generate_series(1, 3) n`)
	exec(t, client, `insert into public.agent_conversation_messages (id, conversation_id, agent, role, content, attachments, usage, meta, steps, status, created_at, updated_at)
		select gen_random_uuid(), id, 'x', 'user', 'Hello', '[]', '[]', '[]', '[]', 'completed', now(), now() from public.agent_conversations where title = 'Doomed'`)
	exec(t, client, `insert into public.assistant_conversations (id, organization_id, user_id, title, scope, sdk_conversation_id, created_at, updated_at) values
		('00000000-0000-4000-8000-0000000009e1', 950, 1, 'Two subjects', 'help', '00000000-0000-4000-8000-0000000009f2', now(), now()),
		('00000000-0000-4000-8000-0000000009e2', 950, 1, 'Older release', 'help', '00000000-0000-4000-8000-0000000009f3', now(), now())`)
	exec(t, client, `insert into public.assistant_subjects (id, conversation_id, kind, sdk_conversation_id, last_used_at) values
		(gen_random_uuid(), '00000000-0000-4000-8000-0000000009e1', 'profile', '00000000-0000-4000-8000-0000000009f1', now()),
		(gen_random_uuid(), '00000000-0000-4000-8000-0000000009e1', 'general', '00000000-0000-4000-8000-0000000009f2', now())`)
	answers(t, signedInPerson(t, client, "manager@example.test").Send(http.MethodDelete, doomedConfirmed, nil, nil), http.StatusNoContent)
	if left := value[int](t, client, `select (select count(*) from public.agent_conversations where title = 'Doomed') + (select count(*) from public.agent_conversation_messages where agent = 'x')`); left != 0 {
		t.Errorf("%d remembered conversations and messages are left", left)
	}
}

// The assistant for every kind of work says which of them it may do for the person.
func Test_assistant_settings_of_every_kind(t *testing.T) {
	kinds := func(client *laraveltest.Client, email string) string {
		t.Helper()
		res := signedInPerson(t, client, email).Send(http.MethodGet, strings.TrimSuffix(acmeTalks, "/conversations")+"/settings?scope=all", nil, nil)
		answers(t, res, http.StatusOK)
		var body struct {
			Data struct {
				Enabled  bool
				Provider struct{ Label string }
				Kinds    map[string]bool
				Files    int64 `json:"max_file_bytes"`
			}
		}
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatal(err)
		}
		if !body.Data.Enabled || body.Data.Provider.Label == "" || body.Data.Files == 0 || len(body.Data.Kinds) != 4 {
			t.Errorf("%s is told %s", email, res.Body)
		}
		// Readings are off until someone who may update the organization turns them on.
		if want := fmt.Sprintf(`"readings":{"enabled":false,"may_change":%v}`, email == "admin@example.test"); !strings.Contains(res.Body, want) {
			t.Errorf("%s is told of readings %s", email, res.Body)
		}
		may := []string{}
		for _, kind := range []string{"general", "onboarding", "profile", "automation"} {
			if body.Data.Kinds[kind] {
				may = append(may, kind)
			}
		}

		return strings.Join(may, " ")
	}
	client := assistantTalks(t)
	if may := kinds(client, "admin@example.test"); may != "general onboarding profile automation" {
		t.Errorf("an administrator may: %s", may)
	}
	if may := kinds(client, "viewer@example.test"); may != "general" {
		t.Errorf("a viewer may: %s", may)
	}
	exec(t, client, `update public.automation_settings set enabled = false`)
	if may := kinds(client, "admin@example.test"); may != "general onboarding profile" {
		t.Errorf("with automations off an administrator may: %s", may)
	}
}
