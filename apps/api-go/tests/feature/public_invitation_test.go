package feature_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	osexec "os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/mailtest"

	"app/domain/administration"
	"app/support/conformance"
	"app/support/mailmessage"
	"app/tests"
)

// The page an invitation link opens (spec 041, T051), replayed against what the PHP
// application answered.

func Test_v1_invitations_show(t *testing.T) {
	client := tests.New(t)
	putBackInvitations(t, client)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	for _, name := range []string{
		"invitation.show", "invitation.show.super", "invitation.show.account", "invitation.show.beacon", "invitation.show.expired",
		"invitation.show.accepted", "invitation.show.revoked", "invitation.show.orphaned", "invitation.show.unknown", "invitation.show.empty-hash",
	} {
		guest.Replay(name)
	}

	admin := tests.NewBrowser(t, client.Client)
	admin.Replay("invitation.show.login.admin.csrf-cookie")
	admin.Replay("invitation.show.login.admin")
	admin.Replay("invitation.show.signed-in")
}

// Accepting from the link: new accounts, an account signed in, a super administrator,
// and the refusals, replayed against what the PHP application answered. Hal and Nora
// get a welcome each; Kai, made a super administrator, none.
func Test_v1_invitations_accept(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	putBackInvitations(t, client)
	exec(t, client, `insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, invited_by_user_id, expires_at, grants_super_admin, created_at, updated_at)
		select '0b0e0000-0000-4000-8000-000000000015', organization.id, 'admin@example.test', json_build_array(member.id), encode(sha256('invitation-15'), 'hex'), person.id,
			'2099-01-01 00:00:00', false, '2026-01-11 09:00:00', '2026-01-11 09:00:00'
		from public.organizations organization join public.roles member on member.organization_id = organization.id and member.name = 'member', public.users person
		where organization.slug = 'acme-manufacturing' and person.email = 'super@example.test'`)
	// New people get the ids PHP gave them; a sequence ignores transactions, so it is
	// put back past everyone afterwards for the tests that follow.
	sequence := func(query string, args ...any) {
		t.Helper()
		ctx := context.Background()
		conn, err := pgx.Connect(ctx, tests.AdminURL(t))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	usersFrom := func(name string) {
		t.Helper()
		sequence(`select setval('public.users_id_seq', $1)`, recordedRoleID(t, name)-1)
	}
	t.Cleanup(func() { sequence(`select setval('public.users_id_seq', (select max(id) from public.users) + 100)`) })

	hal := tests.NewBrowser(t, client.Client)
	hal.Replay("invitation.accept.hal.csrf-cookie")
	for _, name := range []string{
		"invitation.accept.check.short", "invitation.accept.check.long", "invitation.accept.check.types", "invitation.accept.check.unconfirmed",
		"invitation.accept.missing", "invitation.accept.unknown", "invitation.accept.expired", "invitation.accept.revoked",
		"invitation.accept.orphaned", "invitation.accept.someone-else",
	} {
		hal.Replay(name)
	}
	usersFrom("invitation.accept")
	hal.Replay("invitation.accept")
	hal.Replay("invitation.accept.me")
	hal.Replay("invitation.accept.again")

	// Asha is still signed in from looking at the page.
	admin := tests.NewBrowser(t, client.Client)
	admin.Replay("invitation.show.login.admin.csrf-cookie")
	admin.Replay("invitation.show.login.admin")
	for _, name := range []string{"invitation.accept.other-account", "invitation.accept.new-while-signed-in", "invitation.accept.member"} {
		admin.Replay(name)
	}

	nora := tests.NewBrowser(t, client.Client)
	nora.Replay("invitation.accept.login.nora.csrf-cookie")
	nora.Replay("invitation.accept.login.nora")
	nora.Replay("invitation.accept.account")
	nora.Replay("invitation.accept.account.ok")

	kai := tests.NewBrowser(t, client.Client)
	kai.Replay("invitation.accept.kai.csrf-cookie")
	usersFrom("invitation.accept.super")
	kai.Replay("invitation.accept.super")
	organizationEffects(t, client, "invitation.accept.effects")

	sent := mails.Emails()
	want := []string{"hal@example.test", "nobody@example.test"}
	if len(sent) != len(want) {
		t.Fatalf("%d mails sent, want %d", len(sent), len(want))
	}
	for i, email := range sent {
		if len(email.To) != 1 || email.To[0] != (mail.Address{Email: want[i]}) || email.Subject != "Welcome to Beacon Labs on IoT OS" {
			t.Errorf("mail %d went to %v as %q", i, email.To, email.Subject)
		}
	}
}

// An invitation into an organization whose billing account has a brand in effect would
// be welcomed in the brand's template: refused by name, and nothing changes.
func Test_v1_invitations_accept_RefusesBrandedMail(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	schema := tests.InternalSchema(t, notAvailable)
	before := value[string](t, client, `select json_build_object('people', (select count(*) from public.users),
		'accepted', (select count(*) from public.organization_invitations where accepted_at is not null))::text`)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	res := guest.Send(http.MethodPost, "/api/v1/invitations/invitation-1/accept",
		map[string]any{"name": "Ann", "password": "a-good-password", "password_confirmation": "a-good-password"}, nil)
	if res.Status != http.StatusNotImplemented {
		t.Fatalf("answered %d, not the not-available response: %s", res.Status, res.Body)
	}
	tests.AssertConforms(t, schema, res.Body)
	var body conformance.NotAvailable
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Operation == nil || *body.Operation != administration.BrandedMail || body.Reason != conformance.NotPorted {
		t.Errorf("refused as %s", res.Body)
	}
	if after := value[string](t, client, `select json_build_object('people', (select count(*) from public.users),
		'accepted', (select count(*) from public.organization_invitations where accepted_at is not null))::text`); after != before {
		t.Errorf("the refusal changed %s into %s", before, after)
	}
	if me := guest.Send(http.MethodGet, "/api/v1/me", nil, nil); me.Status != http.StatusUnauthorized {
		t.Errorf("the refusal signed someone in: %d", me.Status)
	}
	if sent := mails.Emails(); len(sent) != 0 {
		t.Errorf("%d mails sent", len(sent))
	}
}

func TestTheWelcomeMailIsThePHPApplications(t *testing.T) {
	app := mailmessage.App{Name: "IoT OS", URL: "http://api.example.test", Year: time.Now().Year()}
	portal := "http://portal.example.test"
	uuid := "11111111-1111-4111-8111-111111111111"
	for _, held := range [][]string{
		{"Device.view", "Device.manage", "Device.command", "Dashboard.create", "Workflow.manage", "User.create"},
		{"Device.view", "Dashboard.view"},
		{},
	} {
		input, err := json.Marshal(map[string]any{
			"app": map[string]string{"name": app.Name, "url": app.URL, "portal": portal},
			"messages": []map[string]any{{
				"organization_welcome": map[string]any{"organization": "Acme & Co", "uuid": uuid, "permissions": held},
				"person":               map[string]string{"name": "Ann O'Hara", "email": "ann@example.test"},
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
		holds := map[string]bool{}
		for _, name := range held {
			holds[name] = true
		}
		messages, err := administration.WelcomeMail(portal, app, "Ann O'Hara", "Acme & Co", uuid, holds).Messages(nil)
		if err != nil {
			t.Fatal(err)
		}
		got := messages.Mail.(mail.Message)
		if got.Subject != php[0].Subject {
			t.Errorf("%v: subject %q, PHP %q", held, got.Subject, php[0].Subject)
		}
		if got.HTML != php[0].HTML {
			t.Errorf("%v: the HTML differs from PHP's:\n%s\n--- PHP:\n%s", held, got.HTML, php[0].HTML)
		}
		if got.Text != php[0].Text {
			t.Errorf("%v: the text differs from PHP's:\n%s\n--- PHP:\n%s", held, got.Text, php[0].Text)
		}
	}
}

// putBackInvitations puts back the two invitations the recorder made for the link's
// page and took away again: Sam's for a new super administrator, and Nora's into Beacon.
func putBackInvitations(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	exec(t, client, `insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, invited_by_user_id, expires_at, grants_super_admin, created_at, updated_at)
		select '0b0e0000-0000-4000-8000-000000000013', null, 'new.super@example.test', '[]'::json, encode(sha256('invitation-13'), 'hex'), id,
			'2099-01-01 00:00:00', true, '2026-01-11 09:00:00', '2026-01-11 09:00:00'
		from public.users where email = 'super@example.test'`)
	exec(t, client, `insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, invited_by_user_id, expires_at, grants_super_admin, created_at, updated_at)
		select '0b0e0000-0000-4000-8000-000000000014', organization.id, 'nobody@example.test', json_build_array(moderator.id), encode(sha256('invitation-14'), 'hex'), person.id,
			'2099-01-01 00:00:00', false, '2026-01-11 09:00:00', '2026-01-11 09:00:00'
		from public.organizations organization join public.roles moderator on moderator.organization_id = organization.id and moderator.name = 'moderator', public.users person
		where organization.slug = 'beacon-labs' and person.email = 'admin@example.test'`)
}
