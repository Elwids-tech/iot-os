package reports

import (
	"slices"
	"strings"
	"time"

	"app/domain/devices"
)

// frame is what every figure of an edition is for: its period, the one it is compared with, and
// how far an unfinished one is counted.
type frame struct {
	unit string
	// comparison is what the period is compared with: `previous`, `week_before`, `year_before` or
	// `none`.
	comparison string
	period     span
	before     *span
	zone       *time.Location

	from, to, until      time.Time
	beforeFrom, beforeTo time.Time
}

func frameOf(definition *Definition, period span, zone *time.Location, countedUntil time.Time) frame {
	f := frame{unit: definition.Period.Unit, comparison: definition.Period.Comparison, period: period, zone: zone}
	f.from, f.to = period.moments(zone)
	f.until = f.to
	if countedUntil.Before(f.to) {
		f.until = countedUntil
	}
	if f.until.Before(f.from) {
		f.until = f.from
	}
	if f.comparison != "none" {
		before := period.before(f.unit, f.comparison)
		f.before = &before
		f.beforeFrom, f.beforeTo = before.moments(zone)
	}

	return f
}

// open is whether the period still lasts.
func (f frame) open() bool { return f.until.Before(f.to) }

// days are the days counted: all of them, or those that have passed.
func (f frame) days(compared bool) float64 {
	if compared {
		return float64(f.before.days())
	}
	if f.open() {
		return max(f.until.Sub(f.from).Hours()/24, 1.0/24)
	}

	return float64(f.period.days())
}

// spoken is the compared period inside a sentence.
func (f frame) spoken() string {
	if f.before == nil {
		return ""
	}

	return f.before.spoken(f.unit, f.comparison, f.period)
}

// name is one of the two periods inside a sentence.
func (f frame) name(compared bool) string {
	if compared {
		return f.spoken()
	}
	switch f.unit {
	case "month":
		return f.period.first.Format("January")
	case oneDay:
		return f.period.first.Format("2 January")
	case "year":
		return f.period.first.Format("2006")
	case chosenDates:
		return "this period"
	}

	return "this " + f.unit
}

// side is a figure in one of the two periods.
type side struct {
	devices.Combined
	parts []*devices.PeriodReading
	unit  *string
	// known is the unit the device has where nothing was reported.
	known *string
	// waiting is whether some answers are still to come.
	waiting bool
	problem *Problem
}

// computed is a figure worked out, before it is written.
type computed struct {
	measure  *Measure
	figure   string
	of       *Of
	readings []Reading
	unit     string

	current, before side
	// value and compared are null without readings, or with a problem.
	value, compared *float64
	marks           []string
	problem         *Problem
	// sure is whether the period's readings are enough to call a target met or missed, and
	// comparable whether both periods' are enough to call one better.
	sure, comparable bool
	target           *Target
}

// question asks for one reading in one of the two periods.
func (c *composer) question(measure *Measure, reading Reading, bucket, detail string, compared bool) devices.Question {
	q := devices.Question{Device: reading.DeviceUUID, Parameter: reading.ParameterUUID, From: c.at.from, To: c.at.to, Until: c.at.until,
		Timezone: c.at.zone.String(), Bucket: bucket, Detail: detail}
	if compared {
		q.From, q.To, q.Until = c.at.beforeFrom, c.at.beforeTo, c.at.beforeTo
	}
	if measure.Limit != nil {
		q.Limit = &measure.Limit.Value
	}

	return q
}

// answer is the answer to a question, or null while there is none. What is asked here is what a
// calculation reads: nothing else says which readings a report needs.
func (c *composer) answer(q devices.Question) *devices.PeriodReading {
	key := q.Key()
	if !c.isAsked[key] {
		c.isAsked[key] = true
		c.asked = append(c.asked, q)
	}

	return c.answers[key]
}

// covered are the measure's readings that of names.
func (c *composer) covered(measure *Measure, of *Of) []Reading {
	named := (&checker{definition: c.definition}).covered(measure, of)

	return slices.DeleteFunc(slices.Clone(measure.Readings), func(one Reading) bool { return !slices.Contains(named, one.DeviceUUID) })
}

// daily is the bucket that a counter's figures are cut into. A trend may be cut into others.
const (
	daily  = "1d"
	hourly = "1h"
	weekly = "1w"
)

