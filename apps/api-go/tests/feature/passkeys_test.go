package feature_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	osexec "os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/webtest"

	"app/tests"
)

// Passkeys (spec 041, T045; spec 034), replayed against what the PHP application
// answered. The passkey is the software one the recorder used
// (tooling/api-go/passkey-authenticator.php), so what this build stores is compared with
// what PHP stored, and a passkey either build added signs in on the other. Options carry
// a random challenge: those answers are compared but for it.

const (
	passkeyEmail          = "passkey@example.test"
	addPasskeyOptions     = "/api/v1/me/passkeys/options"
	addPasskey            = "/api/v1/me/passkeys"
	passkeySignInOptions  = "/api/v1/auth/passkeys/options"
	passkeySignIn         = "/api/v1/auth/passkeys"
	confirmPasskeyOptions = "/api/v1/auth/confirm-passkey/options"
	confirmPasskey        = "/api/v1/auth/confirm-passkey"
)

var challengeShape = regexp.MustCompile(`\A[A-Za-z0-9_-]{43}\z`)

// passkeyOptions checks an options answer against the recorded one but for its
// challenge, and gives the options for the authenticator.
func passkeyOptions(t *testing.T, name string, res *webtest.Response) string {
	t.Helper()
	var got, want map[string]map[string]any
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil || got["options"] == nil {
		t.Fatalf("example %s: no options in %d %s", name, res.Status, res.Body)
	}
	if err := json.Unmarshal(tests.Recorded(t, name).Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	options, err := json.Marshal(got["options"])
	if err != nil {
		t.Fatal(err)
	}
	if challenge, _ := got["options"]["challenge"].(string); !challengeShape.MatchString(challenge) {
		t.Fatalf("example %s: the challenge is %q", name, challenge)
	}
	got["options"]["challenge"] = want["options"]["challenge"]
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	copied := *res
	copied.Body = string(body)
	tests.Matches(t, name, &copied)

	return string(options)
}

// addedAs gives an answer that adds a passkey with the recorded one's id and time, once
// its own are a number and a time in the same form: the database numbers passkeys on.
func addedAs(t *testing.T, name string, res *webtest.Response) *webtest.Response {
	t.Helper()
	var got, want map[string]map[string]any
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil || got["data"] == nil {
		t.Fatalf("example %s: no passkey in %d %s", name, res.Status, res.Body)
	}
	if err := json.Unmarshal(tests.Recorded(t, name).Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	if _, isNumber := got["data"]["id"].(float64); !isNumber {
		t.Fatalf("example %s: the id is %v", name, got["data"]["id"])
	}
	if at, _ := got["data"]["created_at"].(string); !regexp.MustCompile(`\A\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ\z`).MatchString(at) {
		t.Fatalf("example %s: created_at is %q", name, at)
	}
	got["data"]["id"], got["data"]["created_at"] = want["data"]["id"], want["data"]["created_at"]
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	copied := *res
	copied.Body = string(body)

	return &copied
}

// authenticator answers options as the recorder's passkey does; env makes it another
// passkey (PASSKEY_PHRASE, PASSKEY_CREDENTIAL_ID).
func authenticator(t *testing.T, env []string, args ...string) json.RawMessage {
	t.Helper()
	command := osexec.Command("php", append([]string{filepath.Join(tests.Root(), "tooling", "api-go", "passkey-authenticator.php")}, args...)...)
	command.Env = append(os.Environ(), env...)
	out, err := command.Output()
	if err != nil {
		t.Fatalf("the passkey failed: %v\n%s", err, out)
	}

	return json.RawMessage(out)
}

// handleOf is the person's handle as creation options give it.
func handleOf(t *testing.T, options string) string {
	t.Helper()
	var parsed struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(options), &parsed); err != nil {
		t.Fatal(err)
	}
	handle, err := base64.RawURLEncoding.DecodeString(parsed.User.ID)
	if err != nil {
		t.Fatal(err)
	}

	return string(handle)
}

// passkeyEffects compares what the passkeys left with what they left on PHP, read by the
// same query. The mails PHP left on the `alerts` queue are the ones queued here.
func passkeyEffects(t *testing.T, client *laraveltest.Client, mails *mailtest.Fake, name string) {
	t.Helper()
	effects := tests.Recorded(t, name)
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
	alerts := 0
	for _, queued := range mails.QueuedEmails() {
		if queued.Queue == "alerts" {
			alerts++
		}
	}
	got.(map[string]any)["mails"] = float64(alerts)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: this build left %v\nPHP left %v", name, got, want)
	}
}

