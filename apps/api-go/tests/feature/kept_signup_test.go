package feature_test

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"

	"app/tests"
)

// Self sign-up rules only the PHP application's tests checked (spec 035), with the links
// taken from the mails.

// signUpBrowser is a browser at the sign-up form of an open deployment.
func signUpBrowser(t *testing.T, client *laraveltest.Client, address string) *tests.Browser {
	t.Helper()
	exec(t, client, `update public.sign_up_settings set open = true where id = 1`)
	browser := tests.NewBrowser(t, client.Client)
	browser.Address = address
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)

	return browser
}

// submitSignUp fills in the form, as a person who took a few seconds over it does.
func submitSignUp(t *testing.T, client *laraveltest.Client, browser *tests.Browser, email, organization string) int {
	t.Helper()
	var form struct {
		Token string `json:"form_token"`
	}
	if err := json.Unmarshal([]byte(browser.Send(http.MethodGet, "/api/v1/sign-up", nil, nil).Body), &form); err != nil || form.Token == "" {
		t.Fatalf("the form has no token: %v", err)
	}
	client.Travel(5 * time.Second)

	return browser.Send(http.MethodPost, "/api/v1/sign-up", map[string]any{"name": "Jane Doe", "email": email, "password": tests.CastPassword + "-long-enough",
		"password_confirmation": tests.CastPassword + "-long-enough", "organization_name": organization, "form_token": form.Token, "website": ""}, nil).Status
}

// mailedToken is the token of the newest link mailed to an address.
func mailedToken(t *testing.T, mails *mailtest.Fake, email string) string {
	t.Helper()
	token := ""
	for _, queued := range mails.QueuedEmails() {
		if len(queued.Email.To) == 1 && queued.Email.To[0].Email == email {
			if found := regexp.MustCompile(`#token=([A-Za-z0-9]+)`).FindStringSubmatch(queued.Email.Text + queued.Email.HTML); found != nil {
				token = found[1]
			}
		}
	}
	if token == "" {
		t.Fatalf("no link was mailed to %s", email)
	}

	return token
}

func confirmSignUp(browser *tests.Browser, token string) (int, string) {
	res := browser.Send(http.MethodPost, "/api/v1/sign-up/confirm", map[string]any{"token": token}, nil)

	return res.Status, res.Body
}

func Test_kept_sign_up_OnlyTheNewestLinkWorks(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	first := signUpBrowser(t, client, "203.0.113.61")
	if status := submitSignUp(t, client, first, "jane@example.test", "Jane Water"); status != http.StatusAccepted {
		t.Fatalf("the form answers %d", status)
	}
	submitted := mailedToken(t, mails, "jane@example.test")
	client.Travel(2 * time.Minute)
	if res := first.Send(http.MethodPost, "/api/v1/sign-up/resend", nil, nil); res.Status != http.StatusAccepted {
		t.Fatalf("another email answers %d %s", res.Status, res.Body)
	}
	resent := mailedToken(t, mails, "jane@example.test")
	client.Travel(2 * time.Minute)
	second := signUpBrowser(t, client, "203.0.113.62")
	if status := submitSignUp(t, client, second, "jane@example.test", "Jane Water Ltd"); status != http.StatusAccepted {
		t.Fatalf("the second form answers %d", status)
	}
	newest := mailedToken(t, mails, "jane@example.test")
	if submitted == resent || resent == newest {
		t.Fatal("two mails carry one link")
	}

	phone := signUpBrowser(t, client, "203.0.113.63")
	for name, token := range map[string]string{"first": submitted, "resent": resent} {
		if status, body := confirmSignUp(phone, token); status != http.StatusNotFound {
			t.Errorf("the %s link answers %d %s", name, status, body)
		}
	}
	if status, body := confirmSignUp(phone, newest); status != http.StatusOK || !strings.Contains(body, `"state":"completed"`) {
		t.Fatalf("the newest link answers %d %s", status, body)
	}
	if made := value[string](t, client, `select string_agg(organization.name, ', ') from public.organizations organization join public.organization_user member on member.organization_id = organization.id
		join public.users person on person.id = member.user_id where person.email = 'jane@example.test'`); made != "Jane Water Ltd" {
		t.Errorf("the sign-up made %q", made)
	}
}

func Test_kept_sign_up_ALinkStillCompletesAfterSignUpCloses(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	browser := signUpBrowser(t, client, "203.0.113.64")
	submitSignUp(t, client, browser, "jane@example.test", "Jane Water")
	exec(t, client, `update public.sign_up_settings set open = false where id = 1`)
	if status, body := confirmSignUp(browser, mailedToken(t, mails, "jane@example.test")); status != http.StatusOK || !strings.Contains(body, `"state":"completed","signed_in":true`) {
		t.Errorf("the link answers %d %s", status, body)
	}
}

