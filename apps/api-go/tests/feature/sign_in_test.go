package feature_test

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"app/tests"
)

// Signing in to another application with an account here (spec 052, ADR-079), as an
// OpenID Connect library does it: everything comes from the discovery document, the
// client id and the secret, and each answer is checked as such a library checks it.

const signInReturn = "https://shifts.example.com/oauth/callback"

// signInBuild offers sign-in applications and nothing else that uses the OAuth server.
func signInBuild(t *testing.T, more ...string) *laraveltest.Client {
	t.Helper()
	keys := oauthKeys(t)
	env := map[string]string{"IOT_SIGN_IN_APPLICATIONS_ENABLED": "true", "APP_URL": "https://api.example.com/", "PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public}
	for i := 0; i+1 < len(more); i += 2 {
		env[more[i]] = more[i+1]
	}

	return tests.NewWithEnv(t, env)
}

func acmeOf(t *testing.T, client *laraveltest.Client) string {
	t.Helper()

	return value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
}

type signInApp struct {
	UUID         string   `json:"uuid"`
	Name         string   `json:"name"`
	Issuer       string   `json:"issuer"`
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret"`
	Confidential bool     `json:"confidential"`
	RedirectURIs []string `json:"redirect_uris"`
	Enabled      bool     `json:"enabled"`
}

func browserOf(t *testing.T, client *laraveltest.Client, email string) *tests.Browser {
	t.Helper()
	browser := tests.NewBrowser(t, client.Client)
	if res := browser.SignIn(email); res.Status != http.StatusOK {
		t.Fatalf("%s is not signed in: %d %s", email, res.Status, res.Body)
	}

	return browser
}

// register makes an application of Acme's as its administrator.
func registerApp(t *testing.T, client *laraveltest.Client, confidential bool, returns ...string) signInApp {
	t.Helper()
	res := browserOf(t, client, "admin@example.test").Send(http.MethodPost, "/api/v1/organizations/"+acmeOf(t, client)+"/sign-in-applications",
		map[string]any{"name": "Shift log", "confidential": confidential, "redirect_uris": returns}, nil)
	if res.Status != http.StatusCreated {
		t.Fatalf("not registered: %d %s", res.Status, res.Body)
	}

	return dataOf[signInApp](t, res)
}

func dataOf[T any](t *testing.T, res *webtest.Response) T {
	t.Helper()
	var answer struct {
		Data T `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Body), &answer); err != nil {
		t.Fatalf("%v: %s", err, res.Body)
	}

	return answer.Data
}

// authorizeWith asks for a sign-in; a nil value takes a parameter away.
func authorizeWith(browser *tests.Browser, app signInApp, change map[string]string) *url.URL {
	asked := url.Values{"response_type": {"code"}, "client_id": {app.ClientID}, "redirect_uri": {app.RedirectURIs[0]},
		"scope": {"openid profile email"}, "state": {"st"}, "nonce": {"no"}}
	if !app.Confidential {
		asked.Set("code_challenge", consentChallenge)
		asked.Set("code_challenge_method", "S256")
	}
	for name, value := range change {
		if asked.Del(name); value != "" {
			asked.Set(name, value)
		}
	}
	res := browser.Send(http.MethodGet, "/oauth/authorize?"+asked.Encode(), nil, map[string]string{"Accept": "text/html"})
	to, _ := url.Parse(res.Header.Get("Location"))
	if res.Status != http.StatusFound || to == nil {
		return &url.URL{Path: strconv.Itoa(res.Status) + " " + res.Body}
	}

	return to
}

type waitingSignIn struct {
	AuthToken   string `json:"auth_token"`
	Application struct {
		Name         string  `json:"name"`
		Organization *string `json:"organization"`
	} `json:"application"`
	RedirectHost string   `json:"redirect_host"`
	Scopes       []string `json:"scopes"`
	Refusal      *string  `json:"refusal"`
	AgainURL     string   `json:"again_url"`
}

func waitingFor(t *testing.T, browser *tests.Browser) waitingSignIn {
	t.Helper()
	res := browser.Send(http.MethodGet, "/api/v1/sign-in-authorizations/current", nil, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("nothing waiting: %d %s", res.Status, res.Body)
	}

	return dataOf[waitingSignIn](t, res)
}

func answerSignIn(t *testing.T, browser *tests.Browser, verb string) *url.URL {
	t.Helper()
	res := browser.Send(http.MethodPost, "/api/v1/sign-in-authorizations/"+verb, map[string]string{"auth_token": waitingFor(t, browser).AuthToken}, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("%s: %d %s", verb, res.Status, res.Body)
	}
	to, err := url.Parse(dataOf[struct {
		RedirectTo string `json:"redirect_to"`
	}](t, res).RedirectTo)
	if err != nil {
		t.Fatal(err)
	}

	return to
}

type signInTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
}

// tokensFor asks the token endpoint as the application's own server does, with a form.
func tokensFor(t *testing.T, client *laraveltest.Client, app signInApp, fields map[string]string) (int, signInTokens) {
	t.Helper()
	form := url.Values{"client_id": {app.ClientID}}
	if app.Confidential {
		form.Set("client_secret", app.ClientSecret)
	}
	for name, value := range fields {
		form.Set(name, value)
	}
	res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/oauth/token", json.RawMessage(form.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	var answer signInTokens
	if err := json.Unmarshal([]byte(res.Body), &answer); err != nil {
		t.Fatalf("%v: %d %s", err, res.Status, res.Body)
	}

	return res.Status, answer
}

func redeemCode(t *testing.T, client *laraveltest.Client, app signInApp, to *url.URL) signInTokens {
	t.Helper()
	fields := map[string]string{"grant_type": "authorization_code", "code": to.Query().Get("code"), "redirect_uri": app.RedirectURIs[0]}
	if !app.Confidential {
		fields["code_verifier"] = consentVerifier
	}
	status, tokens := tokensFor(t, client, app, fields)
	if status != http.StatusOK {
		t.Fatalf("the code at %s is not redeemed: %d %v", to, status, tokens)
	}

	return tokens
}

func userInfo(t *testing.T, client *laraveltest.Client, method, token string) *webtest.Response {
	t.Helper()

	return tests.NewBrowser(t, client.Client).Send(method, "/oauth/userinfo", nil, map[string]string{"Authorization": "Bearer " + token})
}

// signInAs signs someone in to the application, approving it if it asks.
func signInAs(t *testing.T, client *laraveltest.Client, browser *tests.Browser, app signInApp) signInTokens {
	t.Helper()
	to := authorizeWith(browser, app, nil)
	if to.Host != "shifts.example.com" {
		to = answerSignIn(t, browser, "approve")
	}

	return redeemCode(t, client, app, to)
}

// identityIn checks an ID token against the published keys, and gives its claims.
func identityIn(t *testing.T, client *laraveltest.Client, token string) map[string]any {
	t.Helper()

	return signedAs(t, client, token, "JWT")
}

// signedAs checks what the platform signed, of the given type, against the published keys.
func signedAs(t *testing.T, client *laraveltest.Client, token, typ string) map[string]any {
	t.Helper()
	var set struct {
		Keys []struct{ Kty, Use, Alg, Kid, N, E string }
	}
	if err := json.Unmarshal([]byte(tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/oauth/jwks", nil, map[string]string{}).Body), &set); err != nil || len(set.Keys) != 1 {
		t.Fatalf("the key set: %v %v", err, set)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %q", token)
	}
	part := func(i int) (raw []byte) { raw, _ = base64.RawURLEncoding.DecodeString(parts[i]); return }
	var header struct{ Typ, Alg, Kid string }
	if err := json.Unmarshal(part(0), &header); err != nil || header.Alg != "RS256" || header.Typ != typ || header.Kid == "" || header.Kid != set.Keys[0].Kid {
		t.Fatalf("the header %+v is not of the key %+v", header, set.Keys[0])
	}
	n, _ := base64.RawURLEncoding.DecodeString(set.Keys[0].N)
	e, _ := base64.RawURLEncoding.DecodeString(set.Keys[0].E)
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}, crypto.SHA256, digest[:], part(2)); err != nil {
		t.Fatalf("the published key does not check it: %v", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(part(1), &claims); err != nil {
		t.Fatal(err)
	}

	return claims
}

func Test_sign_in_discovery(t *testing.T) {
	client := signInBuild(t)
	res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/.well-known/openid-configuration", nil, map[string]string{"Host": "elsewhere.example.net", "Origin": "https://spa.example.com"})
	var document map[string]any
	if err := json.Unmarshal([]byte(res.Body), &document); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"issuer": "https://api.example.com", "authorization_endpoint": "https://api.example.com/oauth/authorize",
		"token_endpoint": "https://api.example.com/oauth/token", "userinfo_endpoint": "https://api.example.com/oauth/userinfo", "jwks_uri": "https://api.example.com/oauth/jwks"} {
		if document[name] != want {
			t.Errorf("%s is %v, not %s whatever host is asked", name, document[name], want)
		}
	}
}

func Test_sign_in_keys_and_cross_origin(t *testing.T) {
	client := signInBuild(t)
	browser := tests.NewBrowser(t, client.Client)
	for path, method := range map[string]string{"/.well-known/openid-configuration": http.MethodGet, "/oauth/jwks": http.MethodGet, "/oauth/token": http.MethodPost, "/oauth/userinfo": http.MethodGet} {
		for _, send := range []string{method, http.MethodOptions} {
			res := browser.Send(send, path, nil, map[string]string{"Origin": "https://spa.example.com", "Access-Control-Request-Method": method, "Access-Control-Request-Headers": "authorization"})
			if res.Header.Get("Access-Control-Allow-Origin") != "*" || res.Header.Get("Access-Control-Allow-Credentials") != "" {
				t.Errorf("%s %s: origin %q, credentials %q", send, path, res.Header.Get("Access-Control-Allow-Origin"), res.Header.Get("Access-Control-Allow-Credentials"))
			}
			if send == http.MethodOptions && res.Status != http.StatusNoContent {
				t.Errorf("a preflight of %s: %d", path, res.Status)
			}
		}
	}
	if strings.Contains(browser.Send(http.MethodGet, "/oauth/jwks", nil, map[string]string{}).Body, `"d"`) {
		t.Error("the key set holds the private key")
	}
}

func Test_v1_signInApplication_index_store(t *testing.T) {
	client := signInBuild(t)
	path := "/api/v1/organizations/" + acmeOf(t, client) + "/sign-in-applications"
	admin := browserOf(t, client, "admin@example.test")
	server := registerApp(t, client, true, signInReturn)
	if len(server.ClientSecret) != 40 || !server.Enabled || server.Issuer != "https://api.example.com" {
		t.Errorf("registered %+v", server)
	}
	if held := value[string](t, client, `select secret from public.oauth_clients where id = ?`, server.ClientID); strings.Contains(held, server.ClientSecret) {
		t.Error("the secret is kept as it is")
	}
	page := registerApp(t, client, false, "http://127.0.0.1/callback", "https://app.example.com/")
	if page.ClientSecret != "" || page.Confidential {
		t.Errorf("a browser application was given a secret: %+v", page)
	}

	listed := admin.Send(http.MethodGet, path, nil, nil)
	if apps := dataOf[[]signInApp](t, listed); len(apps) != 2 || strings.Contains(listed.Body, "client_secret") || !slices.Equal(apps[1].RedirectURIs, page.RedirectURIs) && !slices.Equal(apps[0].RedirectURIs, page.RedirectURIs) {
		t.Errorf("listed %s", listed.Body)
	}
	if entry := value[string](t, client, `select properties::text from public.activity_log where event = 'sign_in_application.created' order by id limit 1`); strings.Contains(entry, server.ClientSecret) || !strings.Contains(entry, "Shift log") {
		t.Errorf("the activity log has %s", entry)
	}

	for field, body := range map[string]map[string]any{
		"name":            {"name": strings.Repeat("a", 101), "confidential": true, "redirect_uris": []string{signInReturn}},
		"confidential":    {"name": "A", "redirect_uris": []string{signInReturn}},
		"redirect_uris":   {"name": "A", "confidential": true, "redirect_uris": []string{}},
		"redirect_uris.0": {"name": "A", "confidential": true, "redirect_uris": []string{"http://shifts.example.com/callback"}},
	} {
		if res := admin.Send(http.MethodPost, path, body, nil); res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, `"`+field+`"`) {
			t.Errorf("%s: %d %s", field, res.Status, res.Body)
		}
	}
	exec(t, client, `with made as (insert into public.oauth_clients (id, name, redirect_uris, grant_types, revoked) select gen_random_uuid(), 'x', '[]', '[]', false from generate_series(1, 48) returning id)
		insert into public.sign_in_applications (uuid, organization_id, name, oauth_client_id, created_at, updated_at)
		select gen_random_uuid(), (select id from public.organizations where slug = 'acme-manufacturing'), 'x', id, now(), now() from made`)
	if res := admin.Send(http.MethodPost, path, map[string]any{"name": "One more", "confidential": true, "redirect_uris": []string{signInReturn}}, nil); res.Status != http.StatusUnprocessableEntity {
		t.Errorf("the 51st: %d %s", res.Status, res.Body)
	}

	viewer := browserOf(t, client, "viewer@example.test")
	guest := tests.NewBrowser(t, client.Client)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if res := viewer.Send(method, path, nil, nil); res.Status != http.StatusForbidden {
			t.Errorf("%s by a viewer: %d", method, res.Status)
		}
		if res := guest.Send(method, path, nil, nil); res.Status != http.StatusUnauthorized && res.Status != 419 {
			t.Errorf("%s by nobody: %d", method, res.Status)
		}
	}
}

func Test_v1_signInAuthorization_a_server_application(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	viewer := browserOf(t, client, "viewer@example.test")
	id := value[int64](t, client, `select id from public.users where email = 'viewer@example.test'`)

	if to := authorizeWith(viewer, app, nil); to.Host != "localhost:5173" || to.Path != "/authorize" || to.RawQuery != "" {
		t.Fatalf("a first sign-in goes to %s", to)
	}
	waiting := waitingFor(t, viewer)
	if waiting.Application.Name != "Shift log" || waiting.Application.Organization == nil || waiting.RedirectHost != "shifts.example.com" || waiting.Refusal != nil ||
		!slices.Equal(waiting.Scopes, []string{"openid", "profile", "email"}) {
		t.Errorf("the page is told %+v", waiting)
	}
	to := answerSignIn(t, viewer, "approve")
	if to.Host != "shifts.example.com" || to.Path != "/oauth/callback" || to.Query().Get("state") != "st" {
		t.Fatalf("sent back to %s", to)
	}
	if res := viewer.Send(http.MethodGet, "/api/v1/sign-in-authorizations/current", nil, nil); res.Status != http.StatusNotFound {
		t.Errorf("the request is still waiting: %d", res.Status)
	}
	tokens := redeemCode(t, client, app, to)
	if tokens.Scope != "openid profile email" || tokens.RefreshToken == "" {
		t.Errorf("the tokens %+v", tokens)
	}
	claims := identityIn(t, client, tokens.IDToken)
	now := client.Now().Unix()
	for name, want := range map[string]any{"iss": "https://api.example.com", "sub": strconv.FormatInt(id, 10), "aud": app.ClientID, "nonce": "no",
		"email": "viewer@example.test", "email_verified": value[bool](t, client, `select email_verified_at is not null from public.users where id = ?`, id),
		"name": value[string](t, client, `select name from public.users where id = ?`, id)} {
		if claims[name] != want {
			t.Errorf("%s is %v, not %v", name, claims[name], want)
		}
	}
	for name, off := range map[string]int64{"iat": 0, "auth_time": 0, "exp": 3600} {
		if at := int64(number(claims[name])); at < now+off-60 || at > now+off+60 {
			t.Errorf("%s is %d, now is %d", name, at, now)
		}
	}
	if _, has := claims["jti"]; has || claims["sid"] == nil {
		t.Errorf("the claims %v", claims)
	}

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		res := userInfo(t, client, method, tokens.AccessToken)
		if res.Status != http.StatusOK || !strings.Contains(res.Body, `"sub":"`+strconv.FormatInt(id, 10)+`"`) || !strings.Contains(res.Body, "viewer@example.test") {
			t.Errorf("%s identity: %d %s", method, res.Status, res.Body)
		}
	}
	// Neither token opens anything else, and an ID token is no access token.
	for _, token := range []string{tokens.AccessToken, tokens.IDToken} {
		for _, path := range []string{"/api/v1/me", "/api/v1/organizations/" + acmeOf(t, client) + "/devices", "/api/integration/v1/organizations/" + acmeOf(t, client) + "/devices"} {
			if res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, path, nil, map[string]string{"Authorization": "Bearer " + token}); res.Status != http.StatusUnauthorized {
				t.Errorf("%s with a sign-in's token: %d", path, res.Status)
			}
		}
	}
	if res := userInfo(t, client, http.MethodGet, tokens.IDToken); res.Status != http.StatusUnauthorized || !strings.Contains(res.Header.Get("WWW-Authenticate"), `error="invalid_token"`) {
		t.Errorf("identity for an ID token: %d %q", res.Status, res.Header.Get("WWW-Authenticate"))
	}

	// Renewal gives another ID token of the same sign-in, without the nonce.
	status, renewed := tokensFor(t, client, app, map[string]string{"grant_type": "refresh_token", "refresh_token": tokens.RefreshToken})
	if status != http.StatusOK {
		t.Fatalf("not renewed: %d %v", status, renewed)
	}
	again := identityIn(t, client, renewed.IDToken)
	if _, has := again["nonce"]; has || again["sid"] != claims["sid"] || again["auth_time"] != claims["auth_time"] || again["sub"] != claims["sub"] {
		t.Errorf("renewed %v, first %v", again, claims)
	}

	// The next one needs no page, and is the same sign-in.
	if to = authorizeWith(viewer, app, nil); to.Host != "shifts.example.com" {
		t.Fatalf("an approved application is sent to %s", to)
	}
	if third := identityIn(t, client, redeemCode(t, client, app, to).IDToken); third["sid"] != claims["sid"] {
		t.Errorf("another sign-in %v", third)
	}
	if sessions := value[int](t, client, `select count(*) from public.sign_in_sessions`); sessions != 1 {
		t.Errorf("%d sign-ins", sessions)
	}
	for action, want := range map[string]int{"sign_in.approved": 1, "sign_in.signed_in": 1, "sign_in.refused": 0} {
		if got := value[int](t, client, `select count(*) from public.activity_log where event = ? and causer_id = ?`, action, id); got != want {
			t.Errorf("%s is in the activity log %d times, not %d", action, got, want)
		}
	}
}

// The secret in the header, as many libraries send it: some encode it first ("-" as "%2D").
func Test_sign_in_secret_in_the_header(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	viewer := browserOf(t, client, "viewer@example.test")
	token := func(user, secret, code string) *webtest.Response {
		form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {signInReturn}}
		return tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/oauth/token", json.RawMessage(form.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded",
			"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+secret))})
	}
	authorizeWith(viewer, app, nil)
	code := answerSignIn(t, viewer, "approve").Query().Get("code")
	if res := token(app.ClientID, "%zz"+app.ClientSecret, code); res.Status != http.StatusUnauthorized {
		t.Errorf("another secret: %d %s", res.Status, res.Body)
	}
	for _, user := range []string{app.ClientID, strings.ReplaceAll(app.ClientID, "-", "%2D")} {
		if res := token(user, app.ClientSecret, code); res.Status != http.StatusOK {
			t.Errorf("%s: %d %s", user, res.Status, res.Body)
		}
		code = authorizeWith(viewer, app, nil).Query().Get("code")
	}
}

func Test_v1_signInAuthorization_a_browser_application(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, false, signInReturn)
	viewer := browserOf(t, client, "viewer@example.test")
	if to := authorizeWith(viewer, app, map[string]string{"code_challenge": "", "code_challenge_method": ""}); to.Host != "shifts.example.com" || to.Query().Get("error") != "invalid_request" {
		t.Errorf("without PKCE: %s", to)
	}
	if to := authorizeWith(viewer, app, map[string]string{"code_challenge_method": "plain"}); to.Query().Get("error") != "invalid_request" {
		t.Errorf("with plain PKCE: %s", to)
	}
	authorizeWith(viewer, app, map[string]string{"scope": "openid"})
	to := answerSignIn(t, viewer, "approve")
	fields := map[string]string{"grant_type": "authorization_code", "code": to.Query().Get("code"), "redirect_uri": signInReturn}
	if status, answer := tokensFor(t, client, app, fields); status != http.StatusBadRequest {
		t.Errorf("a code without its verifier: %d %v", status, answer)
	}
	tokens := redeemCode(t, client, app, to)
	claims := identityIn(t, client, tokens.IDToken)
	if claims["email"] != nil || claims["name"] != nil || claims["email_verified"] != nil {
		t.Errorf("openid alone says %v", claims)
	}
	if res := userInfo(t, client, http.MethodGet, tokens.AccessToken); strings.Contains(res.Body, "email") || strings.Contains(res.Body, "name") {
		t.Errorf("openid alone says %s", res.Body)
	}
	// Asking for more asks the person.
	if to := authorizeWith(viewer, app, nil); to.Path != "/authorize" || to.Host != "localhost:5173" {
		t.Errorf("asking for more goes to %s", to)
	}
	answerSignIn(t, viewer, "approve")
	if to := authorizeWith(viewer, app, map[string]string{"scope": "openid"}); to.Host != "shifts.example.com" {
		t.Errorf("asking for less goes to %s", to)
	}
	if held := value[int](t, client, `select count(*) from public.sign_in_approvals`); held != 1 {
		t.Errorf("%d approvals", held)
	}
}

// OpenID Connect has the authorization endpoint take a form too. It comes from the
// application's site without the cookie, so the browser asks again with the same words.
func Test_sign_in_asked_with_a_form(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	viewer := browserOf(t, client, "viewer@example.test")
	form := url.Values{"response_type": {"code"}, "client_id": {app.ClientID}, "redirect_uri": {signInReturn}, "scope": {"openid email"}, "state": {"a b&c"}, "nonce": {"no"}, "client_secret": {"hidden"}}
	post := func(browser *tests.Browser) *url.URL {
		t.Helper()
		// The test's browser follows the 303, as a real one does.
		res := browser.Send(http.MethodPost, "/oauth/authorize", json.RawMessage(form.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Accept": "text/html"})
		to, err := url.Parse(res.Header.Get("Location"))
		if res.Status != http.StatusFound || err != nil {
			t.Fatalf("a form: %d %s", res.Status, res.Body)
		}

		return to
	}
	again, err := url.Parse(post(tests.NewBrowser(t, client.Client)).Query().Get("return"))
	form.Del("client_secret")
	if err != nil || again.Path != "/oauth/authorize" || again.Query().Encode() != form.Encode() {
		t.Errorf("signed out, it comes back to %s", again)
	}
	if to := post(viewer); to.Path != "/authorize" || to.Query().Has("return") {
		t.Fatalf("signed in, it goes to %s", to)
	}
	back := answerSignIn(t, viewer, "approve")
	if tokens := redeemCode(t, client, app, back); back.Query().Get("state") != "a b&c" || identityIn(t, client, tokens.IDToken)["nonce"] != "no" {
		t.Errorf("back at %s", back)
	}
}

func Test_v1_signInAuthorization_each_answer(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn, "http://127.0.0.1/cb")
	viewer, guest := browserOf(t, client, "viewer@example.test"), tests.NewBrowser(t, client.Client)

	page := func(what string, to *url.URL, path string, query url.Values) {
		t.Helper()
		if to.Host != "localhost:5173" || to.Path != path || to.RawQuery != query.Encode() {
			t.Errorf("%s goes to %s", what, to)
		}
	}
	for what, change := range map[string]map[string]string{"unregistered": {"redirect_uri": "https://evil.example.net/"}, "longer": {"redirect_uri": signInReturn + "/x"}, "missing": {"redirect_uri": ""}} {
		page(what, authorizeWith(viewer, app, change), "/authorize", url.Values{"problem": {"return_address"}})
	}
	page("unknown", authorizeWith(viewer, signInApp{ClientID: "00000000-0000-4000-8000-00000000dead", Confidential: true, RedirectURIs: []string{signInReturn}}, nil),
		"/authorize", url.Values{"problem": {"unknown_application"}})
	if to := authorizeWith(viewer, app, map[string]string{"redirect_uri": "http://127.0.0.1:41234/cb", "prompt": "none"}); to.Host != "127.0.0.1:41234" {
		t.Errorf("a loopback address on another port: %s", to)
	}

	for what, c := range map[string]struct {
		browser *tests.Browser
		change  map[string]string
		want    string
	}{
		"no openid scope":          {viewer, map[string]string{"scope": "profile mcp:use"}, "invalid_scope"},
		"another response type":    {viewer, map[string]string{"response_type": "token"}, "unsupported_response_type"},
		"another response mode":    {viewer, map[string]string{"response_mode": "fragment"}, "invalid_request"},
		"a request object":         {viewer, map[string]string{"request": "e30.e30."}, "request_not_supported"},
		"a request address":        {viewer, map[string]string{"request_uri": "https://x.example.com/"}, "request_uri_not_supported"},
		"max_age that is no age":   {viewer, map[string]string{"max_age": "-1"}, "invalid_request"},
		"silent, nobody signed in": {guest, map[string]string{"prompt": "none"}, "login_required"},
		"silent, not approved":     {viewer, map[string]string{"prompt": "none"}, "consent_required"},
	} {
		if to := authorizeWith(c.browser, app, c.change); to.Host != "shifts.example.com" || to.Query().Get("error") != c.want || to.Query().Get("state") != "st" || to.Query().Has("code") {
			t.Errorf("%s: %s", what, to)
		}
	}

	to := authorizeWith(guest, app, nil)
	if back, err := url.Parse(to.Query().Get("return")); to.Path != "/authorize" || err != nil || back.Path != "/oauth/authorize" || back.Query().Get("client_id") != app.ClientID {
		t.Errorf("somebody not signed in goes to %s", to)
	}

	authorizeWith(viewer, app, nil)
	if to := answerSignIn(t, viewer, "deny"); to.Host != "shifts.example.com" || to.Query().Get("error") != "access_denied" || to.Query().Get("state") != "st" {
		t.Errorf("denied: %s", to)
	}
	// Unknown scopes are ignored.
	authorizeWith(viewer, app, map[string]string{"scope": "openid offline_access groups *"})
	if waiting := waitingFor(t, viewer); !slices.Equal(waiting.Scopes, []string{"openid"}) {
		t.Errorf("scopes %v", waiting.Scopes)
	}
	answerSignIn(t, viewer, "approve")
	if to := authorizeWith(viewer, app, map[string]string{"scope": "openid", "prompt": "none"}); to.Host != "shifts.example.com" || to.Query().Get("code") == "" {
		t.Errorf("silent, approved: %s", to)
	}
	for _, prompt := range []string{"consent", "select_account"} {
		page(prompt, authorizeWith(viewer, app, map[string]string{"scope": "openid", "prompt": prompt}), "/authorize", url.Values{})
	}

	for name, body := range map[string]map[string]string{"approve": {}, "deny": {}} {
		if res := viewer.Send(http.MethodPost, "/api/v1/sign-in-authorizations/"+name, body, nil); res.Status != http.StatusUnprocessableEntity {
			t.Errorf("%s with no token: %d", name, res.Status)
		}
		authorizeWith(viewer, app, map[string]string{"prompt": "consent"})
		if res := viewer.Send(http.MethodPost, "/api/v1/sign-in-authorizations/"+name, map[string]string{"auth_token": "another"}, nil); res.Status != http.StatusConflict {
			t.Errorf("%s with another's token: %d", name, res.Status)
		}
		if res := viewer.Send(http.MethodPost, "/api/v1/sign-in-authorizations/"+name, map[string]string{"auth_token": "another"}, nil); res.Status != http.StatusNotFound {
			t.Errorf("%s with nothing waiting: %d", name, res.Status)
		}
	}
	if res := guest.Send(http.MethodGet, "/api/v1/sign-in-authorizations/current", nil, nil); res.Status != http.StatusUnauthorized {
		t.Errorf("current of nobody: %d", res.Status)
	}
}

func Test_sign_in_again_when_asked(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	viewer := browserOf(t, client, "viewer@example.test")
	first := identityIn(t, client, signInAs(t, client, viewer, app).IDToken)
	client.Travel(10 * time.Minute)

	if to := authorizeWith(viewer, app, map[string]string{"max_age": "3600"}); to.Host != "shifts.example.com" {
		t.Errorf("within max_age: %s", to)
	}
	if to := authorizeWith(viewer, app, map[string]string{"max_age": "60", "prompt": "none"}); to.Query().Get("error") != "login_required" {
		t.Errorf("silent, past max_age: %s", to)
	}
	for _, change := range []map[string]string{{"max_age": "60"}, {"prompt": "login"}, {"max_age": "0"}} {
		for range 2 { // Coming back without having done it is asked again.
			if to := authorizeWith(viewer, app, change); to.Path != "/authorize" || to.Query().Get("again") != "1" || !strings.Contains(to.Query().Get("return"), "/oauth/authorize?") {
				t.Errorf("%v: %s", change, to)
			}
		}
		client.Travel(time.Minute)
		if res := viewer.Send(http.MethodPost, "/api/v1/auth/confirm-password", map[string]string{"password": tests.CastPassword}, nil); res.Status != http.StatusNoContent {
			t.Fatalf("not confirmed: %d %s", res.Status, res.Body)
		}
		client.Travel(5 * time.Second)
		to := authorizeWith(viewer, app, change)
		if to.Host != "shifts.example.com" {
			t.Fatalf("%v, having done it: %s", change, to)
		}
		claims := identityIn(t, client, redeemCode(t, client, app, to).IDToken)
		if number(claims["auth_time"]) <= number(first["auth_time"]) || claims["sid"] == first["sid"] {
			t.Errorf("%v: auth_time and sid are still the first sign-in's: %v", change, claims)
		}
		client.Travel(10 * time.Minute)
	}
	if to := authorizeWith(viewer, app, map[string]string{"prompt": "login"}); to.Query().Get("again") != "1" {
		t.Errorf("a later prompt=login is taken for the one that was answered: %s", to)
	}
}

func Test_sign_in_admits_members_only(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	acme := value[int64](t, client, `select id from public.organizations where slug = 'acme-manufacturing'`)
	outsider := value[string](t, client, `select email from public.users u where not is_super_admin and password is not null and two_factor_secret is null
		and exists (select 1 from public.organization_user m where m.user_id = u.id)
		and not exists (select 1 from public.organization_user m where m.user_id = u.id and m.organization_id = ?)
		and not exists (select 1 from public.organization_user m join public.organizations o on o.id = m.organization_id where m.user_id = u.id and o.two_step_required) order by id limit 1`, acme)
	for _, email := range []string{outsider, "manager@example.test"} {
		var browser *tests.Browser
		if email == outsider {
			browser = browserOf(t, client, email)
		} else {
			// A super administrator has no way in either.
			exec(t, client, `update public.users set is_super_admin = true where email = ?`, email)
			browser = managerIn(t, client)
		}
		if to := authorizeWith(browser, app, map[string]string{"prompt": "none"}); to.Query().Get("error") != "access_denied" {
			t.Errorf("%s, silently: %s", email, to)
		}
		if to := authorizeWith(browser, app, nil); to.Path != "/authorize" || to.Host != "localhost:5173" {
			t.Fatalf("%s goes to %s", email, to)
		}
		waiting := waitingFor(t, browser)
		if waiting.Refusal == nil || *waiting.Refusal != "not_member" {
			t.Errorf("%s is told %+v", email, waiting)
		}
		if res := browser.Send(http.MethodPost, "/api/v1/sign-in-authorizations/approve", map[string]string{"auth_token": waiting.AuthToken}, nil); res.Status != http.StatusForbidden {
			t.Errorf("%s approved: %d %s", email, res.Status, res.Body)
		}
		authorizeWith(browser, app, nil)
		if to := answerSignIn(t, browser, "deny"); to.Query().Get("error") != "access_denied" {
			t.Errorf("%s goes back with %s", email, to)
		}
	}
	if issued := value[int](t, client, `select (select count(*) from public.oauth_auth_codes where client_id = ?) + (select count(*) from public.sign_in_approvals) + (select count(*) from public.sign_in_sessions)`, app.ClientID); issued != 0 {
		t.Errorf("%d codes, approvals and sign-ins were made", issued)
	}
	if refused := value[int](t, client, `select count(*) from public.activity_log where event = 'sign_in.refused' and organization_id = ?`, acme); refused == 0 {
		t.Error("no refusal is in the activity log")
	}
}

// Every way a sign-in can stop being good stops renewal and identity on the next request.
func Test_sign_in_is_checked_afresh(t *testing.T) {
	for what, change := range map[string]string{
		"the person left":           `delete from public.organization_user where user_id = (select id from public.users where email = 'viewer@example.test')`,
		"the application is off":    `update public.sign_in_applications set disabled_at = now()`,
		"the client is revoked":     `update public.oauth_clients set revoked = true where id in (select oauth_client_id from public.sign_in_applications)`,
		"the organization is gone":  `update public.organizations set deleted_at = now() where slug = 'acme-manufacturing'`,
		"the approval was taken":    `update public.sign_in_approvals set revoked_at = now(), revoked_reason = 'disconnected'`,
		"the approval went unused":  `update public.sign_in_approvals set last_used_at = now() - interval '91 days'`,
		"the sign-in ended, tokens": `with ended as (update public.sign_in_sessions set ended_at = now(), ended_reason = 'signed_out') update public.oauth_access_tokens set revoked = true`,
	} {
		t.Run(what, func(t *testing.T) {
			client := signInBuild(t)
			app := registerApp(t, client, true, signInReturn)
			viewer := browserOf(t, client, "viewer@example.test")
			tokens := signInAs(t, client, viewer, app)
			code := authorizeWith(viewer, app, nil).Query().Get("code")
			if res := userInfo(t, client, http.MethodGet, tokens.AccessToken); code == "" || res.Status != http.StatusOK {
				t.Fatalf("before: %q %d", code, res.Status)
			}
			exec(t, client, change)
			if res := userInfo(t, client, http.MethodGet, tokens.AccessToken); res.Status != http.StatusUnauthorized {
				t.Errorf("identity: %d %s", res.Status, res.Body)
			}
			if status, answer := tokensFor(t, client, app, map[string]string{"grant_type": "refresh_token", "refresh_token": tokens.RefreshToken}); status < 400 || answer.IDToken != "" {
				t.Errorf("renewal: %d %v", status, answer)
			}
			if status, answer := tokensFor(t, client, app, map[string]string{"grant_type": "authorization_code", "code": code, "redirect_uri": signInReturn}); status < 400 || answer.IDToken != "" {
				t.Errorf("a code from before: %d %v", status, answer)
			}
		})
	}
}

func Test_sign_in_code_offered_twice_takes_the_tokens(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	viewer := browserOf(t, client, "viewer@example.test")
	signInAs(t, client, viewer, app)
	to := authorizeWith(viewer, app, nil)
	tokens := redeemCode(t, client, app, to)
	again := map[string]string{"grant_type": "authorization_code", "code": to.Query().Get("code"), "redirect_uri": signInReturn}

	// Somebody without the application's secret changes nothing by offering it.
	stranger := app
	stranger.ClientSecret = "wrong"
	if status, _ := tokensFor(t, client, stranger, again); status != http.StatusUnauthorized {
		t.Errorf("a wrong secret: %d", status)
	}
	if res := userInfo(t, client, http.MethodGet, tokens.AccessToken); res.Status != http.StatusOK {
		t.Fatalf("a stranger took the tokens: %d", res.Status)
	}
	if status, answer := tokensFor(t, client, app, again); status != http.StatusBadRequest || answer.Error != "invalid_grant" {
		t.Errorf("a used code: %d %v", status, answer)
	}
	if res := userInfo(t, client, http.MethodGet, tokens.AccessToken); res.Status != http.StatusUnauthorized {
		t.Errorf("identity after it: %d", res.Status)
	}
	if status, _ := tokensFor(t, client, app, map[string]string{"grant_type": "refresh_token", "refresh_token": tokens.RefreshToken}); status != http.StatusBadRequest {
		t.Errorf("renewal after it: %d", status)
	}
	if status, answer := tokensFor(t, client, app, map[string]string{"grant_type": "client_credentials"}); status != http.StatusBadRequest || answer.Error != "unauthorized_client" {
		t.Errorf("a token of its own: %d %v", status, answer)
	}
}

func Test_sign_in_is_refused_while_impersonating(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	// Mona is made a super administrator for this; her second step is done.
	exec(t, client, `update public.users set is_super_admin = true where email = 'manager@example.test'`)
	owner := managerIn(t, client)
	person := value[int64](t, client, `select id from public.users where email = 'viewer@example.test'`)
	if res := owner.Send(http.MethodPost, "/api/v1/admin/users/"+strconv.FormatInt(person, 10)+"/impersonation", map[string]any{}, nil); res.Status != http.StatusNoContent {
		t.Fatalf("not impersonating: %d %s", res.Status, res.Body)
	}
	if to := authorizeWith(owner, app, nil); !strings.HasPrefix(to.Path, "403 ") {
		t.Errorf("starting a sign-in: %s", to)
	}
	for method, path := range map[string]string{http.MethodGet: "current", http.MethodPost: "approve"} {
		if res := owner.Send(method, "/api/v1/sign-in-authorizations/"+path, map[string]string{"auth_token": "x"}, nil); res.Status != http.StatusForbidden {
			t.Errorf("%s: %d", path, res.Status)
		}
	}
}

func Test_sign_in_switched_off(t *testing.T) {
	client := signInBuild(t, "IOT_SIGN_IN_APPLICATIONS_ENABLED", "false", "IOT_AGENTS_ENABLED", "true")
	const oauthClient = "00000000-0000-4000-8000-00000000ac21"
	exec(t, client, recordedSQL(t, "consent.setup"))
	asSignIn(t, client, oauthClient)
	browser := browserOf(t, client, "admin@example.test")
	for path, method := range map[string]string{"/.well-known/openid-configuration": http.MethodGet, "/oauth/jwks": http.MethodGet, "/oauth/userinfo": http.MethodGet,
		"/oauth/authorize?response_type=code&scope=openid&client_id=" + oauthClient: http.MethodGet,
		"/api/v1/organizations/" + acmeOf(t, client) + "/sign-in-applications":      http.MethodGet,
		"/api/v1/organizations/" + acmeOf(t, client) + "/sign-in-applications?":     http.MethodPost,
		"/api/v1/sign-in-authorizations/current":                                    http.MethodGet,
		"/api/v1/sign-in-authorizations/approve":                                    http.MethodPost,
		"/api/v1/sign-in-authorizations/deny":                                       http.MethodPost,
	} {
		if res := browser.Send(method, path, nil, nil); res.Status != http.StatusNotFound {
			t.Errorf("%s %s: %d %s", method, path, res.Status, res.Body)
		}
	}
	if res := browser.Send(http.MethodPost, "/oauth/token", map[string]string{"client_id": oauthClient, "grant_type": "refresh_token"}, map[string]string{}); res.Status != http.StatusNotFound {
		t.Errorf("a token: %d %s", res.Status, res.Body)
	}
	if res := browser.Send(http.MethodPost, "/oauth/authorize", nil, nil); res.Status != http.StatusNotFound {
		t.Errorf("a form: %d %s", res.Status, res.Body)
	}
	if res := browser.Send(http.MethodGet, "/oauth/jwks", nil, map[string]string{"Origin": "https://spa.example.com"}); res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Error("cross-origin headers while off")
	}
}

// With only sign-in applications on, agents and partner applications find what they
// found before: nothing.
func Test_sign_in_alone_offers_nothing_to_agents(t *testing.T) {
	client := signInBuild(t)
	const agent = "00000000-0000-4000-8000-00000000ac21"
	exec(t, client, recordedSQL(t, "consent.setup"))
	browser := browserOf(t, client, "admin@example.test")
	for path, method := range map[string]string{"/oauth/authorize?response_type=code&client_id=" + agent: http.MethodGet,
		"/.well-known/oauth-authorization-server": http.MethodGet, "/oauth/register": http.MethodPost, "/mcp": http.MethodPost, "/api/v1/agent-authorizations/current": http.MethodGet} {
		if res := browser.Send(method, path, map[string]string{"client_id": agent, "grant_type": "authorization_code"}, nil); res.Status != http.StatusNotFound {
			t.Errorf("%s: %d %s", path, res.Status, res.Body)
		}
	}
	if res := browser.Send(http.MethodPost, "/oauth/token", map[string]string{"client_id": agent, "grant_type": "authorization_code"}, nil); res.Status != http.StatusUnauthorized || !strings.Contains(res.Body, "invalid_client") {
		t.Errorf("a token: %d %s", res.Status, res.Body)
	}
}

func Test_sign_in_token_limit_is_the_applications_own(t *testing.T) {
	client := signInBuild(t, "IOT_AGENTS_ENABLED", "true")
	app, other := registerApp(t, client, true, signInReturn), registerApp(t, client, true, signInReturn)
	browser := tests.NewBrowser(t, client.Client)
	send := func(id string) *webtest.Response {
		return browser.Send(http.MethodPost, "/oauth/token", map[string]string{"client_id": id, "client_secret": "x", "grant_type": "none"}, map[string]string{})
	}
	for i := range 300 {
		if res := send(app.ClientID); res.Status == http.StatusTooManyRequests {
			t.Fatalf("refused at %d", i+1)
		}
	}
	if res := send(app.ClientID); res.Status != http.StatusTooManyRequests {
		t.Errorf("the 301st: %d", res.Status)
	}
	if res := send(other.ClientID); res.Status == http.StatusTooManyRequests {
		t.Error("another application at the address is refused too")
	}
	for range 60 {
		send("00000000-0000-4000-8000-00000000dead")
	}
	if res := send("00000000-0000-4000-8000-00000000dead"); res.Status != http.StatusTooManyRequests {
		t.Errorf("the 61st of any other client: %d", res.Status)
	}
}

// A kept sign-in that brings a person back signed them in when it began.
func Test_sign_in_time_of_a_kept_sign_in(t *testing.T) {
	client := signInBuild(t)
	app := registerApp(t, client, true, signInReturn)
	viewer := tests.NewBrowser(t, client.Client)
	viewer.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	if res := viewer.Send(http.MethodPost, "/api/v1/auth/login", map[string]any{"email": "viewer@example.test", "password": tests.CastPassword, "remember": true}, nil); res.Status != http.StatusOK {
		t.Fatal(res.Body)
	}
	at := client.Now().Unix()
	client.Travel(72 * time.Hour)
	viewer.Hold("laravel-session", "")
	if res := viewer.Send(http.MethodGet, "/api/v1/me", nil, nil); res.Status != http.StatusOK {
		t.Fatalf("not resumed: %d %s", res.Status, res.Body)
	}
	claims := identityIn(t, client, signInAs(t, client, viewer, app).IDToken)
	if got := int64(number(claims["auth_time"])); got < at-60 || got > at+60 {
		t.Errorf("auth_time is %d; the person signed in at %d", got, at)
	}
	if kept := value[int](t, client, `select count(*) from public.sign_in_sessions where kept_sign_in_id is not null`); kept != 1 {
		t.Error("the sign-in does not name the kept one")
	}
}
