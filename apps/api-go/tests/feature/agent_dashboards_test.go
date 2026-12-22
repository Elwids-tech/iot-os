package feature_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/support/passport"
	"app/tests"
)

// Dashboards an agent prepares and a person applies (spec 004 US5, ADR-060): only this
// build serves them, so these tests stand where the replay of the PHP application's
// answers stands for ported operations. The fixture is the dashboards' (boards.setup):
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
	signed, err := passport.Sign(passport.Token{Client: clientID, ID: tokenID, Issued: time.Now().Add(-time.Minute), Expires: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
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

// A read connection sees the read tools and none that prepare; a drafting one sees all.
func Test_agent_dashboard_tools_by_access_level(t *testing.T) {
	client, keys := setupDrafting(t)
	reader := newDrafting(t, client, keys, "admin@example.test", "read")
	listed := strings.Join(reader.list(), ",")
	if !strings.Contains(listed, "list_dashboards") || !strings.Contains(listed, "get_dashboard") || strings.Contains(listed, "prepare_") || strings.Contains(listed, "get_review_status") {
		t.Fatalf("a read connection is offered %s", listed)
	}
	// A tool the connection is not offered is not there for it.
	res := reader.agent.Send(http.MethodPost, "/mcp", json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"prepare_dashboard","arguments":{}}}`),
		map[string]string{"Authorization": "Bearer " + reader.bearer, "Accept": "application/json, text/event-stream", "Content-Type": "application/json"})
	if !strings.Contains(res.Body, "Tool [prepare_dashboard] not found.") {
		t.Fatalf("a read connection prepared: %d %s", res.Status, res.Body)
	}
	drafter := newDrafting(t, client, keys, "admin@example.test", "draft")
	if listed := strings.Join(drafter.list(), ","); !strings.Contains(listed, "prepare_dashboard_copies") || !strings.Contains(listed, "get_review_status") {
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

// One dashboard prepared, checked as a save checks it, reviewed and applied by the
// person, who alone may open the review.
func Test_agentReview_show_prepare_and_apply_one(t *testing.T) {
	client, keys := setupDrafting(t)
	d := newDrafting(t, client, keys, "admin@example.test", "draft")
	panel := map[string]any{"id": "p-1", "schema_version": 2, "type": "text", "title": "Note", "config": map[string]any{"text": "Hello", "sources": []any{}}}
	document := map[string]any{"widgets": []any{panel}, "layouts": map[string]any{"lg": []any{map[string]any{"i": "p-1", "x": 0, "y": 0, "w": 4, "h": 4}}}}

	// A document that fails the save's checks is prepared, but blocked.
	broken := d.call("prepare_dashboard", map[string]any{"task_title": "Hall dashboards", "summary": "A broken one", "name": "Broken",
		"document": map[string]any{"widgets": []any{map[string]any{"id": "p-1", "schema_version": 2, "type": "nonsense", "config": map[string]any{}}}, "layouts": map[string]any{}}})
	if broken.failed || broken.Data["blocking"] != true || len(list(t, broken.Data["diagnostics"])) == 0 {
		t.Fatalf("a broken document: %+v", broken)
	}
	group := broken.Data["group_id"].(string)
	if !strings.HasSuffix(broken.Data["review_url"].(string), "/agent-reviews/"+group) {
		t.Fatalf("review_url: %v", broken.Data["review_url"])
	}
	good := d.call("prepare_dashboard", map[string]any{"group_id": group, "summary": "A note for the hall", "name": "Hall note", "document": document})
	if good.failed || good.Data["blocking"] != false || good.Data["group_id"] != group {
		t.Fatalf("prepare_dashboard: %+v", good)
	}
	proposal := object(t, good.Data["proposal"])["uuid"].(string)

	// Nothing is saved until the person applies it.
	if n := value[int64](t, client, `select count(*) from public.dashboards where name = 'Hall note'`); n != 0 {
		t.Fatal("preparing saved the dashboard")
	}

	status, shown := d.portal(http.MethodGet, d.review(group), nil)
	if status != http.StatusOK {
		t.Fatalf("show: %d %v", status, shown)
	}
	proposals := list(t, object(t, shown["data"])["proposals"])
	if len(proposals) != 2 {
		t.Fatalf("show: %v", shown)
	}
	hash := object(t, proposals[1])["content_hash"].(string)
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
	blockedHash := object(t, proposals[0])["content_hash"].(string)
	blockedUUID := object(t, proposals[0])["uuid"].(string)
	if status, _ := d.portal(http.MethodPost, d.review(group)+"/proposals/"+blockedUUID+"/apply", map[string]any{"content_hash": blockedHash}); status != http.StatusUnprocessableEntity {
		t.Fatalf("a blocked proposal applied: %d", status)
	}
	if status, _ := d.portal(http.MethodPost, d.review(group)+"/proposals/"+proposal+"/apply", map[string]any{"content_hash": strings.Repeat("0", 64)}); status != http.StatusConflict {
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
	if origin := value[string](t, client, `select coalesce(origin, '') from public.dashboard_revisions where dashboard_id = (select id from public.dashboards where uuid::text = ?) order by id desc limit 1`, made); origin != "agent" {
		t.Fatalf("the saved version's origin is %q", origin)
	}

	// The agent reads where it stands; the person discards the rest.
	got := d.call("get_review_status", map[string]any{"group_id": group})
	if got.failed || object(t, got.Data["counts"])["applied"] != float64(1) {
		t.Fatalf("get_review_status: %+v", got)
	}
	if status, _ := d.portal(http.MethodPost, d.review(group)+"/proposals/"+blockedUUID+"/discard", nil); status != http.StatusNoContent {
		t.Fatalf("discard: %d", status)
	}
	if status, _ := d.portal(http.MethodPost, d.review(group)+"/discard", nil); status != http.StatusNoContent {
		t.Fatalf("discard all: %d", status)
	}
	if status, _ := d.portal(http.MethodGet, d.review(group), nil); status != http.StatusOK {
		t.Fatal("the review is gone after discarding")
	}
}

// A change to a dashboard is prepared at the revision the agent read; once the
// dashboard moves on, the proposal expires rather than overwrite it.
func Test_agentProposal_apply_a_change_expires_when_the_dashboard_moves(t *testing.T) {
	client, keys := setupDrafting(t)
	d := newDrafting(t, client, keys, "admin@example.test", "draft")
	read := d.call("get_dashboard", map[string]any{"dashboard_uuid": board})
	document := map[string]any{"widgets": read.Data["widgets"], "layouts": read.Data["layouts"], "tags": []any{"ops", "agent"}}
	if stale := d.call("prepare_dashboard", map[string]any{"task_title": "Tag it", "summary": "Tag it", "name": "B11 board", "dashboard_uuid": board,
		"revision": 2, "document": document}); stale.Error.Code != "conflict" && stale.Error.Code != "invalid_input" && !stale.failed {
		t.Fatalf("an old revision: %+v", stale)
	}
	got := d.call("prepare_dashboard", map[string]any{"task_title": "Tag it", "summary": "Tag it", "name": "B11 board", "dashboard_uuid": board,
		"revision": 3, "document": document})
	if got.failed || got.Data["blocking"] != false {
		t.Fatalf("prepare a change: %+v", got)
	}
	group := got.Data["group_id"].(string)
	exec(t, client, `update public.dashboards set revision = revision + 1 where uuid::text = ?`, board)
	_, shown := d.portal(http.MethodGet, d.review(group), nil)
	first := object(t, list(t, object(t, shown["data"])["proposals"])[0])
	if first["status"] != "expired" {
		t.Fatalf("the proposal is %v after the dashboard moved", first["status"])
	}
	if status, _ := d.portal(http.MethodPost, d.review(group)+"/proposals/"+first["uuid"].(string)+"/apply",
		map[string]any{"content_hash": first["content_hash"]}); status != http.StatusConflict {
		t.Fatalf("an expired proposal applied: %d", status)
	}
}

// Copies of one device's dashboard for others of its profile, applied all at once; a
// device of another organization fails the whole call, and a device that reports none
// of it gets a copy that cannot be applied.
func Test_agentReview_apply_copies(t *testing.T) {
	client, keys := setupDrafting(t)
	d := newDrafting(t, client, keys, "admin@example.test", "draft")
	if got := d.call("prepare_dashboard_copies", map[string]any{"task_title": "Copies", "summary": "Copies", "source_dashboard_uuid": board,
		"devices": []any{map[string]any{"device_uuid": secondMeter}, map[string]any{"device_uuid": harbourMtr}}}); got.Error.Code != "not_found" {
		t.Fatalf("a device of another organization: %+v", got)
	}
	if got := d.call("prepare_dashboard_copies", map[string]any{"task_title": "Copies", "summary": "Copies", "source_dashboard_uuid": board,
		"devices": []any{map[string]any{"device_uuid": boardMeter}}}); got.Error.Code != "invalid_input" {
		t.Fatalf("the source's own device: %+v", got)
	}
	pump := value[string](t, client, `select uuid::text from public.devices where code = 'pump-01' and organization_id = (select id from public.organizations where slug = ?)`, acmeUUID)
	got := d.call("prepare_dashboard_copies", map[string]any{"task_title": "Copies", "summary": "One per meter", "source_dashboard_uuid": board,
		"name_template": "Meter {device}", "devices": []any{map[string]any{"device_uuid": secondMeter}, map[string]any{"device_uuid": pump, "name": "Pump"}}})
	if got.failed || got.Data["prepared"] != float64(2) || got.Data["blocking"] != float64(1) {
		t.Fatalf("prepare_dashboard_copies: %+v", got)
	}
	copies := list(t, got.Data["copies"])
	if object(t, copies[0])["name"] != "Meter Second meter" || object(t, copies[0])["blocking"] != false || object(t, copies[1])["name"] != "Meter Pump" ||
		object(t, copies[1])["blocking"] != true || len(list(t, object(t, copies[1])["omitted_panels"])) != 1 {
		t.Fatalf("copies: %v", copies)
	}
	group := got.Data["group_id"].(string)

	// Copying again for the same device replaces its open copy.
	again := d.call("prepare_dashboard_copies", map[string]any{"group_id": group, "summary": "Again", "source_dashboard_uuid": board,
		"devices": []any{map[string]any{"device_uuid": secondMeter}}})
	if again.failed {
		t.Fatalf("copying again: %+v", again)
	}

	_, shown := d.portal(http.MethodGet, d.review(group), nil)
	var apply []any
	states := map[string]int{}
	for _, each := range list(t, object(t, shown["data"])["proposals"]) {
		p := object(t, each)
		states[p["status"].(string)]++
		if p["status"] == "open" && p["blocking"] == false {
			apply = append(apply, map[string]any{"uuid": p["uuid"], "content_hash": p["content_hash"]})
			devices := list(t, object(t, p["dashboard"])["devices"])
			if len(devices) != 1 || object(t, devices[0])["uuid"] != secondMeter {
				t.Fatalf("the copy shows %v", devices)
			}
		}
	}
	if states["superseded"] != 1 || len(apply) != 1 {
		t.Fatalf("after copying again: %v", states)
	}
	// A run stops at the first that fails: the blocked copy for the pump, named first.
	var blocked map[string]any
	for _, each := range list(t, object(t, shown["data"])["proposals"]) {
		if p := object(t, each); p["status"] == "open" && p["blocking"] == true {
			blocked = map[string]any{"uuid": p["uuid"], "content_hash": p["content_hash"]}
		}
	}
	status, stopped := d.portal(http.MethodPost, d.review(group)+"/apply", map[string]any{"proposals": append([]any{blocked}, apply...)})
	if failed := object(t, object(t, stopped["data"])["failed"]); status != http.StatusOK || failed["status"] != float64(http.StatusUnprocessableEntity) ||
		len(list(t, object(t, stopped["data"])["applied"])) != 0 {
		t.Fatalf("a run with a blocked proposal first: %d %v", status, stopped)
	}
	status, applied := d.portal(http.MethodPost, d.review(group)+"/apply", map[string]any{"proposals": apply})
	if status != http.StatusOK || len(list(t, object(t, applied["data"])["applied"])) != 1 || object(t, applied["data"])["failed"] != nil {
		t.Fatalf("apply all: %d %v", status, applied)
	}
	if n := value[int64](t, client, `select count(*) from public.dashboards where name = 'B11 board – Second meter' and widgets::text like ?`, "%"+secondMeter+"%"); n != 1 {
		t.Fatalf("%d copies saved for Second meter", n)
	}
}

// The case the copies are for: one dashboard onto a hundred meters of one profile in a
// single call, whose answer fits what an agent is sent, applied all at once.
func Test_agentReview_apply_a_hundred_copies(t *testing.T) {
	client, keys := setupDrafting(t)
	exec(t, client, `do $$
	    declare
	        second public.devices := (select d from public.devices d where d.uuid = '00000000-0000-4000-8000-0000000db1d4');
	    begin
	        insert into public.devices select made.* from generate_series(1, 100) as n,
	          lateral jsonb_populate_record(second, jsonb_build_object('id', (select max(id) from public.devices) + n,
	              'uuid', ('00000000-0000-4000-8000-0000000dc' || lpad(n::text, 3, '0'))::uuid, 'code', 'meter-' || n, 'name', 'Meter ' || n,
	              'applied_configuration_uuid', ('00000000-0000-4000-8000-0000000dd' || lpad(n::text, 3, '0'))::uuid,
	              'desired_configuration_uuid', ('00000000-0000-4000-8000-0000000dd' || lpad(n::text, 3, '0'))::uuid,
	              'last_applied_configuration_uuid', ('00000000-0000-4000-8000-0000000dd' || lpad(n::text, 3, '0'))::uuid)) made;
	        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
	          select ('00000000-0000-4000-8000-0000000dd' || lpad(n::text, 3, '0'))::uuid,
	                 (select id from public.devices where uuid = ('00000000-0000-4000-8000-0000000dc' || lpad(n::text, 3, '0'))::uuid),
	                 c.device_profile_artifact_id, c.revision, c.definition_hash, c.definition, c.created_at
	            from generate_series(1, 100) as n, public.device_configurations c where c.uuid = '00000000-0000-4000-8000-0000000db1c4';
	    end $$`)
	d := newDrafting(t, client, keys, "admin@example.test", "draft")
	var meters []any
	for n := 1; n <= 100; n++ {
		meters = append(meters, map[string]any{"device_uuid": "00000000-0000-4000-8000-0000000dc" + strings.Repeat("0", 3-len(strconv.Itoa(n))) + strconv.Itoa(n)})
	}
	got := d.call("prepare_dashboard_copies", map[string]any{"task_title": "A dashboard per meter", "summary": "One per meter", "source_dashboard_uuid": board, "devices": meters})
	if got.failed || got.Data["prepared"] != float64(100) || got.Data["blocking"] != float64(0) {
		t.Fatalf("a hundred copies: %+v", got)
	}
	group := got.Data["group_id"].(string)
	// One more is past what a review holds.
	if more := d.call("prepare_dashboard", map[string]any{"group_id": group, "summary": "One more", "name": "One more",
		"document": map[string]any{"widgets": []any{}, "layouts": map[string]any{}}}); more.Error.Code != "invalid_input" {
		t.Fatalf("a hundred and first: %+v", more)
	}
	_, shown := d.portal(http.MethodGet, d.review(group), nil)
	var apply []any
	for _, each := range list(t, object(t, shown["data"])["proposals"]) {
		p := object(t, each)
		apply = append(apply, map[string]any{"uuid": p["uuid"], "content_hash": p["content_hash"]})
	}
	status, applied := d.portal(http.MethodPost, d.review(group)+"/apply", map[string]any{"proposals": apply})
	if status != http.StatusOK || len(list(t, object(t, applied["data"])["applied"])) != 100 {
		t.Fatalf("apply all: %d", status)
	}
	if n := value[int64](t, client, `select count(*) from public.dashboards where name like 'B11 board – Meter %'`); n != 100 {
		t.Fatalf("%d copies saved", n)
	}
}

// A person who may not make dashboards gets an agent that may not prepare them.
func Test_agent_dashboard_tools_need_the_persons_permission(t *testing.T) {
	client, keys := setupDrafting(t)
	vik := newDrafting(t, client, keys, "viewer@example.test", "draft")
	got := vik.call("prepare_dashboard", map[string]any{"task_title": "Mine", "summary": "Mine", "name": "Mine",
		"document": map[string]any{"widgets": []any{}, "layouts": map[string]any{}}})
	if got.Error.Code != "permission" {
		t.Fatalf("a viewer prepared a dashboard: %+v", got)
	}
	if got := vik.call("prepare_dashboard_copies", map[string]any{"task_title": "Mine", "summary": "Mine", "source_dashboard_uuid": board,
		"devices": []any{map[string]any{"device_uuid": secondMeter}}}); got.Error.Code != "permission" {
		t.Fatalf("a viewer prepared copies: %+v", got)
	}
}