// compute works out a figure of some devices for both periods.
func (c *composer) compute(measure *Measure, figure string, of *Of, readings []Reading) *computed {
	one := &computed{measure: measure, figure: figure, of: of, readings: readings, marks: []string{}}
	one.current = c.side(measure, figure, readings, false)
	if c.at.before != nil {
		one.before = c.side(measure, figure, readings, true)
	}
	unit := one.current.unit
	if unit == nil {
		unit = one.before.unit
	}
	if unit != nil {
		one.unit = *unit
	}
	if one.current.unit != nil && one.before.unit != nil && *one.current.unit != *one.before.unit {
		one.before.problem = &Problem{devices.ProblemUnitChanged, "The unit of this reading changed since " + c.at.spoken() + "."}
	}
	if figure == "cost" && measure.Price != nil {
		one.unit = measure.Price.Currency
	}
	switch {
	case one.current.waiting || one.before.waiting:
		one.problem = &Problem{problemCalculating, "This figure is still being calculated."}
	case one.current.problem != nil:
		one.problem = one.current.problem
	case one.before.problem != nil && (one.before.problem.Code == devices.ProblemTooLong || one.before.problem.Code == devices.ProblemUnavailable):
		// The period before may come with the next try, and an edition must not be issued without it.
		one.problem = one.before.problem
	case one.current.Value == nil:
		one.problem = &Problem{problemNoReadings, "No readings"}
	}
	if one.problem == nil {
		one.value = c.valueOf(one, one.current, false)
	}
	if !one.before.waiting && one.before.problem == nil && c.at.before != nil && (one.problem == nil || one.problem.Code == problemNoReadings) {
		one.compared = c.valueOf(one, one.before, true)
	}
	if one.before.problem != nil && !one.before.waiting {
		c.note(noteNoCompared, one.before.problem.Message)
	}
	target, other := c.definition.targetFor(measure.ID, figure, of, c.at.period.days())
	if target != nil && target.Value != nil && !other {
		one.target = target
	}
	c.mark(one)

	return one
}

func (c *composer) side(measure *Measure, figure string, readings []Reading, compared bool) side {
	found := side{}
	for _, reading := range readings {
		answer := c.answer(c.question(measure, reading, daily, "", compared))
		if answer == nil {
			found.waiting = true

			continue
		}
		if answer.Problem != nil {
			if found.problem == nil {
				found.problem = &Problem{answer.Problem.Code, answer.Problem.Message}
			}

			continue
		}
		if answer.HasReadings() && answer.Unit != nil {
			if found.unit != nil && *found.unit != *answer.Unit {
				found.problem = &Problem{devices.ProblemUnitChanged, "The devices no longer report " + measure.Name + " in the same unit."}
			}
			found.unit = answer.Unit
		}
		if found.known == nil {
			found.known = answer.Unit
		}
		found.parts = append(found.parts, answer)
	}
	asked := figure
	if figure == "per_day" || figure == "cost" {
		asked = "total"
	}
	found.Combined = devices.Combine(asked, found.parts)

	return found
}

// valueOf adds what the comparison of readings does not have: a day's part of a total and its cost
// (research R1).
func (c *composer) valueOf(one *computed, from side, compared bool) *float64 {
	if from.Value == nil {
		return nil
	}
	value := *from.Value
	switch one.figure {
	case "per_day":
		value /= c.at.days(compared)
	case "cost":
		value *= one.measure.Price.Amount
	}

	return &value
}

// mark says what a reader must know before trusting the figure, and whether its readings are
// enough to call it met or better.
func (c *composer) mark(one *computed) {
	add := func(code string) {
		if !slices.Contains(one.marks, code) {
			one.marks = append(one.marks, code)
		}
	}
	silent := [2]bool{}
	for i, from := range []side{one.current, one.before} {
		compared := i == 1
		if compared && c.at.before == nil {
			continue
		}
		for _, part := range from.parts {
			if part.Covered < devices.LowCoverage {
				add(markLowCoverage)
			}
			if c.isEarlier(part) {
				add(markFromEdition)
			}
			if part.Shortened() {
				add(markShortened)
				silent[i] = true
			}
			if c.missed(part, compared) != "" {
				add(markAfterGap)
			}
			if part.AcrossStart() || part.AcrossEnd() && (compared || !c.at.open()) {
				add(markAfterGap)
				silent[i] = true
			}
			if one.figure == "average" && part.AveragesDiffer() {
				add(markAverages)
			}
			if (one.figure == "highest_bucket" || one.figure == "lowest_bucket") && part.OwnTimezone != c.at.zone.String() {
				add(markOtherDays)
			}
		}
	}
	if needsLimit(one.figure) && c.doubt(one.measure) {
		add(markUnconfirmed)
	}
	one.sure = !c.at.open() && !silent[0] && one.value != nil && one.current.Covered >= devices.LowCoverage
	one.comparable = one.sure && !silent[1] && one.compared != nil && one.before.Covered >= devices.LowCoverage
}

