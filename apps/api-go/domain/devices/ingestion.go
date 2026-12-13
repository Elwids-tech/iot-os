package devices

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
	"app/support/settings"
)

// AgentIngestionDiagnostics is the agent tool get_ingestion_diagnostics (the PHP
// application's GetIngestionDiagnostics over IngestionDiagnostics, spec 004 FR-022):
// why a device, or a data source, is or is not delivering data, from facts the platform
// already holds. Each check is ok, problem or unknown; a fact it cannot establish is
// unknown, never ok.
func AgentIngestionDiagnostics(ctx context.Context, in *access.Context, portalURL string, arguments *php.Object, sources SourceDiagnostics) (*AgentResult, *AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{
		{"device_uuid", "required_without:adapter_uuid|nullable|uuid"},
		{"adapter_uuid", "required_without:device_uuid|nullable|uuid"},
	}); invalid.Any() {
		return nil, &AgentRefusal{Invalid: invalid}, nil
	}
	if !in.Can(authorization.DeviceView) {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	now := date.Now(ctx)
	if device, given := arguments.Values["device_uuid"]; given && device != nil {
		return deviceDiagnostics(ctx, in, portalURL, rules.String(device), now, sources)
	}
	if !settings.From(ctx).Adapters {
		return nil, &AgentRefusal{NotFound: true}, nil
	}
	diagnosed, err := sources.Diagnose(ctx, in.OrganizationID, rules.String(arguments.Values["adapter_uuid"]), now)
	if err != nil || diagnosed == nil {
		if err == nil {
			return nil, &AgentRefusal{NotFound: true}, nil
		}

		return nil, nil, err
	}

	return &AgentResult{Data: pairs(
		"adapter", pairs("uuid", diagnosed.UUID, "name", diagnosed.Name),
		"checks", diagnosed.Checks,
		"portal_url", portal(portalURL, in, "device-adapters/"+diagnosed.UUID),
	), Targets: []string{diagnosed.UUID}}, nil, nil
}

func deviceDiagnostics(ctx context.Context, in *access.Context, portalURL, uuid string, now time.Time, sources SourceDiagnostics) (*AgentResult, *AgentRefusal, error) {
	found, err := db.Select[row](ctx, `select `+columns+` from public.devices d where d.organization_id = ? and d.uuid::text = lower(?) order by d.id limit 1`,
		in.OrganizationID, uuid)
	if err != nil {
		return nil, nil, err
	}
	if len(found) == 0 {
		return nil, &AgentRefusal{NotFound: true}, nil
	}
	device := found[0]
	// DeviceReadings::latest: a runtime that cannot answer leaves the readings unknown;
	// one that finds the request invalid refuses the call.
	latest, unavailable, invalid, err := latestReadings(ctx, in, device)
	if err != nil {
		return nil, nil, err
	}
	if invalid != nil {
		return nil, &AgentRefusal{Invalid: invalid}, nil
	}
	checks, err := deviceChecks(ctx, device, latest, unavailable, now, sources)
	if err != nil {
		return nil, nil, err
	}

	return &AgentResult{Data: pairs(
		"device", pairs("uuid", device.UUID, "name", device.Name),
		"checks", checks,
		"portal_url", portal(portalURL, in, "devices/"+device.UUID),
	), Targets: []string{device.UUID}}, nil, nil
}

// latestReadings is the runtime's answer to DeviceReadings::latest: the answer, or the
// reason it is unavailable, or the runtime's 422 as the validation error it raises.
func latestReadings(ctx context.Context, in *access.Context, device row) (php.Value, *string, *api.Invalid, error) {
	configuration := device.AppliedConfigurationUUID
	if configuration == nil {
		configuration = device.LastAppliedConfigurationUUID
	}
	answer, refused, err := runtime.Get(ctx, "/internal/measurements/latest", []runtime.Param{
		{Name: "organization_uuid", Value: &in.OrganizationUUID},
		{Name: "device_uuid", Value: &device.UUID},
		{Name: "configuration_uuid", Value: configuration},
	})
	if err != nil {
		return nil, nil, nil, err
	}
	if refused != nil {
		var body struct {
			Message string              `json:"message"`
			Errors  map[string][]string `json:"errors"`
		}
		_ = json.Unmarshal(refused.Body, &body)
		if refused.Status == http.StatusUnprocessableEntity {
			invalid := &api.Invalid{}
			for _, message := range body.Errors["runtime"] {
				invalid.Add("runtime", message)
			}

			return nil, nil, invalid, nil
		}
		message := body.Message
		if message == "" {
			message = "The device runtime is unavailable."
		}

		return nil, &message, nil, nil
	}
	switch answer.(type) {
	case nil, *php.Object, php.List:
	default:
		// DeviceReadings::latest returns an array: anything else fails there.
		return nil, nil, nil, errors.New("the runtime's latest readings are not a list")
	}

	return answer, nil, nil, nil
}

