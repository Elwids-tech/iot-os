package feature_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/laraveltest"

	"app/domain/authentication"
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

// keptChief is a super administrator in a browser that keeps them signed in.
func keptChief(t *testing.T, client *laraveltest.Client) *tests.Browser {
	t.Helper()
	browser := tests.NewBrowser(t, client.Client)
	answers(t, signInWith(browser, map[string]any{"email": "chief@example.test", "password": tests.CastPassword, "remember": true}), http.StatusAccepted)
	keptCookieOf(t, browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil))

	return browser
}

// A super administrator whose browser keeps them signed in can act as someone. What is
// kept stays theirs: it never signs the browser in as the person, and works as before
// once they leave.
func Test_v1_impersonation_LeavesTheKeptSignInTheAdministrators(t *testing.T) {
	client := tests.New(t)
	browser := keptChief(t, client)
	member := value[string](t, client, `select id::text from public.users where email = 'viewer@example.test'`)
	impersonate := func() {
		t.Helper()
		answers(t, browser.Send(http.MethodPost, "/api/v1/admin/users/"+member+"/impersonation", map[string]any{}, nil), http.StatusNoContent)
		for range 2 {
			res := browser.Send(http.MethodGet, "/api/v1/me", nil, nil)
			answers(t, res, http.StatusOK, `"email":"viewer@example.test"`, `"impersonator":{`)
			if forgets(res, "iot_kept") {
				t.Error("acting as someone drops the kept sign-in")
			}
		}
	}
	self := func() {
		t.Helper()
		answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK, `"email":"chief@example.test"`, `"impersonation":null`)
	}
	impersonate()
	answers(t, browser.Send(http.MethodDelete, "/api/v1/auth/impersonation", nil, nil), http.StatusOK)
	self()
	client.Travel(5 * time.Hour)
	self()

	// A session that lapses while acting as someone comes back as the administrator.
	impersonate()
	client.Travel(5 * time.Hour)
	self()

	// Ending what is kept, from elsewhere, ends the acting too.
	impersonate()
	exec(t, client, `update public.kept_sign_ins set ended_at = now() at time zone 'utc', end_reason = 'signed_out'
		where user_id = (select id from public.users where email = 'chief@example.test')`)
	ends := `select count(*) from public.activity_log where event = 'user.impersonation_ended'`
	before := value[int64](t, client, ends)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)
	if after := value[int64](t, client, ends); after != before+1 {
		t.Errorf("%d ends were recorded for it", after-before)
	}
}

