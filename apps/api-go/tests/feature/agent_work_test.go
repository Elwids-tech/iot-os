package feature_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// What the portal's assistant can do, done by a person's own agent over MCP (ADR-078): it
// proposes, in a conversation of the portal, and only the person saves. No AI provider is
// set up here, as none is needed.

func outsideSetup(t *testing.T) (*laraveltest.Client, oauthKeyPair) {
	t.Helper()
	keys := oauthKeys(t)
	// The runtime finds every automation right, as it was sent.
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sent map[string]any
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"valid": true, "definition": sent, "diagnostics": []any{}})
	}))
	t.Cleanup(runtime.Close)
	client := tests.NewWithEnv(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_AGENTS_REDIRECT_DOMAINS": "*", "IOT_ADAPTERS_ENABLED": "true",
		"IOT_AUTOMATION_V2_ENABLED": "true", "QUEUE_CONNECTION": "database", "PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public,
		"DEVICE_RUNTIME_URL": runtime.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, recordedSQL(t, "boards.setup"))

	return client, keys
}

// waiting is what the portal shows of the conversation an answer's portal_url opens.
type waiting struct {
	ID        string
	Title     string
	Runs      []struct{ Status, Prompt, Agent string }
	Proposals []struct {
		ID, Section, Status string
		ContentHash         string `json:"content_hash"`
	}
	AdapterProposals []struct {
		UUID, Status string
		ContentHash  string `json:"content_hash"`
	} `json:"adapter_proposals"`
}

func (d *drafting) waits(answer toolAnswer) waiting {
	d.t.Helper()
	address, _ := answer.Data["portal_url"].(string)
	_, id, found := strings.Cut(address, "/organizations/"+d.org+"/assistant/")
	if answer.failed || !found {
		d.t.Fatalf("nothing waits in the portal: %+v", answer)
	}
	res := d.browser.Send(http.MethodGet, "/api/v1/organizations/"+d.org+"/assistant/conversations/"+id, nil, nil)
	answers(d.t, res, http.StatusOK)
	var got struct{ Data waiting }
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
		d.t.Fatalf("%v: %s", err, res.Body)
	}
	got.Data.ID = id

	return got.Data
}

func (d *drafting) approves(talk, path string, body map[string]any) {
	d.t.Helper()
	before := value[int](d.t, d.client, `select count(*)::int from public.assistant_runs`)
	body["request_id"] = "a5c0ffee-0000-4000-8000-0000000007e1"
	answers(d.t, d.browser.Send(http.MethodPost, "/api/v1/organizations/"+d.org+"/assistant/conversations/"+talk+path+"/decision", body, nil), http.StatusOK)
	// The portal's assistant does not go on with an agent's work.
	if after := value[int](d.t, d.client, `select count(*)::int from public.assistant_runs`); after != before {
		d.t.Errorf("the decision queued %d replies", after-before)
	}
}

func count(t *testing.T, client *laraveltest.Client, table, where string) int {
	t.Helper()

	return value[int](t, client, `select count(*)::int from public.`+table+` where `+where)
}

func act(action string, with map[string]any) map[string]any {
	return map[string]any{"action": action, "arguments": with}
}

var zoneBox = map[string]any{"section": "identity", "summary": "A profile for zone boxes", "evidence": []any{},
	"changes": []any{map[string]any{"operation": "upsert", "uuid": nil, "values": map[string]any{"name": "Zone box", "code": "zone-box"}}}}

