package reports

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"app/domain/devices"
	"app/support/php"
)

// The figures of a document against numbers worked out by hand. The answers of the runtime are
// made here: what the platform reads is tested with the calculation (tests/feature).

const colombo = "Asia/Colombo"

// none is a day without readings.
var none = math.NaN()

type made map[string]any

func answerFrom(t *testing.T, about made) *devices.PeriodReading {
	t.Helper()
	written, err := json.Marshal(about)
	if err != nil {
		t.Fatal(err)
	}
	answer := &devices.PeriodReading{}
	if err := json.Unmarshal(written, answer); err != nil {
		t.Fatal(err)
	}

	return answer
}

// use is the answer of a meter with one value for each day, or week where it is asked by the week.
func use(t *testing.T, q devices.Question, name string, covered float64, days ...float64) *devices.PeriodReading {
	t.Helper()
	zone, _ := time.LoadLocation(q.Timezone)
	buckets, first, last := []made{}, time.Time{}, time.Time{}
	starts := devices.BucketStarts(q.Bucket, q.From, q.Until, zone)
	for i, value := range days {
		if i >= len(starts) || math.IsNaN(value) {
			continue
		}
		buckets = append(buckets, made{"at": starts[i], "increase": value, "partial": false})
		if first.IsZero() {
			first = starts[i]
		}
		last = starts[i].Add(24*time.Hour - time.Minute)
	}
	numbers := made{"count": 0}
	if len(buckets) > 0 {
		if last.After(q.Until) {
			last = q.Until
		}
		numbers = made{"count": 1440 * len(buckets), "held_ms": 86400000 * len(buckets), "min": 0, "max": 1, "first_at": first, "last_at": last}
	}

	return answerFrom(t, made{"device_uuid": q.Device, "device": name, "reading": "Energy", "kind": "counter", "unit": "kWh", "own_timezone": colombo, "from": q.From, "until": q.Until,
		"started_at": q.From, "covered": covered, "numbers": numbers, "bucket": q.Bucket, "buckets": buckets})
}

func every(day float64, days int) []float64 {
	all := make([]float64, days)
	for i := range all {
		all[i] = day
	}

	return all
}

// silentFrom leaves days out, from the first to the last, both counted from 1.
func silentFrom(days []float64, first, last int) []float64 {
	days = slices.Clone(days)
	for i := first - 1; i < last; i++ {
		days[i] = none
	}

	return days
}

// desk writes a document from answers made by a function, as a calculation does.
type desk struct {
	t          *testing.T
	definition *Definition
	texts      Texts
	period     string
	now        time.Time
	alerts     *alertsRead
	answer     func(q devices.Question) *devices.PeriodReading
}

func newDesk(t *testing.T, pages ...any) *desk {
	t.Helper()
	sent := document()
	sent["targets"] = []any{}
	sent["pages"] = pages

	return &desk{t: t, definition: parsed(t, sent), texts: Texts{}, period: "2026-11-01", now: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
}

func parsed(t *testing.T, sent map[string]any) *Definition {
	t.Helper()
	raw, err := json.Marshal(sent)
	if err != nil {
		t.Fatal(err)
	}
	value, _ := php.Decode(raw)
	definition, invalid := parse(value, "definition")
	if invalid.Any() {
		t.Fatal(string(invalid.Response().Body))
	}

	return definition
}

func (d *desk) write() (*composer, *Content) {
	d.t.Helper()
	zone, err := time.LoadLocation(colombo)
	if err != nil {
		d.t.Fatal(err)
	}
	first, _ := dayOf(d.period)
	period := span{first, first.AddDate(0, 1, -1)}
	if d.definition.Period.Unit == "week" {
		period.last = first.AddDate(0, 0, 6)
	}
	answers := map[string]*devices.PeriodReading{}
	for range 5 {
		c := &composer{definition: d.definition, texts: d.texts, at: frameOf(d.definition, period, zone, d.now), organization: "Example Foods", answers: answers, alerts: d.alerts}
		content := c.compose()
		left := c.missing()
		if len(left) == 0 {
			return c, content
		}
		for _, q := range left {
			answers[q.Key()] = d.answer(q)
		}
	}
	d.t.Fatal("a document that never has all it asks for")

	return nil, nil
}

func (d *desk) page(id string) ContentPage {
	d.t.Helper()
	_, content := d.write()

	return pageOf(d.t, content, id)
}

func pageOf(t *testing.T, content *Content, id string) ContentPage {
	t.Helper()
	at := slices.IndexFunc(content.Pages, func(page ContentPage) bool { return page.ID == id })
	if at < 0 {
		t.Fatalf("there is no page %s", id)
	}

	return content.Pages[at]
}

func said(text *string) string {
	if text == nil {
		return "null"
	}

	return *text
}

func same(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s is %q, not %q", what, got, want)
	}
}

