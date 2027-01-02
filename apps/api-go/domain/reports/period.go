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

const (
	// chosenDates is the unit of a report whose author chooses the first and the last day.
	chosenDates = "dates"
	// oneDay is the unit of a daily report.
	oneDay = "day"
)

// monthsIn are how many calendar months a period of a unit has.
var monthsIn = map[string]int{"month": 1, "quarter": 3, "year": 12}

// whole is whether the span is one period of the unit: a day, a week from Monday to Sunday, a calendar
// month, quarter or year, or any days that are not longer than a year.
func (s span) whole(unit string) bool {
	switch unit {
	case oneDay:
		return s.first.Equal(s.last)
	case "week":
		return s.first.Weekday() == time.Monday && s.last.Equal(s.first.AddDate(0, 0, 6))
	case chosenDates:
		return !s.last.Before(s.first) && s.last.Before(s.first.AddDate(1, 0, 0))
	}

	return s == around(s.first, unit) && monthsIn[unit] > 0
}

// around is the period of a unit that a day is in.
func around(on time.Time, unit string) span {
	if unit == oneDay {
		return span{on, on}
	}
	if unit == "week" {
		first := on.AddDate(0, 0, -(int(on.Weekday())+6)%7)

		return span{first, first.AddDate(0, 0, 6)}
	}
	months := max(monthsIn[unit], 1)
	first := time.Date(on.Year(), on.Month()-time.Month((int(on.Month())-1)%months), 1, 0, 0, 0, 0, time.UTC)

	return span{first, first.AddDate(0, months, -1)}
}

// after is the period that follows: the next one of the unit, or as many days again.
func (s span) after(unit string) span {
	next := s.last.AddDate(0, 0, 1)
	if unit == chosenDates {
		return span{next, next.AddDate(0, 0, s.days()-1)}
	}

	return around(next, unit)
}

// days is how many days the span has.
func (s span) days() int { return int(math.Round(s.last.Sub(s.first).Hours()/24)) + 1 }

// before is the period this one is compared with: the one before it, whatever its length, or the
// same one a year earlier, or for a day the same weekday a week earlier.
func (s span) before(unit, comparison string) span {
	switch {
	case comparison == yearBefore:
		return s.yearEarlier(unit)
	case comparison == weekBefore:
		return span{s.first.AddDate(0, 0, -7), s.last.AddDate(0, 0, -7)}
	case monthsIn[unit] > 0:
		return around(s.first.AddDate(0, 0, -1), unit)
	}

	return span{s.first.AddDate(0, 0, -s.days()), s.first.AddDate(0, 0, -1)}
}

// yearEarlier is the same period a year earlier. For a week and a day it is the one 52 weeks
// earlier, which has the same weekdays; 29 February is compared with the 28th.
func (s span) yearEarlier(unit string) span {
	switch {
	case unit == "week" || unit == oneDay:
		return span{s.first.AddDate(0, 0, -52*7), s.last.AddDate(0, 0, -52*7)}
	case monthsIn[unit] > 0:
		return around(s.first.AddDate(-1, 0, 0), unit)
	}
	earlier := func(on time.Time) time.Time {
		if on.Month() == time.February && on.Day() == 29 {
			on = on.AddDate(0, 0, -1)
		}

		return on.AddDate(-1, 0, 0)
	}

	return span{earlier(s.first), earlier(s.last)}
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
