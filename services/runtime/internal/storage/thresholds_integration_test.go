package storage

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/contracts/contractstest"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/thresholds"
)

// device.thresholds.applied.v1 and threshold.transition.v1 (spec 048): what the runtime
// remembers of a device's thresholds, and what it says about them.

const thresholdWindow = 15 * time.Minute

type thresholdFixture struct {
	t                                 *testing.T
	url                               string
	store                             *Store
	organization, device, temperature string
	set                               string
	now                               time.Time
}

func newThresholdFixture(t *testing.T) *thresholdFixture {
	t.Helper()
	url := os.Getenv("DEVICE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("Requires the isolated Devices database")
	}
	if !strings.Contains(url, "/iot_devices_test?") {
		t.Fatal("Refusing a non-test database")
	}
	f := &thresholdFixture{t: t, url: url, organization: UUID(), device: UUID(), temperature: UUID(), set: UUID(), now: time.Now().UTC().Truncate(time.Second)}
	f.open()
	t.Cleanup(func() {
		ctx := context.Background()
		for _, statement := range []string{
			"DELETE FROM device_runtime.threshold_states WHERE device_uuid=$1",
			"DELETE FROM device_runtime.device_thresholds WHERE device_uuid=$1",
			"DELETE FROM device_runtime.latest WHERE device_uuid=$1",
			"DELETE FROM device_runtime.observations WHERE device_uuid=$1",
			"DELETE FROM device_runtime.telemetry_events WHERE device_uuid=$1",
			"DELETE FROM device_runtime.telemetry_outbox WHERE event->>'device_uuid'=$1::text",
			"DELETE FROM device_runtime.devices WHERE device_uuid=$1",
			"DELETE FROM device_runtime.outbox WHERE event->'payload'->>'device_uuid'=$1::text",
		} {
			if _, err := f.store.Pool.Exec(ctx, statement, f.device); err != nil {
				t.Error(err)
			}
		}
		f.store.Pool.Close()
	})
	return f
}

// open connects anew, as a restarted runtime would.
func (f *thresholdFixture) open() {
	f.t.Helper()
	if f.store != nil {
		f.store.Pool.Close()
	}
	store, err := Open(context.Background(), f.url)
	if err != nil {
		f.t.Fatal(err)
	}
	f.store = store
}

func (f *thresholdFixture) document(revision int64, warm float64, hold int) thresholds.Document {
	return thresholds.Document{OrganizationUUID: f.organization, DeviceUUID: f.device, Revision: revision, TimeZone: "Asia/Colombo",
		Parameters: []thresholds.Parameter{{ParameterUUID: f.temperature, SetUUID: f.set, Kind: thresholds.KindNumeric, Definition: thresholds.Definition{HoldSeconds: hold, Ranges: []thresholds.Range{
			{Key: "r1", Label: "Normal", Level: thresholds.Normal},
			{Key: "r2", From: &warm, Label: "Warm", Level: thresholds.Warning, Alert: true},
		}}}}}
}

func (f *thresholdFixture) apply(document thresholds.Document, at time.Time) thresholds.Watch {
	f.t.Helper()
	result, err := f.store.ApplyThresholds(context.Background(), document, at, thresholdWindow, true)
	if err != nil || result.Watch == nil {
		f.t.Fatalf("apply revision %d: %+v %v", document.Revision, result, err)
	}
	return *result.Watch
}

func (f *thresholdFixture) read(watch thresholds.Watch, value float64, at time.Time) {
	f.t.Helper()
	readings := []devices.CommittedReading{{ParameterUUID: f.temperature, DataType: "number", Value: value, Quality: "good", ObservedAt: at, ReceivedAt: at}}
	if err := f.store.EvaluateThresholds(context.Background(), watch, readings, thresholdWindow); err != nil {
		f.t.Fatal(err)
	}
}

type thresholdEvent struct {
	Type    string
	Payload map[string]any
}

