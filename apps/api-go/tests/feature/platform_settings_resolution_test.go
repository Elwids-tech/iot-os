package feature_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/support/platformsettings"
	"app/tests"
)

// The platform's features in effect: what a super administrator saved, else the server's
// value (spec 049, FR-006 to FR-009). The rows are written here directly.

func savePlatformSetting(t *testing.T, client *laraveltest.Client, key string, value any) {
	t.Helper()
	exec(t, client, `insert into public.platform_settings (key, value, revision, updated_at) values (?, ?::jsonb, 1, now())
		on conflict (key) do update set value = excluded.value, revision = platform_settings.revision + 1`, key, value)
}

func writesToBuildings(t *testing.T, client *laraveltest.Client) bool {
	t.Helper()
	on, err := platformsettings.WritesToBuildings(client.Context())
	if err != nil {
		t.Fatal(err)
	}

	return on
}

// everythingElsewhere is a server whose every value is the opposite of the defaults.
var everythingElsewhere = map[string]string{
	"IOT_AGENTS_ENABLED": "true", "IOT_PARTNER_CONNECTIONS_ENABLED": "true", "IOT_SIGN_IN_APPLICATIONS_ENABLED": "true",
	"IOT_ASSISTANT_ENABLED": "true", "IOT_HELP_AI_ENABLED": "true", "IOT_BUILDING_WRITES_ENABLED": "true",
	"PLATFORM_NAME": "Plant Portal", "PLATFORM_URL": "https://plant.example.com", "IOT_AGENTS_REDIRECT_DOMAINS": "https://agent.example.com",
	"PUBLIC_MAP_STYLE_URL": "https://maps.example.com/style.json",
}

var elsewhere = platformsettings.Values{Agents: true, Partners: true, SignInApps: true, Assistant: true, AssistantHelp: true,
	PlatformName: "Plant Portal", PlatformSite: "https://plant.example.com", AgentRedirectDomains: []string{"https://agent.example.com"},
	MapStyleURL: "https://maps.example.com/style.json", ProductAnalyticsRegion: "eu"}

var defaults = platformsettings.Values{PlatformName: "IoT OS", AgentRedirectDomains: []string{"*"}, ProductAnalyticsRegion: "eu"}

func Test_platform_settings_follow_the_server_until_one_is_saved(t *testing.T) {
	for name, one := range map[string]struct {
		env    map[string]string
		want   platformsettings.Values
		writes bool
	}{"nothing set": {nil, defaults, false}, "everything set": {everythingElsewhere, elsewhere, true}} {
		t.Run(name, func(t *testing.T) {
			client := tests.NewWithEnv(t, one.env)
			// A row kept after a return to the server, and one of a later release.
			savePlatformSetting(t, client, platformsettings.Agents, nil)
			savePlatformSetting(t, client, platformsettings.PlatformName, nil)
			savePlatformSetting(t, client, platformsettings.BuildingWrites, nil)
			savePlatformSetting(t, client, "of_a_later_release", `true`)
			if got := platformsettings.Effective(client.Context()); !reflect.DeepEqual(got, one.want) {
				t.Errorf("got %+v, want %+v", got, one.want)
			}
			if got := writesToBuildings(t, client); got != one.writes {
				t.Errorf("writing to buildings is %v", got)
			}
		})
	}
}

