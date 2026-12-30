package feature_test

import (
	"fmt"
	"testing"
)

// The alerts of a report's period (spec 046, FR-011): the bell's, of its devices, counted beside
// the period before.

// alerted is an alert of an automation for a device. cleared is null while it lasts.
func (m *metering) alerted(device, name, severity, at string, cleared any, muted bool) string {
	m.t.Helper()

	return value[string](m.t, m.client, `with workflow as (
			insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, created_at, updated_at)
			select gen_random_uuid(), id, ?, '{}', '{}', repeat('a', 64), now(), now() from public.organizations where slug = 'acme-manufacturing' returning id, organization_id),
		deployment as (
			insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, status, definition_hash, definition, created_at)
			select gen_random_uuid(), id, 1, 1, 'active', 'applied', repeat('a', 64), json_build_object('binding', json_build_object('device_uuid', ?::text)), now()
			from workflow returning id, automation_workflow_id)
		insert into public.automation_alerts (uuid, organization_id, automation_workflow_id, automation_deployment_id, severity, episode, activated_at, cleared_at, suppressed_at, created_at, updated_at)
		select gen_random_uuid(), w.organization_id, w.id, d.id, ?, 1, ?::timestamptz, ?::timestamptz, case when ? then now() end, now(), now() from deployment d, workflow w returning uuid::text`,
		name, device, severity, at, cleared, muted)
}

func Test_report_alerts_of_a_period(t *testing.T) {
	m := newMetering(t, nil)
	m.alerted(coldRoomOne, "Too warm", "warning", "2026-11-01T00:00:00Z", "2026-11-01T01:30:00Z", false) // the first moment
	door := m.alerted(coldRoomTwo, "Door open", "critical", "2026-11-20T10:00:00Z", nil, false)
	m.alerted(coldRoomTwo, "Muted", "info", "2026-11-21T10:00:00Z", "2026-11-21T10:05:00Z", true)
	m.alerted(coldRoomOne, "In October", "warning", "2026-10-31T23:59:59Z", "2026-11-02T10:00:00Z", false)
	m.alerted(spareRoom, "Of no device here", "critical", "2026-11-12T10:00:00Z", nil, false)
	m.alerted(coldRoomOne, "Of December", "critical", "2026-12-01T00:00:00Z", nil, false)

	report, draft := m.made(m.asha, nil)
	alerts := contentPage(t, draft, "alerts")["alerts"].(map[string]any)
	if got := fmt.Sprint(alerts["count"], " ", alerts["compared_count"], " ", alerts["muted"], " ", alerts["shown_all"]); got != "2 1 1 true" {
		t.Errorf("the alerts are %s", got)
	}
	listed := alerts["listed"].([]any)
	first := listed[0].(map[string]any)
	if len(listed) != 2 || first["name"] != "Door open, Cold room 2" || first["uuid"] != door || first["severity"] != "critical" || first["active_at_end"] != true || first["lasted_text"] != "10 d 14 h" {
		t.Errorf("listed are %v", listed)
	}
	if message := contentPage(t, draft, "alerts")["message"].(map[string]any)["text"]; message != "2 alerts, 1 more than in October" {
		t.Errorf("the message is %v", message)
	}
	// The author's choice of alerts.
	report, draft = m.saves(m.asha, report, draft, func(body map[string]any) {
		body["texts"] = map[string]any{"alerts": map[string]any{"listed": []any{door}}}
	})
	listed = contentPage(t, draft, "alerts")["alerts"].(map[string]any)["listed"].([]any)
	if len(listed) != 1 || listed[0].(map[string]any)["uuid"] != door {
		t.Errorf("chosen are %v", listed)
	}
	// By group, with those of no group last.
	_, draft = m.saves(m.asha, report, draft, func(body map[string]any) {
		definition := body["definition"].(map[string]any)
		definition["groups"] = []any{map[string]any{"id": "g1", "name": "North", "device_uuids": []any{coldRoomOne}}}
		for _, page := range definition["pages"].([]any) {
			if page := page.(map[string]any); page["id"] == "alerts" {
				page["show"] = "groups"
			}
		}
	})
	groups := contentPage(t, draft, "alerts")["alerts"].(map[string]any)["groups"].([]any)
	got := ""
	for _, one := range groups {
		group := one.(map[string]any)
		got += fmt.Sprint(group["name"], " ", group["count"], " ", group["compared_count"], " ", group["longest"], "; ")
	}
	if got != "North 1 1 Too warm, Cold room 1, 1 November, 1 h 30 min; Other devices 1 0 Door open, Cold room 2, 20 November, 10 d 14 h; " {
		t.Errorf("the groups are %s", got)
	}
}
