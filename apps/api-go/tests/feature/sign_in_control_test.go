package feature_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// Withdrawing a sign-in (spec 052, US2): each way of it stops renewal and identity on
// the application's very next request, whatever tokens it still holds.

func signInAppsAt(t *testing.T, client *laraveltest.Client) string {
	t.Helper()

	return "/api/v1/organizations/" + acmeOf(t, client) + "/sign-in-applications"
}

type managedApp struct {
	signInApp
	Revision int64 `json:"revision"`
}

func appIn(t *testing.T, admin *tests.Browser, path string) managedApp {
	t.Helper()
	apps := dataOf[[]managedApp](t, admin.Send(http.MethodGet, path, nil, nil))
	if len(apps) != 1 {
		t.Fatalf("%d applications", len(apps))
	}

	return apps[0]
}

// works is whether the application can still renew the sign-in and learn who it is of.
// It gives the renewed tokens, or the old ones.
func works(t *testing.T, client *laraveltest.Client, app signInApp, held signInTokens) (renews, learns bool, now signInTokens) {
	t.Helper()
	learns = userInfo(t, client, http.MethodGet, held.AccessToken).Status == http.StatusOK
	status, renewed := tokensFor(t, client, app, map[string]string{"grant_type": "refresh_token", "refresh_token": held.RefreshToken})
	if status != http.StatusOK {
		if renewed.Error != "invalid_grant" && renewed.Error != "invalid_client" {
			t.Errorf("refused with %d %q", status, renewed.Error)
		}

		return false, learns, held
	}

	return true, learns, renewed
}

func stopped(t *testing.T, client *laraveltest.Client, app signInApp, held signInTokens, how string) {
	t.Helper()
	if renews, learns, _ := works(t, client, app, held); renews || learns {
		t.Errorf("%s: it still renews (%v) or learns who they are (%v)", how, renews, learns)
	}
}

func Test_v1_signInApplication_update(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	path := signInAppsAt(t, client)
	admin := browserOf(t, client, "admin@example.test")
	viewer := browserOf(t, client, "viewer@example.test")
	held := signInAs(t, client, viewer, app)
	at := path + "/" + app.UUID

	res := admin.Send(http.MethodPatch, at, map[string]any{"revision": 1, "name": "Shift book", "redirect_uris": []string{signInReturn, "https://shifts.example.com/second"}}, nil)
	changed := dataOf[managedApp](t, res)
	if res.Status != http.StatusOK || changed.Name != "Shift book" || len(changed.RedirectURIs) != 2 || changed.Revision != 2 || changed.ClientID != app.ClientID || !changed.Enabled {
		t.Fatalf("changed: %d %s", res.Status, res.Body)
	}
	if renews, learns, now := works(t, client, app, held); !renews || !learns {
		t.Error("a new name ended the sign-ins")
	} else {
		held = now
	}
	if to := authorizeWith(viewer, app, map[string]string{"redirect_uri": "https://shifts.example.com/second"}); to.Path != "/second" {
		t.Errorf("the added address is not used: %s", to)
	}
	if res := admin.Send(http.MethodPatch, at, map[string]any{"revision": 1, "name": "Late"}, nil); res.Status != http.StatusConflict {
		t.Errorf("an old revision: %d", res.Status)
	}
	for field, body := range map[string]map[string]any{
		"revision": {"name": "A"}, "name": {"revision": 2, "name": ""}, "redirect_uris": {"revision": 2, "redirect_uris": []string{}},
		"redirect_uris.0": {"revision": 2, "redirect_uris": []string{"http://shifts.example.com/"}}, "enabled": {"revision": 2, "enabled": "perhaps"},
	} {
		if res := admin.Send(http.MethodPatch, at, body, nil); res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, `"`+field+`"`) {
			t.Errorf("%s: %d %s", field, res.Status, res.Body)
		}
	}

	// A code already given stops with the rest.
	waiting := authorizeWith(viewer, app, nil).Query().Get("code")
	if res := admin.Send(http.MethodPatch, at, map[string]any{"revision": 2, "enabled": false}, nil); res.Status != http.StatusOK || dataOf[managedApp](t, res).Enabled {
		t.Fatalf("turned off: %d %s", res.Status, res.Body)
	}
	stopped(t, client, app, held, "turned off")
	if status, _ := tokensFor(t, client, app, map[string]string{"grant_type": "authorization_code", "code": waiting, "redirect_uri": signInReturn}); status == http.StatusOK {
		t.Error("a code from before it was turned off is redeemed")
	}
	if to := authorizeWith(viewer, app, nil); to.Query().Get("code") != "" {
		t.Errorf("people still sign in: %s", to)
	}
	if res := admin.Send(http.MethodPatch, at, map[string]any{"revision": 3, "enabled": true}, nil); res.Status != http.StatusOK || !dataOf[managedApp](t, res).Enabled {
		t.Fatalf("turned on: %d %s", res.Status, res.Body)
	}
	stopped(t, client, app, held, "on again, with tokens from before")
	if to := authorizeWith(viewer, app, nil); to.Query().Get("code") == "" {
		t.Errorf("on again, and what they approved is not kept: %s", to)
	}
	if got := value[string](t, client, `select string_agg(event, ' ' order by id) from public.activity_log where event like 'sign_in_application.%'`); got != "sign_in_application.created sign_in_application.updated sign_in_application.disabled sign_in_application.enabled" {
		t.Errorf("recorded %s", got)
	}
}

