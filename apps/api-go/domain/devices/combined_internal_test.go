package devices

import (
	"encoding/json"
	"testing"
	"time"
)

// How several devices come to one figure, against numbers worked out by hand.

func partOf(t *testing.T, written string) *PeriodReading {
	t.Helper()
	part := &PeriodReading{}
	if err := json.Unmarshal([]byte(written), part); err != nil {
		t.Fatal(err)
	}

	return part
}

func combinedAs(t *testing.T, figure string, want float64, parts ...*PeriodReading) Combined {
	t.Helper()
	found := Combine(figure, parts)
	if found.Value == nil {
		t.Errorf("%s has no value", figure)
	} else if round(*found.Value, 6) != round(want, 6) {
		t.Errorf("%s is %v, not %v", figure, *found.Value, want)
	}

	return found
}

func TestEachFigureHasItsRuleForSeveralDevices(t *testing.T) {
	warm := partOf(t, `{"kind": "number", "covered": 100, "numbers": {"count": 10, "sum": 60, "min": 2, "max": 9, "held_ms": 100000, "held_sum": 700,
		"limit": {"above": {"count": 2, "sum": 17, "held_ms": 30000}, "below": {"count": 8, "sum": 43, "held_ms": 70000}, "crossed_up": 3}}}`)
	// Ten times as many readings weigh no more.
	cold := partOf(t, `{"kind": "number", "covered": 80, "numbers": {"count": 100, "sum": 200, "min": -1, "max": 4, "held_ms": 80000, "held_sum": 160,
		"limit": {"above": {"count": 0}, "below": {"count": 100, "sum": 200, "held_ms": 80000}, "crossed_up": 0}}}`)
	for figure, want := range map[string]float64{"average": 4, "average_over_time": 4.5, "lowest": -1, "highest": 9, "time_above": 30, "time_below": 150, "times_above": 3,
		"share:time_above": 30.0 / 180 * 100, "share:time_below": 150.0 / 180 * 100} {
		if found := combinedAs(t, figure, want, warm, cold); found.Covered != 90 || found.Without != 0 {
			t.Errorf("%s covers %+v", figure, found)
		}
	}
	combinedAs(t, "average_above", 8.5, warm)
	combinedAs(t, "average_below", 43.0/8, warm)

	first := partOf(t, `{"kind": "counter", "covered": 100, "numbers": {"count": 3, "min": 0, "max": 1}, "buckets": [{"at": "2026-11-01T00:00:00Z", "increase": 10},
		{"at": "2026-11-02T00:00:00Z", "increase": 40}, {"at": "2026-11-03T00:00:00Z", "increase": 5}]}`)
	second := partOf(t, `{"kind": "counter", "covered": 100, "numbers": {"count": 3, "min": 0, "max": 1}, "buckets": [{"at": "2026-11-01T00:00:00Z", "increase": 50},
		{"at": "2026-11-02T00:00:00Z", "increase": 1}, {"at": "2026-11-03T00:00:00Z", "increase": 5}]}`)
	// The highest day of both is the first, 60, and not 40 + 50.
	for figure, want := range map[string]float64{"total": 111, "highest_bucket": 60, "lowest_bucket": 10} {
		combinedAs(t, figure, want, first, second)
	}

	ran := partOf(t, `{"kind": "state", "covered": 100, "changes": 4, "states": [{"state": "true", "known": true, "seconds": 60}, {"state": "false", "known": true, "seconds": 40}]}`)
	half := partOf(t, `{"kind": "state", "covered": 50, "changes": 2, "states": [{"state": "true", "known": true, "seconds": 50}, {"known": false, "seconds": 50}]}`)
	for figure, want := range map[string]float64{"time_in:true": 110, "time_in:false": 40, "changes": 6, "share:time_in:true": 110.0 / 150 * 100} {
		combinedAs(t, figure, want, ran, half)
	}
}

func TestADeviceWithoutReadingsIsNotCountedAsZero(t *testing.T) {
	none := partOf(t, `{"kind": "number", "covered": 0, "numbers": {"count": 0}}`)
	some := partOf(t, `{"kind": "number", "covered": 100, "numbers": {"count": 2, "sum": 8, "min": 3, "max": 5}}`)
	if found := combinedAs(t, "average", 4, none, some); found.Without != 1 || found.Covered != 50 {
		t.Errorf("one of two without readings is %+v", found)
	}
	combinedAs(t, "lowest", 3, none, some)
	if found := Combine("average", []*PeriodReading{none}); found.Value != nil || found.Without != 1 {
		t.Errorf("no readings at all are %+v", found)
	}
	if found := Combine("total", nil); found.Value != nil {
		t.Errorf("no devices are %+v", found)
	}
}