// An impersonation is only as good as the sign-in it started from: whatever ends the super
// administrator's other sign-ins, or takes their role, ends it too, whether or not the
// browser was kept signed in, and the browser does not come back as them.
func Test_v1_impersonation_EndsWithTheAdministratorsOwnSignIn(t *testing.T) {
	const chief = `(select id from public.users where email = 'chief@example.test')`
	bearer := map[string]string{"Origin": tests.Origin, "Authorization": "Bearer nobody"}
	for name, change := range map[string]func(*testing.T, *laraveltest.Client, *tests.Browser){
		"role": func(t *testing.T, client *laraveltest.Client, _ *tests.Browser) {
			exec(t, client, `update public.users set is_super_admin = false where email = 'chief@example.test'`)
		},
		"password": func(t *testing.T, client *laraveltest.Client, _ *tests.Browser) {
			resetPassword(t, client, "chief@example.test")
		},
		"recovery codes": func(t *testing.T, _ *laraveltest.Client, elsewhere *tests.Browser) {
			answers(t, elsewhere.Send(http.MethodPost, "/api/v1/auth/confirm-password", map[string]any{"password": tests.CastPassword}, nil), http.StatusNoContent)
			answers(t, elsewhere.Send(http.MethodPost, "/api/v1/me/two-step/recovery-codes", nil, nil), http.StatusOK)
		},
		"two-step reset": func(t *testing.T, client *laraveltest.Client, _ *tests.Browser) {
			person, err := authentication.Users{}.FindForLogin(client.Context(), "chief@example.test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := authentication.ResetTwoStepFromConsole(client.Context(), person, "Lost phone"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		for _, asked := range []struct {
			kept         bool
			method, path string
			headers      map[string]string
			status       int
		}{
			{false, http.MethodGet, "/api/v1/me", nil, http.StatusUnauthorized},
			{true, http.MethodGet, "/api/v1/me", nil, http.StatusUnauthorized},
			{false, http.MethodGet, "/api/v1/me", bearer, http.StatusUnauthorized},
			{true, http.MethodGet, "/api/v1/me", bearer, http.StatusUnauthorized},
			{false, http.MethodDelete, "/api/v1/auth/impersonation", nil, http.StatusOK},
			{true, http.MethodDelete, "/api/v1/auth/impersonation", nil, http.StatusOK},
		} {
			t.Run(fmt.Sprintf("%s, kept %t, %s, with a token %t", name, asked.kept, asked.method, asked.headers != nil), func(t *testing.T) {
				client := tests.New(t)
				browser := signedInPerson(t, client, "chief@example.test")
				client.Travel(31 * time.Second)
				elsewhere := browser
				if asked.kept {
					browser = keptChief(t, client)
				} else {
					browser = signedInPerson(t, client, "chief@example.test")
				}
				member := value[string](t, client, `select id::text from public.users where email = 'viewer@example.test'`)
				answers(t, browser.Send(http.MethodPost, "/api/v1/admin/users/"+member+"/impersonation", map[string]any{}, nil), http.StatusNoContent)
				answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK, `"email":"viewer@example.test"`)

				change(t, client, elsewhere)
				// Leaving says where to go, and anything else that nobody is signed in.
				res := browser.Send(asked.method, asked.path, nil, asked.headers)
				answers(t, res, asked.status)
				if forgets(res, "iot_kept") != asked.kept {
					t.Errorf("the browser is told to drop what it kept: %t", !asked.kept)
				}
				answers(t, browser.Send(http.MethodDelete, "/api/v1/auth/impersonation", nil, nil), http.StatusUnauthorized)
				answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)
				if live := value[int64](t, client, `select count(*) from public.kept_sign_ins where ended_at is null and user_id = `+chief); live != 0 {
					t.Errorf("%d kept sign-ins are left", live)
				}
				impersonationsEnded(t, client, 1)
			})
		}
	}
}

// What takes nothing away from the super administrator's sign-ins leaves the acting alone.
func Test_v1_impersonation_OutlastsAPasskeyAddedElsewhere(t *testing.T) {
	client := tests.New(t)
	browser := signedInPerson(t, client, "chief@example.test")
	member := value[string](t, client, `select id::text from public.users where email = 'viewer@example.test'`)
	answers(t, browser.Send(http.MethodPost, "/api/v1/admin/users/"+member+"/impersonation", map[string]any{}, nil), http.StatusNoContent)
	exec(t, client, `insert into public.passkeys (user_id, name, credential_id, credential, relying_party_id, created_at, updated_at)
		select id, 'Key', 'first', '{}', 'example.test', now(), now() from public.users where email = 'chief@example.test'`)
	chief, err := authentication.Users{}.FindForLogin(client.Context(), "chief@example.test")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{authentication.PasskeyAdded, authentication.PasskeyRemoved, authentication.RecoveryCodeUsed} {
		if err := authentication.RecordSecurityChange(client.Context(), chief, event, &chief.ID, authentication.SecurityDetails{}); err != nil {
			t.Fatal(err)
		}
	}
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK, `"email":"viewer@example.test"`)
}

// A page sends several requests at once: the end of an impersonation is recorded once,
// whether it was ended or left.
func Test_v1_impersonation_EndsOnceForRequestsAtTheSameTime(t *testing.T) {
	for name, tried := range map[string]struct {
		demoted bool
		method  string
		path    string
		status  int
	}{
		"demoted": {true, http.MethodGet, "/api/v1/me", http.StatusUnauthorized},
		"left":    {false, http.MethodDelete, "/api/v1/auth/impersonation", http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			between := &interruption{}
			client := tests.New(t, between)
			browser := keptChief(t, client)
			member := value[string](t, client, `select id::text from public.users where email = 'viewer@example.test'`)
			answers(t, browser.Send(http.MethodPost, "/api/v1/admin/users/"+member+"/impersonation", map[string]any{}, nil), http.StatusNoContent)
			if tried.demoted {
				exec(t, client, `update public.users set is_super_admin = false where email = 'chief@example.test'`)
			}
			// The second request comes and goes while the first looks at who is acting.
			var second int
			between.next("from public.users where id =", func() { second = browser.Send(tried.method, tried.path, nil, nil).Status })
			answers(t, browser.Send(tried.method, tried.path, nil, nil), tried.status)
			if second != tried.status {
				t.Errorf("the second request answers %d", second)
			}
			impersonationsEnded(t, client, 1)
		})
	}
}

