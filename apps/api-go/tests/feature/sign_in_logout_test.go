package feature_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"

	"app/domain/authentication"
	"app/domain/signin"
	"app/support/outbound"
	"app/tests"
)

const (
	signedOutReturn = "https://shifts.example.com/signed-out"
	noticeAt        = "https://shifts.example.com/oauth/notice"
)

// signingOut is a registered application with both sign-out addresses.
func signingOut(t *testing.T, client *laraveltest.Client) signInApp {
	t.Helper()
	res := browserOf(t, client, "admin@example.test").Send(http.MethodPost, signInAppsAt(t, client), map[string]any{"name": "Shift log", "confidential": true,
		"redirect_uris": []string{signInReturn}, "post_logout_redirect_uris": []string{signedOutReturn}, "backchannel_logout_uri": noticeAt}, nil)
	if res.Status != http.StatusCreated || !strings.Contains(res.Body, noticeAt) || !strings.Contains(res.Body, signedOutReturn) {
		t.Fatalf("not registered: %d %s", res.Status, res.Body)
	}

	return dataOf[signInApp](t, res)
}

func signOutWith(browser *tests.Browser, asked url.Values) (string, int) {
	res := browser.Send(http.MethodGet, "/oauth/logout?"+asked.Encode(), nil, map[string]string{"Accept": "text/html"})

	return res.Header.Get("Location"), res.Status
}

func stillIn(browser *tests.Browser) bool {
	return browser.Send(http.MethodGet, "/api/v1/me", nil, nil).Status == http.StatusOK
}

// renewed is whether the application can still renew the sign-in.
func renewed(t *testing.T, client *laraveltest.Client, app signInApp, held signInTokens) bool {
	t.Helper()
	status, _ := tokensFor(t, client, app, map[string]string{"grant_type": "refresh_token", "refresh_token": held.RefreshToken})

	return status == http.StatusOK
}

func Test_signIn_logout_with_a_hint(t *testing.T) {
	client := signInBuild(t)
	app := signingOut(t, client)
	viewer := browserOf(t, client, "viewer@example.test")
	held := signInAs(t, client, viewer, app)

	// Long after the ID token's hour, it still says whose sign-in this is.
	client.Travel(100 * time.Minute)
	if !stillIn(viewer) {
		t.Fatal("the session ended by itself")
	}
	to, status := signOutWith(viewer, url.Values{"id_token_hint": {held.IDToken}, "post_logout_redirect_uri": {signedOutReturn}, "state": {"s 1"}})
	if status != http.StatusFound || to != signedOutReturn+"?state=s+1" && to != signedOutReturn+"?state=s%201" {
		t.Fatalf("went to %d %s", status, to)
	}
	if stillIn(viewer) {
		t.Error("the session is still there")
	}
	if renewed(t, client, app, held) {
		t.Error("the sign-in is still renewed")
	}
	if got := value[string](t, client, `select ended_reason from public.sign_in_sessions`); got != "signed_out" {
		t.Errorf("ended because of %q", got)
	}
	// Signed out already, the person goes back all the same.
	if to, _ := signOutWith(viewer, url.Values{"id_token_hint": {held.IDToken}, "post_logout_redirect_uri": {signedOutReturn}}); to != signedOutReturn {
		t.Errorf("signed out already: %s", to)
	}
}