func Test_v1_signInApplication_secret(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	path := signInAppsAt(t, client)
	admin := browserOf(t, client, "admin@example.test")
	viewer := browserOf(t, client, "viewer@example.test")
	held := signInAs(t, client, viewer, app)

	res := admin.Send(http.MethodPost, path+"/"+app.UUID+"/secret", nil, nil)
	fresh := dataOf[signInApp](t, res)
	if res.Status != http.StatusOK || len(fresh.ClientSecret) != 40 || fresh.ClientSecret == app.ClientSecret || fresh.ClientID != app.ClientID {
		t.Fatalf("replaced: %d %s", res.Status, res.Body)
	}
	if renews, _, _ := works(t, client, app, held); renews {
		t.Error("the old secret still works")
	}
	if renews, learns, _ := works(t, client, fresh, held); !renews || !learns {
		t.Error("people are signed out by a new secret")
	}
	if to := authorizeWith(viewer, fresh, nil); to.Query().Get("code") == "" {
		t.Errorf("the approval is gone: %s", to)
	}
	if entry := value[string](t, client, `select properties::text from public.activity_log where event = 'sign_in_application.secret_replaced'`); strings.Contains(entry, fresh.ClientSecret) {
		t.Error("the secret is in the activity log")
	}
	page := registerApp(t, client, false, "https://app.example.com/")
	if res := admin.Send(http.MethodPost, path+"/"+page.UUID+"/secret", nil, nil); res.Status != http.StatusUnprocessableEntity {
		t.Errorf("a secret for an application that keeps none: %d", res.Status)
	}
}

func Test_v1_signInApplication_destroy(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	path := signInAppsAt(t, client)
	admin := browserOf(t, client, "admin@example.test")
	viewer := browserOf(t, client, "viewer@example.test")
	held := signInAs(t, client, viewer, app)
	if res := admin.Send(http.MethodDelete, path+"/"+app.UUID, nil, nil); res.Status != http.StatusNoContent {
		t.Fatalf("removed: %d %s", res.Status, res.Body)
	}
	stopped(t, client, app, held, "removed")
	if to := authorizeWith(viewer, app, nil); to.Query().Get("code") != "" || to.Host == "shifts.example.com" {
		t.Errorf("people still go to it: %s", to)
	}
	if value[int64](t, client, `select count(*) from public.oauth_clients where id = ? and revoked`, app.ClientID) != 1 {
		t.Error("its client is not revoked")
	}
	for _, table := range []string{"sign_in_applications", "sign_in_approvals", "sign_in_sessions"} {
		if left := value[int64](t, client, `select count(*) from public.`+table); left != 0 {
			t.Errorf("%d rows left in %s", left, table)
		}
	}
	if entry := value[string](t, client, `select properties::text from public.activity_log where event = 'sign_in_application.removed'`); !strings.Contains(entry, "Shift log") {
		t.Errorf("the activity log has %s", entry)
	}
	if res := admin.Send(http.MethodDelete, path+"/"+app.UUID, nil, nil); res.Status != http.StatusNotFound {
		t.Errorf("removed twice: %d", res.Status)
	}
}

