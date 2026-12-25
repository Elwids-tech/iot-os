package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"app/tests"
)

// Muting an automation's alert (spec 047): "Cold room" of Acme Manufacturing, which
// tells Asha (admin@example.test) by email, push and the bell.

func (a *alerting) scalar(query string) string {
	a.t.Helper()

	return value[string](a.t, a.client, query)
}

const (
	coldRoomTold = `select (select count(*) from public.automation_alert_deliveries d join public.automation_alerts a on a.id = d.automation_alert_id
			join public.automation_workflows w on w.id = a.automation_workflow_id where w.uuid = '` + coldRoom + `' and a.episode >= 11)::text
		|| ' deliveries, ' || (select count(*) from public.notifications where data::jsonb ->> 'workflow_uuid' = '` + coldRoom + `' and (data::jsonb ->> 'episode')::int >= 11) || ' in the bell'`
	muteColdRoom   = `update public.automation_workflows set alerts_muted_at = now() where uuid = '` + coldRoom + `'`
	unmuteColdRoom = `update public.automation_workflows set alerts_muted_at = null, alerts_muted_until = null, alerts_muted_by = null where uuid = '` + coldRoom + `'`
)

func Test_a_muted_alert_is_recorded_and_tells_nobody(t *testing.T) {
	a := newAlerting(t, 201)
	exec(t, a.client, `update public.automation_workflows set notification_settings = jsonb_set(notification_settings::jsonb, '{notify_on_clear}', 'true')`)
	exec(t, a.client, muteColdRoom)
	a.transition(coldRoomRuns, "activated", 11)
	if told := a.scalar(coldRoomTold); told != "0 deliveries, 0 in the bell" {
		t.Errorf("a muted alert told %s", told)
	}
	recorded := a.scalar(`select a.muted || ' ' || (a.activated_at is not null) || ' ' ||
		(select count(*) from public.integration_events e where e.resource_uuid = a.uuid) from public.automation_alerts a
		join public.automation_workflows w on w.id = a.automation_workflow_id where w.uuid = '` + coldRoom + `' and a.episode = 11`)
	if recorded != "true true 1" {
		t.Errorf("the muted alert is %s", recorded)
	}

	// Unmuted while it is active: nobody heard of it, so nobody hears that it cleared.
	exec(t, a.client, unmuteColdRoom)
	a.transition(coldRoomRuns, "cleared", 11)
	if told := a.scalar(coldRoomTold); told != "0 deliveries, 0 in the bell" {
		t.Errorf("the recovery of an alert raised muted told %s", told)
	}

	// The next one is heard of, and its recovery is not when muted by then.
	a.transition(coldRoomRuns, "activated", 12)
	told := a.scalar(coldRoomTold)
	if told == "0 deliveries, 0 in the bell" {
		t.Error("nobody is told after unmuting")
	}
	exec(t, a.client, muteColdRoom)
	a.transition(coldRoomRuns, "cleared", 12)
	if after := a.scalar(coldRoomTold); after != told {
		t.Errorf("a recovery while muted: %s, was %s", after, told)
	}
}

func Test_a_mute_ends_by_itself(t *testing.T) {
	a := newAlerting(t, 201)
	exec(t, a.client, `update public.automation_workflows set alerts_muted_at = ?, alerts_muted_until = ? where uuid = '`+coldRoom+`'`, a.client.Now(), a.client.Now().Add(time.Hour))
	a.client.Travel(59 * time.Minute)
	a.transition(coldRoomRuns, "activated", 11)
	if told := a.scalar(coldRoomTold); told != "0 deliveries, 0 in the bell" {
		t.Errorf("before it ended: %s", told)
	}
	a.client.Travel(2 * time.Minute)
	a.transition(coldRoomRuns, "activated", 12)
	if told := a.scalar(coldRoomTold); told == "0 deliveries, 0 in the bell" {
		t.Error("nobody is told after it ended")
	}
}

func Test_a_burst_summary_leaves_out_muted_alerts(t *testing.T) {
	a := newAlerting(t, 201)
	a.burst(coldRoomRuns, 11, 12, 13, 14)
	exec(t, a.client, muteColdRoom)
	a.client.Travel(61 * time.Second)
	if left := a.summary("acme-manufacturing"); left != "cancelled 1: Every alert in the summary has cleared or is muted." || len(a.services.Sent()) != 3 {
		t.Errorf("the summary is %s, %d sent", left, len(a.services.Sent()))
	}
}

