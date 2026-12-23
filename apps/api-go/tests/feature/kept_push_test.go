package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/httpclienttest"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"

	"app/domain/devices"
	"app/tests"
)

// Push at portal addresses (spec 036, FR-032), where only the PHP application's own
// tests checked it.

// An alert is pushed to the platform's portal and to every address of its
// organization's account, never to another account's.
func Test_alert_pushes_never_reach_another_accounts_address(t *testing.T) {
	recorded := tests.Recorded(t, "push.setup")
	var setup string
	if err := json.Unmarshal(recorded.Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	var keys struct {
		VAPID struct {
			PublicKey  string `json:"publicKey"`
			PrivateKey string `json:"privateKey"`
		}
	}
	if err := json.Unmarshal(recorded.Response.Body, &keys); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, host string
		reached    bool
	}{
		{"the platform's portal", "", true},
		{"the account's name", "acme.portal.example.test", true},
		{"the account's domain", "monitor.example.test", true},
		{"another account's name", "paused.portal.example.test", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := addressClient(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken,
				"WEBPUSH_VAPID_PUBLIC_KEY": keys.VAPID.PublicKey, "WEBPUSH_VAPID_PRIVATE_KEY": keys.VAPID.PrivateKey})
			mailtest.New(client)
			queuetest.New(client)
			services := httpclienttest.New(client).Respond("push.example.test/*", httpclienttest.Status(201)).PreventStrayRequests()
			exec(t, client, setup)
			exec(t, client, `update public.push_devices set portal_address_id = (select id from public.portal_addresses where host = ?)`, test.host)
			if err := devices.TickAction(client.Context(), "a1"+strings.Repeat("0", 62)); err != nil {
				t.Fatal(err)
			}
			for {
				next := value[string](t, client, `select coalesce(min(uuid::text), '') from public.automation_alert_deliveries where channel = 'push' and status = 'pending'`)
				if next == "" {
					break
				}
				if err := (devices.DeliverAlertPush{Delivery: next}).Handle(client.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if sent := len(services.Sent()); (sent > 0) != test.reached {
				t.Errorf("%d pushes were sent", sent)
			}
			delivered := value[int64](t, client, `select count(*) from public.automation_alert_deliveries where channel = 'push' and status = 'sent'`)
			if (delivered > 0) != test.reached {
				t.Errorf("%d deliveries count as sent", delivered)
			}
		})
	}
}

// The portal says how many devices have push on elsewhere, and a device whose address is
// gone is the platform's.
func Test_v1_me_CountsPushDevicesAtOtherAddresses(t *testing.T) {
	client := addressClient(t, nil)
	exec(t, client, `delete from public.push_devices`)
	exec(t, client, `insert into public.push_devices (uuid, user_id, endpoint, endpoint_hash, public_key, auth_token, label, portal_address_id, created_at, last_synced_at)
		select gen_random_uuid(), person.id, 'endpoint', encode(sha256(device.label::bytea), 'hex'), 'key', 'auth', device.label,
			(select id from public.portal_addresses where host = device.host), now(), now()
		from (values ('one', 'admin@example.test', ''), ('two', 'admin@example.test', ''), ('three', 'admin@example.test', 'acme.portal.example.test'),
			('theirs', 'viewer@example.test', '')) device (label, email, host) join public.users person on person.email = device.email`)
	elsewhere := func(at map[string]string, count string) {
		t.Helper()
		browser := tests.NewBrowser(t, client.Client)
		browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, at)
		answers(t, browser.Send(http.MethodPost, login, map[string]any{"email": "admin@example.test", "password": tests.CastPassword}, at), http.StatusOK)
		answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, at), http.StatusOK, `"push_devices_elsewhere":`+count)
	}
	elsewhere(nil, "1")
	elsewhere(map[string]string{"Origin": "http://acme.portal.example.test:5173"}, "2")
	elsewhere(onDomain, "3")

	exec(t, client, `delete from public.portal_addresses where host = 'acme.portal.example.test'`)
	client.AssertDatabaseHas("public.push_devices", map[string]any{"label": "three", "portal_address_id": nil})
	elsewhere(nil, "0")
}
