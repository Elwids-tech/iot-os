package storage

import (
	"context"
	"sync"
	"time"
)

// The states of many readings at once, for a board of machines (spec 051, ADR-077). It
// differs from StateHistory in one thing: a state lasts only as long as the platform trusts
// the report that gave it. Where reports stopped for longer than the parameter's freshness
// interval, the time after that interval is unknown until the next report.

// StateAsk is one reading of a board.
type StateAsk struct {
	Organization, Device, Parameter string
	// Fresh is the parameter's freshness interval; zero trusts a report until the next one.
	Fresh time.Duration
	// Quiet is given when the reading is too old now: from when it is not trusted. Nil when
	// the period is over or the reading is current.
	Quiet func(last time.Time) time.Time
	// Current is whether the platform trusts the reading now, whatever its report's own time.
	Current bool
}

// StateRun is a reading's states over a period, and the state at its end.
type StateRun struct {
	Durations []StateDuration `json:"durations"`
	Timeline  []StateSegment  `json:"timeline"`
	Sampled   bool            `json:"sampled"`
	Known     bool            `json:"known"`
	Value     any             `json:"value"`
	// Since is when the last state began. SinceExact is false when it began before what was
	// looked through, so that it lasted longer than since then.
	Since      *time.Time `json:"since"`
	SinceExact bool       `json:"since_exact"`
	// LastAt is the last report in the period or before it.
	LastAt *time.Time `json:"last_at"`
}

const (
	// A state that began before the period is looked for one day back, then a week.
	runLookback    = 24 * time.Hour
	runLookbackMax = 7 * 24 * time.Hour
	// runKept is how long a found beginning is used again: a board asks every few seconds,
	// and a state does not begin twice.
	runKept    = 10 * time.Minute
	runsAtMost = 5000
)

// runStarts remembers when states that are still going on began.
type runStarts struct {
	mu   sync.Mutex
	held map[string]runStart
}

type runStart struct {
	state         string
	since         time.Time
	exact         bool
	through, read time.Time
}

func (r *runStarts) find(key, state string, from time.Time, fresh time.Duration) (runStart, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	held, ok := r.held[key]
	// Seen going on at a time inside this period, it is the same state that fills the period.
	if !ok || held.state != state || held.through.Before(from) || time.Since(held.read) > fresh {
		return runStart{}, false
	}
	return held, true
}

func (r *runStarts) keep(key string, start runStart) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.held == nil || len(r.held) >= runsAtMost {
		r.held = map[string]runStart{}
	}
	r.held[key] = start
}

