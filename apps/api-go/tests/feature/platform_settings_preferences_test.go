package feature_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"app/support/platformsettings"
	"app/tests"
)

// The preferences of the admin app's Platform features page (spec 049, US4): the platform's
// name, website, map and the addresses agents may return to.

type preference struct {
	Key         string `json:"key"`
	Value       any    `json:"value"`
	Source      string `json:"source"`
	ServerValue any    `json:"server_value"`
	SavedValue  any    `json:"saved_value"`
	Revision    int    `json:"revision"`
	Available   bool   `json:"available"`
	Working     bool   `json:"working"`
}

func preferencesOf(t *testing.T, super *tests.Browser) map[string]preference {
	t.Helper()
	found := map[string]preference{}
	for _, each := range dataOf[[]preference](t, super.Send(http.MethodGet, platformSettings, nil, nil)) {
		found[each.Key] = each
	}

	return found
}

func prefer(t *testing.T, super *tests.Browser, key string, value any) preference {
	t.Helper()
	res := super.Send(http.MethodPut, platformSettings+"/"+key, map[string]any{"value": value, "revision": preferencesOf(t, super)[key].Revision}, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("%s is not saved as %v: %d %s", key, value, res.Status, res.Body)
	}

	return dataOf[preference](t, res)
}

func Test_v1_admin_platformSetting_preferences_are_saved_and_follow_the_server_again(t *testing.T) {
	client := tests.NewWithEnv(t, signingOnly(t, map[string]string{"PLATFORM_NAME": "Plant Portal", "PLATFORM_URL": "https://plant.example.com",
		"PUBLIC_MAP_STYLE_URL": "https://maps.example.com/style.json"}))
	mona := superIn(t, client)
	before := preferencesOf(t, mona)
	for key, want := range map[string]any{"platform_name": "Plant Portal", "platform_url": "https://plant.example.com", "map_style_url": "https://maps.example.com/style.json", "agent_redirect_domains": []any{"*"}} {
		if got := before[key]; !reflect.DeepEqual(got, preference{Key: key, Value: want, Source: "server", ServerValue: want, Available: true, Working: true}) {
			t.Errorf("%s before anything is saved: %+v", key, got)
		}
	}

	if got := prefer(t, mona, "platform_name", "  Northwind & <Cloud>  "); got.Value != "Northwind & <Cloud>" || got.SavedValue != got.Value || got.Source != "saved" || got.ServerValue != "Plant Portal" {
		t.Errorf("the name: %+v", got)
	}
	// None is a value of its own, and not the server's.
	for _, key := range []string{"platform_url", "map_style_url"} {
		if got := prefer(t, mona, key, ""); got.Value != "" || got.SavedValue != "" || got.Source != "saved" || got.ServerValue == "" {
			t.Errorf("%s with none: %+v", key, got)
		}
	}
	if got := prefer(t, mona, "agent_redirect_domains", []string{"https://claude.ai", "http://localhost", "https://claude.ai"}); !reflect.DeepEqual(got.Value, []any{"https://claude.ai", "http://localhost"}) {
		t.Errorf("the return addresses: %+v", got)
	}
	want := platformsettings.Values{PlatformName: "Northwind & <Cloud>", AgentRedirectDomains: []string{"https://claude.ai", "http://localhost"}, ProductAnalyticsRegion: "eu"}
	if got := platformsettings.Effective(client.Context()); !reflect.DeepEqual(got, want) {
		t.Errorf("in effect: %+v", got)
	}

	// The same again changes nothing, however the database writes it.
	for key, value := range map[string]any{"platform_name": "Northwind & <Cloud>", "agent_redirect_domains": []string{"https://claude.ai", "http://localhost"}} {
		if got := prefer(t, mona, key, value); got.Revision != 1 {
			t.Errorf("%s saved again: %+v", key, got)
		}
	}
	res := mona.Send(http.MethodDelete, platformSettings+"/platform_name?revision=1", nil, nil)
	if got := dataOf[preference](t, res); got.Value != "Plant Portal" || got.Source != "server" || got.SavedValue != nil || got.Revision != 2 {
		t.Errorf("following the server: %+v", got)
	}
	if got, want := settingEntries(t, client), []string{
		"platform_name Plant Portal Northwind & <Cloud> saved", "platform_url https://plant.example.com  saved", "map_style_url https://maps.example.com/style.json  saved",
		`agent_redirect_domains ["*"] ["https://claude.ai", "http://localhost"] saved`, "platform_name Northwind & <Cloud> Plant Portal server",
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("recorded %q\nwant %q", got, want)
	}
}

