package feature_test

import (
	"bytes"
	"encoding/json"
	osexec "os/exec"
	"path/filepath"
	"testing"
	"time"

	"go.laravel.com/mail"
	"go.laravel.com/mailtest"

	"app/domain/authentication"
	"app/support/mailmessage"
	"app/tests"
)

// The SecurityChanged mail (spec 041, T047): for each change the PHP application mails
// about, the Go build's subject, HTML and text are the PHP notification's, rendered by
// tooling/api-go/render-mail.php.
func TestTheSecurityChangedMailIsThePHPApplications(t *testing.T) {
	type phpDetails map[string]any
	zero, one, three := 0, 1, 3
	cases := []struct {
		event   string
		details authentication.SecurityDetails
		php     phpDetails
	}{
		{authentication.TwoStepEnabled, authentication.SecurityDetails{}, phpDetails{}},
		{authentication.TwoStepDisabled, authentication.SecurityDetails{}, phpDetails{}},
		{authentication.RecoveryCodesRegenerated, authentication.SecurityDetails{}, phpDetails{}},
		{authentication.RecoveryCodeUsed, authentication.SecurityDetails{Remaining: &three}, phpDetails{"remaining": 3}},
		{authentication.RecoveryCodeUsed, authentication.SecurityDetails{Remaining: &one}, phpDetails{"remaining": 1}},
		{authentication.RecoveryCodeUsed, authentication.SecurityDetails{Remaining: &zero}, phpDetails{"remaining": 0}},
		{authentication.PasskeyAdded, authentication.SecurityDetails{Name: "Work laptop"}, phpDetails{"name": "Work laptop"}},
		{authentication.PasskeyRemoved, authentication.SecurityDetails{}, phpDetails{}},
		{authentication.TwoStepReset, authentication.SecurityDetails{Source: "console"}, phpDetails{"source": "console"}},
		{authentication.TwoStepReset, authentication.SecurityDetails{}, phpDetails{}},
		{"person.something_else", authentication.SecurityDetails{}, phpDetails{}},
	}
	person := &authentication.User{Name: `Ana & "O'Neil" <A>`, Email: "ana@example.test"}
	app := mailmessage.App{Name: "IoT OS", URL: "http://api.example.test", Year: time.Now().Year()}
	portal := "http://portal.example.test"

	messages := make([]map[string]any, len(cases))
	for i, c := range cases {
		messages[i] = map[string]any{
			"security_changed": map[string]any{"event": c.event, "details": c.php},
			"person":           map[string]string{"name": person.Name, "email": person.Email},
		}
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
	var php []struct{ Subject, HTML, Text string }
	if err := json.Unmarshal(out, &php); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	for i, c := range cases {
		messages, err := authentication.SecurityChanged{Event: c.event, Details: c.details, App: app, Portal: portal}.Messages(person)
		if err != nil {
			t.Fatal(err)
		}
		got := messages.Mail.(mail.Message)
		if got.Subject != php[i].Subject {
			t.Errorf("%s: subject %q, PHP %q", c.event, got.Subject, php[i].Subject)
		}
		if got.HTML != php[i].HTML {
			t.Errorf("%s %+v: the HTML differs from PHP's", c.event, c.php)
		}
		if got.Text != php[i].Text {
			t.Errorf("%s %+v: the text differs from PHP's:\n%s\n--- PHP:\n%s", c.event, c.php, got.Text, php[i].Text)
		}
	}
}

// A recorded change leaves its activity entry and one mail on the `alerts` queue.
func TestASecurityChangeIsRecordedAndMailedOnTheAlertsQueue(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	ctx := client.Context()
	person := &authentication.User{ID: 1, Name: "Asha Admin", Email: "asha@example.test"}
	two := 2
	if err := authentication.RecordSecurityChange(ctx, person, authentication.RecoveryCodeUsed, &person.ID, authentication.SecurityDetails{Remaining: &two}); err != nil {
		t.Fatal(err)
	}
	queued := mails.QueuedEmails()
	if len(queued) != 1 || queued[0].Queue != "alerts" || queued[0].Email.Subject != "A recovery code was used" ||
		len(queued[0].Email.To) != 1 || queued[0].Email.To[0] != (mail.Address{Email: "asha@example.test"}) {
		t.Errorf("queued: %+v", queued)
	}
	recorded := value[bool](t, client, `select exists (select 1 from public.activity_log where event = 'person.recovery_code_used'
		and causer_id = 1 and subject_id = 1 and subject_name = 'Asha Admin' and organization_id is null
		and properties = '{"remaining": 2}'::jsonb)`)
	if !recorded {
		t.Error("the change was not recorded as the PHP application records it")
	}
}