// The use of a day that one meter was silent on stands in a later one, so the sum of that day is cut.
func TestADayThatOneMeterMissesIsCut(t *testing.T) {
	first := partOf(t, `{"kind": "counter", "numbers": {"count": 2}, "buckets": [{"at": "2026-11-01T00:00:00Z", "increase": 10}, {"at": "2026-11-02T00:00:00Z", "increase": 10}]}`)
	second := partOf(t, `{"kind": "counter", "numbers": {"count": 1}, "buckets": [{"at": "2026-11-02T00:00:00Z", "increase": 30}]}`)
	buckets := BucketsOf([]*PeriodReading{first, second})
	if len(buckets) != 2 || !buckets[0].Partial || buckets[1].Partial || buckets[1].Increase != 40 {
		t.Errorf("the days are %+v", buckets)
	}
	combinedAs(t, "lowest_bucket", 40, first, second)
}

func TestTheComparisonAndAReportHaveOneFigure(t *testing.T) {
	part := partOf(t, `{"kind": "counter", "covered": 100, "numbers": {"count": 3}, "buckets": [{"at": "2026-11-01T00:00:00Z", "increase": 0.1}, {"at": "2026-11-02T00:00:00Z", "increase": 0.2}]}`)
	compared := &comparison{kind: kindCounter, series: []*comparedSeries{part.series()}}
	value, _ := numericValue(itemsOf(field(compared.counterFigures()[0], "values"))[0])
	if total := Combine("total", []*PeriodReading{part}); value != tidy(*total.Value) {
		t.Errorf("the comparison has %v and a report %v", value, *total.Value)
	}
}

func TestBucketsBeginOnTheCalendarOfTheZone(t *testing.T) {
	london, _ := time.LoadLocation("Europe/London")
	from := time.Date(2026, 10, 25, 0, 0, 0, 0, london)
	if hours := BucketStarts("1h", from, from.AddDate(0, 0, 1), london); len(hours) != 25 {
		t.Errorf("the day the clocks go back has %d hours", len(hours))
	}
	days := BucketStarts("1d", from, from.AddDate(0, 0, 2), london)
	if len(days) != 2 || days[1].Sub(days[0]) != 25*time.Hour {
		t.Errorf("the days begin at %v", days)
	}
	// November 2026 begins on a Sunday, in the week of 26 October.
	weeks := BucketStarts("1w", time.Date(2026, 11, 1, 0, 0, 0, 0, london), time.Date(2026, 12, 1, 0, 0, 0, 0, london), london)
	if len(weeks) != 6 || weeks[0].Day() != 26 || weeks[0].Weekday() != time.Monday {
		t.Errorf("the weeks begin at %v", weeks)
	}
}

func TestASilenceAcrossAnEndIsFound(t *testing.T) {
	read := func(first, last string, count int) *PeriodReading {
		return partOf(t, `{"kind": "counter", "from": "2026-11-01T00:00:00Z", "until": "2026-12-01T00:00:00Z", "started_at": "2026-11-01T00:00:00Z",
			"numbers": {"count": `+string(mustJSON(count))+`, "held_ms": 2592000000, "first_at": "`+first+`", "last_at": "`+last+`"}}`)
	}
	steady := read("2026-11-01T00:01:00Z", "2026-11-30T23:59:00Z", 43200)
	if steady.AcrossStart() || steady.AcrossEnd() {
		t.Error("a meter that reports every minute was silent")
	}
	if late := read("2026-11-02T00:00:00Z", "2026-11-30T12:00:00Z", 43200); !late.AcrossStart() || !late.AcrossEnd() {
		t.Error("a day without readings at an end is not found")
	}
	// One that reports once a day is not silent for half of one.
	if daily := read("2026-11-01T12:00:00Z", "2026-11-30T12:00:00Z", 30); daily.AcrossStart() || daily.AcrossEnd() {
		t.Error("a meter that reports daily was silent")
	}
}

func mustJSON(value any) []byte {
	written, _ := json.Marshal(value)

	return written
}
