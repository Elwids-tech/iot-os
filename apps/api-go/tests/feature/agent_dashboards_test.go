package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/support/passport"
	"app/tests"
)

// Dashboards an agent saves for a person (spec 004 US5, ADR-060, ADR-064), and the
// review page that applies proposals: only this build serves them, so these tests stand
// where the replay of the PHP application's answers stands for ported operations. The fixture is the dashboards' (boards.setup):
// "B11 board" shows Board meter alone; Second meter has the same profile, Spare meter is
// deactivated, Harbour meter belongs to another organization and pump-01 reports none
// of what the board shows.

const (
	board       = "00000000-0000-4000-8000-0000000db1b1"
	boardMeter  = "00000000-0000-4000-8000-0000000db1d1"
	secondMeter = "00000000-0000-4000-8000-0000000db1d4"
	harbourMtr  = "00000000-0000-4000-8000-0000000db1d3"
	acmeUUID    = "acme-manufacturing"
)

// drafting is an agent connected for a person at the access level given, and the
// person's browser on the portal.
type drafting struct {
	t       *testing.T
	client  *laraveltest.Client
	agent   *tests.Browser
	bearer  string
	browser *tests.Browser
	org     string
	calls   int
}

var draftingAgents int

func newDrafting(t *testing.T, client *laraveltest.Client, keys oauthKeyPair, email, level string) *drafting {
	t.Helper()

	return newReaching(t, client, keys, email, level, "organization")
}

// newReaching is an agent connected for a person at the access level and reach given
// (spec 044): reach `organization` connects Acme Manufacturing.
func newReaching(t *testing.T, client *laraveltest.Client, keys oauthKeyPair, email, level, reach string) *drafting {
	t.Helper()
	draftingAgents++
	n := strconv.Itoa(draftingAgents)
	clientID := "00000000-0000-4000-8000-0000000ad0" + strings.Repeat("0", 2-len(n)) + n
	tokenID := strings.Repeat("0", 70) + "agent" + strings.Repeat("0", 5-len(n)) + n
	exec(t, client, `update public.organizations set agent_access_enabled = true where slug = 'acme-manufacturing'`)
	exec(t, client, `insert into public.oauth_clients (id, name, secret, provider, redirect_uris, grant_types, revoked, created_at, updated_at)
		values (?, 'Drafting agent', null, null, '["https://agent.example.test/callback"]', '["authorization_code","refresh_token"]', false, now(), now())`, clientID)
	exec(t, client, `insert into public.agent_connections (uuid, user_id, organization_id, oauth_client_id, access_level, reach, expires_at, created_at, updated_at)
		values (gen_random_uuid(), (select id from public.users where email = ?),
			case when ? = 'organization' then (select id from public.organizations where slug = 'acme-manufacturing') end, ?, ?, ?, '2099-01-01', now(), now())`,
		email, reach, clientID, level, reach)
	exec(t, client, `insert into public.oauth_access_tokens (id, user_id, client_id, name, scopes, revoked, created_at, updated_at, expires_at)
		values (?, (select id from public.users where email = ?), ?, null, '["mcp:use"]', false, now(), now(), '2099-01-01')`, tokenID, email, clientID)
	person := value[int64](t, client, `select id from public.users where email = ?`, email)
	signed, err := passport.Sign(passport.Token{Client: clientID, ID: tokenID, Issued: client.Now().Add(-time.Minute), Expires: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
		Subject: strconv.FormatInt(person, 10), Scopes: []string{"mcp:use"}}, passport.PrivateKey(keys.Private))
	if err != nil {
		t.Fatal(err)
	}
	browser := tests.NewBrowser(t, client.Client)
	if res := browser.SignIn(email); res.Status != http.StatusOK {
		t.Fatalf("%s is not signed in: %d %s", email, res.Status, res.Body)
	}

	return &drafting{t: t, client: client, agent: tests.NewBrowser(t, client.Client), bearer: signed, browser: browser,
		org: value[string](t, client, `select uuid::text from public.organizations where slug = ?`, acmeUUID)}
}

