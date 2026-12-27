package feature_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"

	"app/tests"
)

// What the portal is answered at a billing account's portal address (spec 036 US4,
// spec 041): a custom domain, which is a site of its own, and a name under the
// platform's domain, whose portal calls the platform's API host. Replayed as the PHP
// application answered, with addresses on under the recorded domain and the recorded
// addresses in place.

var onDomain = map[string]string{"Host": "monitor.example.test", "Origin": "http://monitor.example.test", "X-Portal-Address": "monitor.example.test"}

func addressClient(t *testing.T, more map[string]string, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()
	env := map[string]string{"PORTAL_ADDRESSES": "on", "PORTAL_ADDRESSES_DOMAIN": "portal.example.test"}
	maps.Copy(env, more)
	client := tests.NewWithEnv(t, env, with...)
	exec(t, client, recordedSQL(t, "address.setup"))

	return client
}

func replay(browser *tests.Browser, names ...string) {
	for _, name := range names {
		browser.Replay("address." + name)
	}
}

// Only the account's organizations, nothing of the platform's own, and a session that
// works nowhere else.
func Test_v1_me_AtACustomDomain(t *testing.T) {
	client := addressClient(t, nil)
	browser := tests.NewBrowser(t, client.Client)
	replay(browser, "domain.csrf-cookie", "domain.guest", "domain.login", "domain.me", "domain.context", "domain.administration")
	// Used on the platform's host, the domain's session ends.
	replay(browser, "domain.elsewhere", "domain.ended")

	platform := tests.NewBrowser(t, client.Client)
	replay(platform, "platform.login.csrf-cookie", "platform.login", "platform.on-domain")
}

func Test_v1_auth_login_AtACustomDomainAdmitsItsAccountAndStaff(t *testing.T) {
	client := addressClient(t, nil)
	replay(tests.NewBrowser(t, client.Client), "super.login.csrf-cookie", "super.login", "super.logout")
	// Platform staff reach no other account's organization through its context, after
	// their second step; the platform's own overview of an organization is as anywhere.
	manager := tests.NewBrowser(t, client.Client)
	replay(manager, "manager.login.csrf-cookie", "manager.login")
	tests.Matches(t, "address.manager.two-step", manager.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, onDomain))
	replay(manager, "manager.administration", "manager.overview", "manager.context", "manager.other")
	replay(tests.NewBrowser(t, client.Client), "staff.login.csrf-cookie", "staff.login")
	replay(tests.NewBrowser(t, client.Client), "outsider.login.csrf-cookie", "outsider.login", "outsider.me", "outsider.wrong")
}

// Someone who loses their last organization of the account while signed in is turned
// away on their next request, and the domain's own session ends.
func Test_v1_me_TurnsAwaySomeoneTheAddressNoLongerAdmits(t *testing.T) {
	client := addressClient(t, nil)
	browser := tests.NewBrowser(t, client.Client)
	replay(browser, "member.login.csrf-cookie", "member.login")
	exec(t, client, recordedSQL(t, "address.member.leaves"))
	replay(browser, "member.left", "member.ended")
}

// A sign-in kept on a custom domain resumes only there, and the platform's not there.
// Each build resumes only the kept sign-ins it issued, so the browsers here hold the
// cookies this build set.
func Test_v1_auth_login_KeepsABrowserSignedInOnlyWhereItWasKept(t *testing.T) {
	client := addressClient(t, nil)
	signIn := tests.NewBrowser(t, client.Client)
	signIn.Replay("address.kept.login.csrf-cookie")
	kept := keptCookieOf(t, signIn.Replay("address.kept.login"))
	// 2026-03-01 09:00:00 UTC, when the recorded domain was activated.
	client.AssertDatabaseHas("public.kept_sign_ins", map[string]any{"portal_address": "build:go:9601:1772355600", "end_reason": nil})

	back := tests.NewBrowser(t, client.Client)
	back.Hold("iot_kept", kept)
	back.Replay("address.kept.resume")
	copied := tests.NewBrowser(t, client.Client)
	copied.Hold("iot_kept", kept)
	copied.Replay("address.kept.elsewhere")

	signIn = tests.NewBrowser(t, client.Client)
	signIn.Replay("address.kept.platform.csrf-cookie")
	kept = keptCookieOf(t, signIn.Replay("address.kept.platform"))
	copied = tests.NewBrowser(t, client.Client)
	copied.Hold("iot_kept", kept)
	copied.Replay("address.kept.on-domain")
}

