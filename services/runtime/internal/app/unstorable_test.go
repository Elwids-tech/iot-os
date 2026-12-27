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
	"github.com/Elwids-tech/iot-os/services/runtime/internal/sparkplug"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/sparkplug/pb"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/storage"
	"github.com/nats-io/nats.go"
	"google.golang.org/protobuf/proto"
)

// The storage consumer handles one message at a time, so a message the database can
// never take must be dead-lettered, not retried: it would hold every organization's
// telemetry behind it.
func TestUnstorableTelemetry(t *testing.T) {
	url := os.Getenv("DEVICE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("Requires isolated Devices database")
	}
	if !strings.Contains(url, "/iot_devices_test?") {
		t.Fatal("Refusing non-test database")
	}
	ctx := context.Background()
	store, err := storage.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Pool.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	d := devices.Definition{OrganizationUUID: storage.UUID(), DeviceUUID: storage.UUID(), ConfigurationUUID: storage.UUID()}
	defer func() {
		for _, table := range []string{"telemetry_events", "telemetry_outbox", "observations", "diagnostics", "latest", "usage_data_points", "devices"} {
			_, e := store.Pool.Exec(ctx, "DELETE FROM device_runtime."+table+" WHERE organization_uuid=$1", d.OrganizationUUID)
			must(e)
		}
		_, e := store.Pool.Exec(ctx, "DELETE FROM device_runtime.outbox WHERE event->'payload'->>'organization_uuid'=$1", d.OrganizationUUID)
		must(e)
	}()
	must(store.Apply(ctx, d, 1, "device.applied.v1"))
	a := &Application{Store: store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ctx: ctx,
		definitions: map[string]devices.Definition{d.DeviceUUID: d}, appliedGeneration: map[string]int{d.DeviceUUID: 1}}
	store1 := func(readings []devices.Reading) error {
		raw, e := json.Marshal(devices.Telemetry{UUID: storage.UUID(), Definition: d, Generation: 1, Readings: readings})
		must(e)
		return a.storeTelemetry(&nats.Msg{Data: raw})
	}
	now := time.Now().UTC()
	reading := devices.Reading{ParameterUUID: storage.UUID(), Key: "state", DataType: "string", Value: "on\x00", Quality: "good", ObservedAt: now, ReceivedAt: now}

	// A message queued before values were filtered at decode.
	err = store1([]devices.Reading{reading})
	if err == nil || !isPermanent(err) {
		t.Fatalf("a value the database can never store must be permanent, got %v", err)
	}

	// What a device sends today is stored, as an invalid reading.
	str := uint32(pb.DataType_String)
	seq := uint64(0)
	payload := &pb.Payload{Seq: &seq, Metrics: []*pb.Payload_Metric{
		{Name: proto.String("bdSeq"), Datatype: proto.Uint32(uint32(pb.DataType_Int64)), Value: &pb.Payload_Metric_LongValue{}},
		{Name: proto.String("state"), Datatype: &str, Value: &pb.Payload_Metric_StringValue{StringValue: "on\x00"}},
	}}
	raw, err := proto.Marshal(payload)
	must(err)
	packet, err := sparkplug.NewEngine().Accept("connection", "spBv1.0/group/NBIRTH/edge", raw, now)
	must(err)
	profile := devices.Profile{Parameters: []devices.Parameter{{UUID: reading.ParameterUUID, Key: "state", DataType: "string", ReportsState: true}}}
	d.Mappings = []devices.Mapping{{ParameterUUID: reading.ParameterUUID, Metric: "state", Datatype: "String"}}
	readings := devices.Readings(d, profile, packet.Metrics, map[string]devices.Reading{}, now)
	if len(readings) != 1 || readings[0].Quality != "invalid" || readings[0].Value != nil || readings[0].Diagnostic == "" {
		t.Fatalf("readings %+v", readings)
	}
	must(store1(readings))
	// The birth goes to the control plane as a runtime event.
	must(store.Emit(ctx, "discovery.birth.v1", map[string]any{"organization_uuid": d.OrganizationUUID, "metrics": packet.Metrics}))
}
