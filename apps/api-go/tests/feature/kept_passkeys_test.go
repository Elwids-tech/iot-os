package feature_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/webtest"

	"app/tests"
)

// Passkeys where only the PHP application's own tests checked them: on portal
// addresses, whose passkeys belong to their domain, and what an answer must be for.

// softPasskey is an authenticator holding one ES256 passkey, for pages at any origin.
type softPasskey struct {
	t      *testing.T
	key    *ecdsa.PrivateKey
	id     []byte
	handle string
	count  uint32
}

func newSoftPasskey(t *testing.T, id string) *softPasskey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	return &softPasskey{t: t, key: key, id: []byte(id)}
}

// ceremonyOptions are the parts of WebAuthn options a passkey answers.
type ceremonyOptions struct {
	Options struct {
		RP        struct{ ID string } `json:"rp"`
		User      struct{ ID string } `json:"user"`
		RPID      string              `json:"rpId"`
		Challenge string              `json:"challenge"`
		Allow     []any               `json:"allowCredentials"`
		Exclude   []any               `json:"excludeCredentials"`
	} `json:"options"`
}

func optionsOf(t *testing.T, res *webtest.Response) ceremonyOptions {
	t.Helper()
	answers(t, res, http.StatusOK)
	var options ceremonyOptions
	if err := json.Unmarshal([]byte(res.Body), &options); err != nil {
		t.Fatal(err)
	}

	return options
}

func (p *softPasskey) client(kind, challenge, origin string) []byte {
	data, err := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": origin, "crossOrigin": false})
	if err != nil {
		p.t.Fatal(err)
	}

	return data
}

func (p *softPasskey) data(party string, flags byte) []byte {
	hashed := sha256.Sum256([]byte(party))

	return binary.BigEndian.AppendUint32(append(hashed[:], flags), p.count)
}

func (p *softPasskey) credential(response map[string]any) map[string]any {
	id := base64.RawURLEncoding.EncodeToString(p.id)

	return map[string]any{"id": id, "rawId": id, "type": "public-key", "response": response, "clientExtensionResults": map[string]any{}}
}

// register makes the passkey for creation options, with "none" attestation.
func (p *softPasskey) register(options ceremonyOptions, origin string) map[string]any {
	p.handle = options.Options.User.ID
	point, err := p.key.PublicKey.Bytes()
	if err != nil {
		p.t.Fatal(err)
	}
	data := append(p.data(options.Options.RP.ID, 0x45), make([]byte, 16)...)
	data = append(binary.BigEndian.AppendUint16(data, uint16(len(p.id))), p.id...)
	// The public key in COSE: {1: 2, 3: -7, -1: 1, -2: x, -3: y}.
	data = append(data, 0xa5, 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21, 0x58, 0x20)
	data = append(append(append(data, point[1:33]...), 0x22, 0x58, 0x20), point[33:]...)
	attestation := slices.Concat([]byte("\xa3\x63fmt\x64none\x67attStmt\xa0\x68authData\x58"), []byte{byte(len(data))}, data)

	return p.credential(map[string]any{"attestationObject": base64.RawURLEncoding.EncodeToString(attestation),
		"clientDataJSON": base64.RawURLEncoding.EncodeToString(p.client("webauthn.create", options.Options.Challenge, origin))})
}

