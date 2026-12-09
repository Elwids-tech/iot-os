package devices

import (
	"context"
	"slices"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/runtime"
)

// A device's offline-alert settings and what the runtime's tracker knows about it
// (spec 018; the PHP application's DeviceConnectivityController, ConnectivitySettings
// and ConnectivityState). Read-only: the settings are the platform defaults.

// connectivityFields are what the runtime reports per device besides its state, in
// ConnectivityState::FIELDS order.
var connectivityFields = []string{"monitoring_since", "last_heard_at", "last_observed_at", "anchor_at", "reporting_interval_seconds", "readings_counted",
	"poll_interval_seconds", "offline_after_seconds", "offline_after_automatic", "suppressed_by_gateway", "interruption"}

// connectivityStates are the states the tracker may report (ConnectivityState::STATES).
var connectivityStates = []string{"waiting", "learning", "monitored", "pending", "offline", "recovering", "interrupted", "disabled"}

// DeviceConnectivity answers GET /v1/organizations/{organization}/devices/{device}/connectivity.
func DeviceConnectivity(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	found, err := db.Select[row](r.Context(), `select `+columns+` from public.devices d where d.id = ?`, in.Device.ID)
	if err != nil || len(found) == 0 {
		r.Report(err)

		return api.ServerError()
	}
	adapter, err := connectivityAdapterOf(r.Context(), found[0].ID)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	shown, err := views(r.Context(), in, found)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	var locked php.Value
	if adapter != nil {
		locked = pairs("reason", "adapter")
	}
	var alert php.Value
	if shown[0].OfflineAlert != nil {
		alert = phpOf(shown[0].OfflineAlert)
	}

	return runtime.JSON(pairs("data", pairs(
		"effective", connectivityEffective(adapter),
		"inherited_from", connectivityInheritedFrom(adapter),
		"style_locked", locked,
		"state", ConnectivityStateOf(r.Context(), in.OrganizationUUID, found[0]),
		"alert", alert,
	)))
}

// connectivityAdapter is the adapter behind a device (ConnectivitySettings::adapter).
type connectivityAdapter struct {
	UUID, Name, Status string
	Poll               *int64
}

// connectivityAdapterOf is the adapter behind a device with an open installation, or
// nil when no adapter feeds it. With more than one open installation the last counts.
func connectivityAdapterOf(ctx context.Context, device int64) (*connectivityAdapter, error) {
	found, err := db.Select[struct {
		UUID, Name, Status string
		Source             *string
		Definition         *string
	}](ctx, `select a.uuid::text as uuid, a.name, a.status, a.source::text as source,
		       (select r.definition::text from public.device_adapter_revisions r where r.uuid = a.applied_revision_uuid limit 1) as definition
		  from public.device_installations i
		  join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id
		  join public.device_adapters a on a.id = c.device_adapter_id
		 where i.ended_at is null and i.device_id = ? order by i.id desc limit 1`, device)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	behind := found[0]

	return &connectivityAdapter{UUID: behind.UUID, Name: behind.Name, Status: behind.Status,
		Poll: pollInterval(decoded(behind.Definition), decoded(behind.Source))}, nil
}

// connectivityEffective is ConnectivitySettings::effective: the platform defaults, with
// the poll interval the runtime needs.
func connectivityEffective(adapter *connectivityAdapter) *php.Object {
	style := "stays_connected"
	var poll php.Value
	if adapter != nil {
		style = "connects_to_report"
		if adapter.Poll != nil {
			poll = php.Int(*adapter.Poll)
		}
	}

	return pairs("enabled", true, "style", style, "offline_after_seconds", nil, "grace_seconds", php.Int(120), "severity", "warning",
		"poll_interval_seconds", poll)
}

// connectivityInheritedFrom is ConnectivitySettings::inheritedFrom.
func connectivityInheritedFrom(adapter *connectivityAdapter) *php.Object {
	style := "default"
	if adapter != nil {
		style = "adapter"
	}

	return pairs("enabled", "default", "style", style, "offline_after_seconds", "automatic", "grace_seconds", "default", "severity", "default")
}

// ConnectivityStateOf is ConnectivityState::of: `inactive` without asking the runtime
// when the device is not active, `unknown` when the runtime cannot say.
func ConnectivityStateOf(ctx context.Context, organizationUUID string, device row) *php.Object {
	state := func(name string, reported *php.Object, before bool) *php.Object {
		answer := pairs("state", name)
		for _, field := range connectivityFields {
			var value php.Value
			if reported != nil {
				value, _ = reported.Get(field)
			}
			answer.Set(field, value)
		}
		answer.Set("before_monitoring", before)

		return answer
	}
	if device.Lifecycle != "active" || device.AppliedConfigurationUUID == nil || *device.AppliedConfigurationUUID == "" {
		return state("inactive", nil, false)
	}
	reported := connectivityReported(ctx, organizationUUID, device.UUID)
	if reported == nil {
		return state("unknown", nil, false)
	}
	name, _ := reported.Get("state")
	text, isText := name.(string)
	if !isText || !slices.Contains(connectivityStates, text) {
		return state("unknown", nil, false)
	}
	before := false
	since, _ := reported.Get("monitoring_since")
	if sinceText, ok := since.(string); ok && text == "waiting" && sinceText != "" && sinceText != "0" && device.LastSeenAt != nil {
		if at, err := parseCarbon(sinceText); err == nil {
			before = device.LastSeenAt.Before(at)
		}
	}

	return state(text, reported, before)
}

// connectivityReported is what the runtime reports for one device, or nil when it does
// not monitor it or cannot say (ConnectivityState::reported).
func connectivityReported(ctx context.Context, organizationUUID, deviceUUID string) *php.Object {
	answer, refused, err := runtime.Get(ctx, "/internal/connectivity", []runtime.Param{
		{Name: "organization", Value: &organizationUUID},
		{Name: "devices", Value: &deviceUUID},
	})
	if err != nil || refused != nil {
		return nil
	}
	var found *php.Object
	for _, entry := range itemsOf(at(answer, "devices")) {
		object, ok := php.ObjectOf(entry)
		if !ok {
			continue
		}
		if uuid, _ := object.Get("device_uuid"); uuid == deviceUUID {
			found = object
		}
	}

	return found
}

// parseCarbon reads a time as Carbon::parse reads the runtime's RFC 3339 times.
func parseCarbon(text string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, text)
}
