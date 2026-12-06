package mailmessage

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// phpRendering is what tooling/api-go/render-mail.php writes for each message.
type phpRendering struct{ HTML, Text string }

// renderInPHP renders messages with the PHP application's Laravel. The test runs from
// this package's folder.
func renderInPHP(t *testing.T, app App, messages []Message) []phpRendering {
	t.Helper()
	type action struct {
		Text string `json:"text"`
		URL  string `json:"url"`
	}
	type spec struct {
		Subject    string   `json:"subject,omitempty"`
		Greeting   string   `json:"greeting,omitempty"`
		Intro      []string `json:"intro"`
		Action     *action  `json:"action,omitempty"`
		Outro      []string `json:"outro"`
		Salutation string   `json:"salutation,omitempty"`
	}
	specs := make([]spec, len(messages))
	for i, m := range messages {
		specs[i] = spec{Subject: m.Subject, Greeting: m.Greeting, Intro: append([]string{}, m.Intro...), Outro: append([]string{}, m.Outro...), Salutation: m.Salutation}
		if m.ActionText != "" {
			specs[i].Action = &action{m.ActionText, m.ActionURL}
		}
	}
	input, err := json.Marshal(map[string]any{"app": map[string]string{"name": app.Name, "url": app.URL}, "messages": specs})
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("php", "../../../../tooling/api-go/render-mail.php")
	command.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		t.Fatalf("PHP failed: %v\n%s%s", err, out, stderr.String())
	}
	var rendered []phpRendering
	if err := json.Unmarshal(out, &rendered); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	return rendered
}

func TestNotificationMailsRenderAsInPHP(t *testing.T) {
	messages := []Message{
		{Greeting: "Hello Asha Admin,", Intro: []string{"A recovery code was used to sign in to your account.", "You have 1 recovery code left."},
			ActionText: "Review your security settings", ActionURL: "http://localhost:5173/account/security",
			Outro: []string{"If you did not make this change, reset your password now and contact your administrator."}},
		{Intro: []string{"Only a line."}, Salutation: "Bye"},
		{Greeting: `Hello Ana & "Bo" <b>O'Neil</b>,`, Intro: []string{`Tom & Jerry's <tag> "quoted"`},
			// Laravel puts the button's text in the subcopy unescaped, so a `<` in it makes a
			// tag there; this renderer escapes it. Every button this build sends is a
			// constant without one.
			ActionText: `Open "it" & go`, ActionURL: `http://portal.example.test/a?b=1&c="2"`},
		{Greeting: "Héllo ©,", ActionText: "Go", ActionURL: "http://portal.example.test/", Outro: []string{"one", "two"}},
		{ActionText: "Open", ActionURL: "http://portal.example.test/é/path?q=%2F&r=1|2"},
	}
	year := time.Now().Year()
	for _, app := range []App{{Name: "Laravel", URL: "http://localhost", Year: year}, {Name: "IoT OS", URL: "http://api.example.test", Year: year}} {
		php := renderInPHP(t, app, messages)
		for i, m := range messages {
			html, text, err := m.Render(app)
			if err != nil {
				t.Fatal(err)
			}
			if html != php[i].HTML {
				t.Errorf("%s, message %d: the HTML differs from PHP's\n%s", app.Name, i, firstDifference(html, php[i].HTML))
			}
			if text != php[i].Text {
				t.Errorf("%s, message %d: the text differs from PHP's\n%s", app.Name, i, firstDifference(text, php[i].Text))
			}
		}
	}
}

// firstDifference shows where two renderings part.
func firstDifference(got, want string) string {
	at := 0
	for at < len(got) && at < len(want) && got[at] == want[at] {
		at++
	}
	from := max(0, at-120)
	excerpt := func(s string) string { return strings.ReplaceAll(s[from:min(len(s), at+120)], "\n", "⏎") }

	return "here:  " + excerpt(got) + "\nphp:   " + excerpt(want)
}