// sign answers request options from a page at the origin.
func (p *softPasskey) sign(options ceremonyOptions, origin string) map[string]any {
	p.count++
	client, data := p.client("webauthn.get", options.Options.Challenge, origin), p.data(options.Options.RPID, 0x05)
	hashed := sha256.Sum256(client)
	signed := sha256.Sum256(append(slices.Clone(data), hashed[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, p.key, signed[:])
	if err != nil {
		p.t.Fatal(err)
	}

	return p.credential(map[string]any{"authenticatorData": base64.RawURLEncoding.EncodeToString(data), "signature": base64.RawURLEncoding.EncodeToString(signature),
		"clientDataJSON": base64.RawURLEncoding.EncodeToString(client), "userHandle": p.handle})
}

// page is where a browser's requests come from: the platform's portal, a custom domain
// or a name under the platform's domain.
type page struct {
	origin  string
	headers map[string]string
}

var (
	platformPage = page{tests.Origin, nil}
	securePage   = page{"https://app.example.test", map[string]string{"Origin": "https://app.example.test", "X-Forwarded-Proto": "https"}}
	domainPage   = page{"https://monitor.example.test", map[string]string{"Host": "monitor.example.test", "Origin": "https://monitor.example.test",
		"X-Portal-Address": "monitor.example.test", "X-Forwarded-Proto": "https"}}
	namePage = page{"https://acme.portal.example.test", map[string]string{"Origin": "https://acme.portal.example.test", "X-Forwarded-Proto": "https"}}
)

// passwordAt signs in with the password at a page.
func (p page) passwordAt(browser *tests.Browser, email string) *webtest.Response {
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, p.headers)

	return browser.Send(http.MethodPost, login, map[string]any{"email": email, "password": tests.CastPassword}, p.headers)
}

// add adds a new passkey at a page, for a person whose password alone signs them in.
func (p page) add(t *testing.T, client *laraveltest.Client, email string) *softPasskey {
	t.Helper()
	browser := tests.NewBrowser(t, client.Client)
	answers(t, p.passwordAt(browser, email), http.StatusOK)
	answers(t, browser.Send(http.MethodPost, "/api/v1/auth/confirm-password", map[string]any{"password": tests.CastPassword}, p.headers), http.StatusNoContent)
	passkey := newSoftPasskey(t, email+p.origin)
	options := optionsOf(t, browser.Send(http.MethodGet, addPasskeyOptions, nil, p.headers))
	answers(t, browser.Send(http.MethodPost, addPasskey, map[string]any{"name": "Laptop", "credential": passkey.register(options, p.origin)}, p.headers),
		http.StatusCreated, `"relying_party_id":"`+options.Options.RP.ID+`"`, `"usable_here":true`)

	return passkey
}

// signIn answers a page's sign-in options with a passkey.
func (p page) signIn(t *testing.T, browser *tests.Browser, passkey *softPasskey) *webtest.Response {
	t.Helper()
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, p.headers)
	options := optionsOf(t, browser.Send(http.MethodGet, passkeySignInOptions, nil, p.headers))

	return browser.Send(http.MethodPost, passkeySignIn, map[string]any{"credential": passkey.sign(options, p.origin)}, p.headers)
}

func secureAddresses(t *testing.T) *laraveltest.Client {
	t.Helper()

	return addressClient(t, map[string]string{"FRONTEND_URL": "https://app.example.test", "ADMIN_FRONTEND_URL": "https://admin.example.test",
		"PASSKEYS_RP_ID": "example.test", "SANCTUM_STATEFUL_DOMAINS": "app.example.test", "TRUSTED_PROXIES": "198.51.100.0/24"})
}

func Test_v1_me_passkeys_APasskeyMadeAtACustomDomainBelongsToIt(t *testing.T) {
	client := secureAddresses(t)
	mails := mailtest.New(client)
	passkey := domainPage.add(t, client, "admin@example.test")
	// The notice of it comes from the address, in its brand.
	if queued := mails.QueuedEmails(); len(queued) != 1 || queued[0].Email.From.Name != "Acme Monitor" ||
		!strings.Contains(queued[0].Email.Text, "https://monitor.example.test/account/security") {
		t.Errorf("mailed: %+v", queued)
	}
	client.AssertDatabaseHas("public.passkeys", map[string]any{"name": "Laptop", "relying_party_id": "monitor.example.test"})
	answers(t, domainPage.signIn(t, tests.NewBrowser(t, client.Client), passkey), http.StatusOK, `"email":"admin@example.test"`)

	// On the platform it is listed with its domain, and signs nobody in.
	platform := tests.NewBrowser(t, client.Client)
	answers(t, securePage.passwordAt(platform, "admin@example.test"), http.StatusOK)
	answers(t, platform.Send(http.MethodGet, "/api/v1/me/security", nil, securePage.headers), http.StatusOK, `"relying_party_id":"monitor.example.test"`, `"usable_here":false`)
	guest := tests.NewBrowser(t, client.Client)
	answers(t, securePage.signIn(t, guest, passkey), http.StatusUnprocessableEntity)
	answers(t, guest.Send(http.MethodGet, "/api/v1/me", nil, securePage.headers), http.StatusUnauthorized)
}

