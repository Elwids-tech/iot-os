package feature_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// Agent connections across organizations (spec 044, ADR-063): only this build serves
// them. Asha (admin@example.test) administers Acme Manufacturing and moderates Harbour
// Shop, where Harbour meter is; the super administrator belongs to neither. The tests
// make Nobody (nobody@example.test), a member of Harbour Shop, its administrator.

const (
	sharedOperator = "admin@example.test"
	superAdmin     = "super@example.test"
)

func reachSetup(t *testing.T) (*drafting, func(email, level, reach string) *drafting, string, string) {
	t.Helper()
	client, keys := setupDrafting(t)
	exec(t, client, `update public.organizations set agent_access_enabled = true where slug in ('acme-manufacturing', 'harbour-shop')`)
	connect := func(email, level, reach string) *drafting { return newReaching(t, client, keys, email, level, reach) }
	acme := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	harbour := value[string](t, client, `select uuid::text from public.organizations where slug = 'harbour-shop'`)

	return connect(sharedOperator, "draft", "member"), connect, acme, harbour
}

// names lists the uuids of a list of organizations in an answer.
func names(t *testing.T, value any) []string {
	t.Helper()
	var found []string
	for _, each := range list(t, value) {
		found = append(found, object(t, each)["uuid"].(string))
	}

	return found
}

// A member's connection reaches each of their organizations, one per call, and is told
// which answered.
func Test_agent_reach_member_works_in_each_organization(t *testing.T) {
	agent, _, acme, harbour := reachSetup(t)

	if tools := agent.list(); !slices.Contains(tools, "list_organizations") {
		t.Fatalf("list_organizations is not offered: %v", tools)
	}
	listed := agent.call("list_organizations", map[string]any{})
	if got := names(t, listed.Data["organizations"]); !slices.Equal(got, []string{acme, harbour}) {
		t.Fatalf("reaches %v", got)
	}

	refused := agent.call("find_devices", map[string]any{})
	if !refused.failed || refused.Error.Code != "organization_required" || len(list(t, refused.Error.Details["organizations"])) != 2 {
		t.Fatalf("a call naming no organization: %+v", refused)
	}

	found := agent.call("find_devices", map[string]any{"organization_uuid": acme})
	if found.failed {
		t.Fatalf("find_devices in Acme: %+v", found)
	}
	var whole map[string]any
	answer := agent.rawCall("find_devices", map[string]any{"organization_uuid": acme})
	if err := json.Unmarshal([]byte(answer), &whole); err != nil || object(t, whole["organization"])["uuid"] != acme {
		t.Fatalf("the answer does not name Acme: %s", answer)
	}

	// A record of one organization, named with another, is not there.
	if health := agent.call("get_device_health", map[string]any{"organization_uuid": acme, "device_uuid": harbourMtr}); health.Error.Code != "not_found" {
		t.Fatalf("Harbour meter through Acme: %+v", health)
	}
	if health := agent.call("get_device_health", map[string]any{"organization_uuid": harbour, "device_uuid": harbourMtr}); health.failed {
		t.Fatalf("Harbour meter through Harbour Shop: %+v", health)
	}
	if other := agent.call("find_devices", map[string]any{"organization_uuid": "00000000-0000-4000-8000-000000000000"}); other.Error.Code != "not_found" {
		t.Fatalf("an unknown organization: %+v", other)
	}

	// Each call is recorded in the organization it named, or in none.
	recorded := value[string](t, agent.client, `select string_agg(coalesce(o.slug, '-'), ',' order by a.id) from public.agent_activity a
		left join public.organizations o on o.id = a.organization_id`)
	if recorded != "-,-,acme-manufacturing,acme-manufacturing,acme-manufacturing,harbour-shop,-" {
		t.Errorf("activity recorded in %s", recorded)
	}

	// Switching Harbour Shop off leaves Acme the only one, used without naming it.
	exec(t, agent.client, `update public.organizations set agent_access_enabled = false where slug = 'harbour-shop'`)
	listed = agent.call("list_organizations", map[string]any{})
	if got := names(t, listed.Data["switched_off"]); !slices.Equal(got, []string{harbour}) {
		t.Fatalf("switched off: %v", got)
	}
	if alone := agent.call("find_devices", map[string]any{}); alone.failed {
		t.Fatalf("the one organization left: %+v", alone)
	}
	if off := agent.call("find_devices", map[string]any{"organization_uuid": harbour}); off.Error.Code != "not_found" {
		t.Fatalf("Harbour Shop while switched off: %+v", off)
	}
}

