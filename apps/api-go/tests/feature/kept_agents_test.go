package feature_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// Rules of connected agents the recorded calls do not reach: every tool stays in the
// connection's organization and under the person's permissions, a token works at its
// own address only, and a removed member's connections end.

const tillsDevice = "f7fb88b1-015a-432f-9de4-e112720798f7"

// aimed is each tool's arguments aimed at one device, site and dashboard. Every tool a
// connection is offered must be here.
func aimed(d *drafting, device, site, dashboard string) map[string]map[string]any {
	now := d.client.Now()
	hour := func(ago time.Duration) map[string]any {
		return map[string]any{"device_uuid": device, "parameter_uuid": "00000000-0000-4000-8000-0000000a0001",
			"from": now.Add(-ago - time.Hour).Format(time.RFC3339), "to": now.Add(-ago).Format(time.RFC3339)}
	}
	total := hour(0)
	total["sources"] = []any{map[string]any{"device_uuid": device, "parameter_uuid": total["parameter_uuid"]}}

	return map[string]map[string]any{
		"get_overview":              {},
		"list_sites":                {},
		"find_devices":              {"site_uuid": site, "search": "iso-b"},
		"list_alerts":               {"site_uuid": site, "device_uuid": device},
		"get_device_health":         {"device_uuid": device},
		"get_ingestion_diagnostics": {"device_uuid": device},
		"get_measurements":          hour(0),
		"compare_measurements":      {"series": []any{hour(time.Hour), hour(0)}},
		"total_usage":               {"sources": total["sources"], "from": total["from"], "to": total["to"]},
		"list_places":               {"entity_uuid": site},
		"find_readings":             {"within": []any{map[string]any{"entity_uuid": site}, map[string]any{"device_uuid": device}}},
		"group_figures":             {"within": []any{map[string]any{"device_uuid": device}}, "by": "devices", "figure": "devices_now"},
		"list_dashboards":           {"search": "iso-b"},
		"get_dashboard":             {"dashboard_uuid": dashboard},
		"save_dashboard":            {"name": "Changed", "dashboard_uuid": dashboard, "revision": 1, "document": noteDocument()},
		"copy_dashboard":            {"source_dashboard_uuid": dashboard, "devices": []any{map[string]any{"device_uuid": device}}},
		"list_reports":              {"search": "iso-b"},
		"get_report":                {"report_uuid": dashboard},
		"save_report": {"report_uuid": dashboard, "revision": 1, "definition": map[string]any{"title": "Changed", "period": map[string]any{"unit": "month"},
			"measures": []any{map[string]any{"id": "m", "name": "Energy", "readings": []any{map[string]any{"device_uuid": device, "parameter_uuid": "00000000-0000-4000-8000-0000000a0001"}}}}}},
		"search_guides":          {"query": "iso-b"},
		"find_items":             {"kind": "place", "search": "iso-b"},
		"read_thresholds":        {"device_uuid": device},
		"propose_thresholds":     {"thresholds": []any{map[string]any{"device_uuid": device, "parameter_uuid": "00000000-0000-4000-8000-0000000a0001", "ranges": []any{map[string]any{"label": "Fine", "level": "normal"}}, "basis": "You said so."}}},
		"work_on_device_profile": {"action": "find_profiles", "arguments": map[string]any{"query": "iso-b"}},
		"work_on_data_source":    {"action": "find", "arguments": map[string]any{"kind": "adapters", "query": "iso-b"}},
		"work_on_automation":     {"action": "find_devices", "arguments": map[string]any{"device_uuid": device}},
	}
}

