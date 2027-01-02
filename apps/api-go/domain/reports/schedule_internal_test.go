package reports

import (
	"testing"
	"time"
)

// When a period is prepared (US6, FR-040).

func TestWhenAPeriodIsPrepared(t *testing.T) {
	colombo, err := time.LoadLocation("Asia/Colombo")
	if err != nil {
		t.Fatal(err)
	}
	thursday := func(week string, before int) timing {
		return timing{day: beforeMeeting, at: "08:00", meeting: &Meeting{week, "thursday", before}}
	}
	for name, c := range map[string]struct {
		when        timing
		first, last string
		at          string
		early       bool
	}{
		"the day after a month":               {timing{day: firstDay, at: "06:30"}, "2026-10-01", "2026-10-31", "2026-11-01 06:30", false},
		"a month that ends before a weekend":  {timing{day: firstWorkingDay, at: "08:00"}, "2026-10-01", "2026-10-31", "2026-11-02 08:00", false},
		"a month before a working day":        {timing{day: firstWorkingDay, at: "08:00"}, "2026-11-01", "2026-11-30", "2026-12-01 08:00", false},
		"two days before the second Thursday": {thursday("second", 2), "2026-11-01", "2026-11-30", "2026-12-08 08:00", false},
		"over a weekend":                      {thursday("second", 4), "2026-11-01", "2026-11-30", "2026-12-04 08:00", false},
		"the last Thursday of five":           {thursday("last", 1), "2026-11-01", "2026-11-30", "2026-12-30 08:00", false},
		"the last Thursday of four":           {thursday("last", 1), "2026-10-01", "2026-10-31", "2026-11-25 08:00", false},
		"before the month is over":            {thursday("first", 5), "2026-11-01", "2026-11-30", "2026-12-01 08:00", true},
		"every day":                           {timing{day: everyDay, at: "05:00"}, "2026-12-05", "2026-12-05", "2026-12-06 05:00", false},
		"a Friday, on Saturday":               {timing{day: mondayToFriday, at: "05:00"}, "2026-12-04", "2026-12-04", "2026-12-05 05:00", false},
	} {
		at, early := c.when.runsAt(span{on(t, c.first), on(t, c.last)}, colombo)
		if got := at.Format("2006-01-02 15:04"); got != c.at || early != c.early {
			t.Errorf("%s: at %s (early %v), not %s", name, got, early, c.at)
		}
	}
}

// Where the clocks go forward at midnight the first hour of the day does not exist, and in the
// night they go back an hour comes twice. Neither may prepare a day that is not over.
func TestWhenTheClocksChange(t *testing.T) {
	for zone, days := range map[string][]string{"Africa/Cairo": {"2026-04-23", "2026-10-29"}, "America/New_York": {"2026-03-07", "2026-03-08", "2026-10-31", "2026-11-01"}} {
		place, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		for _, written := range days {
			period := span{on(t, written), on(t, written)}
			_, ends := period.moments(place)
			for _, clock := range []string{"00:00", "00:30", "01:30", "02:30"} {
				at, _ := timing{day: everyDay, at: clock}.runsAt(period, place)
				if at.Before(ends) || at.Sub(ends) > 4*time.Hour {
					t.Errorf("%s %s at %s: prepared at %s, the day ends at %s", zone, written, clock, at, ends)
				}
			}
		}
	}
}

func TestTheNextRuns(t *testing.T) {
	now := time.Date(2026, 12, 4, 7, 0, 0, 0, time.UTC) // a Friday
	for name, c := range map[string]struct {
		when timing
		unit string
		want []string
	}{
		"its time today is still to come": {timing{day: everyDay, at: "08:00"}, oneDay, []string{"2026-12-03", "2026-12-04", "2026-12-05"}},
		"its time today is over":          {timing{day: everyDay, at: "07:00"}, oneDay, []string{"2026-12-04", "2026-12-05", "2026-12-06"}},
		"no Saturday and no Sunday":       {timing{day: mondayToFriday, at: "07:00"}, oneDay, []string{"2026-12-04", "2026-12-07", "2026-12-08"}},
		"a meeting that is still to come": {timing{day: beforeMeeting, at: "08:00", meeting: &Meeting{"second", "thursday", 1}}, "month", []string{"2026-11-01", "2026-12-01", "2027-01-01"}},
		"a month that was prepared":       {timing{day: firstWorkingDay, at: "08:00"}, "month", []string{"2026-12-01", "2027-01-01", "2027-02-01"}},
		"quarters":                        {timing{day: firstWorkingDay, at: "08:00"}, "quarter", []string{"2026-10-01", "2027-01-01", "2027-04-01"}},
		"weeks":                           {timing{day: firstDay, at: "08:00"}, "week", []string{"2026-11-30", "2026-12-07", "2026-12-14"}},
		"dates go on from the latest":     {timing{day: firstDay, at: "08:00"}, chosenDates, []string{"2026-12-01", "2026-12-11", "2026-12-21"}},
	} {
		runs := c.when.upcoming(span{on(t, "2026-11-21"), on(t, "2026-11-30")}, c.unit, time.UTC, now, 3)
		for i, one := range runs {
			if got := one.period.first.Format(day); got != c.want[i] || !one.at.After(now) {
				t.Errorf("%s: run %d is of %s at %s, not of %s", name, i, got, one.at, c.want[i])
			}
		}
	}
}