func isNovember(q devices.Question) bool {
	return q.From.Equal(time.Date(2026, 10, 31, 18, 30, 0, 0, time.UTC))
}

// Line 1 uses 100 kWh a day in November and 110 in October, line 2 uses 50 in both.
func steadyMeters(t *testing.T) func(q devices.Question) *devices.PeriodReading {
	return func(q devices.Question) *devices.PeriodReading {
		days, value, name := 31, 110.0, "Line 1"
		if isNovember(q) {
			days, value = 30, 100
		}
		if q.Device == lineTwo {
			value, name = 50, "Line 2"
		}

		return use(t, q, name, 100, every(value, days)...)
	}
}

func figuresOn(items ...any) map[string]any {
	return map[string]any{"id": "one", "component": "figures", "items": items}
}

func energyOf(figure string, of any) map[string]any {
	return map[string]any{"measure": "energy", "figure": figure, "of": of}
}

func TestATotalIsAddedOverItsDevicesAndGivenPerDayWhereTheMonthsDiffer(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", nil), energyOf("cost", nil), energyOf("per_day", nil), energyOf("total", map[string]any{"device": lineTwo})))
	d.answer = steadyMeters(t)
	shown := d.page("one").Figures

	// November: 30 × (100 + 50) = 4,500. October: 31 × (110 + 50) = 4,960. −460 is −9.3%.
	total := shown[0]
	same(t, "the total", total.Text, "4,500 kWh")
	same(t, "October's total", said(total.ComparedText), "4,960 kWh in October")
	same(t, "the difference", said(total.DifferenceText), "9.3% less than October")
	if *total.DifferencePercent != -9.3 || total.Of.Name != "All 2 devices" || total.Of.Devices != 2 || len(total.Marks) != 0 || total.Verdict != nil {
		t.Errorf("the total is %+v", total)
	}
	// A day: 150 against 160, −6.25%.
	same(t, "a day", total.PerDay.Text, "150 kWh a day")
	same(t, "a day in October", said(total.PerDay.ComparedText), "160 kWh a day in October")
	same(t, "the difference for a day", said(total.PerDay.DifferenceText), "6.3% less than October")
	same(t, "the use a day", shown[2].Text, "150 kWh")
	// 4,500 × 0.21 = 945 and 4,960 × 0.21 = 1,041.60, at the same price.
	same(t, "the cost", shown[1].Text, "945 EUR")
	same(t, "October's cost", said(shown[1].ComparedText), "1,042 EUR in October")
	same(t, "the price", said(shown[1].Price), "At 0.21 EUR for each kWh")
	same(t, "one device", shown[3].Text+" of "+shown[3].Of.Name, "1,500 kWh of Line 2")
	same(t, "its difference", said(shown[3].DifferenceText), "3.2% less than October")
	if said(shown[3].Of.DeviceUUID) != lineTwo || said(shown[3].Of.Reading) != "Energy" {
		t.Errorf("one device is named as %+v", shown[3].Of)
	}
}

