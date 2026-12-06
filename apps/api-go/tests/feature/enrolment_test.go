package feature_test

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/webtest"

	"app/domain/authentication"
	"app/tests"
)

// Setting up two-step sign-in (spec 041, T044; spec 034), replayed against what the
// PHP application answered. A new secret and new recovery codes are random, so those
// answers are checked for their shape; everything else is compared as it is.

const (
	setupPath     = "/api/v1/me/two-step"
	setupEmail    = "setup@example.test"
	requiredEmail = "required@example.test"
)

var (
	setupKey      = regexp.MustCompile(`\A[A-Z2-7]{4} [A-Z2-7]{4} [A-Z2-7]{4} [A-Z2-7]{4}\z`)
	recoveryShape = regexp.MustCompile(`\A[0-9A-Za-z]{10}-[0-9A-Za-z]{10}\z`)
)

// codeFor is the authenticator app's code for a secret, steps of 30 seconds from the
// client's time.
func codeFor(t *testing.T, client *laraveltest.Client, secret string, steps int64) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, client.Now().Unix()/30+steps)
	sum := mac.Sum(nil)
	offset := sum[19] & 0x0f

	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:])&0x7fffffff)%1_000_000)
}

// started checks a setup's answer against the recorded one's shape, and gives the
// secret it holds.
func started(t *testing.T, client *laraveltest.Client, name string, res *webtest.Response) string {
	t.Helper()
	tests.Matches(t, name, shapeOnly(t, name, res))
	var body struct {
		QR       string `json:"qr_svg"`
		Key      string `json:"setup_key"`
		Otpauth  string `json:"otpauth_url"`
		Messages any    `json:"message"`
	}
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	if !setupKey.MatchString(body.Key) {
		t.Fatalf("the setup key is %q", body.Key)
	}
	secret := strings.ReplaceAll(body.Key, " ", "")
	var recorded struct {
		Otpauth string `json:"otpauth_url"`
	}
	if err := json.Unmarshal(tests.Recorded(t, name).Response.Body, &recorded); err != nil {
		t.Fatal(err)
	}
	// The same address but for the secret.
	if want := regexp.MustCompile(`secret=[A-Z2-7]+`).ReplaceAllString(recorded.Otpauth, "secret="+secret); body.Otpauth != want {
		t.Fatalf("the authenticator address is %q, PHP's would be %q", body.Otpauth, want)
	}
	if !strings.HasPrefix(body.QR, `<svg xmlns="http://www.w3.org/2000/svg" version="1.1" width="192" height="192" viewBox="0 0 192 192">`) ||
		!strings.HasSuffix(body.QR, "</svg>") {
		t.Fatalf("the QR code is no SVG: %.200s", body.QR)
	}
	if stored, err := authentication.OpenSecret(client.Context(), value[string](t, client, `select two_factor_secret from public.users where email = ?`, setupEmail)); err != nil || stored != secret {
		t.Fatalf("the stored secret is %q (%v), the answer's %q", stored, err, secret)
	}

	return secret
}

// codesIssued checks an answer that issues recovery codes, and gives them.
func codesIssued(t *testing.T, name string, res *webtest.Response) []string {
	t.Helper()
	tests.Matches(t, name, shapeOnly(t, name, res))
	var body struct {
		Codes []string `json:"recovery_codes"`
	}
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Codes) != 8 {
		t.Fatalf("%d recovery codes, not 8", len(body.Codes))
	}
	for _, code := range body.Codes {
		if !recoveryShape.MatchString(code) {
			t.Fatalf("a recovery code is %q", code)
		}
	}

	return body.Codes
}

// shapeOnly gives a response whose body is the recorded one's, once its own has the
// same fields: the values are checked by the caller.
func shapeOnly(t *testing.T, name string, res *webtest.Response) *webtest.Response {
	t.Helper()
	var got, want map[string]any
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
		t.Fatalf("example %s: the body is not JSON: %s", name, res.Body)
	}
	if err := json.Unmarshal(tests.Recorded(t, name).Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	keys := func(m map[string]any) []string {
		var names []string
		for name := range m {
			names = append(names, name)
		}
		slices.Sort(names)

		return names
	}
	if !slices.Equal(keys(got), keys(want)) {
		t.Fatalf("example %s: the body has %v, PHP's has %v", name, keys(got), keys(want))
	}
	copied := *res
	copied.Body = string(tests.Recorded(t, name).Response.Body)

	return &copied
}

