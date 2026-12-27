package feature_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/domain/agents"
	"app/domain/signin"
	routing "app/routes"
	"app/tests"
)

// The guards of sign-in applications (spec 052, ADR-079), whose clients only learn who a
// person is: never connected as an agent, never pruned as one, and their tokens act for
// nobody. Each test first shows that the same client gets through without an application.

// asSignIn makes a client that of an organization's sign-in application.
func asSignIn(t *testing.T, client *laraveltest.Client, oauthClient string) {
	t.Helper()
	exec(t, client, `insert into public.sign_in_applications (uuid, organization_id, name, oauth_client_id, created_at, updated_at)
		values (gen_random_uuid(), (select id from public.organizations where slug = 'acme-manufacturing'), 'Shift log', ?, now(), now())`, oauthClient)
}

func notSignIn(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	exec(t, client, `delete from public.sign_in_applications`)
}

func Test_sign_in_client_is_never_connected_as_an_agent(t *testing.T) {
	client, people := consentBuild(t)
	const oauthClient = "00000000-0000-4000-8000-00000000ac21"
	acme := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	connections := value[int](t, client, `select count(*) from public.agent_connections`)
	codes := value[int](t, client, `select count(*) from public.oauth_auth_codes`)

	for path, body := range map[string]map[string]string{
		"current":     nil,
		"approve":     {"organization_uuid": acme, "access_level": "read"},
		"approve-all": {"access_level": "draft"},
		"deny":        {},
	} {
		notSignIn(t, client)
		people.asha.Send(http.MethodGet, "/oauth/authorize?"+url.Values{"response_type": {"code"}, "client_id": {oauthClient},
			"redirect_uri": {"http://127.0.0.1:50000/callback"}, "code_challenge": {consentChallenge}, "code_challenge_method": {"S256"}}.Encode(),
			nil, map[string]string{"Accept": "text/html"})
		current := people.asha.Send(http.MethodGet, "/api/v1/agent-authorizations/current", nil, nil)
		var waiting struct {
			Data struct {
				AuthToken string `json:"auth_token"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(current.Body), &waiting); err != nil || waiting.Data.AuthToken == "" {
			t.Fatalf("%s: nothing waiting for an agent's client: %d %s", path, current.Status, current.Body)
		}

		asSignIn(t, client, oauthClient)
		method := http.MethodGet
		var sent any
		if body != nil {
			body["auth_token"] = waiting.Data.AuthToken
			method, sent = http.MethodPost, body
		}
		if res := people.asha.Send(method, "/api/v1/agent-authorizations/"+path, sent, nil); res.Status != http.StatusNotFound || !strings.Contains(res.Body, "No agent connection is waiting") {
			t.Errorf("%s of a sign-in client: %d %s", path, res.Status, res.Body)
		}
	}
	if made := value[int](t, client, `select count(*) from public.agent_connections`) - connections; made != 0 {
		t.Errorf("%d connections were made", made)
	}
	if made := value[int](t, client, `select count(*) from public.oauth_auth_codes`) - codes; made != 0 {
		t.Errorf("%d codes were issued", made)
	}
}

func Test_sign_in_client_token_is_refused_by_mcp(t *testing.T) {
	client, keys := setupDrafting(t)
	agent := newDrafting(t, client, keys, "admin@example.test", "read")
	send := func() int {
		return agent.agent.Send(http.MethodPost, "/mcp", json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"ping"}`),
			map[string]string{"Authorization": "Bearer " + agent.bearer, "Accept": "application/json, text/event-stream", "Content-Type": "application/json"}).Status
	}
	if status := send(); status != http.StatusOK {
		t.Fatalf("the agent's token: %d", status)
	}
	oauthClient := value[string](t, client, `select oauth_client_id::text from public.agent_connections where revoked_at is null order by id desc limit 1`)
	asSignIn(t, client, oauthClient)
	if status := send(); status != http.StatusUnauthorized {
		t.Errorf("a sign-in client's token at /mcp: %d", status)
	}
	stillGood(t, client, oauthClient)
}

