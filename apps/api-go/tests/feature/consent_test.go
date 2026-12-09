package feature_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// A person connects an agent or a partner application (spec 041, Part 12b, T075): the
// authorize page keeps the request in the browser's session and sends it to the
// portal's /connect page, which reads it, then approves or denies it. Replayed in the
// order the PHP application was asked. The token the page is given is made while
// answering, so each one this build gives replaces the recorded one in what follows;
// the code an approval sends back is opened and held against the one PHP sealed, and
// redeemed.

// consentBrowsers are the people of the recording, each in a browser of their own.
type consentBrowsers struct {
	guest, asha, vik, rae *tests.Browser
}

func (c consentBrowsers) of(name string) *tests.Browser {
	switch {
	case strings.HasPrefix(name, "consent.guest"):
		return c.guest
	case strings.HasPrefix(name, "consent.vik."):
		return c.vik
	case strings.HasPrefix(name, "consent.rae."):
		return c.rae
	}

	return c.asha
}

// consentBuild is a build with both switched on and the recording's clients in place.
func consentBuild(t *testing.T) (*laraveltest.Client, consentBrowsers) {
	t.Helper()
	client := oauthBuild(t, oauthKeys(t), "true", "true", "*")
	exec(t, client, recordedSQL(t, "consent.setup"))
	people := consentBrowsers{guest: tests.NewBrowser(t, client.Client), asha: tests.NewBrowser(t, client.Client),
		vik: tests.NewBrowser(t, client.Client), rae: tests.NewBrowser(t, client.Client)}
	for _, person := range []struct {
		browser *tests.Browser
		email   string
	}{{people.asha, "admin@example.test"}, {people.vik, "viewer@example.test"}, {people.rae, "required@example.test"}} {
		person.browser.Rewrite = map[string]string{}
		if res := person.browser.SignIn(person.email); res.Status != http.StatusOK {
			t.Fatalf("%s is not signed in: %d %s", person.email, res.Status, res.Body)
		}
	}

	return client, people
}

// replayConsent replays the recorded requests the filter keeps, in order.
func replayConsent(t *testing.T, people consentBrowsers, keep func(name string) bool) {
	t.Helper()
	replayed := 0
	defer func() {
		if replayed == 0 {
			t.Error("no recorded request was replayed")
		}
		t.Logf("%d recorded requests replayed", replayed)
	}()
	for _, name := range recordedOrder(t, "consent.order") {
		if !keep(name) {
			continue
		}
		replayed++
		browser := people.of(name)
		res := browser.Replay(name)
		if res.Status != http.StatusOK || !strings.Contains(name, "current") {
			if name == "consent.approve" || name == "consent.partner.approve" {
				sameCode(t, name, res.Body)
			}

			continue
		}
		// The page's token stands in for PHP's from here on.
		var got, recorded struct {
			Data struct {
				AuthToken string `json:"auth_token"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(tests.Recorded(t, name).Response.Body, &recorded); err != nil {
			t.Fatal(err)
		}
		browser.Rewrite[recorded.Data.AuthToken] = got.Data.AuthToken
	}
}

// codeIn opens the code an approval sends the browser back with.
func codeIn(t *testing.T, body []byte) (location *url.URL, payload map[string]any) {
	t.Helper()
	var answer struct {
		Data struct {
			RedirectTo string `json:"redirect_to"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		t.Fatal(err)
	}
	location, err := url.Parse(answer.Data.RedirectTo)
	if err != nil {
		t.Fatal(err)
	}

	return location, opened(t, location.Query().Get("code"))
}

// sameCode holds the code this build sealed against PHP's: the same request, person
// and client, with a code of its own that lasts as long.
func sameCode(t *testing.T, name, body string) {
	t.Helper()
	gotAt, got := codeIn(t, []byte(body))
	wantAt, want := codeIn(t, tests.Recorded(t, name).Response.Body)
	if gotAt.Host != wantAt.Host || gotAt.Path != wantAt.Path || gotAt.Query().Get("state") != wantAt.Query().Get("state") {
		t.Errorf("%s: sent back to %s, PHP sends %s", name, gotAt, wantAt)
	}
	if id, _ := got["auth_code_id"].(string); len(id) != 80 {
		t.Errorf("%s: the code's id is %q", name, got["auth_code_id"])
	}
	if lasts := number(got["expire_time"]) - number(want["expire_time"]); lasts < -60 || lasts > 3600 {
		t.Errorf("%s: the code expires at %v, PHP's at %v", name, got["expire_time"], want["expire_time"])
	}
	got, want = maps.Clone(got), maps.Clone(want)
	for _, made := range []string{"auth_code_id", "expire_time"} {
		delete(got, made)
		delete(want, made)
	}
	if !equalJSON(got, want) {
		t.Errorf("%s: the code holds %v, PHP's holds %v", name, got, want)
	}
}

func equalJSON(a, b any) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)

	return string(left) == string(right)
}