// StateRun reads one reading of a board over [from, to].
func (s *Store) StateRun(ctx context.Context, ask StateAsk, from, to time.Time, maxPoints int) (StateRun, error) {
	tx, err := s.beginRangeRead(ctx)
	if err != nil {
		return StateRun{}, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `
      WITH raw AS (
        SELECT * FROM (
          SELECT event_uuid,observed_at,reading->'value' AS value,
            COALESCE(reading->>'quality','') AS quality,COALESCE(reading->>'data_type','') AS data_type
          FROM device_runtime.observations
          WHERE organization_uuid=$1 AND device_uuid=$2 AND parameter_uuid=$3 AND observed_at<$4
          ORDER BY observed_at DESC,event_uuid DESC LIMIT 1
        ) carry
        UNION ALL
        SELECT event_uuid,observed_at,reading->'value',
          COALESCE(reading->>'quality',''),COALESCE(reading->>'data_type','')
        FROM device_runtime.observations
        WHERE organization_uuid=$1 AND device_uuid=$2 AND parameter_uuid=$3
          AND observed_at>=$4 AND observed_at<=$5 AND received_at>=$4::timestamptz-interval '5 minutes'
      ), ordered AS (
        SELECT *,
          lag(observed_at) OVER w AS previous_at,
          lead(observed_at) OVER w AS next_at,
          lag(value) OVER w AS previous_value,
          lag(quality) OVER w AS previous_quality,
          lag(data_type) OVER w AS previous_data_type
        FROM raw
        WINDOW w AS (ORDER BY observed_at,event_uuid)
      )
      SELECT observed_at,previous_at,value,quality,data_type
      FROM ordered
      WHERE previous_at IS NULL OR next_at IS NULL
        OR value IS DISTINCT FROM previous_value
        OR quality IS DISTINCT FROM previous_quality
        OR data_type IS DISTINCT FROM previous_data_type
        OR ($6::float8>0 AND observed_at-previous_at>make_interval(secs=>$6::float8))
      ORDER BY observed_at,event_uuid`, ask.Organization, ask.Device, ask.Parameter, from, to, ask.Fresh.Seconds())
	if err != nil {
		return StateRun{}, err
	}
	defer rows.Close()
	changes, dataType := []stateChange{}, ""
	var last *time.Time
	for rows.Next() {
		var change stateChange
		var previous *time.Time
		var raw []byte
		var quality string
		if err = rows.Scan(&change.At, &previous, &raw, &quality, &change.DataType); err != nil {
			return StateRun{}, err
		}
		if raw != nil {
			if err = Decode(raw, &change.Value); err != nil {
				return StateRun{}, err
			}
		}
		change.Known = change.Value != nil && (quality == "" || quality == "good")
		if previous != nil && ask.Fresh > 0 && change.At.Sub(*previous) > ask.Fresh {
			changes = append(changes, stateChange{At: previous.Add(ask.Fresh), DataType: change.DataType})
		}
		changes = append(changes, change)
		at := change.At
		last, dataType = &at, change.DataType
	}
	if err = rows.Err(); err != nil {
		return StateRun{}, err
	}
	rows.Close()
	// beganBefore takes a connection of its own. Holding this one meanwhile would let a
	// board's readings each wait for the next until nothing in the runtime gets one.
	if err = tx.Rollback(ctx); err != nil {
		return StateRun{}, err
	}
	if last != nil && !ask.Current {
		var quiet time.Time
		switch {
		case ask.Quiet != nil:
			quiet = ask.Quiet(*last)
		case ask.Fresh > 0:
			quiet = last.Add(ask.Fresh)
		}
		if !quiet.IsZero() && quiet.Before(to) {
			changes = append(changes, stateChange{At: quiet, DataType: dataType})
		}
	}

	segments := stateSegments(changes, from, to)
	run := StateRun{Durations: stateDurations(segments, to.Sub(from)), Timeline: segments, LastAt: last}
	if len(segments) > maxPoints {
		run.Timeline, run.Sampled = sampleStateSegments(segments, from, to, maxPoints), true
	}
	if len(segments) == 0 || !segments[len(segments)-1].Known {
		return run, nil
	}
	// Neighbours with one value were joined, so the last segment is all of the last state.
	ending := segments[len(segments)-1]
	run.Known, run.Value = true, ending.Value
	since := ending.From
	run.Since, run.SinceExact = &since, true
	if ending.From.After(from) {
		return run, nil
	}
	key := ask.Organization + "|" + ask.Device + "|" + ask.Parameter
	start, held := s.runs.find(key, segmentKey(ending), from, runKept)
	if !held {
		carried := from
		for _, change := range changes {
			if change.At.Before(from) {
				carried = change.At
			}
		}
		start = runStart{state: segmentKey(ending), read: time.Now()}
		if start.since, start.exact, err = s.beganBefore(ctx, ask, ending, carried, from); err != nil {
			// The states are right without it; only their beginning is not known.
			if !IsQueryTimeout(err) {
				return StateRun{}, err
			}
			start.since, start.exact = from, false
		}
	}
	start.through = to
	s.runs.keep(key, start)
	run.Since, run.SinceExact = &start.since, start.exact
	return run, nil
}

// beganBefore is when a state that filled the period from its start began, at most a week
// earlier. When it began before that, or with the first report there is, it reports how
// far back it is known to reach and false.
func (s *Store) beganBefore(ctx context.Context, ask StateAsk, state StateSegment, carried, from time.Time) (time.Time, bool, error) {
	reaches := carried
	for _, back := range []time.Duration{runLookback, runLookbackMax} {
		began, first, err := s.lastBreak(ctx, ask, state, from.Add(-back), from)
		if err != nil {
			return time.Time{}, false, err
		}
		if began != nil {
			return *began, true, nil
		}
		if first != nil && first.Before(reaches) {
			reaches = *first
		}
	}
	return reaches, false, nil
}

// lastBreak finds the last report in [back, from) that did not have this state, or came too
// long before the next one, and returns when the report after it came. first is the
// earliest report looked at.
func (s *Store) lastBreak(ctx context.Context, ask StateAsk, state StateSegment, back, from time.Time) (began, first *time.Time, err error) {
	tx, err := s.beginRangeRead(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `
      SELECT max(next_at) FILTER (WHERE next_at IS NOT NULL AND (NOT same OR ($7::float8>0 AND next_at-observed_at>make_interval(secs=>$7::float8)))),
        min(observed_at)
      FROM (
        SELECT observed_at,
          COALESCE(reading->'value'=$6::jsonb AND COALESCE(reading->>'quality','') IN ('','good'),false) AS same,
          lead(observed_at) OVER (ORDER BY observed_at,event_uuid) AS next_at
        FROM device_runtime.observations
        WHERE organization_uuid=$1 AND device_uuid=$2 AND parameter_uuid=$3
          AND observed_at>=$4 AND observed_at<$5 AND received_at>=$4::timestamptz-interval '5 minutes'
      ) reports`, ask.Organization, ask.Device, ask.Parameter, back, from, stateValueKey(state.Value), ask.Fresh.Seconds()).Scan(&began, &first)
	return began, first, err
}
