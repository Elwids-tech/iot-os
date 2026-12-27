package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/storage"
)

func latestBatch(t *testing.T, a *Application, token, org string, devices ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/internal/measurements/latest-batch?organization_uuid="+org+"&devices="+strings.Join(devices, ","), nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	a.Handler().ServeHTTP(response, req)
	return response
}

// The batch read is internal: it needs the control token, refuses the whole request
// when a device the runtime serves belongs to another organization, and rejects a
// malformed device list before touching storage.
func TestLatestBatchRefusesUnauthenticatedForeignAndMalformedRequests(t *testing.T) {
	d := devices.Definition{DeviceUUID: storage.UUID(), OrganizationUUID: storage.UUID(), ConfigurationUUID: storage.UUID()}
	a := &Application{Control: &ControlClient{Token: "batch-test-token"}, definitions: map[string]devices.Definition{d.DeviceUUID: d}, compatible: map[string]bool{}, activeSince: map[string]time.Time{}}
	if response := latestBatch(t, a, "", d.OrganizationUUID, d.DeviceUUID); response.Code != 401 {
		t.Fatalf("expected 401 without the control token, got %d", response.Code)
	}
	if response := latestBatch(t, a, "batch-test-token", storage.UUID(), d.DeviceUUID); response.Code != 404 {
		t.Fatalf("expected 404 for a device of another organization, got %d %s", response.Code, response.Body.String())
	}
	many := make([]string, 101)
	for i := range many {
		many[i] = storage.UUID()
	}
	for name, list := range map[string][]string{"empty": {}, "101 devices": many, "a repeat": {d.DeviceUUID, d.DeviceUUID}, "not a uuid": {"meter-001"}} {
		if response := latestBatch(t, a, "batch-test-token", d.OrganizationUUID, list...); response.Code != 422 {
			t.Fatalf("%s: expected 422, got %d %s", name, response.Code, response.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/internal/measurements/latest-batch?organization_uuid="+storage.UUID()+"&devices[]="+d.DeviceUUID, nil)
	req.Header.Set("Authorization", "Bearer batch-test-token")
	response := httptest.NewRecorder()
	a.Handler().ServeHTTP(response, req)
	if response.Code != 404 {
		t.Fatalf("devices[] must be read like the comma list: got %d", response.Code)
	}
}

// One request: an active device gets latestHTTP's downgrades and presence, a device
// the runtime no longer serves is marked inactive, and a device with nothing retained
// answers with no readings rather than a value.
func TestLatestBatchMarksInactiveDevicesAndDowngradesActiveOnes(t *testing.T) {
	a := driftApplication(t)
	ctx := a.ctx
	volt := "V"
	parameter := storage.UUID()
	profile := devices.Profile{SchemaVersion: "device-profile.v1", Parameters: []devices.Parameter{{UUID: parameter, Key: "voltage", Label: "Voltage", Kind: "measurement", DataType: "number", Unit: &volt}}}
	canonical, _ := json.Marshal(profile)
	sum := sha256.Sum256(canonical)
	org := storage.UUID()
	active := devices.Definition{SchemaVersion: "device-configuration.v1", DeviceUUID: storage.UUID(), OrganizationUUID: org, ConfigurationUUID: storage.UUID(), ProfileCanonicalJSON: string(canonical), ProfileHash: hex.EncodeToString(sum[:])}
	inactive := devices.Definition{SchemaVersion: "device-configuration.v1", DeviceUUID: storage.UUID(), OrganizationUUID: org, ConfigurationUUID: storage.UUID(), ProfileCanonicalJSON: string(canonical), ProfileHash: hex.EncodeToString(sum[:])}
	silent := storage.UUID()
	t.Cleanup(func() {
		purgeDevice(t, a.Store, active.DeviceUUID)
		purgeDevice(t, a.Store, inactive.DeviceUUID)
	})
	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, d := range []devices.Definition{active, inactive} {
		if err := a.Store.Apply(ctx, d, 1, "device.applied.v1"); err != nil {
			t.Fatal(err)
		}
		reading := devices.Reading{ParameterUUID: parameter, Key: "voltage", Label: "Voltage", DataType: "number", Unit: &volt, Value: 230, Quality: "good", ObservedAt: now, ReceivedAt: now}
		if err := a.Store.Persist(ctx, devices.Telemetry{Generation: 1, UUID: storage.UUID(), Definition: d, SessionID: "s", Readings: []devices.Reading{reading}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Store.Apply(ctx, devices.Definition{DeviceUUID: inactive.DeviceUUID, OrganizationUUID: org}, 2, "device.deactivated.v1"); err != nil {
		t.Fatal(err)
	}
	a.definitions[active.DeviceUUID] = active
	a.compatible[active.DeviceUUID] = true
	a.activeSince = map[string]time.Time{active.DeviceUUID: now.Add(-time.Minute)}

	req := httptest.NewRequest(http.MethodGet, "/internal/measurements/latest-batch?organization_uuid="+org+"&devices="+strings.Join([]string{active.DeviceUUID, inactive.DeviceUUID, silent}, ","), nil)
	response := httptest.NewRecorder()
	a.latestBatchHTTP(response, req)
	if response.Code != 200 {
		t.Fatalf("expected 200, got %d %s", response.Code, response.Body.String())
	}
	var body struct {
		Data map[string]struct {
			Data              []devices.Reading `json:"data"`
			Presence          string            `json:"presence"`
			ConfigurationUUID string            `json:"configuration_uuid"`
			Processing        string            `json:"processing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 3 {
		t.Fatalf("expected an entry per requested device, got %v", body.Data)
	}
	got := body.Data[active.DeviceUUID]
	// The engine has no session for the source, so the retained good value is stale.
	if got.Presence != "offline" || got.ConfigurationUUID != active.ConfigurationUUID || got.Processing != "" || len(got.Data) != 1 || got.Data[0].Quality != "stale" || got.Data[0].Diagnostic != "Waiting for a current compatible source session." {
		t.Fatalf("active device: %+v", got)
	}
	got = body.Data[inactive.DeviceUUID]
	if got.Presence != "unknown" || got.ConfigurationUUID != "" || got.Processing != "inactive" || len(got.Data) != 1 || got.Data[0].Quality != "inactive" || fmt.Sprint(got.Data[0].Value) != "230" {
		t.Fatalf("inactive device: %+v", got)
	}
	got = body.Data[silent]
	if got.Presence != "unknown" || got.Processing != "inactive" || len(got.Data) != 0 {
		t.Fatalf("silent device: %+v", got)
	}

	// The single read's answer for the active device is the batch's entry.
	single := httptest.NewRecorder()
	a.latestHTTP(single, httptest.NewRequest(http.MethodGet, "/internal/measurements/latest?organization_uuid="+org+"&device_uuid="+active.DeviceUUID, nil))
	var one struct {
		Data     []devices.Reading `json:"data"`
		Presence string            `json:"presence"`
	}
	if err := json.Unmarshal(single.Body.Bytes(), &one); err != nil || single.Code != 200 {
		t.Fatal(single.Code, err)
	}
	if one.Presence != body.Data[active.DeviceUUID].Presence || len(one.Data) != 1 || one.Data[0].Quality != body.Data[active.DeviceUUID].Data[0].Quality || one.Data[0].Diagnostic != body.Data[active.DeviceUUID].Data[0].Diagnostic {
		t.Fatalf("single read %+v differs from the batch entry %+v", one, body.Data[active.DeviceUUID])
	}
}

// The API lists a stale value that is off automatic as overridden at the building, which
// one its source doubted never says. Only the batch tells the two apart: the API passes
// the single read on as it is, and its contract has no such field.
func TestLatestBatchSaysWhichStaleReadingsTheirSourceDoubted(t *testing.T) {
	a := driftApplication(t)
	good, doubted := storage.UUID(), storage.UUID()
	profile := devices.Profile{SchemaVersion: "device-profile.v1", Parameters: []devices.Parameter{{UUID: good, Key: "mode", Label: "Mode", Kind: "measurement", DataType: "number"}, {UUID: doubted, Key: "fan", Label: "Fan", Kind: "measurement", DataType: "number"}}}
	canonical, _ := json.Marshal(profile)
	sum := sha256.Sum256(canonical)
	d := devices.Definition{SchemaVersion: "device-configuration.v1", DeviceUUID: storage.UUID(), OrganizationUUID: storage.UUID(), ConfigurationUUID: storage.UUID(), ProfileCanonicalJSON: string(canonical), ProfileHash: hex.EncodeToString(sum[:])}
	t.Cleanup(func() { purgeDevice(t, a.Store, d.DeviceUUID) })
	if err := a.Store.Apply(a.ctx, d, 1, "device.applied.v1"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := a.Store.Persist(a.ctx, devices.Telemetry{Generation: 1, UUID: storage.UUID(), Definition: d, SessionID: "s", Readings: []devices.Reading{
		{ParameterUUID: good, Key: "mode", Label: "Mode", DataType: "number", Value: 2, Quality: "good", ObservedAt: now, ReceivedAt: now},
		{ParameterUUID: doubted, Key: "fan", Label: "Fan", DataType: "number", Value: 2, Quality: "uncertain", ObservedAt: now, ReceivedAt: now},
	}}); err != nil {
		t.Fatal(err)
	}
	a.definitions[d.DeviceUUID] = d
	a.compatible[d.DeviceUUID] = true
	a.activeSince = map[string]time.Time{d.DeviceUUID: now.Add(-time.Minute)}

	// The engine has no session for the source, so both retained values are stale.
	said := func(handler http.HandlerFunc, path string, readings func(body []byte) []map[string]any) map[string]string {
		t.Helper()
		response := httptest.NewRecorder()
		handler(response, httptest.NewRequest(http.MethodGet, "/internal/measurements/"+path+"organization_uuid="+d.OrganizationUUID, nil))
		found := map[string]string{}
		for _, reading := range readings(response.Body.Bytes()) {
			found[fmt.Sprint(reading["parameter_uuid"])] = fmt.Sprint(reading["quality"], " ", reading["uncertain"])
		}
		return found
	}
	batch := said(a.latestBatchHTTP, "latest-batch?devices="+d.DeviceUUID+"&", func(body []byte) []map[string]any {
		var answer struct {
			Data map[string]struct{ Data []map[string]any }
		}
		_ = json.Unmarshal(body, &answer)
		return answer.Data[d.DeviceUUID].Data
	})
	if want := map[string]string{good: "stale <nil>", doubted: "stale true"}; !maps.Equal(batch, want) {
		t.Errorf("the batch says %v, want %v", batch, want)
	}
	single := said(a.latestHTTP, "latest?device_uuid="+d.DeviceUUID+"&", func(body []byte) []map[string]any {
		var answer struct{ Data []map[string]any }
		_ = json.Unmarshal(body, &answer)
		return answer.Data
	})
	if want := map[string]string{good: "stale <nil>", doubted: "stale <nil>"}; !maps.Equal(single, want) {
		t.Errorf("the single read says %v, want %v", single, want)
	}
}

// The status report carries the telemetry stream counters (spec 030, T056) and
// degrades each subsystem separately when nothing is connected.
func TestStatusReportsStreamCounters(t *testing.T) {
	a := &Application{Control: &ControlClient{Token: "status-test-token"}}
	a.streamsOpen.Store(3)
	a.broadcaster.dropped.Store(2)
	req := httptest.NewRequest(http.MethodGet, "/internal/status", nil)
	req.Header.Set("Authorization", "Bearer status-test-token")
	response := httptest.NewRecorder()
	a.Handler().ServeHTTP(response, req)
	if response.Code != 200 {
		t.Fatalf("expected 200, got %d %s", response.Code, response.Body.String())
	}
	var body struct {
		Storage   string `json:"storage"`
		Messaging string `json:"messaging"`
		Streams   struct {
			Open    int64  `json:"open"`
			Dropped uint64 `json:"dropped"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Storage != "unavailable" || body.Messaging != "disconnected" || body.Streams.Open != 3 || body.Streams.Dropped != 2 {
		t.Fatalf("status: %s", response.Body.String())
	}
	// The process that answers holds the lock (ADR-046); built without one, its epoch is zero.
	if !strings.Contains(response.Body.String(), `"leadership":{"epoch":0,"instance":null,"role":"active","since":null}`) {
		t.Fatalf("status leadership: %s", response.Body.String())
	}
}

func TestAStandbyIsAliveNotReadyAndHasNoInternalAPI(t *testing.T) {
	handler := StandbyHandler()
	for path, want := range map[string]int{"/health/live": 200, "/health/ready": 503, "/internal/status": 503, "/internal/measurements/latest": 503} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != want {
			t.Errorf("%s = %d, want %d", path, response.Code, want)
		}
		if want == 503 && !strings.Contains(response.Body.String(), `"role":"standby"`) {
			t.Errorf("%s does not say it is a standby: %s", path, response.Body.String())
		}
	}
}

// An uncertain value is no more current than a good one once its device is away, so it
// becomes stale on the same three conditions. It keeps its source's own words, or the
// reader would take a value nobody vouched for as the last good one.
func TestAnUncertainLatestValueGoesStaleLikeAGoodOne(t *testing.T) {
	parameter, earlier := storage.UUID(), storage.UUID()
	profile := devices.Profile{SchemaVersion: "device-profile.v1", Parameters: []devices.Parameter{{UUID: parameter, Key: "temperature", Label: "Temperature", Kind: "measurement", DataType: "number", Reporting: &struct {
		StaleAfterSeconds int `json:"stale_after_seconds"`
	}{StaleAfterSeconds: 60}}}}
	canonical, _ := json.Marshal(profile)
	sum := sha256.Sum256(canonical)
	d := devices.Definition{SchemaVersion: "device-configuration.v1", DeviceUUID: storage.UUID(), OrganizationUUID: storage.UUID(), ConfigurationUUID: storage.UUID(), ProfileCanonicalJSON: string(canonical), ProfileHash: hex.EncodeToString(sum[:])}
	now := time.Now().UTC()
	const reason = "Uncertain value (UncertainLastUsableValue)"
	for name, c := range map[string]struct {
		configuration       string
		received, activated time.Time
		online, compatible  bool
		quality, diagnostic string
	}{
		"current":                {d.ConfigurationUUID, now, now.Add(-time.Hour), true, true, "uncertain", reason},
		"offline":                {d.ConfigurationUUID, now, now.Add(-time.Hour), false, true, "stale", "Waiting for a current compatible source session. " + reason},
		"incompatible":           {d.ConfigurationUUID, now, now.Add(-time.Hour), true, false, "stale", "Waiting for a current compatible source session. " + reason},
		"too old":                {d.ConfigurationUUID, now.Add(-2 * time.Minute), now.Add(-time.Hour), true, true, "stale", "The parameter’s freshness interval has elapsed. " + reason},
		"before activation":      {d.ConfigurationUUID, now.Add(-2 * time.Minute), now.Add(-time.Minute), true, true, "stale", "Retained reading; waiting for telemetry after activation. " + reason},
		"previous configuration": {earlier, now, now.Add(-time.Hour), true, true, "stale", "Retained from the previous configuration; waiting for telemetry. " + reason},
	} {
		carried := []storage.CarriedReading{{ConfigurationUUID: c.configuration, Reading: devices.Reading{ParameterUUID: parameter, Key: "temperature", DataType: "number", Value: 21.5, Quality: "uncertain", Diagnostic: reason, ObservedAt: c.received, ReceivedAt: c.received}}}
		readings, err := latestReadings(latestState{definition: d, exists: true, compatible: c.compatible, activeSince: c.activated}, c.online, carried)
		if err != nil {
			t.Fatal(name, err)
		}
		if len(readings) != 1 || readings[0].Value != 21.5 || readings[0].Quality != c.quality || readings[0].Diagnostic != c.diagnostic {
			t.Errorf("%s: %+v", name, readings)
		}
	}
}
