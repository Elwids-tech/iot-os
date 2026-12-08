package feature_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"

	"app/domain/integrations"
	"app/tests"
)

// An application's webhook (spec 041, Part 11j): configuring it, with the destinations
// refused, its deliveries, retrying and disabling, replayed against what the PHP
// application answered; then the worker delivering Event reader's events to a faked
// receiver, step for step as WebhookDispatch did, with the same bodies, each signed with
// the webhook's secret.
func Test_integration_webhooks(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_WEBHOOK_LOCAL_SINK_ENABLED": "true", "IOT_WEBHOOK_ALLOWED_HOSTS": "hooks.example.test,hooks.example.invalid"})
	// The applications, alerts and events of the reads and the event feed (Parts 11c, 11f).
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, recordedSQL(t, "apps.events-setup"))
	exec(t, client, recordedSQL(t, "apps.webhooks-setup"))

	manager := tests.NewBrowser(t, client.Client)
	manager.Replay("apps.webhooks.login.csrf-cookie")
	manager.Replay("apps.webhooks.login")
	for _, name := range []string{"show.none", "configure.invalid", "configure.empty", "configure.host", "configure.port", "configure.query",
		"configure.unresolved", "configure.abilities", "configure.stale", "configure", "show", "configure.again", "deliveries", "deliveries.page-2",
		"deliveries.invalid", "deliveries.none", "retry.delivered", "retry.stale", "retry.invalid", "retry.unknown", "retry", "deliveries.after",
		"disable.stale", "disable", "retry.inactive", "disable.none"} {
		manager.Replay("apps.webhooks." + name)
	}
	organizationEffects(t, client, "apps.webhooks-effects")

	// The worker, the receiver answering each try as the recorded one did.
	var answers []any
	receiver := httpclienttest.New(client).Respond("*", httpclienttest.AnswerFunc(func(*httpclienttest.Request) httpclienttest.Answer {
		var answer any
		if len(answers) > 0 {
			answer, answers = answers[0], answers[1:]
		}
		if status, isNumber := answer.(float64); isNumber {
			return httpclienttest.Status(int(status))
		}

		return httpclienttest.FailedConnection()
	})).PreventStrayRequests()
	ctx := client.Context()
	hook, err := db.SelectOne[struct {
		ID     int64
		Secret string
	}](ctx, `select w.id, w.secret from public.integration_webhooks w join public.integration_applications a on a.id = w.integration_application_id
		where a.uuid = '00000000-0000-4000-8000-0000000ab0e8'`)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := crypt.DecryptString(ctx, hook.Secret)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, client, recordedSQL(t, "apps.webhooks-rewind"))
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "apps.webhooks.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	for _, step := range order {
		told, isTick := strings.CutPrefix(step, "tick:")
		if !isTick {
			exec(t, client, recordedSQL(t, step))

			continue
		}
		var more []any
		if err := json.Unmarshal([]byte(told), &more); err != nil {
			t.Fatal(err)
		}
		answers = append(answers, more...)
		if err := integrations.TickWebhook(ctx, hook.ID); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
	}
	organizationEffects(t, client, "apps.webhooks-worked")

	// What went to the receiver, in order: the same URL and body for the same event, under
	// the delivery's identity, signed over the time, the identity and the body.
	var want []struct {
		URL   string `json:"url"`
		Body  string `json:"body"`
		Event int64  `json:"event"`
	}
	if err := json.Unmarshal(tests.Recorded(t, "apps.webhooks.sent").Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	sent := receiver.Sent()
	if len(sent) != len(want) {
		t.Fatalf("this build sent %d requests, PHP %d", len(sent), len(want))
	}
	for i, request := range sent {
		id := request.Header.Get("X-Iot-Delivery-Id")
		event, err := db.SelectOne[int64](ctx, `select e.sequence from public.integration_webhook_deliveries d
			join public.integration_events e on e.id = d.integration_event_id where d.uuid::text = ?`, id)
		if err != nil {
			t.Fatalf("request %d names delivery %q: %v", i, id, err)
		}
		got := struct {
			URL   string `json:"url"`
			Body  string `json:"body"`
			Event int64  `json:"event"`
		}{request.URL, string(request.Body), event}
		if !reflect.DeepEqual(got, want[i]) {
			t.Errorf("request %d:\nthis build %+v\nPHP        %+v", i, got, want[i])
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(request.Header.Get("X-Iot-Timestamp") + "." + id + "." + string(request.Body)))
		if signature := request.Header.Get("X-Iot-Signature"); signature != "v1="+hex.EncodeToString(mac.Sum(nil)) {
			t.Errorf("request %d is signed %q", i, signature)
		}
		if kind := request.Header.Get("Content-Type"); kind != "application/json" {
			t.Errorf("request %d is %q", i, kind)
		}
	}
}

// The worker as the stack runs it: one pass takes a step for each enabled webhook.
func Test_integration_webhooks_worker_command(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_WEBHOOK_LOCAL_SINK_ENABLED": "true"})
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, recordedSQL(t, "apps.events-setup"))
	exec(t, client, `insert into public.integration_webhooks (uuid, integration_application_id, url, secret, revision, grant_revision, enabled, cursor, created_at, updated_at)
		select gen_random_uuid(), id, 'http://webhook-sink:8080/events', 'unused', 1, grant_revision, true, 0, now(), now()
		from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ab0e8'`)
	// The secret cannot be read, so the pass reports the step and goes on.
	exec(t, client, `update public.integration_webhooks set secret = 'unreadable'`)
	httpclienttest.New(client).PreventStrayRequests()
	result := client.Command("integrations:webhooks-work --once").AssertSuccessful()
	if !strings.Contains(result.Stdout+result.Stderr, "Webhook worker pass failed; durable work will be retried.") {
		t.Errorf("the worker said:\n%s%s", result.Stdout, result.Stderr)
	}
	// The delivery was kept before the send that could not be signed.
	if kept := value[int64](t, client, `select count(*) from public.integration_webhook_deliveries where status = 'pending'`); kept != 1 {
		t.Errorf("%d deliveries are waiting", kept)
	}
}
