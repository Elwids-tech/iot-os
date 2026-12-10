package devices

import (
	"context"
	"errors"
	"math"
	"slices"
	"sort"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// A device's measurements over a range (spec 041, Part 12g): the portal's history at
// observed time, stored records, a state parameter's durations and transitions and a
// counter's increase per calendar bucket (DeviceController and DeviceReadings), read
// for a moved device across its moves and joined as JoinedReadings joins them.

// errShape is a runtime answer PHP cannot read where it reads it: a failure there.
var errShape = errors.New("the runtime's measurements answer lacks what DeviceReadings reads")

// measuredDevice loads the bound device, after the person may view it, as each read does.
func measuredDevice(r *web.Request) (*row, *web.Response) {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return nil, refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return nil, refused
	}
	found, err := db.Select[row](r.Context(), `select `+columns+` from public.devices d where d.id = ?`, in.Device.ID)
	if err != nil || len(found) == 0 {
		r.Report(err)

		return nil, api.ServerError()
	}

	return &found[0], nil
}

// measurementValues validates a read's query, the rules in the controller's order, and
// returns the validated values in that order.
func measurementValues(r *web.Request, rulesOf [][2]string) (Query, *php.Object, *web.Response) {
	query, fields := api.Query(r), php.NewObject()
	for _, rule := range rulesOf {
		if value, sent := query[rule[0]]; sent {
			fields.Set(rule[0], rules.From(value))
		}
	}
	if invalid := rules.Validate(fields, rulesOf); invalid.Any() {
		return nil, nil, invalid.Response()
	}

	return valuesOf(fields, rulesOf), fields, nil
}

// valuesOf is a validated() array as a runtime query: the fields sent, in rule order.
func valuesOf(fields *php.Object, rulesOf [][2]string) Query {
	values := Query{}
	for _, rule := range rulesOf {
		if value, sent := fields.Get(rule[0]); sent && value != nil {
			values = values.With(rule[0], rules.String(value))
		}
	}

	return values
}

var (
	rangeRules   = [][2]string{{"from", "required|date"}, {"to", "required|date|after:from"}, {"parameter_uuid", "required|uuid"}}
	historyRules = append(slices.Clone(rangeRules), [2]string{"max_points", "sometimes|integer|min:10|max:1000"})
	recordRules  = append(slices.Clone(rangeRules), [2]string{"limit", "sometimes|integer|min:1|max:5000"},
		[2]string{"page_size", "sometimes|integer|min:1|max:100"}, [2]string{"cursor", "sometimes|string|max:512"})
	stateRules    = append(slices.Clone(rangeRules), [2]string{"max_points", "sometimes|integer|min:10|max:500"})
	increaseRules = append(slices.Clone(rangeRules), [2]string{"bucket", "required|in:15m,1h,1d,1w,1mo,1y"}, [2]string{"timezone", "sometimes|timezone"})
)

// rangeOf is the validated range.
func rangeOf(values Query) (time.Time, time.Time) {
	fromText, _ := values.Get("from")
	toText, _ := values.Get("to")
	from, _ := rules.ParseTime(fromText)
	to, _ := rules.ParseTime(toText)

	return from, to
}

func readingDevice(device *row) ReadingDevice {
	return ReadingDevice{ID: device.ID, OrganizationID: device.OrganizationID, UUID: device.UUID}
}

// answered is a read's result as the response: a refusal, a failure or the JSON.
func answered(r *web.Request, result php.Value, refused *web.Response, err error) *web.Response {
	switch {
	case err != nil:
		r.Report(err)

		return api.ServerError()
	case refused != nil:
		return refused
	}

	return runtime.JSON(result)
}

// MeasurementHistory answers GET .../devices/{device}/measurements/history.
func MeasurementHistory(r *web.Request) *web.Response {
	device, refused := measuredDevice(r)
	if refused != nil {
		return refused
	}
	values, _, refused := measurementValues(r, historyRules)
	if refused != nil {
		return refused
	}
	result, refused, err := observedHistory(r.Context(), access.In(r.Context()).OrganizationUUID, *device, values)

	return answered(r, result, refused, err)
}

