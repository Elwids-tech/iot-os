package feature_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// The platform's own sign-in applications, and partner applications that also ask who the
// person is (spec 052, US3).

const platformApps = "/api/v1/admin/sign-in-applications"

type platformApp struct {
	managedApp
	Stopped      bool `json:"stopped_by_platform"`
	Trusted      bool `json:"trusted"`
	Organization *struct {
		UUID string `json:"uuid"`
		Name string `json:"name"`
	} `json:"organization"`
}

// staffOf makes someone a platform administrator who manages organizations and no more.
func staffOf(t *testing.T, client *laraveltest.Client, email string) *tests.Browser {
	t.Helper()
	exec(t, client, `insert into public.platform_roles (id, key, display_name, is_system) values (99052, 'organizations-only', 'Organizations', false)`)
	exec(t, client, `insert into public.platform_role_permission (platform_role_id, permission_id)
		select 99052, id from public.permissions where name = 'PlatformAdministration.manage-organizations' limit 1`)
	exec(t, client, `insert into public.platform_role_user (platform_role_id, user_id) select 99052, id from public.users where email = ?`, email)

	return browserOf(t, client, email)
}

// superIn is a super administrator.
func superIn(t *testing.T, client *laraveltest.Client) *tests.Browser {
	t.Helper()
	exec(t, client, `update public.users set is_super_admin = true where email = 'manager@example.test'`)

	return managerIn(t, client)
}

func platformAppOf(t *testing.T, staff *tests.Browser, trusted bool) platformApp {
	t.Helper()
	res := staff.Send(http.MethodPost, platformApps, map[string]any{"name": "Status page", "confidential": true, "redirect_uris": []string{signInReturn}, "trusted": trusted}, nil)
	if res.Status != http.StatusCreated {
		t.Fatalf("not registered: %d %s", res.Status, res.Body)
	}

	return dataOf[platformApp](t, res)
}

func Test_v1_platformSignInApplication_admits_every_account(t *testing.T) {
	client := signInBuild(t)
	mona := superIn(t, client)
	if res := mona.Send(http.MethodGet, "/api/v1/me", nil, nil); !strings.Contains(res.Body, `"sign_in_apps":true`) {
		t.Errorf("the admin app is not told of it: %s", res.Body)
	}
	app := platformAppOf(t, mona, false)
	if app.Organization != nil || app.Trusted || app.ClientSecret == "" || app.Revision != 1 {
		t.Fatalf("registered %+v", app)
	}

	// Someone of an organization, and someone of none.
	exec(t, client, `delete from public.organization_user where user_id = (select id from public.users where email = 'viewer@example.test')`)
	for _, email := range []string{"admin@example.test", "viewer@example.test"} {
		person := browserOf(t, client, email)
		if to := authorizeWith(person, app.signInApp, nil); to.Path != "/authorize" {
			t.Fatalf("%s is not asked: %s", email, to)
		}
		waiting := waitingFor(t, person)
		if waiting.Refusal != nil || waiting.Application.Organization != nil || waiting.Application.Name != "Status page" {
			t.Errorf("%s is shown %+v", email, waiting)
		}
		tokens := redeemCode(t, client, app.signInApp, answerSignIn(t, person, "approve"))
		claims := identityIn(t, client, tokens.IDToken)
		if claims["email"] != email || claims["aud"] != app.ClientID {
			t.Errorf("%s: %v", email, claims)
		}
		allowed := " iss aud exp iat auth_time nonce sid sub name email email_verified "
		for claim := range claims {
			if !strings.Contains(allowed, " "+claim+" ") {
				t.Errorf("%s also learns %s: %v", email, claim, claims[claim])
			}
		}
		learned := userInfo(t, client, http.MethodGet, tokens.AccessToken)
		if learned.Status != http.StatusOK || strings.Contains(learned.Body, "organization") || strings.Contains(strings.ToLower(learned.Body), "acme") {
			t.Errorf("%s: %d %s", email, learned.Status, learned.Body)
		}
	}
	if left := value[int](t, client, `select count(*) from public.activity_log where event = 'sign_in.signed_in' and organization_id is not null`); left != 0 {
		t.Errorf("%d sign-ins to the platform's application are in an organization's log", left)
	}
}