// toolAnswer is a tool's answer: its data, or the error it was refused with.
type toolAnswer struct {
	Data  map[string]any
	Error struct {
		Code    string
		Message string
		Details map[string]any
	}
	failed bool
}

// call calls a tool over MCP.
func (d *drafting) call(name string, arguments map[string]any) toolAnswer {
	d.t.Helper()
	text, failed := d.send(name, arguments)
	var got toolAnswer
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		d.t.Fatalf("%s: %s", name, text)
	}
	got.failed = failed

	return got
}

// rawCall is a tool's answer as the agent reads it.
func (d *drafting) rawCall(name string, arguments map[string]any) string {
	d.t.Helper()
	text, _ := d.send(name, arguments)

	return text
}

// send calls a tool over MCP: its text, and whether it failed.
func (d *drafting) send(name string, arguments map[string]any) (string, bool) {
	d.t.Helper()
	d.calls++
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": d.calls, "method": "tools/call", "params": map[string]any{"name": name, "arguments": arguments}})
	res := d.agent.Send(http.MethodPost, "/mcp", json.RawMessage(body), map[string]string{"Authorization": "Bearer " + d.bearer,
		"Accept": "application/json, text/event-stream", "Content-Type": "application/json; charset=utf-8"})
	if res.Status != http.StatusOK {
		d.t.Fatalf("%s: %d %s", name, res.Status, res.Body)
	}
	var answer struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
		Error any
	}
	if err := json.Unmarshal([]byte(res.Body), &answer); err != nil || answer.Error != nil || len(answer.Result.Content) == 0 {
		d.t.Fatalf("%s: %s", name, res.Body)
	}

	return answer.Result.Content[0].Text, answer.Result.IsError
}

// list lists the tools the connection is offered.
func (d *drafting) list() []string {
	d.t.Helper()
	res := d.agent.Send(http.MethodPost, "/mcp", json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"per_page":50}}`),
		map[string]string{"Authorization": "Bearer " + d.bearer, "Accept": "application/json, text/event-stream", "Content-Type": "application/json"})
	var answer struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if err := json.Unmarshal([]byte(res.Body), &answer); err != nil {
		d.t.Fatal(err)
	}
	var names []string
	for _, tool := range answer.Result.Tools {
		names = append(names, tool.Name)
	}

	return names
}

func (d *drafting) review(group string) string {
	return "/api/v1/organizations/" + d.org + "/agent-reviews/" + group
}

func (d *drafting) portal(method, path string, body any) (int, map[string]any) {
	d.t.Helper()
	res := d.browser.Send(method, path, body, nil)
	var got map[string]any
	if strings.TrimSpace(res.Body) != "" {
		if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
			d.t.Fatalf("%s %s: %d %s", method, path, res.Status, res.Body)
		}
	}

	return res.Status, got
}

func setupDrafting(t *testing.T) (*laraveltest.Client, oauthKeyPair) {
	t.Helper()
	keys := oauthKeys(t)
	client := tests.NewWithEnv(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_AGENTS_REDIRECT_DOMAINS": "*",
		"PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "boards.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	return client, keys
}

func object(t *testing.T, value any) map[string]any {
	t.Helper()
	found, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("not an object: %#v", value)
	}

	return found
}

func list(t *testing.T, value any) []any {
	t.Helper()
	found, ok := value.([]any)
	if !ok {
		t.Fatalf("not a list: %#v", value)
	}

	return found
}

// A read connection sees the read tools and none that save; a drafting one sees all.
func Test_agent_dashboard_tools_by_access_level(t *testing.T) {
	client, keys := setupDrafting(t)
	reader := newDrafting(t, client, keys, "admin@example.test", "read")
	listed := strings.Join(reader.list(), ",")
	if !strings.Contains(listed, "list_dashboards") || !strings.Contains(listed, "get_dashboard") || strings.Contains(listed, "save_dashboard") || strings.Contains(listed, "copy_dashboard") {
		t.Fatalf("a read connection is offered %s", listed)
	}
	// A tool the connection is not offered is not there for it.
	res := reader.agent.Send(http.MethodPost, "/mcp", json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"save_dashboard","arguments":{}}}`),
		map[string]string{"Authorization": "Bearer " + reader.bearer, "Accept": "application/json, text/event-stream", "Content-Type": "application/json"})
	if !strings.Contains(res.Body, "Tool [save_dashboard] not found.") {
		t.Fatalf("a read connection saved: %d %s", res.Status, res.Body)
	}
	drafter := newDrafting(t, client, keys, "admin@example.test", "draft")
	if listed := strings.Join(drafter.list(), ","); !strings.Contains(listed, "save_dashboard") || !strings.Contains(listed, "copy_dashboard") ||
		strings.Contains(listed, "prepare_") || strings.Contains(listed, "get_review_status") {
		t.Fatalf("a drafting connection is offered %s", listed)
	}

	// Reading: the list and one dashboard, which the agent copies from.
	got := reader.call("list_dashboards", map[string]any{"search": "B11"})
	if got.failed || len(list(t, got.Data["dashboards"])) == 0 {
		t.Fatalf("list_dashboards: %+v", got)
	}
	got = reader.call("get_dashboard", map[string]any{"dashboard_uuid": board})
	if got.failed || got.Data["name"] != "B11 board" || got.Data["revision"] != float64(3) || len(list(t, got.Data["devices"])) != 1 {
		t.Fatalf("get_dashboard: %+v", got)
	}
	if got := reader.call("get_dashboard", map[string]any{"dashboard_uuid": "00000000-0000-4000-8000-00000000ffff"}); got.Error.Code != "not_found" {
		t.Fatalf("an unknown dashboard: %+v", got)
	}
}

