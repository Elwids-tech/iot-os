package feature_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	osexec "os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"
	"time"

	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/mailtest"

	"app/domain/authentication"
	"app/support/mailmessage"
	"app/tests"
)

// Password recovery (spec 041, T046), replayed against what the PHP application
// answered. The recorded person is reset@example.test.

const resetEmail = "reset@example.test"

var resetLink = regexp.MustCompile(`/reset-password#token=([0-9a-f]{64})&email=([^\s\])]+)`)

func Test_v1_auth_forgot_password_MailsALinkToSomeoneWithTheAddress(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	// The template holds the token the reset examples use; nobody had one when the
	// person asked for a link.
	exec(t, client, `delete from public.password_reset_tokens`)
	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("forgot.csrf-cookie")
	for _, name := range []string{"empty", "number", "invalid", "long"} {
		browser.Replay("forgot.check." + name)
	}

	// Nobody has the address: the same answer, as slowly as for someone who has.
	started := time.Now()
	browser.Replay("forgot.unknown")
	if took := time.Since(started); took < 200*time.Millisecond {
		t.Errorf("an address nobody has was answered in %s", took)
	}
	if queued := mails.QueuedEmails(); len(queued) != 0 {
		t.Fatalf("mailed nobody: %+v", queued)
	}

	browser.Replay("forgot.known")
	queued := mails.QueuedEmails()
	if len(queued) != 1 || queued[0].Queue != "alerts" || queued[0].Email.Subject != "Reset your ELWIDS password" {
		t.Fatalf("mailed: %+v", queued)
	}
	found := resetLink.FindStringSubmatch(queued[0].Email.Text)
	if found == nil || found[2] != "reset%40example.test" {
		t.Fatalf("no reset link in the mail:\n%s", queued[0].Email.Text)
	}
	if stored := value[string](t, client, `select token from public.password_reset_tokens where email = ?`, resetEmail); !hash.Check(found[1], stored) {
		t.Error("the token in the mail is not the one kept")
	}

	// A second ask within the minute mails nothing more.
	browser.Replay("forgot.again")
	if queued := mails.QueuedEmails(); len(queued) != 1 {
		t.Errorf("mailed again within the minute: %d mails", len(queued))
	}
}

func TestThePasswordResetMailIsThePHPApplications(t *testing.T) {
	person := &authentication.User{Name: "Reese Reset", Email: "re set+x~@example.test"}
	app := mailmessage.App{Name: "IoT OS", URL: "http://api.example.test", Year: time.Now().Year()}
	portal := "http://portal.example.test"
	token := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	input, err := json.Marshal(map[string]any{
		"app": map[string]string{"name": app.Name, "url": app.URL, "portal": portal},
		"messages": []map[string]any{{
			"password_reset": map[string]string{"token": token},
			"person":         map[string]string{"name": person.Name, "email": person.Email},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	command := osexec.Command("php", filepath.Join(tests.Root(), "tooling", "api-go", "render-mail.php"))
	command.Stdin = bytes.NewReader(input)
	out, err := command.Output()
	if err != nil {
		t.Fatalf("PHP failed: %v\n%s", err, out)
	}
	var php []struct{ Subject, HTML, Text string }
	if err := json.Unmarshal(out, &php); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	messages, err := authentication.ResetMail(portal, app, token, person).Messages(person)
	if err != nil {
		t.Fatal(err)
	}
	got := messages.Mail.(mail.Message)
	if got.Subject != php[0].Subject {
		t.Errorf("subject %q, PHP %q", got.Subject, php[0].Subject)
	}
	if got.HTML != php[0].HTML {
		t.Errorf("the HTML differs from PHP's:\n%s\n--- PHP:\n%s", got.HTML, php[0].HTML)
	}
	if got.Text != php[0].Text {
		t.Errorf("the text differs from PHP's:\n%s\n--- PHP:\n%s", got.Text, php[0].Text)
	}
}

// madeNow dates the recorded person's reset token at the client's time, as if just
// mailed, and gives them back the session the PHP application kept for them.
func madeNow(t *testing.T, client *laraveltest.Client, age time.Duration) {
	t.Helper()
	exec(t, client, `update public.password_reset_tokens set created_at = ? where email = ?`,
		client.Now().UTC().Add(-age).Format(time.DateTime), resetEmail)
	exec(t, client, `insert into public.sessions (id, user_id, payload, last_activity)
		select 'reset-person-php-session', id, '', 0 from public.users where email = ?`, resetEmail)
}

func Test_v1_auth_reset_password_SetsThePasswordAndEndsEverySignIn(t *testing.T) {
	client := tests.New(t)
	madeNow(t, client, 0)

	elsewhere := tests.NewBrowser(t, client.Client)
	elsewhere.Replay("reset.elsewhere.login.csrf-cookie")
	elsewhere.Replay("reset.elsewhere.login")

	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("reset.csrf-cookie")
	for _, name := range []string{"empty", "types", "short", "long", "unconfirmed", "spaces"} {
		browser.Replay("reset.check." + name)
	}
	started := time.Now()
	browser.Replay("reset.wrong-token")
	if took := time.Since(started); took < 200*time.Millisecond {
		t.Errorf("a wrong token was answered in %s", took)
	}
	browser.Replay("reset.unknown")
	browser.Replay("reset.done")

	// What the reset changed is what it changed on PHP, read by the same query.
	effects := tests.Recorded(t, "reset.done.effects")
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

	browser.Replay("reset.again")
	elsewhere.Replay("reset.elsewhere.me")
	signIn := tests.NewBrowser(t, client.Client)
	signIn.Replay("reset.signin.csrf-cookie")
	signIn.Replay("reset.signin")
}

func Test_v1_auth_reset_password_RefusesATokenOlderThanAnHour(t *testing.T) {
	client := tests.New(t)
	madeNow(t, client, 61*time.Minute)

	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("reset.csrf-cookie")
	done, refused := tests.Recorded(t, "reset.done"), tests.Recorded(t, "reset.wrong-token")
	res := browser.Send(http.MethodPost, done.Request.Path, done.Request.Body, nil)
	var got, want any
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(refused.Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusUnprocessableEntity || !reflect.DeepEqual(got, want) {
		t.Errorf("an hour-old token: %d %s", res.Status, res.Body)
	}
}