// missed says when a counter was silent inside its period: the use of those days, or weeks where
// its use was read by the week, stands where it reported again. "" when it was not.
func (c *composer) missed(part *devices.PeriodReading, compared bool) string {
	if part.Kind != kindCounter || len(part.Buckets) < 2 {
		return ""
	}
	each, long, on := daily, 0, "day"
	if part.Bucket == weekly {
		each, long, on = weekly, 6, "week"
	}
	has := map[time.Time]bool{}
	for _, bucket := range part.Buckets {
		at := bucket.At
		if part.Bucket == hourly {
			at = midnight(at.In(c.at.zone), c.at.zone)
		}
		has[at.UTC()] = true
	}
	first, last := part.Buckets[0].At, part.Buckets[len(part.Buckets)-1].At
	var gaps []string
	days, began, ended := 0, time.Time{}, time.Time{}
	end := func(again time.Time) {
		if began.IsZero() {
			return
		}
		days++
		from, to := dayText(began, c.at.zone), dayText(ended.In(c.at.zone).AddDate(0, 0, long), c.at.zone)
		when := "on " + from
		if from != to {
			when = "from " + from + " to " + to
		}
		gaps = append(gaps, "nothing "+when+", and what it used then counts "+map[string]string{"day": "on ", "week": "in the week from "}[on]+dayText(again, c.at.zone))
		began = time.Time{}
	}
	for _, at := range devices.BucketStarts(each, part.From, part.Until, c.at.zone) {
		switch {
		case at.Before(first) || at.After(last):
		case has[at]:
			end(at)
		default:
			if began.IsZero() {
				began = at
			}
			ended = at
		}
	}
	if len(gaps) > 3 {
		return part.Device + " was silent " + counted(days, "time") + " in " + c.at.name(compared) + ". What it used then counts " + map[string]string{"day": "on", "week": "in"}[on] + " the " + on + " it reported again."
	}
	if len(gaps) == 0 {
		return ""
	}

	return part.Device + " sent " + strings.Join(gaps, "; ") + "."
}

// scaleOf is how a figure on its own is written.
func (one *computed) scale() scale {
	values := []*float64{one.value, one.compared}
	if one.target != nil {
		values = append(values, one.target.Value)
	}

	return scaleOf(one.figure, one.unit, values...)
}

// differs is the difference to the period before, where it means something: what adds up over time
// is not compared while the period still lasts.
func (c *composer) differs(one *computed) bool {
	return one.value != nil && one.compared != nil && !(c.at.open() && addsUp(one.figure))
}

func (c *composer) cell(one *computed, s scale) *Cell {
	cell := &Cell{Text: emptyText(one.problem), Value: tidied(one.value), ComparedValue: tidied(one.compared), Marks: one.marks, Problem: one.problem}
	if one.value == nil {
		return cell
	}
	cell.Text = s.bare(*one.value)
	if s.quantity == percentage {
		cell.Text = s.text(*one.value)
	}
	if c.differs(one) {
		cell.DifferenceText = new(s.change(*one.value, *one.compared))
	}
	cell.Target = one.shownTarget(s)
	if one.comparable {
		cell.Verdict = verdict(c.definition.better(one.measure.ID, one.figure, one.of), s, *one.value, *one.compared)
	}

	return cell
}

// shownTarget is how a figure stands against its target, null without one.
func (one *computed) shownTarget(s scale) *ShownTarget {
	if one.target == nil || one.value == nil {
		return nil
	}

	return one.target.against(*one.value, s, one.sure)
}

// emptyText stands where a figure would.
func emptyText(problem *Problem) string {
	switch {
	case problem == nil || problem.Code == problemNoReadings:
		return "No readings"
	case problem.Code == problemCalculating:
		return "…"
	}

	return "No figure"
}

func tidied(value *float64) *float64 {
	if value == nil {
		return nil
	}

	return new(devices.Tidy(*value))
}

func percentCovered(from side, there bool) *float64 {
	if !there || from.waiting || len(from.parts) == 0 {
		return nil
	}

	return new(roundTo(from.Covered, 1))
}