func Test_sign_in_client_token_is_refused_by_partner_routes(t *testing.T) {
	var key string
	if err := json.Unmarshal(tests.Recorded(t, "partners.key").Request.Body, &key); err != nil {
		t.Fatal(err)
	}
	client, _ := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_PARTNER_CONNECTIONS_ENABLED": "true", "PASSPORT_PUBLIC_KEY": key})
	exec(t, client, recordedSQL(t, "partners.setup"))
	exec(t, client, recordedSQL(t, "partners.tokens"))

	// A recorded read that a person's token was let into, for the address and the token.
	read := tests.Recorded(t, "partners.read").Request
	organization := strings.SplitN(strings.SplitN(read.Path, "/organizations/", 2)[1], "/", 2)[0]
	const missing = "00000000-0000-4000-8000-00000000dead"
	base := "/api/integration/v1/organizations/" + organization
	headers := map[string]string{"Authorization": read.Headers["Authorization"]}
	routes := []struct{ method, path string }{
		{http.MethodGet, base + "/devices/" + missing},
		{http.MethodPost, base + "/devices/" + missing + "/commands/send"},
		{http.MethodGet, base + "/commands/" + missing},
		{http.MethodPost, base + "/alerts/" + missing + "/acknowledge"},
	}
	partners := 0
	for _, operation := range routing.Operations {
		if operation.Partner {
			partners++
		}
	}
	if partners != len(routes) {
		t.Fatalf("a person's token opens %d operations; this test asks %d", partners, len(routes))
	}
	browser := tests.NewBrowser(t, client.Client)
	for _, route := range routes {
		if res := browser.Send(route.method, route.path, nil, headers); res.Status == http.StatusUnauthorized {
			t.Fatalf("%s %s refused a partner's token: %s", route.method, route.path, res.Body)
		}
	}
	oauthClient := value[string](t, client, `select oauth_client_id::text from public.agent_connections c where access_level = 'operate' and revoked_at is null
		and exists (select 1 from public.oauth_access_tokens t where t.client_id = c.oauth_client_id and t.user_id = c.user_id and not t.revoked) order by id limit 1`)
	asSignIn(t, client, oauthClient)
	for _, route := range routes {
		if res := browser.Send(route.method, route.path, nil, headers); res.Status != http.StatusUnauthorized {
			t.Errorf("%s %s let a sign-in client's token in: %d %s", route.method, route.path, res.Status, res.Body)
		}
	}
	stillGood(t, client, oauthClient)
}

// stillGood checks that refusing a client's token revoked none of what it holds.
func stillGood(t *testing.T, client *laraveltest.Client, oauthClient string) {
	t.Helper()
	if live := value[int](t, client, `select count(*) from public.oauth_access_tokens where client_id = ? and not revoked`, oauthClient); live == 0 {
		t.Error("the refusal revoked the token")
	}
}

func Test_sign_in_client_is_not_pruned(t *testing.T) {
	client := tests.New(t)
	const kept, unused = "00000000-0000-4000-8000-0000000052a1", "00000000-0000-4000-8000-0000000052a2"
	for _, id := range []string{kept, unused} {
		exec(t, client, `insert into public.oauth_clients (id, name, redirect_uris, grant_types, revoked, created_at, updated_at)
			values (?, 'Shift log', '["https://log.example.test/callback"]', '["authorization_code","refresh_token"]', false, now() - interval '3 days', now())`, id)
	}
	asSignIn(t, client, kept)
	if _, _, _, err := agents.Prune(client.Context()); err != nil {
		t.Fatal(err)
	}
	if left := value[string](t, client, `select coalesce(string_agg(id::text, ' '), '') from public.oauth_clients where id in (?, ?)`, kept, unused); left != kept {
		t.Errorf("left after pruning: %q", left)
	}
}

func Test_sign_in_client_kinds(t *testing.T) {
	client, _ := consentBuild(t)
	partner := value[string](t, client, `select oauth_client_id::text from public.integration_applications where oauth_client_id is not null limit 1`)
	const oauthClient = "00000000-0000-4000-8000-00000000ac21"
	is := func(id string, want signin.Kind) {
		t.Helper()
		if got, err := signin.KindOf(client.Context(), id); err != nil || got != want {
			t.Errorf("%s is %q (%v), want %q", id, got, err, want)
		}
	}
	is(partner, signin.Partner)
	is(oauthClient, signin.Agent)
	asSignIn(t, client, oauthClient)
	is(oauthClient, signin.Application)
}

