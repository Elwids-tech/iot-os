package feature_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// The security page and an administrator's two-step reset (spec 041, T044; spec 034),
// replayed against what the PHP application answered.

const resetterSecret = "MFRGGZDFMZTWQ2LK"

// tessPasskey is the passkey the recorder gave the two-step person for the page.
func tessPasskey(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	exec(t, client, `insert into public.passkeys (id, user_id, name, credential_id, credential, relying_party_id, created_at, updated_at)
		select 900, id, 'Work laptop', 'recorded-passkey', '{}', 'localhost', '2026-01-10 09:00:00', '2026-01-10 09:00:00'
		from public.users where email = 'twostep@example.test'`)
}

func Test_v1_me_security_ShowsTheTwoStepAndPasskeys(t *testing.T) {
	client := tests.New(t)
	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("security.guest")

	for _, who := range []string{"admin", "owed", "strict"} {
		browser := tests.NewBrowser(t, client.Client)
		browser.Replay("security." + who + ".login.csrf-cookie")
		browser.Replay("security." + who + ".login")
		browser.Replay("security." + who)
	}

	tessPasskey(t, client)
	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("security.twostep.login.csrf-cookie")
	browser.Replay("security.twostep.login")
	tests.Matches(t, "security.twostep.two-step", browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": currentCode(t, client)}, nil))
	browser.Replay("security.twostep")
}

func Test_v1_admin_users_two_step_reset_ResetsSomeoneElse(t *testing.T) {
	// The database store, as the stack runs: it is the one that can end the person's
	// sessions on this build.
	client := tests.NewWithEnv(t, map[string]string{"SESSION_DRIVER": "database"})
	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("reset-two-step.guest")

	owed := tests.NewBrowser(t, client.Client)
	owed.Replay("reset-two-step.owed.login.csrf-cookie")
	owed.Replay("reset-two-step.owed.login")
	owed.Replay("reset-two-step.owed")

	forbidden := tests.NewBrowser(t, client.Client)
	forbidden.Replay("reset-two-step.forbidden.login.csrf-cookie")
	forbidden.Replay("reset-two-step.forbidden.login")
	forbidden.Replay("reset-two-step.forbidden")
	forbidden.Replay("reset-two-step.forbidden.missing")
	if res := forbidden.Send(http.MethodPost, "/api/v1/admin/users/not-a-number/two-step/reset", map[string]any{"reason": "x"}, nil); res.Status != http.StatusNotFound {
		t.Fatalf("a person who is no number answered %d: %s", res.Status, res.Body)
	}

	// Tess, signed in on this build, with a passkey, a kept sign-in elsewhere and a
	// session the PHP application kept.
	tessPasskey(t, client)
	tess := tests.NewBrowser(t, client.Client)
	tess.Replay("security.twostep.login.csrf-cookie")
	tess.Replay("security.twostep.login")
	if res := tess.Send(http.MethodPost, twoStepPath, map[string]any{"code": currentCode(t, client)}, nil); res.Status != http.StatusOK {
		t.Fatalf("Tess's second step answered %d: %s", res.Status, res.Body)
	}
	exec(t, client, `insert into public.kept_sign_ins (uuid, user_id, secret_hash, label, created_at, expires_at)
		select gen_random_uuid(), id, 'tess', 'tess elsewhere', '2026-01-10 09:00:00', now() + interval '30 days' from public.users where email = 'twostep@example.test'`)
	exec(t, client, `insert into public.sessions (id, user_id, payload, last_activity)
		select 'tess-php-session', id, '', 0 from public.users where email = 'twostep@example.test'`)

	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("reset-two-step.login.csrf-cookie")
	browser.Replay("reset-two-step.login")
	tests.Matches(t, "reset-two-step.two-step", browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, resetterSecret, 0)}, nil))
	browser.Replay("reset-two-step.missing")
	for _, name := range []string{"empty", "number", "spaces", "long"} {
		browser.Replay("reset-two-step.check." + name)
	}
	browser.Replay("reset-two-step.self")
	browser.Replay("reset-two-step.super")
	browser.Replay("reset-two-step.done")

	// What the reset changed is what it changed on PHP, read by the same query.
	effects := tests.Recorded(t, "reset-two-step.effects")
	var query string
	if err := json.Unmarshal(effects.Request.Body, &query); err != nil {
		t.Fatal(err)
	}
	var want, got any
	if err := json.Unmarshal(effects.Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(value[string](t, client, query)), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the reset left %v; PHP's left %v", got, want)
	}
	if me := tess.Send(http.MethodGet, "/api/v1/me", nil, nil); me.Status != http.StatusUnauthorized {
		t.Fatalf("Tess's session outlived the reset: %d %s", me.Status, me.Body)
	}
}
