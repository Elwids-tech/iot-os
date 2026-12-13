package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/mailtest"

	"app/domain/devices"
	"app/tests"
)

// What the platform's own monitoring reports (spec 041, Part 15a), replayed against
// what the PHP application answered: the ingest token, Alertmanager's alerts (a retry,
// a recovery, a firing after its recovery, a level the operator does not want), the
// watchdog and its settings; then the alerts worker sends what was queued, and the
// events, deliveries and emails are compared.
func Test_monitoring_ingest(t *testing.T) {
	var names []string
	if err := json.Unmarshal(tests.Recorded(t, "monitoring-ingest.order").Request.Body, &names); err != nil {
		t.Fatal(err)
	}
	client := tests.NewWithEnv(t, map[string]string{
		"NOTIFICATION_INGEST_TOKEN": "recorded-monitoring-ingest-token-0000000001", "NOTIFICATION_OPERATOR_EMAIL": "operator-989@example.test",
		"QUEUE_CONNECTION": "database",
	})
	mails := mailtest.New(client)
	sql := func(name string) {
		var query string
		if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &query); err != nil {
			t.Fatal(err)
		}
		exec(t, client, query)
	}
	sql("monitoring-ingest.setup")
	browser := tests.NewBrowser(t, client.Client)
	for _, name := range names {
		if tests.Recorded(t, name).Request.Method == "SQL" {
			sql(name)
			continue
		}
		browser.Replay(name)
	}

	var queued int
	if err := json.Unmarshal(tests.Recorded(t, "monitoring-ingest.jobs").Response.Body, &queued); err != nil {
		t.Fatal(err)
	}
	if got := value[int](t, client, `select count(*)::int from api_go.jobs where queue = 'alerts'`); got != queued {
		t.Errorf("%d emails were queued for the alerts worker, the PHP application queued %d", got, queued)
	}
	pending, err := db.Select[int64](client.Context(), `select id from public.notification_email_deliveries where status = 'pending' order by id`)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range pending {
		if err := (devices.DeliverNotificationEmail{Delivery: id}).Handle(client.Context()); err != nil {
			t.Errorf("delivery %d: %v", id, err)
		}
	}
	organizationEffects(t, client, "monitoring-ingest.effects")

	var want []struct {
		To      []struct{ Email string }
		Subject string
		Text    string
	}
	if err := json.Unmarshal(tests.Recorded(t, "monitoring-ingest.mails").Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	got := mails.Emails()
	if len(got) != len(want) {
		t.Errorf("sent %d emails, PHP sent %d", len(got), len(want))
	}
	for i, w := range want[:min(len(want), len(got))] {
		if got[i].Subject != w.Subject || strings.TrimSpace(got[i].Text) != strings.TrimSpace(w.Text) {
			t.Errorf("email %d: %q\n%s\nPHP: %q\n%s", i, got[i].Subject, got[i].Text, w.Subject, w.Text)
		}
		if len(got[i].To) != 1 || got[i].To[0].Email != w.To[0].Email {
			t.Errorf("email %d to %+v, PHP %+v", i, got[i].To, w.To)
		}
	}
}