func Test_agent_proposes_a_profile_and_a_person_saves_it(t *testing.T) {
	client, keys := outsideSetup(t)
	agent := newDrafting(t, client, keys, sharedOperator, "draft")
	// Reading how to work leaves nothing in the portal.
	if rules := agent.call("work_on_device_profile", map[string]any{"action": "rules"}); rules.failed || len(rules.Data["rules"].(string)) < 1000 || rules.Data["portal_url"] != nil {
		t.Fatalf("the rules: %+v", rules)
	}
	if left := count(t, client, "assistant_runs", "agent is not null"); left != 0 {
		t.Errorf("reading left %d calls", left)
	}

	proposed := agent.call("work_on_device_profile", act("preview_section", zoneBox))
	talk := agent.waits(proposed)
	if len(talk.Proposals) != 1 || talk.Proposals[0].Status != "pending" || len(talk.Runs) != 1 || talk.Runs[0].Agent != "Drafting agent" ||
		talk.Runs[0].Prompt != "" || talk.Runs[0].Status != "completed" || talk.Title != "Prepared by Drafting agent" {
		t.Fatalf("the portal shows %+v", talk)
	}
	if count(t, client, "device_profiles", "name = 'Zone box'") != 0 {
		t.Fatal("a proposal saved the profile")
	}
	// The agent can name no way around the person.
	if got := agent.call("work_on_device_profile", act("ask_questions", nil)); !got.failed || !strings.Contains(got.Error.Message, "not for agents") {
		t.Errorf("ask_questions answered %+v", got)
	}
	if tools := agent.list(); slices.Contains(tools, "ApplyProfileSection") || slices.Contains(tools, "decide_draft") {
		t.Errorf("the agent may decide: %v", tools)
	}

	agent.approves(talk.ID, "/proposals/"+talk.Proposals[0].ID, map[string]any{"decision": "approve", "content_hash": talk.Proposals[0].ContentHash})
	profile := value[string](t, client, `select uuid::text from public.device_profiles where name = 'Zone box' and status = 'draft'`)
	brief := agent.call("work_on_device_profile", map[string]any{"action": "brief", "uuid": profile})
	if said, _ := json.Marshal(brief.Data); brief.failed || !strings.Contains(string(said), `"applied"`) || !strings.Contains(string(said), "Zone box") {
		t.Errorf("the brief: %+v", brief)
	}
	recorded := value[string](t, client, `select string_agg(tool || ' ' || outcome, ',' order by id) from public.agent_activity`)
	if recorded != "work_on_device_profile.rules answered,work_on_device_profile.preview_section answered,work_on_device_profile refused,work_on_device_profile.brief answered" {
		t.Errorf("recorded %s", recorded)
	}
}

func Test_agent_proposes_a_data_source_and_a_person_saves_it(t *testing.T) {
	client, keys := outsideSetup(t)
	agent := newDrafting(t, client, keys, sharedOperator, "draft")
	artifact := value[string](t, client, `select a.uuid::text from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id
		join public.organizations o on o.id = p.organization_id where o.slug = 'acme-manufacturing' and a.status = 'active' order by a.id desc limit 1`)
	proposed := agent.call("work_on_data_source", act("propose_adapter", map[string]any{"mode": "create", "name": "WM-200 meters", "artifact_uuid": artifact,
		"source": map[string]any{"type": "platform", "topics": []any{"meters/+/telemetry"}}, "summary": "A data source for the meters"}))
	talk := agent.waits(proposed)
	if len(talk.AdapterProposals) != 1 || talk.AdapterProposals[0].Status != "pending" || count(t, client, "device_adapters", "name = 'WM-200 meters'") != 0 {
		t.Fatalf("the portal shows %+v", talk)
	}
	agent.approves(talk.ID, "/adapter-proposals/"+talk.AdapterProposals[0].UUID, map[string]any{"action": "apply", "content_hash": talk.AdapterProposals[0].ContentHash})
	if count(t, client, "device_adapters", "name = 'WM-200 meters'") != 1 {
		t.Error("the approved data source is not there")
	}
}

func Test_agent_proposes_thresholds_and_a_person_saves_them(t *testing.T) {
	client, keys := outsideSetup(t)
	exec(t, client, boardParameters, boardMeter)
	agent := newDrafting(t, client, keys, sharedOperator, "draft")
	read := agent.call("read_thresholds", map[string]any{"device_uuid": boardMeter})
	if read.failed || count(t, client, "assistant_conversations", "agent_connection_id is not null") != 0 {
		t.Fatalf("reading: %+v", read)
	}
	proposed := agent.call("propose_thresholds", pressureRanges(object(t, read.Data["profile"])["uuid"].(string), nil))
	if said, _ := json.Marshal(proposed.Data); strings.Contains(string(said), "below_your_answer") {
		t.Errorf("it is told %s", said)
	}
	talk := agent.waits(proposed)
	if len(talk.Proposals) != 1 || talk.Proposals[0].Section != "thresholds" || count(t, client, "threshold_sets", "true") != 0 {
		t.Fatalf("the portal shows %+v", talk)
	}
	agent.approves(talk.ID, "/proposals/"+talk.Proposals[0].ID, map[string]any{"decision": "approve", "content_hash": talk.Proposals[0].ContentHash})
	if count(t, client, "threshold_sets", "true") != 1 {
		t.Error("the approved thresholds are not there")
	}
}

