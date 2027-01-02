package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// Who may acknowledge an alert (spec 053, FR-040): a person with permission to manage
// devices, and a person the alert told while they may view devices. Vik may view the
// devices of Acme Manufacturing and no more; of its recorded alerts, only the first told
// Vik.

const (
	toldVik      = "00000000-0000-4000-8000-0000000a0001"
	notToldVik   = "00000000-0000-4000-8000-0000000a0003"
	harbourAlert = "00000000-0000-4000-8000-0000000a0009"
	vikEmail     = "viewer@example.test"
)

type toldPerson struct {
	t      *testing.T
	client *laraveltest.Client
	path   string
	vik    *tests.Browser
}

func newTold(t *testing.T) *toldPerson {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "alerts.api.setup"))
	vik := tests.NewBrowser(t, client.Client)
	vik.SignIn(vikEmail).AssertOK()
	organization := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)

	return &toldPerson{t, client, "/api/v1/organizations/" + organization, vik}
}

// tell is a notification of an alert to Vik, whatever became of it.
func (w *toldPerson) tell(alert, status string) {
	w.t.Helper()
	exec(w.t, w.client, `insert into public.automation_alert_deliveries (uuid, automation_alert_id, recipient_id, type, channel, status, created_at, updated_at)
		select gen_random_uuid(), a.id, u.id, 'activated', 'email', ?, now(), now() from public.automation_alerts a, public.users u
		where a.uuid = ? and u.email = ?`, status, alert, vikEmail)
}

func (w *toldPerson) send(who *tests.Browser, method, path string, body any, want int) string {
	w.t.Helper()
	res := who.Send(method, w.path+path, body, nil)
	if res.Status != want {
		w.t.Fatalf("%s %s %v answered %d, want %d: %s", method, path, body, res.Status, want, res.Body)
	}

	return res.Body
}

func (w *toldPerson) acknowledgedBy(alert string) string {
	w.t.Helper()

	return value[string](w.t, w.client, `select coalesce((select u.email from public.users u where u.id = a.acknowledged_by), 'nobody') from public.automation_alerts a where a.uuid = ?`, alert)
}

type mayAnswer struct {
	UUID           string  `json:"uuid"`
	AcknowledgedAt *string `json:"acknowledged_at"`
	MayAcknowledge *bool   `json:"may_acknowledge"`
}

// may is what an answer says of each alert, by its UUID.
func (w *toldPerson) may(body string) map[string]bool {
	w.t.Helper()
	var page struct {
		Data []struct {
			mayAnswer
			Latest *mayAnswer `json:"latest"`
		}
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		w.t.Fatal(err)
	}
	found := map[string]bool{}
	for _, row := range page.Data {
		alert := row.mayAnswer
		if row.Latest != nil {
			alert = *row.Latest
		}
		if alert.MayAcknowledge == nil {
			w.t.Fatalf("alert %s does not say who may acknowledge it", alert.UUID)
		}
		found[alert.UUID] = *alert.MayAcknowledge
	}

	return found
}

func Test_v1_alert_acknowledge_by_a_person_the_alert_told(t *testing.T) {
	w := newTold(t)
	var shown struct{ Data mayAnswer }
	if err := json.Unmarshal([]byte(w.send(w.vik, http.MethodGet, "/alerts/"+toldVik, nil, 200)), &shown); err != nil || shown.Data.MayAcknowledge == nil || !*shown.Data.MayAcknowledge {
		t.Errorf("the alert that told Vik says %+v %v", shown.Data, err)
	}
	if err := json.Unmarshal([]byte(w.send(w.vik, http.MethodPost, "/alerts/"+toldVik+"/acknowledge", nil, 200)), &shown); err != nil || shown.Data.AcknowledgedAt == nil {
		t.Errorf("acknowledging answered %+v %v", shown.Data, err)
	}
	if by := w.acknowledgedBy(toldVik); by != vikEmail {
		t.Errorf("acknowledged by %s", by)
	}
	if logged := value[int](t, w.client, `select count(*) from public.activity_log where event = 'alert.acknowledged'
		and causer_id = (select id from public.users where email = ?)`, vikEmail); logged != 1 {
		t.Errorf("the activity log has %d entries", logged)
	}
	// Again changes nothing, as for anyone.
	w.send(w.vik, http.MethodPost, "/alerts/"+toldVik+"/acknowledge", nil, 200)

	// An alert that did not tell Vik, one of another organization, and one that is not there.
	w.send(w.vik, http.MethodPost, "/alerts/"+notToldVik+"/acknowledge", nil, 403)
	w.tell(harbourAlert, "sent")
	w.send(w.vik, http.MethodPost, "/alerts/"+harbourAlert+"/acknowledge", nil, 404)
	w.send(w.vik, http.MethodPost, "/alerts/00000000-0000-4000-8000-0000000a0099/acknowledge", nil, 404)
	if by := w.acknowledgedBy(notToldVik) + " " + w.acknowledgedBy(harbourAlert); by != "nobody nobody" {
		t.Errorf("acknowledged by %s", by)
	}
}

