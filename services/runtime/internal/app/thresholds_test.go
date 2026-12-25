package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/storage"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/thresholds"
	"github.com/nats-io/nats.go"
)

const controlThresholds = "device.thresholds.v1"

func purgeThresholds(t *testing.T, store *storage.Store, device string) {
	t.Helper()
	for _, statement := range []string{
		"DELETE FROM device_runtime.threshold_states WHERE device_uuid=$1",
		"DELETE FROM device_runtime.device_thresholds WHERE device_uuid=$1",
		"DELETE FROM device_runtime.outbox WHERE event->'payload'->>'device_uuid'=$1::text",
	} {
		if _, err := store.Pool.Exec(context.Background(), statement, device); err != nil {
			t.Error(err)
		}
	}
}

func outboxCount(t *testing.T, store *storage.Store, device, kind string) int {
	t.Helper()
	var count int
	if err := store.Pool.QueryRow(context.Background(), "SELECT count(*) FROM device_runtime.outbox WHERE event->>'type'=$1 AND event->'payload'->>'device_uuid'=$2", kind, device).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// Every document the contract lets a runtime read is taken, and is still in force after a
// restart.
func TestThresholdDocumentsAreTaken(t *testing.T) {
	a := driftApplication(t)
	a.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, example := range consumable(t, controlThresholds) {
		var event devices.Event
		if err := storage.Decode(example.Data, &event); err != nil {
			t.Fatal(err)
		}
		var sent thresholds.Document
		if err := storage.Decode(event.Payload, &sent); err != nil {
			t.Fatal(err)
		}
		purgeThresholds(t, a.Store, sent.DeviceUUID)
		t.Cleanup(func() { purgeThresholds(t, a.Store, sent.DeviceUUID) })
		if err := a.handleControl(event); err != nil {
			t.Fatalf("%s: %v", example.Description, err)
		}
		watch, ok := a.watched(sent.DeviceUUID)
		if !ok || watch.Document.Revision != sent.Revision || len(watch.Rules) != len(sent.Parameters) {
			t.Fatalf("%s: watching %+v", example.Description, watch)
		}
		restarted := &Application{ctx: a.ctx, Store: a.Store, Logger: a.Logger}
		if err := restarted.loadThresholds(a.ctx); err != nil {
			t.Fatal(err)
		}
		if held, ok := restarted.watched(sent.DeviceUUID); !ok || held.Document.Revision != sent.Revision {
			t.Fatalf("%s: after a restart %+v", example.Description, held)
		}
		// The snapshot carries the same document: nothing is applied or answered again.
		restarted.syncThresholds([]thresholds.Document{sent})
		if got := outboxCount(t, a.Store, sent.DeviceUUID, "device.thresholds.applied.v1"); got != 1 {
			t.Fatalf("%s: %d answers", example.Description, got)
		}
	}
	if err := a.handleControl(devices.Event{UUID: storage.UUID(), Type: controlThresholds, Payload: json.RawMessage(`{"revision":1}`)}); !isPermanent(err) {
		t.Fatalf("a document for no device: %v", err)
	}
}

// The evaluator reads committed telemetry with its own consumer, judges the devices that
// have thresholds, and completes a hold on the tick when no reading follows.
func TestThresholdEvaluatorReadsCommittedTelemetry(t *testing.T) {
	db, broker := os.Getenv("DEVICE_TEST_DATABASE_URL"), os.Getenv("DEVICE_TEST_NATS_URL")
	if db == "" || broker == "" {
		t.Skip("Requires isolated database and broker")
	}
	if !strings.Contains(db, "/iot_devices_test?") {
		t.Fatal("Refusing non-test database")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, err := storage.Open(ctx, db)
	must(err)
	t.Cleanup(store.Pool.Close)
	nc, err := nats.Connect(broker)
	must(err)
	t.Cleanup(nc.Close)
	js, err := nc.JetStream()
	must(err)
	if _, err = js.StreamInfo(devices.CommittedTelemetryStream); err != nats.ErrStreamNotFound {
		t.Fatal("requires unused committed stream", err)
	}
	a := &Application{ctx: ctx, Store: store, JS: js, NATS: nc, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	must(a.ensureCommittedStream())
	organization, temperature, humidity := storage.UUID(), storage.UUID(), storage.UUID()
	atOnce, onTick := storage.UUID(), storage.UUID()
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-done
		if err := js.DeleteStream(devices.CommittedTelemetryStream); err != nil {
			t.Error(err)
		}
		purgeThresholds(t, store, atOnce)
		purgeThresholds(t, store, onTick)
	})
	warm := 5.0
	for device, hold := range map[string]int{atOnce: 0, onTick: 2} {
		must(a.applyThresholds(thresholds.Document{OrganizationUUID: organization, DeviceUUID: device, Revision: 1, TimeZone: "UTC", Parameters: []thresholds.Parameter{{
			ParameterUUID: temperature, SetUUID: storage.UUID(), Kind: thresholds.KindNumeric, Definition: thresholds.Definition{HoldSeconds: hold, Ranges: []thresholds.Range{
				{Key: "r1", Level: thresholds.Normal}, {Key: "r2", From: &warm, Level: thresholds.Warning, Alert: true},
			}}}}}, true))
	}
	go func() { defer close(done); a.runThresholds(ctx) }()
	eventually := func(what string, check func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !check(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	eventually("no consumer", func() bool {
		_, err := js.ConsumerInfo(devices.CommittedTelemetryStream, thresholdConsumer)
		return err == nil
	})
	publish := func(device, parameter string, value float64) {
		t.Helper()
		now := time.Now().UTC()
		raw, err := json.Marshal(devices.CommittedTelemetry{EventID: storage.UUID(), OrganizationUUID: organization, DeviceUUID: device,
			Readings: []devices.CommittedReading{{ParameterUUID: parameter, DataType: "number", Value: value, Quality: "good", ObservedAt: now, ReceivedAt: now}}})
		must(err)
		_, err = js.Publish(devices.CommittedTelemetrySubject, raw)
		must(err)
	}
	publish(storage.UUID(), temperature, 9) // a device with no thresholds
	publish(atOnce, humidity, 9)            // a reading with none
	publish(atOnce, temperature, 9)
	publish(onTick, temperature, 9)
	for name, device := range map[string]string{"at once": atOnce, "on the tick": onTick} {
		eventually("no alert "+name, func() bool { return outboxCount(t, store, device, "threshold.transition.v1") == 1 })
	}
	eventually("messages left unacknowledged", func() bool {
		info, err := js.ConsumerInfo(devices.CommittedTelemetryStream, thresholdConsumer)
		return err == nil && info.NumPending == 0 && info.NumAckPending == 0
	})
}