func Test_agent_tools_stay_inside_the_connections_organization(t *testing.T) {
	client, keys := setupDrafting(t)
	exec(t, client, `update public.devices set name = 'iso-b-device', tags = '["iso-b-tag"]' where uuid = '`+tillsDevice+`'`)
	exec(t, client, `insert into public.entities (id, uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, timezone, created_at, updated_at)
		select 990001, '00000000-0000-4000-8000-0000000150b1', o.id, (select min(id) from public.entity_types where key = 'site'),
			null, 'iso-b-site', 'iso-b-site', 0, '/990001/', 'UTC', now(), now() from public.organizations o where slug = 'harbour-shop'`)
	exec(t, client, `update public.devices set site_id = 990001 where uuid = '`+tillsDevice+`'`)
	exec(t, client, `insert into public.dashboards select (jsonb_populate_record(d, jsonb_build_object('id', 990001, 'uuid', '00000000-0000-4000-8000-0000000150b2',
			'name', 'iso-b-board', 'organization_id', (select id from public.organizations where slug = 'harbour-shop')))).*
		from public.dashboards d where uuid = '`+board+`'`)
	exec(t, client, `insert into public.reports (uuid, organization_id, title, definition, revision, created_by, created_at, updated_at)
		select '00000000-0000-4000-8000-0000000150b2', o.id, 'iso-b-report', '{"title": "iso-b-report"}', 1, (select id from public.users where email = '`+sharedOperator+`'), now(), now()
		from public.organizations o where slug = 'harbour-shop'`)
	// The person belongs to both organizations; the connection is Acme's.
	agent := newDrafting(t, client, keys, sharedOperator, "draft")
	before := value[string](t, client, `select md5(string_agg(d::text, '' order by d.id)) from public.dashboards d`)
	calls := aimed(agent, tillsDevice, "00000000-0000-4000-8000-0000000150b1", "00000000-0000-4000-8000-0000000150b2")
	for _, tool := range agent.list() {
		arguments, known := calls[tool]
		if !known {
			t.Errorf("%s is not checked", tool)

			continue
		}
		answer := agent.rawCall(tool, arguments)
		if strings.Contains(answer, "iso-b-") || strings.Contains(answer, tillsDevice) || strings.Contains(answer, "PRIVATE KEY") {
			t.Errorf("%s returned another organization's data: %s", tool, answer)
		}
	}
	harbour := value[string](t, client, `select uuid::text from public.organizations where slug = 'harbour-shop'`)
	exec(t, client, `update public.organizations set agent_access_enabled = true`)
	both := newReaching(t, client, keys, sharedOperator, "draft", "member")
	if found := both.rawCall("find_devices", map[string]any{"organization_uuid": harbour, "search": "iso-b"}); !strings.Contains(found, tillsDevice) {
		t.Errorf("the device is not found in its own organization: %s", found)
	}
	if after := value[string](t, client, `select md5(string_agg(d::text, '' order by d.id)) from public.dashboards d`); after != before {
		t.Error("a dashboard changed")
	}
}

func Test_agent_tools_refuse_a_member_without_permissions(t *testing.T) {
	client, keys := setupDrafting(t)
	agent := newDrafting(t, client, keys, "viewer@example.test", "draft")
	exec(t, client, `delete from public.model_has_roles where model_id = (select id from public.users where email = 'viewer@example.test')`)
	calls := aimed(agent, boardMeter, "00000000-0000-4000-8000-000000000000", board)
	delete(calls["find_devices"], "site_uuid")
	delete(calls["list_alerts"], "site_uuid")
	for _, tool := range agent.list() {
		// The guides are for everyone who uses the portal.
		if tool == "search_guides" {
			continue
		}
		got := agent.call(tool, calls[tool])
		if !got.failed || got.Error.Code != "permission" && got.Error.Code != "not_found" {
			t.Errorf("%s answered without permission: %+v", tool, got)
		}
	}
}

func Test_agent_token_reaches_nothing_but_the_agent_endpoint(t *testing.T) {
	client, keys := setupDrafting(t)
	agent := newDrafting(t, client, keys, sharedOperator, "draft")
	for _, path := range []string{"/api/v1/me", "/api/v1/organizations/" + agent.org + "/devices", "/api/integration/v1/organizations/" + agent.org + "/devices"} {
		res := agent.agent.Send(http.MethodGet, path, nil, map[string]string{"Authorization": "Bearer " + agent.bearer})
		if res.Status != http.StatusUnauthorized {
			t.Errorf("%s with an agent's token: %d", path, res.Status)
		}
	}
}