// A message that was not sent still told Vik: the bell has the alert.
func Test_v1_alert_acknowledge_after_a_message_that_failed(t *testing.T) {
	for _, status := range []string{"pending", "failed", "cancelled", "summarised"} {
		t.Run(status, func(t *testing.T) {
			w := newTold(t)
			w.tell(notToldVik, status)
			w.send(w.vik, http.MethodPost, "/alerts/"+notToldVik+"/acknowledge", nil, 200)
		})
	}
}

// Being told gives acknowledging that alert and nothing else.
func Test_v1_alerts_being_told_gives_nothing_else(t *testing.T) {
	w := newTold(t)
	one := "/alerts/" + toldVik
	w.send(w.vik, http.MethodPut, one+"/assignee", map[string]any{"user_id": nil}, 403)
	w.send(w.vik, http.MethodPost, one+"/comments", map[string]any{"uuid": "00000000-0000-4000-8000-0000000a0eff", "body": "On my way."}, 403)
	w.send(w.vik, http.MethodGet, one+"/deliveries", nil, 403)
	w.send(w.vik, http.MethodPost, one+"/deliveries/00000000-0000-4000-8000-0000000a0b03/retry", map[string]any{"retry_generation": 0}, 403)
}

func Test_v1_alert_acknowledge_ends_with_the_access(t *testing.T) {
	t.Run("may no longer view devices", func(t *testing.T) {
		w := newTold(t)
		exec(t, w.client, `delete from public.model_has_roles where model_id = (select id from public.users where email = ?)`, vikEmail)
		exec(t, w.client, `delete from public.model_has_permissions where model_id = (select id from public.users where email = ?)`, vikEmail)
		w.send(w.vik, http.MethodPost, "/alerts/"+toldVik+"/acknowledge", nil, 403)
		w.send(w.vik, http.MethodPost, "/alerts/acknowledge", map[string]any{"alert_uuids": []string{toldVik}}, 403)
	})
	t.Run("no longer a member", func(t *testing.T) {
		w := newTold(t)
		exec(t, w.client, `delete from public.organization_user where user_id = (select id from public.users where email = ?)`, vikEmail)
		if res := w.vik.Send(http.MethodPost, w.path+"/alerts/"+toldVik+"/acknowledge", nil, nil); res.Status != 403 && res.Status != 404 {
			t.Errorf("answered %d", res.Status)
		}
		if by := w.acknowledgedBy(toldVik); by != "nobody" {
			t.Errorf("acknowledged by %s", by)
		}
	})
}