func Test_v1_me_passkeys_ThePlatformsPasskeyIsNotOfferedAtACustomDomain(t *testing.T) {
	client := secureAddresses(t)
	passkey := securePage.add(t, client, "admin@example.test")
	client.AssertDatabaseHas("public.passkeys", map[string]any{"name": "Laptop", "relying_party_id": "example.test"})

	browser := tests.NewBrowser(t, client.Client)
	answers(t, domainPage.passwordAt(browser, "admin@example.test"), http.StatusOK)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me/security", nil, domainPage.headers), http.StatusOK, `"relying_party_id":"example.test"`, `"usable_here":false`, `"available":true`)
	if options := optionsOf(t, browser.Send(http.MethodGet, confirmPasskeyOptions, nil, domainPage.headers)); len(options.Options.Allow) != 0 {
		t.Errorf("the domain offers %v to confirm with", options.Options.Allow)
	}
	answers(t, browser.Send(http.MethodPost, "/api/v1/auth/confirm-password", map[string]any{"password": tests.CastPassword}, domainPage.headers), http.StatusNoContent)
	if options := optionsOf(t, browser.Send(http.MethodGet, addPasskeyOptions, nil, domainPage.headers)); len(options.Options.Exclude) != 0 {
		t.Errorf("the domain does not let %v be added there", options.Options.Exclude)
	}
	guest := tests.NewBrowser(t, client.Client)
	answers(t, domainPage.signIn(t, guest, passkey), http.StatusUnprocessableEntity)
	answers(t, guest.Send(http.MethodGet, "/api/v1/me", nil, domainPage.headers), http.StatusUnauthorized)

	// A name under the platform's domain shares its passkeys.
	answers(t, namePage.signIn(t, tests.NewBrowser(t, client.Client), passkey), http.StatusOK, `"kind":"name"`)
}

// Where the person's only second step cannot be asked for, a required one is not
// skipped: the password alone does not get in.
func Test_v1_auth_login_ARequiredSecondStepIsNotSkippedWhereThePasskeyCannotAnswer(t *testing.T) {
	client := secureAddresses(t)
	passkey := securePage.add(t, client, "viewer@example.test")
	exec(t, client, `update public.organizations set two_step_required = true where slug = 'acme-manufacturing'`)

	platform := tests.NewBrowser(t, client.Client)
	answers(t, securePage.passwordAt(platform, "viewer@example.test"), http.StatusAccepted, `"methods":["passkey"]`)
	answers(t, platform.Send(http.MethodGet, "/api/v1/me", nil, securePage.headers), http.StatusUnauthorized)
	answers(t, platform.Send(http.MethodPost, twoStepPath, map[string]any{"code": "123456"}, securePage.headers), http.StatusUnprocessableEntity)
	answers(t, securePage.signIn(t, platform, passkey), http.StatusOK, `"two_step_setup_required":false`)

	domain := tests.NewBrowser(t, client.Client)
	answers(t, domainPage.passwordAt(domain, "viewer@example.test"), http.StatusForbidden, `"code":"second_step_elsewhere"`)
	answers(t, domain.Send(http.MethodGet, "/api/v1/me", nil, domainPage.headers), http.StatusUnauthorized)
	wrong := domain.Send(http.MethodPost, login, map[string]any{"email": "viewer@example.test", "password": "wrong-password"}, domainPage.headers)
	answers(t, wrong, http.StatusUnprocessableEntity, `"errors"`)

	// Required of nobody, the password is enough again.
	exec(t, client, `update public.organizations set two_step_required = false where slug = 'acme-manufacturing'`)
	answers(t, securePage.passwordAt(tests.NewBrowser(t, client.Client), "viewer@example.test"), http.StatusOK)
}