// noteDocument is one text panel and its layout, a document every check passes.
func noteDocument() map[string]any {
	panel := map[string]any{"id": "p-1", "schema_version": 2, "type": "text", "title": "Note", "config": map[string]any{"text": "Hello", "sources": []any{}}}

	return map[string]any{"widgets": []any{panel}, "layouts": map[string]any{"lg": []any{map[string]any{"i": "p-1", "x": 0, "y": 0, "w": 4, "h": 4}}}}
}

// A new dashboard is saved for the person when it passes the save's check, private to
// them, its version marked as the agent's; one that fails is not saved at all.
func Test_agent_save_dashboard_new(t *testing.T) {
	client, keys := setupDrafting(t)
	d := newDrafting(t, client, keys, "admin@example.test", "draft")

	broken := d.call("save_dashboard", map[string]any{"name": "Broken",
		"document": map[string]any{"widgets": []any{map[string]any{"id": "p-1", "schema_version": 2, "type": "nonsense", "config": map[string]any{}}}, "layouts": map[string]any{}}})
	if !broken.failed || broken.Error.Code != "invalid_input" {
		t.Fatalf("a broken document: %+v", broken)
	}
	if n := value[int64](t, client, `select count(*) from public.dashboards where name = 'Broken'`); n != 0 {
		t.Fatal("a document that failed its check was saved")
	}

	got := d.call("save_dashboard", map[string]any{"name": "Hall note", "document": noteDocument()})
	if got.failed || got.Data["created"] != true {
		t.Fatalf("save_dashboard: %+v", got)
	}
	saved := object(t, got.Data["dashboard"])
	made := saved["uuid"].(string)
	if saved["name"] != "Hall note" || saved["revision"] != float64(1) || saved["access"] != "restricted" ||
		!strings.HasSuffix(saved["portal_url"].(string), "/organizations/"+d.org+"/dashboards/"+made) {
		t.Fatalf("the saved dashboard: %v", saved)
	}
	if origin := value[string](t, client, `select coalesce(origin, '') from public.dashboard_revisions where dashboard_id = (select id from public.dashboards where uuid::text = ?) order by id desc limit 1`, made); origin != "agent" {
		t.Fatalf("the saved version's origin is %q", origin)
	}
	if owner := value[string](t, client, `select u.email from public.dashboards d join public.users u on u.id = d.created_by where d.uuid::text = ?`, made); owner != "admin@example.test" {
		t.Fatalf("the dashboard belongs to %s", owner)
	}
	if n := value[int64](t, client, `select count(*) from public.dashboard_shares where dashboard_id = (select id from public.dashboards where uuid::text = ?)`, made); n != 0 {
		t.Fatalf("the new dashboard has %d shares", n)
	}

	// The person opens it in the portal; another member of the organization cannot.
	if status, _ := d.portal(http.MethodGet, "/api/v1/organizations/"+d.org+"/dashboards/"+made, nil); status != http.StatusOK {
		t.Fatalf("the person opened their dashboard: %d", status)
	}
	vik := tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test")
	if res := vik.Send(http.MethodGet, "/api/v1/organizations/"+d.org+"/dashboards/"+made, nil, nil); res.Status == http.StatusOK {
		t.Fatal("another member opened a dashboard that is not shared with them")
	}
	if listed := newDrafting(t, client, keys, "viewer@example.test", "read").call("list_dashboards", map[string]any{"search": "Hall note"}); len(list(t, listed.Data["dashboards"])) != 0 {
		t.Fatalf("another member's agent lists it: %+v", listed)
	}
}