// reviewTexts are the diagnostics the runtime writes when a source must be reviewed
// before control resumes.
var reviewTexts = []string{"Source changed", "A source birth changed approved metrics"}

// ingestionSource is the discovered source a device is configured from, with the
// gateway it is heard through.
type ingestionSource struct {
	SourceDeviceID string
	Presence       string
	LastSeenAt     *time.Time
	BirthRevision  int64
	Metrics        string
	GatewayID      *int64
	GatewayName    *string
	GatewayOnline  *string
	RuntimeSeenAt  *time.Time
	GroupID        *string
}

// deviceChecks is IngestionDiagnostics::device: the device's own checks, then those of
// the data source that feeds it, if one does.
func deviceChecks(ctx context.Context, device row, latest php.Value, unavailable *string, now time.Time, sources SourceDiagnostics) (php.List, error) {
	var source *ingestionSource
	if device.DeviceDiscoveryCandidateID != nil {
		found, err := db.Select[ingestionSource](ctx, `select s.source_device_id, s.presence, s.last_seen_at, s.birth_revision, s.metrics::text as metrics,
			g.id as gateway_id, g.name as gateway_name, g.presence as gateway_online, g.runtime_seen_at, c.group_id
			from public.device_discovery_candidates s
			left join public.sparkplug_gateways g on g.id = s.sparkplug_gateway_id
			left join public.sparkplug_connections c on c.id = g.sparkplug_connection_id
			where s.id = ?`, *device.DeviceDiscoveryCandidateID)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			source = &found[0]
		}
	}
	// The applied configuration, else the last one applied.
	var definition *php.Object
	for _, uuid := range []*string{device.AppliedConfigurationUUID, device.LastAppliedConfigurationUUID} {
		if uuid == nil || definition != nil {
			continue
		}
		found, err := db.Select[string](ctx, `select definition::text from public.device_configurations where uuid::text = ? limit 1`, *uuid)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			definition = storedArray(found[0])
		}
	}
	fedBy, err := installedAdapter(ctx, device.ID)
	if err != nil {
		return nil, err
	}

	sourceCheck, err := sourceIngestion(ctx, source, fedBy != nil, now)
	if err != nil {
		return nil, err
	}
	unmapped, err := unmappedMetrics(source, definition)
	if err != nil {
		return nil, err
	}
	readings, err := readingQuality(latest, unavailable)
	if err != nil {
		return nil, err
	}
	checks := php.List{lifecycleCheck(device), deploymentCheck(device), sourceCheck, lastReadingCheck(device, now),
		reviewCheck(device, source, definition), unmapped, readings}
	if fedBy != nil {
		more, err := sources.Checks(ctx, *fedBy, now)
		if err != nil {
			return nil, err
		}
		checks = append(checks, more...)
	}

	return checks, nil
}

