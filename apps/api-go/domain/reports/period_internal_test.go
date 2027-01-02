package reports

import (
	"testing"
	"time"
)

func on(t *testing.T, text string) time.Time {
	t.Helper()
	at, valid := dayOf(text)
	if !valid {
		t.Fatalf("%s is no day", text)
	}

	return at
}

func TestAPeriodIsAWholeWeekOrMonth(t *testing.T) {
	for _, test := range []struct {
		unit, first, last string
		whole             bool
		days              int
		before            string
	}{
		{"month", "2026-11-01", "2026-11-30", true, 30, "2026-10-01 2026-10-31"},
		{"month", "2028-02-01", "2028-02-29", true, 29, "2028-01-01 2028-01-31"},
		{"month", "2028-02-01", "2028-02-28", false, 28, ""},
		{"month", "2026-03-01", "2026-03-31", true, 31, "2026-02-01 2026-02-28"},
		{"month", "2026-01-01", "2026-01-31", true, 31, "2025-12-01 2025-12-31"},
		{"month", "2026-11-02", "2026-12-01", false, 30, ""},
		{"month", "2026-11-01", "2026-12-31", false, 61, ""},
		{"week", "2026-12-21", "2026-12-27", true, 7, "2026-12-14 2026-12-20"},
		{"week", "2026-12-28", "2027-01-03", true, 7, "2026-12-21 2026-12-27"},
		{"week", "2026-12-20", "2026-12-26", false, 7, ""},
		{"week", "2026-12-21", "2026-12-28", false, 8, ""},
	} {
		period := span{on(t, test.first), on(t, test.last)}
		if period.whole(test.unit) != test.whole || period.days() != test.days {
			t.Errorf("%s %s to %s: whole %v, %d days", test.unit, test.first, test.last, period.whole(test.unit), period.days())
		}
		if test.before != "" {
			if before := period.before(test.unit, "previous"); before.first.Format(day)+" "+before.last.Format(day) != test.before {
				t.Errorf("%s before %s: %v", test.unit, test.first, before)
			}
		}
	}
	for _, text := range []string{"2026-02-30", "2026-2-1", "1999-12-31", "yesterday", ""} {
		if _, valid := dayOf(text); valid {
			t.Errorf("%q is taken for a day", text)
		}
	}
}

// Days begin where the clock says so, also where it changes that day or at midnight.
func TestAPeriodBeginsAndEndsInItsZone(t *testing.T) {
	for _, test := range []struct{ zone, first, last, from, to string }{
		{"UTC", "2026-11-01", "2026-11-30", "2026-11-01T00:00:00Z", "2026-12-01T00:00:00Z"},
		{"Asia/Colombo", "2026-11-01", "2026-11-30", "2026-10-31T18:30:00Z", "2026-11-30T18:30:00Z"},
		// The clocks go forward on the last Sunday of March: the month is an hour shorter.
		{"Europe/London", "2026-03-01", "2026-03-31", "2026-03-01T00:00:00Z", "2026-03-31T23:00:00Z"},
		{"Europe/London", "2026-10-01", "2026-10-31", "2026-09-30T23:00:00Z", "2026-11-01T00:00:00Z"},
		// In Cairo they went forward at midnight: 26 April 2024 began at 01:00.
		{"Africa/Cairo", "2024-04-26", "2024-04-26", "2024-04-25T22:00:00Z", "2024-04-26T21:00:00Z"},
		// In Havana they go back from 01:00 to 00:00: the first of two midnights counts.
		{"America/Havana", "2024-11-03", "2024-11-03", "2024-11-03T04:00:00Z", "2024-11-04T05:00:00Z"},
		// In Asuncion they went back from 00:00 to 23:00: the day began once, after it.
		{"America/Asuncion", "2024-03-24", "2024-03-24", "2024-03-24T04:00:00Z", "2024-03-25T04:00:00Z"},
	} {
		zone, err := time.LoadLocation(test.zone)
		if err != nil {
			t.Fatal(err)
		}
		from, to := span{on(t, test.first), on(t, test.last)}.moments(zone)
		if from.UTC().Format(time.RFC3339) != test.from || to.UTC().Format(time.RFC3339) != test.to {
			t.Errorf("%s %s: %s to %s, want %s to %s", test.zone, test.first, from.UTC(), to.UTC(), test.from, test.to)
		}
	}
	zone, _ := time.LoadLocation("Asia/Colombo")
	december := span{on(t, "2026-12-01"), on(t, "2026-12-31")}
	if december.begun(time.Date(2026, 11, 30, 18, 29, 0, 0, time.UTC), zone) || !december.begun(time.Date(2026, 11, 30, 18, 30, 0, 0, time.UTC), zone) {
		t.Error("December begins at midnight in Colombo")
	}
}

