package feature_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"

	"app/domain/devices"
	"app/tests"
)

// Notification rules only the PHP application's tests checked (specs 022 and 033).

const pushDevicesPath = "/api/v1/notifications/push/devices"

// pushClient is an application that can push, and a browser subscription to it.
func pushClient(t *testing.T) (*laraveltest.Client, map[string]any) {
	t.Helper()
	var keys struct {
		VAPID struct {
			PublicKey  string `json:"publicKey"`
			PrivateKey string `json:"privateKey"`
		}
		Devices map[string]struct{ Public, Auth string }
	}
	if err := json.Unmarshal(tests.Recorded(t, "browsers.setup").Response.Body, &keys); err != nil {
		t.Fatal(err)
	}
	client := tests.NewWithEnv(t, map[string]string{"WEBPUSH_VAPID_PUBLIC_KEY": keys.VAPID.PublicKey, "WEBPUSH_VAPID_PRIVATE_KEY": keys.VAPID.PrivateKey, "SESSION_DRIVER": "database"})
	exec(t, client, `delete from public.push_devices`)
	device := keys.Devices["accept"]

	return client, map[string]any{"keys": map[string]any{"p256dh": device.Public, "auth": device.Auth}}
}

// registerPush turns push on in a browser, and gives the device's UUID.
func registerPush(t *testing.T, browser *tests.Browser, subscription map[string]any, label string) string {
	t.Helper()
	res := browser.Send(http.MethodPost, pushDevicesPath, map[string]any{"endpoint": "https://push.example.test/" + label, "keys": subscription["keys"], "label": label}, nil)
	var made struct{ Data struct{ UUID string } }
	if err := json.Unmarshal([]byte(res.Body), &made); err != nil || res.Status != http.StatusCreated {
		t.Fatalf("registering %s answers %d %s", label, res.Status, res.Body)
	}

	return made.Data.UUID
}

const pushLabels = `select coalesce(string_agg(label, ', ' order by label), '') from public.push_devices device join public.users person on person.id = device.user_id where person.email = `

func Test_kept_notifications_RegisteringAgainNeverUndoesPushOffEverywhere(t *testing.T) {
	client, subscription := pushClient(t)
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	registerPush(t, asha, subscription, "Laptop")
	settings := func() (read struct {
		Data struct {
			Enabled  bool
			Revision int
			Levels   map[string]bool
		}
	}) {
		t.Helper()
		if err := json.Unmarshal([]byte(asha.Send(http.MethodGet, "/api/v1/notifications/push", nil, nil).Body), &read); err != nil {
			t.Fatal(err)
		}

		return read
	}
	on := settings()
	if !on.Data.Enabled {
		t.Fatal("registering a browser did not turn push on")
	}
	if res := asha.Send(http.MethodPut, "/api/v1/notifications/push", map[string]any{"revision": on.Data.Revision, "enabled": false, "levels": on.Data.Levels}, nil); res.Status != http.StatusOK {
		t.Fatalf("turning push off answers %d %s", res.Status, res.Body)
	}
	registerPush(t, asha, subscription, "Phone")
	if settings().Data.Enabled {
		t.Error("another browser turned push on again")
	}
	if got := value[string](t, client, pushLabels+"'admin@example.test'"); got != "Laptop, Phone" {
		t.Errorf("the devices are %q", got)
	}
}

func Test_kept_notifications_SigningOutRemovesOnlyThisBrowsersPush(t *testing.T) {
	client, subscription := pushClient(t)
	laptop, phone := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	for browser, label := range map[*tests.Browser]string{laptop: "Laptop", phone: "Phone"} {
		browser.SignIn("admin@example.test")
		registerPush(t, browser, subscription, label)
	}
	if res := laptop.Send(http.MethodPost, "/api/v1/auth/logout", nil, nil); res.Status != http.StatusOK && res.Status != http.StatusNoContent {
		t.Fatalf("signing out answers %d %s", res.Status, res.Body)
	}
	if got := value[string](t, client, pushLabels+"'admin@example.test'"); got != "Phone" {
		t.Errorf("the devices left are %q", got)
	}
}

// Turning the second step on signs the person's other browsers out, and stops their
// push; this browser keeps its own.
func Test_kept_notifications_ANewSecondStepKeepsOnlyThisBrowsersPush(t *testing.T) {
	client, subscription := pushClient(t)
	mailtest.New(client)
	laptop, phone := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	for browser, label := range map[*tests.Browser]string{laptop: "Laptop", phone: "Phone"} {
		browser.SignIn("viewer@example.test")
		registerPush(t, browser, subscription, label)
	}
	laptop.Send(http.MethodPost, "/api/v1/auth/confirm-password", map[string]any{"password": tests.CastPassword}, nil)
	var setup struct {
		Key string `json:"setup_key"`
	}
	if err := json.Unmarshal([]byte(laptop.Send(http.MethodPost, setupPath, nil, nil).Body), &setup); err != nil {
		t.Fatal(err)
	}
	if res := laptop.Send(http.MethodPost, setupPath+"/confirm", map[string]any{"code": codeFor(t, client, strings.ReplaceAll(setup.Key, " ", ""), 0)}, nil); res.Status != http.StatusOK {
		t.Fatalf("confirming the second step answers %d %s", res.Status, res.Body)
	}
	if got := value[string](t, client, pushLabels+"'viewer@example.test'"); got != "Laptop" {
		t.Errorf("the devices left are %q", got)
	}
}