func Test_agent_proposes_an_automation(t *testing.T) {
	client, keys := outsideSetup(t)
	agent := newDrafting(t, client, keys, sharedOperator, "draft")
	// Automations are off here: the agent is told that, not that it lacks permission.
	if got := agent.call("work_on_automation", act("schema", nil)); got.Error.Code != "conflict" || !strings.Contains(got.Error.Message, "turned off") {
		t.Errorf("with automations off: %+v", got)
	}
	exec(t, client, `insert into public.automation_settings (organization_id, enabled) select id, true from public.organizations where slug = 'acme-manufacturing'
		on conflict (organization_id) do update set enabled = true`)
	before := count(t, client, "automation_workflows", "true")
	proposed := agent.call("work_on_automation", act("preview_workflow", map[string]any{"summary": "Watch the pump",
		"workflow": map[string]any{"schema_version": "automation-workflow.v2", "bindings": []any{}, "nodes": []any{map[string]any{"id": "pump", "type": "source.parameter.v1", "config": map[string]any{"binding": "pump"}}, map[string]any{"id": "again", "type": "source.parameter.v1", "config": map[string]any{"binding": "pump"}}}, "edges": []any{}}}))
	if talk := agent.waits(proposed); len(talk.Proposals) != 1 || talk.Proposals[0].Section != "workflow" {
		t.Errorf("the portal shows %+v", talk)
	}
	if count(t, client, "automation_workflows", "true") != before {
		t.Error("a proposal saved the automation")
	}
}

// Several chats of one agent share a conversation. What one proposed is not lost because
// another proposes something else: the agent is told what waits, and says which it means.
func Test_agent_proposes_several_new_things(t *testing.T) {
	client, keys := outsideSetup(t)
	exec(t, client, boardParameters, boardMeter)
	exec(t, client, `insert into public.automation_settings (organization_id, enabled) select id, true from public.organizations where slug = 'acme-manufacturing'
		on conflict (organization_id) do update set enabled = true`)
	agent := newDrafting(t, client, keys, sharedOperator, "draft")
	statuses := func(section string) string {
		return value[string](t, client, `select coalesce(string_agg(status, ',' order by created_at, id), '') from public.assistant_proposals where section = '`+section+`' and run_id in (select id from public.assistant_runs where agent is not null)`)
	}
	profile := func(code string) map[string]any {
		return map[string]any{"section": "identity", "summary": "A profile for " + code, "evidence": []any{},
			"changes": []any{map[string]any{"operation": "upsert", "uuid": nil, "values": map[string]any{"name": code, "code": code}}}}
	}
	automation := func(summary string) map[string]any {
		return map[string]any{"summary": summary, "workflow": map[string]any{"schema_version": "automation-workflow.v2", "bindings": []any{},
			"nodes": []any{map[string]any{"id": "pump", "type": "source.parameter.v1", "config": map[string]any{"binding": "pump"}}, map[string]any{"id": "again", "type": "source.parameter.v1", "config": map[string]any{"binding": "pump"}}}, "edges": []any{}}}
	}
	for _, each := range []struct {
		tool, action, section string
		with                  func(string) map[string]any
	}{{"work_on_device_profile", "preview_section", "identity", profile}, {"work_on_automation", "preview_workflow", "workflow", automation}} {
		propose := func(what, replaces string) toolAnswer {
			call := act(each.action, each.with(what))
			if replaces != "" {
				call["replaces"] = replaces
			}

			return agent.call(each.tool, call)
		}
		first := propose("first-box", "")
		if first.failed {
			t.Fatalf("%s: the first answered %+v", each.tool, first)
		}
		id, _ := object(t, first.Data["result"])["id"].(string)
		if got := propose("second-box", ""); !got.failed || !strings.Contains(got.Error.Message, id) || !strings.Contains(got.Error.Message, "first-box") {
			t.Fatalf("%s: a second new one answered %+v", each.tool, got)
		}
		if got := statuses(each.section); got != "pending" {
			t.Errorf("%s: being told changed the proposals: %s", each.tool, got)
		}
		propose("second-box", "none")
		propose("third-box", "none")
		if got := statuses(each.section); got != "pending,pending,pending" {
			t.Errorf("%s: three new ones: %s", each.tool, got)
		}
		propose("first-box-corrected", id)
		if got := statuses(each.section); got != "superseded,pending,pending,pending" {
			t.Errorf("%s: after a correction: %s", each.tool, got)
		}
		if got := propose("fourth-box", id); !got.failed || got.Error.Code != "conflict" {
			t.Errorf("%s: replacing one that no longer waits answered %+v", each.tool, got)
		}
	}
	call := act("preview_section", profile("fifth-box"))
	call["replaces"] = "none"
	talk := agent.waits(agent.call("work_on_device_profile", call))
	for _, proposal := range talk.Proposals {
		if proposal.Section == "identity" && proposal.Status == "pending" {
			agent.approves(talk.ID, "/proposals/"+proposal.ID, map[string]any{"decision": "approve", "content_hash": proposal.ContentHash})
		}
	}
	if made := count(t, client, "device_profiles", "code in ('first-box-corrected', 'second-box', 'third-box', 'fifth-box')"); made != 4 {
		t.Errorf("approving all made %d profiles", made)
	}
}

