package integrations

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/devices"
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

// windowRules are TelemetryController::window's: a parameter and a range of RFC 3339
// times with seconds, `to` after `from`.
var windowRules = [][2]string{
	{"parameter_uuid", "required|uuid"},
	{"from", `required|date|regex:/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(Z|[+-]\d{2}:\d{2})\n?$/`},
	{"to", `required|date|regex:/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(Z|[+-]\d{2}:\d{2})\n?$/|after:from`},
}

// telemetryWindow validates the window, then the rules of the read, as the controller
// asks for them one after the other, and returns the validated values in the order
// PHP's validated() lists them.
func telemetryWindow(r *web.Request, more [][2]string) (devices.Query, time.Time, time.Time, *php.Object, *web.Response) {
	query, fields := api.Query(r), php.NewObject()
	for _, name := range []string{"parameter_uuid", "from", "to", "limit", "page_size", "cursor", "max_points"} {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}
	if invalid := rules.Validate(fields, windowRules); invalid.Any() {
		return nil, time.Time{}, time.Time{}, nil, invalid.Response()
	}
	text := func(name string) string { value, _ := fields.Get(name); return rules.String(value) }
	from, _ := rules.ParseTime(text("from"))
	to, _ := rules.ParseTime(text("to"))
	if to.Sub(from) > 31*24*time.Hour {
		invalid := &api.Invalid{}
		invalid.Add("to", "Use a history window of at most 31 days.")

		return nil, time.Time{}, time.Time{}, nil, invalid.Response()
	}
	if invalid := rules.Validate(fields, more); invalid.Any() {
		return nil, time.Time{}, time.Time{}, nil, invalid.Response()
	}
	values := devices.Query{}
	for _, rule := range append(slices.Clone(windowRules), more...) {
		if value, sent := fields.Get(rule[0]); sent {
			values = values.With(rule[0], rules.String(value))
		}
	}

	return values, from, to, fields, nil
}

// readingOf is the device as reading its measurements knows it.
func readingOf(r *web.Request, application *Application, device *telemetryDevice) (devices.ReadingDevice, error) {
	found, err := db.Select[struct{ ID int64 }](r.Context(), `select id from public.devices where uuid = ?`, device.UUID)
	if err != nil || len(found) == 0 {
		return devices.ReadingDevice{}, err
	}

	return devices.ReadingDevice{ID: found[0].ID, OrganizationID: application.OrganizationID, UUID: device.UUID}, nil
}

// recordFields and metaFields are what the records read passes on
// (`telemetry-records.v1`).
var (
	recordFields = []string{"event_uuid", "configuration_uuid", "parameter_uuid", "received_at", "observed_at",
		"data_type", "unit", "value", "quality", "timestamp_source", "historical", "recorded_in"}
	metaFields   = []string{"from", "to", "limit", "page_size", "returned", "consumed", "next_cursor", "has_more", "limit_reached"}
	seriesFields = []string{"configuration_uuid", "unit", "data_type"}
	pointFields  = []string{"at", "value", "min", "max", "count", "recorded_in"}
)