// events are the threshold events the device has written, oldest first, each checked
// against its contract.
func (f *thresholdFixture) events() []thresholdEvent {
	f.t.Helper()
	rows, err := f.store.Pool.Query(context.Background(), `SELECT event FROM device_runtime.outbox
 WHERE event->'payload'->>'device_uuid'=$1 AND event->>'type' IN ('device.thresholds.applied.v1','threshold.transition.v1') ORDER BY created_at`, f.device)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	result := []thresholdEvent{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			f.t.Fatal(err)
		}
		var event struct {
			UUID    string         `json:"uuid"`
			Type    string         `json:"type"`
			Payload map[string]any `json:"payload"`
		}
		if err = json.Unmarshal(raw, &event); err != nil {
			f.t.Fatal(err)
		}
		contractstest.AssertProduced(f.t, event.Type, json.RawMessage(raw))
		result = append(result, thresholdEvent{event.Type, event.Payload})
	}
	return result
}

// changes are the alert changes written, as "raised warning 1".
func (f *thresholdFixture) changes() string {
	f.t.Helper()
	changes := []string{}
	for _, event := range f.events() {
		if event.Type == "threshold.transition.v1" {
			changes = append(changes, event.Payload["transition"].(string)+" "+event.Payload["level"].(string))
		}
	}
	return strings.Join(changes, ", ")
}

func TestThresholdTimersSurviveARestartAndRedelivery(t *testing.T) {
	f := newThresholdFixture(t)
	watch := f.apply(f.document(1, 5, 60), f.now)
	f.read(watch, 6, f.now)
	if got := f.changes(); got != "" {
		t.Fatalf("before the hold: %q", got)
	}
	f.open()
	f.read(watch, 6, f.now.Add(time.Minute))
	f.read(watch, 6, f.now.Add(time.Minute))
	f.read(watch, 4, f.now.Add(30*time.Second)) // late: older than the last used
	if got := f.changes(); got != "raised warning" {
		t.Fatalf("after the hold and a redelivery: %q", got)
	}
	// The alert is still open after another restart, and clears as one.
	f.open()
	f.read(watch, 4, f.now.Add(2*time.Minute))
	f.read(watch, 4, f.now.Add(3*time.Minute))
	if got := f.changes(); got != "raised warning, cleared normal" {
		t.Fatalf("after clearing: %q", got)
	}
	var episodes []float64
	for _, event := range f.events() {
		if event.Type == "threshold.transition.v1" {
			episodes = append(episodes, event.Payload["episode"].(float64))
		}
	}
	if episodes[0] != episodes[1] || episodes[0] <= 1 {
		t.Fatalf("episodes %v: one alert, numbered past any an empty runtime would repeat", episodes)
	}
}

