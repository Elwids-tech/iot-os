package feature_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	osexec "os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.laravel.com/mail"
	"go.laravel.com/mailtest"
	"go.laravel.com/webtest"

	"app/domain/administration"
	"app/support/conformance"
	"app/support/mailmessage"
	"app/tests"
)

// Sending and resending an organization's invitations (spec 041, T051), replayed
// against what the PHP application answered, and the mail each sends.

func Test_v1_organizations_invitations_store_and_resend(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	// The recorder turned Acme Group's brand off for these (the branded mail is refused below).
	exec(t, client, `update public.billing_allowance_overrides set value = 0 where kind = 'branding'
		and billing_account_id = (select billing_account_id from public.organizations where slug = 'acme-manufacturing')`)
	exec(t, client, `insert into public.roles (organization_id, name, display_name, is_default, guard_name, created_at, updated_at)
		select id, 'custom-inviter', 'Inviter', false, 'web', now(), now() from public.organizations where slug = 'acme-manufacturing'`)
	exec(t, client, `insert into public.role_has_permissions (role_id, permission_id)
		select role.id, permission.id from public.roles role, public.permissions permission
		where role.name = 'custom-inviter' and permission.guard_name = 'web'
		  and permission.name in ('Organization.view', 'Device.view', 'User.view-any', 'User.create')`)
	exec(t, client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select role.id, 'App\Domain\Shared\Models\User', person.id, role.organization_id
		from public.roles role, public.users person where role.name = 'custom-inviter' and person.email = 'viewer@example.test'`)
	// Tess was invited before she joined.
	exec(t, client, `insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, invited_by_user_id, expires_at, grants_super_admin, created_at, updated_at)
		select '0b0e0000-0000-4000-8000-000000000012', organization.id, 'twostep@example.test', json_build_array(member.id), encode(sha256('invitation-12'), 'hex'), person.id,
			'2099-01-01 00:00:00', false, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
		from public.organizations organization join public.roles member on member.organization_id = organization.id and member.name = 'member', public.users person
		where organization.slug = 'acme-manufacturing' and person.email = 'admin@example.test'`)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("invitation.store.guest")
	guest.Replay("invitation.resend.guest")

	admin := tests.NewBrowser(t, client.Client)
	admin.Replay("invitation.send.login.admin.csrf-cookie")
	admin.Replay("invitation.send.login.admin")
	for _, name := range []string{
		"invitation.store.check.empty", "invitation.store.check.types", "invitation.store.check.invalid", "invitation.store.check.long",
		"invitation.store.check.number", "invitation.store.member", "invitation.store.foreign-role", "invitation.store.missing-role",
		"invitation.store.other", "invitation.store.other.invalid", "invitation.store.unknown", "invitation.store", "invitation.store.again",
		"invitation.resend.unknown", "invitation.resend.not-a-uuid", "invitation.resend.foreign", "invitation.resend.other",
		"invitation.resend.accepted", "invitation.resend.revoked", "invitation.resend.member", "invitation.resend",
	} {
		admin.Replay(name)
	}
	organizationEffects(t, client, "invitation.send.admin.effects")

	lead := tests.NewBrowser(t, client.Client)
	lead.Replay("invitation.send.login.lead.csrf-cookie")
	lead.Replay("invitation.send.login.lead")
	for _, name := range []string{"invitation.store.lead.above", "invitation.resend.lead.above", "invitation.store.lead"} {
		lead.Replay(name)
	}
	nobody := tests.NewBrowser(t, client.Client)
	nobody.Replay("invitation.send.login.nobody.csrf-cookie")
	nobody.Replay("invitation.send.login.nobody")
	nobody.Replay("invitation.store.no-role")
	nobody.Replay("invitation.resend.no-role")

	manager := tests.NewBrowser(t, client.Client)
	manager.Replay("invitation.send.login.manager.csrf-cookie")
	manager.Replay("invitation.send.login.manager")
	tests.Matches(t, "invitation.send.login.manager.two-step", manager.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	manager.Replay("invitation.store.manager")
	manager.Replay("invitation.resend.manager")
	organizationEffects(t, client, "invitation.send.effects")

	// One mail for each invitation sent, as the request was answered, each with the link
	// whose token the invitation keeps.
	sent := mails.Emails()
	want := []string{"new.person@example.test", "new.person@example.test", "eve@example.test", "helper@example.test", "beacon.new@example.test", "hal@example.test"}
	if len(sent) != len(want) {
		t.Fatalf("%d mails sent, want %d", len(sent), len(want))
	}
	token := regexp.MustCompile(`/accept-invitation\?token=([0-9A-Za-z]{64})`)
	for i, email := range sent {
		if len(email.To) != 1 || email.To[0] != (mail.Address{Email: want[i]}) {
			t.Errorf("mail %d went to %v, want %s", i, email.To, want[i])
		}
		found := token.FindStringSubmatch(email.Text)
		if found == nil {
			t.Errorf("mail %d has no link: %s", i, email.Text)

			continue
		}
		sum := sha256.Sum256([]byte(found[1]))
		if !value[bool](t, client, `select exists (select 1 from public.organization_invitations where email = ? and token_hash = ? and revoked_at is null)`,
			want[i], hex.EncodeToString(sum[:])) && i != 0 {
			t.Errorf("mail %d's link opens no open invitation", i)
		}
	}
}

// An organization whose billing account has a brand in effect gets its mail in the
// brand's template, which this build does not write yet: sending and resending are
// refused by name, and nothing is sent or changed.
func Test_v1_organizations_invitations_store_and_resend_RefuseBrandedMail(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	schema := tests.InternalSchema(t, notAvailable)
	admin := tests.NewBrowser(t, client.Client)
	// Signed in as when the invitations were listed, with the brand in effect.
	admin.Replay("invitation.login.admin.csrf-cookie")
	admin.Replay("invitation.login.admin")
	acme := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	member := value[int64](t, client, `select role.id from public.roles role join public.organizations o on o.id = role.organization_id
		where o.slug = 'acme-manufacturing' and role.name = 'member'`)
	before := value[string](t, client, `select coalesce(json_agg(json_build_object('id', id, 'token', token_hash, 'expires', expires_at, 'revoked', revoked_at) order by id), '[]')::text
		from public.organization_invitations`)

	path := "/api/v1/organizations/" + acme + "/invitations"
	for _, res := range []*webtest.Response{
		admin.Send(http.MethodPost, path, map[string]any{"email": "new.person@example.test", "role_ids": []any{member}}, nil),
		admin.Send(http.MethodPost, path+"/0b0e0000-0000-4000-8000-000000000005/resend", nil, nil),
	} {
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
		if !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
			t.Errorf("the refusal may be cached: %q", res.Header.Get("Cache-Control"))
		}
	}

	if after := value[string](t, client, `select coalesce(json_agg(json_build_object('id', id, 'token', token_hash, 'expires', expires_at, 'revoked', revoked_at) order by id), '[]')::text
		from public.organization_invitations`); after != before {
		t.Errorf("the refusals changed the invitations:\n%s\nwere\n%s", after, before)
	}
	if sent := mails.Emails(); len(sent) != 0 {
		t.Errorf("%d mails sent", len(sent))
	}
}

func TestTheInvitationMailIsThePHPApplications(t *testing.T) {
	app := mailmessage.App{Name: "IoT OS", URL: "http://api.example.test", Year: time.Now().Year()}
	portal := "http://portal.example.test"
	token := "0123456789abcdefghijABCDEFGHIJ0123456789abcdefghijABCDEFGHIJ0123"
	expires := time.Date(2026, 1, 10, 21, 5, 0, 0, time.UTC)

	input, err := json.Marshal(map[string]any{
		"app": map[string]string{"name": app.Name, "url": app.URL, "portal": portal},
		"messages": []map[string]any{{
			"organization_invitation": map[string]string{"organization": "Acme & <Co>", "token": token, "expires_at": expires.Format(time.DateTime)},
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

	messages, err := administration.InvitationMail(portal, app, "Acme & <Co>", token, expires).Messages(nil)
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