func Test_signIn_logout_asks_when_it_is_not_sure(t *testing.T) {
	client := signInBuild(t)
	app := signingOut(t, client)
	viewer := browserOf(t, client, "viewer@example.test")
	held := signInAs(t, client, viewer, app)
	operator := browserOf(t, client, "admin@example.test")
	parts := strings.Split(held.IDToken, ".")
	for name, asked := range map[string]url.Values{
		"no hint":                 {"post_logout_redirect_uri": {signedOutReturn}},
		"a hint nobody signed":    {"id_token_hint": {parts[0] + "." + parts[1] + "." + strings.Repeat("A", len(parts[2]))}},
		"an access token":         {"id_token_hint": {held.AccessToken}},
		"another application's":   {"id_token_hint": {held.IDToken}, "client_id": {"0f8e7d6c-5b4a-4c3d-9e2f-1a0b9c8d7e6f"}},
		"something else entirely": {"id_token_hint": {"nonsense"}},
	} {
		to, status := signOutWith(viewer, asked)
		at, _ := url.Parse(to)
		if status != http.StatusFound || at == nil || at.Path != "/sign-out" || !strings.Contains(at.Query().Get("return"), "/oauth/logout") {
			t.Errorf("%s: went to %d %s", name, status, to)
		}
	}
	// Somebody else's: the person signed in here is asked, and then goes back to the application.
	to, _ := signOutWith(operator, url.Values{"id_token_hint": {held.IDToken}, "post_logout_redirect_uri": {signedOutReturn}})
	at, _ := url.Parse(to)
	if at.Path != "/sign-out" || !stillIn(operator) || !stillIn(viewer) {
		t.Fatalf("somebody else's hint: %s", to)
	}
	again, err := url.Parse(at.Query().Get("return"))
	if err != nil {
		t.Fatal(err)
	}
	if res := operator.Send(http.MethodPost, "/api/v1/auth/logout", nil, nil); res.Status != http.StatusOK {
		t.Fatalf("signing out: %d", res.Status)
	}
	if to, _ := signOutWith(operator, again.Query()); to != signedOutReturn {
		t.Errorf("after agreeing: %s", to)
	}
	if !renewed(t, client, app, held) {
		t.Error("somebody else's sign-out ended the sign-in")
	}
}

func Test_signIn_logout_returns_only_to_what_is_registered(t *testing.T) {
	client := signInBuild(t)
	app := signingOut(t, client)
	viewer := browserOf(t, client, "viewer@example.test")
	held := signInAs(t, client, viewer, app)
	for _, address := range []string{"https://evil.example.net/", signInReturn, signedOutReturn + "/more", "javascript:alert(1)", ""} {
		to, status := signOutWith(tests.NewBrowser(t, client.Client), url.Values{"id_token_hint": {held.IDToken}, "post_logout_redirect_uri": {address}})
		if at, _ := url.Parse(to); status != http.StatusFound || at == nil || at.Path != "/" || at.Host == "evil.example.net" || at.Host == "shifts.example.com" {
			t.Errorf("%q: went to %d %s", address, status, to)
		}
	}
	// A form is sent from the application's site without the cookie, so it is asked again.
	form := url.Values{"id_token_hint": {held.IDToken}, "post_logout_redirect_uri": {signedOutReturn}, "state": {"st"}, "other": {"x"}}
	res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/oauth/logout", json.RawMessage(form.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if to := res.Header.Get("Location"); to != signedOutReturn+"?state=st" {
		t.Errorf("posted by nobody signed in: %d %s", res.Status, to)
	}
	res = viewer.Send(http.MethodPost, "/oauth/logout", json.RawMessage(form.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if to := res.Header.Get("Location"); to != signedOutReturn+"?state=st" || stillIn(viewer) {
		t.Errorf("posted: %d %s", res.Status, to)
	}
}

func Test_signIn_logout_is_not_there_while_switched_off(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if res := browser.Send(method, "/oauth/logout", nil, nil); res.Status != http.StatusNotFound {
			t.Errorf("%s: %d %s", method, res.Status, res.Body)
		}
	}
}

// Signing out in one browser leaves the person's others alone; a password change
// elsewhere, and being told to start over, do not.
func Test_signIn_ends_with_the_browser_it_was_made_in(t *testing.T) {
	client := signInBuild(t)
	app := signingOut(t, client)
	first, second := browserOf(t, client, "viewer@example.test"), browserOf(t, client, "viewer@example.test")
	one, two := signInAs(t, client, first, app), signInAs(t, client, second, app)
	if res := first.Send(http.MethodPost, "/api/v1/auth/logout", nil, nil); res.Status != http.StatusOK {
		t.Fatalf("signing out: %d %s", res.Status, res.Body)
	}
	if renewed(t, client, app, one) {
		t.Error("the sign-in of the browser that signed out is renewed")
	}
	if !renewed(t, client, app, two) {
		t.Error("the other browser's sign-in ended")
	}
	if got := value[string](t, client, `select count(*) || ' ' || count(sid) from public.sign_in_notices`); got != "1 1" {
		t.Errorf("notices: %s", got)
	}
}

