package integrations

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// The latest telemetry an application reads (spec 030): the runtime holds the readings;
// these ask it for granted devices and pass on the fields of each reading the contract
// names (TelemetryController).

// readingFields are the fields of a retained reading the latest reads pass on
// (`telemetry-latest.v1`).
var readingFields = []string{
	"parameter_uuid", "key", "label", "data_type", "unit", "value", "quality",
	"observed_at", "received_at", "last_valid_received_at", "timestamp_source", "historical",
}

type telemetryDevice struct {
	UUID                         string
	Presence                     string
	LastSeenAt, RuntimeSeenAt    *time.Time
	AppliedConfigurationUUID     *string
	LastAppliedConfigurationUUID *string
}

const telemetryColumns = `select d.uuid::text as uuid, d.presence, d.last_seen_at, d.runtime_seen_at,
	d.applied_configuration_uuid::text as applied_configuration_uuid, d.last_applied_configuration_uuid::text as last_applied_configuration_uuid`

// configuration is the one the device runs, or last ran.
func (d telemetryDevice) configuration() *string {
	if d.AppliedConfigurationUUID != nil {
		return d.AppliedConfigurationUUID
	}

	return d.LastAppliedConfigurationUUID
}

// grantedTelemetryDevice is TelemetryController::device: the granted device by UUID, or
// the 404 firstOrFail gives.
func grantedTelemetryDevice(r *web.Request, application *Application) (*telemetryDevice, *web.Response) {
	granted, args := grant(application)
	found, err := db.Select[telemetryDevice](r.Context(), telemetryColumns+` from public.devices d where `+granted+` and d.uuid = ? limit 1`,
		append(args, r.PathValue("uuid"))...)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(found) == 0 {
		return nil, api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"].")
	}

	return &found[0], nil
}

// TelemetryLatest answers `GET .../devices/{uuid}/telemetry/latest`: the latest reading
// of each parameter, for the configuration the device runs or last ran.
func TelemetryLatest(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	device, refused := grantedTelemetryDevice(r, application)
	if refused != nil {
		return refused
	}
	organization := organizationUUID(r)
	configuration := device.configuration()
	result, refused, err := runtime.Get(ctx, "/internal/measurements/latest", []runtime.Param{
		{Name: "organization_uuid", Value: &organization}, {Name: "device_uuid", Value: &device.UUID}, {Name: "configuration_uuid", Value: configuration},
	})
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	readings, failed := readingsOf(field(result, "data"))
	if failed != nil {
		return web.Fail(failed)
	}
	answer := php.NewObject()
	answer.Set("schema_version", "telemetry-latest.v1")
	answer.Set("device_uuid", device.UUID)
	answer.Set("configuration_uuid", orElse(field(result, "configuration_uuid"), textOrNull(configuration)))
	answer.Set("presence", orElse(field(result, "presence"), "unknown"))
	answer.Set("data", readings)

	return runtime.JSON(answer)
}

