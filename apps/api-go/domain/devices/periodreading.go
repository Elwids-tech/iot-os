package devices

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/web"

	"app/domain/access"
)

// One reading over one period (spec 046, research R1): what a report asks for, and an answer
// that holds enough for every figure, chart and note made from it. The runtime is asked the
// way a comparison asks it, and the figures are the comparison's (comparedSeries.value).

// What a question needs beside the figures.
const (
	// LineDetail are the points of a number over time, without its figures.
	LineDetail = "line"
	// SpansDetail are the figures of a state with when it was in which.
	SpansDetail = "spans"

	// linePoints is what the runtime is asked for: it answers half as many buckets, and
	// a point for each pause.
	linePoints = 780
)

// Question is one reading of a device over one period.
type Question struct {
	Device    string    `json:"device"`
	Parameter string    `json:"parameter"`
	From      time.Time `json:"from"`
	// To is the end of the period, and Until how far it is counted while it lasts.
	To    time.Time `json:"to"`
	Until time.Time `json:"until"`
	// Timezone is where the days of a counter begin.
	Timezone string   `json:"timezone"`
	Limit    *float64 `json:"limit"`
	// Bucket is what a counter's use is cut into: 1h, 1d or 1w.
	Bucket string `json:"bucket"`
	Detail string `json:"detail"`
}

// Key names the question: two that ask the same have the same key.
func (q Question) Key() string {
	q.From, q.To, q.Until = q.From.UTC(), q.To.UTC(), q.Until.UTC()
	written, _ := json.Marshal(q)
	sum := sha256.Sum256(written)

	return hex.EncodeToString(sum[:16])
}

// Why a question has no answer.
const (
	ProblemDeviceGone  = "device_gone"
	ProblemUnitChanged = "unit_changed"
	ProblemTooLong     = "took_too_long"
	ProblemNotKept     = "not_kept"
	ProblemUnavailable = "unavailable"
)

// ReadingProblem is why a reading has no figures for a period, in words for a person.
type ReadingProblem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Passes is whether asking again may give an answer.
func (p *ReadingProblem) Passes() bool {
	return p != nil && (p.Code == ProblemTooLong || p.Code == ProblemUnavailable)
}

// LinePoint is a point of a line: the average of a moment with its lowest and highest value,
// all null where the reading paused.
type LinePoint struct {
	At      time.Time `json:"at"`
	Value   *float64  `json:"value"`
	Lowest  *float64  `json:"lowest"`
	Highest *float64  `json:"highest"`
}

// PeriodState is a state with its name in the device's profile. A stretch has its ends, and
// all of a state together the time.
type PeriodState struct {
	State   string     `json:"state"`
	Label   string     `json:"label"`
	Known   bool       `json:"known"`
	Seconds float64    `json:"seconds,omitempty"`
	From    *time.Time `json:"from,omitempty"`
	To      *time.Time `json:"to,omitempty"`
}

// PeriodReading is the answer to a Question. It is stored, so its fields only grow.
type PeriodReading struct {
	DeviceUUID string  `json:"device_uuid"`
	Device     string  `json:"device"`
	Reading    string  `json:"reading"`
	Kind       string  `json:"kind"`
	Unit       *string `json:"unit"`
	// OwnTimezone is where the device's days begin on its own pages.
	OwnTimezone string    `json:"own_timezone"`
	From        time.Time `json:"from"`
	Until       time.Time `json:"until"`
	// StartedAt is after From when readings are not kept that long.
	StartedAt time.Time       `json:"started_at"`
	Covered   float64         `json:"covered"`
	Numbers   *readingSummary `json:"numbers,omitempty"`
	// Bucket is what the use of a counter is cut into.
	Bucket  string          `json:"bucket,omitempty"`
	Buckets []counterBucket `json:"buckets,omitempty"`
	States  []PeriodState   `json:"states,omitempty"`
	Changes *int            `json:"changes,omitempty"`
	Spans   []PeriodState   `json:"spans,omitempty"`
	Points  []LinePoint     `json:"points,omitempty"`
	Problem *ReadingProblem `json:"problem,omitempty"`
}

