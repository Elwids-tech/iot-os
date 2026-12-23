package feature_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/webtest"

	"app/domain/administration"
	"app/tests"
)

// Behaviour of the administration that only the PHP application's own tests checked.

// secondSteps are the authenticator secrets of the cast who have one.
var secondSteps = map[string]string{"manager@example.test": managerSecret, "chief@example.test": chiefSecret, "twostep@example.test": twoStepSecret}

// signedInPerson signs one of the cast in on the platform, second step included.
func signedInPerson(t *testing.T, client *laraveltest.Client, email string) *tests.Browser {
	t.Helper()
	browser := tests.NewBrowser(t, client.Client)
	res := browser.SignIn(email)
	if secret, asked := secondSteps[email]; asked && res.Status == http.StatusAccepted {
		res = browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, secret, 0)}, nil)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("%s's sign-in answered %d: %s", email, res.Status, res.Body)
	}

	return browser
}

// answers fails the test unless a response has the status, and its body holds the text.
func answers(t *testing.T, res *webtest.Response, status int, holds ...string) {
	t.Helper()
	if res.Status != status {
		t.Fatalf("answered %d, not %d: %s", res.Status, status, res.Body)
	}
	for _, text := range holds {
		if !strings.Contains(res.Body, text) {
			t.Fatalf("the answer does not hold %s: %s", text, res.Body)
		}
	}
}

const (
	doomedPath = "/api/v1/admin/organizations/0d0e0000-0000-4000-8000-000000000950"
	// The confirmation goes in the query, as the contract says and the admin app sends it.
	doomedConfirmed = doomedPath + "?slug=doomed-works"
)

// A key to organizations that neither cascades nor is dealt with would make a deletion
// fail, or lose what the platform keeps: a new one has to be classified.
func Test_organization_deletion_EveryKeyToOrganizationsIsDealtWith(t *testing.T) {
	client := tests.New(t)
	removedFirst := []string{"activity_log", "telemetry_retention_settings"}
	kept := []string{"billing_account_assignments", "billing_usage_shares", "sign_ups", "support_tickets"}
	keys, err := db.Select[struct{ Name, Deletes string }](client.Context(), `select child.relname::text as name, key.confdeltype::text as deletes
		from pg_constraint key join pg_class child on child.oid = key.conrelid
		where key.contype = 'f' and key.confrelid = 'public.organizations'::regclass order by 1`)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) <= 30 {
		t.Fatalf("found only %d keys to organizations", len(keys))
	}
	for _, key := range keys {
		switch {
		case slices.Contains(kept, key.Name):
			if key.Deletes != "n" {
				t.Errorf("%s is kept, and its key does not set null (%s)", key.Name, key.Deletes)
			}
		case key.Deletes != "c" && !slices.Contains(removedFirst, key.Name) && !slices.Contains(administration.BlockingTables(), key.Name):
			t.Errorf("%s does not cascade (%s): make it block a deletion, or remove or keep its rows", key.Name, key.Deletes)
		}
	}
	for _, table := range slices.Concat(administration.BlockingTables(), removedFirst, kept) {
		if !value[bool](t, client, `select exists (select 1 from information_schema.columns
			where table_schema = 'public' and table_name = ? and column_name = 'organization_id')`, table) {
			t.Errorf("%s names no organization", table)
		}
	}
}