// An answer counts only from one of the deployment's pages and for the challenge this
// browser was given, once.
func Test_v1_auth_passkeys_AnAnswerIsForThisPageAndChallenge(t *testing.T) {
	client := tests.New(t)
	passkey := platformPage.add(t, client, "admin@example.test")
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	ask := func() ceremonyOptions {
		return optionsOf(t, browser.Send(http.MethodGet, passkeySignInOptions, nil, nil))
	}
	send := func(credential map[string]any) *webtest.Response {
		return browser.Send(http.MethodPost, passkeySignIn, map[string]any{"credential": credential}, nil)
	}

	answers(t, send(passkey.sign(ask(), "https://phishing.example.com")), http.StatusUnprocessableEntity, `"credential"`)
	other := ask()
	other.Options.Challenge = "b3RoZXItY2hhbGxlbmdl"
	answers(t, send(passkey.sign(other, tests.Origin)), http.StatusUnprocessableEntity, `"credential"`)
	options := ask()
	answered := passkey.sign(options, tests.Origin)
	answers(t, send(answered), http.StatusOK)
	answers(t, browser.Send(http.MethodPost, "/api/v1/auth/logout", nil, nil), http.StatusOK)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	answers(t, send(answered), http.StatusUnprocessableEntity, `"credential"`)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)

	// The options are limited to six a minute, and open again after it.
	for range 3 {
		ask()
	}
	answers(t, browser.Send(http.MethodGet, passkeySignInOptions, nil, nil), http.StatusTooManyRequests)
	client.Travel(61 * time.Second)
	ask()
}

// A passkey counts as both steps: the password step offers it, and signing in with it
// replaces the sign-in that waits for a code.
func Test_v1_auth_passkeys_ReplacesAPendingSignIn(t *testing.T) {
	client := tests.New(t)
	passkey := platformPage.add(t, client, "admin@example.test")
	exec(t, client, `update public.users set (two_factor_secret, two_factor_recovery_codes, two_factor_confirmed_at) =
		(select two_factor_secret, two_factor_recovery_codes, two_factor_confirmed_at from public.users where email = 'twostep@example.test')
		where email = 'admin@example.test'`)
	browser := tests.NewBrowser(t, client.Client)
	answers(t, browser.SignIn("admin@example.test"), http.StatusAccepted, `"methods":["code","recovery_code","passkey"]`)
	answers(t, platformPage.signIn(t, browser, passkey), http.StatusOK)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK, `"email":"admin@example.test"`)
	answers(t, browser.Send(http.MethodPost, "/api/v1/auth/logout", nil, nil), http.StatusOK)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	answers(t, browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": currentCode(t, client)}, nil), http.StatusUnprocessableEntity)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)
}

// Nobody adds a passkey that is someone else's, and adding one leaves the person's
// other sign-ins as they are.
func Test_v1_me_passkeys_store_CannotClaimSomeoneElses(t *testing.T) {
	client := tests.New(t)
	elsewhere := holding(t, client, keptOf(t, client, "admin@example.test"))
	answers(t, elsewhere.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK)
	passkey := platformPage.add(t, client, "admin@example.test")
	answers(t, elsewhere.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK)

	vik := signedInPerson(t, client, "viewer@example.test")
	answers(t, vik.Send(http.MethodPost, "/api/v1/auth/confirm-password", map[string]any{"password": tests.CastPassword}, nil), http.StatusNoContent)
	thief := newSoftPasskey(t, string(passkey.id))
	options := optionsOf(t, vik.Send(http.MethodGet, addPasskeyOptions, nil, nil))
	answers(t, vik.Send(http.MethodPost, addPasskey, map[string]any{"name": "Mine now", "credential": thief.register(options, tests.Origin)}, nil),
		http.StatusUnprocessableEntity, `"credential"`)
	if owner := value[string](t, client, `select string_agg(u.email, ' ') from public.passkeys p join public.users u on u.id = p.user_id where p.name in ('Laptop', 'Mine now')`); owner != "admin@example.test" {
		t.Errorf("the passkey is %s's", owner)
	}
	answers(t, platformPage.signIn(t, tests.NewBrowser(t, client.Client), passkey), http.StatusOK, `"email":"admin@example.test"`)
}
