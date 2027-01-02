package devices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

// Comparing readings (spec 045 US4, contracts/runtime-summary.md): one to four readings
// over one period, or one reading over several, with every figure, difference and
// percentage calculated here, so neither the portal nor a model has to.

const (
	kindNumber  = "number"
	kindCounter = "counter"
	kindState   = "state"

	// lowCoverage is the share of a period below which a series is said to cover little
	// of it, and averagesApart how far two averages differ before the answer says so.
	lowCoverage   = 90.0
	averagesApart = 0.05
	// comparedBuckets is the most calendar buckets one series is compared in.
	comparedBuckets = 400
	// readAtOnce is how many series are read side by side. What the runtime is asked for
	// at one moment does not grow with the number of devices.
	readAtOnce = 4
)

var comparisonRules = [][2]string{
	{"series", "required|array|min:1|max:4"},
	{"series.*.device_uuid", "required|uuid"},
	{"series.*.parameter_uuid", "required|uuid"},
	{"series.*.from", "required|date"},
	{"series.*.to", "required|date"},
	{"limit", "nullable|numeric"},
	{"bucket", "nullable|in:1h,1d,1w,1mo,1y"},
}

// comparedSeries is one side of a comparison: what was asked for, and what was read.
type comparedSeries struct {
	device    row
	parameter string
	from, to  time.Time

	kind, name string
	unit       *string
	display    *php.Object
	timezone   string

	// startedAt and endedAt are the period read, inside what is kept and what has passed.
	startedAt, endedAt time.Time
	lastAt             *time.Time
	covered            float64
	numbers            *readingSummary
	buckets            []counterBucket
	durations          []stateTime
	timeline           []stateTime
	changes            *int
}

type summaryPart struct {
	Count   int64   `json:"count"`
	Sum     float64 `json:"sum"`
	HeldMS  int64   `json:"held_ms"`
	HeldSum float64 `json:"held_sum"`
}

func (p summaryPart) plus(other summaryPart) summaryPart {
	return summaryPart{p.Count + other.Count, p.Sum + other.Sum, p.HeldMS + other.HeldMS, p.HeldSum + other.HeldSum}
}

// readingSummary is the runtime's summary of a numeric reading.
type readingSummary struct {
	From    time.Time  `json:"from"`
	To      time.Time  `json:"to"`
	Unit    *string    `json:"unit"`
	FirstAt *time.Time `json:"first_at"`
	LastAt  *time.Time `json:"last_at"`
	Minimum *float64   `json:"min"`
	Maximum *float64   `json:"max"`
	summaryPart
	Limit *struct {
		Above     summaryPart `json:"above"`
		Below     summaryPart `json:"below"`
		CrossedUp int64       `json:"crossed_up"`
	} `json:"limit"`
}

type counterBucket struct {
	At       time.Time `json:"at"`
	Increase float64   `json:"increase"`
	Partial  bool      `json:"partial"`
}

// stateTime is how long a state held in all, or one stretch of it with its ends.
type stateTime struct {
	Value      any       `json:"value"`
	Known      bool      `json:"known"`
	DurationMS float64   `json:"duration_ms"`
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
}

// comparison is what is compared.
type comparison struct {
	series []*comparedSeries
	kind   string
	unit   *string
	limit  *float64
	bucket string
}

// compareRefusal is why a comparison was not made.
type compareRefusal struct {
	invalid  *api.Invalid
	notFound bool
	response *web.Response
}

func refusedComparison(field, message string) *compareRefusal {
	invalid := &api.Invalid{}
	invalid.Add(field, message)

	return &compareRefusal{invalid: invalid}
}