// MeasurementRecords answers GET .../devices/{device}/measurements/records.
func MeasurementRecords(r *web.Request) *web.Response {
	device, refused := measuredDevice(r)
	if refused != nil {
		return refused
	}
	values, fields, refused := measurementValues(r, recordRules)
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
	from, to := rangeOf(values)
	ctx := r.Context()
	result, refused, err := ReadRecords(ctx, access.In(ctx).OrganizationUUID, device.OrganizationID, readingDevice(device), values, from, to, limit, pageSize)
	if err == nil && refused == nil {
		// DeviceReadings::forOwner: a hosted device's own records lose the pipe owner's
		// adapter revision; the earlier parts' have none.
		shown, viewErr := views(ctx, access.In(ctx), []row{*device})
		if viewErr != nil {
			err = viewErr
		} else if pipe := shown[0].Pipe; pipe != nil && pipe.Hosted {
			result, _ = withoutAdapterRevision(result).(*php.Object)
		}
	}

	return answered(r, result, refused, err)
}

// MeasurementStateHistory answers GET .../devices/{device}/measurements/state-history.
func MeasurementStateHistory(r *web.Request) *web.Response {
	device, refused := measuredDevice(r)
	if refused != nil {
		return refused
	}
	values, fields, refused := measurementValues(r, stateRules)
	if refused != nil {
		return refused
	}
	maxPoints := int64(500)
	if value, sent := fields.Get("max_points"); sent {
		maxPoints = rules.Whole(value)
	}
	values = values.With("max_points", strconv.FormatInt(maxPoints, 10))
	result, refused, err := stateHistory(r.Context(), access.In(r.Context()).OrganizationUUID, *device, values)

	return answered(r, result, refused, err)
}

// MeasurementIncrease answers GET .../devices/{device}/measurements/increase.
func MeasurementIncrease(r *web.Request) *web.Response {
	device, refused := measuredDevice(r)
	if refused != nil {
		return refused
	}
	values, _, refused := measurementValues(r, increaseRules)
	if refused != nil {
		return refused
	}
	result, refused, err := counterIncrease(r.Context(), access.In(r.Context()).OrganizationUUID, *device, values)

	return answered(r, result, refused, err)
}

