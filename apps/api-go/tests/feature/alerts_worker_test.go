package feature_test

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"

	"app/domain/devices"
	"app/support/smtp"
	"app/support/webpush"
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

// Alert pushes (spec 041, T070): the same transitions push to the phones of the people
// with push on, encrypted for each device and signed with the deployment's key; each
// device's push service answers in its own way, and from the fourth activation in a
// minute a summary goes at the minute's end instead, as the PHP application did.
func Test_alerts_worker_sends_alert_pushes(t *testing.T) {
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
		Devices map[string]struct{ Public, Private, Auth string }
	}
	if err := json.Unmarshal(recorded.Response.Body, &keys); err != nil {
		t.Fatal(err)
	}
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken,
		"WEBPUSH_VAPID_PUBLIC_KEY": keys.VAPID.PublicKey, "WEBPUSH_VAPID_PRIVATE_KEY": keys.VAPID.PrivateKey})
	mailtest.New(client)
	jobs := queuetest.New(client)
	services := httpclienttest.New(client).
		Respond("push.example.test/accept", httpclienttest.Status(201)).
		Respond("push.example.test/gone", httpclienttest.Status(410)).
		Respond("push.example.test/refused", httpclienttest.Text("bad request").WithStatus(400)).
		Respond("push.example.test/mismatch", httpclienttest.Text("VapidPkHashMismatch").WithStatus(403)).
		Respond("push.example.test/busy", httpclienttest.Status(500)).
		PreventStrayRequests()
	exec(t, client, setup)

	// The jobs each step queued, as the queue runs them: emails and pushes in order.
	work := func() {
		t.Helper()
		queued, err := db.Select[struct{ UUID, Channel string }](client.Context(), `select uuid::text as uuid, channel from public.automation_alert_deliveries
			where status = 'pending' and attempts = 0 order by id`)
		if err != nil {
			t.Fatal(err)
		}
		for _, delivery := range queued {
			var err error
			if delivery.Channel == "push" {
				err = devices.DeliverAlertPush{Delivery: delivery.UUID}.Handle(client.Context())
			} else {
				err = devices.DeliverAlertEmail{Delivery: delivery.UUID}.Handle(client.Context())
			}
			if err != nil && err.Error() != "Push services did not answer; retry scheduled." {
				t.Errorf("delivery %s: %v", delivery.UUID, err)
			}
		}
	}
	tick := func(id string) {
		t.Helper()
		if err := devices.TickAction(client.Context(), id+strings.Repeat("0", 62)); err != nil {
			t.Fatal(id, err)
		}
		work()
	}
	for _, id := range []string{"a1", "b2", "b3", "b4", "b5"} {
		tick(id)
	}
	summary := value[string](t, client, `select uuid::text from public.push_summaries where status = 'pending'`)
	if queued := jobs.Pushed[devices.DeliverPushSummary](); len(queued) != 1 || queued[0].Job.Summary != summary || queued[0].Delay < 59*time.Second || queued[0].Delay > 60*time.Second {
		t.Errorf("the summary was queued as %+v", queued)
	}
	// Before its window ends, the summary waits for what is left of it, counted in whole
	// seconds: a minute, or 59 seconds when a second turned since it was queued.
	if err := (devices.DeliverPushSummary{Summary: summary}).Handle(client.Context()); err == nil ||
		(!strings.Contains(err.Error(), "released itself for 1m0s") && !strings.Contains(err.Error(), "released itself for 59s")) {
		t.Errorf("the summary ran before its window ended: %v", err)
	}
	client.Travel(61 * time.Second)
	if err := (devices.DeliverPushSummary{Summary: summary}).Handle(client.Context()); err != nil {
		t.Errorf("the summary: %v", err)
	}
	tick("a2")
	organizationEffects(t, client, "push.effects")

	// What each push service was sent: the same headers, a token the deployment signed,
	// and a body the device reads as PHP's, alerts named by this build's ids.
	var want []struct {
		URL     string
		Headers map[string]*string
		Body    []byte
	}
	if err := json.Unmarshal(tests.Recorded(t, "push.requests").Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	var got []*httpclienttest.Request
	for _, sent := range services.Sent() {
		if strings.HasPrefix(sent.URL, "https://push.example.test/") {
			got = append(got, sent)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("sent %d pushes, PHP sent %d", len(got), len(want))
	}
	alerts := map[string]string{}
	same := func(php, ours string) bool {
		if known, has := alerts[php]; has {
			return known == ours
		}
		alerts[php] = ours

		return true
	}
	for i, w := range want {
		g := got[i]
		answer := strings.TrimPrefix(w.URL, "https://push.example.test/")
		if g.URL != w.URL {
			t.Errorf("push %d went to %s, PHP's to %s", i, g.URL, w.URL)
			continue
		}
		for name, value := range w.Headers {
			switch name {
			case "Authorization":
				token, key, _ := strings.Cut(strings.TrimPrefix(g.Header.Get(name), "vapid t="), ", k=")
				claims, err := webpush.Verify(token, keys.VAPID.PublicKey)
				if err != nil || key != keys.VAPID.PublicKey || claims["aud"] != "https://push.example.test" || claims["sub"] != "http://localhost" {
					t.Errorf("push %d is signed %v %v", i, claims, err)
				}
			case "Topic":
				if value == nil || !same(*value, g.Header.Get(name)) {
					t.Errorf("push %d's topic is %q, PHP's %v", i, g.Header.Get(name), value)
				}
			case "Content-Length":
				if value == nil || strconv.Itoa(len(g.Body)) != *value {
					t.Errorf("push %d is %d bytes, PHP's %v", i, len(g.Body), value)
				}
			default:
				if value != nil && g.Header.Get(name) != *value {
					t.Errorf("push %d's %s is %q, PHP's %q", i, name, g.Header.Get(name), *value)
				}
			}
		}
		device := keys.Devices[answer]
		subscription := webpush.Subscription{PublicKey: device.Public, Auth: device.Auth, Encoding: "aes128gcm"}
		ours, err := webpush.Decrypt(subscription, device.Private, g.Body, nil)
		if err != nil {
			t.Fatalf("push %d does not decrypt: %v", i, err)
		}
		tests.AssertConforms(t, tests.SharedSchema(t, "push/v1/alert-push.v1.schema.json"), string(ours))
		theirs, err := webpush.Decrypt(subscription, device.Private, w.Body, nil)
		if err != nil {
			t.Fatalf("PHP's push %d does not decrypt: %v", i, err)
		}
		// Times are each build's own; alerts are named by the ids each build gave them.
		occurred := regexp.MustCompile(`"occurred_at":"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"`)
		named := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
		normal := func(body []byte, php bool) string {
			text := occurred.ReplaceAllString(string(body), `"occurred_at":"…"`)
			for _, id := range named.FindAllString(text, -1) {
				if mapped, has := alerts[strings.ReplaceAll(id, "-", "")]; has && php {
					text = strings.ReplaceAll(text, id, mapped[:8]+"-"+mapped[8:12]+"-"+mapped[12:16]+"-"+mapped[16:20]+"-"+mapped[20:])
				}
			}

			return text
		}
		if a, b := normal(ours, false), normal(theirs, true); a != b || !occurred.Match(ours) {
			t.Errorf("push %d reads\n%s\nPHP's\n%s", i, ours, theirs)
		}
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
