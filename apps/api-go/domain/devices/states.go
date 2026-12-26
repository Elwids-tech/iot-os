package devices

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// The states of up to 30 readings over one period, for a dashboard's board of machines
// (spec 051, ADR-077): which are running, since when, and what share of the time. What
// counts as running is said by the one who asks, because sensors differ.

const (
	// MaxStateReadings is how many readings a board has.
	MaxStateReadings = 30
	// stateSegments is how finely a board's strips are drawn; the totals are exact.
	stateSegments = 200

	stateRunning = "running"
	stateStopped = "stopped"
	stateUnknown = "unknown"
)

var statesRules = [][2]string{
	{"series", "required|array|min:1|max:" + strconv.Itoa(MaxStateReadings)},
	{"series.*", "array:device_uuid,parameter_uuid,running"},
	{"series.*.device_uuid", "required|uuid"},
	{"series.*.parameter_uuid", "required|uuid"},
	{"series.*.running", "sometimes|array|max:50"},
	{"series.*.running.*", "required|state_value"},
	{"period", "nullable|in:today,7d,month"},
	{"from", "required_without:period|date"},
	{"to", "required_without:period|date"},
}

// boardReading is one reading of a board: what was asked for, and its profile's words.
type boardReading struct {
	device, parameter string
	row               *row
	definition        *php.Object
	running           []php.Value
}

// MeasurementStates answers POST .../measurements/states. It changes nothing: it is a POST
// because up to 30 readings with their settings do not fit an address.
func MeasurementStates(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	result, refused, err := boardStates(r.Context(), in, input.JSON(r))
	switch {
	case errors.Is(err, errShape):
		r.Report(err)

		return api.Message(http.StatusServiceUnavailable, "The device runtime could not complete this request.")
	case err != nil:
		r.Report(err)

		return api.ServerError()
	case refused != nil:
		return refused
	}

	return runtime.JSON(pairs("data", result))
}

func boardStates(ctx context.Context, in *access.Context, fields *php.Object) (*php.Object, *web.Response, error) {
	if invalid := rules.Validate(fields, statesRules); invalid.Any() {
		return nil, invalid.Response(), nil
	}
	readings, err := boardReadings(ctx, in.OrganizationID, itemsOf(fields.Values["series"]))
	if err != nil {
		return nil, nil, err
	}
	timezone, err := boardTimezone(ctx, in.OrganizationID, readings)
	if err != nil {
		return nil, nil, err
	}
	now := date.Now(ctx)
	var from, to time.Time
	if period := rules.String(fields.Values["period"]); period != "" {
		zone, zoneErr := time.LoadLocation(timezone)
		if zoneErr != nil {
			return nil, nil, zoneErr
		}
		from, to = calendarPeriod(period, now.In(zone))
	} else {
		from, _ = rules.ParseTime(rules.String(fields.Values["from"]))
		to, _ = rules.ParseTime(rules.String(fields.Values["to"]))
	}
	if !to.After(from) {
		return nil, api.Refused("to", "The period must end after it starts."), nil
	}
	runs, live, until, refused, err := askRuns(ctx, in, readings, from, to)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	counts, series := map[string]int{}, php.List{}
	for i, reading := range readings {
		one, state := reading.answer(runs[i])
		counts[state]++
		series = append(series, one)
	}

	return pairs("from", jsonTime(from), "to", jsonTime(to), "until", jsonTime(until), "live", live, "timezone", timezone,
		"running", php.Int(int64(counts[stateRunning])), "reporting", php.Int(int64(counts[stateRunning]+counts[stateStopped])), "not_reporting", php.Int(int64(counts[stateUnknown])),
		"series", series), nil, nil
}