// A change is saved over the revision the agent read, and keeps the dashboard's
// access; a revision that has moved on is refused rather than overwritten.
func Test_agent_save_dashboard_change(t *testing.T) {
	client, keys := setupDrafting(t)
	d := newDrafting(t, client, keys, "admin@example.test", "draft")
	read := d.call("get_dashboard", map[string]any{"dashboard_uuid": board})
	document := map[string]any{"widgets": read.Data["widgets"], "layouts": read.Data["layouts"], "tags": []any{"ops", "agent"}}
	if stale := d.call("save_dashboard", map[string]any{"name": "B11 board", "dashboard_uuid": board, "revision": 2, "document": document}); stale.Error.Code != "conflict" {
		t.Fatalf("an old revision: %+v", stale)
	}
	got := d.call("save_dashboard", map[string]any{"name": "B11 board", "dashboard_uuid": board, "revision": 3, "document": document})
	if got.failed || got.Data["created"] != false {
		t.Fatalf("save a change: %+v", got)
	}
	saved := object(t, got.Data["dashboard"])
	if saved["uuid"] != board || saved["revision"] != float64(4) || saved["access"] != "organization" {
		t.Fatalf("the changed dashboard: %v", saved)
	}
	if tags := value[string](t, client, `select tags::text from public.dashboards where uuid::text = ?`, board); !strings.Contains(tags, "agent") {
		t.Fatalf("the change was not saved: %s", tags)
	}
	if origin := value[string](t, client, `select coalesce(origin, '') from public.dashboard_revisions where dashboard_id = (select id from public.dashboards where uuid::text = ?) order by id desc limit 1`, board); origin != "agent" {
		t.Fatalf("the change's origin is %q", origin)
	}
	// The same revision again has moved on.
	if again := d.call("save_dashboard", map[string]any{"name": "B11 board", "dashboard_uuid": board, "revision": 3, "document": document}); again.Error.Code != "conflict" {
		t.Fatalf("a revision that moved on: %+v", again)
	}
}

