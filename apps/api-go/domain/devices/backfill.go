package devices

import (
	"context"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// BackfillNotificationEvents puts every workflow alert's activation and clearing that
// the notification log does not hold yet into it, sending no mail (the PHP
// application's `notifications:backfill`), a hundred alerts at a time.
func BackfillNotificationEvents(ctx context.Context) error {
	type alert struct {
		ID                     int64
		UUID                   string
		OrganizationID         int64
		OrganizationUUID       string
		Episode                int64
		Workflow               string
		ActivatedAt, ClearedAt *time.Time
	}
	after := int64(0)
	for {
		alerts, err := db.Select[alert](ctx, `select alert.id, alert.uuid::text as uuid, alert.organization_id, organization.uuid::text as organization_uuid,
				alert.episode, workflow.name as workflow, alert.activated_at, alert.cleared_at
			from public.automation_alerts alert
			join public.automation_workflows workflow on workflow.id = alert.automation_workflow_id
			join public.organizations organization on organization.id = alert.organization_id
			where alert.kind = 'workflow' and alert.id > ? order by alert.id limit 100`, after)
		if err != nil || len(alerts) == 0 {
			return err
		}
		for _, a := range alerts {
			after = a.ID
			for _, step := range []struct {
				kind string
				at   *time.Time
			}{{"activated", a.ActivatedAt}, {"cleared", a.ClearedAt}} {
				if step.at == nil {
					continue
				}
				known, err := db.Select[bool](ctx, `select exists (select 1 from public.notification_events where event_key = ?)`,
					sha256Hex("workflow:"+a.UUID+":"+step.kind))
				if err != nil {
					return err
				}
				if known[0] {
					continue
				}
				summary, status := "Workflow condition cleared; episode "+strconv.FormatInt(a.Episode, 10)+".", "resolved"
				if step.kind == "activated" {
					summary, status = "Workflow condition activated; episode "+strconv.FormatInt(a.Episode, 10)+".", "firing"
				}
				if err := recordNotification(ctx, notice{source: "workflow", event: a.UUID + ":" + step.kind, incident: a.UUID,
					organization: a.OrganizationID, severity: "warning", status: status, title: a.Workflow, summary: summary,
					link: "/organizations/" + a.OrganizationUUID + "/alerts/" + a.UUID, occurred: step.at.UTC().Format("2006-01-02 15:04:05")},
					date.Now(ctx)); err != nil {
					return err
				}
			}
		}
	}
}