// noticeReceiver collects what an application is sent, and answers as asked.
type noticeReceiver struct {
	*httpclienttest.Fake
	answer func() httpclienttest.Answer
}

func telling(t *testing.T, client *laraveltest.Client, addresses ...string) *noticeReceiver {
	t.Helper()
	real := outbound.Resolve
	t.Cleanup(func() { outbound.Resolve = real })
	outbound.Resolve = func(context.Context, string) ([]string, error) { return addresses, nil }
	app := &noticeReceiver{answer: func() httpclienttest.Answer { return httpclienttest.Status(http.StatusOK) }}
	app.Fake = httpclienttest.New(client).Respond("*", httpclienttest.AnswerFunc(func(*httpclienttest.Request) httpclienttest.Answer { return app.answer() })).PreventStrayRequests()

	return app
}

func notify(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	if err := signin.Notify(client.Context(), func(err error) { t.Errorf("reported %v", err) }); err != nil {
		t.Fatal(err)
	}
}

func noticeState(t *testing.T, client *laraveltest.Client) string {
	t.Helper()

	return value[string](t, client, `select coalesce(string_agg(status || ' ' || attempts || ' ' || coalesce(last_status::text, '-'), ', ' order by id), '') from public.sign_in_notices`)
}

func Test_signIn_notice_tells_the_application(t *testing.T) {
	client := signInBuild(t)
	app := signingOut(t, client)
	viewer := browserOf(t, client, "viewer@example.test")
	held := signInAs(t, client, viewer, app)
	receiver := telling(t, client, "8.8.8.8")
	client.Freeze()
	if res := viewer.Send(http.MethodPost, "/api/v1/auth/logout", nil, nil); res.Status != http.StatusOK {
		t.Fatal(res.Body)
	}
	if len(receiver.Sent()) != 0 {
		t.Error("signing out waited for the application")
	}
	notify(t, client)
	notify(t, client)
	sent := receiver.Sent()
	if len(sent) != 1 || noticeState(t, client) != "delivered 1 200" {
		t.Fatalf("%d sent, %s", len(sent), noticeState(t, client))
	}
	form, err := url.ParseQuery(string(sent[0].Body))
	if err != nil || sent[0].URL != noticeAt || sent[0].Method != http.MethodPost || !strings.HasPrefix(sent[0].Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		t.Fatalf("sent %s %s %v %v", sent[0].Method, sent[0].URL, sent[0].Header, err)
	}
	token := form.Get("logout_token")
	raw, _ := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[0])
	if !strings.Contains(string(raw), `"typ":"logout+jwt"`) {
		t.Errorf("the header is %s", raw)
	}
	said := saidIn(t, token)
	identity := identityIn(t, client, held.IDToken)
	if said["sub"] != identity["sub"] || said["sid"] != identity["sid"] || said["aud"] != app.ClientID || said["iss"] != "https://api.example.com" || said["nonce"] != nil {
		t.Errorf("it says %v of %v", said, identity)
	}
	if said["jti"] != value[string](t, client, `select uuid::text from public.sign_in_notices`) || said["events"].(map[string]any)["http://schemas.openid.net/event/backchannel-logout"] == nil {
		t.Errorf("it says %v", said)
	}
	// It is neither a hint nor a token for anything here.
	if to, _ := signOutWith(browserOf(t, client, "viewer@example.test"), url.Values{"id_token_hint": {token}}); !strings.Contains(to, "/sign-out?") {
		t.Errorf("a logout token as a hint: %s", to)
	}
	if res := userInfo(t, client, http.MethodGet, token); res.Status != http.StatusUnauthorized {
		t.Errorf("a logout token as an access token: %d", res.Status)
	}
}

