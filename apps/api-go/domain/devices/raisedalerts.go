package devices

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
)

// RaisedAlert is an alert raised in a period.
type RaisedAlert struct {
	UUID      string
	Severity  string
	StartedAt time.Time
	// ClearedAt is null while it is active.
	ClearedAt *time.Time
	Muted     bool
	// Devices are those of the asked ones that it is about.
	Devices []string
}

// AlertsRaised are the alerts of some devices raised in [from, to), muted ones too, the first one
// first (spec 046, research R9).
func AlertsRaised(ctx context.Context, organization int64, devices []string, from, to time.Time) ([]RaisedAlert, error) {
	return alertsOf(ctx, organization, alertFilter{devices: devices, from: from, to: to})
}

// alertsOf are the alerts of the devices that a filter names.
func alertsOf(ctx context.Context, organization int64, filter alertFilter) ([]RaisedAlert, error) {
	if len(filter.devices) == 0 {
		return nil, nil
	}
	where, args, err := alertConditions(ctx, organization, filter)
	if err != nil {
		return nil, err
	}
	found, err := db.Select[struct {
		UUID        string
		Severity    *string
		ActivatedAt time.Time
		ClearedAt   *time.Time
		Muted       bool
		Devices     *string
	}](ctx, `select a.uuid::text as uuid, a.severity, a.activated_at, a.cleared_at, a.suppressed_at is not null as muted,
			(select string_agg(d.uuid::text, ',' order by d.id) from public.devices d where d.organization_id = a.organization_id and d.uuid = any(?::uuid[])
				and (d.id = a.subject_device_id
					or exists (select 1 from public.automation_alert_devices l where l.automation_alert_id = a.id and l.device_id = d.id)
					or `+listsNone+` and exists (select 1 from public.automation_deployments dep
						where dep.id = a.automation_deployment_id and `+alertBoundDevice+` = d.uuid::text))) as devices
		from public.automation_alerts a where `+where+` order by a.id`, append([]any{filter.devices}, args...)...)
	if err != nil {
		return nil, err
	}
	raised := make([]RaisedAlert, len(found))
	for i, one := range found {
		raised[i] = RaisedAlert{UUID: one.UUID, Severity: "warning", StartedAt: one.ActivatedAt.UTC(), ClearedAt: one.ClearedAt, Muted: one.Muted}
		if one.Severity != nil {
			raised[i].Severity = *one.Severity
		}
		if one.Devices != nil {
			raised[i].Devices = strings.Split(*one.Devices, ",")
		}
	}

	return raised, nil
}

// AlertNames are what some alerts are called, by their UUID: the automation, with the device where
// its name does not say it, or what went offline.
func AlertNames(ctx context.Context, organization int64, alerts []string) (map[string]string, error) {
	names := map[string]string{}
	if len(alerts) == 0 {
		return names, nil
	}
	ids, err := db.Select[int64](ctx, `select id from public.automation_alerts where organization_id = ? and uuid = any(?::uuid[])`, organization, alerts)
	if err != nil {
		return nil, err
	}
	records, err := loadAlerts(ctx, ids)
	if err != nil {
		return nil, err
	}
	views, err := alertViews(ctx, organization, records)
	if err != nil {
		return nil, err
	}
	for _, view := range views {
		names[view.UUID] = nameOf(view)
	}

	return names, nil
}

func nameOf(view alertView) string {
	about := derefText(view.DeviceName)
	if about == "" && view.Subject != nil {
		about = view.Subject.Name
	}
	if about == "" && len(view.Devices) > 0 {
		about = view.Devices[0].Name
	}
	switch view.Kind {
	case "workflow":
	case "device_offline", "gateway_offline":
		return strings.TrimSpace(about + " offline")
	default:
		return strings.TrimPrefix(about+": "+alertKindWords[slices.Index(alertKinds, view.Kind)], ": ")
	}
	said := derefText(view.WorkflowName)
	if said == "" {
		said = "Alert"
	}
	if about != "" && !strings.Contains(strings.ToLower(said), strings.ToLower(about)) {
		said += ", " + about
	}

	return said
}