// Copies of one device's dashboard for others of its profile: a device of another
// organization fails the whole call, and a device that reports none of it is skipped
// while the rest are saved.
func Test_agent_copy_dashboard(t *testing.T) {
	client, keys := setupDrafting(t)
	d := newDrafting(t, client, keys, "admin@example.test", "draft")
	if got := d.call("copy_dashboard", map[string]any{"source_dashboard_uuid": board,
		"devices": []any{map[string]any{"device_uuid": secondMeter}, map[string]any{"device_uuid": harbourMtr}}}); got.Error.Code != "not_found" {
		t.Fatalf("a device of another organization: %+v", got)
	}
	if got := d.call("copy_dashboard", map[string]any{"source_dashboard_uuid": board,
		"devices": []any{map[string]any{"device_uuid": boardMeter}}}); got.Error.Code != "invalid_input" {
		t.Fatalf("the source's own device: %+v", got)
	}
	if n := value[int64](t, client, `select count(*) from public.dashboards where name like 'B11 board – %'`); n != 0 {
		t.Fatalf("a refused call saved %d copies", n)
	}
	pump := value[string](t, client, `select uuid::text from public.devices where code = 'pump-01' and organization_id = (select id from public.organizations where slug = ?)`, acmeUUID)
	got := d.call("copy_dashboard", map[string]any{"source_dashboard_uuid": board, "name_template": "Meter {device}",
		"devices": []any{map[string]any{"device_uuid": secondMeter}, map[string]any{"device_uuid": pump, "name": "Pump"}}})
	if got.failed || got.Data["saved"] != float64(1) || got.Data["skipped"] != float64(1) {
		t.Fatalf("copy_dashboard: %+v", got)
	}
	copies := list(t, got.Data["copies"])
	first, second := object(t, copies[0]), object(t, copies[1])
	if first["name"] != "Meter Second meter" || first["saved"] != true || object(t, first["dashboard"])["access"] != "restricted" ||
		second["name"] != "Meter Pump" || second["saved"] != false || second["dashboard"] != nil ||
		len(list(t, second["problems"])) == 0 || len(list(t, second["omitted_panels"])) != 1 {
		t.Fatalf("copies: %v", copies)
	}
	made := object(t, first["dashboard"])["uuid"].(string)
	if n := value[int64](t, client, `select count(*) from public.dashboards where uuid::text = ? and widgets::text like ?`, made, "%"+secondMeter+"%"); n != 1 {
		t.Fatal("the copy does not show Second meter")
	}
	if n := value[int64](t, client, `select count(*) from public.dashboards where name = 'Meter Pump'`); n != 0 {
		t.Fatal("the skipped copy was saved")
	}
}

// moreMeters adds meters of Second meter's profile, "Meter 1" and on, and answers their UUIDs.
func moreMeters(t *testing.T, client *laraveltest.Client, count int) []string {
	t.Helper()
	exec(t, client, `do $$
	    declare
	        second public.devices := (select d from public.devices d where d.uuid = '00000000-0000-4000-8000-0000000db1d4');
	    begin
	        insert into public.devices select made.* from generate_series(1, `+strconv.Itoa(count)+`) as n,
	          lateral jsonb_populate_record(second, jsonb_build_object('id', (select max(id) from public.devices) + n,
	              'uuid', ('00000000-0000-4000-8000-0000000dc' || lpad(n::text, 3, '0'))::uuid, 'code', 'meter-' || n, 'name', 'Meter ' || n,
	              'applied_configuration_uuid', ('00000000-0000-4000-8000-0000000dd' || lpad(n::text, 3, '0'))::uuid,
	              'desired_configuration_uuid', ('00000000-0000-4000-8000-0000000dd' || lpad(n::text, 3, '0'))::uuid,
	              'last_applied_configuration_uuid', ('00000000-0000-4000-8000-0000000dd' || lpad(n::text, 3, '0'))::uuid)) made;
	        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
	          select ('00000000-0000-4000-8000-0000000dd' || lpad(n::text, 3, '0'))::uuid,
	                 (select id from public.devices where uuid = ('00000000-0000-4000-8000-0000000dc' || lpad(n::text, 3, '0'))::uuid),
	                 c.device_profile_artifact_id, c.revision, c.definition_hash, c.definition, c.created_at
	            from generate_series(1, `+strconv.Itoa(count)+`) as n, public.device_configurations c where c.uuid = '00000000-0000-4000-8000-0000000db1c4';
	    end $$`)
	meters := make([]string, count)
	for i := range meters {
		meters[i] = fmt.Sprintf("00000000-0000-4000-8000-0000000dc%03d", i+1)
	}

	return meters
}