func Test_workflow_muteAlert(t *testing.T) {
	a := newAlerting(t, 201)
	organization := a.scalar(`select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	path := "/api/v1/organizations/" + organization + "/workflows/" + coldRoom
	guest, admin, viewer := tests.NewBrowser(t, a.client.Client), tests.NewBrowser(t, a.client.Client), tests.NewBrowser(t, a.client.Client)
	admin.SignIn("admin@example.test")
	viewer.SignIn("viewer@example.test")
	put := func(who *tests.Browser, body map[string]any, want int) any {
		t.Helper()
		res := who.Send(http.MethodPut, path+"/alert-mute", body, nil)
		if res.Status != want {
			t.Fatalf("%v answered %d, want %d: %s", body, res.Status, want, res.Body)
		}
		var answer struct{ Data any }
		_ = json.Unmarshal([]byte(res.Body), &answer)

		return answer.Data
	}
	put(guest, map[string]any{"muted": true}, 419)
	guest.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	put(guest, map[string]any{"muted": true}, 401)
	put(viewer, map[string]any{"muted": true}, 403)
	for _, body := range []map[string]any{{}, {"muted": "later"}, {"muted": true, "minutes": 0}, {"muted": true, "minutes": 43201}, {"muted": false, "minutes": 5}} {
		put(admin, body, 422)
	}

	before := a.scalar(`select concat_ws(' ', draft_revision, deployment_generation, deployment_status, notification_revision, updated_at) from public.automation_workflows where uuid = '` + coldRoom + `'`)
	hour, _ := put(admin, map[string]any{"muted": true, "minutes": 60}, 200).(map[string]any)
	from, _ := time.Parse(time.RFC3339, hour["muted_at"].(string))
	until, _ := time.Parse(time.RFC3339, hour["muted_until"].(string))
	if until.Sub(from) != time.Hour || hour["muted_by"].(map[string]any)["user_id"] == nil {
		t.Errorf("muted for an hour: %v", hour)
	}
	shown := func(who *tests.Browser) any {
		t.Helper()
		res := who.Send(http.MethodGet, path, nil, nil)
		var answer struct{ Data map[string]any }
		if err := json.Unmarshal([]byte(res.Body), &answer); err != nil || res.Status != 200 {
			t.Fatalf("the automation answered %d %s", res.Status, res.Body)
		}
		if _, says := answer.Data["alert_mute"]; !says {
			t.Error("the automation does not say whether its alert is muted")
		}

		return answer.Data["alert_mute"]
	}
	if mute, _ := shown(admin).(map[string]any); mute["muted_until"] != hour["muted_until"] {
		t.Errorf("the automation shows %v", mute)
	}
	// Muting again replaces the time; doing it twice, or unmuting twice, changes nothing.
	for range 2 {
		if mute, _ := put(admin, map[string]any{"muted": true}, 200).(map[string]any); mute["muted_until"] != nil || mute["muted_at"] == nil {
			t.Errorf("muted until unmuted: %v", mute)
		}
	}
	for range 2 {
		if mute := put(admin, map[string]any{"muted": false}, 200); mute != nil {
			t.Errorf("unmuted: %v", mute)
		}
	}
	if mute := shown(admin); mute != nil {
		t.Errorf("the automation still shows %v", mute)
	}
	if after := a.scalar(`select concat_ws(' ', draft_revision, deployment_generation, deployment_status, notification_revision, updated_at) from public.automation_workflows where uuid = '` + coldRoom + `'`); after != before {
		t.Errorf("muting changed the automation: %s, was %s", after, before)
	}
	if logged := a.scalar(`select string_agg(event, ' ' order by id) from public.activity_log where event like 'workflow.alerts_%'`); logged != "workflow.alerts_muted workflow.alerts_muted workflow.alerts_unmuted" {
		t.Errorf("the activity log has %s", logged)
	}

	exec(t, a.client, `update public.automation_workflows set archived_at = now() where uuid = '`+coldRoom+`'`)
	put(admin, map[string]any{"muted": true}, 409)
	exec(t, a.client, `update public.automation_workflows set archived_at = null, workflow = jsonb_set(workflow::jsonb, '{schema_version}', '"automation-workflow.v1"') where uuid = '`+coldRoom+`'`)
	put(admin, map[string]any{"muted": true}, 422)
	path = "/api/v1/organizations/" + organization + "/workflows/00000000-0000-4000-8000-00000000dead"
	put(admin, map[string]any{"muted": true}, 404)
}
