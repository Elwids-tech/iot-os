package feature_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/mailtest"

	"app/tests"
)

// The public site's form asking for access (spec 041, Part 13g-4), replayed under each
// setting the PHP application answered it with, each from the address it was sent from;
// then the mails each setting queued.
func Test_site_access_requests_store(t *testing.T) {
	settings := []struct {
		name    string
		env     map[string]string
		address string
		names   []string
		mails   string
	}{
		{"closed", map[string]string{"ACCESS_REQUEST_EMAIL": "", "ACCESS_REQUEST_RETURN_URL": ""}, "203.0.113.61",
			[]string{"access.closed.invalid", "access.closed"}, ""},
		{"json", map[string]string{"ACCESS_REQUEST_EMAIL": "access@example.test", "ACCESS_REQUEST_RETURN_URL": ""}, "203.0.113.62",
			[]string{"access.json.invalid", "access.json.missing", "access.json", "access.json.bot", "access.json.page", "access.json.too-many"},
			"access.mails.json"},
		{"site", map[string]string{"ACCESS_REQUEST_EMAIL": "access@example.test", "ACCESS_REQUEST_RETURN_URL": "https://site.example.test/access?from=form"},
			"203.0.113.63", []string{"access.site", "access.site.invalid", "access.site.bot", "access.site.script", "access.site.script.invalid"},
			""},
		{"site without a query", map[string]string{"ACCESS_REQUEST_EMAIL": "access@example.test", "ACCESS_REQUEST_RETURN_URL": "https://site.example.test/access"},
			"203.0.113.64", []string{"access.site.plain"}, ""},
	}
	// The PHP application looked at the queue after the last two settings together.
	var siteMails []queuedMail
	for i, setting := range settings {
		t.Run(setting.name, func(t *testing.T) {
			client := tests.NewWithEnv(t, setting.env)
			mails := mailtest.New(client)
			asker := tests.NewBrowser(t, client.Client)
			asker.Address = setting.address
			asker.Clock = func(at time.Time) { client.TravelTo(at) }
			for _, name := range setting.names {
				asker.Replay(name)
			}
			var queued []queuedMail
			for _, mail := range mails.QueuedEmails() {
				if mail.Queue != "alerts" {
					t.Errorf("a mail queued on %q", mail.Queue)
				}
				queued = append(queued, queuedMail{mail.Email.To[0].Email, mail.Email.Subject, mail.Email.Text, nil})
				for _, to := range mail.Email.ReplyTo {
					queued[len(queued)-1].ReplyTo = append(queued[len(queued)-1].ReplyTo, [2]string{to.Email, to.Name})
				}
			}
			switch {
			case setting.mails != "":
				sameMails(t, setting.mails, queued)
			case i >= 2:
				siteMails = append(siteMails, queued...)
			case len(queued) > 0:
				t.Errorf("%d mails queued with nowhere to send them", len(queued))
			}
		})
	}
	sameMails(t, "access.mails.site", siteMails)
}

type queuedMail struct {
	To, Subject, Text string
	ReplyTo           [][2]string
}

// sameMails checks the mails queued are the ones the PHP application queued: to, subject,
// Reply-To, and every line of each in its text.
func sameMails(t *testing.T, name string, queued []queuedMail) {
	t.Helper()
	var recorded []struct {
		To      string      `json:"to"`
		Subject string      `json:"subject"`
		ReplyTo [][2]string `json:"reply_to"`
		Lines   []string    `json:"lines"`
	}
	if err := json.Unmarshal(tests.Recorded(t, name).Response.Body, &recorded); err != nil {
		t.Fatal(err)
	}
	if len(queued) != len(recorded) {
		t.Fatalf("%s: %d mails queued, the PHP application queued %d", name, len(queued), len(recorded))
	}
	for i, want := range recorded {
		got := queued[i]
		if got.To != want.To || got.Subject != want.Subject || !reflect.DeepEqual(got.ReplyTo, want.ReplyTo) {
			t.Errorf("%s %d: to %q, %q, reply to %v; PHP to %q, %q, reply to %v", name, i, got.To, got.Subject, got.ReplyTo, want.To, want.Subject, want.ReplyTo)
		}
		for _, line := range want.Lines {
			if !strings.Contains(got.Text, line) {
				t.Errorf("%s %d: the mail has no line %q:\n%s", name, i, line, got.Text)
			}
		}
	}
}
