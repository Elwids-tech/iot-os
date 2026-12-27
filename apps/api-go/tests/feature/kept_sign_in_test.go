package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/cookie"
	"go.laravel.com/crypt"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"
	"golang.org/x/crypto/bcrypt"

	"app/domain/authentication"
	"app/tests"
)

// Behaviour of signing in that only the PHP application's own tests checked.

const newPassword = "a-new-Password-123"

// signInWith signs in with a password on the platform's portal.
func signInWith(browser *tests.Browser, fields map[string]any) *webtest.Response {
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)

	return browser.Send(http.MethodPost, login, fields, nil)
}

// keptOf signs a person in and keeps the browser, and gives the cookie.
func keptOf(t *testing.T, client *laraveltest.Client, email string) string {
	t.Helper()

	return keptCookieOf(t, signInWith(tests.NewBrowser(t, client.Client), map[string]any{"email": email, "password": tests.CastPassword, "remember": true}))
}

// holding is a browser with no session and a kept sign-in's cookie.
func holding(t *testing.T, client *laraveltest.Client, kept string) *tests.Browser {
	t.Helper()
	browser := tests.NewBrowser(t, client.Client)
	browser.Hold("iot_kept", kept)

	return browser
}

// keptParts are the record's uuid and the secret a kept sign-in's cookie holds.
func keptParts(t *testing.T, client *laraveltest.Client, kept string) (id, secret string) {
	t.Helper()
	encrypter, err := crypt.From(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	plain, ok := cookie.Decrypt(encrypter, "iot_kept", kept)
	if id, secret, _ = strings.Cut(plain, "."); !ok || secret == "" {
		t.Fatalf("the kept cookie holds %q", plain)
	}

	return id, secret
}

// resetPassword gives a person a reset token and sets a new password with it.
func resetPassword(t *testing.T, client *laraveltest.Client, email string) {
	t.Helper()
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	hashed, err := authentication.HashPassword(client.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, client, `delete from public.password_reset_tokens where email = ?`, email)
	exec(t, client, `insert into public.password_reset_tokens (email, token, created_at) values (?, ?, now() at time zone 'utc')`, email, hashed)
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	answers(t, browser.Send(http.MethodPost, "/api/v1/auth/reset-password", map[string]any{"token": token, "email": email,
		"password": newPassword, "password_confirmation": newPassword}, nil), http.StatusOK)
}

// Thirty tries a minute from one address, whatever accounts they name.
func Test_v1_auth_login_OneAddressCannotSprayManyAccounts(t *testing.T) {
	client := tests.New(t)
	browser := tests.NewBrowser(t, client.Client)
	browser.Address = "203.0.113.8"
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	try := func(email string) *webtest.Response {
		return browser.Send(http.MethodPost, login, map[string]any{"email": email, "password": "wrong-password"}, nil)
	}
	for i := range 30 {
		answers(t, try("user"+string(rune('a'+i%26))+strings.Repeat("x", i/26)+"@example.test"), http.StatusUnprocessableEntity)
	}
	answers(t, try("admin@example.test"), http.StatusTooManyRequests)

	client.Travel(61 * time.Second)
	answers(t, try("admin@example.test"), http.StatusUnprocessableEntity)
}

// Code tries and password tries share the account's five a minute, and the address is
// the same one however it is typed.
func Test_v1_auth_two_step_CodeTriesCountWithThePasswords(t *testing.T) {
	client := tests.New(t)
	browser := tests.NewBrowser(t, client.Client)
	for _, typed := range []string{"twostep@example.test", " TwoStep@Example.test ", "TWOSTEP@example.test"} {
		signInWith(browser, map[string]any{"email": typed, "password": "wrong-password"})
	}
	answers(t, signInWith(browser, map[string]any{"email": "twostep@example.test", "password": tests.CastPassword}), http.StatusAccepted)
	answers(t, browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": "000001"}, nil), http.StatusUnprocessableEntity)
	answers(t, browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": currentCode(t, client)}, nil), http.StatusTooManyRequests)
	answers(t, signInWith(browser, map[string]any{"email": "twostep@example.test", "password": tests.CastPassword}), http.StatusTooManyRequests)
}

// A code is used up for the person who used it, not for someone whose own code happens to
// be the same six digits at that moment.
func Test_v1_auth_two_step_AUsedCodeIsUsedForOnePersonOnly(t *testing.T) {
	client := tests.New(t)
	steps := int64(1)
	for codeFor(t, client, twoStepSecret, steps) != codeFor(t, client, managerSecret, steps) {
		steps++
	}
	client.Travel(time.Duration(steps) * 30 * time.Second)
	signedInPerson(t, client, "twostep@example.test")
	again := tests.NewBrowser(t, client.Client)
	again.SignIn("twostep@example.test")
	answers(t, again.Send(http.MethodPost, twoStepPath, map[string]any{"code": currentCode(t, client)}, nil), http.StatusUnprocessableEntity)
	signedInPerson(t, client, "manager@example.test")
}

// A setup nobody confirmed asks for no code, and a new password leaves a confirmed one on.
func Test_v1_auth_login_AsksForACodeOnlyWhileTwoStepIsConfirmed(t *testing.T) {
	client := tests.New(t)
	resetPassword(t, client, "twostep@example.test")
	browser := tests.NewBrowser(t, client.Client)
	answers(t, signInWith(browser, map[string]any{"email": "twostep@example.test", "password": newPassword}), http.StatusAccepted)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)

	exec(t, client, `update public.users set two_factor_confirmed_at = null where email = 'twostep@example.test'`)
	answers(t, signInWith(browser, map[string]any{"email": "twostep@example.test", "password": newPassword}), http.StatusOK)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK)
}

// The kept cookie signs in only as the record its secret belongs to.
func Test_v1_me_AKeptSignInNeedsItsOwnSecret(t *testing.T) {
	client := tests.New(t)
	_, secret := keptParts(t, client, keptOf(t, client, keptEmail))
	id, _ := keptParts(t, client, keptOf(t, client, "admin@example.test"))
	encrypter, err := crypt.From(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, forged := range []string{id + "." + secret, id + "." + strings.Repeat("a", 64), "not-a-uuid." + secret, id, id + ".", ""} {
		answers(t, holding(t, client, cookie.Encrypt(encrypter, "iot_kept", forged)).Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)
	}
	if used := value[int64](t, client, `select count(*) from public.kept_sign_ins where uuid = ?::uuid and last_used_at is not null`, id); used != 0 {
		t.Error("a forged cookie counted as a use")
	}
}

// Signing out ends that browser's kept sign-in alone, and signing in again replaces it.
func Test_v1_auth_logout_EndsOnlyThisBrowsersKeptSignIn(t *testing.T) {
	client := tests.New(t)
	laptop, phone := keptOf(t, client, keptEmail), keptOf(t, client, keptEmail)

	leaving := holding(t, client, phone)
	leaving.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	answers(t, leaving.Send(http.MethodPost, "/api/v1/auth/logout", nil, nil), http.StatusOK)
	answers(t, holding(t, client, phone).Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)
	answers(t, holding(t, client, laptop).Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK)

	res := signInWith(holding(t, client, laptop), map[string]any{"email": keptEmail, "password": tests.CastPassword})
	answers(t, res, http.StatusOK)
	if !forgets(res, "iot_kept") {
		t.Error("a sign-in that does not keep the browser left the old cookie")
	}
	answers(t, holding(t, client, laptop).Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)
}

// A use on the 29th day does not make a kept sign-in last longer.
func Test_v1_me_UsingAKeptSignInDoesNotExtendIt(t *testing.T) {
	client := tests.New(t)
	kept := keptOf(t, client, keptEmail)
	id, _ := keptParts(t, client, kept)
	expires := func() string {
		return value[string](t, client, `select expires_at::text from public.kept_sign_ins where uuid = ?::uuid`, id)
	}
	before := expires()
	client.Travel(29 * 24 * time.Hour)
	browser := holding(t, client, kept)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK)
	if after := expires(); after != before {
		t.Errorf("a use moved the expiry from %s to %s", before, after)
	}
	client.Travel(24*time.Hour + time.Minute)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)
	answers(t, holding(t, client, kept).Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)
}

