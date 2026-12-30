package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/tests"
)

// The admin app's Platform features page (spec 049, US1): a super administrator turns AI
// agents, partner connections and sign-in apps on or off.

const platformSettings = "/api/v1/admin/platform-settings"

type platformSetting struct {
	Key         string  `json:"key"`
	Value       bool    `json:"value"`
	Source      string  `json:"source"`
	ServerValue bool    `json:"server_value"`
	SavedValue  *bool   `json:"saved_value"`
	Revision    int     `json:"revision"`
	UpdatedAt   *string `json:"updated_at"`
	UpdatedBy   *struct {
		Name string `json:"name"`
	} `json:"updated_by"`
	Available bool           `json:"available"`
	Reason    *string        `json:"unavailable_reason"`
	Working   bool           `json:"working"`
	Effects   map[string]int `json:"effects"`
}

// signingOnly is a server with signing keys and everything switched off, changed by more.
func signingOnly(t *testing.T, more map[string]string) map[string]string {
	t.Helper()
	keys := oauthKeys(t)
	env := map[string]string{"APP_URL": "https://api.example.com/", "IOT_AGENTS_REDIRECT_DOMAINS": "*", "PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public}
	for name, value := range more {
		env[name] = value
	}

	return env
}

// settingsOf is the page's switches; its preferences are not true or false.
func settingsOf(t *testing.T, super *tests.Browser) map[string]platformSetting {
	t.Helper()
	res := super.Send(http.MethodGet, platformSettings, nil, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("not listed: %d %s", res.Status, res.Body)
	}
	found := map[string]platformSetting{}
	for _, raw := range dataOf[[]json.RawMessage](t, res) {
		var each platformSetting
		if json.Unmarshal(raw, &each) == nil {
			found[each.Key] = each
		}
	}

	return found
}

// turn saves a value over the revision that stands, and gives the setting it left.
func turn(t *testing.T, super *tests.Browser, key string, on bool) platformSetting {
	t.Helper()
	res := super.Send(http.MethodPut, platformSettings+"/"+key, map[string]any{"value": on, "revision": settingsOf(t, super)[key].Revision}, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("%s is not turned to %v: %d %s", key, on, res.Status, res.Body)
	}

	return dataOf[platformSetting](t, res)
}

func settingEntries(t *testing.T, client *laraveltest.Client) []string {
	t.Helper()
	entries, err := db.Select[string](client.Context(), `select concat_ws(' ', changed.key, attribute_changes->'old'->>changed.key, changed.value, properties->>'source')
		from public.activity_log, jsonb_each_text(attribute_changes::jsonb->'attributes') as changed where event = 'platform_settings.updated' order by id`)
	if err != nil {
		t.Fatal(err)
	}

	return entries
}

func Test_v1_admin_platformSetting_saves_and_follows_the_server_again(t *testing.T) {
	client := tests.NewWithEnv(t, signingOnly(t, map[string]string{"IOT_AGENTS_ENABLED": "true"}))
	mona := superIn(t, client)
	before := settingsOf(t, mona)
	if len(before) != 7 {
		t.Fatalf("listed %v", before)
	}
	for key, on := range map[string]bool{"agents": true, "partner_connections": false, "sign_in_apps": false} {
		got := before[key]
		if got.Value != on || got.ServerValue != on || got.Source != "server" || got.SavedValue != nil || got.Revision != 0 || got.UpdatedAt != nil || got.UpdatedBy != nil ||
			!got.Available || got.Reason != nil || !got.Working {
			t.Errorf("%s before anything is saved: %+v", key, got)
		}
	}

	off := turn(t, mona, "agents", false)
	if off.Value || off.Source != "saved" || off.SavedValue == nil || *off.SavedValue || !off.ServerValue || off.Revision != 1 || off.UpdatedAt == nil ||
		off.UpdatedBy == nil || off.UpdatedBy.Name == "" {
		t.Errorf("turned off: %+v", off)
	}
	if got := settingsOf(t, mona); !reflect.DeepEqual(got["agents"], off) || got["sign_in_apps"].Revision != 0 {
		t.Errorf("listed afterwards: %+v", got)
	}

	// The same again changes nothing and records nothing.
	if same := turn(t, mona, "agents", false); !reflect.DeepEqual(same, off) {
		t.Errorf("saved again: %+v", same)
	}

	res := mona.Send(http.MethodDelete, platformSettings+"/agents?revision=1", nil, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("not returned: %d %s", res.Status, res.Body)
	}
	if back := dataOf[platformSetting](t, res); !back.Value || back.Source != "server" || back.SavedValue != nil || back.Revision != 2 || back.UpdatedBy == nil {
		t.Errorf("following the server: %+v", back)
	}
	for _, revision := range []string{"2", "2"} {
		if res := mona.Send(http.MethodDelete, platformSettings+"/agents?revision="+revision, nil, nil); res.Status != http.StatusOK || dataOf[platformSetting](t, res).Revision != 2 {
			t.Errorf("returned again: %d %s", res.Status, res.Body)
		}
	}
	// Saving what the server says is a change too: the server's no longer matters.
	if on := turn(t, mona, "agents", true); on.Source != "saved" || on.Revision != 3 {
		t.Errorf("pinned: %+v", on)
	}
	if got, want := settingEntries(t, client), []string{"agents true false saved", "agents false true server", "agents true true saved"}; !reflect.DeepEqual(got, want) {
		t.Errorf("recorded %q, want %q", got, want)
	}
	if res := mona.Send(http.MethodGet, "/api/v1/admin/activity", nil, nil); res.Status != http.StatusOK || !strings.Contains(res.Body, "changed a platform feature") ||
		!strings.Contains(res.Body, `"field":"agents","from":"Yes","to":"No"`) {
		t.Errorf("the activity page: %d %s", res.Status, res.Body)
	}
}

func Test_v1_admin_platformSetting_refuses(t *testing.T) {
	client := tests.NewWithEnv(t, signingOnly(t, map[string]string{"IOT_AGENTS_ENABLED": "true"}))
	mona := superIn(t, client)
	turn(t, mona, "agents", true)
	put := func(browser *tests.Browser, key string, body any) int {
		return browser.Send(http.MethodPut, platformSettings+"/"+key, body, nil).Status
	}
	good := map[string]any{"value": false, "revision": 1}

	guest, asha, vik := tests.NewBrowser(t, client.Client), staffOf(t, client, "admin@example.test"), browserOf(t, client, "viewer@example.test")
	guest.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	for who, one := range map[string]struct {
		browser *tests.Browser
		status  int
	}{"signed out": {guest, 401}, "a platform administrator": {asha, 403}, "a member": {vik, 403}} {
		for how, status := range map[string]int{
			"list": one.browser.Send(http.MethodGet, platformSettings, nil, nil).Status, "save": put(one.browser, "agents", good),
			"reset": one.browser.Send(http.MethodDelete, platformSettings+"/agents?revision=1", nil, nil).Status, "unknown": put(one.browser, "nothing", good),
		} {
			if status != one.status {
				t.Errorf("%s, %s: %d", who, how, status)
			}
		}
	}
	if res := asha.Send(http.MethodGet, "/api/v1/me", nil, nil); strings.Contains(res.Body, "manage_platform_settings") {
		t.Error("a platform administrator is offered the page")
	}
	if res := mona.Send(http.MethodGet, "/api/v1/me", nil, nil); !strings.Contains(res.Body, `"manage_platform_settings":true`) {
		t.Errorf("a super administrator is not offered the page: %s", res.Body)
	}

	for how, one := range map[string]struct {
		key    string
		body   any
		status int
	}{
		"unknown":                     {"nothing", good, 404},
		"a switch's value for a name": {"platform_name", good, 422},
		"stale":                       {"agents", map[string]any{"value": false, "revision": 0}, 409},
		"from the future":             {"agents", map[string]any{"value": false, "revision": 2}, 409},
		"stale, never saved":          {"sign_in_apps", map[string]any{"value": true, "revision": 1}, 409},
		"stale with the same value":   {"agents", map[string]any{"value": true, "revision": 0}, 409},
		"a word":                      {"agents", map[string]any{"value": "false", "revision": 1}, 422},
		"a number":                    {"agents", map[string]any{"value": 0, "revision": 1}, 422},
		"null":                        {"agents", map[string]any{"value": nil, "revision": 1}, 422},
		"no value":                    {"agents", map[string]any{"revision": 1}, 422},
		"no revision":                 {"agents", map[string]any{"value": false}, 422},
		"a revision that is no count": {"agents", map[string]any{"value": false, "revision": -1}, 422},
	} {
		if status := put(mona, one.key, one.body); status != one.status {
			t.Errorf("%s: %d, want %d", how, status, one.status)
		}
	}
	for query, status := range map[string]int{"": 422, "?revision=x": 422, "?revision=-1": 422, "?revision=0": 409} {
		if res := mona.Send(http.MethodDelete, platformSettings+"/agents"+query, nil, nil); res.Status != status {
			t.Errorf("reset with %q: %d", query, res.Status)
		}
	}
	mona.SendToken = false
	if status := put(mona, "agents", good); status != 419 {
		t.Errorf("without the anti-forgery token: %d", status)
	}
	mona.SendToken = true
	if got := settingsOf(t, mona)["agents"]; !got.Value || got.Revision != 1 {
		t.Errorf("a refusal changed it: %+v", got)
	}
}

// Without signing keys nothing can be turned on; whatever is on can be turned off.
func Test_v1_admin_platformSetting_needs_signing_keys(t *testing.T) {
	keys := oauthKeys(t)
	for name, pair := range map[string][2]string{"none": {"", ""}, "no public key": {keys.Private, ""}, "not a key": {"nonsense", keys.Public}} {
		t.Run(name, func(t *testing.T) {
			client := tests.NewWithEnv(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "PASSPORT_PRIVATE_KEY": pair[0], "PASSPORT_PUBLIC_KEY": pair[1]})
			mona := superIn(t, client)
			got := settingsOf(t, mona)
			for _, key := range []string{"agents", "partner_connections", "sign_in_apps"} {
				each := got[key]
				if each.Available || each.Reason == nil || *each.Reason != "no_signing_keys" || each.Working == each.Value {
					t.Errorf("%+v", each)
				}
			}
			for _, key := range []string{"partner_connections", "sign_in_apps"} {
				res := mona.Send(http.MethodPut, platformSettings+"/"+key, map[string]any{"value": true, "revision": 0}, nil)
				if res.Status != 422 || !strings.Contains(res.Body, "signing keys") {
					t.Errorf("%s turned on: %d %s", key, res.Status, res.Body)
				}
			}
			// On already: keeping it so is no turning on, and off is always possible.
			turn(t, mona, "agents", true)
			if off := turn(t, mona, "agents", false); off.Value || !off.Working {
				t.Errorf("turned off: %+v", off)
			}
			if res := mona.Send(http.MethodPut, platformSettings+"/agents", map[string]any{"value": true, "revision": 2}, nil); res.Status != 422 {
				t.Errorf("turned on again: %d", res.Status)
			}
			// The server's value would turn it on.
			if res := mona.Send(http.MethodDelete, platformSettings+"/agents?revision=2", nil, nil); res.Status != 422 {
				t.Errorf("returned to the server's: %d %s", res.Status, res.Body)
			}
		})
	}
}