// A deleted organization's applications go with it, and their clients end first: left
// live, they would count as agents'.
func Test_sign_in_clients_end_with_their_organization(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "platform-deletion.setup"))
	const oauthClient = "00000000-0000-4000-8000-0000000052b1"
	exec(t, client, `insert into public.oauth_clients (id, name, redirect_uris, grant_types, revoked, created_at, updated_at)
		values (?, 'Shift log', '["https://log.example.test/callback"]', '["authorization_code","refresh_token"]', false, now(), now())`, oauthClient)
	exec(t, client, `insert into public.sign_in_applications (uuid, organization_id, name, oauth_client_id, created_at, updated_at)
		values (gen_random_uuid(), 950, 'Shift log', ?, now(), now())`, oauthClient)
	exec(t, client, `insert into public.oauth_access_tokens (id, user_id, client_id, scopes, revoked, created_at, updated_at, expires_at)
		values (repeat('a', 80), (select id from public.users where email = 'viewer@example.test'), ?, '["openid"]', false, now(), now(), '2099-01-01')`, oauthClient)
	exec(t, client, `insert into public.oauth_refresh_tokens (id, access_token_id, revoked, expires_at) values (repeat('b', 80), repeat('a', 80), false, '2099-01-01')`)

	answers(t, signedInPerson(t, client, "manager@example.test").Send(http.MethodDelete, doomedConfirmed, nil, nil), http.StatusNoContent)
	if left := value[string](t, client, `select (select count(*) from public.sign_in_applications) || ' applications, client revoked ' || (select revoked from public.oauth_clients where id = ?)
		|| ', token ' || (select revoked from public.oauth_access_tokens where id = repeat('a', 80)) || ', refresh ' || (select revoked from public.oauth_refresh_tokens where id = repeat('b', 80))`, oauthClient); left != "0 applications, client revoked true, token true, refresh true" {
		t.Errorf("after the deletion: %s", left)
	}
}

func Test_sign_in_tables_refuse_what_the_rules_forbid(t *testing.T) {
	client, _ := consentBuild(t)
	asSignIn(t, client, "00000000-0000-4000-8000-00000000ac21")
	exec(t, client, `insert into public.sign_in_approvals (uuid, user_id, sign_in_application_id, scopes, approved_at, last_used_at)
		select gen_random_uuid(), (select id from public.users where email = 'viewer@example.test'), id, '["openid"]', now(), now() from public.sign_in_applications`)
	for name, statement := range map[string]string{
		"an organization's application is trusted":     `update public.sign_in_applications set trusted = true`,
		"six addresses to return to after signing out": `update public.sign_in_applications set post_logout_redirect_uris = '["1","2","3","4","5","6"]'`,
		"a sign-out notice over http":                  `update public.sign_in_applications set backchannel_logout_uri = 'http://log.example.test/out'`,
		"a second live approval": `insert into public.sign_in_approvals (uuid, user_id, sign_in_application_id, scopes, approved_at, last_used_at)
			select gen_random_uuid(), user_id, sign_in_application_id, scopes, now(), now() from public.sign_in_approvals`,
		"an approval ended for no reason": `update public.sign_in_approvals set revoked_at = now()`,
		"the client deleted under it":     `delete from public.oauth_clients where id in (select oauth_client_id from public.sign_in_applications)`,
	} {
		// The refusal is caught where it happens, so the test's transaction goes on.
		exec(t, client, `do $do$ begin
			begin
				`+statement+`;
			exception when integrity_constraint_violation or check_violation or unique_violation or foreign_key_violation or restrict_violation then
				return;
			end;
			raise exception 'allowed: `+strings.ReplaceAll(name, "'", "''")+`';
		end $do$`)
	}
	exec(t, client, `update public.sign_in_approvals set revoked_at = now(), revoked_reason = 'disconnected'`)
	exec(t, client, `insert into public.sign_in_approvals (uuid, user_id, sign_in_application_id, scopes, approved_at, last_used_at)
		select gen_random_uuid(), user_id, sign_in_application_id, scopes, now(), now() from public.sign_in_approvals`)
}
