package feature_test

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"

	"app/domain/devices"
	"app/support/smtp"
	"app/tests"
)

// The alerts worker (spec 041, T069): an alert's transitions write the deliveries and
// the bell's copies for the people its automation names, and the worker sends each
// email the recipient may still have, as the PHP application did with the same alert.
func Test_alerts_worker_sends_alert_emails(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	mails := mailtest.New(client)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "alerts.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	deliver := func() {
		t.Helper()
		pending, err := db.Select[struct{ UUID string }](client.Context(), `select uuid::text as uuid from public.automation_alert_deliveries
			where status = 'pending' and channel = 'email' order by id`)
		if err != nil {
			t.Fatal(err)
		}
		for _, delivery := range pending {
			if err := (devices.DeliverAlertEmail{Delivery: delivery.UUID}).Handle(client.Context()); err != nil {
				t.Errorf("delivery %s: %v", delivery.UUID, err)
			}
		}
	}
	// The alert opens while the brand is in effect, and clears after it lapsed.
	if err := devices.TickAction(client.Context(), "a1"+strings.Repeat("0", 62)); err != nil {
		t.Fatal(err)
	}
	deliver()
	exec(t, client, `update public.billing_allowance_overrides set value = 0 where kind = 'branding'
		and billing_account_id = (select billing_account_id from public.organizations where slug = 'acme-manufacturing')`)
	if err := devices.TickAction(client.Context(), "a2"+strings.Repeat("0", 62)); err != nil {
		t.Fatal(err)
	}
	deliver()
	organizationEffects(t, client, "alerts.effects")

	var want []struct {
		From      []struct{ Email, Name string }
		To        []struct{ Email, Name string }
		Subject   string
		Text      string
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal(tests.Recorded(t, "alerts.mails").Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	got := mails.Emails()
	if len(got) != len(want) {
		t.Fatalf("sent %d emails, PHP sent %d", len(got), len(want))
	}
	alert := value[string](t, client, `select uuid::text from public.automation_alerts where automation_deployment_id =
		(select id from public.automation_deployments where uuid = '00000000-0000-4000-8000-0000000f0021') and episode = 1`)
	recorded := regexp.MustCompile(`alerts/([0-9a-f-]{36})`)
	for i, w := range want {
		email := got[i]
		if php := recorded.FindStringSubmatch(w.Text); php != nil {
			w.Text = strings.ReplaceAll(w.Text, php[1], alert)
		}
		if email.Subject != w.Subject || email.Text != w.Text {
			t.Errorf("email %d: %q\n%s\nPHP: %q\n%s", i, email.Subject, email.Text, w.Subject, w.Text)
		}
		if email.From.Email != w.From[0].Email || email.From.Name != w.From[0].Name {
			t.Errorf("email %d from %+v, PHP %+v", i, email.From, w.From[0])
		}
		if len(email.To) != 1 || email.To[0].Email != w.To[0].Email || email.To[0].Name != w.To[0].Name {
			t.Errorf("email %d to %+v, PHP %+v", i, email.To, w.To)
		}
		named, has, err := email.Option[smtp.MessageID]()
		if err != nil || !has || !strings.HasSuffix(named.ID, "@alerts.iot-os.local") || !strings.HasSuffix(w.MessageID, "@alerts.iot-os.local>") {
			t.Errorf("email %d is named %+v, PHP %s", i, named, w.MessageID)
			continue
		}
		delivery := strings.TrimSuffix(named.ID, "@alerts.iot-os.local")
		if sent := value[string](t, client, `select d.status || ' ' || u.email from public.automation_alert_deliveries d join public.users u on u.id = d.recipient_id
			where d.uuid::text = '`+delivery+`'`); sent != "sent "+w.To[0].Email {
			t.Errorf("email %d names delivery %s, which is %s", i, delivery, sent)
		}
	}
}

// A transition that would push to someone waits for push to be ported: the runtime
// sends it again, and nothing of it stays.
func Test_alerts_worker_holds_pushes(t *testing.T) {
	client := tests.NewWithEnv(t, pushing)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "alerts.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	pushTo(t, client, "twostep@example.test")
	err := devices.TickAction(client.Context(), "a1"+strings.Repeat("0", 62))
	if err == nil || !strings.Contains(err.Error(), "push notifications") {
		t.Errorf("the alert ticks with %v", err)
	}
	if left := value[string](t, client, `select (select status from public.automation_actions where id like 'a1%') || ' ' ||
		(select count(*) from public.automation_alert_deliveries) || ' ' || (select count(*) from public.notifications where type = 'alert')`); left != "accepted 0 0" {
		t.Errorf("the held action left %s", left)
	}
}

// pushTo gives a person push with one device, as a phone that subscribed would.
func pushTo(t *testing.T, client *laraveltest.Client, email string) {
	t.Helper()
	exec(t, client, `insert into public.notification_preferences (user_id, email_enabled, revision, grid, push_enabled, created_at, updated_at)
		select id, true, 0, '{}', true, now(), now() from public.users where email = '`+email+`'
		on conflict (user_id) do update set push_enabled = true;
		insert into public.push_devices (uuid, user_id, endpoint, endpoint_hash, public_key, auth_token, label, created_at, last_synced_at)
		select gen_random_uuid(), id, 'https://push.example.test/1', repeat('c', 64), 'key', 'auth', 'Phone', now(), now() from public.users where email = '`+email+`'`)
}

// pushing is a deployment with its push keys.
var pushing = map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken, "WEBPUSH_VAPID_PUBLIC_KEY": "public", "WEBPUSH_VAPID_PRIVATE_KEY": "private"}

// The nightly prune (alerts:prune-notifications) keeps the bell's notifications 90
// days, read or not, and every other notification; push summaries go after 90 days.
func Test_alerts_prune_notifications(t *testing.T) {
	client := tests.New(t)
	var setup, left string
	if err := json.Unmarshal(tests.Recorded(t, "prune-notifications.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	result := client.Command("alerts:prune-notifications").AssertSuccessful()
	var said string
	if err := json.Unmarshal(tests.Recorded(t, "prune-notifications.output").Response.Body, &said); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(said), "\n") {
		if !strings.Contains(result.Stdout+result.Stderr, line) {
			t.Errorf("the command did not say %q: %s%s", line, result.Stdout, result.Stderr)
		}
	}
	effects := tests.Recorded(t, "prune-notifications.left")
	if err := json.Unmarshal(effects.Request.Body, &left); err != nil {
		t.Fatal(err)
	}
	if got := value[string](t, client, left); !jsonEqual(t, got, string(effects.Response.Body)) {
		t.Errorf("the prune left %s, PHP left %s", got, effects.Response.Body)
	}
}

func jsonEqual(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal([]byte(a), &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		t.Fatal(err)
	}

	return reflect.DeepEqual(x, y)
}