// MeasurementComparison answers POST .../measurements/comparison. It changes nothing: it
// is a POST because what it is asked is a document.
func MeasurementComparison(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	result, refusal, err := compareReadings(r.Context(), in, input.JSON(r))
	switch {
	case errors.Is(err, errShape):
		r.Report(err)

		return api.Message(http.StatusServiceUnavailable, "The device runtime could not complete this request.")
	case err != nil:
		r.Report(err)

		return api.ServerError()
	case refusal == nil:
		return runtime.JSON(pairs("data", result))
	case refusal.notFound:
		return api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"].")
	case refusal.response != nil:
		return refusal.response
	}

	return refusal.invalid.Response()
}

// AgentComparison is the agent tool compare_measurements.
func AgentComparison(ctx context.Context, in *access.Context, arguments *php.Object) (*AgentResult, *AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	result, refusal, err := compareReadings(ctx, in, arguments)
	switch {
	case err != nil:
		return nil, nil, err
	case refusal == nil:
		targets := []string{}
		for _, series := range itemsOf(field(result, "series")) {
			if uuid := rules.String(field(field(series, "device"), "uuid")); !slices.Contains(targets, uuid) {
				targets = append(targets, uuid)
			}
		}

		return &AgentResult{Data: result, Targets: targets}, nil, nil
	}

	return nil, refusal.toAgent(), nil
}

func (r *compareRefusal) toAgent() *AgentRefusal {
	switch {
	case r.notFound:
		return &AgentRefusal{NotFound: true}
	case r.response != nil:
		return readRefusal(r.response)
	}

	return &AgentRefusal{Invalid: r.invalid}
}

func compareReadings(ctx context.Context, in *access.Context, fields *php.Object) (*php.Object, *compareRefusal, error) {
	asked, refusal, err := comparisonOf(ctx, in, fields)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	if refusal, err = asked.readAll(ctx, in.OrganizationUUID); err != nil || refusal != nil {
		return nil, refusal, err
	}
	if mixed := asked.mixedUnits(); mixed != "" {
		return nil, refusedComparison("series", mixed), nil
	}

	return asked.answer(), nil, nil
}

// readAll reads every series. Each read may take as long as a range read does, so a few run
// side by side. After one that fails no more start.
func (c *comparison) readAll(ctx context.Context, organizationUUID string) (*compareRefusal, error) {
	refusals, failures := make([]*web.Response, len(c.series)), make([]error, len(c.series))
	turns := make(chan struct{}, readAtOnce)
	var stopped atomic.Bool
	var reads sync.WaitGroup
	for i, series := range c.series {
		reads.Go(func() {
			turns <- struct{}{}
			defer func() { <-turns }()
			if stopped.Load() {
				return
			}
			if refusals[i], failures[i] = c.read(ctx, organizationUUID, series); refusals[i] != nil || failures[i] != nil {
				stopped.Store(true)
			}
		})
	}
	reads.Wait()
	for i := range c.series {
		if failures[i] != nil {
			return nil, failures[i]
		}
		if refusals[i] != nil {
			return &compareRefusal{response: refusals[i]}, nil
		}
	}

	return nil, nil
}

