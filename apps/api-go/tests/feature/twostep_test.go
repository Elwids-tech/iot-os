package feature_test

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/http"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"

	"app/domain/authentication"
	"app/tests"
)

// The second step of sign-in (spec 041, T044; spec 034), replayed against what the
// PHP application answered. The recorded person has the authenticator secret below and
// two recovery codes.

const (
	twoStepPath   = "/api/v1/auth/two-step"
	twoStepSecret = "JBSWY3DPEHPK3PXP"
)

// currentCode is the authenticator app's code for the secret at the client's time,
// worked out here apart from the application's own.
func currentCode(t *testing.T, client *laraveltest.Client) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(twoStepSecret)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, client.Now().Unix()/30)
	sum := mac.Sum(nil)
	offset := sum[19] & 0x0f

	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:])&0x7fffffff)%1_000_000)
}

// pendingFor signs the two-step person in with their password, as a recorded browser.
func pendingFor(t *testing.T, client *laraveltest.Client, name string) *tests.Browser {
	t.Helper()
	browser := tests.NewBrowser(t, client.Client)
	browser.Replay(name + ".csrf-cookie")
	browser.Replay(name)

	return browser
}

func Test_v1_auth_login_StartsTheSecondStep(t *testing.T) {
	browser := pendingFor(t, tests.New(t), "login.twostep")
	if me := browser.Send(http.MethodGet, "/api/v1/me", nil, nil); me.Status != http.StatusUnauthorized {
		t.Fatalf("the password alone signed the person in: %d", me.Status)
	}
}

func Test_v1_auth_two_step_ChecksWhatIsSent(t *testing.T) {
	client := tests.New(t)
	// As recorded: four to a browser, so the sign-in limiter's counts match.
	cases := []string{"empty", "short", "letters", "number", "both", "recovery-long", "recovery-number", "nulls", "spaces"}
	var browser *tests.Browser
	for i, name := range cases {
		if i%4 == 0 {
			browser = tests.NewBrowser(t, client.Client)
			browser.Replay("two-step.check.csrf-cookie")
		}
		browser.Replay("two-step.check." + name)
	}
}

func Test_v1_auth_two_step_AsksForThePasswordFirst(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)
	browser.Replay("two-step.unasked.csrf-cookie")
	browser.Replay("two-step.unasked")
}

func Test_v1_auth_two_step_SignsInWithTheRightCode(t *testing.T) {
	client := tests.New(t)
	browser := pendingFor(t, client, "two-step.login")
	browser.Replay("two-step.wrong-code")
	browser.Replay("two-step.wrong-recovery-code")

	code := currentCode(t, client)
	tests.Matches(t, "two-step.code", browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": code}, nil))
	browser.Replay("two-step.code.me")
	browser.Replay("two-step.code.again")

	// The same code does not sign in a second time.
	again := pendingFor(t, client, "two-step.login")
	if res := again.Send(http.MethodPost, twoStepPath, map[string]any{"code": code}, nil); res.Status != http.StatusUnprocessableEntity {
		t.Errorf("a used code was accepted again: %d %s", res.Status, res.Body)
	}
}

func Test_v1_auth_two_step_UsesUpARecoveryCode(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	// The recording used the first code up: give the person both back.
	sealed, err := authentication.SealRecoveryCodes(client.Context(), []string{"aaaaaaaaaa-bbbbbbbbbb", "cccccccccc-dddddddddd"})
	if err != nil {
		t.Fatal(err)
	}
	exec(t, client, `update public.users set two_factor_recovery_codes = ? where email = 'twostep@example.test'`, sealed)

	browser := pendingFor(t, client, "two-step.recovery.login")
	browser.Replay("two-step.recovery-code")

	if !value[bool](t, client, `select exists (select 1 from public.activity_log a join public.users u on u.id = a.subject_id
		where u.email = 'twostep@example.test' and a.event = 'person.recovery_code_used' and a.causer_id = u.id
		and a.properties = '{"remaining": 1}'::jsonb)`) {
		t.Error("the use was not recorded as the PHP application records it")
	}
	if queued := mails.QueuedEmails(); len(queued) != 1 || queued[0].Queue != "alerts" || queued[0].Email.Subject != "A recovery code was used" {
		t.Errorf("mailed: %+v", queued)
	}
	left := value[string](t, client, `select two_factor_recovery_codes from public.users where email = 'twostep@example.test'`)
	if codes, err := authentication.OpenRecoveryCodes(client.Context(), left); err != nil || len(codes) != 1 || codes[0] != "cccccccccc-dddddddddd" {
		t.Errorf("left with %q (%v)", codes, err)
	}

	used := pendingFor(t, client, "two-step.recovery.again.login")
	used.Replay("two-step.recovery-code.used")
}

func Test_v1_auth_two_step_StartsAgainAfterFiveWrongCodes(t *testing.T) {
	client := tests.New(t)
	browser := pendingFor(t, client, "two-step.attempts.login")
	for try := 1; try <= 4; try++ {
		browser.Replay(fmt.Sprintf("two-step.attempts.%d", try))
	}
	// The sign-in limiter counted the password too: the fifth try waits for its minute.
	client.Travel(61 * time.Second)
	browser.Replay("two-step.attempts.5")
	browser.Replay("two-step.attempts.after")
}

func Test_v1_auth_two_step_LastsFiveMinutes(t *testing.T) {
	client := tests.New(t)
	browser := pendingFor(t, client, "two-step.expired.login")
	client.Travel(301 * time.Second)
	tests.Matches(t, "two-step.expired", browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": currentCode(t, client)}, nil))
}