// ReadPeriod answers a question. What keeps it from an answer is in the answer; an error is one
// of the platform's own, or of a context that ended.
func ReadPeriod(ctx context.Context, in *access.Context, q Question) (*PeriodReading, error) {
	answer := &PeriodReading{DeviceUUID: q.Device, From: q.From, Until: q.Until, StartedAt: q.From}
	failed := func(code, message string) (*PeriodReading, error) {
		answer.Problem = &ReadingProblem{code, message}

		return answer, nil
	}
	series, err := seriesOf(ctx, in, q.Device, q.Parameter, q.From, q.Until)
	if err != nil {
		return nil, err
	}
	if series == nil {
		return failed(ProblemDeviceGone, "A device of this report is no longer in the organization.")
	}
	answer.Device = series.device.Name
	known, err := series.describe(ctx)
	if err != nil {
		return nil, err
	}
	if !known {
		return failed(ProblemDeviceGone, series.device.Name+" no longer has a reading this report uses.")
	}
	answer.Reading, answer.Kind, answer.Unit, answer.OwnTimezone = series.name, series.kind, series.unit, series.timezone
	series.timezone = q.Timezone

	var refused *web.Response
	if q.Detail == LineDetail {
		refused, err = answer.readLine(ctx, in.OrganizationUUID, series)
	} else {
		one := &comparison{kind: series.kind, bucket: q.Bucket}
		if series.kind == kindNumber {
			one.limit = q.Limit
		}
		if refused, err = one.read(ctx, in.OrganizationUUID, series); err == nil && refused == nil {
			answer.take(one, series, q.Detail == SpansDetail)
		}
	}
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, errUnits):
		return failed(ProblemUnitChanged, unitChanged(series.device.Name, q.changedOn(ctx, in, series)))
	case errors.Is(err, errShape):
		return failed(ProblemUnavailable, "The readings of "+series.device.Name+" could not be read. Refresh the figures.")
	case err != nil:
		return nil, err
	case refused != nil:
		code, message := problemOf(refused, series.device.Name)
		if code == ProblemUnitChanged {
			message = unitChanged(series.device.Name, q.changedOn(ctx, in, series))
		}

		return failed(code, message)
	}
	if answer.empty() {
		days, err := effectiveRetentionDays(ctx, in.OrganizationID)
		if err != nil {
			return nil, err
		}
		if !q.Until.After(date.Now(ctx).AddDate(0, 0, -days)) {
			return failed(ProblemNotKept, "The readings of "+series.device.Name+" are no longer kept for this period.")
		}
	}

	return answer, nil
}

func problemOf(refused *web.Response, device string) (code, message string) {
	said := readRefusal(refused)
	words := said.Message
	if said.Invalid != nil {
		words = said.Invalid.First()
	}
	switch {
	case strings.Contains(words, "unit changed"):
		return ProblemUnitChanged, ""
	case said.Status == http.StatusGatewayTimeout, strings.Contains(words, "too many"):
		return ProblemTooLong, "The readings of " + device + " took too long to read. Refresh the figures, or choose a shorter period."
	}

	return ProblemUnavailable, "The readings of " + device + " could not be read. Refresh the figures."
}

// unitChanged names the day on which it changed, so that the author can choose a period on either
// side of it.
func unitChanged(device string, on *time.Time) string {
	if on == nil {
		return "The unit of " + device + "'s reading changed in this period, so it has no figure for all of it."
	}

	return "The unit of " + device + "'s reading changed on " + on.Format("2 January 2006") +
		", so it has no figure for all of this period. Choose one that ends before that day or begins after it."
}

// changedOn is the day on which the reading's unit changed: the first one up to whose end the
// readings are in two units. It is null when that cannot be read, or the period is a day or less.
func (q Question) changedOn(ctx context.Context, in *access.Context, series *comparedSeries) *time.Time {
	zone, err := time.LoadLocation(q.Timezone)
	if err != nil {
		return nil
	}
	first := q.From.In(zone)
	ends := func(day int) time.Time {
		return time.Date(first.Year(), first.Month(), first.Day()+day+1, 0, 0, 0, 0, zone)
	}
	days := 1
	for ends(days - 1).Before(q.Until) {
		days++
	}
	if days < 2 {
		return nil
	}
	unknown := false
	// Every day but the last is asked about: when none of them has it, it is the last.
	at := sort.Search(days-1, func(day int) bool {
		if unknown {
			return true
		}
		part := *series
		part.to = ends(day)
		var refused *web.Response
		var err error
		if q.Detail == LineDetail {
			refused, err = new(PeriodReading).readLine(ctx, in.OrganizationUUID, &part)
		} else {
			refused, err = (&comparison{kind: part.kind, bucket: q.Bucket}).read(ctx, in.OrganizationUUID, &part)
		}
		if refused != nil {
			code, _ := problemOf(refused, "")
			unknown = code != ProblemUnitChanged

			return true
		}
		unknown = err != nil && !errors.Is(err, errUnits)

		return err != nil
	})
	if unknown {
		return nil
	}

	return new(ends(at - 1))
}

// take keeps what a comparison read.
func (p *PeriodReading) take(c *comparison, s *comparedSeries, spans bool) {
	p.Unit, p.StartedAt, p.Covered = s.unit, s.startedAt, s.covered
	p.Numbers, p.Buckets, p.Changes = s.numbers, s.buckets, s.changes
	if len(p.Buckets) > 0 {
		p.Bucket = c.bucket
	}
	named := func(one stateTime) PeriodState {
		if !one.Known {
			return PeriodState{}
		}
		key := stateKey(one.Value)
		label := key
		if found := stateLabel(s.display, phpOf(one.Value)); found != nil {
			label = *found
		}

		return PeriodState{State: key, Label: label, Known: true}
	}
	for _, one := range s.durations {
		state := named(one)
		state.Seconds = one.DurationMS / 1000
		p.States = append(p.States, state)
	}
	if !spans {
		return
	}
	for _, one := range s.timeline {
		state := named(one)
		if last := len(p.Spans) - 1; last >= 0 && p.Spans[last].State == state.State && p.Spans[last].Known == state.Known {
			p.Spans[last].To = &one.To

			continue
		}
		state.From, state.To = &one.From, &one.To
		p.Spans = append(p.Spans, state)
	}
}

