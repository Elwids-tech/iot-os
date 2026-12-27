package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/storage"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/thresholds"
	"github.com/nats-io/nats.go"
)

// The evaluator judges messages in order, so one the database refuses for its data must be
// set aside: it would hold every device's thresholds behind it. Anything else, however long
// it lasts, is waited for, since nothing replays a dead letter.
func TestThresholdMessagesAreSetAsideOnlyForTheirData(t *testing.T) {
	broker := os.Getenv("DEVICE_TEST_NATS_URL")
	if broker == "" {
		t.Skip("Requires isolated broker")
	}
	a := driftApplication(t)
	a.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	nc, err := nats.Connect(broker)
	must(err)
	t.Cleanup(nc.Close)
	a.JS, err = nc.JetStream()
	must(err)
	a.NATS = nc
	must(a.ensureDeadLetterStream())
	t.Cleanup(func() {
		_ = a.JS.PurgeStream(DeadLetterStream, &nats.StreamPurgeRequest{Subject: deadLetterSubject + thresholdConsumer})
	})
	organization, device, number, state := storage.UUID(), storage.UUID(), storage.UUID(), storage.UUID()
	warm := 5.0
	t.Cleanup(func() { purgeThresholds(t, a.Store, device) })
	must(a.applyThresholds(thresholds.Document{OrganizationUUID: organization, DeviceUUID: device, Revision: 1, TimeZone: "UTC", Parameters: []thresholds.Parameter{
		{ParameterUUID: number, SetUUID: storage.UUID(), Kind: thresholds.KindNumeric, Definition: thresholds.Definition{Ranges: []thresholds.Range{
			{Key: "r1", Level: thresholds.Normal}, {Key: "r2", From: &warm, Level: thresholds.Warning, Alert: true},
		}}},
		{ParameterUUID: state, SetUUID: storage.UUID(), Kind: thresholds.KindValues, Definition: thresholds.Definition{Values: []thresholds.State{
			{Value: "fault", Level: thresholds.Warning, Alert: true},
		}}},
	}}, true))

	// Makes every write of the device's state run the given PL/pgSQL; none lets writes through.
	sql := func(statement string) {
		t.Helper()
		_, err := a.Store.Pool.Exec(context.Background(), statement)
		must(err)
	}
	fail := func(body string) {
		t.Helper()
		sql("DROP TRIGGER IF EXISTS threshold_write_fails ON device_runtime.threshold_states")
		sql("DROP FUNCTION IF EXISTS device_runtime.threshold_write_fails")
		if body == "" {
			return
		}
		sql(`CREATE FUNCTION device_runtime.threshold_write_fails() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 IF NEW.device_uuid = '` + device + `' THEN ` + body + `; END IF; RETURN NEW; END $$`)
		sql("CREATE TRIGGER threshold_write_fails BEFORE INSERT OR UPDATE ON device_runtime.threshold_states FOR EACH ROW EXECUTE FUNCTION device_runtime.threshold_write_fails()")
	}
	t.Cleanup(func() { fail("") })
	fail("")

	// Judges one reading, stopping at the given number of waits as a shutdown would.
	judge := func(parameter string, value any, limit int, waited func(int)) (bool, int) {
		t.Helper()
		now := time.Now().UTC()
		raw, err := json.Marshal(devices.CommittedTelemetry{EventID: storage.UUID(), OrganizationUUID: organization, DeviceUUID: device,
			Readings: []devices.CommittedReading{{ParameterUUID: parameter, DataType: "number", Value: value, Quality: "good", ObservedAt: now, ReceivedAt: now}}})
		must(err)
		waits := 0
		done := a.judgeMessage(context.Background(), &nats.Msg{Subject: devices.CommittedTelemetrySubject, Data: raw}, nil,
			func(time.Duration) bool {
				waits++
				if waited != nil {
					waited(waits)
				}
				return waits < limit
			})
		return done, waits
	}
	letters := func(what string, want uint64) {
		t.Helper()
		if got := a.deadLetters.Load(); got != want {
			t.Fatalf("%s: %d dead letters", what, got)
		}
	}

	for what, body := range map[string]string{
		"a full disk":         "RAISE disk_full",
		"a statement timeout": "RAISE query_canceled",
		"a lost connection":   "PERFORM pg_terminate_backend(pg_backend_pid())",
		// Only a release whose schema and binary differ meets a constraint here.
		"a refused row": "RAISE check_violation",
	} {
		fail(body)
		if done, waits := judge(number, 9, 12, nil); done || waits != 12 {
			t.Fatalf("%s: done %v after %d waits", what, done, waits)
		}
		letters(what, 0)
	}
	// An unreachable database too.
	unreachable, err := storage.Open(context.Background(), os.Getenv("DEVICE_TEST_DATABASE_URL"))
	must(err)
	unreachable.Pool.Close()
	working := a.Store
	a.Store = unreachable
	done, waits := judge(number, 9, 12, nil)
	a.Store = working
	if done || waits != 12 {
		t.Fatalf("an unreachable database: done %v after %d waits", done, waits)
	}
	letters("an unreachable database", 0)

	// Once the fault passes, the reading that waited is judged.
	fail("RAISE disk_full")
	if done, waits := judge(number, 9, 100, func(n int) {
		if n == 8 {
			fail("")
		}
	}); !done || waits != 8 {
		t.Fatalf("after the fault: done %v after %d waits", done, waits)
	}
	letters("after the fault", 0)
	if got := outboxCount(t, a.Store, device, "threshold.transition.v1"); got != 1 {
		t.Fatalf("%d alerts", got)
	}

	// A value the database can never store: jsonb takes no NUL.
	if done, waits := judge(state, "on\x00", 12, nil); !done || waits != 0 {
		t.Fatalf("a data error: done %v after %d waits", done, waits)
	}
	letters("a data error", 1)
}
