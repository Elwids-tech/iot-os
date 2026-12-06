package feature_test

import (
	"net/http"
	"testing"
	"time"

	"go.laravel.com/webtest"

	"app/tests"
)

// Keeping a browser signed in (spec 041, T046; spec 033), replayed against what the
// PHP application answered. Each build resumes only the kept sign-ins it issued, so
// the browsers here hold the cookie this build set, where the PHP application's held
// its own.

const keptEmail = "kept@example.test"

// keptCookieOf is the kept sign-in cookie a response set, as the browser holds it.
func keptCookieOf(t *testing.T, res *webtest.Response) string {
	t.Helper()
	for _, cookie := range (&http.Response{Header: res.Header}).Cookies() {
		if cookie.Name == "iot_kept" && cookie.MaxAge > 0 {
			return cookie.Value
		}
	}
	t.Fatalf("no kept sign-in cookie was set: %q", res.Header.Values("Set-Cookie"))

	return ""
}

func Test_v1_auth_login_KeepsTheBrowserSignedIn(t *testing.T) {
	client := tests.New(t)
	signIn := tests.NewBrowser(t, client.Client)
	signIn.Replay("kept.login.csrf-cookie")
	kept := keptCookieOf(t, signIn.Replay("kept.login"))
	client.AssertDatabaseHas("public.kept_sign_ins", map[string]any{"portal_address": "build:go", "end_reason": nil})

	holder := func() *tests.Browser {
		held := tests.NewBrowser(t, client.Client)
		held.Hold("iot_kept", kept)

		return held
	}
	resumed := holder()
	resumed.Replay("kept.resume.me")
	resumed.Replay("kept.resume.again")

	leaving := holder()
	leaving.Replay("kept.leave.csrf-cookie")
	leaving.Replay("kept.leave")
	client.AssertDatabaseHas("public.kept_sign_ins", map[string]any{"portal_address": "build:go", "end_reason": "signed_out"})

	resumed.Replay("kept.ended.resumed")
	holder().Replay("kept.ended.me")

	forged := tests.NewBrowser(t, client.Client)
	forged.Hold("iot_kept", "forged")
	forged.Replay("kept.forged.me")
}

// A kept sign-in that ran out signs nobody in, and a use is written down at most once
// a minute.
func Test_v1_me_ResumesOnlyALiveKeptSignIn(t *testing.T) {
	client := tests.New(t)
	signIn := tests.NewBrowser(t, client.Client)
	signIn.Replay("kept.login.csrf-cookie")
	kept := keptCookieOf(t, signIn.Replay("kept.login"))

	used := func() int {
		return value[int](t, client, `select count(*)::int from public.kept_sign_ins k join public.users u on u.id = k.user_id
			where u.email = ? and k.last_used_at is not null`, keptEmail)
	}
	first := tests.NewBrowser(t, client.Client)
	first.Hold("iot_kept", kept)
	if me := first.Send(http.MethodGet, "/api/v1/me", nil, nil); me.Status != http.StatusOK {
		t.Fatalf("the kept sign-in did not sign the browser in: %d %s", me.Status, me.Body)
	}
	if used() != 1 {
		t.Fatal("the use was not written down")
	}

	client.Travel(31 * 24 * time.Hour)
	late := tests.NewBrowser(t, client.Client)
	late.Hold("iot_kept", kept)
	if me := late.Send(http.MethodGet, "/api/v1/me", nil, nil); me.Status != http.StatusUnauthorized {
		t.Fatalf("a kept sign-in 31 days old signed the browser in: %d %s", me.Status, me.Body)
	}
	if me := first.Send(http.MethodGet, "/api/v1/me", nil, nil); me.Status != http.StatusUnauthorized {
		t.Fatalf("the session the kept sign-in started outlived it: %d %s", me.Status, me.Body)
	}
}

// A two-step sign-in keeps the browser when the password step asked to.
func Test_v1_auth_two_step_KeepsTheBrowserWhenAsked(t *testing.T) {
	client := tests.New(t)
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	res := browser.Send(http.MethodPost, login, map[string]any{"email": "twostep@example.test", "password": tests.CastPassword, "remember": true}, nil)
	if res.Status != http.StatusAccepted {
		t.Fatalf("the password step answered %d: %s", res.Status, res.Body)
	}
	res = browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": currentCode(t, client)}, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("the second step answered %d: %s", res.Status, res.Body)
	}
	keptCookieOf(t, res)
}