// A dashboard saved in one organization stays there: the organization named decides
// where it is saved and whose permissions apply, and a dashboard of one organization
// cannot be changed through another.
func Test_agent_reach_drafts_stay_in_their_organization(t *testing.T) {
	agent, _, acme, harbour := reachSetup(t)
	saved := agent.call("save_dashboard", map[string]any{"organization_uuid": acme, "name": "Reach board", "document": map[string]any{"widgets": []any{}, "layouts": map[string]any{}}})
	if saved.failed {
		t.Fatalf("save in Acme: %+v", saved)
	}
	made := object(t, saved.Data["dashboard"])
	if !strings.Contains(made["portal_url"].(string), "/organizations/"+acme+"/dashboards/"+made["uuid"].(string)) {
		t.Errorf("portal url %s", made["portal_url"])
	}
	elsewhere := agent.call("save_dashboard", map[string]any{"organization_uuid": harbour, "dashboard_uuid": made["uuid"], "revision": 1, "name": "Elsewhere",
		"document": map[string]any{"widgets": []any{}, "layouts": map[string]any{}}})
	if elsewhere.Error.Code != "not_found" && elsewhere.Error.Code != "permission" {
		t.Fatalf("Acme's dashboard changed from Harbour Shop: %+v", elsewhere)
	}
	in := value[string](t, agent.client, `select o.slug from public.dashboards d join public.organizations o on o.id = d.organization_id where d.name = 'Reach board'`)
	if in != "acme-manufacturing" {
		t.Errorf("the dashboard is in %s", in)
	}
	if n := value[int64](t, agent.client, `select count(*) from public.dashboards where name = 'Elsewhere'`); n != 0 {
		t.Error("the change through Harbour Shop was saved")
	}
}

// A super administrator's platform connection reaches what they can open, while they
// are one; agent access binds them too.
func Test_agent_reach_platform_follows_the_super_administrator(t *testing.T) {
	_, connect, acme, harbour := reachSetup(t)
	agent := connect(superAdmin, "read", "platform")
	listed := agent.call("list_organizations", map[string]any{})
	got := names(t, listed.Data["organizations"])
	if !slices.Contains(got, acme) || !slices.Contains(got, harbour) {
		t.Fatalf("a super administrator reaches %v", got)
	}
	if found := agent.call("find_devices", map[string]any{"organization_uuid": harbour}); found.failed {
		t.Fatalf("Harbour Shop for a super administrator: %+v", found)
	}
	exec(t, agent.client, `update public.organizations set agent_access_enabled = false where slug = 'harbour-shop'`)
	if off := agent.call("find_devices", map[string]any{"organization_uuid": harbour}); off.Error.Code != "not_found" {
		t.Fatalf("switched off binds a super administrator: %+v", off)
	}
	exec(t, agent.client, `update public.users set is_super_admin = false where email = ?`, superAdmin)
	if gone := agent.call("find_devices", map[string]any{"organization_uuid": acme}); gone.Error.Code != "not_found" {
		t.Fatalf("no longer a super administrator: %+v", gone)
	}

	// A member's connection does not widen when they become a super administrator.
	member := connect(sharedOperator, "read", "member")
	exec(t, agent.client, `update public.users set is_super_admin = true where email = ?`, sharedOperator)
	exec(t, agent.client, `delete from public.organization_user where user_id = (select id from public.users where email = ?)
		and organization_id = (select id from public.organizations where slug = 'harbour-shop')`, sharedOperator)
	exec(t, agent.client, `update public.organizations set agent_access_enabled = true where slug = 'harbour-shop'`)
	if narrow := member.call("find_devices", map[string]any{"organization_uuid": harbour}); narrow.Error.Code != "not_found" {
		t.Fatalf("a member's connection reached an organization they left: %+v", narrow)
	}
}

