package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"app/domain/authentication"
	"app/domain/branding"
	"app/support/conformance"
	"app/tests"
)

// Signing in, signing out and the person's own account (spec 041, T031), measured
// against what the PHP application answers the same cast (tests/examples.go).
//
// Each test is named for its operation, so the tests of one that fell behind its
// contract can be skipped by name.

const login = "/api/v1/auth/login"

func Test_sanctum_csrf_cookie_StartsASessionAndSetsTheToken(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)

	browser.Replay("csrf-cookie")
}

func Test_v1_me_AnswersAGuest401(t *testing.T) {
	client := tests.New(t)

	page := tests.NewBrowser(t, client.Client)
	page.Replay("csrf-cookie")
	page.Replay("me.guest")

	// Not from a page of ours: no session, and a bearer token is nobody's sign-in here.
	script := tests.NewBrowser(t, client.Client)
	script.Replay("me.no-origin")
	script.Replay("me.bearer")
}

func Test_v1_auth_logout_AnswersAGuest401(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)

	browser.Replay("csrf-cookie")
	browser.Replay("logout.guest")
}

func Test_v1_auth_login_RefusesWhatIsNotASignIn(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)
	browser.Replay("csrf-cookie")

	for _, example := range []string{"login.empty", "login.invalid", "login.unknown", "login.wrong-password", "login.method"} {
		browser.Replay(example)
	}
}

func Test_v1_auth_login_NeedsTheAntiForgeryToken(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)
	browser.Replay("forged.csrf-cookie")
	browser.SendToken = false

	browser.Replay("login.no-token")
}

func Test_v1_auth_login_HasNoSessionForAScript(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)

	browser.Replay("login.no-origin.wrong-password")

	// The PHP application fails here: it has no session to sign the person in to.
	tests.ExpectServerError(t)
	res := browser.Send(http.MethodPost, login, map[string]any{"email": "admin@example.test", "password": tests.CastPassword}, map[string]string{})
	if res.Status != http.StatusInternalServerError || res.Header.Get("Set-Cookie") != "" {
		t.Fatalf("a sign-in from no page of ours answered %d with cookies %q: %s", res.Status, res.Header.Values("Set-Cookie"), res.Body)
	}
}

func Test_v1_auth_login_SignsInAndOut(t *testing.T) {
	for _, who := range []string{"admin", "viewer", "nobody"} {
		t.Run(who, func(t *testing.T) {
			browser := tests.NewBrowser(t, tests.New(t).Client)

			browser.Replay("login." + who + ".csrf-cookie")
			browser.Replay("login." + who)
			browser.Replay("me." + who)
			browser.Replay("logout." + who)
			browser.Replay("me." + who + ".signed-out")
		})
	}
}

// The tests below are the same flows under the names of the other operations they
// prove, so each has its own evidence and its own tests to skip.

func Test_v1_me_IsThePersonsOwnAccount(t *testing.T) {
	for _, who := range []string{"admin", "viewer", "nobody", "super", "staff", "required"} {
		t.Run(who, func(t *testing.T) {
			browser := tests.NewBrowser(t, tests.New(t).Client)
			browser.Replay("login." + who + ".csrf-cookie")
			browser.Replay("login." + who)

			browser.Replay("me." + who)
		})
	}
}

func Test_v1_auth_logout_EndsTheSession(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)
	browser.Replay("login.admin.csrf-cookie")
	browser.Replay("login.admin")

	browser.Replay("logout.admin")
	browser.Replay("me.admin.signed-out")
}

func Test_v1_auth_login_TakesTheAddressAsTyped(t *testing.T) {
	client := tests.New(t)

	// The space around an address is dropped; its case is not changed.
	spaced := tests.NewBrowser(t, client.Client)
	spaced.Replay("login.admin.spaces.csrf-cookie")
	spaced.Replay("login.admin.spaces")

	cased := tests.NewBrowser(t, client.Client)
	cased.Replay("login.admin.case.csrf-cookie")
	cased.Replay("login.admin.case")
}

func Test_v1_auth_login_SignsInThoseWhoMustSetTwoStepUp(t *testing.T) {
	for _, who := range []string{"super", "staff", "required"} {
		t.Run(who, func(t *testing.T) {
			browser := tests.NewBrowser(t, tests.New(t).Client)

			browser.Replay("login." + who + ".csrf-cookie")
			browser.Replay("login." + who)
		})
	}
}

