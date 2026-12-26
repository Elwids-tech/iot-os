package storage

import (
	"context"
	"testing"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
	"github.com/jackc/pgx/v5/pgxpool"
)

type stateBoard struct {
	t          *testing.T
	store      *Store
	ctx        context.Context
	definition devices.Definition
	parameter  string
}

func newStateBoard(t *testing.T) *stateBoard {
	store, ctx, organization := historyStore(t)
	definition := devices.Definition{DeviceUUID: UUID(), OrganizationUUID: organization, ConfigurationUUID: UUID()}
	if err := store.Apply(ctx, definition, 1, "device.applied.v1"); err != nil {
		t.Fatal(err)
	}
	return &stateBoard{t, store, ctx, definition, UUID()}
}

func (b *stateBoard) reports(at time.Time, value any) {
	b.t.Helper()
	if err := b.store.Persist(b.ctx, devices.Telemetry{UUID: UUID(), Generation: 1, Definition: b.definition, SessionID: "board",
		Readings: []devices.Reading{{ParameterUUID: b.parameter, DataType: "boolean", Value: value, Quality: "good", ObservedAt: at, ReceivedAt: at}}}); err != nil {
		b.t.Fatal(err)
	}
}

// every reports a value each step in [from, to).
func (b *stateBoard) every(step time.Duration, from, to time.Time, value any) {
	for at := from; at.Before(to); at = at.Add(step) {
		b.reports(at, value)
	}
}

func (b *stateBoard) run(ask StateAsk, from, to time.Time) StateRun {
	b.t.Helper()
	ask.Organization, ask.Device, ask.Parameter = b.definition.OrganizationUUID, b.definition.DeviceUUID, b.parameter
	run, err := b.store.StateRun(b.ctx, ask, from, to, 100)
	if err != nil {
		b.t.Fatal(err)
	}
	return run
}

func held(run StateRun, value any) time.Duration {
	for _, one := range run.Durations {
		if one.Known == (value != nil) && (value == nil || one.Value == value) {
			return time.Duration(one.DurationMS) * time.Millisecond
		}
	}
	return 0
}

func TestStateRunLeavesTheTimeWithoutReportsUnknown(t *testing.T) {
	b := newStateBoard(t)
	from := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	at := func(minutes int) time.Time { return from.Add(time.Duration(minutes) * time.Minute) }
	b.every(time.Minute, at(-2), at(10), true)
	// Nothing from minute 9 to minute 30, then off until minute 40.
	b.every(time.Minute, at(30), at(41), false)
	fresh := StateAsk{Fresh: 5 * time.Minute, Current: true}

	run := b.run(fresh, from, at(40))
	if len(run.Timeline) != 3 || run.Timeline[1].Known || !run.Timeline[1].From.Equal(at(14)) || !run.Timeline[1].To.Equal(at(30)) {
		t.Fatalf("the gap is not unknown: %+v", run.Timeline)
	}
	if held(run, true) != 14*time.Minute || held(run, false) != 10*time.Minute || held(run, nil) != 16*time.Minute {
		t.Fatalf("durations: %+v", run.Durations)
	}
	if !run.Known || run.Value != false || !run.Since.Equal(at(30)) || !run.SinceExact {
		t.Fatalf("the last state: %+v", run)
	}

	// Without a freshness interval a report is trusted until the next one.
	run = b.run(StateAsk{Current: true}, from, at(40))
	if len(run.Timeline) != 2 || held(run, nil) != 0 {
		t.Fatalf("no interval: %+v", run.Timeline)
	}

	// The same state on both sides of a gap is not one run.
	b.every(time.Minute, at(60), at(66), false)
	if run = b.run(fresh, from, at(65)); !run.Known || !run.Since.Equal(at(60)) {
		t.Fatalf("after a gap: %+v", run)
	}

	// A period that is over ends in what was known then, not in what came later.
	if run = b.run(StateAsk{Fresh: 5 * time.Minute}, from, at(25)); run.Known || run.Since != nil || held(run, nil) != 11*time.Minute {
		t.Fatalf("over in a gap: %+v", run)
	}
}