// A day's part of a total counts every day of the period, and a day without readings as well: the
// use of it stands on the day the meter reports again.
func TestAnOutageInsideThePeriodIsMarkedAndChangesNoTotal(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", map[string]any{"device": lineOne}), energyOf("per_day", map[string]any{"device": lineOne})),
		map[string]any{"id": "days", "component": "trend", "measure": "energy", "series": []any{map[string]any{"device": lineOne}}})
	steady := steadyMeters(t)
	d.answer = func(q devices.Question) *devices.PeriodReading {
		if isNovember(q) && q.Device == lineOne {
			days := silentFrom(every(100, 30), 11, 12)
			days[12] = 300

			return use(t, q, "Line 1", 93.3, days...)
		}

		return steady(q)
	}
	c, content := d.write()
	shown := pageOf(t, content, "one").Figures
	same(t, "the total", shown[0].Text, "3,000 kWh")
	same(t, "the use a day", shown[1].Text, "100 kWh")
	if !slices.Equal(shown[0].Marks, []string{markAfterGap}) {
		t.Errorf("the marks are %v", shown[0].Marks)
	}
	about := pageOf(t, content, "about")
	if !slices.ContainsFunc(about.Notes, func(one Note) bool {
		return one.Code == markAfterGap && one.Message == "Line 1 sent nothing from 11 November to 12 November, and what it used then counts on 13 November." &&
			slices.Equal(one.Measures, []string{shown[0].Measure}) && slices.Equal(one.Devices, []string{"Line 1"})
	}) {
		t.Errorf("the notes are %v", about.Notes)
	}
	points := pageOf(t, content, "days").Trend.Series[0].Points
	if len(points) != 30 || points[10].Value != nil || points[11].Value != nil || *points[12].Value != 300 {
		t.Errorf("the bars are %v", points)
	}
	if !c.complete() {
		t.Error("the document asks for more")
	}
}

// A trend by the week says of whole weeks that nothing came, and nothing of the days between two
// Mondays.
func TestWeeksOfSilence(t *testing.T) {
	d := newDesk(t, map[string]any{"id": "weeks", "component": "trend", "measure": "energy", "bucket": "1w", "series": []any{map[string]any{"device": lineOne}}})
	var week float64
	d.answer = func(q devices.Question) *devices.PeriodReading {
		return use(t, q, "Line 1", 100, 700, 700, week, 1400, 700, 100)
	}
	for _, week = range []float64{700, math.NaN()} {
		_, content := d.write()
		about, marks := pageOf(t, content, "about"), pageOf(t, content, "weeks").Trend.Marks
		if silent := math.IsNaN(week); silent != slices.Contains(marks, markAfterGap) || silent != slices.ContainsFunc(about.Notes, func(one Note) bool {
			return one.Message == "Line 1 sent nothing from 9 November to 15 November, and what it used then counts in the week from 16 November."
		}) {
			t.Errorf("silent %v: the marks are %v and the notes %v", silent, marks, about.Notes)
		}
	}
}

// What was used while a meter was silent at the end of a month counts in the next: neither month
// is called better.
func TestAnOutageAcrossTheEndOfAPeriodTakesTheVerdictAway(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", map[string]any{"group": "g1"})))
	d.definition.Targets = []Target{{Measure: "energy", Figure: "total", Group: new("g1"), Value: new(3100.0), Better: "lower", For: "month"}}
	d.answer = steadyMeters(t)
	shown := d.page("one").Figures[0]
	same(t, "the verdict", said(shown.Verdict), "better")
	same(t, "the target", shown.Target.DifferenceText, "100 kWh under target")
	if shown.Target.Met == nil || !*shown.Target.Met {
		t.Errorf("the target is %+v", shown.Target)
	}

	steady := d.answer
	d.answer = func(q devices.Question) *devices.PeriodReading {
		if isNovember(q) && q.Device == lineOne {
			return use(t, q, "Line 1", 93.3, silentFrom(every(100, 30), 29, 30)...)
		}

		return steady(q)
	}
	c, content := d.write()
	shown = pageOf(t, content, "one").Figures[0]
	if shown.Verdict != nil || shown.Target.Met != nil || !slices.Contains(shown.Marks, markAfterGap) {
		t.Errorf("after a silence at the end the figure is %+v, its target %+v", shown, shown.Target)
	}
	same(t, "the target", shown.Target.DifferenceText, "300 kWh under target")
	if !slices.ContainsFunc(c.noted, func(note Note) bool { return strings.HasPrefix(note.Message, "Line 1 was silent when November ended.") }) {
		t.Errorf("the notes are %v", c.noted)
	}
}