// Removing a lost phone's push signs that phone out.
func Test_kept_notifications_RemovingADeviceEndsItsSession(t *testing.T) {
	client, subscription := pushClient(t)
	laptop, phone := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	laptop.SignIn("admin@example.test")
	phone.SignIn("admin@example.test")
	lost := registerPush(t, phone, subscription, "Phone")
	if res := laptop.Send(http.MethodDelete, pushDevicesPath+"/"+lost, nil, nil); res.Status != http.StatusNoContent {
		t.Fatalf("removing the phone answers %d %s", res.Status, res.Body)
	}
	if res := phone.Send(http.MethodGet, "/api/v1/me", nil, nil); res.Status != http.StatusUnauthorized {
		t.Errorf("the lost phone is still signed in: %d %s", res.Status, res.Body)
	}
	if res := laptop.Send(http.MethodGet, "/api/v1/me", nil, nil); res.Status != http.StatusOK {
		t.Errorf("the laptop answers %d %s", res.Status, res.Body)
	}
}

// A push the service refuses over the server's own token, or a device whose key is no
// point on the curve, fails that push and keeps the device.
func Test_kept_notifications_ARefusedServerTokenKeepsTheDevice(t *testing.T) {
	client, subscription := pushClient(t)
	services := httpclienttest.New(client).
		Respond("push.example.test/Refused", httpclienttest.Text(`{"reason":"BadJwtToken"}`).WithStatus(http.StatusForbidden)).
		PreventStrayRequests()
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	refused, broken := registerPush(t, asha, subscription, "Refused"), registerPush(t, asha, subscription, "Broken")
	if res := asha.Send(http.MethodPost, pushDevicesPath+"/"+refused+"/test", nil, nil); !strings.Contains(res.Body, `"status":"failed"`) {
		t.Errorf("the refused push answers %d %s", res.Status, res.Body)
	}
	encrypter, err := crypt.New(tests.AppKey, crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, client, `update public.push_devices set public_key = ? where uuid = ?::uuid`,
		encrypter.EncryptString(base64.RawURLEncoding.EncodeToString([]byte("\x04"+strings.Repeat("\x01", 64)))), broken)
	if res := asha.Send(http.MethodPost, pushDevicesPath+"/"+broken+"/test", nil, nil); !strings.Contains(res.Body, `"status":"failed"`) {
		t.Errorf("the unusable key answers %d %s", res.Status, res.Body)
	}
	if got := value[string](t, client, `select string_agg(label || ' ' || (last_failed_at is not null), ', ' order by label) from public.push_devices`); got != "Broken true, Refused true" {
		t.Errorf("the devices are %q", got)
	}
	if sent := len(services.Sent()); sent != 1 {
		t.Errorf("%d pushes went out", sent)
	}
}

// Turning emails off stops one that is already queued.
func Test_kept_notifications_TheMasterSwitchCancelsAQueuedEmail(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{
		"NOTIFICATION_INGEST_TOKEN": "recorded-monitoring-ingest-token-0000000001", "NOTIFICATION_OPERATOR_EMAIL": "operator-989@example.test",
		"QUEUE_CONNECTION": "database",
	})
	mails := mailtest.New(client)
	exec(t, client, recordedSQL(t, "monitoring-ingest.setup"))
	exec(t, client, `delete from public.notification_email_deliveries`)
	res := tests.NewBrowser(t, client.Client).Send(http.MethodPost, "/api/internal/notifications/alertmanager", map[string]any{"alerts": []any{map[string]any{
		"status": "firing", "fingerprint": "kept-fingerprint", "startsAt": "2026-01-10T09:00:00Z", "endsAt": "2026-01-10T10:00:00Z",
		"labels":      map[string]any{"alertname": "ApiUnhealthy", "severity": "critical", "service": "api", "environment": "staging"},
		"annotations": map[string]any{"summary": "API readiness failed"},
	}}}, map[string]string{"Authorization": "Bearer recorded-monitoring-ingest-token-0000000001"})
	if res.Status != http.StatusOK {
		t.Fatalf("the alert answers %d %s", res.Status, res.Body)
	}
	delivery := value[int64](t, client, `select id from public.notification_email_deliveries where status = 'pending'`)
	exec(t, client, `update public.notification_preferences set email_enabled = false where user_id = (select id from public.users where email = 'operator-989@example.test')`)
	if err := (devices.DeliverNotificationEmail{Delivery: delivery}).Handle(client.Context()); err != nil {
		t.Fatal(err)
	}
	if got := value[string](t, client, `select status from public.notification_email_deliveries where id = ?`, delivery); got != "cancelled" || len(mails.Emails()) != 0 {
		t.Errorf("the email is %s, and %d went out", got, len(mails.Emails()))
	}
	if !value[bool](t, client, `select active from public.notification_events order by id desc limit 1`) {
		t.Error("the event is hidden with its email")
	}
}