func Test_v1_platformSignInApplication_trusted_asks_nobody(t *testing.T) {
	client := signInBuild(t)
	app := platformAppOf(t, superIn(t, client), true)
	viewer := browserOf(t, client, "viewer@example.test")
	to := authorizeWith(viewer, app.signInApp, nil)
	if to.Host != "shifts.example.com" || to.Query().Get("code") == "" {
		t.Fatalf("a page appeared: %s", to)
	}
	held := redeemCode(t, client, app.signInApp, to)
	if renews, learns, _ := works(t, client, app.signInApp, held); !renews || !learns {
		t.Errorf("renews %v, learns %v", renews, learns)
	}
	if to := authorizeWith(viewer, app.signInApp, map[string]string{"prompt": "none"}); to.Query().Get("code") == "" {
		t.Errorf("silently: %s", to)
	}
	if to := authorizeWith(tests.NewBrowser(t, client.Client), app.signInApp, nil); to.Query().Get("return") == "" {
		t.Errorf("someone who is not signed in: %s", to)
	}
	// They still see it on their security page, and can end what it holds.
	mine := dataOf[[]struct {
		UUID string `json:"uuid"`
	}](t, viewer.Send(http.MethodGet, "/api/v1/me/sign-in-approvals", nil, nil))
	if len(mine) != 1 {
		t.Fatalf("%d approvals", len(mine))
	}
	held = redeemCode(t, client, app.signInApp, authorizeWith(viewer, app.signInApp, nil))
	if res := viewer.Send(http.MethodDelete, "/api/v1/me/sign-in-approvals/"+mine[0].UUID, nil, nil); res.Status != http.StatusNoContent {
		t.Fatalf("disconnect: %d %s", res.Status, res.Body)
	}
	stopped(t, client, app.signInApp, held, "disconnected")
}

