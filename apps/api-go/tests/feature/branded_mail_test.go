package feature_test

import (
	"encoding/json"
	"regexp"
	"testing"

	"go.laravel.com/mail"
	"go.laravel.com/mailtest"

	"app/tests"
)

// Mail about an organization in its billing account's brand (spec 041, Part 17b; spec
// 036, research R11), replayed in the order tooling/api-go/record/branded-mail.php asked
// the PHP application: each mail sent is compared with PHP's, sender, recipient,
// subject, HTML and text. Portal addresses are on throughout: the recorder released the
// account's own addresses, so the steps PHP took with them off are the same here.
func Test_branded_mail(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"PORTAL_ADDRESSES": "on", "PORTAL_ADDRESSES_DOMAIN": "portal.example.test"})
	mails := mailtest.New(client)
	sql := func(name string) {
		var body string
		if err := json.Unmarshal(tests.Recorded(t, "branded-mail."+name).Request.Body, &body); err != nil {
			t.Fatal(err)
		}
		exec(t, client, body)
	}
	sql("setup")

	admin := tests.NewBrowser(t, client.Client)
	admin.Replay("branded-mail.login.admin.csrf-cookie")
	admin.Replay("branded-mail.login.admin")
	seen := 0
	compare := func(name string) {
		t.Helper()
		sent := mails.Emails()
		sameAsPHP(t, name, sent[seen:])
		seen = len(sent)
	}
	for _, step := range []struct{ before, name string }{
		{"", "store"}, {"", "resend"}, {"own-logo.on", "own-logo"}, {"no-logo.on", "no-logo"},
		{"address-on", "address"}, {"domain-on", "domain"},
	} {
		if step.before != "" {
			sql(step.before)
		}
		admin.Replay("branded-mail." + step.name)
		compare(step.name)
	}
	sql("addresses-off")
	sql("brand-off")
	admin.Replay("branded-mail.plain")
	compare("plain")
	sql("brand-on")

	nora := tests.NewBrowser(t, client.Client)
	nora.Replay("branded-mail.login.nora.csrf-cookie")
	nora.Replay("branded-mail.login.nora")
	nora.Replay("branded-mail.accept")
	compare("accept")
}

// The parts of a mail that differ from run to run: a link's token, and when the
// invitation it carries stops working (a week from when it was sent).
var (
	mailToken   = regexp.MustCompile(`token=[0-9A-Za-z]{64}`)
	mailExpires = regexp.MustCompile(`expires on [A-Z][a-z]{2}, [A-Z][a-z]{2} \d{1,2}, \d{4} \d{1,2}:\d{2} [AP]M\.`)
)

func steady(text string) string {
	return mailExpires.ReplaceAllString(mailToken.ReplaceAllString(text, "token=…"), "expires on ….")
}

// sameAsPHP compares the mails sent with what the PHP application sent at the step.
func sameAsPHP(t *testing.T, name string, sent []*mail.Email) {
	t.Helper()
	type address struct{ Email, Name string }
	var recorded []struct {
		From, To   []address
		Subject    string
		HTML, Text string
	}
	if err := json.Unmarshal(tests.Recorded(t, "branded-mail.mails."+name).Response.Body, &recorded); err != nil {
		t.Fatal(err)
	}
	if len(recorded) == 0 {
		t.Fatalf("%s: the PHP application sent no mail", name)
	}
	if len(sent) != len(recorded) {
		t.Fatalf("%s: %d mails sent, the PHP application sent %d", name, len(sent), len(recorded))
	}
	for i, want := range recorded {
		got := sent[i]
		if len(want.From) != 1 || got.From.Email != want.From[0].Email || got.From.Name != want.From[0].Name {
			t.Errorf("%s %d: from %+v, PHP %+v", name, i, got.From, want.From)
		}
		if len(want.To) != 1 || len(got.To) != 1 || got.To[0].Email != want.To[0].Email || got.To[0].Name != want.To[0].Name {
			t.Errorf("%s %d: to %+v, PHP %+v", name, i, got.To, want.To)
		}
		if got.Subject != want.Subject {
			t.Errorf("%s %d: subject %q, PHP %q", name, i, got.Subject, want.Subject)
		}
		if steady(got.HTML) != steady(want.HTML) {
			line, mine, theirs := firstDifference(steady(got.HTML), steady(want.HTML))
			t.Errorf("%s %d: the HTML differs from PHP's at line %d:\n%s\nPHP:\n%s", name, i, line, mine, theirs)
		}
		if steady(got.Text) != steady(want.Text) {
			line, mine, theirs := firstDifference(steady(got.Text), steady(want.Text))
			t.Errorf("%s %d: the text differs from PHP's at line %d:\n%s\nPHP:\n%s", name, i, line, mine, theirs)
		}
	}
}