// What the PHP application answers with more than a password can give, this build
// refuses by name, and signs nobody in (contract api.not-available.v1).
func Test_v1_auth_login_RefusesThePartsNotPorted(t *testing.T) {
	schema := tests.InternalSchema(t, notAvailable)
	cases := []struct {
		name, email string
		more        map[string]any
		part        string
		php         int
	}{
		{"login.pending", "pending@example.test", nil, authentication.SignUpConfirmation, http.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.part, func(t *testing.T) {
			if recorded := tests.Recorded(t, c.name); recorded.Response.Status != c.php {
				t.Fatalf("the PHP application answers %s with %d, not %d: this test is out of date", c.name, recorded.Response.Status, c.php)
			}
			client := tests.New(t)
			browser := tests.NewBrowser(t, client.Client)
			browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)

			body := map[string]any{"email": c.email, "password": tests.CastPassword}
			for name, value := range c.more {
				body[name] = value
			}
			res := browser.Send(http.MethodPost, login, body, nil)

			refusedAs(t, schema, res, c.part)
			if me := browser.Send(http.MethodGet, "/api/v1/me", nil, nil); me.Status != http.StatusUnauthorized {
				t.Fatalf("after the refusal the browser is signed in: %d %s", me.Status, me.Body)
			}

			// A wrong password is told nothing more than anyone else.
			stranger := tests.NewBrowser(t, client.Client)
			stranger.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
			wrong := stranger.Send(http.MethodPost, login, map[string]any{"email": c.email, "password": "not-the-password"}, nil)
			tests.Matches(t, "login.wrong-password", wrong)
		})
	}
}

func refusedAs(t *testing.T, schema *jsonschema.Schema, res *webtest.Response, part string) {
	t.Helper()
	if res.Status != http.StatusNotImplemented {
		t.Fatalf("answered %d, not the not-available response: %s", res.Status, res.Body)
	}
	tests.AssertConforms(t, schema, res.Body)
	var body conformance.NotAvailable
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Operation == nil || *body.Operation != part || body.Reason != conformance.NotPorted {
		t.Fatalf("refused as %s, not as %q", res.Body, part)
	}
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("the refusal may be cached: %q", res.Header.Get("Cache-Control"))
	}
}

func Test_v1_auth_login_CountsTries(t *testing.T) {
	client := tests.New(t)
	browser := tests.NewBrowser(t, client.Client)
	browser.Address = "203.0.113.7"

	for _, try := range []string{"throttle.1", "throttle.2", "throttle.3", "throttle.4", "throttle.5", "throttle.6"} {
		browser.Replay(try)
	}

	// Another account from the same address, and the same account from another, are
	// not held up.
	other := browser.Send(http.MethodPost, login, map[string]any{"email": "admin@example.test", "password": "guess"}, map[string]string{})
	tests.Matches(t, "throttle.1", other)
	elsewhere := tests.NewBrowser(t, client.Client)
	elsewhere.Address = "203.0.113.8"
	tests.Matches(t, "throttle.1", elsewhere.Send(http.MethodPost, login, map[string]any{"email": "viewer@example.test", "password": "guess"}, map[string]string{}))

	// The window ends a minute after its first try.
	client.Travel(61 * time.Second)
	browser.Replay("throttle.1")
}

// A browser that the PHP application kept signed in is not signed in by this build,
// which tells it to drop the cookie; signing in or out here ends that kept sign-in, as
// it does there: nothing this build did must leave a way back in on the other.
func Test_v1_auth_login_EndsTheKeptSignInOfTheBrowser(t *testing.T) {
	client := tests.New(t)
	kept := tests.Recorded(t, "login.remember").Response.KeptSignIn
	if kept == "" {
		t.Fatal("the recorded example login.remember has no kept sign-in cookie")
	}
	open := func() int {
		rows, err := db.Select[int](client.Context(), "select count(*) from public.kept_sign_ins where ended_at is null and user_id = (select id from public.users where email = ?)", "admin@example.test")
		if err != nil {
			t.Fatal(err)
		}

		return rows[0]
	}
	if open() != 1 {
		t.Fatalf("the cast has %d kept sign-ins open, not 1", open())
	}

	browser := tests.NewBrowser(t, client.Client)
	browser.Hold("iot_kept", kept)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	me := browser.Send(http.MethodGet, "/api/v1/me", nil, nil)
	if me.Status != http.StatusUnauthorized {
		t.Fatalf("a kept sign-in signed the browser in: %d %s", me.Status, me.Body)
	}
	if !forgets(me, "iot_kept") {
		t.Fatalf("the browser was left the other build's cookie: %q", me.Header.Values("Set-Cookie"))
	}
	if open() != 1 {
		t.Fatal("asking who is signed in ended the kept sign-in")
	}

	// A browser that still sends it, say an older tab's.
	browser.Hold("iot_kept", kept)

	res := browser.SignIn("nobody@example.test")
	if res.Status != http.StatusOK {
		t.Fatalf("sign-in answered %d: %s", res.Status, res.Body)
	}
	if open() != 0 {
		t.Fatal("the sign-in left the browser's kept sign-in open")
	}
	client.AssertDatabaseHas("public.kept_sign_ins", db.Values{"end_reason": "signed_out"})
	if !forgets(res, "iot_kept") {
		t.Fatalf("the sign-in left the cookie with the browser: %q", res.Header.Values("Set-Cookie"))
	}
}

