package geospatial

import (
	"context"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/devices"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// TrailWindows are how far back a map's trails reach.
var TrailWindows = map[string]time.Duration{"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}

// MapRules are the map request's (GeospatialController::map).
var MapRules = [][2]string{
	{"device_uuids", "required|array|min:1|max:100"},
	{"device_uuids.*", "required|uuid|distinct"},
	{"trail_window", "required|in:1h,6h,24h,7d"},
	{"include_trails", "required|boolean"},
	{"geofence_uuid", "nullable|uuid"},
}

// watching is what a device's map entry is told of the geofence watching it: the
// assignment and its workflow, either of which may be missing.
type watching struct {
	assignmentStatus *string
	workflowID       *int64
	deploymentStatus *string
}

// Map is the location map (`location-map.v1`): each requested device's location
// binding with its geofence assignment and the workflow's applied deployment, sent to
// the runtime, which answers each device's latest fix and trail; each entry is told
// whether the device's geofence workflow has an alert open. The assignment is of the
// geofence named; when none is, the first one with an alert open, or else the first.
// includeTrails goes to the runtime as the request sent it.
func Map(ctx context.Context, organization Organization, deviceUUIDs []string, window string, includeTrails php.Value, geofence *string) (*php.Object, *web.Response, error) {
	marks := make([]any, 0, len(deviceUUIDs))
	for _, uuid := range deviceUUIDs {
		marks = append(marks, uuid)
	}
	bindings, err := db.Select[bindingRow](ctx, `select `+bindingColumns+` from public.device_location_bindings b join public.devices d on d.id = b.device_id
		where b.organization_id = ? and d.uuid::text in (`+placeholders(len(marks))+`) order by b.id`, append([]any{organization.ID}, marks...)...)
	if err != nil {
		return nil, nil, err
	}
	items := php.List{}
	contexts := map[string]watching{}
	for _, binding := range bindings {
		query, args := `select a.status, w.id as workflow_id, w.deployment_status, w.applied_deployment_uuid::text as applied
			from public.geofence_assignments a left join public.automation_workflows w on w.id = a.automation_workflow_id
			where a.device_location_binding_id = ?`, []any{binding.ID}
		if geofence != nil {
			query, args = query+` and a.geofence_id in (select id from public.geofences where uuid::text = ?)`, append(args, *geofence)
		}
		found, err := db.Select[struct {
			Status     string  `db:"status"`
			WorkflowID *int64  `db:"workflow_id"`
			Deployment *string `db:"deployment_status"`
			Applied    *string `db:"applied"`
		}](ctx, query+` order by exists (select 1 from public.automation_alerts alert
			where alert.automation_workflow_id = w.id and alert.cleared_at is null) desc, a.id limit 1`, args...)
		if err != nil {
			return nil, nil, err
		}
		var operation php.Value
		watched := watching{}
		if len(found) > 0 {
			status := found[0].Status
			watched = watching{assignmentStatus: &status, workflowID: found[0].WorkflowID, deploymentStatus: found[0].Deployment}
			if found[0].Applied != nil {
				operation = *found[0].Applied
			}
		}
		contexts[binding.UUID] = watched
		view := binding.view(organization.UUID)
		withName := php.NewObject()
		for _, key := range view.Keys {
			if key == "pairing" {
				withName.Set("device_name", binding.DeviceName)
			}
			withName.Set(key, view.Values[key])
		}
		item := php.NewObject()
		item.Set("binding", withName)
		item.Set("operation_uuid", operation)
		item.Set("device_name", binding.DeviceName)
		items = append(items, item)
	}

	retention, err := devices.RetentionDays(ctx, organization.ID)
	if err != nil {
		return nil, nil, err
	}
	now := date.Now(ctx).UTC()
	body := php.NewObject()
	body.Set("organization_uuid", organization.UUID)
	body.Set("items", items)
	body.Set("from", now.Add(-TrailWindows[window]).Format("2006-01-02T15:04:05-07:00"))
	body.Set("to", now.Format("2006-01-02T15:04:05-07:00"))
	body.Set("include_trails", includeTrails)
	body.Set("max_points", php.Int(200))
	body.Set("retention_days", php.Int(retention))
	result, refused, err := runtime.Post(ctx, "/internal/locations/map", body)
	if err != nil || refused != nil {
		return nil, refused, err
	}

	// `$result['devices'] ??= []`, then each entry told of its geofence.
	var listed php.Value = php.List{}
	if answer, isArray := php.ObjectOf(result); isArray {
		if entries, has := answer.Get("devices"); has && entries != nil {
			listed = entries
		}
	}
	if entries, isArray := php.ObjectOf(listed); isArray {
		for _, key := range entries.Keys {
			entry, isEntry := php.ObjectOf(entries.Values[key])
			if !isEntry {
				continue
			}
			binding, _ := entry.Get("binding_uuid")
			watched := contexts[rules.String(binding)]
			var alert php.Value
			if watched.workflowID != nil {
				open, err := db.Select[struct {
					UUID        string     `db:"uuid"`
					ActivatedAt *time.Time `db:"activated_at"`
				}](ctx, `select uuid::text as uuid, activated_at from public.automation_alerts where automation_workflow_id = ? and cleared_at is null order by id limit 1`,
					*watched.workflowID)
				if err != nil {
					return nil, nil, err
				}
				if len(open) > 0 {
					seen := php.NewObject()
					seen.Set("uuid", open[0].UUID)
					seen.Set("activated_at", stamp(open[0].ActivatedAt))
					alert = seen
				}
			}
			entry.Set("wandering", alert != nil)
			entry.Set("active_alert", alert)
			entry.Set("assignment_status", textOrNull(watched.assignmentStatus))
			entry.Set("deployment_status", textOrNull(watched.deploymentStatus))
			entries.Values[key] = entry
		}
		listed = php.Array(entries)
	}

	data := php.NewObject()
	data.Set("schema_version", "location-map.v1")
	data.Set("trail_window", window)
	data.Set("geofence", nil)
	if geofence != nil {
		found, err := db.Select[Fence](ctx, `select `+fenceColumns+` from public.geofences where organization_id = ? and uuid::text = ? limit 1`, organization.ID, *geofence)
		if err != nil {
			return nil, nil, err
		}
		if len(found) > 0 {
			geometry, _ := php.Decode([]byte(found[0].Geometry))
			fence := php.NewObject()
			fence.Set("uuid", found[0].UUID)
			fence.Set("name", found[0].Name)
			fence.Set("geometry", geometry)
			fence.Set("revision", php.Int(found[0].Revision))
			data.Set("geofence", fence)
		}
	}
	data.Set("devices", listed)

	return data, nil, nil
}

func placeholders(n int) string { return marks(n) }
