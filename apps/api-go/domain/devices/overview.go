package devices

import (
	"context"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/runtime"
)

// Overview answers GET /v1/organizations/{organization}/overview: what needs attention
// across the fleet (the PHP application's OverviewController). Counts use the presence
// rule of the device list, so the home page and the list never disagree.
func Overview(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	summary, err := OverviewSummary(r.Context(), in.OrganizationID)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return runtime.JSON(pairs("data", summary))
}

// overviewDeviceStates are the device counts in the order the overview lists them.
var overviewDeviceStates = []string{"active", "online", "offline", "unknown", "registered", "deactivated", "silent"}

// OverviewSummary is OverviewQuery::summary, shared by the overview and the agent tool
// get_overview. Callers check Device.view first.
func OverviewSummary(ctx context.Context, organization int64) (*php.Object, error) {
	now := date.Now(ctx)
	fresh := now.Add(-20 * time.Second)

	counts, err := db.Select[struct {
		Active, Online, Offline, Unknown, Registered, Deactivated, Silent int64
	}](ctx, `select
		count(*) filter (where lifecycle = 'active') as active,
		count(*) filter (where lifecycle = 'active' and presence = 'online' and runtime_seen_at >= ?) as online,
		count(*) filter (where lifecycle = 'active' and presence = 'offline') as offline,
		count(*) filter (where lifecycle = 'active' and (presence = 'unknown' or (presence = 'online' and (runtime_seen_at is null or runtime_seen_at < ?)))) as unknown,
		count(*) filter (where lifecycle = 'registered') as registered,
		count(*) filter (where lifecycle = 'deactivated') as deactivated,
		count(*) filter (where lifecycle = 'active' and (last_seen_at is null or last_seen_at < ?)) as silent
		from public.devices where organization_id = ? and lifecycle not in ('archived')`,
		fresh, fresh, now.Add(-24*time.Hour), organization)
	if err != nil {
		return nil, err
	}
	c := counts[0]
	devices := pairs("active", php.Int(c.Active), "online", php.Int(c.Online), "offline", php.Int(c.Offline), "unknown", php.Int(c.Unknown),
		"registered", php.Int(c.Registered), "deactivated", php.Int(c.Deactivated), "silent", php.Int(c.Silent))

	alerts, err := overviewAlerts(ctx, organization, now)
	if err != nil {
		return nil, err
	}

	states, err := db.Select[struct {
		DeploymentStatus string
		Count            int64
	}](ctx, `select coalesce(deployment_status, '') as deployment_status, count(*) as count from public.automation_workflows
		where organization_id = ? and (workflow->>'schema_version') = 'automation-workflow.v2' and archived_at is null
		group by deployment_status order by deployment_status`, organization)
	if err != nil {
		return nil, err
	}
	var automations php.Value = php.List{}
	if len(states) > 0 {
		byState := php.NewObject()
		for _, state := range states {
			byState.Set(state.DeploymentStatus, php.Int(state.Count))
		}
		automations = byState
	}

	pending, err := db.Select[int64](ctx, `select count(*) from public.device_discovery_candidates c
		where c.organization_id = ? and c.status = 'pending'
		  and not exists (select 1 from public.devices d where d.reserved_source_uuid = c.uuid)
		  and not exists (select 1 from public.device_onboardings o join public.devices d on d.id = o.device_id
			where d.lifecycle != 'archived' and o.sparkplug_gateway_id = c.sparkplug_gateway_id and o.source_device_id = c.source_device_id)`, organization)
	if err != nil {
		return nil, err
	}

	commands, err := overviewCommands(ctx, organization)
	if err != nil {
		return nil, err
	}

	return pairs("devices", devices, "alerts", alerts, "automations", automations,
		"discovery", pairs("pending", php.Int(pending[0])), "commands", commands), nil
}