// installedAdapter is the data source of the device's current installation, through the
// revision it was installed from; nil when there is none.
func installedAdapter(ctx context.Context, device int64) (*int64, error) {
	revisions, err := db.Select[string](ctx, `select adapter_revision_uuid::text from public.device_installations
		where device_id = ? and ended_at is null order by started_at desc limit 1`, device)
	if err != nil || len(revisions) == 0 {
		return nil, err
	}
	found, err := db.Select[int64](ctx, `select a.id from public.device_adapter_revisions r join public.device_adapters a on a.id = r.device_adapter_id
		where r.uuid::text = ? order by r.id limit 1`, revisions[0])
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

func check(name, status, detail string) *php.Object {
	return IngestionCheck(name, status, detail)
}

// IngestionCheck is one check as IngestionDiagnostics::check writes it.
func IngestionCheck(check, status, detail string) *php.Object {
	out := php.NewObject()
	out.Set("check", check)
	out.Set("status", status)
	out.Set("detail", detail)

	return out
}

// DiagnosedSource is a data source of an organization with its checks.
type DiagnosedSource struct {
	UUID   string
	Name   string
	Checks php.List
}

// SourceDiagnostics is the data source half of IngestionDiagnostics, which the adapters
// domain supplies: Diagnose finds the organization's source by uuid (nil when it has
// none), Checks gives the checks of a source a device is fed by.
type SourceDiagnostics struct {
	Diagnose func(ctx context.Context, organizationID int64, uuid string, now time.Time) (*DiagnosedSource, error)
	Checks   func(ctx context.Context, id int64, now time.Time) (php.List, error)
}

func lifecycleCheck(device row) *php.Object {
	switch device.Lifecycle {
	case "active":
		return check("lifecycle", "ok", "The device is active.")
	case "registered":
		return check("lifecycle", "problem", "The device is registered but was never activated. Finish its configuration and activate it in the portal.")
	case "deactivated":
		return check("lifecycle", "problem", "The device is deactivated, so nothing it sends is stored.")
	}

	return check("lifecycle", "problem", "The device is "+device.Lifecycle+".")
}

func deploymentCheck(device row) *php.Object {
	switch device.DeploymentStatus {
	case "applied":
		return check("configuration", "ok", "The runtime applied the current configuration.")
	case "pending":
		return check("configuration", "unknown", "The runtime has not yet confirmed the requested configuration.")
	case "failed":
		detail := "The runtime rejected the configuration"
		if device.Diagnostic != nil && rules.Truthy(*device.Diagnostic) {
			detail += ": " + *device.Diagnostic
		} else {
			detail += "."
		}

		return check("configuration", "problem", detail+" The previous configuration stays applied.")
	}
	status := "problem"
	if device.Lifecycle == "active" {
		status = "unknown"
	}

	return check("configuration", status, "Configuration state: "+device.DeploymentStatus+".")
}

// sourceIngestion is the source's presence and what it is heard through: its adapter,
// else its gateway.
func sourceIngestion(ctx context.Context, source *ingestionSource, fed bool, now time.Time) (*php.Object, error) {
	if source == nil {
		if fed {
			return check("source", "unknown", "The device receives data through an adapter; see the adapter checks."), nil
		}

		return check("source", "problem", "No source is assigned to the device."), nil
	}
	if source.GatewayID != nil && source.GroupID == nil {
		// DeviceView::gateway reads the gateway's connection, which it lacks.
		return nil, errors.New("a source's gateway without its connection")
	}
	serial := source.SourceDeviceID
	through := "."
	if source.GatewayID != nil {
		// DeviceView::gateway: online only with recent runtime contact.
		presence := *source.GatewayOnline
		if presence == "online" && (source.RuntimeSeenAt == nil || source.RuntimeSeenAt.Before(now.Add(-fresh))) {
			presence = "unknown"
		}
		through = `; gateway "` + *source.GatewayName + `" is ` + presence + "."
		if strings.HasPrefix(*source.GroupID, "adapters-") {
			// An adapter-fed source is known by its manufacturer serial and comes through
			// the adapter it publishes for (DeviceView::adapterSource).
			publisher, err := db.Select[struct {
				ID   int64
				Name string
			}](ctx, `select id, name from public.device_adapters where sparkplug_gateway_id = ? order by id limit 1`, *source.GatewayID)
			if err != nil {
				return nil, err
			}
			if len(publisher) > 0 {
				through = `; adapter "` + publisher[0].Name + `" is ` + presence + "."
				if source.SourceDeviceID != "" {
					serials, err := db.Select[string](ctx, `select source_device_id from public.device_adapter_candidates
						where device_adapter_id = ? and sparkplug_device_id = ? order by id limit 1`, publisher[0].ID, source.SourceDeviceID)
					if err != nil {
						return nil, err
					}
					if len(serials) > 0 {
						serial = serials[0]
					}
				}
			}
		}
	}
	status := "unknown"
	switch source.Presence {
	case "online":
		status = "ok"
	case "offline":
		status = "problem"
	}
	detail := `Source "` + serial + `" is ` + source.Presence
	if source.LastSeenAt != nil {
		detail += ", last seen " + iso8601(source.LastSeenAt).(string)
	} else {
		detail += ", never seen"
	}

	return check("source", status, detail+through), nil
}

func lastReadingCheck(device row, now time.Time) *php.Object {
	if device.LastSeenAt == nil {
		return check("last_reading", "problem", "No reading has ever arrived.")
	}
	// Carbon's diffInMinutes, cut to whole minutes.
	minutes := int64(now.Sub(*device.LastSeenAt).Minutes())
	if minutes > 60 {
		return check("last_reading", "problem", "The last reading arrived "+strconv.FormatInt(minutes, 10)+" minutes ago ("+iso8601(device.LastSeenAt).(string)+").")
	}

	return check("last_reading", "ok", "The last reading arrived "+strconv.FormatInt(minutes, 10)+" minutes ago.")
}

func reviewCheck(device row, source *ingestionSource, definition *php.Object) *php.Object {
	diagnostic := ""
	if device.Diagnostic != nil {
		diagnostic = *device.Diagnostic
	}
	for _, text := range reviewTexts {
		if strings.Contains(diagnostic, text) {
			return check("review_required", "problem", "The source changed and its mapping must be reviewed and activated again in the portal: "+diagnostic)
		}
	}
	var applied php.Value
	if definition != nil {
		applied = at(definition, "birth_revision")
	}
	if applied == nil || source == nil {
		return check("review_required", "unknown", "There is no applied Sparkplug mapping to compare with the source.")
	}
	if phpInt(applied) == source.BirthRevision {
		return check("review_required", "ok", "The source announces the metrics the configuration was approved for.")
	}

	return check("review_required", "problem", "The source now announces different metrics (birth revision "+strconv.FormatInt(source.BirthRevision, 10)+
		", configuration approved for "+rules.String(applied)+"). Review the mapping in the portal.")
}

// unmappedMetrics is the metrics the source announces that no mapping stores.
func unmappedMetrics(source *ingestionSource, definition *php.Object) (*php.Object, error) {
	var announced []string
	if source != nil {
		seen := map[string]bool{}
		metrics, _ := php.Decode([]byte(source.Metrics))
		for _, metric := range itemsOf(metrics) {
			// pluck('name')->filter()->unique()
			name := at(metric, "name")
			if !rules.Truthy(name) {
				continue
			}
			text, err := interpolated(name)
			if err != nil {
				return nil, err
			}
			if !seen[text] {
				seen[text] = true
				announced = append(announced, text)
			}
		}
	}
	if len(announced) == 0 || definition == nil {
		return check("unmapped_metrics", "unknown", "There is no announced metric list and applied mapping to compare."), nil
	}
	mapped := map[string]bool{}
	for _, mapping := range itemsOf(at(definition, "mappings")) {
		switch mapping.(type) {
		case *php.Object, php.List:
		default:
			// fn (array $mapping): anything else is a type error.
			return nil, errors.New("a mapping is not an array")
		}
		for _, key := range []string{"metric", "command_metric"} {
			if value := at(mapping, key); rules.Truthy(value) {
				text, err := interpolated(value)
				if err != nil {
					return nil, err
				}
				mapped[text] = true
			}
		}
	}
	var missing []string
	for _, name := range announced {
		if !mapped[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return check("unmapped_metrics", "ok", "Every announced metric is mapped."), nil
	}
	shown := missing
	more := ""
	if len(shown) > 20 {
		shown, more = shown[:20], ", …"
	}

	return check("unmapped_metrics", "problem", strconv.Itoa(len(missing))+" announced metrics are not mapped, so they are not stored: "+
		strings.Join(shown, ", ")+more+"."), nil
}

// readingQuality is the quality of the runtime's current readings.
func readingQuality(latest php.Value, unavailable *string) (*php.Object, error) {
	if unavailable != nil {
		detail := "Live readings are unavailable"
		if rules.Truthy(*unavailable) {
			detail += ": " + *unavailable
		} else {
			detail += "."
		}

		return check("reading_quality", "unknown", detail), nil
	}
	// collect($latest['data'] ?? []): a list or object's values, a scalar wrapped.
	var readings php.List
	switch data := at(latest, "data").(type) {
	case nil:
	case *php.Object, php.List:
		readings = itemsOf(data)
	default:
		readings = php.List{data}
	}
	if len(readings) == 0 {
		return check("reading_quality", "unknown", "The runtime holds no readings for this device."), nil
	}
	var bad []string
	count := 0
	for _, reading := range readings {
		switch reading.(type) {
		case *php.Object, php.List:
		default:
			// fn (array $reading): anything else is a type error.
			return nil, errors.New("a reading is not an array")
		}
		quality := at(reading, "quality")
		if quality == "good" {
			continue
		}
		count++
		if len(bad) == 20 {
			continue
		}
		name := at(reading, "label")
		if name == nil {
			name = at(reading, "key")
		}
		if name == nil {
			name = "parameter"
		}
		if quality == nil {
			quality = "unknown"
		}
		named, err := interpolated(name)
		if err != nil {
			return nil, err
		}
		said, err := interpolated(quality)
		if err != nil {
			return nil, err
		}
		line := named + " is " + said
		if diagnostic := at(reading, "diagnostic"); diagnostic != nil && diagnostic != "" {
			text, err := interpolated(diagnostic)
			if err != nil {
				return nil, err
			}
			line += " (" + text + ")"
		}
		bad = append(bad, line)
	}
	if count == 0 {
		return check("reading_quality", "ok", "All "+strconv.Itoa(len(readings))+" parameters have good current readings."), nil
	}

	return check("reading_quality", "problem", strconv.Itoa(count)+" of "+strconv.Itoa(len(readings))+" parameters are not good: "+strings.Join(bad, "; ")+"."), nil
}

// interpolated is a value as PHP writes it into a string; an array there is an error
// (PHP warns, and the application turns the warning into one).
func interpolated(value php.Value) (string, error) {
	switch value.(type) {
	case *php.Object, php.List:
		return "", errors.New("Array to string conversion")
	}

	return rules.String(value), nil
}

// storedArray is a json column as the `array` cast reads it: empty where it is no array.
func storedArray(text string) *php.Object {
	if decoded, isJSON := php.Decode([]byte(text)); isJSON {
		if array, isArray := php.ObjectOf(decoded); isArray {
			return array
		}
	}

	return php.NewObject()
}