// readLine reads the points of a number, or of a counter's register.
func (p *PeriodReading) readLine(ctx context.Context, organizationUUID string, s *comparedSeries) (*web.Response, error) {
	answer, refused, err := observedHistory(ctx, organizationUUID, s.device, Query{}.With("from", jsonTime(s.from)).With("to", jsonTime(s.to)).
		With("parameter_uuid", s.parameter).With("max_points", strconv.Itoa(linePoints)))
	if err != nil || refused != nil {
		return refused, err
	}
	var parts []struct {
		Unit   *string `json:"unit"`
		Points []struct {
			At      time.Time `json:"at"`
			Value   any       `json:"value"`
			Minimum *float64  `json:"min"`
			Maximum *float64  `json:"max"`
		} `json:"points"`
	}
	if err := readInto(field(answer, "data"), &parts); err != nil {
		return nil, err
	}
	for i, part := range parts {
		if deref(part.Unit) != deref(parts[0].Unit) {
			return nil, errUnits
		}
		if i == 0 {
			p.Unit = part.Unit
		}
		for _, point := range part.Points {
			one := LinePoint{At: point.At, Lowest: point.Minimum, Highest: point.Maximum}
			if value, isNumber := point.Value.(float64); isNumber {
				one.Value = &value
			}
			p.Points = append(p.Points, one)
		}
	}
	slices.SortStableFunc(p.Points, func(a, b LinePoint) int { return a.At.Compare(b.At) })

	return nil, nil
}

// empty is whether the period has no readings.
func (p *PeriodReading) empty() bool {
	switch {
	case p.Numbers != nil:
		return p.Numbers.Count == 0
	case p.Kind == kindState:
		return !slices.ContainsFunc(p.States, func(one PeriodState) bool { return one.Known })
	}

	return len(p.Points) == 0
}

// HasReadings is whether the period has readings to make a figure from.
func (p *PeriodReading) HasReadings() bool { return p.Problem == nil && !p.empty() }

// series is the reading as a comparison has it, for its figures.
func (p *PeriodReading) series() *comparedSeries {
	s := &comparedSeries{kind: p.Kind, covered: p.Covered, numbers: p.Numbers, buckets: p.Buckets, changes: p.Changes}
	for _, one := range p.States {
		s.durations = append(s.durations, stateTime{Value: one.State, Known: one.Known, DurationMS: one.Seconds * 1000})
	}

	return s
}

// StateLabel is the name of a state in the device's profile, or "".
func (p *PeriodReading) StateLabel(state string) string {
	for _, one := range p.States {
		if one.Known && one.State == state {
			return one.Label
		}
	}

	return ""
}

// Shortened is whether readings were kept for only a part of the period.
func (p *PeriodReading) Shortened() bool { return p.StartedAt.Sub(p.From) > time.Minute }

// AcrossStart and AcrossEnd are whether a counter was silent when the period began, or ended.
// What it used meanwhile counts when it reports again, so a part of one period's use is then in
// the other's (spec 046, edge cases). A silence of 1% of the period, or three times the
// reading's usual pace, whichever is longer, is one.
func (p *PeriodReading) AcrossStart() bool {
	return p.Kind == kindCounter && p.HasReadings() && p.Numbers.FirstAt != nil && !p.Shortened() && p.silent(p.Numbers.FirstAt.Sub(p.From))
}

// AcrossEnd is AcrossStart for the end.
func (p *PeriodReading) AcrossEnd() bool {
	return p.Kind == kindCounter && p.HasReadings() && p.Numbers.LastAt != nil && p.silent(p.Until.Sub(*p.Numbers.LastAt))
}

func (p *PeriodReading) silent(gap time.Duration) bool {
	pace := time.Duration(0)
	if p.Numbers.Count > 0 {
		pace = time.Duration(p.Numbers.HeldMS/p.Numbers.Count) * time.Millisecond
	}

	return gap > max(3*pace, p.Until.Sub(p.From)/100)
}

// AveragesDiffer is whether the average of the readings is not their average over time, by the
// comparison's rule.
func (p *PeriodReading) AveragesDiffer() bool {
	if p.Kind != kindNumber || p.Numbers == nil || p.Numbers.Count == 0 {
		return false
	}

	return averagesDiffer(p.Numbers)
}

func averagesDiffer(s *readingSummary) bool {
	average, overTime := s.Sum/float64(s.Count), s.overTime()

	return overTime != nil && math.Abs(average-*overTime) > averagesApart*math.Abs(*overTime)
}

var errUnits = errors.New("the reading's unit changed in this range")
