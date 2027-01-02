package devices

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// AgentDeviceHealth is the agent tool get_device_health (the PHP application's
// GetDeviceHealth): one device's state, its source, its offline-alert state and the
// latest value of every parameter. The runtime is asked for the readings first and
// the connectivity state after, as the PHP application asks it.
func AgentDeviceHealth(ctx context.Context, in *access.Context, portalURL string, arguments *php.Object) (*AgentResult, *AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"device_uuid", "required|uuid"}}); invalid.Any() {
		return nil, &AgentRefusal{Invalid: invalid}, nil
	}
	found, err := db.Select[row](ctx, `select `+columns+` from public.devices d where d.organization_id = ? and d.uuid::text = lower(?) order by d.id limit 1`,
		in.OrganizationID, rules.String(arguments.Values["device_uuid"]))
	if err != nil {
		return nil, nil, err
	}
	if len(found) == 0 {
		return nil, &AgentRefusal{NotFound: true}, nil
	}
	if !in.Can(authorization.DeviceView) {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	device := found[0]
	shown, err := views(ctx, in, found)
	if err != nil {
		return nil, nil, err
	}
	view := shown[0]
	timezone, err := reportingTimezone(ctx, device)
	if err != nil {
		return nil, nil, err
	}
	readings, unavailable, invalid, err := healthReadings(ctx, in, device, view)
	if err != nil {
		return nil, nil, err
	}
	if invalid != nil {
		return nil, &AgentRefusal{Invalid: invalid}, nil
	}
	var source php.Value
	if view.Candidate != nil {
		if source, err = healthSource(in, portalURL, view.Candidate); err != nil {
			return nil, nil, err
		}
	}
	connectivity, err := healthConnectivity(ctx, in, portalURL, device)
	if err != nil {
		return nil, nil, err
	}

	var site, profile php.Value
	if view.Site != nil {
		site = pairs("uuid", view.Site.UUID, "name", view.Site.Name)
	}
	if view.Profile != nil {
		profile = phpOf(view.Profile)
	}
	var unavailableText php.Value
	if unavailable != nil {
		unavailableText = *unavailable
	}

	return &AgentResult{Data: pairs(
		"device", pairs("uuid", view.UUID, "code", view.Code, "name", view.Name, "lifecycle", view.Lifecycle, "presence", view.Presence,
			"last_seen_at", iso8601(device.LastSeenAt), "deployment_status", view.DeploymentStatus, "diagnostic", optional(view.Diagnostic),
			"profile", profile, "site", site, "tags", phpOf(view.Tags), "reporting_timezone", timezone,
			"applied_configuration_uuid", optional(device.AppliedConfigurationUUID), "draft_revision", php.Int(int64(device.DraftRevision))),
		"source", source,
		"connectivity", connectivity,
		"readings", readings,
		"readings_unavailable", unavailableText,
		"portal_url", portal(portalURL, in, "devices/"+device.UUID),
	), Targets: []string{device.UUID}}, nil, nil
}

// reportingTimezone is Device::reportingTimezone (DeviceAnchors::timezone): the nearest
// zone at or above its entity, else its site's, else its organization's, else UTC.
func reportingTimezone(ctx context.Context, device row) (string, error) {
	var zone []string
	var err error
	switch {
	case device.EntityID != nil:
		zone, err = db.Select[string](ctx, `select e.timezone from public.entity_closure c join public.entities e on e.id = c.ancestor_id
			where c.descendant_id = ? and e.timezone is not null order by c.depth limit 1`, *device.EntityID)
	case device.SiteID != nil:
		zone, err = db.Select[string](ctx, `select e.timezone from public.entities e where e.id = ? and e.timezone is not null and e.archived_at is null
			and e.entity_type_id in (select t.id from public.entity_types t where t.key = 'site') limit 1`, *device.SiteID)
	}
	if err != nil || len(zone) > 0 {
		if len(zone) > 0 {
			return zone[0], nil
		}

		return "", err
	}
	organization, err := db.Select[*string](ctx, `select o.timezone from public.organizations o where o.id = ?`, device.OrganizationID)
	if err != nil {
		return "", err
	}
	if len(organization) > 0 && organization[0] != nil {
		return *organization[0], nil
	}

	return "UTC", nil
}