func Test_v1_admin_platformSetting_preferences_have_a_form(t *testing.T) {
	many := make([]string, 51)
	for i := range many {
		many[i] = "https://claude.ai/" + strings.Repeat("a", i+1)
	}
	accepted := map[string]any{"platform_name": strings.Repeat("é", 60), "map_style_url": "https://maps.example.com/style.json?key=public", "platform_url": nil,
		"agent_redirect_domains": []string{"https://claude.ai/api", "http://127.0.0.1", "http://localhost:6274"}}
	for key, values := range map[string][]any{
		"platform_name": {"", nil, "   ", strings.Repeat("é", 61), "Two\nlines", 7, true, []string{"Name"}},
		"platform_url": {"http://plant.example.com", "plant.example.com", "https://", "javascript:alert(1)", "https://a b.example.com", "https://user:secret@plant.example.com",
			"https://plant.example.com/" + strings.Repeat("a", 2000), 7, false, []string{"https://plant.example.com"}},
		"map_style_url": {"http://maps.example.com/style.json", "/style.json", 7},
		"agent_redirect_domains": {"*", nil, []string{}, []string{""}, []any{7}, []string{"*", "https://claude.ai"}, []string{"http://agent.example.com"}, []string{"claude.ai"},
			[]string{"https://claude.ai?next=1"}, []string{"https://claude.ai#part"}, []string{"https://*.example.com"}, []string{"https://user@claude.ai"}, []string{"custom://claude"}, many},
	} {
		// Each on a platform of its own: a person may change 30 a minute.
		t.Run(key, func(t *testing.T) {
			mona := superIn(t, tests.NewWithEnv(t, signingOnly(t, nil)))
			for _, value := range values {
				if res := mona.Send(http.MethodPut, platformSettings+"/"+key, map[string]any{"value": value, "revision": 0}, nil); res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, `"value"`) {
					t.Errorf("%s as %#v: %d %s", key, value, res.Status, res.Body)
				}
			}
			if got := preferencesOf(t, mona)[key]; got.Source != "server" || got.Revision != 0 {
				t.Errorf("%s was changed: %+v", key, got)
			}
			prefer(t, mona, key, accepted[key])
		})
	}
}

func Test_v1_admin_platformSetting_preferences_narrow_where_agents_return(t *testing.T) {
	client := tests.NewWithEnv(t, signingOnly(t, map[string]string{"IOT_AGENTS_ENABLED": "true"}))
	mona := superIn(t, client)
	register := func(address string) int {
		t.Helper()

		return tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/oauth/register", map[string]any{"client_name": "Agent", "redirect_uris": []string{address}}, map[string]string{}).Status
	}
	clients := func() int64 {
		return value[int64](t, client, `select count(*) from public.oauth_clients where not revoked and redirect_uris::text like '%agent.example.com%'`)
	}
	if status := register("https://agent.example.com/callback"); status != http.StatusCreated || clients() != 1 {
		t.Fatalf("before: %d, %d registered", status, clients())
	}
	prefer(t, mona, "agent_redirect_domains", []string{"https://claude.ai", "http://localhost"})
	for address, want := range map[string]int{
		"https://agent.example.com/callback": http.StatusBadRequest, "https://claude.ai.example.com/callback": http.StatusBadRequest,
		"https://claude.ai/callback": http.StatusCreated, "http://localhost:3118/callback": http.StatusCreated,
	} {
		if status := register(address); status != want {
			t.Errorf("%s: %d, want %d", address, status, want)
		}
	}
	if clients() != 1 {
		t.Error("the agent registered before is gone")
	}
}

func Test_v1_platform_show_says_the_name_to_anyone(t *testing.T) {
	client := tests.NewWithEnv(t, signingOnly(t, map[string]string{"IOT_AGENTS_ENABLED": "true"}))
	visitor := tests.NewBrowser(t, client.Client)
	shown := func() map[string]any {
		t.Helper()
		res := visitor.Send(http.MethodGet, "/api/v1/platform", nil, nil)
		if res.Status != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("answered %d, cached %q: %s", res.Status, res.Header.Get("Cache-Control"), res.Body)
		}

		return dataOf[map[string]any](t, res)
	}
	if got := shown(); !reflect.DeepEqual(got, map[string]any{"name": "IoT OS", "url": nil, "map_style_url": nil}) {
		t.Errorf("before: %v", got)
	}
	mona := superIn(t, client)
	prefer(t, mona, "platform_name", "Northwind Cloud")
	prefer(t, mona, "platform_url", "https://northwind.example.com")
	prefer(t, mona, "map_style_url", "https://maps.example.com/style.json")
	if got := shown(); !reflect.DeepEqual(got, map[string]any{"name": "Northwind Cloud", "url": "https://northwind.example.com", "map_style_url": "https://maps.example.com/style.json"}) {
		t.Errorf("after: %v", got)
	}
}

func Test_v1_platform_show_is_limited_for_each_address(t *testing.T) {
	client := tests.New(t)
	visitor := tests.NewBrowser(t, client.Client)
	for asked := range 241 {
		want := http.StatusOK
		if asked == 240 {
			want = http.StatusTooManyRequests
		}
		if res := visitor.Send(http.MethodGet, "/api/v1/platform", nil, nil); res.Status != want {
			t.Fatalf("time %d: %d", asked+1, res.Status)
		}
	}
}