// calendarPeriod is a period of the calendar around now, in now's zone, to its end.
func calendarPeriod(period string, now time.Time) (from, to time.Time) {
	year, month, day := now.Date()
	switch period {
	case "month":
		return time.Date(year, month, 1, 0, 0, 0, 0, now.Location()), time.Date(year, month+1, 1, 0, 0, 0, 0, now.Location())
	case "7d":
		return time.Date(year, month, day-6, 0, 0, 0, 0, now.Location()), time.Date(year, month, day+1, 0, 0, 0, 0, now.Location())
	}

	return time.Date(year, month, day, 0, 0, 0, 0, now.Location()), time.Date(year, month, day+1, 0, 0, 0, 0, now.Location())
}

// boardReadings reads the organization's devices among those asked for, and each reading's
// definition in the profile its device runs, or last ran. One that is not there any more
// stays on the board without a state, so that the others can be read.
func boardReadings(ctx context.Context, organization int64, asked php.List) ([]*boardReading, error) {
	var uuids []string
	readings := make([]*boardReading, 0, len(asked))
	for _, item := range asked {
		one := &boardReading{device: strings.ToLower(rules.String(field(item, "device_uuid"))), parameter: strings.ToLower(rules.String(field(item, "parameter_uuid")))}
		if given := field(item, "running"); given != nil {
			one.running = itemsOf(given)
		}
		readings, uuids = append(readings, one), append(uuids, one.device)
	}
	devices, err := db.Select[row](ctx, `select `+columns+` from public.devices d where d.organization_id = ? and d.uuid = any(?::uuid[])`, organization, uuids)
	if err != nil {
		return nil, err
	}
	definitions, err := db.Select[struct {
		DeviceID   int64
		Definition *string
	}](ctx, `select c.device_id, c.definition::text as definition from public.devices d
		join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid) and c.device_id = d.id
		where d.organization_id = ? and d.uuid = any(?::uuid[])`, organization, uuids)
	if err != nil {
		return nil, err
	}
	for _, one := range readings {
		at := slices.IndexFunc(devices, func(device row) bool { return device.UUID == one.device })
		if at < 0 {
			continue
		}
		one.row = &devices[at]
		for _, configuration := range definitions {
			if configuration.DeviceID == one.row.ID {
				one.definition = profileParameter(configuration.Definition, one.parameter)
			}
		}
		if one.definition == nil {
			continue
		}
		if kind := field(one.definition, "data_type"); kind != "boolean" && kind != "enum" {
			one.definition = nil
		}
		if one.running == nil && one.definition != nil {
			one.running = usualRunning(one.definition)
		}
	}

	return readings, nil
}

// usualRunning is what counts as running when nothing is said of it: on, or the states the
// profile calls good.
func usualRunning(definition *php.Object) []php.Value {
	if field(definition, "data_type") == "boolean" {
		return []php.Value{true}
	}
	found := []php.Value{}
	for _, state := range itemsOf(field(field(definition, "display"), "states")) {
		if field(state, "tone") == "good" {
			found = append(found, field(state, "value"))
		}
	}

	return found
}

// boardTimezone is the zone a board's days are cut in: its first device's.
func boardTimezone(ctx context.Context, organization int64, readings []*boardReading) (string, error) {
	for _, one := range readings {
		if one.row != nil {
			return reportingTimezone(ctx, *one.row)
		}
	}

	return reportingTimezone(ctx, row{OrganizationID: organization})
}

// askRuns asks the runtime once for every reading there is. runs has nil where there is none.
func askRuns(ctx context.Context, in *access.Context, readings []*boardReading, from, to time.Time) (runs []php.Value, live bool, until time.Time, refused *web.Response, err error) {
	runs, until = make([]php.Value, len(readings)), earlier(to, date.Now(ctx))
	live = !to.Before(date.Now(ctx).Add(-time.Minute))
	asked, places := php.List{}, []int{}
	for i, one := range readings {
		if one.definition == nil {
			continue
		}
		var seen php.Value
		if one.row.LastSeenAt != nil {
			seen = jsonTime(*one.row.LastSeenAt)
		}
		asked, places = append(asked, pairs("device_uuid", one.device, "parameter_uuid", one.parameter, "seen_at", seen)), append(places, i)
	}
	if len(asked) == 0 {
		return runs, live, until, nil, nil
	}
	days, err := effectiveRetentionDays(ctx, in.OrganizationID)
	if err != nil {
		return nil, false, until, nil, err
	}
	answer, refused, err := runtime.PostWithin(ctx, runtime.RangeTimeout, "/internal/measurements/states", pairs("organization_uuid", in.OrganizationUUID,
		"from", jsonTime(from), "to", jsonTime(to), "retention_days", php.Int(int64(days)), "max_points", php.Int(stateSegments), "series", asked))
	if err != nil || refused != nil {
		return nil, false, until, refused, err
	}
	data := field(answer, "data")
	found := itemsOf(field(data, "series"))
	at, isTime := rules.ParseTime(rules.String(field(data, "to")))
	if len(found) != len(asked) || !isTime {
		return nil, false, until, nil, errShape
	}
	for i, place := range places {
		runs[place] = found[i]
	}

	return runs, field(data, "live") == true, at, nil, nil
}

