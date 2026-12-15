package feature_test

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"

	"app/domain/billing"
	"app/tests"
)

// The billing catalog for the platform (spec 041, T078, Part 13a): tax rates, the
// operator's billing settings and plans, each group replayed in the order the PHP
// application was asked, from the template, then the rows it changed compared.

const billingManagerSecret = "GEZDGNBVGY3TQOJQ"

// billingBrowsers are a group's people: nobody, an organization's administrator, and
// Mona, who manages organizations behind her second step. A UUID the PHP application
// made is rewritten to the one this build made in its place, in every browser.
type billingBrowsers struct {
	guest, asha, mona *tests.Browser
	rewrite           map[string]string
}

func (b billingBrowsers) of(name string) *tests.Browser {
	switch {
	case strings.Contains(name, ".guest"):
		return b.guest
	case strings.Contains(name, ".admin"):
		return b.asha
	}

	return b.mona
}

// billingGroup replays a recorded group and compares its effects.
func billingGroup(t *testing.T, group string, setup bool, before ...func(*laraveltest.Client)) (*laraveltest.Client, billingBrowsers) {
	t.Helper()

	return billingGroupOn(t, tests.New(t), group, setup, before...)
}

// billingGroupOn is billingGroup on an application the test made itself.
func billingGroupOn(t *testing.T, client *laraveltest.Client, group string, setup bool, before ...func(*laraveltest.Client)) (*laraveltest.Client, billingBrowsers) {
	t.Helper()
	for _, prepare := range before {
		prepare(client)
	}
	if setup {
		exec(t, client, recordedSQL(t, group+".setup"))
	}
	people := billingBrowsers{guest: tests.NewBrowser(t, client.Client), asha: tests.NewBrowser(t, client.Client),
		mona: tests.NewBrowser(t, client.Client), rewrite: map[string]string{}}
	for _, browser := range []*tests.Browser{people.guest, people.asha, people.mona} {
		browser.Rewrite = people.rewrite
		browser.Clock = func(at time.Time) { client.TravelTo(at) }
	}
	people.asha.Replay(group + ".login.admin.csrf-cookie")
	people.asha.Replay(group + ".login.admin")
	people.mona.Replay(group + ".login.manager.csrf-cookie")
	people.mona.Replay(group + ".login.manager")
	for _, name := range recordedOrder(t, group+".order") {
		if strings.HasSuffix(name, ".two-step") {
			tests.Matches(t, name, people.mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, billingManagerSecret, 0)}, nil))

			continue
		}
		res := people.of(name).Replay(name)
		if res.Status == http.StatusCreated {
			learnMadeUUID(t, name, []byte(res.Body), people.rewrite)
		}
	}
	organizationEffects(t, client, group+".effects")

	return client, people
}