func saidIn(t *testing.T, token string) (said map[string]any) {
	t.Helper()
	parts := strings.Split(token, ".")
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(raw, &said) != nil {
		t.Fatalf("not a token: %q", token)
	}

	return said
}

// Whatever takes someone's access away tells the application, once for all their sign-ins.
func Test_signIn_notice_when_access_ends(t *testing.T) {
	for name, act := range map[string]func(*testing.T, *laraveltest.Client, *tests.Browser, signInApp){
		"disconnected": func(t *testing.T, client *laraveltest.Client, person *tests.Browser, _ signInApp) {
			uuid := value[string](t, client, `select uuid::text from public.sign_in_approvals`)
			if res := person.Send(http.MethodDelete, "/api/v1/me/sign-in-approvals/"+uuid, nil, nil); res.Status != http.StatusNoContent {
				t.Fatal(res.Body)
			}
		},
		"application_off": func(t *testing.T, client *laraveltest.Client, _ *tests.Browser, app signInApp) {
			if res := browserOf(t, client, "admin@example.test").Send(http.MethodPatch, signInAppsAt(t, client)+"/"+app.UUID, map[string]any{"revision": 1, "enabled": false}, nil); res.Status != http.StatusOK {
				t.Fatal(res.Body)
			}
		},
		"member_removed": func(t *testing.T, client *laraveltest.Client, _ *tests.Browser, _ signInApp) {
			id := value[int64](t, client, `select id from public.users where email = 'viewer@example.test'`)
			if res := browserOf(t, client, "admin@example.test").Send(http.MethodDelete, "/api/v1/organizations/"+acmeOf(t, client)+"/members/"+strconv.FormatInt(id, 10), nil, nil); res.Status != http.StatusNoContent && res.Status != http.StatusOK {
				t.Fatalf("%d %s", res.Status, res.Body)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			client := signInBuild(t)
			app := signingOut(t, client)
			first, second := browserOf(t, client, "viewer@example.test"), browserOf(t, client, "viewer@example.test")
			signInAs(t, client, first, app)
			signInAs(t, client, second, app)
			receiver := telling(t, client, "8.8.8.8")
			act(t, client, first, app)
			notify(t, client)
			sent := receiver.Sent()
			if len(sent) != 1 || noticeState(t, client) != "delivered 1 200" {
				t.Fatalf("%d sent, %s", len(sent), noticeState(t, client))
			}
			form, _ := url.ParseQuery(string(sent[0].Body))
			if said := saidIn(t, form.Get("logout_token")); said["sid"] != nil || said["sub"] == nil {
				t.Errorf("it says %v", said)
			}
			if got := value[string](t, client, `select string_agg(distinct ended_reason, ',') || ' ' || count(*) from public.sign_in_sessions where ended_at is not null`); got != name+" 2" {
				t.Errorf("ended: %s", got)
			}
		})
	}
}

func Test_signIn_notice_is_tried_again_then_given_up(t *testing.T) {
	client := signInBuild(t)
	app := signingOut(t, client)
	viewer := browserOf(t, client, "viewer@example.test")
	signInAs(t, client, viewer, app)
	receiver := telling(t, client, "8.8.8.8")
	receiver.answer = func() httpclienttest.Answer { return httpclienttest.Status(http.StatusInternalServerError) }
	client.Freeze()
	// It cannot be reached, and signing out works all the same.
	if res := viewer.Send(http.MethodPost, "/api/v1/auth/logout", nil, nil); res.Status != http.StatusOK || stillIn(viewer) {
		t.Fatal(res.Body)
	}
	admin := browserOf(t, client, "admin@example.test")
	shown := func() string { return admin.Send(http.MethodGet, signInAppsAt(t, client), nil, nil).Body }
	if !strings.Contains(shown(), `"sign_out_notice_failure":null`) {
		t.Errorf("before the first try: %s", shown())
	}
	for i, wait := range []time.Duration{0, 10 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute} {
		if wait > 0 {
			client.Travel(wait - time.Second)
			notify(t, client)
			if len(receiver.Sent()) != i {
				t.Fatalf("try %d came before its time", i+1)
			}
			client.Travel(time.Second)
		}
		notify(t, client)
		if len(receiver.Sent()) != i+1 {
			t.Fatalf("after %v there are %d tries", wait, len(receiver.Sent()))
		}
		if i == 0 && !strings.Contains(shown(), `"http_status":500`) || i == 0 && !strings.Contains(shown(), `"retrying":true`) {
			t.Errorf("after the first try: %s", shown())
		}
	}
	client.Travel(time.Hour)
	notify(t, client)
	if got := noticeState(t, client); got != "failed 5 500" || len(receiver.Sent()) != 5 {
		t.Errorf("%d tries, %s", len(receiver.Sent()), got)
	}
	if !strings.Contains(shown(), `"retrying":false`) {
		t.Errorf("given up: %s", shown())
	}
	client.Travel(31 * 24 * time.Hour)
	if err := signin.PruneNotices(client.Context()); err != nil || noticeState(t, client) != "" {
		t.Errorf("kept too long: %v %s", err, noticeState(t, client))
	}
}