// TelemetryLatestBatch answers `POST .../telemetry/latest/query`: the latest values of up
// to 100 granted devices from one runtime request, each with the device read's presence
// and last-seen time. A device outside the grant refuses the whole request.
func TelemetryLatestBatch(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"device_uuids", "required|array|min:1|max:100"}, {"device_uuids.*", "uuid|distinct"}}); invalid.Any() {
		return invalid.Response()
	}
	sent, _ := fields.Get("device_uuids")
	var uuids []string
	switch sent := sent.(type) {
	case php.List:
		for _, uuid := range sent {
			uuids = append(uuids, uuid.(string))
		}
	case *php.Object:
		for _, key := range sent.Keys {
			uuids = append(uuids, sent.Values[key].(string))
		}
	}
	granted, args := grant(application)
	marks := strings.TrimSuffix(strings.Repeat("?::uuid, ", len(uuids)), ", ")
	for _, uuid := range uuids {
		args = append(args, uuid)
	}
	found, err := db.Select[telemetryDevice](ctx, telemetryColumns+` from public.devices d where `+granted+` and d.uuid in (`+marks+`)`, args...)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) != len(uuids) {
		return api.Message(http.StatusNotFound, "")
	}
	byUUID := map[string]telemetryDevice{}
	for _, device := range found {
		byUUID[device.UUID] = device
	}
	organization, devices := organizationUUID(r), strings.Join(uuids, ",")
	result, refused, err := runtime.Get(ctx, "/internal/measurements/latest-batch", []runtime.Param{
		{Name: "organization_uuid", Value: &organization}, {Name: "devices", Value: &devices},
	})
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	now := date.Now(ctx)
	data := php.List{}
	for _, uuid := range uuids {
		// `$devices[$uuid]`: the keys are the stored UUIDs, in lower case, so a UUID sent
		// in capitals is found by the query and then missed here, and PHP fails.
		device, known := byUUID[uuid]
		if !known {
			return web.Fail(errUnmatchedUUID)
		}
		entry := field(field(result, "data"), uuid)
		readings, failed := readingsOf(field(entry, "data"))
		if failed != nil {
			return web.Fail(failed)
		}
		item := php.NewObject()
		item.Set("device_uuid", uuid)
		item.Set("configuration_uuid", orElse(field(entry, "configuration_uuid"), textOrNull(device.configuration())))
		item.Set("presence", presenceOf(device.Presence, device.RuntimeSeenAt, now))
		item.Set("last_seen_at", stamp(device.LastSeenAt))
		item.Set("readings", readings)
		data = append(data, item)
	}
	answer := php.NewObject()
	answer.Set("schema_version", "telemetry-latest-batch.v1")
	answer.Set("data", data)

	return runtime.JSON(answer)
}

const (
	errUnmatchedUUID  = eventError("a device UUID sent in another case is not a key of the devices found")
	errReadingNotList = eventError("the runtime's readings are not a list")
	errReadingNotKept = eventError("a reading the runtime gave is not an array")
)

// readingsOf is `array_map(fn (array $reading) => Arr::only($reading, READING_FIELDS),
// $readings ?? [])`: keys are kept, as array_map keeps them, and a reading that is not
// an array fails as PHP's type check does.
func readingsOf(readings php.Value) (php.Value, error) {
	only := func(reading php.Value) (php.Value, error) {
		object, isObject := reading.(*php.Object)
		if !isObject {
			if _, isList := reading.(php.List); isList {
				return php.List{}, nil
			}

			return nil, errReadingNotKept
		}
		kept := php.NewObject()
		for _, key := range object.Keys {
			if slices.Contains(readingFields, key) {
				kept.Set(key, object.Values[key])
			}
		}

		return php.Array(kept), nil
	}
	switch readings := readings.(type) {
	case nil:
		return php.List{}, nil
	case php.List:
		out := make(php.List, 0, len(readings))
		for _, reading := range readings {
			kept, err := only(reading)
			if err != nil {
				return nil, err
			}
			out = append(out, kept)
		}

		return out, nil
	case *php.Object:
		out := php.NewObject()
		for _, key := range readings.Keys {
			kept, err := only(readings.Values[key])
			if err != nil {
				return nil, err
			}
			out.Set(key, kept)
		}

		return out, nil
	}

	return nil, errReadingNotList
}

// field is `$value[$key]` read with `??`: nothing where the value is no array or lacks
// the key.
func field(value php.Value, key string) php.Value {
	if object, isObject := value.(*php.Object); isObject {
		found, _ := object.Get(key)

		return found
	}

	return nil
}

// orElse is `$value ?? $otherwise`.
func orElse(value, otherwise php.Value) php.Value {
	if value == nil {
		return otherwise
	}

	return value
}

func textOrNull(value *string) php.Value {
	if value == nil {
		return nil
	}

	return *value
}

// presenceOf is DeviceView::presence: online without a runtime report in the last 20
// seconds is unknown.
func presenceOf(presence string, runtimeSeenAt *time.Time, now time.Time) string {
	if presence == "online" && (runtimeSeenAt == nil || runtimeSeenAt.Before(now.Add(-20*time.Second))) {
		return "unknown"
	}

	return presence
}

// organizationUUID is the organization the path names, which the token guard bound.
func organizationUUID(r *web.Request) string { return strings.ToLower(r.PathValue("organization")) }