func Test_v1_platformSignInApplication_index_store_update_destroy_secret(t *testing.T) {
	client := signInBuild(t)
	theirs := registerApp(t, client, true, signInReturn)
	mona := superIn(t, client)
	trusted := platformAppOf(t, mona, true)
	member := browserOf(t, client, "viewer@example.test")
	body := map[string]any{"name": "Wiki", "confidential": false, "redirect_uris": []string{signInReturn}}
	one := platformApps + "/" + trusted.UUID

	refusedAll := func(who string, browser *tests.Browser, want int, requests ...[3]any) {
		t.Helper()
		for _, request := range requests {
			if res := browser.Send(request[0].(string), request[1].(string), request[2], nil); res.Status != want {
				t.Errorf("%s: %s %s: %d %s", who, request[0], request[1], res.Status, res.Body)
			}
		}
	}
	every := [][3]any{{http.MethodGet, platformApps, nil}, {http.MethodPost, platformApps, body}, {http.MethodPatch, one, map[string]any{"revision": 1, "name": "Mine"}},
		{http.MethodPost, one + "/secret", nil}, {http.MethodDelete, one, nil}}
	refusedAll("a member", member, http.StatusForbidden, every...)
	refusedAll("the organization's administrator", browserOf(t, client, "admin@example.test"), http.StatusForbidden, every...)
	refusedAll("nobody", tests.NewBrowser(t, client.Client), http.StatusUnauthorized, every[0])

	// Someone who manages organizations manages the platform's applications, but not one
	// that nobody is asked about.
	staff := staffOf(t, client, "admin@example.test")
	res := staff.Send(http.MethodPost, platformApps, body, nil)
	wiki := dataOf[platformApp](t, res)
	if res.Status != http.StatusCreated || wiki.ClientSecret != "" || wiki.Trusted || wiki.Organization != nil {
		t.Fatalf("staff registered: %d %s", res.Status, res.Body)
	}
	refusedAll("staff, a trusted one", staff, http.StatusForbidden,
		[3]any{http.MethodPost, platformApps, map[string]any{"name": "Wiki", "confidential": true, "redirect_uris": []string{signInReturn}, "trusted": true}},
		[3]any{http.MethodPatch, one, map[string]any{"revision": 1, "redirect_uris": []string{"https://evil.example.com/"}}},
		[3]any{http.MethodPatch, one, map[string]any{"revision": 1, "enabled": false}},
		[3]any{http.MethodPost, one + "/secret", nil}, [3]any{http.MethodDelete, one, nil})
	if res := staff.Send(http.MethodPost, platformApps, map[string]any{"name": "", "confidential": true, "redirect_uris": []string{"http://a.example.com/"}, "trusted": "perhaps"}, nil); res.Status != http.StatusUnprocessableEntity ||
		!strings.Contains(res.Body, `"name"`) || !strings.Contains(res.Body, `"redirect_uris.0"`) || !strings.Contains(res.Body, `"trusted"`) {
		t.Errorf("invalid: %d %s", res.Status, res.Body)
	}

	// The platform's own come first; the search is on the application's and organization's names.
	listed := func(query string) string {
		t.Helper()
		names := []string{}
		for _, each := range dataOf[[]platformApp](t, staff.Send(http.MethodGet, platformApps+query, nil, nil)) {
			owner := "platform"
			if each.Organization != nil {
				owner = each.Organization.UUID
			}
			if each.ClientSecret != "" {
				t.Errorf("%s shows its secret", each.Name)
			}
			names = append(names, each.Name+"@"+owner)
		}

		return strings.Join(names, " ")
	}
	acme := acmeOf(t, client)
	if got := listed(""); got != "Status page@platform Wiki@platform Shift log@"+acme {
		t.Errorf("listed %s", got)
	}
	if got := listed("?search=ACME"); got != "Shift log@"+acme {
		t.Errorf("searched the organization: %s", got)
	}
	if got := listed("?per_page=1&page=2"); got != "Wiki@platform" {
		t.Errorf("the second page: %s", got)
	}

	// An organization's application may only be turned off, and stays off.
	at := platformApps + "/" + theirs.UUID
	refusedAll("staff, an organization's", staff, http.StatusForbidden, [3]any{http.MethodPatch, at, map[string]any{"revision": 1, "name": "Ours"}},
		[3]any{http.MethodPatch, at, map[string]any{"revision": 1, "redirect_uris": []string{signInReturn}, "enabled": false}},
		[3]any{http.MethodPost, at + "/secret", nil}, [3]any{http.MethodDelete, at, nil})
	held := signInAs(t, client, member, theirs)
	res = staff.Send(http.MethodPatch, at, map[string]any{"revision": 1, "enabled": false}, nil)
	if off := dataOf[platformApp](t, res); res.Status != http.StatusOK || off.Enabled || !off.Stopped || off.Organization == nil || off.Organization.UUID != acme {
		t.Fatalf("turned off: %d %s", res.Status, res.Body)
	}
	stopped(t, client, theirs, held, "turned off by the platform")
	own := signInAppsAt(t, client) + "/" + theirs.UUID
	if res := staff.Send(http.MethodPatch, own, map[string]any{"revision": 2, "enabled": true}, nil); res.Status != http.StatusForbidden || !strings.Contains(res.Body, "The platform turned this sign-in app off") {
		t.Errorf("its organization turned it on: %d %s", res.Status, res.Body)
	}
	if to := authorizeWith(member, theirs, nil); to.Query().Get("code") != "" {
		t.Errorf("people still sign in: %s", to)
	}
	if res := staff.Send(http.MethodPatch, own, map[string]any{"revision": 2, "name": "Shift book"}, nil); res.Status != http.StatusOK {
		t.Errorf("its organization renames it: %d %s", res.Status, res.Body)
	}
	if res := staff.Send(http.MethodPatch, at, map[string]any{"revision": 3, "enabled": true}, nil); res.Status != http.StatusOK || !dataOf[platformApp](t, res).Enabled || dataOf[platformApp](t, res).Stopped {
		t.Errorf("turned on: %d %s", res.Status, res.Body)
	}
	if to := authorizeWith(member, theirs, nil); to.Query().Get("code") == "" {
		t.Errorf("on again: %s", to)
	}
	// What its organization turned off, only it turns on; the platform can also hold it off.
	staff.Send(http.MethodPatch, own, map[string]any{"revision": 4, "enabled": false}, nil)
	refusedAll("staff, turned off by its organization", staff, http.StatusForbidden, [3]any{http.MethodPatch, at, map[string]any{"revision": 5, "enabled": true}})
	if res := staff.Send(http.MethodPatch, at, map[string]any{"revision": 5, "enabled": false}, nil); !dataOf[platformApp](t, res).Stopped {
		t.Errorf("held off: %d %s", res.Status, res.Body)
	}
	if left := value[int](t, client, `select count(*) from public.activity_log where event like 'sign_in_application.%' and organization_id = (select id from public.organizations where slug = 'acme-manufacturing')`); left != 6 {
		t.Errorf("the organization's log has %d entries", left)
	}

	// The platform's own, changed and removed.
	if res := staff.Send(http.MethodPatch, platformApps+"/"+wiki.UUID, map[string]any{"revision": 1, "name": "Handbook", "enabled": false}, nil); res.Status != http.StatusOK || dataOf[platformApp](t, res).Stopped {
		t.Errorf("changed: %d %s", res.Status, res.Body)
	}
	if res := staff.Send(http.MethodPost, platformApps+"/"+wiki.UUID+"/secret", nil, nil); res.Status != http.StatusUnprocessableEntity {
		t.Errorf("a secret for one without: %d", res.Status)
	}
	if res := staff.Send(http.MethodDelete, platformApps+"/"+wiki.UUID, nil, nil); res.Status != http.StatusNoContent {
		t.Errorf("removed: %d %s", res.Status, res.Body)
	}
	res = mona.Send(http.MethodPost, one+"/secret", nil, nil)
	if again := dataOf[platformApp](t, res); res.Status != http.StatusOK || again.ClientSecret == "" || again.ClientSecret == trusted.ClientSecret || !again.Trusted {
		t.Errorf("a super administrator's new secret: %d %s", res.Status, res.Body)
	}
	refusedAll("one that is not there", mona, http.StatusNotFound, [3]any{http.MethodDelete, platformApps + "/" + wiki.UUID, nil}, [3]any{http.MethodDelete, platformApps + "/nothing", nil})
	// An organization's administrator has no way to the platform's.
	refusedAll("through the organization", browserOf(t, client, "admin@example.test"), http.StatusNotFound,
		[3]any{http.MethodPatch, signInAppsAt(t, client) + "/" + trusted.UUID, map[string]any{"revision": 2, "enabled": false}},
		[3]any{http.MethodGet, signInAppsAt(t, client) + "/" + trusted.UUID + "/sign-ins", nil},
		[3]any{http.MethodDelete, signInAppsAt(t, client) + "/" + trusted.UUID, nil})
}