// observedHistory is DeviceReadings::history at observed time, joining configuration
// revisions and, for a moved device, the series of its earlier parts.
func observedHistory(ctx context.Context, organizationUUID string, device row, values Query) (*php.Object, *web.Response, error) {
	days, err := effectiveRetentionDays(ctx, device.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	observed := func(query Query) Query { return query.With("time_basis", "observed").With("merge_configurations", "1") }
	query := observed(values).With("organization_uuid", organizationUUID).With("device_uuid", device.UUID).With("retention_days", strconv.Itoa(days))
	parameter, _ := values.Get("parameter_uuid")
	from, to := rangeOf(values)
	parts, err := earlierParts(ctx, readingDevice(&device), parameter, from, to)
	if err != nil {
		return nil, nil, err
	}
	ask := func(query Query) (php.Value, *web.Response, error) {
		return runtime.GetWithin(ctx, runtime.RangeTimeout, "/internal/measurements/history", query)
	}
	if len(parts) == 0 {
		own, refused, err := ask(query)
		if err != nil || refused != nil {
			return nil, refused, err
		}
		series, err := markedSeries(field(own, "data"), recordedSelf)
		if err != nil {
			return nil, nil, err
		}

		return withKey(own, "data", series), nil, nil
	}
	maxPoints := 500
	if text, sent := values.Get("max_points"); sent {
		maxPoints = int(rules.Whole(text))
	}
	// One bucket width for every answer, so their buckets meet at the same edges.
	width := bucketSeconds(date.Now(ctx), parts, from, to, maxPoints, days)
	own, refused, err := ask(query.With("bucket_seconds", strconv.Itoa(width)))
	if err != nil || refused != nil {
		return nil, refused, err
	}
	var earlierSeries []php.List
	earliestFrom := field(own, "from")
	var answers []php.Value
	for _, part := range parts {
		answer, refused, err := ask(observed(part.query(values, to)).With("bucket_seconds", strconv.Itoa(width)))
		if err != nil || refused != nil {
			return nil, refused, err
		}
		answers = append(answers, answer)
	}
	for i, part := range parts {
		marked, err := markedSeries(field(answers[i], "data"), part.recordedIn)
		if err != nil {
			return nil, nil, err
		}
		earlierSeries = append(earlierSeries, marked)
	}
	ownSeries, err := markedSeries(field(own, "data"), recordedSelf)
	if err != nil {
		return nil, nil, err
	}
	series, err := joinedSeries(earlierSeries, ownSeries, width)
	if err != nil {
		return nil, nil, err
	}
	points := 0
	for _, one := range series {
		points += len(itemsOf(field(one, "points")))
	}
	// The runtime's own limit, over every answer.
	if points > 2000 {
		return nil, api.Refused("runtime", "This range contains too many values or configuration changes. Choose a shorter range."), nil
	}
	for _, answer := range answers {
		earliestFrom = earliestOf(field(answer, "from"), earliestFrom)
	}
	answer := withKey(own, "from", earliestFrom)

	return withKey(answer, "data", series), nil, nil
}

// joinedSeries is JoinedReadings::series with merged configurations: a part's series of
// a data type and unit joins the later ones' of the same, the earliest part's first.
func joinedSeries(earlier []php.List, own php.List, width int) (php.List, error) {
	empty := true
	for _, part := range earlier {
		empty = empty && len(part) == 0
	}
	if empty {
		var all php.List
		for _, part := range earlier {
			all = append(all, part...)
		}

		return append(all, own...), nil
	}
	var keys []string
	joined := map[string]*php.Object{}
	for _, part := range append(slices.Clone(earlier), own) {
		for _, one := range part {
			series, _ := one.(*php.Object)
			key := rules.String(field(series, "data_type")) + ":" + rules.String(field(series, "unit"))
			before, seen := joined[key]
			if !seen {
				keys = append(keys, key)
				joined[key] = series

				continue
			}
			together, err := joinTwo(before, series, width)
			if err != nil {
				return nil, err
			}
			joined[key] = together
		}
	}
	out := php.List{}
	for _, key := range keys {
		out = append(out, joined[key])
	}

	return out, nil
}

// joinTwo is JoinedReadings::join: numbers recombine their buckets and find pauses
// again across both; anything else is put in time order, the earlier's first at a tie.
func joinTwo(earlierSeries, later *php.Object, width int) (*php.Object, error) {
	points := append(slices.Clone(itemsOf(field(earlierSeries, "points"))), itemsOf(field(later, "points"))...)
	dataType := field(later, "data_type")
	if dataType == "number" || dataType == "integer" {
		var times []int64
		buckets := map[int64]php.Value{}
		for _, point := range points {
			// The runtime's pause markers are placed again below, across both.
			if count, isInt := field(point, "count").(php.Int); field(point, "count") == nil || (isInt && count == 0) {
				continue
			}
			at, err := milliseconds(field(point, "at"))
			if err != nil {
				return nil, err
			}
			if existing, seen := buckets[at]; seen {
				buckets[at] = combine(existing, point)

				continue
			}
			times = append(times, at)
			buckets[at] = point
		}
		slices.Sort(times)
		ordered := make(php.List, 0, len(times))
		for _, at := range times {
			ordered = append(ordered, buckets[at])
		}
		var err error
		if points, err = withGaps(ordered, width); err != nil {
			return nil, err
		}
	} else {
		at := make([]int64, len(points))
		for i, point := range points {
			var err error
			if at[i], err = milliseconds(field(point, "at")); err != nil {
				return nil, err
			}
		}
		order := make([]int, len(points))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(a, b int) bool { return at[order[a]] < at[order[b]] })
		sorted := make(php.List, len(points))
		for i, from := range order {
			sorted[i] = points[from]
		}
		points = sorted
	}
	spans := append(slices.Clone(itemsOf(field(earlierSeries, "configurations"))), itemsOf(field(later, "configurations"))...)
	out := withKey(later, "points", points)
	if len(spans) > 0 {
		out.Set("configurations", spans)
	}

	return out, nil
}

// combine is JoinedReadings::combine: one bucket from two that start together, its
// average weighted by their counts.
func combine(a, b php.Value) php.Value {
	count := phpAdd(field(a, "count"), field(b, "count"))
	var value php.Value
	if _, aNumeric := rules.Numeric(field(a, "value")); aNumeric {
		if _, bNumeric := rules.Numeric(field(b, "value")); bNumeric {
			value = phpDivide(phpAdd(phpMultiply(field(a, "value"), field(a, "count")), phpMultiply(field(b, "value"), field(b, "count"))), count)
		}
	}
	if value == nil {
		value = valueOr(field(b, "value"), field(a, "value"))
	}
	out := php.NewObject()
	out.Set("at", field(b, "at"))
	out.Set("value", value)
	if low := extreme(field(a, "min"), field(b, "min"), true); low != nil {
		out.Set("min", low)
	}
	if high := extreme(field(a, "max"), field(b, "max"), false); high != nil {
		out.Set("max", high)
	}
	out.Set("count", count)
	out.Set("recorded_in", either(a, b))

	return out
}

// extreme is min() or max() of the values that are not null, or null for none.
func extreme(a, b php.Value, lowest bool) php.Value {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	x, _ := rules.Numeric(a)
	y, _ := rules.Numeric(b)
	if (lowest && y < x) || (!lowest && y > x) {
		return b
	}

	return a
}