func (c *composer) figure(id string, item Figure) ShownFigure {
	measure := c.definition.measure(item.Measure)
	one := c.compute(measure, item.Figure, item.Of, c.covered(measure, item.Of))
	s, label := one.scale(), c.labelOf(one)
	if item.Label != nil {
		label = *item.Label
	} else if isTime(item.Figure) && len(one.readings) > 1 {
		label += ", added up"
	}
	shown := ShownFigure{ID: id, Measure: measure.ID, Label: label, Of: c.ofOf(one), Figure: item.Figure, Text: emptyText(one.problem), Value: tidied(one.value), ComparedValue: tidied(one.compared),
		Marks: one.marks, Problem: one.problem, CoveredPercent: percentCovered(one.current, true), ComparedCoveredPercent: percentCovered(one.before, c.at.before != nil),
		Limit: c.limitOf(one)}
	shown.begins, shown.ends = c.spoken(one, item.Label)
	if s.unit != "" {
		shown.Unit = &s.unit
	}
	if item.Figure == "cost" && one.problem == nil {
		unit := ""
		if one.current.unit != nil {
			unit = *one.current.unit
		}
		shown.Price = new(priceText(measure.Price, unit))
	}
	before := c.at.spoken()
	if slices.Contains(one.marks, markFromEdition) {
		shown.FromEdition = &c.earlier.UUID
	}
	if one.compared != nil {
		shown.ComparedText = new(s.text(*one.compared) + " " + inPeriod(before))
	} else if one.before.problem != nil && one.problem == nil {
		// A note says why.
		shown.ComparedText = new("Not compared with " + before)
	} else if c.at.before != nil && one.problem == nil {
		shown.ComparedText = new("No readings " + inPeriod(before))
	}
	if one.value == nil {
		return shown
	}
	shown.Text = s.text(*one.value)
	if c.differs(one) {
		shown.DifferenceText, shown.DifferencePercent = new(s.difference(*one.value, *one.compared, before)), s.percentOf(*one.value, *one.compared)
	}
	if one.target != nil {
		shown.Target = one.target.against(*one.value, s, one.sure)
	}
	if one.comparable {
		shown.Verdict = verdict(c.definition.better(measure.ID, item.Figure, item.Of), s, *one.value, *one.compared)
	}
	shown.PerDay = c.perDay(one)

	return shown
}

// perDay is a total or a cost for each day, where the two periods have not the same number of them
// (FR-009).
func (c *composer) perDay(one *computed) *ShownPerDay {
	if one.figure != "total" && one.figure != "cost" || c.at.unit == oneDay || c.at.before == nil || c.at.days(false) == c.at.days(true) {
		return nil
	}
	value := new(*one.value / c.at.days(false))
	var compared *float64
	if one.compared != nil {
		compared = new(*one.compared / c.at.days(true))
	}
	s := scaleOf(one.figure, one.unit, value, compared)
	shown := &ShownPerDay{Text: s.perDay(*value)}
	if compared != nil {
		shown.ComparedText = new(s.perDay(*compared) + " " + inPeriod(c.at.spoken()))
		shown.DifferenceText = new(s.difference(*value, *compared, c.at.spoken()))
	}

	return shown
}

func (c *composer) limitOf(one *computed) *ShownLimit {
	if !needsLimit(one.figure) || one.measure.Limit == nil {
		return nil
	}

	return &ShownLimit{Value: one.measure.Limit.Value, Text: limitText(one.measure.Limit.Value, one.readingUnit()), SetBy: one.measure.Limit.SetBy}
}

// readingUnit is the unit of the readings, also for a figure that is not in it, such as a time.
func (one *computed) readingUnit() string {
	for _, from := range []side{one.current, one.before} {
		if from.unit != nil {
			return *from.unit
		}
	}
	for _, from := range []side{one.current, one.before} {
		if from.known != nil {
			return *from.known
		}
	}

	return ""
}

// ofOf names what a figure covers.
func (c *composer) ofOf(one *computed) ShownOf {
	if len(one.readings) == 1 {
		reading := one.readings[0]

		return ShownOf{Name: c.deviceName(reading.DeviceUUID), Devices: 1, DeviceUUID: &reading.DeviceUUID, Reading: c.readingName(one, reading)}
	}
	name := "All " + counted(len(one.readings), "device")
	if one.of != nil && one.of.Group != nil {
		name = c.definition.group(*one.of.Group).Name
	}

	return ShownOf{Name: name, Devices: len(one.readings)}
}

func (c *composer) readingName(one *computed, reading Reading) *string {
	if answer := c.answers[c.question(one.measure, reading, daily, "", false).Key()]; answer != nil && answer.Reading != "" {
		return &answer.Reading
	}

	return nil
}

// labelOf is the platform's name for a figure, where the author gave none.
func (c *composer) labelOf(one *computed) string { return c.label(one.measure, one.figure, one) }

