package feature_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	osexec "os/exec"
	"path/filepath"
	"testing"
	"time"

	"go.laravel.com/mail"
	"go.laravel.com/mailtest"

	"app/domain/administration"
	"app/support/mailmessage"
	"app/tests"
)

// The platform's invitations (spec 041, T051), replayed against what the PHP
// application answered: Mona lists, sends and revokes for the platform, and Cara, a
// super administrator, invites another.

// chiefSecret is Cara's second step, as the recorder set it.
const chiefSecret = "KRSXG5CTMVRXEZLU"

func Test_v1_admin_invitations(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	for _, name := range []string{"platform-invitation.index.guest", "platform-invitation.store.guest", "platform-invitation.destroy.guest", "super-invitation.store.guest"} {
		guest.Replay(name)
	}

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("platform-invitation.login.admin.csrf-cookie")
	asha.Replay("platform-invitation.login.admin")
	for _, name := range []string{
		"platform-invitation.index.admin", "platform-invitation.store.admin", "platform-invitation.store.admin.invalid",
		"platform-invitation.destroy.admin", "super-invitation.store.admin", "super-invitation.store.admin.invalid",
	} {
		asha.Replay(name)
	}

	mona := tests.NewBrowser(t, client.Client)
	mona.Replay("platform-invitation.login.manager.csrf-cookie")
	mona.Replay("platform-invitation.login.manager")
	tests.Matches(t, "platform-invitation.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	for _, name := range []string{
		"platform-invitation.index", "platform-invitation.index.search", "platform-invitation.index.search.case", "platform-invitation.index.search.wild",
		"platform-invitation.index.search.blank", "platform-invitation.index.page-2", "platform-invitation.index.per-page.big",
		"platform-invitation.index.per-page.zero", "platform-invitation.index.per-page.text",
		"platform-invitation.store.check.empty", "platform-invitation.store.check.invalid", "platform-invitation.store.check.types",
		"platform-invitation.store.unknown", "platform-invitation.store.not-a-uuid", "platform-invitation.store.member",
		"platform-invitation.store.foreign-role", "platform-invitation.store",
		"platform-invitation.destroy.unknown", "platform-invitation.destroy.not-a-uuid", "platform-invitation.destroy.super",
		"platform-invitation.destroy.accepted", "platform-invitation.destroy.expired", "platform-invitation.destroy", "platform-invitation.destroy.again",
		"super-invitation.store.manager.invalid", "super-invitation.store.manager",
	} {
		mona.Replay(name)
	}

	cara := tests.NewBrowser(t, client.Client)
	cara.Replay("super-invitation.login.chief.csrf-cookie")
	cara.Replay("super-invitation.login.chief")
	tests.Matches(t, "super-invitation.login.chief.two-step", cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil))
	for _, name := range []string{
		"super-invitation.store.check.empty", "super-invitation.store.check.invalid", "super-invitation.store.check.long", "super-invitation.store.check.type",
		"super-invitation.store.already", "super-invitation.store", "super-invitation.store.again", "platform-invitation.destroy.chief.super",
		"platform-invitation.index.chief",
	} {
		cara.Replay(name)
	}
	organizationEffects(t, client, "platform-invitation.effects")

	sent := mails.Emails()
	want := []struct{ to, subject string }{
		{"platform.new@example.test", "Join Beacon Labs on IoT OS"},
		{"new.chief@example.test", "You have been invited to administer IoT OS"},
		{"new.chief@example.test", "You have been invited to administer IoT OS"},
	}
	if len(sent) != len(want) {
		t.Fatalf("%d mails sent, want %d", len(sent), len(want))
	}
	for i, email := range sent {
		if len(email.To) != 1 || email.To[0] != (mail.Address{Email: want[i].to}) || email.Subject != want[i].subject {
			t.Errorf("mail %d went to %v as %q, want %s as %q", i, email.To, email.Subject, want[i].to, want[i].subject)
		}
	}
}

func TestTheSuperAdministratorInvitationMailIsThePHPApplications(t *testing.T) {
	app := mailmessage.App{Name: "IoT OS", URL: "http://api.example.test", Year: time.Now().Year()}
	portal := "http://portal.example.test"
	token := "0123456789abcdefghijABCDEFGHIJ0123456789abcdefghijABCDEFGHIJ0123"
	expires := time.Date(2026, 1, 10, 9, 5, 0, 0, time.UTC)

	input, err := json.Marshal(map[string]any{
		"app": map[string]string{"name": app.Name, "url": app.URL, "portal": portal},
		"messages": []map[string]any{{
			"organization_invitation": map[string]any{"super": true, "token": token, "expires_at": expires.Format(time.DateTime)},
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

	messages, err := administration.SuperInvitationMail(portal, app, token, expires).Messages(nil)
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