// A request with a bearer token, or from no page of ours, never resumes a kept sign-in.
func Test_v1_me_IgnoresTheKeptCookieOutsideThePortal(t *testing.T) {
	client := tests.New(t)
	kept := keptOf(t, client, keptEmail)
	for _, headers := range []map[string]string{{"Origin": tests.Origin, "Authorization": "Bearer an-access-token"}, {}} {
		answers(t, holding(t, client, kept).Send(http.MethodGet, "/api/v1/me", nil, headers), http.StatusUnauthorized)
	}
	id, _ := keptParts(t, client, kept)
	client.AssertDatabaseHas("public.kept_sign_ins", map[string]any{"uuid": id, "last_used_at": nil, "ended_at": nil})
}

// After hours idle the first change is refused for its token and does nothing; a read
// resumes the kept sign-in with a new token, and then it goes through.
func Test_v1_notifications_preferences_AfterTheSessionLapsed(t *testing.T) {
	client := tests.New(t)
	browser := holding(t, client, keptOf(t, client, keptEmail))
	const path = "/api/v1/notifications/preferences"
	browser.SendToken = false
	answers(t, browser.Send(http.MethodPut, path, map[string]any{}, nil), 419)

	browser.SendToken = true
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK, keptEmail)
	res := browser.Send(http.MethodGet, path, nil, nil)
	answers(t, res, http.StatusOK)
	var held struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Body), &held); err != nil {
		t.Fatal(err)
	}
	answers(t, browser.Send(http.MethodPut, path, held.Data, nil), http.StatusOK)
}