func Test_v1_auth_logout_EndsTheKeptSignInOfTheBrowser(t *testing.T) {
	client := tests.New(t)
	browser := tests.NewBrowser(t, client.Client)
	if res := browser.SignIn("nobody@example.test"); res.Status != http.StatusOK {
		t.Fatalf("sign-in answered %d: %s", res.Status, res.Body)
	}
	browser.Hold("iot_kept", tests.Recorded(t, "login.remember").Response.KeptSignIn)

	res := browser.Send(http.MethodPost, "/api/v1/auth/logout", nil, nil)

	tests.Matches(t, "logout.nobody", cookieless(res, "iot_kept"))
	client.AssertDatabaseHas("public.kept_sign_ins", db.Values{"end_reason": "signed_out"})
	// Other people in the cast keep sign-ins of their own.
	if count := value[int](t, client, `select count(*)::int from public.kept_sign_ins where user_id = (select id from public.users where email = ?)`, "admin@example.test"); count != 1 {
		t.Errorf("public.kept_sign_ins has %d rows, want 1", count)
	}
}

// forgets is whether a response tells the browser to drop a cookie.
func forgets(res *webtest.Response, name string) bool {
	for _, cookie := range (&http.Response{Header: res.Header}).Cookies() {
		if cookie.Name == name && cookie.MaxAge < 0 {
			return true
		}
	}

	return false
}

// cookieless drops one cookie from a response's Set-Cookie headers, for comparing
// with an example recorded without it.
func cookieless(res *webtest.Response, name string) *webtest.Response {
	var kept []string
	for _, cookie := range (&http.Response{Header: res.Header}).Cookies() {
		if cookie.Name != name {
			kept = append(kept, cookie.String())
		}
	}
	res.Header["Set-Cookie"] = kept

	return res
}

// A session ends when the person's password changes, on whichever build it changed.
func Test_v1_me_EndsTheSessionWhenThePasswordChanges(t *testing.T) {
	client := tests.New(t)
	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("login.nobody.csrf-cookie")
	browser.Replay("login.nobody")

	if _, err := db.Exec(client.Context(), "update public.users set password = ? where email = ?",
		"$2y$04$0000000000000000000000000000000000000000000000000000u", "nobody@example.test"); err != nil {
		t.Fatal(err)
	}

	if me := browser.Send(http.MethodGet, "/api/v1/me", nil, nil); me.Status != http.StatusUnauthorized {
		t.Fatalf("the session outlived the password: %d %s", me.Status, me.Body)
	}
}

// The other build's session cookie has the same name and means nothing here.
func Test_v1_me_IgnoresACookieItDidNotSet(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)
	browser.Hold("laravel-session", "eyJpdiI6Im5vdCBvdXJzIn0=")
	browser.Hold("XSRF-TOKEN", "not-ours")

	res := browser.Send(http.MethodGet, "/api/v1/me", nil, nil)

	if res.Status != http.StatusUnauthorized {
		t.Fatalf("answered %d: %s", res.Status, res.Body)
	}
}

// At a billing account's portal address the PHP application shows and admits less
// (spec 036). Until that is ported, a request for one is refused by name.
func Test_v1_me_RefusesAPortalAddress(t *testing.T) {
	schema := tests.InternalSchema(t, notAvailable)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"PORTAL_ADDRESSES":        "on",
		"PORTAL_ADDRESSES_DOMAIN": "portal.example.test",
	}))
	browser := tests.NewBrowser(t, client.Client)

	at := func(host string, headers map[string]string) *webtest.Response {
		browser.Host = host

		return browser.Send(http.MethodGet, "/api/v1/me", nil, headers)
	}
	refusedAs(t, schema, at("localhost", map[string]string{"Origin": "https://acme.portal.example.test"}), branding.PortalAddresses)
	refusedAs(t, schema, at("localhost", map[string]string{"Referer": "https://acme.portal.example.test/devices"}), branding.PortalAddresses)
	// The request came to an address: a name, a claimed domain, or a host the portal's
	// proxy passed on as one.
	refusedAs(t, schema, at("acme.portal.example.test", map[string]string{}), branding.PortalAddresses)
	refusedAs(t, schema, at("ACME.portal.example.test:8443", map[string]string{}), branding.PortalAddresses)
	refusedAs(t, schema, at("monitor.example.com", map[string]string{"X-Portal-Address": "monitor.example.com"}), branding.PortalAddresses)
	browser.Host = "localhost"

	// The platform's own names are not addresses.
	for _, origin := range []string{tests.Origin, "https://app.portal.example.test", "https://c-1.portal.example.test", "https://a.b.portal.example.test"} {
		if res := browser.Send(http.MethodGet, "/api/v1/me", nil, map[string]string{"Origin": origin}); res.Status != http.StatusUnauthorized {
			t.Fatalf("a request from %s answered %d: %s", origin, res.Status, res.Body)
		}
	}
}

// A body that is not JSON is no input at all, as the PHP application reads it.
func Test_v1_auth_login_ReadsABrokenBodyAsEmpty(t *testing.T) {
	client := tests.New(t)
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)

	res := browser.Send(http.MethodPost, login, json.RawMessage(`{"email": 7`), nil)

	tests.Matches(t, "login.empty", res)
}