func Test_passport_authorizations_authorize(t *testing.T) {
	t.Run("asked by someone who is not signed in", func(t *testing.T) {
		_, people := consentBuild(t)
		replayConsent(t, people, func(name string) bool { return strings.HasPrefix(name, "consent.guest") })
	})

	t.Run("partner applications only", func(t *testing.T) {
		client := oauthBuild(t, oauthKeys(t), "false", "true", "*")
		exec(t, client, recordedSQL(t, "consent.setup"))
		browser := tests.NewBrowser(t, client.Client)
		browser.SignIn("admin@example.test")
		browser.Replay("consent.partners-only.authorize")
		browser.Replay("consent.partners-only.current")
	})

	t.Run("neither", func(t *testing.T) {
		client := oauthBuild(t, oauthKeys(t), "false", "false", "*")
		exec(t, client, recordedSQL(t, "consent.setup"))
		browser := tests.NewBrowser(t, client.Client)
		browser.SignIn("admin@example.test")
		browser.Replay("consent.off.authorize")
		browser.Replay("consent.off.current")
	})
}

func Test_consent_current_approve_deny(t *testing.T) {
	client, people := consentBuild(t)
	replayConsent(t, people, func(name string) bool { return !strings.HasPrefix(name, "consent.guest") })
	organizationEffects(t, client, "consent.effects")
}

// The code an approval gives is redeemed at the token endpoint.
func Test_consent_approve_gives_a_code_that_is_redeemed(t *testing.T) {
	{
		client, people := consentBuild(t)
		people.asha.Send(http.MethodGet, "/oauth/authorize?"+url.Values{"response_type": {"code"}, "client_id": {"00000000-0000-4000-8000-00000000ac21"},
			"redirect_uri": {"http://127.0.0.1:50000/callback"}, "code_challenge": {consentChallenge}, "code_challenge_method": {"S256"},
			"state": {"go"}, "scope": {"mcp:use"}}.Encode(), nil, map[string]string{"Accept": "text/html"})
		current := people.asha.Send(http.MethodGet, "/api/v1/agent-authorizations/current", nil, nil)
		var waiting struct {
			Data struct {
				AuthToken string `json:"auth_token"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(current.Body), &waiting); err != nil || waiting.Data.AuthToken == "" {
			t.Fatalf("nothing waiting: %d %s", current.Status, current.Body)
		}
		approved := people.asha.Send(http.MethodPost, "/api/v1/agent-authorizations/approve", map[string]string{
			"auth_token": waiting.Data.AuthToken, "organization_uuid": value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`),
			"access_level": "read"}, nil)
		if approved.Status != http.StatusOK {
			t.Fatalf("not approved: %d %s", approved.Status, approved.Body)
		}
		location, _ := codeIn(t, []byte(approved.Body))
		if location.Query().Get("state") != "go" {
			t.Errorf("sent back to %s", location)
		}
		redeemed := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/oauth/token", map[string]string{
			"grant_type": "authorization_code", "client_id": "00000000-0000-4000-8000-00000000ac21", "redirect_uri": "http://127.0.0.1:50000/callback",
			"code": location.Query().Get("code"), "code_verifier": consentVerifier}, map[string]string{})
		if redeemed.Status != http.StatusOK || !strings.Contains(redeemed.Body, `"refresh_token"`) {
			t.Fatalf("the code is not redeemed: %d %s", redeemed.Status, redeemed.Body)
		}
	}
}

// The recording's PKCE pair.
const consentVerifier = "verifier-verifier-verifier-verifier-verifier-0"

var consentChallenge = func() string {
	sum := sha256.Sum256([]byte(consentVerifier))

	return base64.RawURLEncoding.EncodeToString(sum[:])
}()