func Test_agent_proposes_thresholds_for_several_readings(t *testing.T) {
	client, keys := outsideSetup(t)
	exec(t, client, boardParameters, boardMeter)
	agent := newDrafting(t, client, keys, sharedOperator, "draft")
	read := agent.call("read_thresholds", map[string]any{"device_uuid": boardMeter})
	profile := object(t, read.Data["profile"])["uuid"].(string)
	pressure := pressureRanges(profile, nil)
	raw, _ := json.Marshal(pressure)
	var temperature map[string]any
	if err := json.Unmarshal([]byte(strings.ReplaceAll(string(raw), "00000000-0000-4000-8000-0000000db1a2", "00000000-0000-4000-8000-0000000db1a1")), &temperature); err != nil {
		t.Fatal(err)
	}
	for _, each := range []map[string]any{pressure, temperature, pressure} {
		if got := agent.call("propose_thresholds", each); got.failed {
			t.Fatalf("%+v", got)
		}
	}
	if got := value[string](t, client, `select string_agg(status, ',' order by created_at, id) from public.assistant_proposals where section = 'thresholds' and run_id in (select id from public.assistant_runs where agent is not null)`); got != "superseded,pending,pending" {
		t.Errorf("the proposals: %s", got)
	}
}

// A profile is read by the uuid of the call, as every other action takes it.
func Test_agent_reads_the_profile_a_call_names(t *testing.T) {
	client, keys := outsideSetup(t)
	agent := newDrafting(t, client, keys, sharedOperator, "draft")
	profile := value[string](t, client, `select p.uuid::text from public.device_profiles p join public.organizations o on o.id = p.organization_id where o.slug = 'acme-manufacturing' order by p.id limit 1`)
	if got := agent.call("work_on_device_profile", map[string]any{"action": "read_profile", "uuid": profile}); got.failed {
		t.Errorf("read_profile answered %+v", got)
	}
}

// What the person may not do, their agent may not, and a connection that reads proposes nothing.
func Test_agent_work_needs_the_persons_permissions(t *testing.T) {
	client, keys := outsideSetup(t)
	reader := newDrafting(t, client, keys, sharedOperator, "read")
	for _, tool := range reader.list() {
		if strings.HasPrefix(tool, "work_on_") || strings.HasPrefix(tool, "propose_") {
			t.Errorf("a read connection is offered %s", tool)
		}
	}
	agent := newDrafting(t, client, keys, sharedOperator, "draft")
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name in ('Workflow.manage', 'Device.manage', 'DeviceProfile.create', 'DeviceProfile.view'))`)
	for tool, arguments := range map[string]map[string]any{"work_on_automation": act("schema", nil), "work_on_data_source": act("status", nil), "work_on_device_profile": act("preview_section", zoneBox)} {
		if got := agent.call(tool, arguments); !got.failed || got.Error.Code != "permission" {
			t.Errorf("%s answered %+v", tool, got)
		}
	}
	if left := count(t, client, "assistant_runs", "agent is not null"); left != 0 {
		t.Errorf("refused calls left %d", left)
	}
}

// A connection that reaches several organizations has a conversation in each, which only
// its person opens.
func Test_agent_work_stays_in_its_organization(t *testing.T) {
	client, keys := outsideSetup(t)
	exec(t, client, `update public.organizations set agent_access_enabled = true where slug = 'harbour-shop'`)
	agent := newReaching(t, client, keys, sharedOperator, "draft", "member")
	in := func(organization string) map[string]any {
		with := act("preview_section", zoneBox)
		with["organization_uuid"] = organization

		return with
	}
	talk := agent.waits(agent.call("work_on_device_profile", in(agent.org)))
	harbour := value[string](t, client, `select uuid::text from public.organizations where slug = 'harbour-shop'`)
	agent.call("work_on_device_profile", in(harbour))
	if mixed := count(t, client, "assistant_conversations", `id = '`+talk.ID+`' and organization_id <> (select id from public.organizations where slug = 'acme-manufacturing')`); mixed != 0 {
		t.Error("the conversation is in another organization")
	}
	if n := value[int](t, client, `select count(*)::int from public.assistant_proposals where conversation_id = ?::uuid`, talk.ID); n != 1 {
		t.Errorf("Acme's conversation holds %d proposals", n)
	}
	path := "/assistant/conversations/" + talk.ID
	if res := agent.browser.Send(http.MethodGet, "/api/v1/organizations/"+harbour+path, nil, nil); res.Status == http.StatusOK {
		t.Error("it opens in another organization")
	}
	other := signedInPerson(t, client, "viewer@example.test")
	if res := other.Send(http.MethodGet, "/api/v1/organizations/"+agent.org+path, nil, nil); res.Status == http.StatusOK {
		t.Error("another person opens it")
	}
}