func Test_v1_platformSignInApplication_not_offered(t *testing.T) {
	client := signInBuild(t, "IOT_SIGN_IN_APPLICATIONS_ENABLED", "false")
	mona := superIn(t, client)
	if res := mona.Send(http.MethodGet, platformApps, nil, nil); res.Status != http.StatusNotFound {
		t.Errorf("switched off: %d", res.Status)
	}
	if res := mona.Send(http.MethodGet, "/api/v1/me", nil, nil); res.Status != http.StatusOK || strings.Contains(res.Body, "sign_in_apps") {
		t.Errorf("the admin app is told of it: %s", res.Body)
	}
}

const partnerClient = "00000000-0000-4000-8000-0000000052c1"

// partnerIn makes an application of Acme's that acts for people.
func partnerIn(t *testing.T, client *laraveltest.Client) signInApp {
	t.Helper()
	exec(t, client, `insert into public.oauth_clients (id, name, redirect_uris, grant_types, revoked, created_at, updated_at)
		values (?, 'Rounds', '["`+signInReturn+`"]', '["authorization_code","refresh_token"]', false, now(), now())`, partnerClient)
	exec(t, client, `insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, oauth_client_id, created_at, updated_at)
		values (gen_random_uuid(), (select id from public.organizations where slug = 'acme-manufacturing'), 'Rounds', '["devices:read"]', '[]', ?, now(), now())`, partnerClient)
	exec(t, client, `update public.organizations set partner_connections_enabled = true where slug = 'acme-manufacturing'`)

	return signInApp{ClientID: partnerClient, RedirectURIs: []string{signInReturn}}
}

type partnerRequest struct {
	AuthToken string   `json:"auth_token"`
	Learns    []string `json:"identity_scopes"`
}

func connectPartner(t *testing.T, client *laraveltest.Client, person *tests.Browser) (partnerRequest, *url.URL) {
	t.Helper()
	res := person.Send(http.MethodGet, "/api/v1/agent-authorizations/current", nil, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("nothing waiting: %d %s", res.Status, res.Body)
	}
	waiting := dataOf[partnerRequest](t, res)
	res = person.Send(http.MethodPost, "/api/v1/agent-authorizations/approve", map[string]string{"auth_token": waiting.AuthToken,
		"organization_uuid": acmeOf(t, client), "access_level": "operate"}, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("not connected: %d %s", res.Status, res.Body)
	}
	to, err := url.Parse(dataOf[struct {
		RedirectTo string `json:"redirect_to"`
	}](t, res).RedirectTo)
	if err != nil {
		t.Fatal(err)
	}

	return waiting, to
}