// comparisonOf checks what is asked for: that the person may see each device, that the
// readings are of one kind, and that they differ in one way only.
func comparisonOf(ctx context.Context, in *access.Context, fields *php.Object) (*comparison, *compareRefusal, error) {
	invalid := rules.Validate(fields, comparisonRules)
	if invalid.Any() {
		return nil, &compareRefusal{invalid: invalid}, nil
	}
	asked := &comparison{}
	onePeriod, oneReading := true, true
	for i, item := range itemsOf(fields.Values["series"]) {
		text := func(key string) string { return rules.String(field(item, key)) }
		from, _ := rules.ParseTime(text("from"))
		to, _ := rules.ParseTime(text("to"))
		if !to.After(from) {
			return nil, refusedComparison("series."+strconv.Itoa(i)+".to", "The period must end after it starts."), nil
		}
		series, err := seriesOf(ctx, in, text("device_uuid"), text("parameter_uuid"), from, to)
		if err != nil {
			return nil, nil, err
		}
		if series == nil {
			return nil, &compareRefusal{notFound: true}, nil
		}
		for _, other := range asked.series {
			samePeriod := other.from.Equal(from) && other.to.Equal(to)
			sameReading := other.device.ID == series.device.ID && other.parameter == series.parameter
			if samePeriod && sameReading {
				return nil, refusedComparison("series."+strconv.Itoa(i), "This reading and period are already in the comparison."), nil
			}
			onePeriod, oneReading = onePeriod && samePeriod, oneReading && sameReading
		}
		asked.series = append(asked.series, series)
	}
	if !onePeriod && !oneReading {
		return nil, refusedComparison("series", "Compare readings over one period, or one reading over several periods."), nil
	}
	for i, series := range asked.series {
		known, err := series.describe(ctx)
		if err != nil {
			return nil, nil, err
		}
		if !known {
			return nil, refusedComparison("series."+strconv.Itoa(i)+".parameter_uuid", "Choose a number, a counter or a state from "+series.device.Name+"."), nil
		}
	}
	asked.kind = asked.series[0].kind
	for _, series := range asked.series {
		if series.kind != asked.kind {
			return nil, refusedComparison("series", "These readings cannot be compared: "+asked.listed(func(one *comparedSeries) string {
				return map[string]string{kindNumber: "a number", kindCounter: "a counter", kindState: "a state"}[one.kind]
			})+"."), nil
		}
	}
	if limit, isNumber := rules.Numeric(fields.Values["limit"]); isNumber {
		if asked.kind != kindNumber {
			return nil, refusedComparison("limit", "A limit applies to readings that are numbers, not to counters or states."), nil
		}
		asked.limit = &limit
	}
	if bucket := fields.Values["bucket"]; bucket != nil {
		if asked.kind != kindCounter {
			return nil, refusedComparison("bucket", "A bucket applies to counters."), nil
		}
		asked.bucket = rules.String(bucket)
	} else if asked.kind == kindCounter {
		asked.bucket = "1d"
	}

	return asked, nil, nil
}

// seriesOf is a reading of a device over a period, or nil for a device this person's
// organization does not have.
func seriesOf(ctx context.Context, in *access.Context, device, parameter string, from, to time.Time) (*comparedSeries, error) {
	found, err := db.Select[row](ctx, `select `+columns+` from public.devices d where d.organization_id = ? and d.uuid::text = lower(?) order by d.id limit 1`,
		in.OrganizationID, device)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &comparedSeries{device: found[0], parameter: strings.ToLower(parameter), from: from, to: to}, nil
}

// listed names each series with something about it: `Pump 1's Power is a number`.
func (c *comparison) listed(about func(*comparedSeries) string) string {
	named := make([]string, len(c.series))
	for i, series := range c.series {
		named[i] = series.device.Name + "'s " + series.name + " is " + about(series)
	}

	return strings.Join(named, ", ")
}

// describe reads the reading's name, unit and kind from the newest configuration that has
// it, and the device's own time zone. It reports false for what cannot be compared.
func (s *comparedSeries) describe(ctx context.Context) (bool, error) {
	definitions, err := configurationDefinitions(ctx, s.device.ID)
	if err != nil {
		return false, err
	}
	var found *php.Object
	for _, definition := range definitions {
		if found = profileParameter(definition, s.parameter); found != nil {
			break
		}
	}
	if found == nil {
		return false, nil
	}
	s.name = rules.String(valueOr(field(found, "label"), field(found, "key")))
	if unit := rules.String(field(found, "unit")); unit != "" {
		s.unit = &unit
	}
	s.display, _ = field(found, "display").(*php.Object)
	switch field(found, "data_type") {
	case "integer", "number":
		s.kind = kindNumber
		if field(found, "kind") == "counter" {
			s.kind = kindCounter
		}
	default:
		states, err := supportsStateHistory(ctx, s.device.ID, s.parameter)
		if err != nil || !states {
			return false, err
		}
		s.kind, s.unit = kindState, nil
	}
	s.timezone, err = reportingTimezone(ctx, s.device)

	return true, err
}

