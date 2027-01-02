package devices

import (
	"context"
	"slices"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/php"
	"app/support/rules"
)

// The one reading a list shows for each device (spec 056, research R7): the one its most
// severe alert watches, else the first its profile names that it reports. It is chosen here
// so that the list and the device's page never disagree.

type deviceReading struct {
	DeviceUUID string       `json:"device_uuid"`
	Reading    *mainReading `json:"reading"`
	// Alert is the one that made the reading the main one.
	Alert *readingAlert `json:"alert"`
}

// mainReading names the reading as the device page does, in the configuration that stored it.
type mainReading struct {
	ParameterUUID string  `json:"parameter_uuid"`
	Key           string  `json:"key"`
	Label         string  `json:"label"`
	Unit          *string `json:"unit"`
	DataType      string  `json:"data_type"`
	Precision     *int64  `json:"precision"`
	readingNow
}

type readingAlert struct {
	UUID     string `json:"uuid"`
	Severity string `json:"severity"`
}

// DeviceReadings answers GET .../device-readings: the main reading of each device asked for.
// A device of another organization is left out, as one that does not exist.
func DeviceReadings(r *web.Request) *web.Response {
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	in := access.In(r.Context())
	asked, invalid := readingsAsked(r, "devices")
	if invalid != nil {
		return invalid
	}
	ctx := r.Context()
	devices, err := devicesOwned(ctx, in.OrganizationID, asked)
	if err != nil {
		return web.Fail(err)
	}
	readings, available, err := readingsNow(ctx, in.OrganizationUUID, devices)
	if err != nil {
		return web.Fail(err)
	}
	rows := make([]deviceReading, len(devices))
	for i, device := range devices {
		rows[i].DeviceUUID = device
	}
	if available {
		profiles, err := profilesInUse(ctx, devices)
		if err != nil {
			return web.Fail(err)
		}
		watched, err := readingsOnAlert(ctx, in.OrganizationID, devices)
		if err != nil {
			return web.Fail(err)
		}
		for i, device := range devices {
			rows[i].Reading, rows[i].Alert = mainReadingOf(readings[device], profiles[device], watched[device])
		}
	}

	return web.JSON(struct {
		Data []deviceReading `json:"data"`
		Meta readingsMeta    `json:"meta"`
	}{rows, readingsMeta{available}})
}

// onAlert is the reading an alert watches on one device.
type onAlert struct {
	parameter string
	alert     readingAlert
}

// shownParameter is what the choice needs of a profile's parameter, in the profile's order.
type shownParameter struct {
	UUID      string
	Precision *int64
}

// mainReadingOf chooses among a device's newest readings. One of several parts, such as a
// list, or of bytes or a moment, has nothing to show in a row and is passed over. One that
// never had a valid value is chosen last, unless its source is what calls it bad.
func mainReadingOf(readings []*php.Object, profile []shownParameter, watched []onAlert) (*mainReading, *readingAlert) {
	byParameter := map[string]*php.Object{}
	order := []string{}
	for _, reading := range readings {
		value, dataType := keyed(reading, "value"), rules.String(keyed(reading, "data_type"))
		if value != nil && !scalar(value) || slices.Contains([]string{"array", "object", "bytes", "timestamp"}, dataType) {
			continue
		}
		parameter := rules.String(keyed(reading, "parameter_uuid"))
		byParameter[parameter] = reading
		order = append(order, parameter)
	}
	shown := func(parameter string) *mainReading {
		reading := byParameter[parameter]
		main := &mainReading{ParameterUUID: parameter, Key: rules.String(keyed(reading, "key")), Label: rules.String(keyed(reading, "label")),
			DataType: rules.String(keyed(reading, "data_type")), readingNow: readingNowOf(reading)}
		if unit, named := keyed(reading, "unit").(string); named && unit != "" {
			main.Unit = &unit
		}
		for _, one := range profile {
			if one.UUID == parameter {
				main.Precision = one.Precision
			}
		}

		return main
	}
	for _, one := range watched {
		if byParameter[one.parameter] != nil {
			return shown(one.parameter), &one.alert
		}
	}
	// What the profile does not name follows what it does: reported, it is not "never reported".
	ranked := []string{}
	for _, one := range profile {
		if byParameter[one.UUID] != nil {
			ranked = append(ranked, one.UUID)
		}
	}
	ranked = append(ranked, order...)
	for _, parameter := range ranked {
		if reading := byParameter[parameter]; keyed(reading, "value") != nil || keyed(reading, "source_bad") == true {
			return shown(parameter), nil
		}
	}
	if len(ranked) > 0 {
		return shown(ranked[0]), nil
	}

	return nil, nil
}