func TestFewReadingsAreMarkedAndNothingIsCalledBetter(t *testing.T) {
	for _, thin := range []string{"this month", "the month before"} {
		d := newDesk(t, figuresOn(energyOf("total", map[string]any{"group": "g1"})))
		d.definition.Targets = []Target{{Measure: "energy", Figure: "total", Group: new("g1"), Value: new(3100.0), Better: "lower", For: "month"}}
		d.answer = func(q devices.Question) *devices.PeriodReading {
			covered, days := 100.0, 31
			if isNovember(q) {
				days = 30
			}
			if isNovember(q) == (thin == "this month") {
				covered = 89.9
			}

			return use(t, q, "Line 1", covered, every(100, days)...)
		}
		shown := d.page("one").Figures[0]
		if shown.Verdict != nil || !slices.Equal(shown.Marks, []string{markLowCoverage}) {
			t.Errorf("%s is thin: %+v", thin, shown)
		}
		// The target asks only for this month's readings.
		if (shown.Target.Met == nil) != (thin == "this month") {
			t.Errorf("%s is thin, and the target is %+v", thin, shown.Target)
		}
	}
}

func TestADeviceWithoutReadingsKeepsItsRowAndIsNotZero(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", nil), energyOf("total", map[string]any{"device": lineTwo})),
		map[string]any{"id": "two", "component": "comparison", "rows": "devices", "combined": true, "order_by": 0, "columns": []any{map[string]any{"measure": "energy", "figure": "total"}}})
	steady := steadyMeters(t)
	d.answer = func(q devices.Question) *devices.PeriodReading {
		if q.Device == lineTwo {
			return use(t, q, "Line 2", 0)
		}

		return steady(q)
	}
	_, content := d.write()
	shown := pageOf(t, content, "one").Figures
	same(t, "the total of the others", shown[0].Text, "3,000 kWh")
	if !slices.Contains(shown[0].Marks, markLowCoverage) || *shown[0].CoveredPercent != 50 {
		t.Errorf("the total is %+v", shown[0])
	}
	same(t, "the one without", shown[1].Text, "No readings")
	if shown[1].Value != nil || shown[1].DifferenceText != nil || shown[1].Problem == nil || shown[1].Problem.Code != problemNoReadings {
		t.Errorf("the one without readings is %+v", shown[1])
	}
	rows := pageOf(t, content, "two").Comparison
	if len(rows.Rows) != 2 || rows.Rows[1].Name != "Line 2" || rows.Rows[1].Cells[0].Value != nil || rows.Rows[1].Cells[0].Text != "No readings" {
		t.Errorf("the rows are %+v", rows.Rows)
	}
	same(t, "the last row", rows.Combined.Name+" "+rows.Combined.Cells[0].Text, "All devices 3,000")
}

func TestTheDifferenceToNothingHasNoPercentage(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", map[string]any{"device": lineOne})))
	d.answer = func(q devices.Question) *devices.PeriodReading {
		if isNovember(q) {
			return use(t, q, "Line 1", 100, every(2, 30)...)
		}

		return use(t, q, "Line 1", 100, every(0, 31)...)
	}
	shown := d.page("one").Figures[0]
	same(t, "the difference", said(shown.DifferenceText), "60 kWh more than October")
	same(t, "October", said(shown.ComparedText), "0 kWh in October")
	if shown.DifferencePercent != nil {
		t.Errorf("there is a percentage: %v", *shown.DifferencePercent)
	}
}

// Devices whose own days start elsewhere share one note.
func TestDevicesOfOneZoneShareANote(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", nil)))
	steady := steadyMeters(t)
	d.answer = func(q devices.Question) *devices.PeriodReading {
		answer := steady(q)
		if answer != nil {
			answer.OwnTimezone, answer.Kind = "Europe/Oslo", kindCounter
		}

		return answer
	}
	_, content := d.write()
	notes := []string{}
	for _, note := range pageOf(t, content, "about").Notes {
		if note.Code == markOtherDays {
			notes = append(notes, note.Message)
		}
	}
	if len(notes) != 1 || !strings.Contains(notes[0], " and ") || !strings.Contains(notes[0], "start at midnight in Europe/Oslo on their own pages, and in ") {
		t.Errorf("the notes are %q", notes)
	}
}