// Only the application's own public host is told; nothing else is ever connected to.
func Test_signIn_notice_never_leaves_for_elsewhere(t *testing.T) {
	client := signInBuild(t)
	app := signingOut(t, client)
	viewer := browserOf(t, client, "viewer@example.test")
	again := func() {
		signInAs(t, client, viewer, app)
		if res := viewer.Send(http.MethodPost, "/api/v1/auth/logout", nil, nil); res.Status != http.StatusOK {
			t.Fatal(res.Body)
		}
		viewer = browserOf(t, client, "viewer@example.test")
	}
	receiver := telling(t, client, "8.8.8.8", "10.0.0.8")
	client.Freeze()
	again()
	notify(t, client)
	if got := noticeState(t, client); got != "failed 1 -" || len(receiver.Sent()) != 0 {
		t.Errorf("a private address: %d sent, %s", len(receiver.Sent()), got)
	}
	exec(t, client, `delete from public.sign_in_notices`)
	again()
	exec(t, client, `update public.sign_in_applications set backchannel_logout_uri = 'https://elsewhere.example.net/notice'`)
	outbound.Resolve = func(context.Context, string) ([]string, error) { return []string{"8.8.8.8"}, nil }
	notify(t, client)
	if got := noticeState(t, client); got != "failed 1 -" || len(receiver.Sent()) != 0 {
		t.Errorf("another host: %d sent, %s", len(receiver.Sent()), got)
	}
	// A lookup that fails may work the next time.
	exec(t, client, `delete from public.sign_in_notices`)
	exec(t, client, `update public.sign_in_applications set backchannel_logout_uri = '`+noticeAt+`'`)
	again()
	outbound.Resolve = func(context.Context, string) ([]string, error) { return nil, errors.New("i/o timeout") }
	notify(t, client)
	if got := noticeState(t, client); got != "pending 1 -" || len(receiver.Sent()) != 0 {
		t.Errorf("a failed lookup: %d sent, %s", len(receiver.Sent()), got)
	}
	outbound.Resolve = func(context.Context, string) ([]string, error) { return []string{"8.8.8.8"}, nil }
	client.Travel(10 * time.Second)
	// An answer that sends it elsewhere is not followed.
	receiver.answer = func() httpclienttest.Answer {
		return httpclienttest.Status(http.StatusFound).WithHeader("Location", "https://169.254.169.254/latest")
	}
	notify(t, client)
	if got := noticeState(t, client); got != "pending 2 302" || len(receiver.Sent()) != 1 {
		t.Errorf("a redirect: %d sent, %s", len(receiver.Sent()), got)
	}
	// Too late to matter.
	client.Travel(25 * time.Hour)
	notify(t, client)
	if got := noticeState(t, client); got != "failed 2 302" || len(receiver.Sent()) != 1 {
		t.Errorf("a day later: %d sent, %s", len(receiver.Sent()), got)
	}
}