func Test_v1_me_passkeys_AddSignInConfirmAndRemove(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("passkeys.add.guest")

	// Adding one, behind a confirmed password.
	session := tests.NewBrowser(t, client.Client)
	session.Replay("passkeys.add.login.csrf-cookie")
	session.Replay("passkeys.add.login")
	session.Replay("passkeys.add.unconfirmed")
	session.Replay("passkeys.store.unconfirmed")
	session.Replay("passkeys.add.confirm-password")
	session.Replay("passkeys.store.no-options")
	options := passkeyOptions(t, "passkeys.add.options", session.Send(http.MethodGet, addPasskeyOptions, nil, nil))
	handle := handleOf(t, options)
	for _, name := range []string{"empty", "long", "blank", "number", "shape", "format"} {
		session.Replay("passkeys.store.check." + name)
	}
	// Made for PHP's options, not these: PHP fails with a server error, and so does this.
	tests.ExpectServerError(t)
	session.Replay("passkeys.store.wrong-challenge")
	options = passkeyOptions(t, "passkeys.add.options.again", session.Send(http.MethodGet, addPasskeyOptions, nil, nil))
	tests.Matches(t, "passkeys.store", addedAs(t, "passkeys.store", session.Send(http.MethodPost, addPasskey,
		map[string]any{"name": "  Work laptop  ", "credential": authenticator(t, nil, "register", options)}, nil)))
	passkeyEffects(t, client, mails, "passkeys.store.effects")
	options = passkeyOptions(t, "passkeys.add.options.third", session.Send(http.MethodGet, addPasskeyOptions, nil, nil))
	tests.Matches(t, "passkeys.store.duplicate", session.Send(http.MethodPost, addPasskey,
		map[string]any{"name": "Again", "credential": authenticator(t, nil, "register", options)}, nil))

	// Signing in with it: what is sent is checked from one address, the passkey from another.
	checking := tests.NewBrowser(t, client.Client)
	checking.Replay("passkeys.sign-in.check.csrf-cookie")
	checking.Replay("passkeys.sign-in.no-options")
	passkeyOptions(t, "passkeys.sign-in.check.options", checking.Send(http.MethodGet, passkeySignInOptions, nil, nil))
	for _, name := range []string{"empty", "shape", "remember"} {
		checking.Replay("passkeys.sign-in.check." + name)
	}

	signing := tests.NewBrowser(t, client.Client)
	signing.Replay("passkeys.sign-in.csrf-cookie")
	options = passkeyOptions(t, "passkeys.sign-in.options", signing.Send(http.MethodGet, passkeySignInOptions, nil, nil))
	tests.Matches(t, "passkeys.sign-in.unknown", signing.Send(http.MethodPost, passkeySignIn,
		map[string]any{"credential": authenticator(t, []string{"PASSKEY_CREDENTIAL_ID=a passkey nobody added"}, "sign", options, handle)}, nil))
	options = passkeyOptions(t, "passkeys.sign-in.options.again", signing.Send(http.MethodGet, passkeySignInOptions, nil, nil))
	tests.Matches(t, "passkeys.sign-in.forged", signing.Send(http.MethodPost, passkeySignIn,
		map[string]any{"credential": authenticator(t, []string{"PASSKEY_PHRASE=another key"}, "sign", options, handle)}, nil))
	options = passkeyOptions(t, "passkeys.sign-in.options.third", signing.Send(http.MethodGet, passkeySignInOptions, nil, nil))
	tests.Matches(t, "passkeys.sign-in", signing.Send(http.MethodPost, passkeySignIn,
		map[string]any{"credential": authenticator(t, nil, "sign", options, handle, "1"), "remember": true}, nil))
	signing.Replay("passkeys.sign-in.me")
	passkeyEffects(t, client, mails, "passkeys.sign-in.effects")

	// The counter did not move; then the limit.
	replaying := tests.NewBrowser(t, client.Client)
	replaying.Replay("passkeys.replay.csrf-cookie")
	options = passkeyOptions(t, "passkeys.replay.options", replaying.Send(http.MethodGet, passkeySignInOptions, nil, nil))
	tests.Matches(t, "passkeys.replay", replaying.Send(http.MethodPost, passkeySignIn,
		map[string]any{"credential": authenticator(t, nil, "sign", options, handle, "1")}, nil))
	for try := 1; try <= 5; try++ {
		replaying.Replay("passkeys.limit." + strconv.Itoa(try))
	}
	replaying.Replay("passkeys.limited")

	// Confirming the person with it, instead of the password.
	guest.Replay("passkeys.confirm.guest")
	id := value[int64](t, client, `select p.id from public.passkeys p join public.users u on u.id = p.user_id where u.email = ?`, passkeyEmail)
	removal := addPasskey + "/" + strconv.FormatInt(id, 10)
	confirming := tests.NewBrowser(t, client.Client)
	confirming.Replay("passkeys.confirm.login.csrf-cookie")
	confirming.Replay("passkeys.confirm.login")
	tests.Matches(t, "passkeys.confirm.unconfirmed", confirming.Send(http.MethodDelete, removal, nil, nil))
	options = passkeyOptions(t, "passkeys.confirm.options", confirming.Send(http.MethodGet, confirmPasskeyOptions, nil, nil))
	tests.Matches(t, "passkeys.confirm", confirming.Send(http.MethodPost, confirmPasskey,
		map[string]any{"credential": authenticator(t, nil, "sign", options, handle, "2")}, nil))

	notTheirs := tests.NewBrowser(t, client.Client)
	notTheirs.Replay("passkeys.confirm.other.login.csrf-cookie")
	notTheirs.Replay("passkeys.confirm.other.login")
	options = passkeyOptions(t, "passkeys.confirm.other.options", notTheirs.Send(http.MethodGet, confirmPasskeyOptions, nil, nil))
	tests.Matches(t, "passkeys.confirm.other", notTheirs.Send(http.MethodPost, confirmPasskey,
		map[string]any{"credential": authenticator(t, nil, "sign", options, handle, "3")}, nil))

	// Removing it: only its owner can, once confirmed.
	notTheirs.Replay("passkeys.destroy.other.confirm-password")
	tests.Matches(t, "passkeys.destroy.other", notTheirs.Send(http.MethodDelete, removal, nil, nil))
	confirming.Replay("passkeys.destroy.missing")
	confirming.Replay("passkeys.destroy.word")
	tests.Matches(t, "passkeys.destroy", confirming.Send(http.MethodDelete, removal, nil, nil))
	passkeyEffects(t, client, mails, "passkeys.destroy.effects")
}