// A name's portal shares the platform's session; opening someone else's turns a person
// away without signing them out of their own.
func Test_v1_me_AtANameUnderThePlatformsDomain(t *testing.T) {
	client := addressClient(t, nil)
	replay(tests.NewBrowser(t, client.Client), "name.login.csrf-cookie", "name.login", "name.me", "name.platform", "name.other")
	replay(tests.NewBrowser(t, client.Client), "visitor.login.csrf-cookie", "visitor.login", "visitor.name", "visitor.platform")
	replay(tests.NewBrowser(t, client.Client), "stranger.login.csrf-cookie", "stranger.login", "stranger.me")
}

func Test_v1_me_AnswersAHostThatServesNothing(t *testing.T) {
	client := addressClient(t, nil)
	for _, name := range []string{"origin", "suspended", "referer", "host", "name-host"} {
		replay(tests.NewBrowser(t, client.Client), "unused."+name)
	}
}

// Development serves the API on the name itself.
func Test_v1_me_AtANameThatServesTheAPIItself(t *testing.T) {
	client := addressClient(t, map[string]string{"PORTAL_ADDRESSES_SAME_ORIGIN": "on"})
	replay(tests.NewBrowser(t, client.Client), "own-name.login.csrf-cookie", "own-name.login", "own-name.me")
}

// The session's cookies are for SESSION_DOMAIN on the platform's hosts, and for the
// host alone on a custom domain, where a browser would refuse the platform's domain.
func Test_v1_auth_login_SetsCookiesForTheAddressItIsAt(t *testing.T) {
	client := addressClient(t, map[string]string{"SESSION_DOMAIN": ".example.test"})
	domains := func(res interface{ Values(string) []string }) (shared, hostOnly int) {
		for _, sent := range res.Values("Set-Cookie") {
			if strings.Contains(sent, "Domain=example.test") {
				shared++
			} else if !strings.Contains(sent, "Domain=") {
				hostOnly++
			}
		}

		return shared, hostOnly
	}

	platform := tests.NewBrowser(t, client.Client)
	platform.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	res := platform.Send(http.MethodPost, login, map[string]any{"email": "admin@example.test", "password": tests.CastPassword, "remember": true}, nil)
	if shared, hostOnly := domains(res.Header); res.Status != http.StatusOK || shared != 3 || hostOnly != 0 {
		t.Fatalf("on the platform: %d, cookies %q", res.Status, res.Header.Values("Set-Cookie"))
	}

	domain := tests.NewBrowser(t, client.Client)
	domain.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, onDomain)
	res = domain.Send(http.MethodPost, login, map[string]any{"email": "admin@example.test", "password": tests.CastPassword, "remember": true}, onDomain)
	if shared, hostOnly := domains(res.Header); res.Status != http.StatusOK || shared != 0 || hostOnly != 3 {
		t.Fatalf("on a custom domain: %d, cookies %q", res.Status, res.Header.Values("Set-Cookie"))
	}
}