// healthSource is GetDeviceHealth::source: the device's source and what it reads
// through, its gateway, or for an adapter-fed device the adapter.
func healthSource(in *access.Context, portalURL string, candidate *Candidate) (php.Value, error) {
	gateway, adapter := candidate.Gateway, candidate.Adapter
	kind := "sparkplug"
	var shownGateway, shownAdapter php.Value
	if adapter != nil {
		kind = "adapter"
		// The PHP application reads its gateway's presence, which a hosted source
		// lacks: an error there, a failed call here.
		if gateway == nil {
			return nil, errors.New("an adapter-fed source without its gateway")
		}
		shownAdapter = pairs("uuid", adapter.UUID, "name", adapter.Name, "serial", optional(adapter.Serial),
			"presence", gateway.Presence, "last_seen_at", optional(gateway.LastSeenAt),
			"portal_url", portal(portalURL, in, "device-adapters/"+adapter.UUID))
	} else if gateway != nil {
		shownGateway = pairs("name", gateway.Name, "presence", gateway.Presence, "last_seen_at", optional(gateway.LastSeenAt))
	}

	return pairs("kind", kind, "source_device_id", candidate.SourceDeviceID, "presence", candidate.Presence,
		"last_seen_at", optional(candidate.LastSeenAt), "birth_revision", php.Int(int64(candidate.BirthRevision)),
		"gateway", shownGateway, "adapter", shownAdapter), nil
}

// healthConnectivity is the open offline alert with its cause and threshold, what the
// runtime's tracker says now, the offline settings with where each comes from, a longer
// Offline after when the one set is too short, and the mute in effect.
func healthConnectivity(ctx context.Context, in *access.Context, portalURL string, device row) (php.Value, error) {
	open, err := db.Select[struct {
		UUID               string
		Kind               string
		Cause              *string
		OfflineSince       *time.Time
		LastSeenAt         *time.Time
		ThresholdSeconds   *int64
		ThresholdAutomatic *bool
		GatewayName        *string
		AdapterName        *string
	}](ctx, `select alert.uuid::text as uuid, alert.kind, alert.cause, alert.offline_since, alert.last_seen_at,
		       alert.threshold_seconds, alert.threshold_automatic, gateway.name as gateway_name, adapter.name as adapter_name
		  from public.automation_alerts alert
		  join public.automation_alert_devices listed on listed.automation_alert_id = alert.id
		  left join public.sparkplug_gateways gateway on gateway.id = alert.subject_gateway_id
		  left join public.device_adapters adapter on adapter.id = alert.subject_adapter_id
		 where listed.device_id = ? and alert.kind in ('device_offline', 'gateway_offline', 'connection_lost') and alert.cleared_at is null
		 order by alert.id desc limit 1`, device.ID)
	if err != nil {
		return nil, err
	}
	settled, err := settledDevices(ctx, `d.id = ?`, device.ID)
	if err != nil {
		return nil, err
	}
	if len(settled) == 0 {
		return nil, errors.New("a device without its offline settings")
	}
	held, err := muteOfDevice(ctx, in.OrganizationID, device.ID, date.Now(ctx))
	if err != nil {
		return nil, err
	}
	state := ConnectivityStateOf(ctx, in.OrganizationUUID, device)
	settings := settled[0].connectivity()
	var mute, suggested php.Value
	if held != nil {
		mute = pairs("until", at(held, "until"), "reason", at(held, "reason"), "target", at(held, "target"))
	}
	if entry := reportingCheck(settled[0], reportingIntervalOf(state)); entry != nil {
		suggested, _ = entry.Get("suggested_offline_after_seconds")
	}
	field := func(name string) php.Value {
		value, _ := state.Get(name)

		return value
	}
	var alert php.Value
	if len(open) > 0 {
		found := open[0]
		var seconds, automatic php.Value
		if found.ThresholdSeconds != nil {
			seconds = php.Int(*found.ThresholdSeconds)
		}
		if found.ThresholdAutomatic != nil {
			automatic = *found.ThresholdAutomatic
		}
		alert = pairs("uuid", found.UUID, "kind", found.Kind, "cause", optional(found.Cause),
			"offline_since", iso8601(found.OfflineSince), "last_seen_at", iso8601(found.LastSeenAt),
			"threshold", pairs("offline_after_seconds", seconds, "automatic", automatic),
			"gateway", optional(found.GatewayName), "adapter", optional(found.AdapterName),
			"portal_url", portal(portalURL, in, "alerts/"+found.UUID))
	}

	return pairs("state", field("state"), "offline_after_seconds", field("offline_after_seconds"),
		"offline_after_automatic", field("offline_after_automatic"), "reporting_interval_seconds", field("reporting_interval_seconds"),
		"poll_interval_seconds", field("poll_interval_seconds"), "last_heard_at", field("last_heard_at"),
		"settings", settings.effective(), "settings_from", settings.inheritedFrom(), "suggested_offline_after_seconds", suggested,
		"mute", mute, "open_alert", alert), nil
}