// learnMadeUUID keeps the UUID this build gave a new row in place of the one the PHP
// application gave it.
func learnMadeUUID(t *testing.T, name string, body []byte, rewrite map[string]string) {
	t.Helper()
	var made, recorded struct {
		Data struct {
			UUID string `json:"uuid"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &made); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(tests.Recorded(t, name).Response.Body), &recorded); err != nil {
		t.Fatal(err)
	}
	if made.Data.UUID != "" && recorded.Data.UUID != "" {
		rewrite[recorded.Data.UUID] = made.Data.UUID
	}
}

func Test_v1_admin_billing_tax_rates(t *testing.T) {
	billingGroup(t, "billing-tax", true)
}

func Test_v1_admin_billing_settings(t *testing.T) {
	billingGroup(t, "billing-settings", false)
}

func Test_v1_admin_billing_plans(t *testing.T) {
	billingGroup(t, "billing-plans", true)
}

// A plan edit that owes Acme Group's owner emails: a confirmed shorter retention, one
// email per shortened organization, and a device limit at what is placed, warned at 80%
// and 100% once this month. They are queued once the edit commits; the worker sends
// them as PHP's did.
func Test_v1_admin_billing_plans_emails(t *testing.T) {
	var mails *mailtest.Fake
	var jobs *queuetest.Fake
	client, _ := billingGroup(t, "billing-emails", true, func(client *laraveltest.Client) {
		mails = mailtest.New(client)
		jobs = queuetest.New(client)
	})
	sendBillingEmails(t, client, jobs, mails, "billing-emails.mails")
}

// Billing accounts for platform staff: the list and each filter, the pages of an account
// with a plan and usage, one past due with a card and overrides, and two on trials; then
// creating, editing, owning and deleting one, as PHP answered and stored them.
func Test_v1_admin_billing_accounts(t *testing.T) {
	billingGroup(t, "billing-accounts", true)
}

// sendBillingEmails runs the billing emails queued and compares what they sent with
// what the PHP worker sent.
func sendBillingEmails(t *testing.T, client *laraveltest.Client, jobs *queuetest.Fake, mails *mailtest.Fake, recorded string) {
	t.Helper()
	for _, queued := range jobs.Pushed[billing.DeliverBillingEmail]() {
		if queued.Queue != "alerts" {
			t.Errorf("queued on %q", queued.Queue)
		}
		if err := queued.Job.Handle(client.Context()); err != nil {
			t.Fatal(err)
		}
	}

	var want []struct {
		From    []struct{ Email, Name string }
		To      []struct{ Email, Name string }
		Subject string
		Text    string
		// Attachments are the files PHP attached, in base64.
		Attachments []struct {
			Name, Type string
			Content    []byte
		}
	}
	if err := json.Unmarshal([]byte(tests.Recorded(t, recorded).Response.Body), &want); err != nil {
		t.Fatal(err)
	}
	got := mails.Emails()
	if len(got) != len(want) {
		t.Fatalf("sent %d emails, PHP sent %d", len(got), len(want))
	}
	// PHP mails an account's organizations in the order PostgreSQL returns them (no
	// `order by`), so both sides are compared sorted.
	sort.SliceStable(want, func(i, j int) bool {
		return want[i].Subject+"\x00"+want[i].To[0].Email+"\x00"+want[i].Text < want[j].Subject+"\x00"+want[j].To[0].Email+"\x00"+want[j].Text
	})
	gotKey := func(i int) string {
		to := ""
		if len(got[i].To) > 0 {
			to = got[i].To[0].Email
		}

		return got[i].Subject + "\x00" + to + "\x00" + got[i].Text
	}
	sort.SliceStable(got, func(i, j int) bool { return gotKey(i) < gotKey(j) })
	for i, w := range want {
		email := got[i]
		if email.Subject != w.Subject || email.Text != w.Text {
			t.Errorf("email %d: %q\n%s\nPHP: %q\n%s", i, email.Subject, email.Text, w.Subject, w.Text)
		}
		if len(email.To) != 1 || email.To[0].Email != w.To[0].Email {
			t.Errorf("email %d to %+v, PHP %+v", i, email.To, w.To)
		}
		if email.From.Email != w.From[0].Email || email.From.Name != w.From[0].Name {
			t.Errorf("email %d from %+v, PHP %+v", i, email.From, w.From[0])
		}
		if len(email.Attachments) != len(w.Attachments) {
			t.Fatalf("email %d has %d attachments, PHP %d", i, len(email.Attachments), len(w.Attachments))
		}
		for n, file := range w.Attachments {
			attached := email.Attachments[n]
			content, err := attached.Read(client.Context())
			if err != nil {
				t.Fatal(err)
			}
			if attached.Name() != file.Name || !strings.HasPrefix(attached.ContentType(), file.Type) {
				t.Errorf("email %d attaches %s (%s), PHP %s (%s)", i, attached.Name(), attached.ContentType(), file.Name, file.Type)
			}
			if problem := tests.SamePDF(t, strings.ReplaceAll(recorded+"."+file.Name, "/", "-"), content, file.Content); problem != "" {
				t.Errorf("email %d: %s differs: %s", i, file.Name, problem)
			}
		}
	}
}
