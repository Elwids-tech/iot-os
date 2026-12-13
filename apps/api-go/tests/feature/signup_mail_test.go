package feature_test

import (
	"bytes"
	"encoding/json"
	osexec "os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/domain/signup"
	"app/support/mailmessage"
	"app/tests"
)

// The sign-up mails (spec 035) are the PHP application's, rendered by it from the same
// values: the link that confirms an address, the note to an address that has an account,
// and the welcome, during a free beta and after.
func TestTheSignUpMailsAreThePHPApplications(t *testing.T) {
	app := mailmessage.App{Name: "IoT OS", URL: "http://api.example.test", Year: time.Now().Year()}
	portal := "http://portal.example.test"
	person := map[string]string{"name": "Quinn & Quay", "email": "quinn+q@example.test"}
	uuid := "00000000-0000-4000-8000-00000000c0de"
	token := "a token/with+odd=characters"

	cases := []struct {
		name string
		spec map[string]any
		mail notification.Notification[notification.Routes]
	}{
		{"confirmation", map[string]any{"sign_up_confirmation": map[string]string{"name": person["name"], "token": token}},
			signup.ConfirmationMail(portal, app, person["name"], token)},
		{"account exists", map[string]any{"sign_up_account_exists": map[string]any{}, "person": person},
			signup.AccountExistsMail(portal, app)},
		{"welcome", map[string]any{"sign_up_welcome": map[string]any{"organization": "Quay & Labs", "uuid": uuid, "free_beta": true}, "person": person},
			signup.WelcomeMail(portal, app, person["name"], "Quay & Labs", uuid, true)},
		{"welcome after the beta", map[string]any{"sign_up_welcome": map[string]any{"organization": "Quay Labs", "uuid": uuid, "free_beta": false}, "person": person},
			signup.WelcomeMail(portal, app, person["name"], "Quay Labs", uuid, false)},
		// The site's access request (Part 13g-4): a message of several lines is one.
		{"access request", map[string]any{"access_requested": map[string]any{"name": person["name"], "email": person["email"],
			"company": "Quay <Labs>", "phone": "+1 555 0100", "message": "Line one\n  line two  \r\nthree"}},
			signup.AccessRequestedMail(app, person["name"], person["email"], "Quay <Labs>", "+1 555 0100", "Line one\n  line two  \r\nthree")},
		{"access request with nothing but a name", map[string]any{"access_requested": map[string]any{"name": "Q", "email": "q@example.test",
			"company": nil, "phone": nil, "message": nil}},
			signup.AccessRequestedMail(app, "Q", "q@example.test", "", "", "")},
	}
	messages := make([]map[string]any, len(cases))
	for i, c := range cases {
		messages[i] = c.spec
	}
	input, err := json.Marshal(map[string]any{"app": map[string]string{"name": app.Name, "url": app.URL, "portal": portal}, "messages": messages})
	if err != nil {
		t.Fatal(err)
	}
	command := osexec.Command("php", filepath.Join(tests.Root(), "tooling", "api-go", "render-mail.php"))
	command.Stdin = bytes.NewReader(input)
	out, err := command.Output()
	if err != nil {
		t.Fatalf("PHP failed: %v\n%s", err, out)
	}
	var php []struct {
		Subject, HTML, Text string
		ReplyTo             [][2]string `json:"reply_to"`
	}
	if err := json.Unmarshal(out, &php); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rendered, err := c.mail.Messages(notification.Routes{})
			if err != nil {
				t.Fatal(err)
			}
			got := rendered.Mail.(mail.Message)
			var replyTo [][2]string
			for _, address := range got.ReplyTo {
				replyTo = append(replyTo, [2]string{address.Email, address.Name})
			}
			if !reflect.DeepEqual(replyTo, php[i].ReplyTo) {
				t.Errorf("reply to %v, PHP %v", replyTo, php[i].ReplyTo)
			}
			if got.Subject != php[i].Subject {
				t.Errorf("subject %q, PHP %q", got.Subject, php[i].Subject)
			}
			if line, mine, theirs := firstDifference(got.HTML, php[i].HTML); line > 0 {
				t.Errorf("the HTML differs from PHP's at line %d:\n%s\n--- PHP:\n%s", line, mine, theirs)
			}
			if line, mine, theirs := firstDifference(got.Text, php[i].Text); line > 0 {
				t.Errorf("the text differs from PHP's at line %d:\n%s\n--- PHP:\n%s", line, mine, theirs)
			}
		})
	}
}

// firstDifference is the first line, counted from 1, where two texts differ, and that
// line of each; 0 when they are the same.
func firstDifference(mine, theirs string) (int, string, string) {
	if mine == theirs {
		return 0, "", ""
	}
	a, b := strings.Split(mine, "\n"), strings.Split(theirs, "\n")
	for i := 0; ; i++ {
		var x, y string
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y || i >= len(a) || i >= len(b) {
			return i + 1, x, y
		}
	}
}