// The browser that waited is signed in for an hour after the link was opened elsewhere,
// and never past a second step.
func Test_kept_sign_up_TheWaitingBrowserIsNotSignedInLateOrPastASecondStep(t *testing.T) {
	for name, prepare := range map[string]func(*testing.T, *laraveltest.Client){
		"after an hour": func(_ *testing.T, client *laraveltest.Client) { client.Travel(61 * time.Minute) },
		"with a second step": func(t *testing.T, client *laraveltest.Client) {
			exec(t, client, `update public.users set two_factor_secret = (select two_factor_secret from public.users where email = 'manager@example.test'), two_factor_confirmed_at = now()
				where email = 'jane@example.test'`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			client := tests.New(t)
			mails := mailtest.New(client)
			waiting := signUpBrowser(t, client, "203.0.113.65")
			submitSignUp(t, client, waiting, "jane@example.test", "Jane Water")
			phone := signUpBrowser(t, client, "203.0.113.66")
			if status, body := confirmSignUp(phone, mailedToken(t, mails, "jane@example.test")); status != http.StatusOK || !strings.Contains(body, `"signed_in":false`) {
				t.Fatalf("the phone gets %d %s", status, body)
			}
			// A browser that submitted nothing learns nothing.
			if res := phone.Send(http.MethodGet, "/api/v1/sign-up/status", nil, nil); res.Status != http.StatusNotFound {
				t.Errorf("the phone's waiting page answers %d %s", res.Status, res.Body)
			}
			prepare(t, client)
			if res := waiting.Send(http.MethodGet, "/api/v1/sign-up/status", nil, nil); res.Status != http.StatusOK || !strings.Contains(res.Body, `"state":"completed","signed_in":false`) {
				t.Errorf("the waiting page answers %d %s", res.Status, res.Body)
			}
			if res := waiting.Send(http.MethodGet, "/api/v1/me", nil, nil); res.Status != http.StatusUnauthorized {
				t.Errorf("the waiting browser is signed in: %d %s", res.Status, res.Body)
			}
		})
	}
}

func Test_kept_sign_up_OneAddressGetsThreeSignUpsAnHour(t *testing.T) {
	client := tests.New(t)
	mailtest.New(client)
	for attempt := range 3 {
		if status := submitSignUp(t, client, signUpBrowser(t, client, "203.0.113."+string(rune('1'+attempt))), "jane@example.test", "Jane Water"); status != http.StatusAccepted {
			t.Fatalf("form %d answers %d", attempt+1, status)
		}
	}
	other := signUpBrowser(t, client, "203.0.113.70")
	if status := submitSignUp(t, client, other, "Jane@Example.test", "Jane Water"); status != http.StatusTooManyRequests {
		t.Errorf("the fourth form for one email answers %d", status)
	}
	if status := submitSignUp(t, client, other, "other@example.test", "Other Water"); status != http.StatusAccepted {
		t.Errorf("another email's form answers %d", status)
	}
	client.Travel(61 * time.Minute)
	if status := submitSignUp(t, client, other, "jane@example.test", "Jane Water"); status != http.StatusAccepted {
		t.Errorf("an hour later the form answers %d", status)
	}
}

func Test_kept_sign_up_ThePausedDayReopensTheNext(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	browser := signUpBrowser(t, client, "203.0.113.71")
	exec(t, client, `delete from public.sign_ups`)
	exec(t, client, `update public.sign_up_settings set daily_limit = 1 where id = 1`)
	exec(t, client, `insert into public.sign_ups (uuid, name, email, organization_name, state, created_at, updated_at) values (gen_random_uuid(), 'A', 'a@example.test', 'A', 'waiting', ?, ?)`,
		client.Now().UTC(), client.Now().UTC())
	if status := submitSignUp(t, client, browser, "jane@example.test", "Jane Water"); status != http.StatusServiceUnavailable {
		t.Errorf("past the day's limit the form answers %d", status)
	}
	if got := value[string](t, client, `select state || ' ' || refusal_reason || ' ' || (password is null) from public.sign_ups where email = 'jane@example.test'`); got != "refused paused true" || len(mails.QueuedEmails()) != 0 {
		t.Errorf("the pause left %q and %d mails", got, len(mails.QueuedEmails()))
	}
	client.TravelTo(client.Now().UTC().Truncate(24 * time.Hour).Add(24*time.Hour + time.Minute))
	if status := submitSignUp(t, client, browser, "jane@example.test", "Jane Water"); status != http.StatusAccepted {
		t.Errorf("the next day the form answers %d", status)
	}
}

// A sign-up named like an existing organization makes its own, and opens no other.
func Test_kept_sign_up_JoinsNothingItDidNotMake(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	acme := organizationUUID(t, client, "acme-manufacturing")
	browser := signUpBrowser(t, client, "203.0.113.72")
	submitSignUp(t, client, browser, "jane@example.test", "Acme Manufacturing")
	if status, body := confirmSignUp(browser, mailedToken(t, mails, "jane@example.test")); status != http.StatusOK || strings.Contains(body, acme) {
		t.Fatalf("the link answers %d %s", status, body)
	}
	if res := browser.Send(http.MethodGet, "/api/v1/organizations/"+acme+"/context", nil, nil); res.Status != http.StatusForbidden {
		t.Errorf("the organization of the same name answers %d %s", res.Status, res.Body)
	}
	got := value[string](t, client, `select organization.slug || ' ' || (organization.billing_account_id = `+acmeAccount+`) || ' ' ||
		(select count(*) from public.organization_user member where member.user_id = person.id) || ' ' ||
		(select count(*) from public.billing_account_owners owner where owner.user_id = person.id and owner.billing_account_id = organization.billing_account_id) || ' ' ||
		(select count(*) from public.billing_account_owners owner where owner.user_id = person.id)
		from public.users person join public.sign_ups made on made.user_id = person.id join public.organizations organization on organization.id = made.organization_id
		where person.email = 'jane@example.test'`)
	if got != "acme-manufacturing-2 false 1 1 1" {
		t.Errorf("the sign-up made %q", got)
	}
}