// A day is compared with the same weekday, in the words of a sentence.
func TestADayBesideAnother(t *testing.T) {
	sunday := span{on(t, "2026-03-29"), on(t, "2026-03-29")}
	for comparison, want := range map[string][2]string{weekBefore: {"2026-03-22", "the Sunday before"}, "previous": {"2026-03-28", "the day before"}, yearBefore: {"2025-03-30", "the Sunday a year earlier"}} {
		before := sunday.before(oneDay, comparison)
		if before.first.Format(day) != want[0] || before.first != before.last || before.spoken(oneDay, comparison, sunday) != want[1] {
			t.Errorf("%s is %s, %q", comparison, before.first.Format(day), before.spoken(oneDay, comparison, sunday))
		}
	}
}

func TestThePeriodsBeforeAndAfter(t *testing.T) {
	for _, test := range []struct{ unit, first, last, before, yearBefore, after string }{
		{"month", "2028-02-01", "2028-02-29", "2028-01-01 2028-01-31", "2027-02-01 2027-02-28", "2028-03-01 2028-03-31"},
		{"week", "2026-12-28", "2027-01-03", "2026-12-21 2026-12-27", "2025-12-29 2026-01-04", "2027-01-04 2027-01-10"},
		{"quarter", "2026-01-01", "2026-03-31", "2025-10-01 2025-12-31", "2025-01-01 2025-03-31", "2026-04-01 2026-06-30"},
		{"year", "2024-01-01", "2024-12-31", "2023-01-01 2023-12-31", "2023-01-01 2023-12-31", "2025-01-01 2025-12-31"},
		{"dates", "2026-11-03", "2026-11-16", "2026-10-20 2026-11-02", "2025-11-03 2025-11-16", "2026-11-17 2026-11-30"},
		{"day", "2026-11-01", "2026-11-01", "2026-10-31 2026-10-31", "2025-11-02 2025-11-02", "2026-11-02 2026-11-02"},
		{"dates", "2028-02-15", "2028-02-29", "2028-01-31 2028-02-14", "2027-02-15 2027-02-28", "2028-03-01 2028-03-15"},
	} {
		period := span{on(t, test.first), on(t, test.last)}
		if !period.whole(test.unit) {
			t.Errorf("%s %s is not whole", test.unit, test.first)
		}
		written := func(s span) string { return s.first.Format(day) + " " + s.last.Format(day) }
		for name, pair := range map[string][2]string{
			"before": {written(period.before(test.unit, "previous")), test.before}, "a year before": {written(period.before(test.unit, yearBefore)), test.yearBefore}, "after": {written(period.after(test.unit)), test.after},
		} {
			if pair[0] != pair[1] {
				t.Errorf("%s of %s %s is %s, not %s", name, test.unit, test.first, pair[0], pair[1])
			}
		}
	}
	for _, test := range []struct{ unit, first, last string }{{"quarter", "2026-02-01", "2026-04-30"}, {"quarter", "2026-01-01", "2026-06-30"}, {"year", "2026-04-01", "2027-03-31"}, {"dates", "2025-01-01", "2026-01-01"}, {"dates", "2026-01-02", "2026-01-01"}, {"day", "2026-01-01", "2026-01-02"}} {
		if (span{on(t, test.first), on(t, test.last)}).whole(test.unit) {
			t.Errorf("%s to %s is taken for a %s", test.first, test.last, test.unit)
		}
	}
}
