package devices

import (
	"slices"
	"strings"
	"time"
)

// How several devices come to one figure (spec 046, FR-008 and FR-045; research R16). The rule
// follows from the figure and is not a setting. It works on the answers for each device, so a
// device's own figure is the same in its row, its group, the total and on its own page.

// ShareOf starts the key of a time's share of the time the readings cover.
const ShareOf = "share:"

// LowCoverage is the part of a period, in percent, below which a figure is marked and nothing is
// called better, worse, met or missed.
const LowCoverage = lowCoverage

// Combined is a figure of one or several devices. A device without readings is counted in Without,
// and never as zero.
type Combined struct {
	// Value is null without readings.
	Value *float64
	// Covered is how much of the period the devices have readings for, on average, in percent.
	Covered float64
	Without int
}

// Combine is a figure of some devices over one period. The answers of one that is gone or could
// not be read are to be left out by who asks.
func Combine(figure string, parts []*PeriodReading) Combined {
	together := Combined{}
	if len(parts) == 0 {
		return together
	}
	var values []float64
	for _, part := range parts {
		together.Covered += part.Covered / float64(len(parts))
		if !part.HasReadings() {
			together.Without++
		}
	}
	if together.Without == len(parts) {
		return together
	}
	if time, isShare := strings.CutPrefix(figure, ShareOf); isShare {
		together.Value = shareOf(time, parts)

		return together
	}
	if figure == "highest_bucket" || figure == "lowest_bucket" {
		together.Value = bucketFigure(figure, BucketsOf(parts))

		return together
	}
	for _, part := range parts {
		if !part.HasReadings() {
			continue
		}
		if value := part.series().value(figure); value != nil {
			values = append(values, *value)
		}
	}
	if len(values) == 0 {
		return together
	}
	switch figure {
	case "lowest":
		together.Value = new(slices.Min(values))
	case "highest":
		together.Value = new(slices.Max(values))
	default:
		total := 0.0
		for _, value := range values {
			total += value
		}
		if figure == "average" || figure == "average_over_time" || figure == "average_above" || figure == "average_below" {
			total /= float64(len(values))
		}
		together.Value = &total
	}

	return together
}

// shareOf is a time divided by the time the readings cover, both added over the devices.
func shareOf(figure string, parts []*PeriodReading) *float64 {
	total, covered := 0.0, 0.0
	for _, part := range parts {
		if part.HasReadings() {
			if value := part.series().value(figure); value != nil {
				total, covered = total+*value, covered+part.known()
			}
		}
	}
	if covered == 0 {
		return nil
	}

	return new(total / covered * 100)
}

// known is how many seconds of the period the readings cover.
func (p *PeriodReading) known() float64 {
	if p.Kind != kindState {
		if p.Numbers == nil {
			return 0
		}

		return float64(p.Numbers.HeldMS) / 1000
	}
	seconds := 0.0
	for _, one := range p.States {
		if one.Known {
			seconds += one.Seconds
		}
	}

	return seconds
}

// BucketsOf is the use of several counters, added bucket by bucket. A bucket that one of them has
// nothing for is cut: the use of it stands in a later one.
func BucketsOf(parts []*PeriodReading) []counterBucket {
	type added struct {
		counterBucket
		of int
	}
	together, reporting := map[time.Time]*added{}, 0
	for _, part := range parts {
		if len(part.Buckets) == 0 {
			continue
		}
		reporting++
		for _, bucket := range part.Buckets {
			at := bucket.At.UTC()
			if together[at] == nil {
				together[at] = &added{counterBucket: counterBucket{At: at}}
			}
			one := together[at]
			one.Increase, one.Partial, one.of = one.Increase+bucket.Increase, one.Partial || bucket.Partial, one.of+1
		}
	}
	buckets := make([]counterBucket, 0, len(together))
	for _, one := range together {
		one.Partial = one.Partial || one.of < reporting
		buckets = append(buckets, one.counterBucket)
	}
	slices.SortFunc(buckets, func(a, b counterBucket) int { return a.At.Compare(b.At) })

	return buckets
}

// BucketStarts are the starts of the buckets a period reaches into, on the calendar of its zone. A
// week begins on Monday, so the first one may begin before the period.
func BucketStarts(bucket string, from, to time.Time, zone *time.Location) []time.Time {
	at := from.In(zone)
	if bucket == "1w" {
		at = at.AddDate(0, 0, -(int(at.Weekday())+6)%7)
	}
	var starts []time.Time
	for at.Before(to) {
		starts = append(starts, at.UTC())
		at = bucketEnd(at, bucket)
	}

	return starts
}

// Tidy keeps the digits of a value that mean something, as a comparison writes them.
func Tidy(value float64) float64 { return tidy(value) }

// DurationText is a duration as people say it, in its two largest units: `4 d 5 h`.
func DurationText(seconds float64) string { return durationText(seconds) }