func Test_v1_signInApplication_sign_out_addresses(t *testing.T) {
	client := signInBuild(t)
	app := signingOut(t, client)
	admin := browserOf(t, client, "admin@example.test")
	at := signInAppsAt(t, client) + "/" + app.UUID
	change := func(fields map[string]any) (int, string) {
		fields["revision"] = appIn(t, admin, signInAppsAt(t, client)).Revision
		res := admin.Send(http.MethodPatch, at, fields, nil)

		return res.Status, res.Body
	}
	for _, address := range []string{"http://shifts.example.com/notice", "https://elsewhere.example.net/notice", "https://shifts.example.com:8443/notice", "https://user@shifts.example.com/notice",
		"https://shifts.example.com/notice#x", "https://shifts.example.com.evil.test/notice", "nonsense"} {
		if status, body := change(map[string]any{"backchannel_logout_uri": address}); status != http.StatusUnprocessableEntity || !strings.Contains(body, "backchannel_logout_uri") {
			t.Errorf("%s: %d %s", address, status, body)
		}
	}
	// Moving the application elsewhere must not leave its notices behind.
	if status, body := change(map[string]any{"redirect_uris": []string{"https://moved.example.com/callback"}}); status != http.StatusUnprocessableEntity || !strings.Contains(body, "same host") {
		t.Errorf("moved without its notice address: %d %s", status, body)
	}
	if status, body := change(map[string]any{"redirect_uris": []string{"https://moved.example.com:8443/callback"}, "backchannel_logout_uri": "https://moved.example.com:8443/notice", "post_logout_redirect_uris": []string{}}); status != http.StatusOK ||
		!strings.Contains(body, `"post_logout_redirect_uris":[]`) || !strings.Contains(body, "moved.example.com:8443/notice") {
		t.Errorf("moved: %d %s", status, body)
	}
	if status, body := change(map[string]any{"backchannel_logout_uri": nil}); status != http.StatusOK || !strings.Contains(body, `"backchannel_logout_uri":null`) {
		t.Errorf("no more notices: %d %s", status, body)
	}
	if status, _ := change(map[string]any{"post_logout_redirect_uris": []string{"http://shifts.example.com/x"}}); status != http.StatusUnprocessableEntity {
		t.Errorf("an address that is not secure: %d", status)
	}
	if got := value[int](t, client, `select count(*) from public.activity_log where event = 'sign_in_application.updated'`); got != 2 {
		t.Errorf("%d changes in the activity log", got)
	}
}

// A sign-in made from a kept sign-in ends with it, wherever that is done from; resetting
// a password ends every sign-in the person has.
func Test_signIn_ends_with_the_kept_sign_in_and_the_password(t *testing.T) {
	client := signInBuild(t)
	app := signingOut(t, client)
	kept := tests.NewBrowser(t, client.Client)
	kept.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	if res := kept.Send(http.MethodPost, "/api/v1/auth/login", map[string]any{"email": "viewer@example.test", "password": tests.CastPassword, "remember": true}, nil); res.Status != http.StatusOK {
		t.Fatalf("%d %s", res.Status, res.Body)
	}
	one := signInAs(t, client, kept, app)
	if got := value[int](t, client, `select count(*) from public.sign_in_sessions where kept_sign_in_id is not null`); got != 1 {
		t.Fatalf("%d sign-ins are the kept one's", got)
	}
	two := signInAs(t, client, browserOf(t, client, "viewer@example.test"), app)
	if err := authentication.EndKeptSignIn(client.Context(), value[int64](t, client, `select max(id) from public.kept_sign_ins`), authentication.KeptDeviceRemoved); err != nil {
		t.Fatal(err)
	}
	if renewed(t, client, app, one) || !renewed(t, client, app, two) {
		t.Error("not exactly the kept sign-in's ended")
	}
	resetPassword(t, client, "viewer@example.test")
	if got := value[string](t, client, `select count(*) filter (where ended_at is null) || ' ' || (select count(*) from public.sign_in_notices) from public.sign_in_sessions`); got != "0 2" {
		t.Errorf("still open, and notices: %s", got)
	}
}