// An organization's administrator sees and stops a connection across organizations in
// their own organization only.
func Test_agent_reach_administrators_stop_it_where_they_administer(t *testing.T) {
	agent, connect, acme, harbour := reachSetup(t)
	agent.call("find_devices", map[string]any{"organization_uuid": acme})
	agent.call("find_devices", map[string]any{"organization_uuid": harbour})
	exec(t, agent.client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select role.id, 'App\Domain\Shared\Models\User', person.id, role.organization_id from public.roles role, public.users person
		where role.name = 'organization-admin' and role.organization_id = (select id from public.organizations where slug = 'harbour-shop')
		  and person.email = 'nobody@example.test'`)
	admin := connect("nobody@example.test", "read", "organization")

	status, index := admin.portal(http.MethodGet, "/api/v1/organizations/"+harbour+"/agent-connections", nil)
	if status != http.StatusOK {
		t.Fatalf("index: %d %v", status, index)
	}
	var row map[string]any
	for _, each := range list(t, index["data"]) {
		if object(t, each)["reach"] == "member" {
			row = object(t, each)
		}
	}
	if row == nil || object(t, row["organization"])["uuid"] != harbour || row["last_used_at"] == nil {
		t.Fatalf("Harbour Shop's administrator sees %v", index["data"])
	}
	uuid := row["uuid"].(string)
	status, activity := admin.portal(http.MethodGet, "/api/v1/organizations/"+harbour+"/agent-connections/"+uuid+"/activity", nil)
	if status != http.StatusOK || len(list(t, activity["data"])) != 1 {
		t.Fatalf("Harbour Shop's activity: %d %v", status, activity)
	}

	if status, _ := admin.portal(http.MethodDelete, "/api/v1/organizations/"+harbour+"/agent-connections/"+uuid, nil); status != http.StatusNoContent {
		t.Fatalf("stop: %d", status)
	}
	if stopped := agent.call("find_devices", map[string]any{"organization_uuid": harbour}); stopped.Error.Code != "not_found" {
		t.Fatalf("Harbour Shop after the stop: %+v", stopped)
	}
	if still := agent.call("find_devices", map[string]any{"organization_uuid": acme}); still.failed {
		t.Fatalf("Acme after Harbour Shop's stop: %+v", still)
	}
	_, index = admin.portal(http.MethodGet, "/api/v1/organizations/"+harbour+"/agent-connections", nil)
	for _, each := range list(t, index["data"]) {
		if object(t, each)["uuid"] == uuid && object(t, each)["state"] != "revoked" {
			t.Errorf("stopped here, shown as %v", object(t, each)["state"])
		}
	}
	_, mine := agent.portal(http.MethodGet, "/api/v1/me/agent-connections", nil)
	for _, each := range list(t, mine["data"]) {
		row := object(t, each)
		if row["uuid"] == uuid && (row["organization"] != nil || !slices.Equal(names(t, row["stopped_in"]), []string{harbour}) || row["state"] != "active") {
			t.Errorf("the person sees %v", row)
		}
	}
	_, everywhere := agent.portal(http.MethodGet, "/api/v1/me/agent-connections/"+uuid+"/activity", nil)
	if len(list(t, everywhere["data"])) < 3 {
		t.Errorf("the person's activity: %v", everywhere)
	}
	if recorded := value[int](t, agent.client, `select count(*) from public.activity_log where event = 'agents.connection_revoked'`); recorded != 1 {
		t.Errorf("%d stops recorded", recorded)
	}
	if revoked := value[int](t, agent.client, `select count(*) from public.agent_connections where uuid = ?::uuid and revoked_at is not null`, uuid); revoked != 0 {
		t.Errorf("the stop revoked the connection everywhere")
	}
}

// Approving for every organization connects the agent with the person's reach.
func Test_consent_approve_all(t *testing.T) {
	client, people := consentBuild(t)
	people.asha.Send(http.MethodGet, "/oauth/authorize?"+url.Values{"response_type": {"code"}, "client_id": {"00000000-0000-4000-8000-00000000ac21"},
		"redirect_uri": {"http://127.0.0.1:50000/callback"}, "code_challenge": {consentChallenge}, "code_challenge_method": {"S256"},
		"state": {"go"}, "scope": {"mcp:use"}}.Encode(), nil, map[string]string{"Accept": "text/html"})
	current := people.asha.Send(http.MethodGet, "/api/v1/agent-authorizations/current", nil, nil)
	var waiting struct {
		Data struct {
			AuthToken string `json:"auth_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(current.Body), &waiting); err != nil || waiting.Data.AuthToken == "" {
		t.Fatalf("nothing waiting: %d %s", current.Status, current.Body)
	}
	if wrong := people.asha.Send(http.MethodPost, "/api/v1/agent-authorizations/approve-all", map[string]string{
		"auth_token": waiting.Data.AuthToken, "access_level": "operate"}, nil); wrong.Status != http.StatusUnprocessableEntity {
		t.Fatalf("operate for every organization: %d %s", wrong.Status, wrong.Body)
	}
	approved := people.asha.Send(http.MethodPost, "/api/v1/agent-authorizations/approve-all", map[string]string{
		"auth_token": waiting.Data.AuthToken, "access_level": "draft"}, nil)
	if approved.Status != http.StatusOK {
		t.Fatalf("not approved: %d %s", approved.Status, approved.Body)
	}
	if location, _ := codeIn(t, []byte(approved.Body)); location.Query().Get("state") != "go" {
		t.Errorf("sent back to %s", location)
	}
	got := value[string](t, client, `select reach || ':' || coalesce(organization_id::text, '-') || ':' || access_level from public.agent_connections order by id desc limit 1`)
	if got != "member:-:draft" {
		t.Errorf("connected as %s", got)
	}
}
