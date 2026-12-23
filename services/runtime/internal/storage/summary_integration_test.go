package storage

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
)

type summarySample struct {
	minute  float64
	value   any
	quality string
	unit    string
}

// summaryOf stores samples at minutes after a fixed start and summarizes [from, to).
func summaryOf(t *testing.T, samples []summarySample, from, to float64, limit *float64) (Summary, time.Time, error) {
	t.Helper()
	store, ctx, organization := historyStore(t)
	definition := devices.Definition{DeviceUUID: UUID(), OrganizationUUID: organization, ConfigurationUUID: UUID()}
	if err := store.Apply(ctx, definition, 1, "device.applied.v1"); err != nil {
		t.Fatal(err)
	}
	parameter := UUID()
	start := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Hour)
	at := func(minute float64) time.Time { return start.Add(time.Duration(minute * float64(time.Minute))) }
	for _, sample := range samples {
		unit, quality := sample.unit, sample.quality
		if unit == "" {
			unit = "kW"
		}
		if quality == "" {
			quality = "good"
		}
		persistReading(t, store, definition, devices.Reading{ParameterUUID: parameter, DataType: "number", Value: sample.value, Unit: &unit, Quality: quality,
			ObservedAt: at(sample.minute), ReceivedAt: at(sample.minute), TimestampSource: "source"})
	}
	summary, err := store.Summary(ctx, organization, definition.DeviceUUID, parameter, at(from), at(to), limit)
	return summary, start, err
}

func near(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-6 {
		if got == nil {
			t.Errorf("%s is missing, want %v", name, want)
			return
		}
		t.Errorf("%s = %v, want %v", name, *got, want)
	}
}

func TestSummaryHoldsEachReadingUntilTheNextOrThePause(t *testing.T) {
	limit := 8.0
	// Readings a minute apart, so a pause is longer than three minutes. The reading at
	// minute 3 holds for three of the seventeen minutes to the next one.
	summary, start, err := summaryOf(t, []summarySample{
		{minute: -1, value: 100.0}, // before the range
		{minute: 0, value: 4.0},
		{minute: 1, value: 8.0}, // equal to the limit counts as above
		{minute: 2, value: 10.0},
		{minute: 3, value: 6.0},
		{minute: 20, value: 12.0}, // after the pause: no crossing
		{minute: 21, value: 2.0},
		{minute: 21.5, value: 9.0, quality: "uncertain"}, // not a good reading
		{minute: 22, value: 2.0},
		{minute: 30, value: 50.0}, // at the end of the range, which it leaves out
	}, 0, 30, &limit)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Count != 8-1 || summary.Unit == nil || *summary.Unit != "kW" || summary.DataType == nil || *summary.DataType != "number" {
		t.Fatalf("summary = %+v", summary)
	}
	if !summary.FirstAt.Equal(start) || !summary.LastAt.Equal(start.Add(22*time.Minute)) {
		t.Errorf("first %v, last %v", summary.FirstAt, summary.LastAt)
	}
	near(t, "sum", summary.Sum, 44)
	near(t, "min", summary.Minimum, 2)
	near(t, "max", summary.Maximum, 12)
	// 1+1+1+3+1+1+3 minutes: the last holds for the pause limit.
	if *summary.HeldMS != 11*60_000 {
		t.Errorf("held %d ms", *summary.HeldMS)
	}
	near(t, "held_sum", summary.HeldSum, 60*(4+8+10+3*6+12+2+3*2))
	above, below := summary.Limit.Above, summary.Limit.Below
	if above.Count != 3 || above.HeldMS != 3*60_000 || below.Count != 4 || below.HeldMS != 8*60_000 {
		t.Errorf("above %+v, below %+v", above, below)
	}
	near(t, "above.sum", &above.Sum, 30)
	near(t, "above.held_sum", &above.HeldSum, 60*30)
	near(t, "below.sum", &below.Sum, 14)
	near(t, "below.held_sum", &below.HeldSum, 60*(4+18+2+6))
	if summary.Limit.CrossedUp != 1 || summary.Limit.CrossedDown != 2 {
		t.Errorf("crossed up %d, down %d", summary.Limit.CrossedUp, summary.Limit.CrossedDown)
	}
}

func TestSummaryEndsTheLastReadingAtTheRange(t *testing.T) {
	summary, _, err := summaryOf(t, []summarySample{{minute: 0, value: 1.0}, {minute: 10, value: 3.0}, {minute: 20, value: 5.0}}, 0, 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	if *summary.HeldMS != 25*60_000 || summary.Limit != nil {
		t.Errorf("summary = %+v", summary)
	}
	near(t, "held_sum", summary.HeldSum, 60*(10+30+25))
}

func TestSummaryAveragesIrregularReadingsOverTime(t *testing.T) {
	// Every minute while running at 10, then every two minutes at 0.
	summary, _, err := summaryOf(t, []summarySample{
		{minute: 0, value: 10.0}, {minute: 1, value: 10.0}, {minute: 2, value: 10.0}, {minute: 3, value: 10.0},
		{minute: 4, value: 0.0}, {minute: 6, value: 0.0},
	}, 0, 8, nil)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "average", new(*summary.Sum/float64(summary.Count)), 40.0/6)
	near(t, "average over time", new(*summary.HeldSum/(float64(*summary.HeldMS)/1000)), 5)
}

func TestSummaryOfNoReadingsAndOfOne(t *testing.T) {
	limit := 8.0
	empty, _, err := summaryOf(t, []summarySample{{minute: 40, value: 1.0}}, 0, 30, &limit)
	if err != nil || empty.Count != 0 || empty.Sum != nil || empty.HeldMS != nil || empty.Limit != nil || empty.FirstAt != nil {
		t.Errorf("no readings: %+v %v", empty, err)
	}
	// Nothing says how often one reading reports, so it holds for no time.
	one, _, err := summaryOf(t, []summarySample{{minute: 5, value: 9.0}}, 0, 30, &limit)
	if err != nil || one.Count != 1 || *one.HeldMS != 0 || one.Limit.Above.Count != 1 {
		t.Errorf("one reading: %+v %v", one, err)
	}
	near(t, "sum of one", one.Sum, 9)
}

func TestSummaryRefusesAChangedUnit(t *testing.T) {
	_, _, err := summaryOf(t, []summarySample{{minute: 0, value: 1.0}, {minute: 1, value: 1000.0, unit: "W"}}, 0, 30, nil)
	if !errors.Is(err, ErrUnitChanged) {
		t.Fatalf("a changed unit gave %v", err)
	}
}
