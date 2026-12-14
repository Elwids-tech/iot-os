package feature_test

import (
	"bytes"
	"encoding/json"
	osexec "os/exec"
	"path/filepath"
	"testing"
	"time"

	"go.laravel.com/mail"

	"app/domain/adapters"
	"app/domain/branding"
	"app/support/mailmessage"
	"app/tests"
)

// The certificate mail is CertificateExpiringNotification's, for each certificate,
// expiring or expired, with and without a data source to link to, and in a brand.
func TestTheCertificateMailIsThePHPApplications(t *testing.T) {
	app := mailmessage.App{Name: "IoT OS", URL: "http://api.example.test", Year: time.Now().Year()}
	portal := "http://portal.example.test"
	type message struct {
		certificate string
		expires     time.Time
		adapter     *string
		brand       *mailmessage.Brand
	}
	brand := &mailmessage.Brand{Name: "Beacon View", Home: "https://portal.beacon.example.test", Logo: "https://api.example.test/api/v1/brand-assets/abc/logo.png",
		SupportURL: "https://help.beacon.example.test"}
	adapter := "00000000-0000-4000-8000-0000000e9901"
	messages := []message{
		{"server", time.Date(2099, 12, 24, 10, 0, 0, 0, time.UTC), &adapter, nil},
		{"platform", time.Date(2099, 1, 5, 0, 0, 0, 0, time.UTC), nil, nil},
		{"server", time.Date(2020, 3, 1, 8, 0, 0, 0, time.UTC), nil, nil},
		{"platform", time.Date(2020, 11, 30, 23, 0, 0, 0, time.FixedZone("", 5*3600+1800)), &adapter, nil},
		{"server", time.Date(2099, 2, 1, 0, 0, 0, 0, time.UTC), &adapter, brand},
		{"platform", time.Date(2021, 6, 15, 12, 0, 0, 0, time.UTC), nil, brand},
	}
	var specs []map[string]any
	for _, m := range messages {
		spec := map[string]any{"certificate_expiring": map[string]any{"organization": "Acme & <Co>", "uuid": "00000000-0000-4000-8000-0000000e9900",
			"connection": `Line "A"`, "certificate": m.certificate, "expires_at": m.expires.Format(time.RFC3339), "adapter": m.adapter}}
		if m.brand != nil {
			spec["brand"] = map[string]any{"name": m.brand.Name, "home_url": m.brand.Home, "logo_url": m.brand.Logo, "support_url": m.brand.SupportURL}
		}
		specs = append(specs, spec)
	}
	input, err := json.Marshal(map[string]any{"app": map[string]string{"name": app.Name, "url": app.URL, "portal": portal}, "messages": specs})
	if err != nil {
		t.Fatal(err)
	}
	command := osexec.Command("php", filepath.Join(tests.Root(), "tooling", "api-go", "render-mail.php"))
	command.Stdin = bytes.NewReader(input)
	out, err := command.Output()
	if err != nil {
		t.Fatalf("PHP failed: %v\n%s", err, out)
	}
	var php []struct {
		Subject, HTML, Text string
		From                []any
	}
	if err := json.Unmarshal(out, &php); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for i, m := range messages {
		link := portal + "/organizations/00000000-0000-4000-8000-0000000e9900/device-adapters"
		if m.adapter != nil {
			link += "/" + *m.adapter
		}
		branded := app
		branded.Brand = m.brand
		rendered, err := adapters.CertificateMail(branded, "Acme & <Co>", `Line "A"`, m.certificate, m.expires, time.Now(), link).Messages(nil)
		if err != nil {
			t.Fatal(err)
		}
		got := rendered.Mail.(mail.Message)
		if got.Subject != php[i].Subject {
			t.Errorf("%d: subject %q, PHP %q", i, got.Subject, php[i].Subject)
		}
		if got.HTML != php[i].HTML {
			t.Errorf("%d: the HTML differs from PHP's:\n%s\n--- PHP:\n%s", i, got.HTML, php[i].HTML)
		}
		if got.Text != php[i].Text {
			t.Errorf("%d: the text differs from PHP's:\n%s\n--- PHP:\n%s", i, got.Text, php[i].Text)
		}
		// PHP names a branded mail's sender by the brand; the address is the platform's.
		if m.brand != nil && (len(php[i].From) != 2 || php[i].From[1] != m.brand.Name) {
			t.Errorf("%d: PHP sends it from %v", i, php[i].From)
		}
	}
}

// A connection of an organization whose account has a brand in effect is told about
// in the brand, from the brand's name.
func Test_adapters_check_certificates_mails_in_the_brand(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, created_at, updated_at)
		select billing_account_id, 'branding', 1, 'scheduler', now(), now() from public.organizations where slug = 'beacon-labs'
		on conflict do nothing`)
	exec(t, client, `update public.brands set product_name = 'Beacon View' where billing_account_id = (select billing_account_id from public.organizations where slug = 'beacon-labs')`)
	exec(t, client, `insert into public.adapter_connections (uuid, organization_id, protocol, name, endpoint_url, runs_at, security_policy, security_mode, identity, secrets,
			client_certificate, client_certificate_expires_at, server_certificate, state, created_at, updated_at)
		values ('00000000-0000-4000-8000-0000000e9811', (select id from public.organizations where slug = 'beacon-labs'), 'opcua', 'Branded line',
			'opc.tcp://plc.example.test:4840', 'cloud', 'None', 'None', 'anonymous', 'not read', '', (now() at time zone 'utc') + interval '1 year',
			json_build_object('fingerprint', 'ee55', 'valid_to', to_char((now() + interval '5 days') at time zone 'utc', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')), 'connected', now(), now())`)
	brand, err := branding.MailBrand(client.Context(), value[int64](t, client, `select id from public.organizations where slug = 'beacon-labs'`))
	if err != nil || brand == nil || brand.Name != "Beacon View" {
		t.Fatalf("the brand is %+v (%v)", brand, err)
	}
	client.Command("adapters:check-certificates").AssertSuccessful()
	if notified := value[bool](t, client, `select (certificate_notices->'server'->>'notified_at') is not null
		from public.adapter_connections where name = 'Branded line'`); !notified {
		t.Error("the notice was not marked sent")
	}
	if logged := value[int64](t, client, `select count(*) from public.activity_log where subject_uuid = '00000000-0000-4000-8000-0000000e9811'`); logged != 1 {
		t.Errorf("%d log rows", logged)
	}
}