func (c *comparison) read(ctx context.Context, organizationUUID string, series *comparedSeries) (*web.Response, error) {
	values := Query{}.With("from", jsonTime(series.from)).With("to", jsonTime(series.to)).With("parameter_uuid", series.parameter)
	series.startedAt, series.endedAt = series.from, earlier(series.to, date.Now(ctx))
	if c.kind == kindState {
		return series.readStates(ctx, organizationUUID, values)
	}
	if c.limit != nil {
		values = values.With("limit", strconv.FormatFloat(*c.limit, 'g', -1, 64))
	}
	refused, err := series.readNumbers(ctx, organizationUUID, values)
	if err != nil || refused != nil || c.kind == kindNumber {
		return refused, err
	}

	return series.readIncrease(ctx, organizationUUID, values.With("bucket", c.bucket).With("timezone", series.timezone))
}

// readNumbers reads the summary, adding the parts of a moved device's history together.
func (s *comparedSeries) readNumbers(ctx context.Context, organizationUUID string, values Query) (*web.Response, error) {
	days, err := effectiveRetentionDays(ctx, s.device.OrganizationID)
	if err != nil {
		return nil, err
	}
	parts, err := earlierParts(ctx, readingDevice(&s.device), s.parameter, s.from, s.to)
	if err != nil {
		return nil, err
	}
	queries := []Query{values.With("organization_uuid", organizationUUID).With("device_uuid", s.device.UUID).With("retention_days", strconv.Itoa(days))}
	for _, part := range parts {
		queries = append(queries, part.query(values, s.to))
	}
	var total *readingSummary
	for _, query := range queries {
		answer, refused, err := runtime.GetWithin(ctx, runtime.RangeTimeout, "/internal/measurements/summary", query)
		if err != nil || refused != nil {
			return refused, err
		}
		var one readingSummary
		if err := readInto(field(answer, "data"), &one); err != nil {
			return nil, err
		}
		// Checked here: the reads run beside each other, where a panic would end the process.
		if one.Count > 0 && (one.Minimum == nil || one.Maximum == nil || one.LastAt == nil) {
			return nil, errShape
		}
		if total == nil {
			total = &one

			continue
		}
		if refused := total.add(one); refused != nil {
			return refused, nil
		}
	}
	s.numbers, s.lastAt = total, total.LastAt
	s.startedAt = later(s.startedAt, total.From)
	if total.Count > 0 {
		s.unit = total.Unit
	}
	s.cover(float64(total.HeldMS))

	return nil, nil
}

// add joins the summary of another part of the same reading.
func (s *readingSummary) add(other readingSummary) *web.Response {
	s.From = earlier(s.From, other.From)
	if other.Count == 0 {
		return nil
	}
	if s.Count == 0 {
		from := s.From
		*s = other
		s.From = from

		return nil
	}
	if deref(s.Unit) != deref(other.Unit) {
		return api.Refused("runtime", "The reading's unit changed in this range. Choose a range on one side of the change.")
	}
	s.summaryPart = s.plus(other.summaryPart)
	s.Minimum, s.Maximum = new(min(*s.Minimum, *other.Minimum)), new(max(*s.Maximum, *other.Maximum))
	if s.FirstAt != nil && other.FirstAt != nil && other.FirstAt.Before(*s.FirstAt) {
		s.FirstAt = other.FirstAt
	}
	if other.LastAt.After(*s.LastAt) {
		s.LastAt = other.LastAt
	}
	if s.Limit != nil && other.Limit != nil {
		s.Limit.Above, s.Limit.Below = s.Limit.Above.plus(other.Limit.Above), s.Limit.Below.plus(other.Limit.Below)
		s.Limit.CrossedUp += other.Limit.CrossedUp
	}

	return nil
}

