package thresholds

import "time"

// The changes of level an alert goes through.
const (
	Raised   = "raised"
	Worsened = "worsened"
	Eased    = "eased"
	Cleared  = "cleared"
	Ended    = "ended"
)

// ReasonChanged ends an alert that the thresholds no longer describe.
const ReasonChanged = "thresholds_changed"

// Reading is one stored reading of the parameter.
type Reading struct {
	Value      any
	At         time.Time // when it was observed
	Quality    string
	Historical bool
}

// Track is what is remembered of one condition of one parameter of one device. A zero
// time is a timer that is not running.
type Track struct {
	Condition string
	Level     Level // of the open alert, Normal when there is none
	Episode   int64
	Sequence  int
	Up, Down  [2]time.Time // since when, for warning and critical
	// The latest reading used, which is what is judged when the thresholds change.
	LastObserved time.Time
	LastValue    any
}

// Transition is one change of an alert's level.
type Transition struct {
	Condition string
	Type      string
	Level     Level // after the change
	Value     any   // of the reading it was judged on
	At        time.Time
	Episode   int64
	Sequence  int
	Reason    string
}

// current says whether the latest reading still stands for the present: until the window,
// the device's offline-after time, has passed since it was observed.
func (t *Track) current(at time.Time, window time.Duration) bool {
	return !t.LastObserved.IsZero() && at.Sub(t.LastObserved) <= window
}

// Read takes a reading. Only a good one that is not historical and is newer than the last
// counts. Time without a current reading is left out of the timers.
func (t *Track) Read(rule Rule, reading Reading, window time.Duration) []Transition {
	if reading.Quality != "good" || reading.Historical || !reading.At.After(t.LastObserved) || !rule.Has(t.Condition) {
		return nil
	}
	if _, _, ok := rule.judge(t.Condition, reading.Value); !ok {
		return nil
	}
	// What held until now, held while the reading before was current.
	changes := t.Advance(rule, reading.At, window)
	if !t.LastObserved.IsZero() {
		if gap := reading.At.Sub(t.LastObserved) - window; gap > 0 {
			t.shift(gap, reading.At)
		}
	}
	t.LastObserved, t.LastValue = reading.At, reading.Value
	t.time(rule, reading.At)
	return append(changes, t.Advance(rule, reading.At, window)...)
}

func (t *Track) shift(by time.Duration, limit time.Time) {
	for _, timers := range []*[2]time.Time{&t.Up, &t.Down} {
		for i, since := range timers {
			if since.IsZero() {
				continue
			}
			if moved := since.Add(by); moved.Before(limit) {
				timers[i] = moved
			} else {
				timers[i] = limit
			}
		}
	}
}

// time starts the timers the latest reading satisfies and stops those it breaks.
func (t *Track) time(rule Rule, at time.Time) {
	above, clear, ok := rule.judge(t.Condition, t.LastValue)
	for i := range t.Up {
		switch {
		case !ok || !above[i]:
			t.Up[i] = time.Time{}
		case t.Up[i].IsZero():
			t.Up[i] = at
		}
		switch {
		case !ok || !clear[i]:
			t.Down[i] = time.Time{}
		case t.Down[i].IsZero():
			t.Down[i] = at
		}
	}
}

// next is when the earliest timer that can change the level completes, zero when none is
// running.
func (t *Track) next(hold time.Duration) time.Time {
	var earliest time.Time
	for level := Warning; level <= Critical; level++ {
		since := t.Down[level-1]
		if level > t.Level {
			since = t.Up[level-1]
		}
		if since.IsZero() {
			continue
		}
		if done := since.Add(hold); earliest.IsZero() || done.Before(earliest) {
			earliest = done
		}
	}
	return earliest
}

// Due is when a timer will complete if no other reading arrives, zero when none will:
// nothing completes once the latest reading is no longer current.
func (t *Track) Due(rule Rule, window time.Duration) time.Time {
	due := t.next(rule.hold)
	if due.IsZero() || t.LastObserved.IsZero() || due.After(t.LastObserved.Add(window)) {
		return time.Time{}
	}
	return due
}

// Advance makes the changes whose hold has completed by now, in the order they completed,
// so that evaluating late gives the same history as evaluating at once.
func (t *Track) Advance(rule Rule, now time.Time, window time.Duration) []Transition {
	if t.LastObserved.IsZero() || !rule.Has(t.Condition) {
		return nil
	}
	if end := t.LastObserved.Add(window); now.After(end) {
		now = end
	}
	changes := []Transition{}
	for {
		at := t.next(rule.hold)
		if at.IsZero() || at.After(now) {
			return changes
		}
		held := func(since time.Time) bool { return !since.IsZero() && !since.Add(rule.hold).After(at) }
		to := t.Level
		// The worst level held, or else the furthest the alert can ease to.
		for level := Critical; level > t.Level; level-- {
			if held(t.Up[level-1]) {
				to = level
				break
			}
		}
		if to == t.Level {
			for level := Warning; level <= t.Level; level++ {
				if held(t.Down[level-1]) {
					to = level - 1
					break
				}
			}
		}
		changes = append(changes, t.move(to, at, t.LastValue, ""))
	}
}

// move changes the alert's level and describes the change.
func (t *Track) move(to Level, at time.Time, value any, reason string) Transition {
	from := t.Level
	t.Level = to
	change := Transition{Condition: t.Condition, Level: to, Value: value, At: at, Reason: reason}
	switch {
	case reason != "":
		change.Type = Ended
	case from == Normal:
		change.Type = Raised
		t.Episode++
		t.Sequence = 0
	case to == Normal:
		change.Type = Cleared
	case to > from:
		change.Type = Worsened
	default:
		change.Type = Eased
	}
	t.Sequence++
	change.Episode, change.Sequence = t.Episode, t.Sequence
	return change
}

// Change applies changed thresholds at now. Timers restart, and an open alert is judged on
// the latest current reading: it ends when its condition is gone or the reading is at no
// level, and eases at once to a lower one. With no current reading it stays.
func (t *Track) Change(rule Rule, now time.Time, window time.Duration) []Transition {
	t.Up, t.Down = [2]time.Time{}, [2]time.Time{}
	current := t.current(now, window)
	var value any
	if current {
		value = t.LastValue
	}
	changes := []Transition{}
	if !rule.Has(t.Condition) {
		if t.Level > Normal {
			changes = append(changes, t.move(Normal, now, value, ReasonChanged))
		}
		return changes
	}
	if !current {
		return changes
	}
	if t.Level > Normal {
		switch level, ok := rule.levelOf(t.Condition, t.LastValue); {
		case ok && level == Normal:
			changes = append(changes, t.move(Normal, now, value, ReasonChanged))
		case ok && level < t.Level:
			changes = append(changes, t.move(level, now, value, ""))
		}
	}
	t.time(rule, now)
	return append(changes, t.Advance(rule, now, window)...)
}