func Test_v1_admin_platformSetting_agents_off_and_on(t *testing.T) {
	keys := oauthKeys(t)
	client := tests.NewWithEnv(t, map[string]string{"IOT_AGENTS_REDIRECT_DOMAINS": "*", "PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "boards.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	mona := superIn(t, client)
	agent := newDrafting(t, client, keys, sharedOperator, "read")
	connected := count(t, client, "agent_connections", "revoked_at is null")
	call := func() int {
		return agent.agent.Send(http.MethodPost, "/mcp", json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`),
			map[string]string{"Authorization": "Bearer " + agent.bearer, "Accept": "application/json, text/event-stream", "Content-Type": "application/json"}).Status
	}
	off := call()
	if off == http.StatusOK {
		t.Fatal("an agent reads while the server has them off")
	}
	if shown := turn(t, mona, "agents", true); shown.Effects["connections"] != connected {
		t.Errorf("it would stop %v", shown.Effects)
	}
	if got := call(); got != http.StatusOK {
		t.Errorf("turned on: %d", got)
	}
	// The organization's own switch still decides (FR-017).
	exec(t, client, `update public.organizations set agent_access_enabled = false where slug = 'acme-manufacturing'`)
	if got := call(); got == http.StatusOK && len(agent.list()) > 0 {
		if answer := agent.call("get_overview", map[string]any{}); !answer.failed {
			t.Error("the organization's switch no longer counts")
		}
	}
	exec(t, client, `update public.organizations set agent_access_enabled = true where slug = 'acme-manufacturing'`)
	turn(t, mona, "agents", false)
	if got := call(); got != off {
		t.Errorf("turned off: %d, and %d while the server had them off", got, off)
	}
	if kept := count(t, client, "agent_connections", "revoked_at is null"); kept != connected {
		t.Errorf("%d connections kept of %d", kept, connected)
	}
	turn(t, mona, "agents", true)
	if got := call(); got != http.StatusOK {
		t.Errorf("turned on again: %d", got)
	}
	// Nothing here is for an agent (FR-018).
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		path := platformSettings
		if method != http.MethodGet {
			path += "/agents?revision=3"
		}
		if res := agent.agent.Send(method, path, map[string]any{"value": false, "revision": 3}, map[string]string{"Authorization": "Bearer " + agent.bearer}); res.Status != 401 && res.Status != 419 {
			t.Errorf("%s with an agent's token: %d", method, res.Status)
		}
	}
	if !settingsOf(t, mona)["agents"].Value {
		t.Error("an agent turned agents off")
	}
}

func Test_v1_admin_platformSetting_sign_in_apps_off_and_on(t *testing.T) {
	client := tests.NewWithEnv(t, signingOnly(t, nil))
	mona := superIn(t, client)
	discovery := func() int {
		return tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/.well-known/openid-configuration", nil, map[string]string{}).Status
	}
	if got := discovery(); got != http.StatusNotFound {
		t.Fatalf("offered while the server has them off: %d", got)
	}
	turn(t, mona, "sign_in_apps", true)
	app := registerApp(t, client, true, signInReturn)
	asha := browserOf(t, client, "admin@example.test")
	held := signInAs(t, client, asha, app)
	if got := settingsOf(t, mona)["sign_in_apps"].Effects["applications"]; got != 1 {
		t.Errorf("it would stop %d applications", got)
	}

	turn(t, mona, "sign_in_apps", false)
	if got := discovery(); got != http.StatusNotFound {
		t.Errorf("discovery while off: %d", got)
	}
	if to := authorizeWith(asha, app, nil); !strings.HasPrefix(to.Path, "404") {
		t.Errorf("a new sign-in while off: %s", to)
	}
	form := json.RawMessage(fmt.Sprintf("client_id=%s&client_secret=%s&grant_type=refresh_token&refresh_token=%s", app.ClientID, app.ClientSecret, held.RefreshToken))
	if res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/oauth/token", form, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}); res.Status != http.StatusNotFound {
		t.Errorf("a renewal while off: %d %s", res.Status, res.Body)
	}
	if res := userInfo(t, client, http.MethodGet, held.AccessToken); res.Status != http.StatusNotFound {
		t.Errorf("the identity address while off: %d", res.Status)
	}
	if apps, approvals := count(t, client, "sign_in_applications", "disabled_at is null"), count(t, client, "sign_in_approvals", "revoked_at is null"); apps != 1 || approvals != 1 {
		t.Errorf("kept %d applications and %d approvals", apps, approvals)
	}

	turn(t, mona, "sign_in_apps", true)
	if renews, learns, _ := works(t, client, app, held); !renews || !learns {
		t.Errorf("on again: renews %v, learns %v", renews, learns)
	}
	if to := authorizeWith(asha, app, nil); to.Host != "shifts.example.com" {
		t.Errorf("on again, a new sign-in: %s", to)
	}
}

func Test_v1_admin_platformSetting_partner_connections_off_and_on(t *testing.T) {
	client := tests.NewWithEnv(t, signingOnly(t, map[string]string{"IOT_SIGN_IN_APPLICATIONS_ENABLED": "true"}))
	mona := superIn(t, client)
	app := partnerIn(t, client)
	turn(t, mona, "partner_connections", true)
	asha := browserOf(t, client, "admin@example.test")
	if to := authorizeWith(asha, app, nil); to.Path != "/connect" {
		t.Fatalf("not sent to connect: %s", to)
	}
	_, to := connectPartner(t, client, asha)
	held := redeemCode(t, client, app, to)
	const nowhere = "00000000-0000-4000-8000-00000000dead"
	// acts is whether it gets as far as looking for the device it names.
	acts := func() bool {
		res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/integration/v1/organizations/"+acmeOf(t, client)+"/devices/"+nowhere, nil,
			map[string]string{"Authorization": "Bearer " + held.AccessToken})

		return res.Status == http.StatusNotFound && !strings.Contains(res.Body, "available")
	}
	if !acts() {
		t.Fatal("it does not act for the person")
	}
	off := turn(t, mona, "partner_connections", false)
	if off.Effects["connections"] != 1 {
		t.Errorf("it stops %v", off.Effects)
	}
	if acts() {
		t.Error("it acts while partner connections are off")
	}
	turn(t, mona, "partner_connections", true)
	if !acts() {
		t.Error("it does not act once they are on again")
	}
	// The organization's own switch still decides (FR-017).
	exec(t, client, `update public.organizations set partner_connections_enabled = false where slug = 'acme-manufacturing'`)
	if acts() {
		t.Error("the organization's switch no longer counts")
	}
}

// The process that saves uses the value at once, without waiting for what it kept to end.
func Test_v1_admin_platformSetting_applies_at_once_where_it_is_saved(t *testing.T) {
	client, _ := tests.NewCommitted(t, signingOnly(t, nil))
	mona := superIn(t, client)
	discovery := func() int {
		return tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/.well-known/openid-configuration", nil, map[string]string{}).Status
	}
	for i, on := range []bool{true, false, true} {
		discovery()
		turn(t, mona, "sign_in_apps", on)
		if got := discovery(); (got == http.StatusOK) != on {
			t.Errorf("change %d: %d", i, got)
		}
	}
}