func (s *comparedSeries) readIncrease(ctx context.Context, organizationUUID string, values Query) (*web.Response, error) {
	answer, refused, err := counterIncrease(ctx, organizationUUID, s.device, values.Without("limit"))
	if err != nil || refused != nil {
		return refused, err
	}
	if err := readInto(field(field(answer, "data"), "points"), &s.buckets); err != nil {
		return nil, err
	}
	if len(s.buckets) > comparedBuckets {
		return api.Refused("bucket", "This period has too many buckets to compare. Choose a longer bucket or a shorter period."), nil
	}

	return nil, nil
}

func (s *comparedSeries) readStates(ctx context.Context, organizationUUID string, values Query) (*web.Response, error) {
	answer, refused, err := stateHistory(ctx, organizationUUID, s.device, values.With("max_points", "500"))
	if err != nil || refused != nil {
		return refused, err
	}
	var history struct {
		From      time.Time   `json:"from"`
		Durations []stateTime `json:"durations"`
		Timeline  []stateTime `json:"timeline"`
		Sampled   bool        `json:"sampled"`
	}
	if err := readInto(field(answer, "data"), &history); err != nil {
		return nil, err
	}
	s.durations, s.timeline = history.Durations, history.Timeline
	s.startedAt = later(s.startedAt, history.From)
	held := 0.0
	for _, duration := range history.Durations {
		if duration.Known {
			held += duration.DurationMS
		}
	}
	s.cover(held)
	// A sampled timeline leaves changes out, so there is nothing to count them from.
	if !history.Sampled {
		changes, before := 0, ""
		for _, segment := range history.Timeline {
			if !segment.Known {
				continue
			}
			value := stateKey(segment.Value)
			if before != "" && value != before {
				changes++
			}
			before = value
		}
		s.changes = &changes
	}

	return nil, nil
}

// cover works out how much of the period read the readings speak for.
func (s *comparedSeries) cover(heldMS float64) {
	if period := float64(s.endedAt.Sub(s.startedAt).Milliseconds()); period > 0 {
		s.covered = min(100, heldMS/period*100)
	}
}

// readInto reads a runtime answer into a value of its shape.
func readInto(answer php.Value, target any) error {
	if answer == nil {
		return errShape
	}
	if err := json.Unmarshal(php.Encode(answer), target); err != nil {
		return fmt.Errorf("%w: %w", errShape, err)
	}

	return nil
}

func stateKey(value any) string {
	if text, isText := value.(string); isText {
		return text
	}
	encoded, _ := json.Marshal(value)

	return string(encoded)
}

// mixedUnits says which readings are in different units, so that no figure can be compared
// or added up. Else it is empty, and the comparison has their unit.
func (c *comparison) mixedUnits() string {
	c.unit = c.series[0].unit
	for _, series := range c.series {
		if deref(series.unit) != deref(c.unit) {
			return "These readings are in different units: " + c.listed(func(one *comparedSeries) string {
				if one.unit == nil {
					return "without a unit"
				}

				return "in " + *one.unit
			}) + "."
		}
	}

	return ""
}

func (c *comparison) answer() *php.Object {
	var limit, bucket php.Value
	if c.limit != nil {
		limit = php.Float(*c.limit)
	}
	if c.bucket != "" {
		bucket = c.bucket
	}
	listed := php.List{}
	for _, series := range c.series {
		one := pairs("device", pairs("uuid", series.device.UUID, "name", series.device.Name), "parameter", pairs("uuid", series.parameter, "name", series.name),
			"from", jsonTime(series.from), "to", jsonTime(series.to), "timezone", series.timezone,
			"covered_percent", php.Float(round(series.covered, 1)), "last_reading_at", nil)
		if series.lastAt != nil {
			one.Set("last_reading_at", jsonTime(*series.lastAt))
		}
		if c.kind == kindCounter {
			buckets := php.List{}
			for _, each := range series.buckets {
				buckets = append(buckets, pairs("at", each.At.Format(time.RFC3339), "value", php.Float(tidy(each.Increase)), "partial", each.Partial))
			}
			one.Set("buckets", buckets)
		}
		listed = append(listed, one)
	}

	return pairs("kind", c.kind, "unit", optional(c.unit), "limit", limit, "bucket", bucket, "series", listed, "figures", c.figures(), "notes", c.notes())
}