// stateOf is what a reported value counts as.
func (b *boardReading) stateOf(value php.Value) string {
	boolean := field(b.definition, "data_type") == "boolean"
	for _, one := range b.running {
		if boolean && truth(one) == truth(value) || !boolean && rules.String(one) == rules.String(value) {
			return stateRunning
		}
	}

	return stateStopped
}

// truth is a boolean reading as devices write it: true, 1, "1" or "true".
func truth(value php.Value) bool {
	if on, isBool := value.(bool); isBool {
		return on
	}

	return slices.Contains([]string{"1", "true"}, strings.ToLower(rules.String(value)))
}

// answer is a reading on the board and the state it is in.
func (b *boardReading) answer(run php.Value) (*php.Object, string) {
	device, parameter := pairs("uuid", b.device, "name", nil), pairs("uuid", b.parameter, "name", nil, "data_type", nil, "states", php.List{})
	if b.row != nil {
		device.Set("name", b.row.Name)
	}
	state := stateUnknown
	if b.definition != nil {
		parameter.Set("name", valueOr(field(b.definition, "label"), field(b.definition, "key")))
		parameter.Set("data_type", field(b.definition, "data_type"))
		states := php.List{}
		for _, one := range itemsOf(field(field(b.definition, "display"), "states")) {
			states = append(states, pairs("value", field(one, "value"), "label", field(one, "label"), "tone", field(one, "tone")))
		}
		parameter.Set("states", states)
	}
	held := map[string]float64{}
	for _, one := range itemsOf(field(run, "durations")) {
		spent, _ := rules.Numeric(field(one, "duration_ms"))
		held[b.stateIn(one)] += spent
	}
	timeline := php.List{}
	for _, one := range itemsOf(field(run, "timeline")) {
		timeline = append(timeline, pairs("from", field(one, "from"), "to", field(one, "to"), "state", b.stateIn(one), "value", valueIn(one)))
	}
	if field(run, "known") == true {
		state = b.stateOf(field(run, "value"))
	}
	// The time without data is left out of the share: it was neither.
	var share php.Value
	if known := held[stateRunning] + held[stateStopped]; known > 0 {
		share = php.Float(round(held[stateRunning]/known*100, 1))
	}

	return pairs("device", device, "parameter", parameter, "available", b.definition != nil, "presence", valueOr(field(run, "presence"), "unknown"),
		"state", state, "value", field(run, "value"), "since", field(run, "since"), "since_exact", field(run, "since_exact") == true, "last_reading_at", field(run, "last_at"),
		"running_ms", php.Int(int64(held[stateRunning])), "stopped_ms", php.Int(int64(held[stateStopped])), "unknown_ms", php.Int(int64(held[stateUnknown])), "running_percent", share,
		"timeline", timeline, "sampled", field(run, "sampled") == true), state
}

func (b *boardReading) stateIn(part php.Value) string {
	if field(part, "known") != true {
		return stateUnknown
	}

	return b.stateOf(field(part, "value"))
}

func valueIn(part php.Value) php.Value {
	if field(part, "known") != true {
		return nil
	}

	return field(part, "value")
}
