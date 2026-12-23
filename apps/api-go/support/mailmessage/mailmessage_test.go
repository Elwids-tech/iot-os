package mailmessage

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// phpRendering is what tooling/api-go/render-mail.php writes for each message, and
// the sender a brand gives it ([address, name]).
type phpRendering struct {
	HTML, Text string
	From       []string
}

// renderInPHP is what the PHP application's Laravel rendered for these messages, kept
// in testdata/php by what it was asked. API_GO_RECORD_PHP=1 asks it again.
func renderInPHP(t *testing.T, app App, messages []Message) []phpRendering {
	t.Helper()
	type action struct {
		Text string `json:"text"`
		URL  string `json:"url"`
	}
	type brand struct {
		Name       string `json:"name"`
		Home       string `json:"home_url"`
		Logo       string `json:"logo_url,omitempty"`
		SupportURL string `json:"support_url,omitempty"`
	}
	type spec struct {
		Brand      *brand   `json:"brand,omitempty"`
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
		if app.Brand != nil {
			specs[i].Brand = &brand{app.Brand.Name, app.Brand.Home, app.Brand.Logo, app.Brand.SupportURL}
		}
	}
	input, err := json.Marshal(map[string]any{"app": map[string]string{"name": app.Name, "url": app.URL}, "messages": specs})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "php", fmt.Sprintf("%x", sha256.Sum256(input))[:16]+".json")
	if os.Getenv("API_GO_RECORD_PHP") != "" {
		command := exec.Command("php", "../../../../tooling/api-go/render-mail.php")
		command.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		command.Stderr = &stderr
		out, err := command.Output()
		if err != nil {
			t.Fatalf("PHP failed: %v\n%s%s", err, out, stderr.String())
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, out, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no answer from PHP is kept for these mails: record it with API_GO_RECORD_PHP=1: %v", err)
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
	const year = 2026 // when PHP rendered them: its footer has the year
	for _, app := range []App{
		{Name: "Laravel", URL: "http://localhost", Year: year},
		{Name: "IoT OS", URL: "http://api.example.test", Year: year},
		// A brand with a logo and a support link (an https:// address or a mailto: link,
		// UpdateBrandRequest's supportLink), ones with their name only, and one whose name
		// is the framework's (whose header Laravel shows its own logo for).
		{Name: "IoT OS", URL: "http://api.example.test", Year: year, Brand: &Brand{Name: `Acme & "O'Neil" <M>`, Home: "http://monitor.example.test",
			Logo: "http://api.example.test/api/v1/brand-assets/0b0e/logo?v=1&w=2 x", SupportURL: "https://help.example.test/s?a=1&b=(2)~x%2F"}},
		{Name: "IoT OS", URL: "http://api.example.test", Year: year, Brand: &Brand{Name: "Acme Monitor", Home: "http://localhost:5173", SupportURL: "mailto:help+mail@example.test"}},
		{Name: "IoT OS", URL: "http://api.example.test", Year: year, Brand: &Brand{Name: "Acme Monitor", Home: "http://localhost:5173"}},
		{Name: "IoT OS", URL: "http://api.example.test", Year: year, Brand: &Brand{Name: "Laravel", Home: "http://localhost:5173", SupportURL: "https://help.example.test"}},
	} {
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