func (c *composer) label(measure *Measure, figure string, one *computed) string {
	name, limit := measure.Name, ""
	if needsLimit(figure) && measure.Limit != nil {
		limit = limitText(measure.Limit.Value, one.readingUnit())
	}
	if time, isShare := strings.CutPrefix(figure, share); isShare {
		return c.label(measure, time, one) + ", part of the time"
	}
	if state := stateOf(figure); state != "" {
		return name + ": " + one.stateLabel(state)
	}
	switch figure {
	case "per_day":
		return name + " a day"
	case "cost":
		return "Cost of " + lowered(name)
	case "average":
		return "Average " + lowered(name)
	case "lowest":
		return "Lowest " + lowered(name)
	case "highest":
		return "Highest " + lowered(name)
	case "highest_bucket":
		return name + ", highest day"
	case "lowest_bucket":
		return name + ", lowest day"
	case "time_above":
		return name + " above " + limit
	case "time_below":
		return name + " below " + limit
	case "average_above":
		return "Average " + lowered(name) + " while above " + limit
	case "average_below":
		return "Average " + lowered(name) + " while below " + limit
	case "times_above":
		return name + ", times it rose above " + limit
	case "changes":
		return name + ", number of changes"
	}

	return name
}

// stateLabel is a state's name in a device's profile. One of two without a name is on or off, as
// on dashboards.
func (one *computed) stateLabel(state string) string {
	for _, from := range []side{one.current, one.before} {
		for _, part := range from.parts {
			if label := part.StateLabel(state); label != "" {
				return label
			}
		}
	}
	switch state {
	case "true":
		return "On"
	case "false":
		return "Off"
	}

	return state
}

// spoken is what stands before and after a figure in a sentence: `Energy was `, or `Temperature
// was above −18 °C for `. A label the author gave stands as it is.
func (c *composer) spoken(one *computed, label *string) (begins, ends string) {
	if label != nil {
		return *label + " was ", ""
	}
	name := one.measure.Name
	limit := ""
	if one.measure.Limit != nil {
		limit = limitText(one.measure.Limit.Value, one.readingUnit())
	}
	time, isShare := strings.CutPrefix(one.figure, share)
	if isShare {
		ends = " of the time"
	}
	where := ""
	switch state := stateOf(time); {
	case state != "":
		where = " in “" + one.stateLabel(state) + "”"
	case time == "time_above":
		where = " above " + limit
	case time == "time_below":
		where = " below " + limit
	}
	never := one.value != nil && *one.value == 0
	switch {
	case where != "" && never:
		return name + " was never" + where, ""
	case where != "" && !isShare:
		return name + " was" + where + " for ", addedUp(len(one.readings))
	case where != "":
		return name + " was" + where + " for ", ends
	case one.figure == "times_above" && never:
		return name + " never rose above " + limit, ""
	case one.figure == "times_above":
		return name + " rose above " + limit + " ", ""
	case one.figure == "changes" && never:
		return name + " never changed", ""
	case one.figure == "changes":
		return name + " changed ", ""
	case one.figure == "highest_bucket":
		return name + " on its highest day was ", ""
	case one.figure == "lowest_bucket":
		return name + " on its lowest day was ", ""
	}

	return c.labelOf(one) + " was ", ""
}

// addedUp says that a time is that of several devices, one after another: two cold stores can be
// too warm for more hours than the month has.
func addedUp(over int) string {
	if over < 2 {
		return ""
	}

	return " added up over " + counted(over, "device")
}

// noun is what a column is about, where a sentence says of what one row has the most.
func (c *composer) noun(one *computed, label *string) string {
	if label != nil {
		return *label
	}
	time, isShare := strings.CutPrefix(one.figure, share)
	part := "The time"
	if isShare {
		part = "The part of the time"
	}
	limit := ""
	if one.measure.Limit != nil {
		limit = limitText(one.measure.Limit.Value, one.readingUnit())
	}
	switch state := stateOf(time); {
	case state != "":
		return part + " in “" + one.stateLabel(state) + "”"
	case time == "time_above":
		return part + " above " + limit
	case time == "time_below":
		return part + " below " + limit
	case one.figure == "times_above":
		return "The number of times above " + limit
	case one.figure == "changes":
		return "The number of changes"
	case one.figure == "highest_bucket":
		return one.measure.Name + " on its highest day"
	case one.figure == "lowest_bucket":
		return one.measure.Name + " on its lowest day"
	}

	return c.labelOf(one)
}
