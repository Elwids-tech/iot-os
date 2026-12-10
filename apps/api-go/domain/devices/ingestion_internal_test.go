package devices

import (
	"testing"
	"time"
)

// A last reading over an hour old names its time, which a recorded answer cannot hold
// still: the replays cover the recent one and the one never read, this the rest, as
// IngestionDiagnostics::lastReading words them (Carbon's diffInMinutes cut to whole
// minutes).
func TestLastReadingAge(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		ago    time.Duration
		status string
		detail string
	}{
		{0, "ok", "The last reading arrived 0 minutes ago."},
		{59*time.Second + 999*time.Millisecond, "ok", "The last reading arrived 0 minutes ago."},
		{60*time.Minute + 59*time.Second, "ok", "The last reading arrived 60 minutes ago."},
		{61 * time.Minute, "problem", "The last reading arrived 61 minutes ago (2026-12-09T10:59:00+00:00)."},
		{3*time.Hour + 30*time.Second, "problem", "The last reading arrived 180 minutes ago (2026-12-09T08:59:30+00:00)."},
		// A reading stamped ahead of the clock reads as minutes to come, below zero.
		{-90 * time.Second, "ok", "The last reading arrived -1 minutes ago."},
	} {
		seen := now.Add(-c.ago)
		got := lastReadingCheck(row{LastSeenAt: &seen}, now)
		if status, _ := got.Get("status"); status != c.status {
			t.Errorf("%v ago: status %v, not %s", c.ago, status, c.status)
		}
		if detail, _ := got.Get("detail"); detail != c.detail {
			t.Errorf("%v ago: %q, not %q", c.ago, detail, c.detail)
		}
	}
	if detail, _ := lastReadingCheck(row{}, now).Get("detail"); detail != "No reading has ever arrived." {
		t.Errorf("never read: %q", detail)
	}
}