// The case the copies are for: one dashboard onto a hundred meters of one profile in a
// single call, whose answer fits what an agent is sent.
func Test_agent_copy_dashboard_onto_a_hundred(t *testing.T) {
	client, keys := setupDrafting(t)
	made := moreMeters(t, client, 100)
	d := newDrafting(t, client, keys, "admin@example.test", "draft")
	var meters []any
	for _, meter := range made {
		meters = append(meters, map[string]any{"device_uuid": meter})
	}
	text, failed := d.send("copy_dashboard", map[string]any{"source_dashboard_uuid": board, "devices": meters})
	var got toolAnswer
	if err := json.Unmarshal([]byte(text), &got); err != nil || failed || got.Data["saved"] != float64(100) || got.Data["skipped"] != float64(0) {
		t.Fatalf("a hundred copies: %.400s", text)
	}
	if len(text) > 60_000 {
		t.Fatalf("the answer is %d bytes", len(text))
	}
	if n := value[int64](t, client, `select count(*) from public.dashboards where name like 'B11 board – Meter %' and access = 'restricted'`); n != 100 {
		t.Fatalf("%d copies saved", n)
	}
}

// A person who may not make dashboards gets an agent that may not save them.
func Test_agent_dashboard_tools_need_the_persons_permission(t *testing.T) {
	client, keys := setupDrafting(t)
	vik := newDrafting(t, client, keys, "viewer@example.test", "draft")
	got := vik.call("save_dashboard", map[string]any{"name": "Mine", "document": noteDocument()})
	if got.Error.Code != "permission" {
		t.Fatalf("a viewer saved a dashboard: %+v", got)
	}
	if got := vik.call("save_dashboard", map[string]any{"name": "B11 board", "dashboard_uuid": board, "revision": 3, "document": noteDocument()}); got.Error.Code != "permission" && got.Error.Code != "not_found" {
		t.Fatalf("a viewer changed a dashboard: %+v", got)
	}
	if got := vik.call("copy_dashboard", map[string]any{"source_dashboard_uuid": board,
		"devices": []any{map[string]any{"device_uuid": secondMeter}}}); got.Error.Code != "permission" {
		t.Fatalf("a viewer copied a dashboard: %+v", got)
	}
}

// seeded is a proposal stored straight into a review: the tools no longer prepare
// dashboards (ADR-064), and the review page is kept for the drafts that still do.
type seeded struct {
	target      string
	base        int64
	payload     map[string]any
	diagnostics []any
}