// healthReadings is GetDeviceHealth::readings: the latest readings as the device's page
// reads them, or why the runtime could not give them. A runtime that rejects the request
// is invalid input, as the PHP application's ValidationException is.
func healthReadings(ctx context.Context, in *access.Context, device row, view Device) (php.Value, *string, *api.Invalid, error) {
	answer, unavailable, invalid, err := latestReadings(ctx, in, device)
	if err != nil || invalid != nil || unavailable != nil {
		return nil, unavailable, invalid, err
	}
	if view.Pipe != nil && view.Pipe.Hosted {
		answer = withoutAdapterRevision(answer)
	}
	data := at(answer, "data")
	switch data.(type) {
	case nil, *php.Object, php.List:
	default:
		return nil, nil, nil, errors.New("the runtime's readings are not a list")
	}
	now := date.Now(ctx)
	readings := php.List{}
	for _, reading := range itemsOf(data) {
		switch reading.(type) {
		case *php.Object, php.List:
		default:
			return nil, nil, nil, errors.New("a reading is not an object")
		}
		observed, received := at(reading, "observed_at"), at(reading, "received_at")
		stamp := observed
		if stamp == nil {
			stamp = received
		}
		var age php.Value
		if phpTruthy(stamp) {
			text, isText := stamp.(string)
			if !isText {
				return nil, nil, nil, errors.New("a reading's time is not text")
			}
			seconds := int64(0)
			if at, parsed := parseReadingTime(text); parsed {
				seconds = at.Unix()
			}
			age = php.Int(int64(math.Max(0, float64(now.Unix()-seconds))))
		}
		readings = append(readings, pairs("parameter_uuid", at(reading, "parameter_uuid"), "key", at(reading, "key"),
			"label", at(reading, "label"), "unit", at(reading, "unit"), "value", at(reading, "value"),
			"quality", at(reading, "quality"), "observed_at", observed, "received_at", received,
			"age_seconds", age, "diagnostic", at(reading, "diagnostic")))
	}

	return readings, nil, nil, nil
}

// parseReadingTime reads the runtime's times as strtotime does them: RFC 3339, with or
// without its fraction or zone.
func parseReadingTime(text string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999"} {
		if at, err := time.Parse(layout, strings.TrimSpace(text)); err == nil {
			return at, true
		}
	}

	return time.Time{}, false
}

// ReportingTimezones are the zones the organization's devices report in, each once: for one
// device, what reportingTimezone gives.
func ReportingTimezones(ctx context.Context, organization int64, uuids []string) ([]string, error) {
	return db.Select[string](ctx, `select distinct coalesce(case
			when d.entity_id is not null then (select e.timezone from public.entity_closure c join public.entities e on e.id = c.ancestor_id
				where c.descendant_id = d.entity_id and e.timezone is not null order by c.depth limit 1)
			when d.site_id is not null then (select e.timezone from public.entities e where e.id = d.site_id and e.archived_at is null
				and e.entity_type_id in (select t.id from public.entity_types t where t.key = 'site'))
			end, o.timezone, 'UTC') as zone
		  from public.devices d join public.organizations o on o.id = d.organization_id
		 where d.organization_id = ? and d.uuid = any(?::uuid[]) order by zone`, organization, uuids)
}
