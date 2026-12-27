package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/rules"
)

// geofences deploys n rules of one new organization and device at the returned time, and
// removes them when the test ends.
func geofences(t *testing.T, n int) (*Store, []string, time.Time) {
	t.Helper()
	url := os.Getenv("DEVICE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("Requires isolated Devices database")
	}
	if !strings.Contains(url, "/iot_devices_test?") {
		t.Fatal("Refusing non-test database")
	}
	ctx := context.Background()
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Pool.Close)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile("../../../../contracts/rules/v1/definition.fixture.json")
	must(err)
	var d rules.Definition
	must(Decode(raw, &d))
	org := UUID()
	d.Binding.OrganizationUUID, d.Binding.DeviceUUID, d.Binding.ConfigurationUUID = org, UUID(), UUID()
	t.Cleanup(func() {
		for _, table := range []string{"rule_executions", "rule_heads", "devices"} {
			_, err = s.Pool.Exec(ctx, "DELETE FROM device_runtime."+table+" WHERE organization_uuid=$1", org)
			must(err)
		}
		_, err = s.Pool.Exec(ctx, `DELETE FROM device_runtime.outbox WHERE event->'payload'->>'organization_uuid'=$1`, org)
		must(err)
	})
	deg, metres := "deg", "m"
	profile := devices.Profile{SchemaVersion: "device-profile.v1", Parameters: []devices.Parameter{{UUID: d.Binding.LatitudeParameterUUID, DataType: "number", Kind: "measurement", ReportsState: true, Unit: &deg}, {UUID: d.Binding.LongitudeParameterUUID, DataType: "number", Kind: "measurement", ReportsState: true, Unit: &deg}, {UUID: *d.Binding.AccuracyParameterUUID, DataType: "number", Kind: "measurement", ReportsState: true, Unit: &metres}}}
	p, _ := json.Marshal(profile)
	hash := sha256.Sum256(p)
	device := devices.Definition{SchemaVersion: "device-configuration.v1", DeviceUUID: d.Binding.DeviceUUID, OrganizationUUID: org, ConfigurationUUID: d.Binding.ConfigurationUUID, ProfileCanonicalJSON: string(p), ProfileHash: hex.EncodeToString(hash[:])}
	for _, p := range profile.Parameters {
		device.Mappings = append(device.Mappings, devices.Mapping{ParameterUUID: p.UUID, Metric: p.UUID, Datatype: "Double"})
	}
	must(s.Apply(ctx, device, 1, "device.applied.v1"))
	at := time.Date(2090, 1, 1, 0, 0, 0, 0, time.UTC)
	deploy := func() string {
		definition := d
		definition.UUID, definition.VersionUUID = UUID(), UUID()
		must(s.DeployRule(ctx, rules.Deployment{OperationUUID: definition.VersionUUID, RuleUUID: definition.UUID, OrganizationUUID: org, Generation: 1, Target: "active", Definition: &definition}, at))
		return definition.VersionUUID
	}
	operations := make([]string, n)
	for i := range operations {
		operations[i] = deploy()
	}
	return s, operations, at
}

type geofenceExecution struct {
	enabled bool
	reason  *string
	updated time.Time
	events  int
}

func executionOf(t *testing.T, s *Store, operation string) geofenceExecution {
	t.Helper()
	var x geofenceExecution
	err := s.Pool.QueryRow(context.Background(), `SELECT enabled,stopped_reason,updated_at,
 (SELECT count(*) FROM device_runtime.outbox WHERE event->>'type'='workflow.suspended.v1' AND event->'payload'->>'operation_uuid'=$1::text)
 FROM device_runtime.rule_executions WHERE operation_uuid=$1::uuid`, operation).Scan(&x.enabled, &x.reason, &x.updated, &x.events)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func change(t *testing.T, s *Store, column, path, value, operation string) {
	t.Helper()
	if _, err := s.Pool.Exec(context.Background(), `UPDATE device_runtime.rule_executions SET `+column+`=jsonb_set(`+column+`,$1::text[],to_jsonb($2::text)) WHERE operation_uuid=$3`, "{"+path+"}", value, operation); err != nil {
		t.Fatal(err)
	}
}

// Every organization's geofences are evaluated in one transaction, so one whose own
// definition or state cannot be evaluated is suspended; otherwise it would stop all of
// them for good.
func TestAGeofenceThatCannotBeEvaluatedIsSuspendedAlone(t *testing.T) {
	s, operations, at := geofences(t, 3)
	badState, badDefinition, healthy := operations[0], operations[1], operations[2]
	change(t, s, "state", "condition", "nowhere", badState)
	if _, err := s.Pool.Exec(context.Background(), `UPDATE device_runtime.rule_executions SET definition=jsonb_set(definition,'{policy,max_gap_seconds}','0') WHERE operation_uuid=$1`, badDefinition); err != nil {
		t.Fatal(err)
	}

	if err := s.TickRules(context.Background(), at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	for operation, wantEnabled := range map[string]bool{badState: false, badDefinition: false, healthy: true} {
		x := executionOf(t, s, operation)
		if x.enabled != wantEnabled || !x.updated.Equal(at.Add(time.Minute)) {
			t.Fatalf("enabled %v at %s, want %v", x.enabled, x.updated, wantEnabled)
		}
		if wantEnabled && x.events != 0 || !wantEnabled && (x.events != 1 || x.reason == nil || *x.reason == "") {
			t.Fatalf("suspension events %d, reason %v", x.events, x.reason)
		}
	}
}

// A rule this build cannot read, as after a rollback or a release that changes what is
// hashed, is not at fault: evaluation waits for the right build, as for a passing
// failure, and no rule is turned off.
func TestAGeofenceThisBuildCannotReadIsRetriedNotSuspended(t *testing.T) {
	for name, skew := range map[string]struct{ column, path, value, right string }{
		"evaluator version":       {"definition", "evaluator_version", "geofence.v2", "geofence.v1"},
		"changed definition hash": {"state", "definition_hash", "another-build", ""},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, operations, at := geofences(t, 2)
			skewed, healthy := operations[0], operations[1]
			if skew.right == "" {
				if err := s.Pool.QueryRow(ctx, `SELECT definition_hash FROM device_runtime.rule_executions WHERE operation_uuid=$1`, skewed).Scan(&skew.right); err != nil {
					t.Fatal(err)
				}
			}
			change(t, s, skew.column, skew.path, skew.value, skewed)

			if err := s.TickRules(ctx, at.Add(time.Minute)); err == nil {
				t.Fatal("evaluation went on past a rule this build cannot read")
			}
			for _, operation := range []string{skewed, healthy} {
				if x := executionOf(t, s, operation); !x.enabled || x.events != 0 || !x.updated.Equal(at) {
					t.Fatalf("enabled %v, events %d, updated %s: a failed evaluation must change nothing", x.enabled, x.events, x.updated)
				}
			}

			change(t, s, skew.column, skew.path, skew.right, skewed)
			if err := s.TickRules(ctx, at.Add(2*time.Minute)); err != nil {
				t.Fatal(err)
			}
			if x := executionOf(t, s, skewed); !x.enabled || !x.updated.Equal(at.Add(2*time.Minute)) {
				t.Fatalf("enabled %v, updated %s: evaluation did not recover", x.enabled, x.updated)
			}
		})
	}
}