// impersonationsEnded checks that every start is recorded with its end, by the super
// administrator and naming the person.
func impersonationsEnded(t *testing.T, client *laraveltest.Client, want int64) {
	t.Helper()
	for _, event := range []string{"started", "ended"} {
		if got := value[int64](t, client, `select count(*) from public.activity_log where event = ? and causer_id = (select causer_id from public.activity_log
			where event = 'user.impersonation_started' order by id limit 1) and properties->>'email' = 'viewer@example.test'`, "user.impersonation_"+event); got != want {
			t.Errorf("%d impersonations are recorded as %s, not %d", got, event, want)
		}
	}
}

// However the acting ends, the super administrator's push goes with their sign-in here, and
// the end is recorded.
func Test_v1_impersonation_EndsTheAdministratorsPushWithTheirSignIn(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *laraveltest.Client, *tests.Browser){
		"signing out": func(t *testing.T, _ *laraveltest.Client, browser *tests.Browser) {
			answers(t, browser.Send(http.MethodPost, "/api/v1/auth/logout", nil, nil), http.StatusOK)
		},
		"losing the role": func(t *testing.T, client *laraveltest.Client, browser *tests.Browser) {
			exec(t, client, `update public.users set is_super_admin = false where email = 'chief@example.test'`)
			answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, subscription := pushClient(t)
			browser := keptChief(t, client)
			registerPush(t, browser, subscription, "Laptop")
			member := value[string](t, client, `select id::text from public.users where email = 'viewer@example.test'`)
			answers(t, browser.Send(http.MethodPost, "/api/v1/admin/users/"+member+"/impersonation", map[string]any{}, nil), http.StatusNoContent)
			const held = `select count(*) from public.push_devices where user_id = (select id from public.users where email = 'chief@example.test')`
			if got := value[int64](t, client, held); got != 1 {
				t.Fatalf("%d push devices while acting", got)
			}
			end(t, client, browser)
			if got := value[int64](t, client, held); got != 0 {
				t.Errorf("%d push devices are left", got)
			}
			impersonationsEnded(t, client, 1)
		})
	}
}

// Signing in as someone else ends the acting: they are not the administrator's to leave.
func Test_v1_auth_login_EndsAnImpersonation(t *testing.T) {
	client := tests.New(t)
	browser := keptChief(t, client)
	member := value[string](t, client, `select id::text from public.users where email = 'viewer@example.test'`)
	answers(t, browser.Send(http.MethodPost, "/api/v1/admin/users/"+member+"/impersonation", map[string]any{}, nil), http.StatusNoContent)
	keptCookieOf(t, signInWith(browser, map[string]any{"email": keptEmail, "password": tests.CastPassword, "remember": true}))
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK, `"email":"`+keptEmail+`"`, `"impersonation":null`)
	answers(t, browser.Send(http.MethodDelete, "/api/v1/auth/impersonation", nil, nil), http.StatusUnprocessableEntity)
	impersonationsEnded(t, client, 1)
}

// A push device turned on while acting as someone is that person's: removing it does not end
// what the super administrator's browser keeps.
func Test_v1_impersonation_APushDeviceIsNotTiedToTheAdministratorsKeptSignIn(t *testing.T) {
	client, subscription := pushClient(t)
	browser := keptChief(t, client)
	member := value[string](t, client, `select id::text from public.users where email = 'viewer@example.test'`)
	answers(t, browser.Send(http.MethodPost, "/api/v1/admin/users/"+member+"/impersonation", map[string]any{}, nil), http.StatusNoContent)
	uuid := registerPush(t, browser, subscription, "Laptop")
	answers(t, signedInPerson(t, client, "viewer@example.test").Send(http.MethodDelete, pushDevicesPath+"/"+uuid, nil, nil), http.StatusNoContent)
	client.AssertDatabaseHas("public.kept_sign_ins", map[string]any{"user_id": value[int64](t, client, `select id from public.users where email = 'chief@example.test'`), "ended_at": nil})
}