func Test_platform_settings_saved_wins_over_the_server_one_setting_at_a_time(t *testing.T) {
	for key, one := range map[string]struct {
		// on is saved over the defaults, off over the server that has everything set.
		on, off string
		set     func(v *platformsettings.Values, server bool)
	}{
		platformsettings.Agents:             {`true`, `false`, func(v *platformsettings.Values, server bool) { v.Agents = !server }},
		platformsettings.PartnerConnections: {`true`, `false`, func(v *platformsettings.Values, server bool) { v.Partners = !server }},
		platformsettings.SignInApps:         {`true`, `false`, func(v *platformsettings.Values, server bool) { v.SignInApps = !server }},
		platformsettings.Assistant:          {`true`, `false`, func(v *platformsettings.Values, server bool) { v.Assistant = !server }},
		platformsettings.AssistantHelp:      {`true`, `false`, func(v *platformsettings.Values, server bool) { v.AssistantHelp = !server }},
		platformsettings.PlatformName:       {`"Tower"`, `"Tower"`, func(v *platformsettings.Values, server bool) { v.PlatformName = "Tower" }},
		platformsettings.PlatformURL: {`"https://tower.example.com"`, `""`, func(v *platformsettings.Values, server bool) {
			v.PlatformSite = map[bool]string{false: "https://tower.example.com"}[server]
		}},
		platformsettings.AgentRedirectDomains: {`["https://one.example.com","https://two.example.com"]`, `["*"]`, func(v *platformsettings.Values, server bool) {
			v.AgentRedirectDomains = map[bool][]string{false: {"https://one.example.com", "https://two.example.com"}, true: {"*"}}[server]
		}},
		platformsettings.MapStyleURL: {`"https://tiles.example.com/a.json"`, `""`, func(v *platformsettings.Values, server bool) {
			v.MapStyleURL = map[bool]string{false: "https://tiles.example.com/a.json"}[server]
		}},
		platformsettings.ProductAnalytics: {`true`, `false`, func(v *platformsettings.Values, server bool) { v.ProductAnalytics = !server }},
		platformsettings.ProductAnalyticsKey: {`"phc_a"`, `""`, func(v *platformsettings.Values, server bool) {
			v.ProductAnalyticsKey = map[bool]string{false: "phc_a"}[server]
		}},
		platformsettings.ProductAnalyticsRegion: {`"us"`, `"us"`, func(v *platformsettings.Values, _ bool) { v.ProductAnalyticsRegion = "us" }},
		platformsettings.PrivacyNoticeURL: {`"https://example.com/privacy"`, `""`, func(v *platformsettings.Values, server bool) {
			v.PrivacyNoticeURL = map[bool]string{false: "https://example.com/privacy"}[server]
		}},
		// Read by itself, and part of no other value.
		platformsettings.BuildingWrites: {`true`, `false`, func(*platformsettings.Values, bool) {}},
	} {
		// Each in a test of its own: two applications of one test would wait for each other's row.
		for name, server := range map[string]bool{"over the defaults": false, "over the server": true} {
			t.Run(key+" "+name, func(t *testing.T) {
				env, want, saved := map[string]string(nil), defaults, one.on
				if server {
					env, want, saved = everythingElsewhere, elsewhere, one.off
				}
				client := tests.NewWithEnv(t, env)
				savePlatformSetting(t, client, key, saved)
				one.set(&want, server)
				if got := platformsettings.Effective(client.Context()); !reflect.DeepEqual(got, want) {
					t.Errorf("got %+v, want %+v", got, want)
				}
				if got, want := writesToBuildings(t, client), server != (key == platformsettings.BuildingWrites); got != want {
					t.Errorf("writing to buildings is %v", got)
				}
			})
		}
	}
}

// A row nobody could have saved here never turns something on.
func Test_platform_settings_of_the_wrong_kind_are_off_or_the_servers(t *testing.T) {
	client := tests.NewWithEnv(t, everythingElsewhere)
	for _, key := range []string{platformsettings.Agents, platformsettings.BuildingWrites} {
		savePlatformSetting(t, client, key, `"true"`)
	}
	for _, key := range []string{platformsettings.PlatformName, platformsettings.AgentRedirectDomains} {
		savePlatformSetting(t, client, key, `{"a":1}`)
	}
	want := elsewhere
	want.Agents = false
	if got := platformsettings.Effective(client.Context()); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if writesToBuildings(t, client) {
		t.Error("writing to buildings is on")
	}
}

func Test_platform_settings_that_cannot_be_read_are_off_and_the_rest_is_the_servers(t *testing.T) {
	client, owner := tests.NewCommitted(t, everythingElsewhere)
	// Read and kept while it was well: an old "on" is not what an unreadable one is.
	if !platformsettings.Effective(client.Context()).Agents {
		t.Fatal("agents are off")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `alter table public.platform_settings rename to platform_settings_away`); err != nil {
		t.Fatal(err)
	}
	client.Travel(5 * time.Second)
	want := platformsettings.Values{PlatformName: elsewhere.PlatformName, PlatformSite: elsewhere.PlatformSite,
		AgentRedirectDomains: elsewhere.AgentRedirectDomains, MapStyleURL: elsewhere.MapStyleURL, ProductAnalyticsRegion: "eu"}
	if got := platformsettings.Effective(client.Context()); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if on, err := platformsettings.WritesToBuildings(client.Context()); on || err == nil {
		t.Errorf("writing to buildings is %v, %v", on, err)
	}
	// What needs none of them is answered as before.
	if res := client.Get("/api/v1/sign-up"); res.Status != http.StatusOK {
		t.Errorf("a request that needs none answered %d", res.Status)
	}

	// The failure is not kept.
	if _, err := conn.Exec(ctx, `alter table public.platform_settings_away rename to platform_settings`); err != nil {
		t.Fatal(err)
	}
	if got := platformsettings.Effective(client.Context()); !reflect.DeepEqual(got, elsewhere) {
		t.Errorf("read again: got %+v, want %+v", got, elsewhere)
	}
}

func Test_platform_settings_changed_by_another_process_are_seen_after_five_seconds(t *testing.T) {
	client := tests.New(t)
	agents := func() bool { return platformsettings.Effective(client.Context()).Agents }
	if agents() || writesToBuildings(t, client) {
		t.Fatal("on before anything was saved")
	}
	savePlatformSetting(t, client, platformsettings.Agents, `true`)
	savePlatformSetting(t, client, platformsettings.BuildingWrites, `true`)
	client.Travel(4 * time.Second)
	if agents() {
		t.Error("the values are read again within five seconds")
	}
	if !writesToBuildings(t, client) {
		t.Error("writing to buildings is not read at once")
	}
	client.Travel(time.Second)
	if !agents() {
		t.Error("the saved value is not seen after five seconds")
	}
	savePlatformSetting(t, client, platformsettings.BuildingWrites, `false`)
	if writesToBuildings(t, client) {
		t.Error("turning writing to buildings off is not seen at once")
	}

	// The process that saves forgets what it kept; a clock set back does not hold it.
	savePlatformSetting(t, client, platformsettings.Agents, `false`)
	platformsettings.Forget(client.Context())
	if agents() {
		t.Error("the value this process saved is not used at once")
	}
	savePlatformSetting(t, client, platformsettings.Agents, `true`)
	client.Travel(-time.Hour)
	if !agents() {
		t.Error("a clock set back holds the old values")
	}
}