// either is JoinedReadings::either: `source` when either reading was recorded there.
func either(a, b php.Value) string {
	if field(a, "recorded_in") == recordedSource || field(b, "recorded_in") == recordedSource {
		return recordedSource
	}

	return recordedSelf
}

// withGaps is JoinedReadings::withGaps, the runtime's rule for pauses: a valueless point
// where the series stops for longer than three times its usual spacing and a bucket.
func withGaps(points php.List, width int) (php.List, error) {
	if len(points) < 2 {
		return points, nil
	}
	times := make([]int64, len(points))
	for i, point := range points {
		var err error
		if times[i], err = milliseconds(field(point, "at")); err != nil {
			return nil, err
		}
	}
	spacing := make([]int64, 0, len(times)-1)
	for i := 1; i < len(times); i++ {
		spacing = append(spacing, times[i]-times[i-1])
	}
	slices.Sort(spacing)
	limit := max(int64(width)*1000, 3*spacing[len(spacing)/2])
	out := php.List{}
	for i, point := range points {
		if i > 0 && limit < times[i]-times[i-1] {
			gap := php.NewObject()
			gap.Set("at", time.UnixMilli(times[i-1]+int64(width)*1000).UTC().Format("2006-01-02T15:04:05Z"))
			gap.Set("value", nil)
			gap.Set("count", php.Int(0))
			gap.Set("recorded_in", field(points[i-1], "recorded_in"))
			out = append(out, gap)
		}
		out = append(out, point)
	}

	return out, nil
}

// profileParameter is the first parameter of a configuration's profile with the uuid
// (`collect($profile['parameters'])->firstWhere('uuid', ...)`), or nil.
func profileParameter(definition *string, parameter string) *php.Object {
	decoded, _ := php.Decode([]byte(deref(definition)))
	profile := field(decoded, "profile_canonical_json")
	if text, isText := profile.(string); isText {
		profile, _ = php.Decode([]byte(text))
	}
	switch profile.(type) {
	case *php.Object, php.List:
	default:
		return nil
	}
	for _, candidate := range itemsOf(field(profile, "parameters")) {
		if object, isObject := candidate.(*php.Object); isObject {
			if uuid, found := object.Get("uuid"); found && uuid != nil && rules.String(uuid) == parameter {
				return object
			}
		}
	}

	return nil
}

// configurationDefinitions are the device's configurations' definitions, newest first.
func configurationDefinitions(ctx context.Context, device int64) ([]*string, error) {
	return db.Select[*string](ctx, `select definition::text from public.device_configurations where device_id = ? order by id desc`, device)
}

// supportsStateHistory is DeviceReadings::supportsStateHistory: some configuration names
// the parameter as a boolean, an enum or a colour.
func supportsStateHistory(ctx context.Context, device int64, parameter string) (bool, error) {
	definitions, err := configurationDefinitions(ctx, device)
	if err != nil {
		return false, err
	}
	for _, definition := range definitions {
		found := profileParameter(definition, parameter)
		if found == nil {
			continue
		}
		dataType := field(found, "data_type")
		if dataType == "boolean" || dataType == "enum" {
			return true, nil
		}
		if dataType == "string" && (field(found, "format") == "hex_color" || field(field(found, "display"), "widget") == "color") {
			return true, nil
		}
	}

	return false, nil
}