// overviewAlerts are the alert counts and the five latest active alerts, without the
// offline alerts a mute holds back, as the inbox leaves them out. Alerts
// activated in the same instant come newest first.
func overviewAlerts(ctx context.Context, organization int64, now time.Time) (*php.Object, error) {
	counts, err := db.Select[struct {
		Active, ActiveUnacknowledged, Unacknowledged, Last24Hours int64
	}](ctx, `select
		count(*) filter (where cleared_at is null) as active,
		count(*) filter (where cleared_at is null and acknowledged_at is null) as active_unacknowledged,
		count(*) filter (where acknowledged_at is null) as unacknowledged,
		count(*) filter (where activated_at >= ?) as last24_hours
		from public.automation_alerts where organization_id = ? and suppressed_at is null`, now.Add(-24*time.Hour), organization)
	if err != nil {
		return nil, err
	}
	latest, err := db.Select[alertRecord](ctx, alertRecordQuery+` where a.organization_id = ? and a.cleared_at is null and a.suppressed_at is null
		order by a.activated_at desc, a.id desc limit 5`, organization)
	if err != nil {
		return nil, err
	}
	bound := []string{}
	for _, alert := range latest {
		if device := alert.boundDevice(); device != nil {
			bound = append(bound, *device)
		}
	}
	names := map[string]string{}
	if len(bound) > 0 {
		found, err := db.Select[struct{ UUID, Name string }](ctx, `select uuid::text as uuid, name from public.devices
			where organization_id = ? and uuid::text in (?)`, organization, many(bound))
		if err != nil {
			return nil, err
		}
		for _, device := range found {
			names[device.UUID] = device.Name
		}
	}
	listed := php.List{}
	for _, alert := range latest {
		var device php.Value
		if alert.workflow() {
			if uuid := alert.boundDevice(); uuid != nil {
				if name, ok := names[*uuid]; ok {
					device = name
				}
			}
		} else {
			device = optional(alert.SubjectDeviceName)
		}
		listed = append(listed, pairs("uuid", alert.UUID, "workflow_name", optional(alert.WorkflowName), "device_name", device,
			"activated_at", iso8601(alert.ActivatedAt), "acknowledged", alert.AcknowledgedAt != nil))
	}
	c := counts[0]

	return pairs("active", php.Int(c.Active), "active_unacknowledged", php.Int(c.ActiveUnacknowledged),
		"unacknowledged", php.Int(c.Unacknowledged), "last_24_hours", php.Int(c.Last24Hours), "latest_active", listed), nil
}

// overviewCommands are the uncertain commands and the five latest.
func overviewCommands(ctx context.Context, organization int64) (*php.Object, error) {
	uncertain, err := db.Select[int64](ctx, `select count(*) from public.device_commands
		where device_id in (select id from public.devices where organization_id = ?) and status = 'uncertain'`, organization)
	if err != nil {
		return nil, err
	}
	recent, err := db.Select[struct {
		UUID       string
		DeviceName *string
		Status     string
		CreatedAt  *time.Time
	}](ctx, `select c.uuid::text as uuid, d.name as device_name, c.status, c.created_at from public.device_commands c
		left join public.devices d on d.id = c.device_id
		where c.device_id in (select id from public.devices where organization_id = ?) order by c.id desc limit 5`, organization)
	if err != nil {
		return nil, err
	}
	listed := php.List{}
	for _, command := range recent {
		listed = append(listed, pairs("uuid", command.UUID, "device_name", optional(command.DeviceName), "status", command.Status,
			"created_at", iso8601(command.CreatedAt)))
	}

	return pairs("uncertain", php.Int(uncertain[0]), "recent", listed), nil
}

// AgentOverview is the agent tool get_overview: the overview with the organization it
// is of and a link to the portal's home.
func AgentOverview(ctx context.Context, in *access.Context, portalURL string, timezone *string) (*AgentResult, *AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	summary, err := OverviewSummary(ctx, in.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	commands, _ := summary.Get("commands")
	uncertain, _ := commands.(*php.Object).Get("uncertain")
	data := pairs("organization", pairs("uuid", in.OrganizationUUID, "name", in.OrganizationName, "timezone", optional(timezone)))
	for _, key := range []string{"devices", "alerts", "automations", "discovery"} {
		value, _ := summary.Get(key)
		data.Set(key, value)
	}
	data.Set("commands", pairs("uncertain", uncertain))
	data.Set("portal_url", portal(portalURL, in, "home"))

	return &AgentResult{Data: data}, nil, nil
}
