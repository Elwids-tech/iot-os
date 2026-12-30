package reports

import (
	"context"
	"math"
	"time"

	"go.laravel.com/db"

	"app/domain/devices"
)

const day = "2006-01-02"

// span is the first and the last day of a period, both at midnight UTC: days of a calendar,
// without a zone.
type span struct{ first, last time.Time }

// dayOf reads a day of the calendar.
func dayOf(text string) (time.Time, bool) {
	at, err := time.Parse(day, text)

	return at, err == nil && at.Year() >= 2000
}

// whole is whether the span is one week, Monday to Sunday, or one calendar month.
func (s span) whole(unit string) bool {
	switch unit {
	case "week":
		return s.first.Weekday() == time.Monday && s.last.Equal(s.first.AddDate(0, 0, 6))
	case "month":
		return s.first.Day() == 1 && s.last.Equal(s.first.AddDate(0, 1, -1))
	}

	return false
}

// around is the period of a unit that a day is in.
func around(on time.Time, unit string) span {
	if unit == "week" {
		first := on.AddDate(0, 0, -(int(on.Weekday())+6)%7)

		return span{first, first.AddDate(0, 0, 6)}
	}
	first := on.AddDate(0, 0, 1-on.Day())

	return span{first, first.AddDate(0, 1, -1)}
}

// days is how many days the span has.
func (s span) days() int { return int(math.Round(s.last.Sub(s.first).Hours()/24)) + 1 }

// before is the period before this one: the whole week or month, whatever its length. A day is
// compared with the same weekday a week earlier, since a Sunday is no Monday.
func (s span) before(unit string) span {
	switch unit {
	case "month":
		return span{s.first.AddDate(0, -1, 0), s.first.AddDate(0, 0, -1)}
	case "day":
		return span{s.first.AddDate(0, 0, -7), s.last.AddDate(0, 0, -7)}
	}

	return span{s.first.AddDate(0, 0, -s.days()), s.first.AddDate(0, 0, -1)}
}

// moments are when the span begins and ends in a zone. The end is the first moment after it.
func (s span) moments(zone *time.Location) (from, to time.Time) {
	return midnight(s.first, zone), midnight(s.last.AddDate(0, 0, 1), zone)
}

// midnight is the first moment of a day in a zone. Where the clocks change at midnight the day
// begins at 01:00, or has two midnights, of which the first counts.
func midnight(on time.Time, zone *time.Location) time.Time {
	at := time.Date(on.Year(), on.Month(), on.Day(), 0, 0, 0, 0, zone)
	starts, ends := at.ZoneBounds()
	if at.Day() != on.Day() {
		return ends
	}
	if starts.IsZero() {
		return at
	}
	if sooner := starts.Add(-time.Nanosecond); sooner.Day() == on.Day() && sooner.Before(at) {
		_, now := at.Zone()
		_, then := sooner.Zone()
		// In the offset from before the change this day began earlier, if at all.
		if first := at.Add(time.Duration(now-then) * time.Second); first.Before(starts) {
			return first
		}
	}

	return at
}

// begun is whether the span has begun in the zone.
func (s span) begun(now time.Time, zone *time.Location) bool {
	return !midnight(s.first, zone).After(now)
}

// zoneOf is the report's zone (FR-012): the one it names, else the one its devices share, else
// the organization's, else UTC.
func zoneOf(ctx context.Context, organization int64, definition *Definition) (string, error) {
	if definition.Timezone != nil {
		return *definition.Timezone, nil
	}
	shared, err := devices.ReportingTimezones(ctx, organization, definition.devices())
	if err != nil {
		return "", err
	}
	if len(shared) == 1 {
		return shared[0], nil
	}

	return db.SelectOne[string](ctx, `select coalesce(timezone, 'UTC') from public.organizations where id = ?`, organization)
}