// A new password ends every kept sign-in and session of the person, and nobody else's.
func Test_v1_auth_reset_password_EndsNobodyElsesSignIns(t *testing.T) {
	client := tests.New(t)
	laptop, phone, others := keptOf(t, client, keptEmail), keptOf(t, client, keptEmail), keptOf(t, client, "admin@example.test")
	resumed := holding(t, client, laptop)
	answers(t, resumed.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK)

	resetPassword(t, client, keptEmail)
	for _, browser := range []*tests.Browser{resumed, holding(t, client, laptop), holding(t, client, phone)} {
		answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)
	}
	answers(t, holding(t, client, others).Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK)
}

// Asking for a link, and trying one, take as long for an address nobody has: hashing the
// token takes longer than the least time these answers take.
func Test_v1_auth_password_recovery_TakesAsLongForAnAddressNobodyHas(t *testing.T) {
	// So costly that a hash is several times that least time, on any machine.
	client := tests.NewWithEnv(t, map[string]string{"BCRYPT_ROUNDS": "14"})
	exec(t, client, `delete from public.password_reset_tokens`)
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	took := func(path string, body map[string]any, status int) time.Duration {
		t.Helper()
		started := time.Now()
		answers(t, browser.Send(http.MethodPost, "/api/v1/auth/"+path, body, nil), status)

		return time.Since(started)
	}
	wrong := func(email string) map[string]any {
		return map[string]any{"token": strings.Repeat("0", 64), "email": email, "password": "another-long-password", "password_confirmation": "another-long-password"}
	}
	const nobody = "no-account-here@example.test"
	// Only a floor: a busy machine makes a request slower, never quicker than its hash.
	// The quickest of three is what a hash costs here, and half of it is well over the
	// time an answer without one takes.
	hashing := time.Hour
	for range 3 {
		started := time.Now()
		if _, err := bcrypt.GenerateFromPassword([]byte("any"), 14); err != nil {
			t.Fatal(err)
		}
		hashing = min(hashing, time.Since(started))
	}
	for asked, spent := range map[string]time.Duration{
		"a link":                        took("forgot-password", map[string]any{"email": resetEmail}, http.StatusOK),
		"a link for nobody":             took("forgot-password", map[string]any{"email": nobody}, http.StatusOK),
		"a second link within a minute": took("forgot-password", map[string]any{"email": resetEmail}, http.StatusOK),
		"a reset":                       took("reset-password", wrong(resetEmail), http.StatusUnprocessableEntity),
		"a reset for nobody":            took("reset-password", wrong(nobody), http.StatusUnprocessableEntity),
	} {
		if spent < hashing/2 {
			t.Errorf("%s took %v, less than a hash (%v)", asked, spent, hashing)
		}
	}
}

// A reset link signs its holder in as the person: the queue does not hold it in the clear.
func Test_v1_auth_forgot_password_QueuesTheLinkEncrypted(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"QUEUE_CONNECTION": "database"})
	exec(t, client, `delete from public.password_reset_tokens`)
	exec(t, client, `delete from api_go.jobs`)
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	answers(t, browser.Send(http.MethodPost, "/api/v1/auth/forgot-password", map[string]any{"email": resetEmail}, nil), http.StatusOK)

	payload := value[string](t, client, `select payload::text from api_go.jobs where queue = 'alerts'`)
	for _, clear := range []string{"reset-password", "token=", resetEmail, "Reset your"} {
		if strings.Contains(payload, clear) {
			t.Errorf("the queued mail shows %q: %.300s", clear, payload)
		}
	}
}