func TestAChangedUnitIsAProblemAndNotAFigure(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", nil)))
	steady := steadyMeters(t)
	d.answer = func(q devices.Question) *devices.PeriodReading {
		if isNovember(q) && q.Device == lineTwo {
			return answerFrom(t, made{"device_uuid": q.Device, "device": "Line 2", "problem": made{"code": "unit_changed", "message": "The unit of Line 2's reading changed in this period."}})
		}

		return steady(q)
	}
	c, content := d.write()
	shown := pageOf(t, content, "one").Figures[0]
	if shown.Value != nil || shown.Text != "No figure" || shown.Problem == nil || shown.Problem.Code != devices.ProblemUnitChanged {
		t.Errorf("the total is %+v", shown)
	}
	blocks, _, err := c.remarks(content, &calculationRow{Status: calculationReady}, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 1 || blocks[0].Code != "figure_problem" || said(blocks[0].PageID) != "one" {
		t.Errorf("the blocks are %+v", blocks)
	}
}

// Of a month that still lasts, what is added is not set against a whole one: only a day is.
func TestAnUnfinishedPeriodIsComparedByTheDay(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", map[string]any{"group": "g1"})))
	d.definition.Targets = []Target{{Measure: "energy", Figure: "total", Group: new("g1"), Value: new(3100.0), Better: "lower", For: "month"}}
	zone, _ := time.LoadLocation(colombo)
	d.now = time.Date(2026, 11, 11, 0, 0, 0, 0, zone)
	d.answer = func(q devices.Question) *devices.PeriodReading {
		if isNovember(q) {
			if !q.Until.Equal(d.now) {
				t.Errorf("it is read until %s", q.Until)
			}

			return use(t, q, "Line 1", 100, every(100, 10)...)
		}

		return use(t, q, "Line 1", 100, every(110, 31)...)
	}
	c, content := d.write()
	shown := pageOf(t, content, "one").Figures[0]
	same(t, "the total", shown.Text, "1,000 kWh")
	if shown.DifferenceText != nil || shown.Verdict != nil || shown.Target.Met != nil {
		t.Errorf("an unfinished month is judged: %+v", shown)
	}
	same(t, "a day", shown.PerDay.Text+", "+said(shown.PerDay.DifferenceText), "100 kWh a day, 9.1% less than October")
	if content.Period.CountedUntil == nil {
		t.Error("the document does not say until when it counts")
	}
	_, warnings, err := c.remarks(content, &calculationRow{Status: calculationReady}, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || warnings[0].Message != "November 2026 ends in 21 days." {
		t.Errorf("the warnings are %+v", warnings)
	}
}

// numbersOf is the answer of a temperature: its sums over the period and on each side of 8 °C.
func numbersOf(t *testing.T, q devices.Question, name string, about made) *devices.PeriodReading {
	t.Helper()
	about["first_at"], about["last_at"] = q.From, q.Until.Add(-time.Minute)

	return answerFrom(t, made{"device_uuid": q.Device, "device": name, "reading": "Temperature", "kind": "number", "unit": "°C", "own_timezone": colombo, "from": q.From, "until": q.Until,
		"started_at": q.From, "covered": 100, "numbers": about})
}

func TestTemperaturesAreComparedInDegrees(t *testing.T) {
	air := func(figure string, of any) map[string]any {
		return map[string]any{"measure": "air", "figure": figure, "of": of}
	}
	d := newDesk(t, figuresOn(air("average", nil), air("lowest", nil), air("highest", nil), air("time_above", nil)),
		map[string]any{"id": "two", "component": "figures", "items": []any{air("share:time_above", nil), air("times_above", nil), air("average_above", map[string]any{"device": store})}})
	d.answer = func(q devices.Question) *devices.PeriodReading {
		about := made{"count": 100, "sum": 400, "min": 2.5, "max": 9.4, "held_ms": 100 * 3600000, "held_sum": 4 * 360000,
			"limit": made{"above": made{"count": 10, "sum": 85, "held_ms": 7800000, "held_sum": 1}, "below": made{"count": 90, "sum": 315, "held_ms": 352200000}, "crossed_up": 3}}
		if q.Device == lineOne {
			// Twice as many readings, and still one half of the average.
			about = made{"count": 200, "sum": 1200, "min": 5.0, "max": 7.0, "held_ms": 100 * 3600000, "held_sum": 6 * 360000,
				"limit": made{"above": made{"count": 0}, "below": made{"count": 200, "sum": 1200, "held_ms": 360000000}, "crossed_up": 0}}
		}
		if !isNovember(q) {
			about["min"], about["max"] = 3.0, 8.9
		}

		return numbersOf(t, q, map[string]string{store: "Store", lineOne: "Line 1"}[q.Device], about)
	}
	_, content := d.write()
	one, two := pageOf(t, content, "one").Figures, pageOf(t, content, "two").Figures
	// (400 ÷ 100 + 1,200 ÷ 200) ÷ 2 = 5
	same(t, "the average", one[0].Text+", "+said(one[0].DifferenceText), "5 °C, the same as October")
	same(t, "the lowest", one[1].Text+", "+said(one[1].DifferenceText), "2.5 °C, 0.5 °C lower than October")
	same(t, "the highest", one[2].Text+", "+said(one[2].DifferenceText), "9.4 °C, 0.5 °C higher than October")
	if one[1].DifferencePercent != nil {
		t.Error("a temperature has a percentage")
	}
	same(t, "the time above", one[3].Label+": "+one[3].Text, "Air above 8 °C, added up: 2 h 10 min")
	if one[3].Limit == nil || one[3].Limit.Text != "8 °C" || !slices.Equal(one[3].Marks, []string{markUnconfirmed}) {
		t.Errorf("the time above is %+v", one[3])
	}
	// 7,800 s of 2 × 360,000 s are 1.08%.
	same(t, "the part of the time", two[0].Text, "1.1%")
	same(t, "the times", two[1].Text+", "+said(two[1].DifferenceText), "3 times, the same as October")
	same(t, "the average above", two[2].Text, "8.5 °C")
}

func TestGroupsAddUpToTheTotalAndOthersStandLast(t *testing.T) {
	d := newDesk(t, map[string]any{"id": "two", "component": "comparison", "rows": "groups", "combined": true, "order_by": nil,
		"columns": []any{map[string]any{"measure": "energy", "figure": "total"}}})
	d.definition.Groups = d.definition.Groups[1:]
	d.answer = steadyMeters(t)
	shown := d.page("two").Comparison
	if len(shown.Rows) != 2 || shown.Rows[0].Name != "Line 2" || shown.Rows[1].Name != otherDevices || shown.Rows[1].Group != nil {
		t.Fatalf("the rows are %+v", shown.Rows)
	}
	if total := *shown.Rows[0].Cells[0].Value + *shown.Rows[1].Cells[0].Value; total != *shown.Combined.Cells[0].Value {
		t.Errorf("the groups add up to %v of %v", total, *shown.Combined.Cells[0].Value)
	}
	device := shown.Rows[1].Devices[0]
	same(t, "the device inside", device.Name+" "+device.Cells[0].Text+" "+said(device.Reading), "Line 1 3,000 Energy")
	if shown.Bars == nil || shown.Bars.Lowest != 0 || shown.Bars.Highest != 4000 || shown.Shares != nil {
		t.Errorf("the bars are %+v", shown.Bars)
	}
}

func TestRowsAreOrderedByWhatTheAuthorChose(t *testing.T) {
	page := func(order any) *desk {
		d := newDesk(t, map[string]any{"id": "two", "component": "comparison", "rows": "groups", "order_by": order,
			"columns": []any{map[string]any{"measure": "energy", "figure": "total"}}})
		d.answer = steadyMeters(t)
		// Line 1 is 3% over its target and line 2 is 50% over.
		d.definition.Targets = []Target{{Measure: "energy", Figure: "total", Group: new("g1"), Value: new(2900.0), Better: "lower", For: "month"},
			{Measure: "energy", Figure: "total", Group: new("g2"), Value: new(1000.0), Better: "lower", For: "month"}}

		return d
	}
	for want, order := range map[string]any{"Line 1, Line 2": 0, "Line 2, Line 1": "target"} {
		d := page(order)
		shown := d.page("two").Comparison
		same(t, "the order", shown.Rows[0].Name+", "+shown.Rows[1].Name, want)
	}
	// One without a value is last, whatever the order.
	d := page(0)
	steady := d.answer
	d.answer = func(q devices.Question) *devices.PeriodReading {
		if q.Device == lineOne {
			return use(t, q, "Line 1", 0)
		}

		return steady(q)
	}
	same(t, "the last row", d.page("two").Comparison.Rows[1].Name, "Line 1")
}

// states is the answer of a machine: how long it ran, stood and was unknown, one after the other.
func states(t *testing.T, q devices.Question, name string, on, off, unknown time.Duration) *devices.PeriodReading {
	t.Helper()
	first, second, third := q.From.Add(on), q.From.Add(on+off), q.From.Add(on+off+unknown)

	return answerFrom(t, made{"device_uuid": q.Device, "device": name, "reading": "Running", "kind": "state", "own_timezone": colombo, "from": q.From, "until": q.Until, "started_at": q.From,
		"covered": 100 * float64(on+off) / float64(on+off+unknown), "changes": 1,
		"states": []made{{"state": "true", "label": "Runs", "known": true, "seconds": on.Seconds()}, {"state": "false", "label": "Stands", "known": true, "seconds": off.Seconds()},
			{"state": "", "label": "", "known": false, "seconds": unknown.Seconds()}},
		"spans": []made{{"state": "true", "label": "Runs", "known": true, "from": q.From, "to": first}, {"state": "false", "label": "Stands", "known": true, "from": first, "to": second},
			{"known": false, "from": second, "to": third}}})
}

func TestTimesInAStateAreAddedAndDrawn(t *testing.T) {
	d := newDesk(t, map[string]any{"id": "ran", "component": "times", "measure": "running", "figure": "time_in:true", "rows": "devices", "when": true},
		map[string]any{"id": "lines", "component": "times", "measure": "running", "figure": "time_in:true", "rows": "groups"},
		figuresOn(map[string]any{"measure": "running", "figure": "share:time_in:true"}, map[string]any{"measure": "running", "figure": "changes"},
			map[string]any{"measure": "running", "figure": "time_in:true"}, map[string]any{"measure": "running", "figure": "time_in:true", "of": map[string]any{"device": lineOne}}))
	d.definition.Groups[0].Name, d.definition.Groups[0].DeviceUUIDs, d.definition.Groups = "Plant", []string{lineOne, lineTwo}, d.definition.Groups[:1]
	d.answer = func(q devices.Question) *devices.PeriodReading {
		if q.Device == lineOne {
			return states(t, q, "Line 1", 100*time.Hour, 300*time.Hour, 0)
		}

		return states(t, q, "Line 2", 200*time.Hour, 0, 200*time.Hour)
	}
	_, content := d.write()
	shown := pageOf(t, content, "ran").Times
	same(t, "the label", shown.Label, "Running: Runs")
	same(t, "the longest", shown.Rows[0].Name+" "+shown.Rows[0].Text, "Line 2 8 d 8 h")
	same(t, "the sum", shown.Combined.Text, "12 d 12 h")
	if spans := shown.Rows[0].Spans; len(spans) != 2 || !*spans[0].So || spans[1].So != nil {
		t.Errorf("when it ran is %+v", spans)
	}
	// 300 of the 600 hours the readings cover, not of all 800.
	same(t, "the part of the time", pageOf(t, content, "one").Figures[0].Text, "50.0%")
	same(t, "the changes", pageOf(t, content, "one").Figures[1].Text, "2 times")
	// Two machines can run for more hours than the month has, so the words say what the figure is.
	all, single := pageOf(t, content, "one").Figures[2], pageOf(t, content, "one").Figures[3]
	same(t, "the time of both", all.Label+": "+all.Text, "Running: Runs, added up: 12 d 12 h")
	same(t, "the time of both in a sentence", all.begins+all.Text+all.ends, "Running was in “Runs” for 12 d 12 h added up over 2 devices")
	same(t, "the time of one", single.Label+": "+single.Text+single.ends, "Running: Runs: 4 d 4 h")
	same(t, "the message about one", pageOf(t, content, "ran").Message.Text, "Line 2 was in “Runs” for 8 d 8 h")
	same(t, "the message about a group", pageOf(t, content, "lines").Message.Text, "Plant was in “Runs” for 12 d 12 h added up over 2 devices")
}

func TestADocumentIsReadAsItWasWritten(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", nil)), map[string]any{"id": "days", "component": "trend", "measure": "energy", "compared": true},
		map[string]any{"id": "ran", "component": "times", "measure": "running", "figure": "time_in:true", "rows": "devices", "when": true})
	meters := steadyMeters(t)
	d.answer = func(q devices.Question) *devices.PeriodReading {
		if q.Parameter == running {
			return states(t, q, "Line", 100*time.Hour, 300*time.Hour, time.Hour)
		}

		return meters(q)
	}
	_, content := d.write()
	written, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	read := &Content{}
	if err := json.Unmarshal(written, read); err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(read)
	if string(again) != string(written) {
		t.Errorf("read and written again it is\n%s\nnot\n%s", again, written)
	}
}