func Test_sign_in_partner_application_learns_who_the_person_is(t *testing.T) {
	client := signInBuild(t, "IOT_PARTNER_CONNECTIONS_ENABLED", "true")
	app := partnerIn(t, client)
	asha := browserOf(t, client, "admin@example.test")
	if to := authorizeWith(asha, app, map[string]string{"scope": "openid profile email offline_access openid"}); to.Path != "/connect" {
		t.Fatalf("not sent to connect: %s", to)
	}
	waiting, to := connectPartner(t, client, asha)
	if strings.Join(waiting.Learns, " ") != "openid profile email" {
		t.Errorf("the page is told it learns %v", waiting.Learns)
	}
	held := redeemCode(t, client, app, to)
	claims := identityIn(t, client, held.IDToken)
	if claims["email"] != "admin@example.test" || claims["nonce"] != "no" || claims["aud"] != partnerClient || claims["auth_time"] == nil || claims["sid"] != nil {
		t.Errorf("its identity token says %v", claims)
	}
	renews, learns, held := works(t, client, app, held)
	if !renews || !learns || identityIn(t, client, held.IDToken)["email"] != "admin@example.test" {
		t.Errorf("renews %v, learns %v, %+v", renews, learns, held)
	}
	// It acts for them as before: the token gets as far as the device it names.
	acts := func() int {
		return tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/integration/v1/organizations/"+acmeOf(t, client)+"/devices/00000000-0000-4000-8000-00000000dead", nil,
			map[string]string{"Authorization": "Bearer " + held.AccessToken}).Status
	}
	if got := acts(); got != http.StatusNotFound {
		t.Errorf("acting for the person: %d", got)
	}
	if got := userInfo(t, client, http.MethodGet, held.IDToken); got.Status != http.StatusUnauthorized {
		t.Errorf("the identity token as an access token: %d", got.Status)
	}

	// While its organization has it switched off it learns nothing; its tokens stay good.
	for how, change := range map[string][2]string{
		"switched off": {`update public.organizations set partner_connections_enabled = false where slug = 'acme-manufacturing'`,
			`update public.organizations set partner_connections_enabled = true where slug = 'acme-manufacturing'`},
		"the connection is idle": {`update public.agent_connections set expires_at = now() - interval '1 day' where oauth_client_id = '` + partnerClient + `'`,
			`update public.agent_connections set expires_at = now() + interval '1 day' where oauth_client_id = '` + partnerClient + `'`},
		"the application is revoked": {`update public.integration_applications set revoked_at = now() where name = 'Rounds'`,
			`update public.integration_applications set revoked_at = null where name = 'Rounds'`},
	} {
		exec(t, client, change[0])
		renews, learns, now := works(t, client, app, held)
		if held = now; learns || !renews || held.IDToken != "" {
			t.Errorf("%s: learns %v, renews %v, told %q", how, learns, renews, held.IDToken)
		}
		exec(t, client, change[1])
	}
	if _, learns, now := works(t, client, app, held); !learns || now.IDToken == "" {
		t.Error("it learns nothing once all is as before")
	} else {
		held = now
	}
	exec(t, client, `delete from public.organization_user where user_id = (select id from public.users where email = 'admin@example.test')
		and organization_id = (select id from public.organizations where slug = 'acme-manufacturing')`)
	if _, learns, _ := works(t, client, app, held); learns {
		t.Error("it learns of someone who left")
	}
}

func Test_sign_in_partner_application_that_asks_for_nothing_learns_nothing(t *testing.T) {
	client := signInBuild(t, "IOT_PARTNER_CONNECTIONS_ENABLED", "true")
	app := partnerIn(t, client)
	asha := browserOf(t, client, "admin@example.test")
	authorizeWith(asha, app, map[string]string{"scope": "mcp:use"})
	waiting, to := connectPartner(t, client, asha)
	held := redeemCode(t, client, app, to)
	if waiting.Learns != nil || held.IDToken != "" || held.Scope != "" {
		t.Errorf("told %v, given %+v", waiting.Learns, held)
	}
	if got := userInfo(t, client, http.MethodGet, held.AccessToken); got.Status != http.StatusUnauthorized {
		t.Errorf("it learns who they are: %d %s", got.Status, got.Body)
	}
}

func Test_sign_in_identity_is_not_for_agents(t *testing.T) {
	client := signInBuild(t, "IOT_PARTNER_CONNECTIONS_ENABLED", "true", "IOT_AGENTS_ENABLED", "true")
	partnerIn(t, client)
	exec(t, client, `delete from public.integration_applications where name = 'Rounds'`)
	asha := browserOf(t, client, "admin@example.test")
	if to := authorizeWith(asha, signInApp{ClientID: partnerClient, RedirectURIs: []string{signInReturn}}, nil); to.Query().Get("error") != "invalid_scope" {
		t.Errorf("an agent asked who the person is: %s", to)
	}
}

func Test_sign_in_partner_identity_needs_the_switch(t *testing.T) {
	client := signInBuild(t, "IOT_PARTNER_CONNECTIONS_ENABLED", "true", "IOT_SIGN_IN_APPLICATIONS_ENABLED", "false")
	app := partnerIn(t, client)
	asha := browserOf(t, client, "admin@example.test")
	if to := authorizeWith(asha, app, nil); to.Query().Get("error") != "invalid_scope" {
		t.Errorf("with sign-in off: %s", to)
	}
}