func TestStateRunIsUnknownFromWhenTheReadingWentQuiet(t *testing.T) {
	b := newStateBoard(t)
	from := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	b.reports(from.Add(10*time.Minute), true)
	quiet := from.Add(25 * time.Minute)
	run := b.run(StateAsk{Quiet: func(last time.Time) time.Time {
		if !last.Equal(from.Add(10 * time.Minute)) {
			t.Errorf("the last report is %s", last)
		}
		return quiet
	}}, from, from.Add(time.Hour))
	if run.Known || run.Value != nil || held(run, true) != 15*time.Minute || held(run, nil) != 45*time.Minute {
		t.Fatalf("%+v", run)
	}
	if run.LastAt == nil || !run.LastAt.Equal(from.Add(10*time.Minute)) {
		t.Fatalf("last report: %v", run.LastAt)
	}

	// A parameter that never reported has no state at all.
	b.parameter = UUID()
	if run = b.run(StateAsk{}, from, from.Add(time.Hour)); run.Known || run.LastAt != nil || held(run, nil) != time.Hour {
		t.Fatalf("never reported: %+v", run)
	}
}

func TestStateRunFindsWhereAStateBeforeThePeriodBegan(t *testing.T) {
	b := newStateBoard(t)
	to := time.Now().UTC().Truncate(time.Second)
	from := to.Add(-time.Hour)
	began := to.Add(-50 * time.Hour)
	b.reports(began.Add(-time.Hour), true)
	b.every(time.Hour, began, to, false)

	run := b.run(StateAsk{Current: true}, from, to)
	if !run.Known || !run.Since.Equal(began) || !run.SinceExact {
		t.Fatalf("began %s, found %v (exact %v)", began, run.Since, run.SinceExact)
	}
	// A second read of the state that is still going on does not look again.
	if _, err := b.store.Pool.Exec(b.ctx, "DELETE FROM device_runtime.observations WHERE organization_uuid=$1 AND observed_at<$2", b.definition.OrganizationUUID, from.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if run = b.run(StateAsk{Current: true}, from, to); !run.Since.Equal(began) {
		t.Fatalf("the beginning was looked for again: %v", run.Since)
	}
	// Nor is a beginning kept for another state.
	b.reports(from.Add(30*time.Minute), true)
	b.reports(from.Add(31*time.Minute), true)
	if run = b.run(StateAsk{Current: true}, from.Add(40*time.Minute), to); run.Value != true || run.Since.Equal(began) {
		t.Fatalf("another state: %+v", run)
	}

	// With nothing before it to tell, it lasted longer than the first report shows.
	b.parameter = UUID()
	b.every(10*time.Minute, from.Add(-30*time.Minute), to, true)
	if run = b.run(StateAsk{Current: true}, from, to); !run.Since.Equal(from.Add(-30*time.Minute)) || run.SinceExact {
		t.Fatalf("no beginning: %v (exact %v)", run.Since, run.SinceExact)
	}
	// A device that reports only changes: its last report is older than what is looked through.
	b.parameter = UUID()
	b.reports(to.Add(-9*24*time.Hour), true)
	if run = b.run(StateAsk{Current: true}, from, to); !run.Known || !run.Since.Equal(to.Add(-9*24*time.Hour)) || run.SinceExact {
		t.Fatalf("an old report: %v (exact %v)", run.Since, run.SinceExact)
	}
}

// A machine that has been in one state for the whole period needs a second read. It must
// not hold the first connection while it waits for that one: a board of such machines
// would take every connection and stop the runtime from storing readings.
func TestStateRunNeedsOneConnectionAtATime(t *testing.T) {
	b := newStateBoard(t)
	to := time.Now().UTC().Truncate(time.Second)
	began := to.Add(-3 * time.Hour)
	b.reports(began.Add(-time.Minute), false)
	b.every(10*time.Minute, began, to, true)

	config := b.store.Pool.Config()
	config.MaxConns, config.MinConns = 1, 0
	pool, err := pgxpool.NewWithConfig(b.ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(b.ctx, 5*time.Second)
	defer cancel()
	ask := StateAsk{Organization: b.definition.OrganizationUUID, Device: b.definition.DeviceUUID, Parameter: b.parameter, Current: true}
	run, err := (&Store{Pool: pool}).StateRun(ctx, ask, to.Add(-time.Hour), to, 100)
	if err != nil {
		t.Fatalf("with one connection: %v", err)
	}
	if !run.Known || run.Value != true || run.Since == nil || !run.Since.Equal(began) || !run.SinceExact {
		t.Fatalf("the last state: %+v", run)
	}
}