// A reset asked for at a portal address links there, in the address's brand
// (PasswordResetNotification with PortalLinks::origin, spec 036 FR-029).
func Test_v1_auth_forgot_password_AtACustomDomainLinksThere(t *testing.T) {
	client := addressClient(t, nil)
	mails := mailtest.New(client)
	exec(t, client, `delete from public.password_reset_tokens`)
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, onDomain)
	if res := browser.Send(http.MethodPost, "/api/v1/auth/forgot-password", map[string]any{"email": resetEmail}, onDomain); res.Status != http.StatusOK {
		t.Fatalf("answered %d: %s", res.Status, res.Body)
	}

	queued := mails.QueuedEmails()
	if len(queued) != 1 || queued[0].Email.Subject != "Reset your Acme Monitor password" || queued[0].Email.From.Name != "Acme Monitor" {
		t.Fatalf("mailed: %+v", queued)
	}
	if text := queued[0].Email.Text; !strings.Contains(text, "http://monitor.example.test:5173/reset-password#token=") {
		t.Fatalf("the reset link is not at the address:\n%s", text)
	}
}

// Nobody signs up on a billing account's address (spec 036, FR-024), open or not.
func Test_v1_sign_up_show_IsClosedAtAnAddress(t *testing.T) {
	client := addressClient(t, nil)
	exec(t, client, `update public.sign_up_settings set open = true where id = 1`)
	browser := tests.NewBrowser(t, client.Client)

	if res := browser.Send(http.MethodGet, "/api/v1/sign-up", nil, nil); !strings.Contains(res.Body, `"open":true`) {
		t.Fatalf("on the platform: %d %s", res.Status, res.Body)
	}
	if res := browser.Send(http.MethodGet, "/api/v1/sign-up", nil, onDomain); res.Status != http.StatusOK || !strings.Contains(res.Body, `"open":false`) || !strings.Contains(res.Body, `"form_token":null`) {
		t.Fatalf("at an address: %d %s", res.Status, res.Body)
	}
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, onDomain)
	res := browser.Send(http.MethodPost, "/api/v1/sign-up", map[string]any{"name": "Pat", "email": "pat@example.test", "password": "a-long-password-1", "organization_name": "Pat Works"}, onDomain)
	if res.Status != http.StatusForbidden || !strings.Contains(res.Body, `"sign_up_closed"`) {
		t.Fatalf("signing up at an address: %d %s", res.Status, res.Body)
	}
}

// Push belongs to the address it was turned on at (spec 036, FR-032): the device keeps
// the address, registered and registered again, and counts as elsewhere on the
// platform's portal.
func Test_v1_push_devices_store_KeepsTheAddressItWasTurnedOnAt(t *testing.T) {
	recorded := tests.Recorded(t, "browsers.setup")
	var setup string
	if err := json.Unmarshal(recorded.Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	var keys struct {
		VAPID struct {
			PublicKey  string `json:"publicKey"`
			PrivateKey string `json:"privateKey"`
		}
	}
	if err := json.Unmarshal(recorded.Response.Body, &keys); err != nil {
		t.Fatal(err)
	}
	client := addressClient(t, map[string]string{"WEBPUSH_VAPID_PUBLIC_KEY": keys.VAPID.PublicKey, "WEBPUSH_VAPID_PRIVATE_KEY": keys.VAPID.PrivateKey})
	exec(t, client, setup)
	exec(t, client, `delete from public.push_devices`)

	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, onDomain)
	if res := browser.Send(http.MethodPost, login, map[string]any{"email": "admin@example.test", "password": tests.CastPassword}, onDomain); res.Status != http.StatusOK {
		t.Fatalf("signing in answered %d: %s", res.Status, res.Body)
	}
	device := tests.Recorded(t, "browsers.store.first").Request.Body
	for _, status := range []int{http.StatusCreated, http.StatusOK} {
		if res := browser.Send(http.MethodPost, "/api/v1/notifications/push/devices", device, onDomain); res.Status != status {
			t.Fatalf("registering answered %d, not %d: %s", res.Status, status, res.Body)
		}
		if at := value[int64](t, client, `select portal_address_id from public.push_devices`); at != 9601 {
			t.Fatalf("the device is at address %d", at)
		}
	}
	if res := browser.Send(http.MethodGet, "/api/v1/me", nil, onDomain); !strings.Contains(res.Body, `"push_devices_elsewhere":0`) {
		t.Fatalf("at the address it was turned on at: %s", res.Body)
	}
}