// unitOf is what a figure is counted in.
type unitOf int

const (
	readingUnit unitOf = iota
	secondsUnit
	timesUnit
)

// figure is one row of the comparison: a value for each series, or nil where it has none.
func (c *comparison) figure(key string, counted unitOf, value func(*comparedSeries) *float64) *php.Object {
	values, texts := php.List{}, php.List{}
	found := make([]*float64, len(c.series))
	duration := func(seconds *float64) php.Value {
		if seconds == nil {
			return nil
		}

		return durationText(*seconds)
	}
	for i, series := range c.series {
		found[i] = value(series)
		values = append(values, figureValue(found[i]))
		texts = append(texts, duration(found[i]))
	}
	var unit php.Value
	switch counted {
	case readingUnit:
		unit = optional(c.unit)
	case secondsUnit:
		unit = "s"
	}
	row := pairs("key", key, "unit", unit, "values", values)
	if counted == secondsUnit {
		row.Set("texts", texts)
	}
	if len(found) == 2 {
		var difference, percent *float64
		if found[0] != nil && found[1] != nil {
			difference = new(*found[1] - *found[0])
			if *found[0] != 0 {
				percent = new(round(*difference/math.Abs(*found[0])*100, 1))
			}
		}
		row.Set("difference", figureValue(difference))
		if counted == secondsUnit {
			row.Set("difference_text", duration(difference))
		}
		row.Set("difference_percent", figureValue(percent))
	}

	return row
}

func figureValue(value *float64) php.Value {
	if value == nil {
		return nil
	}

	return php.Float(tidy(*value))
}

func (c *comparison) figures() php.List {
	switch c.kind {
	case kindCounter:
		return c.counterFigures()
	case kindState:
		return c.stateFigures()
	}

	return c.numberFigures()
}

func (c *comparison) numberFigures() php.List {
	figures := php.List{}
	for _, key := range []string{"average", "average_over_time", "lowest", "highest"} {
		figures = append(figures, c.figure(key, readingUnit, valueOf(key)))
	}
	if c.limit == nil {
		return figures
	}

	return append(figures,
		c.figure("time_above", secondsUnit, valueOf("time_above")),
		c.figure("time_below", secondsUnit, valueOf("time_below")),
		c.figure("average_above", readingUnit, valueOf("average_above")),
		c.figure("average_below", readingUnit, valueOf("average_below")),
		c.figure("times_above", timesUnit, valueOf("times_above")))
}

func valueOf(key string) func(*comparedSeries) *float64 {
	return func(s *comparedSeries) *float64 { return s.value(key) }
}

// timeIn starts the key of the time in a state.
const timeIn = "time_in:"

// value is a figure of the series by its key, nil where it has none. A comparison, a report
// and an answer about a place all take it from here (FR-007 of spec 046).
func (s *comparedSeries) value(key string) *float64 {
	if state, isState := strings.CutPrefix(key, timeIn); isState {
		return s.timeInState(state)
	}
	switch key {
	case "total":
		return s.used()
	case "average_per_bucket", "highest_bucket", "lowest_bucket":
		return bucketFigure(key, s.buckets)
	case "changes":
		if s.changes == nil || s.covered == 0 {
			return nil
		}

		return new(float64(*s.changes))
	}
	if s.numbers == nil {
		return nil
	}
	mean := func(part summaryPart) *float64 {
		if part.Count == 0 {
			return nil
		}

		return new(part.Sum / float64(part.Count))
	}
	switch key {
	case "average":
		return mean(s.numbers.summaryPart)
	case "average_over_time":
		return s.numbers.overTime()
	case "lowest":
		return s.numbers.Minimum
	case "highest":
		return s.numbers.Maximum
	}
	// The rest are figures of the readings on one side of the limit; none without readings.
	if s.numbers.Limit == nil {
		return nil
	}
	above, below := s.numbers.Limit.Above, s.numbers.Limit.Below
	switch key {
	case "time_above":
		return new(float64(above.HeldMS) / 1000)
	case "time_below":
		return new(float64(below.HeldMS) / 1000)
	case "average_above":
		return mean(above)
	case "average_below":
		return mean(below)
	case "times_above":
		return new(float64(s.numbers.Limit.CrossedUp))
	}

	return nil
}