func Test_platform_settings_read_in_a_transaction_are_not_kept(t *testing.T) {
	client := tests.New(t)
	undone := errors.New("undone")
	if err := db.Transaction(client.Context(), func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `insert into public.platform_settings (key, value, revision, updated_at) values ('agents', 'true', 1, now())`); err != nil {
			return err
		}
		if !platformsettings.Effective(ctx).Agents {
			t.Error("the transaction does not see its own change")
		}

		return undone
	}); !errors.Is(err, undone) {
		t.Fatal(err)
	}
	if platformsettings.Effective(client.Context()).Agents {
		t.Error("a change that was rolled back is in effect")
	}
}

// A saved value reaches what reads it: an operation, and what a release is asked.
func Test_platform_settings_saved_reach_an_operation_and_the_release_checks(t *testing.T) {
	client := signInBuild(t, "IOT_SIGN_IN_APPLICATIONS_ENABLED", "false")
	discovery := func() int { return client.Get("/.well-known/openid-configuration").Status }
	checks := func(want string) {
		t.Helper()
		request := base64.StdEncoding.EncodeToString([]byte(`{"config": [["agents.enabled", true], ["agents.partners_enabled", true], ["sign_in_applications.enabled", true], ["assistant.enabled", true],
			["assistant.help_enabled", true], ["adapters.building_writes_enabled", true], ["branding.platform_name", "Tower"], ["branding.platform_url", "https://tower.example.com"]]}`))
		result := client.Command("deployment:probe --request=" + request)
		if result.Code != 0 || !strings.Contains(result.Stdout, `"config":[`+want+`]`) {
			t.Errorf("exit %d: %s%s, want %s", result.Code, result.Stdout, result.Stderr, want)
		}
	}
	if status := discovery(); status != http.StatusNotFound {
		t.Errorf("discovery answered %d while sign-in apps are off", status)
	}
	checks("false,false,false,false,false,false,false,false")
	for _, key := range []string{"agents", "partner_connections", "sign_in_apps", "assistant", "assistant_help", "building_writes"} {
		savePlatformSetting(t, client, key, `true`)
	}
	savePlatformSetting(t, client, "platform_name", `"Tower"`)
	savePlatformSetting(t, client, "platform_url", `"https://tower.example.com"`)
	client.Travel(5 * time.Second)
	if status := discovery(); status != http.StatusOK {
		t.Errorf("discovery answered %d after sign-in apps were saved on", status)
	}
	checks("true,true,true,true,true,true,true,true")
}

// ship.py asks a release before it is deployed, on the database of the one before it.
func Test_the_release_checks_are_answered_before_the_table_exists(t *testing.T) {
	client, owner := tests.NewCommitted(t, everythingElsewhere)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `drop table public.platform_settings`); err != nil {
		t.Fatal(err)
	}
	asked, err := json.Marshal(map[string]any{"config": [][2]any{{"agents.enabled", elsewhere.Agents}, {"sign_in_applications.enabled", elsewhere.SignInApps},
		{"adapters.building_writes_enabled", true}, {"branding.platform_name", elsewhere.PlatformName}, {"branding.platform_url", elsewhere.PlatformSite}}})
	if err != nil {
		t.Fatal(err)
	}
	result := client.Command("deployment:probe --request=" + base64.StdEncoding.EncodeToString(asked))
	if result.Code != 0 || !strings.Contains(result.Stdout, `"config":[true,true,true,true,true]`) {
		t.Errorf("exit %d: %s%s", result.Code, result.Stdout, result.Stderr)
	}
}

// Anything else that read the server's values would ignore what an administrator saved.
func Test_platform_settings_have_one_reader_of_the_servers_values(t *testing.T) {
	root := filepath.Join(tests.Root(), "apps", "api-go")
	reads := regexp.MustCompile(`\)\.Server\b|\bsettings\.Server\b|\.Server\.(Agents|Partners|SignInApps|Assistant|AssistantHelp|BuildingWrites|PlatformName|PlatformSite|AgentRedirectDomains|MapStyleURL)\b`)
	found := []string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if name, err := filepath.Rel(root, path); err != nil {
			return err
		} else if reads.Match(source) {
			found = append(found, filepath.ToSlash(name))
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"support/platformsettings/platformsettings.go"}; !reflect.DeepEqual(found, want) {
		t.Errorf("the server's values are read in %v; ask app/support/platformsettings for the value in effect", found)
	}
}
