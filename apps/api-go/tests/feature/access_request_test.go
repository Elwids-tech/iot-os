package feature_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/mailtest"

	"app/tests"
)

// The public sites' form mails what a person wrote, and nothing a bot sent: a form
// without the time the page was open, one sent at once, link spam, or the hidden field
// filled. Only the last is answered as sent.
func Test_api_site_access_requests_store_MailsPeopleAndRefusesBots(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"ACCESS_REQUEST_EMAIL": "owner@example.test",
		"ACCESS_REQUEST_RETURN_URL": "https://site.example.test/request-access"})
	mails := mailtest.New(client)
	person := func(change map[string]string) url.Values {
		form := url.Values{"name": {"Quinn Quay"}, "email": {"quinn@example.test"}, "company": {"Quay Labs"}, "phone": {""},
			"message": {"We make sensors, see https://example.test and www.example.test."}, "website": {""}, "form_time": {"41250"}}
		for name, value := range change {
			form.Set(name, value)
		}

		return form
	}
	noTime := person(nil)
	noTime.Del("form_time")

	cases := []struct {
		name, field string
		form        url.Values
		back        string
		mailed      int
	}{
		{"a person", "", person(nil), "sent=1", 1},
		{"a person with a short message", "", person(map[string]string{"message": "", "form_time": "3000"}), "sent=1", 1},
		{"the hidden field", "", person(map[string]string{"website": "https://spam.example.test"}), "sent=1", 0},
		{"no time", "form_time", noTime, "error=1", 0},
		{"an empty time", "form_time", person(map[string]string{"form_time": ""}), "error=1", 0},
		{"no number", "form_time", person(map[string]string{"form_time": "soon"}), "error=1", 0},
		{"at once", "form_time", person(map[string]string{"form_time": "2999"}), "error=1", 0},
		{"a link as a name", "name", person(map[string]string{"name": "Win now https://spam.example.test"}), "error=1", 0},
		{"a link as a company", "company", person(map[string]string{"company": "www.spam.example.test"}), "error=1", 0},
		{"three links", "message", person(map[string]string{"message": "http://a.test http://b.test www.c.test"}), "error=1", 0},
		{"HTML", "message", person(map[string]string{"message": `<a href="//spam.test">Cheap</a>`}), "error=1", 0},
		{"forum markup", "message", person(map[string]string{"message": "[url=//spam.test]Cheap[/url]"}), "error=1", 0},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := len(mails.QueuedEmails())
			res := client.WithIP(fmt.Sprintf("203.0.113.%d", i+1)).WithoutRedirects().Post(accessRequestsPath, c.form)
			if want := "https://site.example.test/request-access?" + c.back; res.Status != http.StatusSeeOther || res.Header.Get("Location") != want {
				t.Fatalf("answered %d, to %q, not %q", res.Status, res.Header.Get("Location"), want)
			}
			if mailed := len(mails.QueuedEmails()) - before; mailed != c.mailed {
				t.Fatalf("mailed %d, not %d", mailed, c.mailed)
			}
			if c.field == "" {
				return
			}
			answer := client.WithIP(fmt.Sprintf("203.0.113.%d", i+1)).WithHeader("Accept", "application/json").Post(accessRequestsPath, c.form)
			if answer.Status != http.StatusUnprocessableEntity || !strings.Contains(answer.Body, `"`+c.field+`":[`) {
				t.Fatalf("a script is answered %d: %s", answer.Status, answer.Body)
			}
		})
	}
}

const accessRequestsPath = "/api/site/access-requests"