func Test_v1_auth_passkeys_AreNotFoundWherePasskeysCannotBeUsed(t *testing.T) {
	// A relying party that is an address: browsers offer no passkeys there.
	client := tests.NewWithEnv(t, map[string]string{"PASSKEYS_RP_ID": "127.0.0.1"})
	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("passkeys.unavailable.sign-in")

	session := tests.NewBrowser(t, client.Client)
	if res := session.SignIn(passkeyEmail); res.Status != http.StatusOK {
		t.Fatalf("Pia's sign-in answered %d: %s", res.Status, res.Body)
	}
	if res := session.Send(http.MethodPost, "/api/v1/auth/confirm-password", map[string]any{"password": tests.CastPassword}, nil); res.Status != http.StatusNoContent {
		t.Fatalf("Pia's confirmation answered %d: %s", res.Status, res.Body)
	}
	session.Replay("passkeys.unavailable.add")
	session.Replay("passkeys.unavailable.destroy")
}

func Test_v1_auth_passkeys_APasskeyAddedOnPHPSignsInHere(t *testing.T) {
	client := tests.New(t)
	// The credential as the PHP application stored it.
	var stored struct {
		Passkeys []struct {
			Name           string          `json:"name"`
			CredentialID   string          `json:"credential_id"`
			Credential     json.RawMessage `json:"credential"`
			RelyingPartyID string          `json:"relying_party_id"`
		} `json:"passkeys"`
	}
	if err := json.Unmarshal(tests.Recorded(t, "passkeys.store.effects").Response.Body, &stored); err != nil || len(stored.Passkeys) != 1 {
		t.Fatalf("the recorded passkey: %v %+v", err, stored)
	}
	added := stored.Passkeys[0]
	exec(t, client, `insert into public.passkeys (user_id, name, credential_id, credential, relying_party_id, created_at, updated_at)
		select id, ?, ?, ?::json, ?, now(), now() from public.users where email = ?`,
		added.Name, added.CredentialID, string(added.Credential), added.RelyingPartyID, passkeyEmail)
	var credential struct {
		UserHandle string `json:"userHandle"`
	}
	if err := json.Unmarshal(added.Credential, &credential); err != nil {
		t.Fatal(err)
	}
	handle, err := base64.RawURLEncoding.DecodeString(credential.UserHandle)
	if err != nil {
		t.Fatal(err)
	}

	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("passkeys.sign-in.csrf-cookie")
	options := passkeyOptions(t, "passkeys.sign-in.options", browser.Send(http.MethodGet, passkeySignInOptions, nil, nil))
	// The recorded sign-in was that browser's third try, so the limit's headers differ.
	res := browser.Send(http.MethodPost, passkeySignIn,
		map[string]any{"credential": authenticator(t, nil, "sign", options, string(handle), "1"), "remember": true}, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("PHP's passkey signed in with %d: %s", res.Status, res.Body)
	}
	browser.Replay("passkeys.sign-in.me")
}