// An organization that requires a second step requires it in every organization of its
// people, of nobody else, and no longer once they left it.
func Test_organization_two_step_AppliesInEveryOrganizationOfThePerson(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `insert into public.organization_user (organization_id, user_id)
		select o.id, u.id from public.organizations o, public.users u where o.slug in ('zenith-depot', 'harbour-shop') and u.email = ? on conflict do nothing`, keptEmail)
	context := func(slug string) string {
		return "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = ?`, slug) + "/context"
	}
	person, colleague := signedInPerson(t, client, keptEmail), signedInPerson(t, client, "nobody@example.test")
	answers(t, person.Send(http.MethodGet, context("harbour-shop"), nil, nil), http.StatusOK)

	exec(t, client, `update public.organizations set two_step_required = true where slug = 'zenith-depot'`)
	for _, slug := range []string{"harbour-shop", "zenith-depot"} {
		answers(t, person.Send(http.MethodGet, context(slug), nil, nil), http.StatusForbidden, `"code":"two_step_setup_required"`)
	}
	answers(t, person.Send(http.MethodGet, "/api/v1/me/security", nil, nil), http.StatusOK, `"required":true`, `"name":"Zenith Depot"`)
	answers(t, colleague.Send(http.MethodGet, context("harbour-shop"), nil, nil), http.StatusOK)

	exec(t, client, `delete from public.organization_user where user_id = (select id from public.users where email = ?)
		and organization_id = (select id from public.organizations where slug = 'zenith-depot')`, keptEmail)
	answers(t, person.Send(http.MethodGet, context("harbour-shop"), nil, nil), http.StatusOK)
}

// A setup begun and not confirmed can be dropped, required or not.
func Test_v1_me_two_step_destroy_DropsAnUnconfirmedSetupWhileRequired(t *testing.T) {
	client := tests.New(t)
	browser := signedInPerson(t, client, requiredEmail)
	answers(t, browser.Send(http.MethodPost, "/api/v1/auth/confirm-password", map[string]any{"password": tests.CastPassword}, nil), http.StatusNoContent)
	answers(t, browser.Send(http.MethodPost, setupPath, nil, nil), http.StatusOK)
	answers(t, browser.Send(http.MethodDelete, setupPath, nil, nil), http.StatusNoContent)
	client.AssertDatabaseHas("public.users", map[string]any{"email": requiredEmail, "two_factor_secret": nil})
}

// Someone new who joins an organization that requires a second step is signed in, and
// sent to set one up before anything else.
func Test_v1_invitations_accept_SendsANewPersonToSetTwoStepUp(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `update public.organizations set two_step_required = true where slug = 'acme-manufacturing'`)
	exec(t, client, `insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, expires_at, created_at, updated_at)
		select gen_random_uuid(), o.id, 'new.member@example.test', json_build_array(r.id), encode(sha256('setup-token'), 'hex'), now() + interval '7 days', now(), now()
		from public.organizations o join public.roles r on r.organization_id = o.id and r.name = 'member' where o.slug = 'acme-manufacturing'`)
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	answers(t, browser.Send(http.MethodPost, "/api/v1/invitations/setup-token/accept", map[string]any{"name": "New Member",
		"password": "safe-password", "password_confirmation": "safe-password"}, nil), http.StatusOK, `"two_step_setup_required":true`)
	acme := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	answers(t, browser.Send(http.MethodGet, "/api/v1/organizations/"+acme+"/context", nil, nil), http.StatusForbidden, `"code":"two_step_setup_required"`)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me/security", nil, nil), http.StatusOK, `"required":true`)
}

// A second step is asked of people: what an agent or an application holds keeps working
// when their organization starts to require one.
func Test_organization_two_step_LeavesAgentAndApplicationTokensAlone(t *testing.T) {
	client, keys := setupDrafting(t)
	agent := newDrafting(t, client, keys, "admin@example.test", "read")
	exec(t, client, `insert into public.integration_applications (id, uuid, organization_id, name, abilities, device_uuids, entity_uuids, created_at, updated_at)
		select 97001, gen_random_uuid(), id, 'Twin', '["entities:read"]', '[]', '[]', now(), now() from public.organizations where slug = 'acme-manufacturing'`)
	exec(t, client, `insert into public.personal_access_tokens (id, tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at)
		values (97001, 'App\Domain\Integrations\Models\IntegrationApplication', 97001, 'test', encode(sha256('an-application-secret'), 'hex'), '["entities:read"]',
			(now() at time zone 'utc') + interval '1 day', now(), now())`)
	exec(t, client, `update public.organizations set two_step_required = true where slug = 'acme-manufacturing'`)

	if tools := agent.list(); len(tools) == 0 {
		t.Error("the agent is offered no tools")
	}
	script := tests.NewBrowser(t, client.Client)
	answers(t, script.Send(http.MethodGet, "/api/integration/v1/organizations/"+agent.org+"/sites", nil,
		map[string]string{"Authorization": "Bearer 97001|an-application-secret"}), http.StatusOK)
}