// stateHistory is DeviceReadings::stateHistory: durations and transitions; a moved
// device's ranges are shared out by the time each covers and the durations summed.
func stateHistory(ctx context.Context, organizationUUID string, device row, values Query) (*php.Object, *web.Response, error) {
	parameter, _ := values.Get("parameter_uuid")
	supported, err := supportsStateHistory(ctx, device.ID, parameter)
	if err != nil {
		return nil, nil, err
	}
	if !supported {
		return nil, api.Refused("parameter_uuid", "Choose a boolean, enum, or colour-compatible string parameter from a device configuration."), nil
	}
	days, err := effectiveRetentionDays(ctx, device.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	query := values.With("organization_uuid", organizationUUID).With("device_uuid", device.UUID).With("retention_days", strconv.Itoa(days))
	from, to := rangeOf(values)
	parts, err := earlierParts(ctx, readingDevice(&device), parameter, from, to)
	if err != nil {
		return nil, nil, err
	}
	ask := func(query Query) (*php.Object, *web.Response, error) {
		answer, refused, err := runtime.GetWithin(ctx, runtime.RangeTimeout, "/internal/measurements/state-history", query)
		if err != nil || refused != nil {
			return nil, refused, err
		}
		data, isObject := field(answer, "data").(*php.Object)
		if !isObject {
			return nil, nil, errShape
		}

		return data, nil, nil
	}
	if len(parts) == 0 {
		own, refused, err := runtime.GetWithin(ctx, runtime.RangeTimeout, "/internal/measurements/state-history", query)
		if err != nil || refused != nil {
			return nil, refused, err
		}
		data, isObject := field(own, "data").(*php.Object)
		if !isObject {
			return nil, nil, errShape
		}
		timeline, err := mark(field(data, "timeline"), recordedSelf)
		if err != nil {
			return nil, nil, err
		}

		return withKey(own, "data", withKey(data, "timeline", timeline)), nil, nil
	}
	maxPoints, _ := values.Get("max_points")
	points := rules.Whole(maxPoints)
	now := date.Now(ctx)
	until := earlier(to, now)
	start := from
	type stateRange struct {
		part     *earlierPart
		from, to time.Time
	}
	var ranges []stateRange
	for i := range parts {
		windowFrom, windowTo, _ := parts[i].window(now, from, to)
		rangeFrom := later(windowFrom, start)
		if windowTo.After(rangeFrom) {
			ranges = append(ranges, stateRange{&parts[i], rangeFrom, windowTo})
		}
		start = later(start, parts[i].cutover)
	}
	if ownFrom := later(from, start); ownFrom.Before(until) {
		ranges = append(ranges, stateRange{nil, ownFrom, until})
	}
	total := 0.0
	for _, one := range ranges {
		total += float64(one.to.Sub(one.from).Microseconds()) / 1000
	}
	total = math.Max(1, total)
	var before []stateAnswer
	var own *php.Object
	for _, one := range ranges {
		share := points
		if len(ranges) != 1 {
			share = max(10, int64(math.Round(float64(points)*(float64(one.to.Sub(one.from).Microseconds())/1000)/total)))
		}
		asked := query
		if one.part != nil {
			asked = one.part.query(values, to)
		}
		asked = asked.With("from", jsonTime(one.from)).With("to", jsonTime(one.to)).With("max_points", strconv.FormatInt(share, 10))
		data, refused, err := ask(asked)
		if err != nil || refused != nil {
			return nil, refused, err
		}
		if one.part != nil {
			before = append(before, stateAnswer{one.part.recordedIn, data})
		} else {
			own = data
		}
	}
	joined, err := joinedStateHistory(before, own)
	if err != nil {
		return nil, nil, err
	}

	return pairs("data", joined), nil, nil
}

type stateAnswer struct {
	recordedIn string
	data       *php.Object
}

// joinedStateHistory is JoinedReadings::stateHistory: each part's timeline up to its
// cutover, then the device's own, with durations summed over every range.
func joinedStateHistory(earlierAnswers []stateAnswer, own *php.Object) (*php.Object, error) {
	if own != nil {
		earlierAnswers = append(earlierAnswers, stateAnswer{recordedSelf, own})
	}
	var parts []*php.Object
	for _, answer := range earlierAnswers {
		timeline, err := mark(field(answer.data, "timeline"), answer.recordedIn)
		if err != nil {
			return nil, err
		}
		parts = append(parts, withKey(answer.data, "timeline", timeline))
	}
	switch len(parts) {
	case 0:
		return nil, errShape
	case 1:
		return parts[0], nil
	}
	var total int64
	for _, part := range parts {
		to, err := milliseconds(field(part, "to"))
		if err != nil {
			return nil, err
		}
		from, err := milliseconds(field(part, "from"))
		if err != nil {
			return nil, err
		}
		total += to - from
	}
	var keys []string
	durations := map[string]*php.Object{}
	for _, part := range parts {
		for _, one := range itemsOf(field(part, "durations")) {
			duration, isObject := one.(*php.Object)
			if !isObject {
				return nil, errNotArray
			}
			known := field(duration, "known")
			if known == nil {
				known = false
			}
			key := string(php.Encode(php.List{field(duration, "value"), known, field(duration, "data_type")}))
			var sum php.Value = php.Int(0)
			if existing, seen := durations[key]; seen {
				sum = valueOr(field(existing, "duration_ms"), php.Int(0))
			} else {
				keys = append(keys, key)
			}
			sum = phpAdd(sum, field(duration, "duration_ms"))
			var percentage php.Value = php.Float(0)
			if total > 0 {
				percentage = phpMultiply(phpDivide(sum, php.Int(total)), php.Int(100))
			}
			summed := withKey(duration, "duration_ms", sum)
			summed.Set("percentage", percentage)
			durations[key] = summed
		}
	}
	sorted := make([]*php.Object, 0, len(keys))
	for _, key := range keys {
		sorted = append(sorted, durations[key])
	}
	sort.SliceStable(sorted, func(a, b int) bool {
		x, _ := rules.Numeric(field(sorted[a], "duration_ms"))
		y, _ := rules.Numeric(field(sorted[b], "duration_ms"))

		return x > y
	})
	listed := make(php.List, 0, len(sorted))
	for _, duration := range sorted {
		listed = append(listed, duration)
	}
	timeline := php.List{}
	sampled := false
	for _, part := range parts {
		timeline = append(timeline, itemsOf(field(part, "timeline"))...)
		sampled = sampled || rules.Truthy(field(part, "sampled"))
	}

	return pairs("from", field(parts[0], "from"), "to", field(parts[len(parts)-1], "to"), "durations", listed, "timeline", timeline, "sampled", sampled), nil
}

// counterSettings is DeviceReadings::counterParameter: the counter settings from the
// newest configuration that names the parameter as a counter, and whether one does.
func counterSettings(ctx context.Context, device int64, parameter string) (php.Value, bool, error) {
	definitions, err := configurationDefinitions(ctx, device)
	if err != nil {
		return nil, false, err
	}
	for _, definition := range definitions {
		found := profileParameter(definition, parameter)
		if found == nil || field(found, "kind") != "counter" {
			continue
		}
		if dataType := field(found, "data_type"); dataType != "integer" && dataType != "number" {
			continue
		}
		settings, _ := found.Get("counter")
		switch settings.(type) {
		case *php.Object, php.List:
			return settings, true, nil
		}

		return php.List{}, true, nil
	}

	return nil, false, nil
}

// counterIncrease is DeviceReadings::increase: a counter's increase per calendar bucket,
// cut in the given time zone or the device's reporting one.
func counterIncrease(ctx context.Context, organizationUUID string, device row, values Query) (*php.Object, *web.Response, error) {
	if _, given := values.Get("timezone"); !given {
		zone, err := reportingTimezone(ctx, device)
		if err != nil {
			return nil, nil, err
		}
		values = values.With("timezone", zone)
	}
	parameter, _ := values.Get("parameter_uuid")
	settings, counter, err := counterSettings(ctx, device.ID, parameter)
	if err != nil {
		return nil, nil, err
	}
	if !counter {
		return nil, api.Refused("parameter_uuid", "Choose a counter parameter from a device configuration."), nil
	}
	var rollover *string
	if value := field(settings, "rollover_at"); value != nil {
		text := rules.String(value)
		rollover = &text
	}
	days, err := effectiveRetentionDays(ctx, device.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	query := append(values.With("organization_uuid", organizationUUID).With("device_uuid", device.UUID),
		runtime.Param{Name: "rollover_at", Value: rollover}).With("retention_days", strconv.Itoa(days))
	ask := func(query Query) (php.Value, *web.Response, error) {
		return runtime.GetWithin(ctx, runtime.RangeTimeout, "/internal/measurements/increase", query)
	}
	own, refused, err := ask(query)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	ownData, isObject := field(own, "data").(*php.Object)
	if !isObject {
		return nil, nil, errShape
	}
	from, to := rangeOf(values)
	parts, err := earlierParts(ctx, readingDevice(&device), parameter, from, to)
	if err != nil {
		return nil, nil, err
	}
	if len(parts) == 0 {
		points, err := mark(field(ownData, "points"), recordedSelf)
		if err != nil {
			return nil, nil, err
		}

		return withKey(own, "data", withKey(ownData, "points", points)), nil, nil
	}
	// The copied profiles keep the counter's settings, so the predecessors roll over alike.
	var before []stateAnswer
	for _, part := range parts {
		answer, refused, err := ask(append(part.query(values, to), runtime.Param{Name: "rollover_at", Value: rollover}))
		if err != nil || refused != nil {
			return nil, refused, err
		}
		data, isObject := field(answer, "data").(*php.Object)
		if !isObject {
			return nil, nil, errShape
		}
		before = append(before, stateAnswer{part.recordedIn, data})
	}
	joined, refused, err := joinedIncrease(before, ownData)
	if err != nil || refused != nil {
		return nil, refused, err
	}

	return pairs("data", joined), nil, nil
}

// joinedIncrease is JoinedReadings::increase: the calendar buckets of every answer,
// summed where they meet, and partial again only at the joined range's ends.
func joinedIncrease(earlierAnswers []stateAnswer, own *php.Object) (*php.Object, *web.Response, error) {
	answers := append(slices.Clone(earlierAnswers), stateAnswer{recordedSelf, own})
	units := map[string]bool{}
	for _, answer := range answers {
		if points := field(answer.data, "points"); points != nil && len(itemsOf(points)) > 0 {
			units[string(php.Encode(field(answer.data, "unit")))] = true
		}
	}
	if len(units) > 1 {
		return nil, api.Refused("runtime", "The counter’s unit changed in this range. Choose a range on one side of the change."), nil
	}
	from := field(own, "from")
	fromAt, err := milliseconds(from)
	if err != nil {
		return nil, nil, err
	}
	var times []int64
	buckets := map[int64]*php.Object{}
	for _, answer := range answers {
		answerFrom, err := milliseconds(field(answer.data, "from"))
		if err != nil {
			return nil, nil, err
		}
		if answerFrom < fromAt {
			from, fromAt = field(answer.data, "from"), answerFrom
		}
		marked, err := mark(field(answer.data, "points"), answer.recordedIn)
		if err != nil {
			return nil, nil, err
		}
		for _, one := range marked {
			point := one.(*php.Object)
			at, err := milliseconds(field(point, "at"))
			if err != nil {
				return nil, nil, err
			}
			existing, seen := buckets[at]
			if !seen {
				times = append(times, at)
				buckets[at] = point

				continue
			}
			summed := withKey(existing, "increase", phpAdd(field(existing, "increase"), field(point, "increase")))
			summed.Set("samples", phpAdd(field(existing, "samples"), field(point, "samples")))
			summed.Set("resets", phpAdd(field(existing, "resets"), field(point, "resets")))
			summed.Set("recorded_in", either(existing, point))
			buckets[at] = summed
		}
	}
	slices.Sort(times)
	zoneName, _ := valueOr(field(own, "timezone"), "UTC").(string)
	zone, err := time.LoadLocation(zoneName)
	if err != nil {
		return nil, nil, err
	}
	toAt, err := milliseconds(field(own, "to"))
	if err != nil {
		return nil, nil, err
	}
	bucket := rules.String(field(own, "bucket"))
	points := php.List{}
	for _, at := range times {
		start := time.UnixMilli(at).In(zone)
		end := bucketEnd(start, bucket)
		points = append(points, withKey(buckets[at], "partial", at < fromAt || end.UnixMilli() > toAt))
	}
	unit := field(own, "unit")
	for i := len(earlierAnswers) - 1; i >= 0 && unit == nil; i-- {
		unit = field(earlierAnswers[i].data, "unit")
	}
	out := withKey(own, "from", from)
	out.Set("unit", unit)
	out.Set("points", points)

	return out, nil, nil
}

// bucketEnd is the start of the next calendar bucket, as the runtime's `BucketEnd`.
func bucketEnd(start time.Time, bucket string) time.Time {
	switch bucket {
	case "15m":
		return start.Add(15 * time.Minute)
	case "1h":
		return start.Add(time.Hour)
	case "1d":
		return start.AddDate(0, 0, 1)
	case "1w":
		return start.AddDate(0, 0, 7)
	case "1mo":
		// addMonthNoOverflow: the same day, or the next month's last.
		year, month, day := start.Date()
		last := time.Date(year, month+2, 0, 0, 0, 0, 0, start.Location()).Day()

		return time.Date(year, month+1, min(day, last), start.Hour(), start.Minute(), start.Second(), start.Nanosecond(), start.Location())
	}

	return start.AddDate(1, 0, 0)
}

// milliseconds is a time's Unix milliseconds, as CarbonImmutable::parse reads it.
func milliseconds(value php.Value) (int64, error) {
	text, isText := value.(string)
	if !isText {
		return 0, errShape
	}
	at, parsed := rules.ParseTime(text)
	if !parsed {
		return 0, errShape
	}

	return at.UnixMilli(), nil
}

// phpNumber is a value as PHP's arithmetic reads it: an integer or a float.
func phpNumber(value php.Value) php.Value {
	switch value := value.(type) {
	case php.Int, php.Float:
		return value
	case nil:
		return php.Int(0)
	case bool:
		if value {
			return php.Int(1)
		}

		return php.Int(0)
	case string:
		if whole, err := strconv.ParseInt(value, 10, 64); err == nil {
			return php.Int(whole)
		}
		number, _ := rules.Numeric(value)

		return php.Float(number)
	}

	return php.Int(0)
}

func phpFloat(value php.Value) float64 {
	switch value := value.(type) {
	case php.Int:
		return float64(value)
	case php.Float:
		return float64(value)
	}

	return 0
}

// phpAdd is PHP's `+` on two numbers: an integer when both are.
func phpAdd(a, b php.Value) php.Value {
	a, b = phpNumber(a), phpNumber(b)
	x, xInt := a.(php.Int)
	y, yInt := b.(php.Int)
	if xInt && yInt {
		return x + y
	}

	return php.Float(phpFloat(a) + phpFloat(b))
}

// phpMultiply is PHP's `*` on two numbers.
func phpMultiply(a, b php.Value) php.Value {
	a, b = phpNumber(a), phpNumber(b)
	x, xInt := a.(php.Int)
	y, yInt := b.(php.Int)
	if xInt && yInt {
		return x * y
	}

	return php.Float(phpFloat(a) * phpFloat(b))
}

// phpDivide is PHP's `/`: an integer when both are and it divides exactly.
func phpDivide(a, b php.Value) php.Value {
	a, b = phpNumber(a), phpNumber(b)
	x, xInt := a.(php.Int)
	y, yInt := b.(php.Int)
	if xInt && yInt && y != 0 && x%y == 0 {
		return x / y
	}

	return php.Float(phpFloat(a) / phpFloat(b))
}

// AgentMeasurements is the agent tool get_measurements (the PHP application's
// GetMeasurements): one parameter's history, a counter's increase or a state's
// durations over a range, as the portal reads them.
func AgentMeasurements(ctx context.Context, in *access.Context, arguments *php.Object) (*AgentResult, *AgentRefusal, error) {
	toolRules := [][2]string{
		{"device_uuid", "required|uuid"},
		{"parameter_uuid", "required|uuid"},
		{"from", "required|date"},
		{"to", "required|date|after:from"},
		{"kind", "nullable|in:history,increase,state"},
		{"max_points", "nullable|integer|min:10|max:500"},
		{"bucket", "required_if:kind,increase|nullable|in:15m,1h,1d,1w,1mo,1y"},
	}
	if invalid := rules.Validate(arguments, toolRules); invalid.Any() {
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
	window := Query{}.With("from", rules.String(arguments.Values["from"])).With("to", rules.String(arguments.Values["to"])).
		With("parameter_uuid", rules.String(arguments.Values["parameter_uuid"]))
	kind := "history"
	if given, _ := arguments.Get("kind"); given != nil {
		kind = rules.String(given)
	}
	maxPoints := "120"
	if given, _ := arguments.Get("max_points"); given != nil {
		maxPoints = strconv.FormatInt(rules.Whole(given), 10)
	}
	var result *php.Object
	var refused *web.Response
	switch kind {
	case "increase":
		bucket, _ := arguments.Get("bucket")
		result, refused, err = counterIncrease(ctx, in.OrganizationUUID, device, window.With("bucket", rules.String(bucket)))
	case "state":
		result, refused, err = stateHistory(ctx, in.OrganizationUUID, device, window.With("max_points", maxPoints))
	default:
		result, refused, err = observedHistory(ctx, in.OrganizationUUID, device, window.With("max_points", maxPoints))
	}
	if err != nil {
		return nil, nil, err
	}
	if refused != nil {
		return nil, readRefusal(refused), nil
	}
	timezone, err := reportingTimezone(ctx, device)
	if err != nil {
		return nil, nil, err
	}
	parameter, _ := arguments.Get("parameter_uuid")

	return &AgentResult{Data: pairs("kind", kind, "device_uuid", device.UUID, "parameter_uuid", parameter, "reporting_timezone", timezone, "result", result),
		Targets: []string{device.UUID}}, nil, nil
}

// readRefusal is a refused read as AgentTool::handle catches it: a validation failure's
// messages, or an HTTP refusal's status and message.
func readRefusal(refused *web.Response) *AgentRefusal {
	body, _ := php.Decode(refused.Body)
	if refused.Status == 422 {
		invalid := &api.Invalid{}
		if errs, isObject := field(body, "errors").(*php.Object); isObject {
			for _, name := range errs.Keys {
				for _, message := range itemsOf(errs.Values[name]) {
					invalid.Add(name, rules.String(message))
				}
			}
		}
		if invalid.Any() {
			return &AgentRefusal{Invalid: invalid}
		}
	}
	message, _ := field(body, "message").(string)

	return &AgentRefusal{Status: refused.Status, Message: message}
}