// seedReview stores a review of the person's agent with its proposals and answers the
// group's UUID.
func seedReview(t *testing.T, client *laraveltest.Client, email string, proposals ...seeded) string {
	t.Helper()
	group := value[string](t, client, `
		insert into public.agent_proposal_groups (uuid, agent_connection_id, organization_id, user_id, title, status, created_at, updated_at)
		select gen_random_uuid(), c.id, o.id, c.user_id, 'Hall dashboards', 'open', now(), now()
		  from public.agent_connections c, public.organizations o
		 where c.user_id = (select id from public.users where email = ?) and o.slug = ?
		 order by c.id desc limit 1
		returning uuid::text`, email, acmeUUID)
	for n, each := range proposals {
		if _, found := each.payload["defaults"]; !found {
			each.payload["defaults"] = map[string]any{"range": map[string]any{"mode": "relative", "preset": "6h"}, "timezone": "browser", "refresh": 5}
		}
		payload, _ := json.Marshal(each.payload)
		diagnostics := each.diagnostics
		if diagnostics == nil {
			diagnostics = []any{}
		}
		found, _ := json.Marshal(diagnostics)
		var target, base any
		if each.target != "" {
			target, base = each.target, each.base
		}
		exec(t, client, `
			insert into public.agent_proposals (uuid, agent_proposal_group_id, kind, target_uuid, base_revision, summary, payload, diagnostics, content_hash, status, expires_at, created_at, updated_at)
			values (gen_random_uuid(), (select id from public.agent_proposal_groups where uuid::text = ?), 'dashboard', ?::uuid, ?, 'A proposal', ?::jsonb, ?::jsonb, ?, 'open', now() + interval '7 days', now(), now())`,
			group, target, base, string(payload), string(found), strings.Repeat(strconv.Itoa(n%10), 64))
	}

	return group
}

// The review page: the person alone opens it, previews a proposal, cannot apply a
// blocked one or one whose hash changed, applies the right one once, and discards the
// rest.
func Test_agentReview_show_preview_apply_and_discard(t *testing.T) {
	client, keys := setupDrafting(t)
	d := newDrafting(t, client, keys, "admin@example.test", "draft")
	note := noteDocument()
	note["name"] = "Hall note"
	group := seedReview(t, client, "admin@example.test",
		seeded{payload: map[string]any{"name": "Broken", "widgets": []any{}, "layouts": map[string]any{}},
			diagnostics: []any{map[string]any{"severity": "error", "path": "widgets.0.type", "message": "The panel type is not known."}}},
		seeded{payload: note})

	status, shown := d.portal(http.MethodGet, d.review(group), nil)
	if status != http.StatusOK {
		t.Fatalf("show: %d %v", status, shown)
	}
	proposals := list(t, object(t, shown["data"])["proposals"])
	if len(proposals) != 2 {
		t.Fatalf("show: %v", shown)
	}
	blocked, good := object(t, proposals[0]), object(t, proposals[1])
	if blocked["blocking"] != true || good["blocking"] != false {
		t.Fatalf("blocking: %v %v", blocked["blocking"], good["blocking"])
	}
	proposal, hash := good["uuid"].(string), good["content_hash"].(string)
	if status, preview := d.portal(http.MethodGet, d.review(group)+"/proposals/"+proposal+"/preview", nil); status != http.StatusOK ||
		object(t, preview["data"])["name"] != "Hall note" {
		t.Fatalf("preview: %d %v", status, preview)
	}

	// Another person, and the person in a browser that is not signed in, see nothing.
	vik := tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test")
	if res := vik.Send(http.MethodGet, d.review(group), nil, nil); res.Status != http.StatusNotFound {
		t.Fatalf("another person opened the review: %d", res.Status)
	}
	if res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, d.review(group), nil, nil); res.Status != http.StatusUnauthorized {
		t.Fatalf("a guest opened the review: %d", res.Status)
	}

	// The blocked one is refused; a stale hash is a conflict; the right one applies, once.
	if status, _ := d.portal(http.MethodPost, d.review(group)+"/proposals/"+blocked["uuid"].(string)+"/apply", map[string]any{"content_hash": blocked["content_hash"]}); status != http.StatusUnprocessableEntity {
		t.Fatalf("a blocked proposal applied: %d", status)
	}
	if status, _ := d.portal(http.MethodPost, d.review(group)+"/proposals/"+proposal+"/apply", map[string]any{"content_hash": strings.Repeat("f", 64)}); status != http.StatusConflict {
		t.Fatalf("a changed proposal applied: %d", status)
	}
	status, applied := d.portal(http.MethodPost, d.review(group)+"/proposals/"+proposal+"/apply", map[string]any{"content_hash": hash})
	if status != http.StatusOK {
		t.Fatalf("apply: %d %v", status, applied)
	}
	made := object(t, object(t, applied["data"])["result"])["dashboard_uuid"].(string)
	if status, again := d.portal(http.MethodPost, d.review(group)+"/proposals/"+proposal+"/apply", map[string]any{"content_hash": hash}); status != http.StatusOK ||
		object(t, object(t, again["data"])["result"])["dashboard_uuid"] != made {
		t.Fatalf("applying again: %d %v", status, again)
	}
	if row := value[string](t, client, `select d.access || ' ' || coalesce(r.origin, '') from public.dashboards d join public.dashboard_revisions r on r.dashboard_id = d.id
		where d.uuid::text = ? order by r.id desc limit 1`, made); row != "restricted agent" {
		t.Fatalf("the applied dashboard is %q", row)
	}

	if status, _ := d.portal(http.MethodPost, d.review(group)+"/proposals/"+blocked["uuid"].(string)+"/discard", nil); status != http.StatusNoContent {
		t.Fatalf("discard: %d", status)
	}
	if status, _ := d.portal(http.MethodPost, d.review(group)+"/discard", nil); status != http.StatusNoContent {
		t.Fatalf("discard all: %d", status)
	}
	if status, _ := d.portal(http.MethodGet, d.review(group), nil); status != http.StatusOK {
		t.Fatal("the review is gone after discarding")
	}
}

