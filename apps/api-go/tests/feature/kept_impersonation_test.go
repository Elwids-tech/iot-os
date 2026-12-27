package feature_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"app/tests"
)

// While a super administrator acts as someone, that person's sign-in security stays theirs,
// and so does connecting an AI agent in their name.
func Test_v1_impersonation_LeavesThePersonsSignInSecurityAlone(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_AGENTS_ENABLED": "true"})
	browser := tests.NewBrowser(t, client.Client)
	browser.SignIn("chief@example.test")
	if res := browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil); res.Status != http.StatusOK {
		t.Fatalf("the sign-in answers %d %s", res.Status, res.Body)
	}
	member := value[string](t, client, `select id::text from public.users where email = 'viewer@example.test'`)
	if res := browser.Send(http.MethodPost, "/api/v1/admin/users/"+member+"/impersonation", map[string]any{}, nil); res.Status != http.StatusNoContent {
		t.Fatalf("the impersonation answers %d %s", res.Status, res.Body)
	}
	for _, one := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/auth/confirm-password"},
		{http.MethodGet, "/api/v1/auth/confirm-passkey/options"},
		{http.MethodPost, "/api/v1/auth/confirm-passkey"},
		{http.MethodPost, "/api/v1/me/two-step"},
		{http.MethodPost, "/api/v1/me/two-step/confirm"},
		{http.MethodPost, "/api/v1/me/two-step/recovery-codes"},
		{http.MethodDelete, "/api/v1/me/two-step"},
		{http.MethodGet, "/api/v1/me/passkeys/options"},
		{http.MethodPost, "/api/v1/me/passkeys"},
		{http.MethodDelete, "/api/v1/me/passkeys/1"},
		{http.MethodPost, "/api/v1/agent-authorizations/approve"},
		{http.MethodPost, "/api/v1/agent-authorizations/approve-all"},
		{http.MethodGet, "/oauth/authorize?client_id=1&response_type=code"},
	} {
		var body any
		if one.method != http.MethodGet {
			body = map[string]any{"password": "password"}
		}
		if res := browser.Send(one.method, one.path, body, nil); res.Status != http.StatusForbidden || !strings.Contains(res.Body, `"code":"impersonating"`) {
			t.Errorf("%s %s answers %d %s", one.method, one.path, res.Status, res.Body)
		}
	}
	// What the person sees about their own security can still be read, and it ends with leaving.
	if res := browser.Send(http.MethodGet, "/api/v1/me/security", nil, nil); res.Status != http.StatusOK {
		t.Errorf("the security page answers %d", res.Status)
	}
	if res := browser.Send(http.MethodDelete, "/api/v1/auth/impersonation", nil, nil); res.Status != http.StatusOK {
		t.Errorf("leaving answers %d %s", res.Status, res.Body)
	}
	if res := browser.Send(http.MethodPost, "/api/v1/auth/confirm-password", map[string]any{"password": "wrong"}, nil); res.Status != http.StatusUnprocessableEntity {
		t.Errorf("confirming one's own password answers %d %s", res.Status, res.Body)
	}
}

// Acting as someone is recorded before it starts: when it cannot be recorded, it does not.
func Test_v1_impersonation_StartsOnlyOnceRecorded(t *testing.T) {
	client, owner := tests.NewCommitted(t, nil)
	tests.ExpectServerError(t)
	browser := tests.NewBrowser(t, client.Client)
	browser.SignIn("chief@example.test")
	answers(t, browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil), http.StatusOK)
	member := value[string](t, client, `select id::text from public.users where email = 'viewer@example.test'`)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `create function public.refuse_activity() returns trigger language plpgsql as $$ begin raise exception 'the log is full'; end $$;
		create trigger refuse_activity before insert on public.activity_log for each row execute function public.refuse_activity()`); err != nil {
		t.Fatal(err)
	}
	answers(t, browser.Send(http.MethodPost, "/api/v1/admin/users/"+member+"/impersonation", map[string]any{}, nil), http.StatusInternalServerError)
	// The person acting is named in the answer too, so the whole address is not enough.
	res := browser.Send(http.MethodGet, "/api/v1/me", nil, nil)
	answers(t, res, http.StatusOK, `"is_super_admin":true`)
	if strings.Contains(res.Body, "viewer@example.test") {
		t.Errorf("the session acts as someone all the same: %s", res.Body)
	}
}