// timeInState is how many seconds the reading was in a state, nil when no state is known.
func (s *comparedSeries) timeInState(state string) *float64 {
	total, known := 0.0, false
	for _, one := range s.durations {
		known = known || one.Known
		if one.Known && stateKey(one.Value) == state {
			total += one.DurationMS / 1000
		}
	}
	if !known {
		return nil
	}

	return &total
}

// bucketFigure is a figure over calendar buckets. Buckets cut by the period's ends would pull
// the average and the lowest down, so it uses whole buckets, where there are any.
func bucketFigure(key string, buckets []counterBucket) *float64 {
	var full, all []float64
	for _, bucket := range buckets {
		all = append(all, bucket.Increase)
		if !bucket.Partial {
			full = append(full, bucket.Increase)
		}
	}
	if len(full) > 0 {
		all = full
	}
	if len(all) == 0 {
		return nil
	}
	switch key {
	case "highest_bucket":
		return new(slices.Max(all))
	case "lowest_bucket":
		return new(slices.Min(all))
	}
	total := 0.0
	for _, value := range all {
		total += value
	}

	return new(total / float64(len(all)))
}

// overTime is the average weighted by how long each value held.
func (s *readingSummary) overTime() *float64 {
	if s.HeldMS <= 0 {
		return nil
	}

	return new(s.HeldSum / (float64(s.HeldMS) / 1000))
}

// used is what a counter counted in its period, or nil without readings in it.
func (s *comparedSeries) used() *float64 {
	if len(s.buckets) == 0 {
		return nil
	}
	total := 0.0
	for _, bucket := range s.buckets {
		total += bucket.Increase
	}

	return &total
}

func (c *comparison) counterFigures() php.List {
	figures := php.List{}
	for _, key := range []string{"total", "average_per_bucket", "highest_bucket", "lowest_bucket"} {
		figures = append(figures, c.figure(key, readingUnit, valueOf(key)))
	}

	return figures
}

func (c *comparison) stateFigures() php.List {
	figures := php.List{}
	seen := map[string]bool{}
	for _, series := range c.series {
		for _, duration := range series.durations {
			key := stateKey(duration.Value)
			if !duration.Known || seen[key] {
				continue
			}
			seen[key] = true
			row := c.figure(timeIn+key, secondsUnit, valueOf(timeIn+key))
			row.Set("label", c.stateLabel(duration.Value, key))
			figures = append(figures, row)
		}
	}

	return append(figures, c.figure("changes", timesUnit, valueOf("changes")))
}

// stateLabel is the name a device's profile gives a state, else the state itself.
func (c *comparison) stateLabel(value any, key string) string {
	for _, series := range c.series {
		if label := stateLabel(series.display, phpOf(value)); label != nil {
			return *label
		}
	}

	return key
}