func Test_v1_me_two_step_SetsUpConfirmsAndTurnsOff(t *testing.T) {
	// The database store, as the stack runs: it is the one that can end the person's
	// other sessions.
	client := tests.NewWithEnv(t, map[string]string{"SESSION_DRIVER": "database"})
	mails := mailtest.New(client)
	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("setup.guest")

	other := tests.NewBrowser(t, client.Client)
	other.Replay("setup.other.login.csrf-cookie")
	other.Replay("setup.other.login")
	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("setup.login.csrf-cookie")
	browser.Replay("setup.login")

	for _, name := range []string{"setup.unconfirmed", "setup.codes.off", "setup.confirm-password", "setup.codes.not-on", "setup.confirm.unstarted"} {
		browser.Replay(name)
	}
	started(t, client, "setup.start", browser.Send(http.MethodPost, setupPath, nil, nil))
	secret := started(t, client, "setup.restart", browser.Send(http.MethodPost, setupPath, nil, nil))
	for _, name := range []string{"empty", "number", "short", "letters"} {
		browser.Replay("setup.confirm.check." + name)
	}

	near := []string{codeFor(t, client, secret, -1), codeFor(t, client, secret, 0), codeFor(t, client, secret, 1)}
	wrong := 0
	for slices.Contains(near, fmt.Sprintf("%06d", wrong)) {
		wrong++
	}
	confirm := setupPath + "/confirm"
	tests.Matches(t, "setup.confirm.wrong", browser.Send(http.MethodPost, confirm, map[string]any{"code": fmt.Sprintf("%06d", wrong)}, nil))
	codes := codesIssued(t, "setup.confirm.right", browser.Send(http.MethodPost, confirm, map[string]any{"code": codeFor(t, client, secret, 0)}, nil))
	if stored, err := authentication.OpenRecoveryCodes(client.Context(), value[string](t, client, `select two_factor_recovery_codes from public.users where email = ?`, setupEmail)); err != nil || !reflect.DeepEqual(stored, codes) {
		t.Fatalf("the stored recovery codes are %v (%v), the answer's %v", stored, err, codes)
	}

	other.Replay("setup.other.me")
	browser.Replay("setup.me")
	browser.Replay("setup.start.on")
	browser.Replay("setup.confirm.on")
	codesIssued(t, "setup.codes", browser.Send(http.MethodPost, setupPath+"/recovery-codes", nil, nil))
	browser.Replay("setup.off")
	browser.Replay("setup.off.again")

	// What the changes left is what they left on PHP, read by the same query.
	effects := tests.Recorded(t, "setup.effects")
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
		t.Errorf("the changes left %v; PHP's left %v", got, want)
	}
	// One mail for each change.
	var subjects []string
	for _, mail := range mails.QueuedEmails() {
		if mail.Queue != "alerts" {
			t.Errorf("a mail on the %q queue", mail.Queue)
		}
		subjects = append(subjects, mail.Email.Subject)
	}
	if len(subjects) != 3 {
		t.Errorf("mailed %v, not one mail for each of the three changes", subjects)
	}

	started(t, client, "setup.unconfirmed.later", browser.Send(http.MethodPost, setupPath, nil, nil))
	browser.Replay("setup.off.unconfirmed")
	if on := value[bool](t, client, `select two_factor_secret is not null from public.users where email = ?`, setupEmail); on {
		t.Fatal("the unconfirmed setup was kept")
	}
}

func Test_v1_me_two_step_destroy_KeepsItForSomeoneRequired(t *testing.T) {
	client := tests.New(t)
	const secret = "KRSXG5CTMVRXEZLU"
	sealed, err := authentication.SealSecret(client.Context(), secret)
	if err != nil {
		t.Fatal(err)
	}
	none, err := authentication.SealRecoveryCodes(client.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, client, `update public.users set two_factor_secret = ?, two_factor_recovery_codes = ?, two_factor_confirmed_at = now() where email = ?`, sealed, none, requiredEmail)

	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("setup.required.login.csrf-cookie")
	browser.Replay("setup.required.login")
	tests.Matches(t, "setup.required.two-step", browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, secret, 0)}, nil))
	browser.Replay("setup.required.confirm-password")
	browser.Replay("setup.required.off")
}

// The confirmation counts ten a minute for one person.
func Test_v1_me_two_step_confirm_CountsTries(t *testing.T) {
	client := tests.New(t)
	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("setup.login.csrf-cookie")
	browser.Replay("setup.login")
	for try := 1; try <= 10; try++ {
		if res := browser.Send(http.MethodPost, setupPath+"/confirm", map[string]any{"code": "123456"}, nil); res.Status != http.StatusUnprocessableEntity {
			t.Fatalf("try %d answered %d: %s", try, res.Status, res.Body)
		}
	}
	if res := browser.Send(http.MethodPost, setupPath+"/confirm", map[string]any{"code": "123456"}, nil); res.Status != http.StatusTooManyRequests {
		t.Fatalf("the eleventh try answered %d: %s", res.Status, res.Body)
	}
}