// TelemetryRecords answers `GET .../devices/{uuid}/telemetry/records`: a parameter's
// stored readings in a window, newest first, a page at a time; a moved device's pages
// continue into the readings from before its move.
func TelemetryRecords(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	device, refused := grantedTelemetryDevice(r, application)
	if refused != nil {
		return refused
	}
	values, from, to, fields, refused := telemetryWindow(r, [][2]string{{"limit", "sometimes|integer|min:1|max:5000"}, {"page_size", "sometimes|integer|min:1|max:100"}, {"cursor", "sometimes|string|max:512"}})
	if refused != nil {
		return refused
	}
	limit, pageSize := 500, 50
	if value, sent := fields.Get("limit"); sent {
		limit = int(rules.Whole(value))
	}
	if value, sent := fields.Get("page_size"); sent {
		pageSize = int(rules.Whole(value))
	}
	reading, err := readingOf(r, application, device)
	if err != nil {
		return web.Fail(err)
	}
	result, refused, err := devices.ReadRecords(ctx, organizationUUID(r), application.OrganizationID, reading, values, from, to, limit, pageSize)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	data, _ := result.Get("data")
	meta, _ := result.Get("meta")
	if _, isArray := meta.(*php.Object); !isArray {
		if _, isList := meta.(php.List); !isList {
			return web.Fail(errReadingNotList)
		}
	}
	rows := php.List{}
	for _, row := range listOfValues(data) {
		kept, err := only(row, recordFields)
		if err != nil {
			return web.Fail(err)
		}
		rows = append(rows, kept)
	}
	keptMeta, err := only(meta, metaFields)
	if err != nil {
		return web.Fail(err)
	}
	parameter, _ := values.Get("parameter_uuid")
	answer := php.NewObject()
	answer.Set("schema_version", "telemetry-records.v1")
	answer.Set("device_uuid", device.UUID)
	answer.Set("parameter_uuid", parameter)
	answer.Set("data", rows)
	answer.Set("meta", keptMeta)

	return runtime.JSON(answer)
}

// TelemetryHistory answers `GET .../devices/{uuid}/telemetry/history`: a parameter's
// readings bucketed by receipt time, a series per configuration, a moved device's
// earlier parts first.
func TelemetryHistory(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	device, refused := grantedTelemetryDevice(r, application)
	if refused != nil {
		return refused
	}
	values, from, to, fields, refused := telemetryWindow(r, [][2]string{{"max_points", "sometimes|integer|min:10|max:1000"}})
	if refused != nil {
		return refused
	}
	maxPoints := 500
	if value, sent := fields.Get("max_points"); sent {
		maxPoints = int(rules.Whole(value))
	}
	values = values.With("max_points", strconv.Itoa(maxPoints))
	retention, err := devices.RetentionDays(ctx, application.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	reading, err := readingOf(r, application, device)
	if err != nil {
		return web.Fail(err)
	}
	result, refused, err := devices.ReadHistory(ctx, organizationUUID(r), application.OrganizationID, reading, values, from, to, maxPoints)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	series := php.List{}
	data, _ := result.Get("data")
	for _, one := range listOfValues(data) {
		kept, err := only(one, seriesFields)
		if err != nil {
			return web.Fail(err)
		}
		points := php.List{}
		for _, point := range listOfValues(field(one, "points")) {
			keptPoint, err := only(point, pointFields)
			if err != nil {
				return web.Fail(err)
			}
			points = append(points, keptPoint)
		}
		withPoints := php.NewObject()
		if object, isObject := kept.(*php.Object); isObject {
			for _, key := range object.Keys {
				withPoints.Set(key, object.Values[key])
			}
		}
		withPoints.Set("points", points)
		series = append(series, withPoints)
	}
	parameter, _ := values.Get("parameter_uuid")
	answer := php.NewObject()
	answer.Set("schema_version", "telemetry-history.v1")
	answer.Set("device_uuid", device.UUID)
	answer.Set("parameter_uuid", parameter)
	answer.Set("retention_days", php.Int(retention))
	answer.Set("from", field(result, "from"))
	answer.Set("to", field(result, "to"))
	answer.Set("data", series)

	return runtime.JSON(answer)
}

// only is Arr::only for an array: the named keys it has, in its order.
func only(value php.Value, keys []string) (php.Value, error) {
	switch value := value.(type) {
	case *php.Object:
		kept := php.NewObject()
		for _, key := range value.Keys {
			if slices.Contains(keys, key) {
				kept.Set(key, value.Values[key])
			}
		}

		return php.Array(kept), nil
	case php.List:
		return php.List{}, nil
	}

	return nil, errReadingNotKept
}

func listOfValues(value php.Value) php.List {
	switch value := value.(type) {
	case php.List:
		return value
	case *php.Object:
		out := make(php.List, 0, len(value.Keys))
		for _, key := range value.Keys {
			out = append(out, value.Values[key])
		}

		return out
	}

	return nil
}