// Work people made and things that run outside the database keep an organization,
// archived and soft-deleted ones too.
func Test_v1_admin_organizations_destroy_IsRefusedByEachBlocker(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "platform-deletion.setup"))
	mona := signedInPerson(t, client, "manager@example.test")
	const connection = `insert into public.sparkplug_connections (id, uuid, organization_id, name, group_id, host_id, username, password, created_at, updated_at)
		values (95001, gen_random_uuid(), 950, 'Line', 'doomed', 'doomed', 'doomed-950', 'x', now(), now())`
	for _, blocker := range []struct {
		key  string
		sql  []string
		undo []string
	}{
		{"devices", []string{`insert into public.devices (uuid, organization_id, code, name, lifecycle, created_at, updated_at)
			values (gen_random_uuid(), 950, 'pump-1', 'Pump', 'archived', now(), now())`}, []string{"devices"}},
		{"broker_connections", []string{connection}, []string{"sparkplug_connections"}},
		{"gateways", []string{connection, `insert into public.sparkplug_gateways (uuid, organization_id, sparkplug_connection_id, name, edge_node_id, created_at, updated_at)
			values (gen_random_uuid(), 950, 95001, 'Gateway', 'edge', now(), now())`}, []string{"sparkplug_gateways", "sparkplug_connections"}},
		{"adapter_runtimes", []string{`insert into public.device_adapter_tenants (uuid, organization_id, listen_port, runtime_token, ingress_admin_password, created_at, updated_at)
			values (gen_random_uuid(), 950, 18899, 'x', 'x', now(), now())`}, []string{"device_adapter_tenants"}},
		{"device_profiles", []string{`insert into public.device_profiles (uuid, organization_id, code, name, deleted_at, created_at, updated_at)
			values (gen_random_uuid(), 950, 'meter', 'Meter', now(), now(), now())`}, []string{"device_profiles"}},
		{"automations", []string{`insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, created_at, updated_at)
			values (gen_random_uuid(), 950, 'Too hot', '[]', '[]', repeat('a', 64), now(), now())`}, []string{"automation_workflows"}},
		{"integrations", []string{`insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, created_at, updated_at)
			values (gen_random_uuid(), 950, 'ERP', '[]', '[]', now(), now())`}, []string{"integration_applications"}},
		{"geofences", []string{`insert into public.geofences (uuid, organization_id, name, geometry, created_at, updated_at)
			values (gen_random_uuid(), 950, 'Yard', '{}', now(), now())`}, []string{"geofences"}},
	} {
		for _, sql := range blocker.sql {
			exec(t, client, sql)
		}
		answers(t, mona.Send(http.MethodGet, doomedPath+"/deletion", nil, nil), http.StatusOK, `"deletable":false`, `"key":"`+blocker.key+`"`)
		answers(t, mona.Send(http.MethodDelete, doomedConfirmed, nil, nil), http.StatusConflict, `"key":"`+blocker.key+`"`)
		client.AssertDatabaseHas("public.organizations", map[string]any{"id": 950})
		client.AssertDatabaseHas("public.roles", map[string]any{"organization_id": 950})
		for _, table := range blocker.undo {
			exec(t, client, `delete from public.`+table+` where organization_id = 950`)
		}
	}
	answers(t, mona.Send(http.MethodGet, doomedPath+"/deletion", nil, nil), http.StatusOK, `"deletable":true`)
}