// A proposed change expires once its dashboard moves past the revision it was made at;
// the rest of the review applies in one run, which stops at the first that fails.
func Test_agentReview_apply_all_and_expire(t *testing.T) {
	client, keys := setupDrafting(t)
	d := newDrafting(t, client, keys, "admin@example.test", "draft")
	read := d.call("get_dashboard", map[string]any{"dashboard_uuid": board})
	change := map[string]any{"name": "B11 board", "widgets": read.Data["widgets"], "layouts": read.Data["layouts"], "tags": []any{"ops"}}
	first, second := noteDocument(), noteDocument()
	first["name"], second["name"] = "Note one", "Note two"
	group := seedReview(t, client, "admin@example.test", seeded{target: board, base: 3, payload: change}, seeded{payload: first}, seeded{payload: second})
	exec(t, client, `update public.dashboards set revision = revision + 1 where uuid::text = ?`, board)

	_, shown := d.portal(http.MethodGet, d.review(group), nil)
	proposals := list(t, object(t, shown["data"])["proposals"])
	expired := object(t, proposals[0])
	if expired["status"] != "expired" {
		t.Fatalf("the change is %v after the dashboard moved", expired["status"])
	}
	if status, _ := d.portal(http.MethodPost, d.review(group)+"/proposals/"+expired["uuid"].(string)+"/apply",
		map[string]any{"content_hash": expired["content_hash"]}); status != http.StatusConflict {
		t.Fatalf("an expired proposal applied: %d", status)
	}
	var apply []any
	for _, each := range proposals[1:] {
		p := object(t, each)
		apply = append(apply, map[string]any{"uuid": p["uuid"], "content_hash": p["content_hash"]})
	}
	status, stopped := d.portal(http.MethodPost, d.review(group)+"/apply", map[string]any{"proposals": append([]any{map[string]any{"uuid": expired["uuid"], "content_hash": expired["content_hash"]}}, apply...)})
	if status != http.StatusOK || object(t, stopped["data"])["failed"] == nil || len(list(t, object(t, stopped["data"])["applied"])) != 0 {
		t.Fatalf("a run with an expired proposal first: %d %v", status, stopped)
	}
	status, applied := d.portal(http.MethodPost, d.review(group)+"/apply", map[string]any{"proposals": apply})
	if status != http.StatusOK || len(list(t, object(t, applied["data"])["applied"])) != 2 || object(t, applied["data"])["failed"] != nil {
		t.Fatalf("apply all: %d %v", status, applied)
	}
}