// profilesInUse are the parameters of the profile each device runs, or last ran. Devices
// share profiles, so each is read once, and only what the choice needs of it.
func profilesInUse(ctx context.Context, devices []string) (map[string][]shownParameter, error) {
	using, err := db.Select[struct {
		UUID     string
		Artifact int64
	}](ctx, `select d.uuid::text as uuid, c.device_profile_artifact_id as artifact
		from public.devices d join public.device_configurations c on c.device_id = d.id
			and c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid)
		where d.uuid in (?) and c.device_profile_artifact_id is not null`, many(devices))
	if err != nil || len(using) == 0 {
		return nil, err
	}
	artifacts := []int64{}
	for _, one := range using {
		artifacts = append(artifacts, one.Artifact)
	}
	slices.Sort(artifacts)
	named, err := db.Select[struct {
		Artifact  int64
		UUID      string
		Precision *int64
	}](ctx, `select a.id as artifact, p.value->>'uuid' as uuid,
			case when jsonb_typeof(p.value #> '{display,precision}') = 'number' then (p.value #>> '{display,precision}')::numeric::bigint end as precision
		from public.device_profile_artifacts a cross join lateral jsonb_array_elements(
			case when jsonb_typeof(a.definition->'parameters') = 'array' then a.definition->'parameters' else '[]' end) with ordinality as p(value, position)
		where a.id in (?) and p.value->>'uuid' is not null order by a.id, p.position`, many(slices.Compact(artifacts)))
	if err != nil {
		return nil, err
	}
	parameters := map[int64][]shownParameter{}
	for _, one := range named {
		parameters[one.Artifact] = append(parameters[one.Artifact], shownParameter{one.UUID, one.Precision})
	}
	profiles := map[string][]shownParameter{}
	for _, one := range using {
		profiles[one.UUID] = parameters[one.Artifact]
	}

	return profiles, nil
}

// readingsOnAlert are the readings of each device that an active automation alert watches,
// the most severe alert's first, then the newest's. An alert of an automation that is muted
// now chooses none. Nor does one of an execution that has stopped: nothing clears it any
// more, and it would choose for good.
func readingsOnAlert(ctx context.Context, organization int64, devices []string) (map[string][]onAlert, error) {
	watched := map[string][]onAlert{}
	where, args, err := alertConditions(ctx, organization, alertFilter{kinds: []string{"workflow"}, condition: "active", devices: devices})
	if err != nil {
		return nil, err
	}
	const severest = `case a.severity when 'critical' then 0 when 'warning' then 1 else 2 end`
	// The alerts of one step of one execution watch the same readings, so one of them stands for all.
	ids, err := db.Select[int64](ctx, `select a.id from (select distinct on (a.automation_deployment_id, step.node_id) a.id, a.severity
			from public.automation_alerts a left join public.automation_actions step on step.id = a.activation_transition_id
				join public.automation_deployments execution on execution.id = a.automation_deployment_id and execution.stopped_reason is null
				join public.automation_workflows automation on automation.id = a.automation_workflow_id
					and (automation.alerts_muted_at is null or automation.alerts_muted_until <= ?)
			where `+where+` order by a.automation_deployment_id, step.node_id, `+severest+`, a.id desc) a
		order by `+severest+`, a.id desc`, append([]any{date.Now(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	for chunk := range slices.Chunk(ids, 200) {
		alerts, err := loadAlerts(ctx, chunk)
		if err != nil {
			return nil, err
		}
		steps, err := activationSteps(ctx, alerts)
		if err != nil {
			return nil, err
		}
		for _, alert := range alerts {
			watch := watchedBy(alert, steps[alert.ID])
			if watch == nil {
				continue
			}
			about := readingAlert{alert.UUID, "warning"}
			if alert.Severity != nil {
				about.Severity = *alert.Severity
			}
			for _, source := range watch.sources {
				device := rules.String(keyed(source, "device_uuid"))
				watched[device] = append(watched[device], onAlert{rules.String(keyed(source, "parameter_uuid")), about})
			}
		}
	}

	return watched, nil
}