func Test_v1_alerts_acknowledge_several_that_told_a_person(t *testing.T) {
	w := newTold(t)
	listed := func(alerts ...string) map[string]any { return map[string]any{"alert_uuids": alerts} }

	// One that did not tell Vik refuses them all.
	w.send(w.vik, http.MethodPost, "/alerts/acknowledge", listed(toldVik, notToldVik), 403)
	if by := w.acknowledgedBy(toldVik); by != "nobody" {
		t.Errorf("a refused list was acknowledged by %s", by)
	}
	w.send(w.vik, http.MethodPost, "/alerts/acknowledge", listed(toldVik, harbourAlert), 404)
	w.send(w.vik, http.MethodPost, "/alerts/acknowledge", listed(), 422)

	// By automation and device takes alerts Vik was not told about, so it needs permission.
	w.send(w.vik, http.MethodPost, "/alerts/acknowledge", map[string]any{"workflow_uuid": "00000000-0000-4000-8000-0000000a0f01",
		"device_uuid": value[string](t, w.client, `select uuid::text from public.devices where name = 'Pump 01'`)}, 403)
	w.send(w.vik, http.MethodPost, "/alerts/acknowledge", map[string]any{}, 403)

	w.tell(notToldVik, "sent")
	if body := w.send(w.vik, http.MethodPost, "/alerts/acknowledge", listed(toldVik, notToldVik), 200); body != `{"data":{"acknowledged":2}}` {
		t.Errorf("acknowledging both answered %s", body)
	}
	if by := w.acknowledgedBy(toldVik) + " " + w.acknowledgedBy(notToldVik); by != vikEmail+" "+vikEmail {
		t.Errorf("acknowledged by %s", by)
	}
}

// Every answer that shows an alert says whether the person asking may acknowledge it.
func Test_v1_alerts_say_who_may_acknowledge(t *testing.T) {
	w := newTold(t)
	asha := tests.NewBrowser(t, w.client.Client)
	asha.SignIn("admin@example.test").AssertOK()

	for _, query := range []string{"?per_page=100", "?per_page=100&group=source"} {
		seen := false
		for uuid, may := range w.may(w.send(w.vik, http.MethodGet, "/alerts"+query, nil, 200)) {
			if may != (uuid == toldVik) {
				t.Errorf("%s says %v of %s to Vik", query, may, uuid)
			}
			seen = seen || may
		}
		if !seen && query == "?per_page=100" {
			t.Error("the list does not have the alert that told Vik")
		}
		for uuid, may := range w.may(w.send(asha, http.MethodGet, "/alerts"+query, nil, 200)) {
			if !may {
				t.Errorf("%s says Asha may not acknowledge %s", query, uuid)
			}
		}
	}
}

// The bell says it too, with when the alert was acknowledged.
func Test_v1_alert_notifications_say_who_may_acknowledge(t *testing.T) {
	w := newTold(t)
	for i, alert := range []string{toldVik, notToldVik, "00000000-0000-4000-8000-0000000a0099"} {
		exec(t, w.client, `insert into public.notifications (id, type, notifiable_type, notifiable_id, data, created_at, updated_at)
			select gen_random_uuid(), 'alert', 'App\Domain\Shared\Models\User', u.id, jsonb_build_object('v', 1, 'organization_uuid', o.uuid, 'alert_uuid', ?::text,
				'episode', ?::int, 'transition', 'activated', 'occurred_at', '2026-01-10T08:00:00Z'), now(), now()
			from public.users u, public.organizations o where u.email = ? and o.slug = 'acme-manufacturing'`, alert, i, vikEmail)
	}
	bell := func() map[string]mayAnswer {
		t.Helper()
		var page struct{ Data []struct{ Alert mayAnswer } }
		if err := json.Unmarshal([]byte(w.send(w.vik, http.MethodGet, "/alert-notifications", nil, 200)), &page); err != nil {
			t.Fatal(err)
		}
		found := map[string]mayAnswer{}
		for _, item := range page.Data {
			found[item.Alert.UUID] = item.Alert
		}

		return found
	}
	before := bell()
	if len(before) != 3 {
		t.Fatalf("the bell lists %d alerts", len(before))
	}
	for uuid, alert := range before {
		if alert.MayAcknowledge == nil || *alert.MayAcknowledge != (uuid == toldVik) || alert.AcknowledgedAt != nil {
			t.Errorf("the bell says %+v of %s", alert, uuid)
		}
	}
	w.send(w.vik, http.MethodPost, "/alerts/"+toldVik+"/acknowledge", nil, 200)
	if after := bell()[toldVik]; after.AcknowledgedAt == nil {
		t.Error("the bell does not say the alert was acknowledged")
	}
}