func Test_agent_endpoint_takes_no_session_and_no_integration_token(t *testing.T) {
	keys := oauthKeys(t)
	client := oauthBuild(t, keys, "true", "false", "*")
	exec(t, client, recordedSQL(t, "apps.setup"))
	call := json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)

	browser := tests.NewBrowser(t, client.Client)
	if res := browser.SignIn(sharedOperator); res.Status != http.StatusOK {
		t.Fatalf("not signed in: %d", res.Status)
	}
	if res := browser.Send(http.MethodPost, "/mcp", call, nil); res.Status != http.StatusUnauthorized {
		t.Errorf("a portal session: %d %s", res.Status, res.Body)
	}

	application := tests.Recorded(t, "apps.devices").Request
	if res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, application.Path, nil, application.Headers); res.Status != http.StatusOK {
		t.Fatalf("the application's token is refused where it belongs: %d", res.Status)
	}
	headers := map[string]string{"Authorization": application.Headers["Authorization"]}
	if res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/mcp", call, headers); res.Status != http.StatusUnauthorized {
		t.Errorf("an integration token: %d %s", res.Status, res.Body)
	}
}

func Test_agent_connection_ends_with_the_membership(t *testing.T) {
	client, keys := setupDrafting(t)
	exec(t, client, `update public.organizations set agent_access_enabled = true`)
	acme := newDrafting(t, client, keys, sharedOperator, "read")
	harbour := newDrafting(t, client, keys, sharedOperator, "read")
	exec(t, client, `update public.agent_connections set organization_id = (select id from public.organizations where slug = 'harbour-shop')
		where id = (select max(id) from public.agent_connections)`)
	exec(t, client, `insert into public.oauth_refresh_tokens (id, access_token_id, revoked, expires_at)
		select 'refresh' || right(id, 5), id, false, '2099-01-01' from public.oauth_access_tokens where id like '%agent0%'`)
	if tools := harbour.list(); !slices.Contains(tools, "get_overview") {
		t.Fatalf("the connection does not work: %v", tools)
	}

	exec(t, client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select r.id, 'App\Domain\Shared\Models\User', u.id, r.organization_id from public.roles r join public.organizations o on o.id = r.organization_id, public.users u
		where r.name = 'organization-admin' and o.slug = 'harbour-shop' and u.email = 'nobody@example.test'`)
	admin := tests.NewBrowser(t, client.Client)
	admin.SignIn("nobody@example.test")
	member := value[int64](t, client, `select id from public.users where email = ?`, sharedOperator)
	path := "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = 'harbour-shop'`) + "/members/" + strconv.FormatInt(member, 10)
	if res := admin.Send(http.MethodDelete, path, nil, nil); res.Status != http.StatusNoContent {
		t.Fatalf("removing the member: %d %s", res.Status, res.Body)
	}

	got := value[string](t, client, `select string_agg(o.slug || ' ' || coalesce(c.revoked_reason, 'active') || ' ' || coalesce(b.email, '-') || ' ' || a.revoked || ' ' || r.revoked, '; ' order by c.id)
		from public.agent_connections c join public.organizations o on o.id = c.organization_id
		join public.oauth_access_tokens a on a.client_id = c.oauth_client_id join public.oauth_refresh_tokens r on r.access_token_id = a.id
		left join public.users b on b.id = c.revoked_by_user_id
		where c.id > (select max(id) - 2 from public.agent_connections)`)
	if got != "acme-manufacturing active - false false; harbour-shop membership_removed nobody@example.test true true" {
		t.Errorf("the connections are: %s", got)
	}
	headers := map[string]string{"Authorization": "Bearer " + harbour.bearer, "Accept": "application/json, text/event-stream"}
	if res := harbour.agent.Send(http.MethodPost, "/mcp", json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), headers); res.Status != http.StatusUnauthorized {
		t.Errorf("the ended connection answers: %d %s", res.Status, res.Body)
	}
	if got := acme.call("get_overview", map[string]any{}); got.failed {
		t.Errorf("the other organization's connection ended too: %+v", got)
	}
}

func Test_agent_registration_is_limited_for_each_address(t *testing.T) {
	client := oauthBuild(t, oauthKeys(t), "true", "false", "*")
	body := map[string]any{"client_name": "Agent", "redirect_uris": []string{"https://agent.example.test/callback"}}
	agent := tests.NewBrowser(t, client.Client)
	for attempt := range 11 {
		want := http.StatusCreated
		if attempt == 10 {
			want = http.StatusTooManyRequests
		}
		if res := agent.Send(http.MethodPost, "/oauth/register", body, map[string]string{}); res.Status != want {
			t.Fatalf("registration %d: %d %s", attempt+1, res.Status, res.Body)
		}
	}
	if res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/oauth/register", body, map[string]string{}); res.Status != http.StatusCreated {
		t.Errorf("another address: %d %s", res.Status, res.Body)
	}
}