func Test_v1_signInApplication_signIns(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	at := signInAppsAt(t, client) + "/" + app.UUID
	admin := browserOf(t, client, "admin@example.test")
	signInAs(t, client, browserOf(t, client, "viewer@example.test"), app)
	signInAs(t, client, admin, app)
	exec(t, client, `insert into public.sign_in_sessions (sid, user_id, sign_in_application_id, auth_time, created_at, ended_at, ended_reason)
		select gen_random_uuid(), user_id, sign_in_application_id, auth_time, created_at - interval '1 day', now(), 'signed_out' from public.sign_in_sessions, generate_series(1, 12)`)
	res := admin.Send(http.MethodGet, at+"/sign-ins", nil, nil)
	if res.Status != http.StatusOK || !strings.Contains(res.Body, `"last_page":2`) || !strings.Contains(res.Body, `"total":26`) || !strings.Contains(res.Body, "viewer@example.test") {
		t.Errorf("%d %s", res.Status, res.Body)
	}
	if rows := dataOf[[]struct {
		EndedReason *string `json:"ended_reason"`
	}](t, admin.Send(http.MethodGet, at+"/sign-ins?page=2", nil, nil)); len(rows) != 1 || rows[0].EndedReason == nil || *rows[0].EndedReason != "signed_out" {
		t.Errorf("page 2: %+v", rows)
	}
}

func Test_v1_signInApproval_index_destroy(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	viewer := browserOf(t, client, "viewer@example.test")
	admin := browserOf(t, client, "admin@example.test")
	held, others := signInAs(t, client, viewer, app), signInAs(t, client, admin, app)

	type approval struct {
		UUID        string `json:"uuid"`
		Application struct {
			Name         string `json:"name"`
			Organization string `json:"organization"`
			Enabled      bool   `json:"enabled"`
		} `json:"application"`
		Scopes []string `json:"scopes"`
	}
	mine := dataOf[[]approval](t, viewer.Send(http.MethodGet, "/api/v1/me/sign-in-approvals", nil, nil))
	if len(mine) != 1 || mine[0].Application.Name != "Shift log" || mine[0].Application.Organization != "Acme Manufacturing" || !mine[0].Application.Enabled || len(mine[0].Scopes) != 3 {
		t.Fatalf("mine: %+v", mine)
	}
	at := "/api/v1/me/sign-in-approvals/" + mine[0].UUID
	if res := admin.Send(http.MethodDelete, at, nil, nil); res.Status != http.StatusNotFound {
		t.Errorf("somebody else's: %d", res.Status)
	}
	if res := viewer.Send(http.MethodDelete, at, nil, nil); res.Status != http.StatusNoContent {
		t.Fatalf("disconnected: %d %s", res.Status, res.Body)
	}
	stopped(t, client, app, held, "disconnected")
	if renews, learns, _ := works(t, client, app, others); !renews || !learns {
		t.Error("somebody else was disconnected too")
	}
	if to := authorizeWith(viewer, app, nil); to.Host == "shifts.example.com" {
		t.Errorf("not asked again: %s", to)
	}
	if left := dataOf[[]approval](t, viewer.Send(http.MethodGet, "/api/v1/me/sign-in-approvals", nil, nil)); len(left) != 0 {
		t.Errorf("still there: %+v", left)
	}
	if res := viewer.Send(http.MethodDelete, at, nil, nil); res.Status != http.StatusNotFound {
		t.Errorf("twice: %d", res.Status)
	}
	if n := value[int64](t, client, `select count(*) from public.activity_log where event = 'sign_in.disconnected'`); n != 1 {
		t.Errorf("recorded %d times", n)
	}
}

func Test_sign_in_ends_with_membership(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	viewer := browserOf(t, client, "viewer@example.test")
	admin := browserOf(t, client, "admin@example.test")
	held, others := signInAs(t, client, viewer, app), signInAs(t, client, admin, app)
	member := value[int64](t, client, `select id from public.users where email = 'viewer@example.test'`)
	at := "/api/v1/organizations/" + acmeOf(t, client) + "/members/"
	if res := admin.Send(http.MethodDelete, at+strconv.FormatInt(member, 10), nil, nil); res.Status != http.StatusNoContent {
		t.Fatalf("removed: %d %s", res.Status, res.Body)
	}
	stopped(t, client, app, held, "left the organization")
	if renews, learns, _ := works(t, client, app, others); !renews || !learns {
		t.Error("another member was signed out too")
	}
	if ended := value[string](t, client, `select (select ended_reason from public.sign_in_sessions where user_id = ?) || ' ' || (select revoked_reason from public.sign_in_approvals where user_id = ?)`, member, member); ended != "member_removed member_removed" {
		t.Errorf("marked %s", ended)
	}
	// Joining again does not bring back what ended.
	exec(t, client, `insert into public.organization_user (organization_id, user_id, created_at, updated_at) select id, ?, now(), now() from public.organizations where slug = 'acme-manufacturing'`, member)
	stopped(t, client, app, held, "joined again, with tokens from before")
	if to := authorizeWith(viewer, app, nil); to.Host == "shifts.example.com" {
		t.Errorf("not asked again: %s", to)
	}
}