func TestThresholdRevisionsOnlyRise(t *testing.T) {
	f := newThresholdFixture(t)
	ctx := context.Background()
	f.apply(f.document(3, 5, 60), f.now)
	for _, repeat := range []bool{true, false} {
		for _, revision := range []int64{3, 2} {
			result, err := f.store.ApplyThresholds(ctx, f.document(revision, 50, 0), f.now, thresholdWindow, repeat)
			if err != nil || result.Watch != nil || result.Refused != "" {
				t.Fatalf("revision %d: %+v %v", revision, result, err)
			}
		}
	}
	// A control message is answered again, a state snapshot is not.
	if answers := len(f.events()); answers != 3 {
		t.Fatalf("%d answers, want one and two repeats", answers)
	}
	documents, err := f.store.ThresholdDocuments(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, document := range documents {
		if document.DeviceUUID == f.device && (document.Revision != 3 || *document.Parameters[0].Definition.Ranges[1].From != 5) {
			t.Fatalf("held %+v", document)
		}
	}
}

func TestThresholdDocumentThatCannotBeReadIsRefused(t *testing.T) {
	f := newThresholdFixture(t)
	f.apply(f.document(1, 5, 0), f.now)
	for revision, spoil := range map[int64]func(*thresholds.Parameter){
		2: func(p *thresholds.Parameter) { p.Definition.Ranges[0].Level = thresholds.Critical },
		3: func(p *thresholds.Parameter) { p.SetUUID = "" },
	} {
		broken := f.document(revision, 5, 0)
		spoil(&broken.Parameters[0])
		result, err := f.store.ApplyThresholds(context.Background(), broken, f.now, thresholdWindow, true)
		if err != nil || result.Watch != nil || result.Refused == "" {
			t.Fatalf("revision %d: %+v %v", revision, result, err)
		}
		var answered bool
		for _, event := range f.events() {
			answered = answered || (event.Payload["revision"] == float64(revision) && event.Payload["error"] == result.Refused)
		}
		if !answered {
			t.Fatalf("revision %d: not answered with why", revision)
		}
	}
}

func TestThresholdsOpenOnTheLatestReadingAndEndWhenRemoved(t *testing.T) {
	f := newThresholdFixture(t)
	ctx := context.Background()
	definition := devices.Definition{DeviceUUID: f.device, OrganizationUUID: f.organization, ConfigurationUUID: UUID()}
	if err := f.store.Apply(ctx, definition, 1, "device.applied.v1"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Persist(ctx, devices.Telemetry{Generation: 1, UUID: UUID(), Definition: definition, SessionID: "s", Readings: []devices.Reading{
		{ParameterUUID: f.temperature, DataType: "number", Value: 7.5, Quality: "good", ObservedAt: f.now, ReceivedAt: f.now},
	}}); err != nil {
		t.Fatal(err)
	}
	// Saved while the device is already out of range: the alert opens after the hold.
	watch := f.apply(f.document(1, 5, 60), f.now.Add(time.Second))
	due, err := f.store.DueThresholds(ctx, f.now.Add(30*time.Second), 500)
	if err != nil || contains(due, f.device) {
		t.Fatalf("due before the hold: %v %v", due, err)
	}
	later := f.now.Add(2 * time.Minute)
	due, err = f.store.DueThresholds(ctx, later, 500)
	if err != nil || !contains(due, f.device) {
		t.Fatalf("due after the hold: %v %v", due, err)
	}
	if err = f.store.TickThresholds(ctx, watch, later, thresholdWindow); err != nil {
		t.Fatal(err)
	}
	if got := f.changes(); got != "raised warning" {
		t.Fatalf("on the tick: %q", got)
	}
	if due, err = f.store.DueThresholds(ctx, f.now.Add(time.Hour), 500); err != nil || contains(due, f.device) {
		t.Fatalf("still due: %v %v", due, err)
	}
	events := f.events()
	if raised := events[len(events)-1].Payload; raised["transition"] != "raised" || raised["value"] != 7.5 || raised["set_uuid"] != f.set || raised["condition"] != "above" {
		t.Fatalf("raised %+v", raised)
	}
	empty := f.document(2, 5, 60)
	empty.Parameters = []thresholds.Parameter{}
	f.apply(empty, later)
	if got := f.changes(); got != "raised warning, ended normal" {
		t.Fatalf("removed: %q", got)
	}
	var ended map[string]any
	for _, event := range f.events() {
		if event.Payload["transition"] == "ended" {
			ended = event.Payload
		}
	}
	if ended["reason"] != "thresholds_changed" || ended["set_uuid"] != f.set {
		t.Fatalf("ended %+v", ended)
	}
}

func TestThresholdAlertsDoNotFollowADeviceToAnotherOrganization(t *testing.T) {
	f := newThresholdFixture(t)
	watch := f.apply(f.document(1, 5, 0), f.now)
	f.read(watch, 6, f.now)
	f.organization = UUID()
	watch = f.apply(f.document(2, 5, 0), f.now.Add(time.Second))
	f.read(watch, 6, f.now.Add(time.Minute))
	if got := f.changes(); got != "raised warning, raised warning" {
		t.Fatalf("after the move: %q", got)
	}
}

func contains(values []string, value string) bool {
	for _, one := range values {
		if one == value {
			return true
		}
	}
	return false
}