// Deleting an organization takes its agents' tokens, its bell notifications and its
// assistant conversations with their files, and no other organization's.
func Test_v1_admin_organizations_destroy_TakesOnlyWhatIsItsOwn(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "platform-deletion.setup"))
	exec(t, client, `do $$
		declare
			vik bigint := (select id from public.users where email = 'viewer@example.test');
			acme public.organizations := (select o from public.organizations o where slug = 'acme-manufacturing');
		begin
			insert into public.oauth_clients (id, name, redirect_uris, grant_types, revoked, created_at, updated_at) values
				('0d0e0000-0000-4000-8000-0000000009a1', 'Doomed agent', '[]', '[]', false, now(), now()),
				('0d0e0000-0000-4000-8000-0000000009a2', 'Acme agent', '[]', '[]', false, now(), now());
			insert into public.agent_connections (uuid, user_id, organization_id, oauth_client_id, access_level, expires_at, created_at, updated_at) values
				(gen_random_uuid(), vik, 950, '0d0e0000-0000-4000-8000-0000000009a1', 'read', now() + interval '9 days', now(), now()),
				(gen_random_uuid(), vik, acme.id, '0d0e0000-0000-4000-8000-0000000009a2', 'read', now() + interval '9 days', now(), now());
			insert into public.oauth_access_tokens (id, user_id, client_id, revoked, created_at, updated_at) values
				('doomed-access', vik, '0d0e0000-0000-4000-8000-0000000009a1', false, now(), now()),
				('acme-access', vik, '0d0e0000-0000-4000-8000-0000000009a2', false, now(), now());
			insert into public.oauth_refresh_tokens (id, access_token_id, revoked) values
				('doomed-refresh', 'doomed-access', false), ('acme-refresh', 'acme-access', false);
			insert into public.notifications (id, type, notifiable_type, notifiable_id, data, created_at, updated_at) values
				('0d0e0000-0000-4000-8000-0000000009b2', 'alert', 'App\Domain\Shared\Models\User', vik, json_build_object('organization_uuid', acme.uuid), now(), now());
			insert into public.agent_conversations (id, title, created_at, updated_at) values ('0d0e0000-0000-4000-8000-0000000009c1', 'Profile help', now(), now());
			insert into public.assistant_conversations (id, organization_id, user_id, sdk_conversation_id, created_at, updated_at) values
				('0d0e0000-0000-4000-8000-0000000009d1', 950, vik, '0d0e0000-0000-4000-8000-0000000009c1', now(), now()),
				('0d0e0000-0000-4000-8000-0000000009d2', acme.id, vik, null, now(), now());
			insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, expires_at, created_at, updated_at) values
				(gen_random_uuid(), 950, 'invitee@example.test', '[950]', encode(sha256('doomed-token'), 'hex'), now() + interval '7 days', now(), now());
		end
		$$`)
	files := filepath.Join(tests.LocalDisk(t), "assistant")
	for _, conversation := range []string{"0d0e0000-0000-4000-8000-0000000009d1", "0d0e0000-0000-4000-8000-0000000009d2"} {
		if err := os.MkdirAll(filepath.Join(files, conversation), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(files, conversation, "upload.txt"), []byte("manual"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mona := signedInPerson(t, client, "manager@example.test")
	answers(t, mona.Send(http.MethodGet, doomedPath+"/deletion", nil, nil), http.StatusOK, `"deletable":true`,
		`{"key":"invitations","label":"Open invitations","count":1}`, `{"key":"agent_connections","label":"AI agent connections","count":1}`,
		`{"key":"assistant_conversations","label":"Assistant conversations","count":1}`)
	answers(t, mona.Send(http.MethodDelete, doomedConfirmed, nil, nil), http.StatusNoContent)

	if left := value[string](t, client, `select json_build_array(
		(select count(*) from public.organizations where id = 950),
		(select string_agg(id || ':' || revoked, ' ' order by id) from public.oauth_access_tokens where id in ('doomed-access', 'acme-access')),
		(select string_agg(id || ':' || revoked, ' ' order by id) from public.oauth_refresh_tokens where id in ('doomed-refresh', 'acme-refresh')),
		(select count(*) from public.agent_connections where oauth_client_id = '0d0e0000-0000-4000-8000-0000000009a2' and revoked_at is null),
		(select string_agg(right(id::text, 3), ' ' order by id) from public.notifications where id::text like '0d0e0000%'),
		(select count(*) from public.agent_conversations where id = '0d0e0000-0000-4000-8000-0000000009c1'),
		(select string_agg(right(id::text, 3), ' ' order by id) from public.assistant_conversations where id::text like '0d0e0000%'))::text`); strings.Join(strings.Fields(left), " ") !=
		`[0, "acme-access:false doomed-access:true", "acme-refresh:false doomed-refresh:true", 1, "9b2", 0, "9d2"]` {
		t.Errorf("the deletion left %s", left)
	}
	if _, err := os.Stat(filepath.Join(files, "0d0e0000-0000-4000-8000-0000000009d1")); !os.IsNotExist(err) {
		t.Errorf("the conversation's files are still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(files, "0d0e0000-0000-4000-8000-0000000009d2", "upload.txt")); err != nil {
		t.Errorf("another organization's files went: %v", err)
	}
	answers(t, tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/v1/invitations/doomed-token", nil, nil), http.StatusNotFound)
}

// An assistant reply in progress blocks a deletion; one whose worker stopped gives its
// reservation back and does not.
func Test_v1_admin_organizations_destroy_WaitsForAnAssistantReply(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "platform-deletion.setup"))
	exec(t, client, `insert into public.assistant_conversations (id, organization_id, user_id, created_at, updated_at)
		select '0d0e0000-0000-4000-8000-0000000009d1', 950, id, now(), now() from public.users where email = 'viewer@example.test'`)
	exec(t, client, `insert into public.assistant_runs (id, conversation_id, request_id, status, prompt, reserved_usd, started_at, created_at, updated_at)
		values ('0d0e0000-0000-4000-8000-0000000009e1', '0d0e0000-0000-4000-8000-0000000009d1', gen_random_uuid(), 'running', 'Help', 0.25,
			now() at time zone 'utc', now() at time zone 'utc', now() at time zone 'utc')`)
	exec(t, client, `insert into public.assistant_budgets (day, spent_usd, reserved_usd) values ((now() at time zone 'utc')::date, 0, 0.25)
		on conflict (day) do update set spent_usd = 0, reserved_usd = 0.25`)
	mona := signedInPerson(t, client, "manager@example.test")

	answers(t, mona.Send(http.MethodDelete, doomedConfirmed, nil, nil), http.StatusConflict,
		`"blockers":[{"key":"assistant_runs","label":"Assistant replies in progress","count":1}]`)
	client.AssertDatabaseHas("public.assistant_runs", map[string]any{"status": "running", "reserved_usd": 0.25})

	exec(t, client, `update public.assistant_runs set created_at = (now() at time zone 'utc') - interval '5 minutes 1 second'
		where id = '0d0e0000-0000-4000-8000-0000000009e1'`)
	answers(t, mona.Send(http.MethodGet, doomedPath+"/deletion", nil, nil), http.StatusOK, `"deletable":true`)
	client.AssertDatabaseHas("public.assistant_runs", map[string]any{"status": "failed", "reserved_usd": 0, "error_code": "assistant.worker_stopped"})
	if budget := value[string](t, client, `select reserved_usd || ' ' || spent_usd from public.assistant_budgets where reserved_usd <> 0 or spent_usd = 0.25`); budget != "0.000000 0.250000" {
		t.Errorf("the day's allowance is %s", budget)
	}
	answers(t, mona.Send(http.MethodDelete, doomedConfirmed, nil, nil), http.StatusNoContent)
}

// Each invitation sends mail: one person sends 20 a minute, a resend included.
func Test_v1_organizations_invitations_store_IsLimited(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	asha := signedInPerson(t, client, "admin@example.test")
	path := "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`) + "/invitations"
	role := value[int64](t, client, `select r.id from public.roles r join public.organizations o on o.id = r.organization_id
		where o.slug = 'acme-manufacturing' and r.name = 'member'`)
	invite := func(email string) *webtest.Response {
		return asha.Send(http.MethodPost, path, map[string]any{"email": email, "role_ids": []int64{role}}, nil)
	}
	var invitation struct {
		Data struct {
			UUID string `json:"uuid"`
		} `json:"data"`
	}
	for i := range 19 {
		res := invite("limit-" + string(rune('a'+i)) + "@example.test")
		answers(t, res, http.StatusCreated)
		if err := json.Unmarshal([]byte(res.Body), &invitation); err != nil {
			t.Fatal(err)
		}
	}
	answers(t, asha.Send(http.MethodPost, path+"/"+invitation.Data.UUID+"/resend", nil, nil), http.StatusOK)
	answers(t, invite("limit-over@example.test"), http.StatusTooManyRequests)
	if sent := len(mails.Emails()) + len(mails.QueuedEmails()); sent != 20 {
		t.Errorf("%d mails went for 20 invitations", sent)
	}
}

// A deletion's revision goes in the query, as the contract says, or in a body, as the
// recorded requests sent it.
func Test_deletions_read_the_revision_from_the_query(t *testing.T) {
	const acme = "/api/v1/organizations/5e4df502-c1d7-437b-a9a5-0a82240b21dc"
	client := tests.NewWithEnv(t, map[string]string{"IOT_PARTNER_CONNECTIONS_ENABLED": "true", "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, recordedSQL(t, "workflow-scenarios.setup"))
	exec(t, client, recordedSQL(t, "apps.manage-setup"))
	browser := signedInPerson(t, client, "admin@example.test")

	scenario := acme + "/workflows/00000000-0000-4000-8000-0000000a6401/scenarios/00000000-0000-4000-8000-0000000a6411"
	answers(t, browser.Send(http.MethodDelete, scenario+"?revision=1", nil, nil), http.StatusConflict)
	answers(t, browser.Send(http.MethodDelete, scenario+"?revision=2", nil, nil), http.StatusOK)
	client.AssertDatabaseMissing("public.automation_scenarios", map[string]any{"id": 986411})

	partners := tests.NewBrowser(t, client.Client)
	answers(t, partners.SignIn("partners@example.test"), http.StatusOK)
	application := acme + "/applications/00000000-0000-4000-8000-0000000ab0f1/partner-client"
	revision := func() string {
		return value[string](t, client, `select revision::text from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ab0f1'`)
	}
	answers(t, partners.Send(http.MethodPost, application, map[string]any{"revision": json.Number(revision()), "redirect_uris": []string{"https://partner.example.com/back"}}, nil), http.StatusCreated)
	answers(t, partners.Send(http.MethodDelete, application+"?revision=99", nil, nil), http.StatusConflict)
	answers(t, partners.Send(http.MethodDelete, application+"?revision="+revision(), nil, nil), http.StatusOK)
}

// Someone whose access to administration was taken away is refused on their next
// request, not only once they sign in again.
func Test_v1_admin_organizations_index_RefusesAnAdministratorNoLonger(t *testing.T) {
	client := tests.New(t)
	browser := signedInPerson(t, client, "chief@example.test")
	answers(t, browser.Send(http.MethodGet, "/api/v1/admin/organizations", nil, nil), http.StatusOK)
	exec(t, client, `update public.users set is_super_admin = false where email = 'chief@example.test'`)
	exec(t, client, `delete from public.model_has_roles where model_id = (select id from public.users where email = 'chief@example.test')`)
	answers(t, browser.Send(http.MethodGet, "/api/v1/admin/organizations", nil, nil), http.StatusForbidden)
}