func Test_sign_in_applications_of_another_organization(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	acme := signInAppsAt(t, client)
	other := value[string](t, client, `select uuid::text from public.organizations where slug <> 'acme-manufacturing' and deleted_at is null order by id limit 1`)
	elsewhere := strings.Replace(acme, acmeOf(t, client), other, 1)
	exec(t, client, `insert into public.organization_user (organization_id, user_id, created_at, updated_at) select o.id, u.id, now(), now() from public.organizations o, public.users u
		where o.uuid = ? and u.email = 'admin@example.test' on conflict do nothing`, other)
	exec(t, client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select r.id, 'App\Domain\Shared\Models\User', u.id, r.organization_id from public.roles r join public.organizations o on o.id = r.organization_id, public.users u
		where r.name = 'organization-admin' and o.uuid = ? and u.email = 'admin@example.test' on conflict do nothing`, other)
	admin := browserOf(t, client, "admin@example.test")
	if res := admin.Send(http.MethodGet, elsewhere, nil, nil); res.Status != http.StatusOK || strings.Contains(res.Body, app.UUID) {
		t.Fatalf("the other organization's: %d %s", res.Status, res.Body)
	}
	viewer := browserOf(t, client, "viewer@example.test")
	for _, each := range []struct {
		method, path string
		body         any
	}{{http.MethodPatch, "", map[string]any{"revision": 1, "enabled": false}}, {http.MethodDelete, "", nil}, {http.MethodPost, "/secret", nil}, {http.MethodGet, "/sign-ins", nil}} {
		if res := admin.Send(each.method, elsewhere+"/"+app.UUID+each.path, each.body, nil); res.Status != http.StatusNotFound {
			t.Errorf("%s %s through another organization: %d", each.method, each.path, res.Status)
		}
		if res := admin.Send(each.method, acme+"/not-a-uuid"+each.path, each.body, nil); res.Status != http.StatusNotFound {
			t.Errorf("%s %s of nothing: %d", each.method, each.path, res.Status)
		}
		if res := viewer.Send(each.method, acme+"/"+app.UUID+each.path, each.body, nil); res.Status != http.StatusForbidden {
			t.Errorf("%s %s by a viewer: %d", each.method, each.path, res.Status)
		}
	}
	if now := appIn(t, admin, acme); now.Revision != 1 || !now.Enabled {
		t.Errorf("it was changed: %+v", now)
	}
}

func Test_sign_in_records_are_pruned(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	signInAs(t, client, browserOf(t, client, "viewer@example.test"), app)
	exec(t, client, `update public.sign_in_sessions set created_at = now() - interval '200 days'`)
	for days, reason := range map[int]string{89: "signed_out", 91: "disconnected"} {
		exec(t, client, `insert into public.sign_in_sessions (sid, user_id, sign_in_application_id, auth_time, created_at, ended_at, ended_reason)
			select gen_random_uuid(), user_id, sign_in_application_id, auth_time, now() - interval '199 days', now() - make_interval(days => ?), ? from public.sign_in_sessions where ended_at is null`, days, reason)
	}
	client.Command("agents:prune").AssertExitCode(0)
	if left := value[string](t, client, `select string_agg(coalesce(ended_reason, 'renewed'), ' ' order by ended_reason) from public.sign_in_sessions`); left != "signed_out renewed" {
		t.Errorf("left: %s", left)
	}
	exec(t, client, `update public.oauth_refresh_tokens set revoked = true`)
	client.Command("agents:prune").AssertExitCode(0)
	if left := value[int64](t, client, `select count(*) from public.sign_in_sessions`); left != 1 {
		t.Errorf("%d left", left)
	}
}