// notes are what a reader must know before trusting the figures.
func (c *comparison) notes() php.List {
	notes := php.List{}
	add := func(code string, series int, message string) {
		note := pairs("code", code, "series", nil, "message", message)
		if series >= 0 {
			note.Set("series", php.Int(series))
		}
		notes = append(notes, note)
	}
	zones := []string{}
	for _, series := range c.series {
		if zone := series.device.Name + " in " + series.timezone; !slices.Contains(zones, zone) {
			zones = append(zones, zone)
		}
	}
	if slices.ContainsFunc(c.series, func(s *comparedSeries) bool { return s.timezone != c.series[0].timezone }) {
		message := "The devices are in different time zones: " + strings.Join(zones, ", ") + "."
		if c.kind == kindCounter {
			message += " Each one's days start at its own midnight."
		}
		add("time_zones_differ", -1, message)
	}
	for i, series := range c.series {
		name := series.device.Name + "'s " + series.name
		series.gaps(func(code, message string) { add(code, i, message) })
		if series.numbers != nil && c.kind == kindNumber && series.numbers.Count > 0 {
			average := series.numbers.Sum / float64(series.numbers.Count)
			if overTime := series.numbers.overTime(); overTime != nil && math.Abs(average-*overTime) > averagesApart*math.Abs(*overTime) {
				add("averages_differ", i, name+" does not report at an even pace, so the average of its readings differs from its average over time.")
			}
		}
		if slices.ContainsFunc(series.buckets, func(bucket counterBucket) bool { return bucket.Partial }) {
			add("partial_bucket", i, "The first or last bucket of "+name+" is cut by the period. It counts in the total, not in the average, highest and lowest.")
		}
		if c.kind == kindState && series.changes == nil {
			add("changes_not_counted", i, name+" changed too often in its period for its changes to be counted.")
		}
	}

	return notes
}

// gaps says what of its period a series has no readings for.
func (s *comparedSeries) gaps(add func(code, message string)) {
	name := s.device.Name + "'s " + s.name
	// The runtime answers whole seconds of retention, so a moment's difference is none.
	if s.startedAt.Sub(s.from) > time.Minute {
		add("range_shortened", name+" is kept from "+s.startedAt.UTC().Format("2 January 2006")+", so the period before that is not in its figures.")
	}
	if s.covered < lowCoverage {
		message := name + " has readings for " + strconv.FormatFloat(round(s.covered, 1), 'f', -1, 64) + "% of its period."
		if s.covered == 0 && s.lastAt == nil {
			message = name + " has no readings in its period."
		}
		add("low_coverage", message)
	}
}

func round(value float64, decimals int) float64 {
	scale := math.Pow10(decimals)

	return math.Round(value*scale) / scale
}

// tidy keeps the digits that mean something: two decimals from a hundred up, else four
// significant digits after rounding away what adding floating-point numbers leaves.
func tidy(value float64) float64 {
	if math.Abs(value) >= 100 || value == 0 {
		return round(value, 2)
	}
	kept, _ := strconv.ParseFloat(strconv.FormatFloat(value, 'g', 4, 64), 64)

	return kept
}

// durationText is a duration as people say it, in its two largest units: `4 d 5 h`.
func durationText(seconds float64) string {
	sign := ""
	if seconds < 0 {
		sign, seconds = "-", -seconds
	}
	whole := int64(math.Round(seconds))
	if whole == 0 && seconds > 0 {
		return "under 1 s"
	}
	units := []struct {
		name string
		size int64
	}{{"d", 86400}, {"h", 3600}, {"min", 60}, {"s", 1}}
	for i, unit := range units {
		if whole < unit.size && unit.size > 1 {
			continue
		}
		if i < len(units)-1 {
			// Rounded to the second unit first, so 59 min 59 s in hours is 1 h.
			next := units[i+1]
			rounded := (whole + next.size/2) / next.size * next.size
			if i > 0 && rounded >= units[i-1].size {
				return sign + "1 " + units[i-1].name
			}
			if rest := rounded % unit.size / next.size; rest > 0 {
				return sign + strconv.FormatInt(rounded/unit.size, 10) + " " + unit.name + " " + strconv.FormatInt(rest, 10) + " " + next.name
			}

			return sign + strconv.FormatInt(rounded/unit.size, 10) + " " + unit.name
		}

		return sign + strconv.FormatInt(whole, 10) + " s"
	}

	return "0 s"
}
