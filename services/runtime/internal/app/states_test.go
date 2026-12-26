package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/storage"
)

// One request answers a board: a device the runtime has no session for is unknown from when
// it was last heard from, whatever its last state was, and so is one it does not serve.
func TestStateRunsUseThePlatformsRuleForOldReadings(t *testing.T) {
	a := driftApplication(t)
	ctx := a.ctx
	parameter, org := storage.UUID(), storage.UUID()
	canonical, _ := json.Marshal(devices.Profile{SchemaVersion: "device-profile.v1", Parameters: []devices.Parameter{{UUID: parameter, Key: "on", Label: "On", Kind: "state", DataType: "boolean"}}})
	sum := sha256.Sum256(canonical)
	d := devices.Definition{SchemaVersion: "device-configuration.v1", DeviceUUID: storage.UUID(), OrganizationUUID: org, ConfigurationUUID: storage.UUID(), ProfileCanonicalJSON: string(canonical), ProfileHash: hex.EncodeToString(sum[:])}
	t.Cleanup(func() { purgeDevice(t, a.Store, d.DeviceUUID) })
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := a.Store.Apply(ctx, d, 1, "device.applied.v1"); err != nil {
		t.Fatal(err)
	}
	last := now.Add(-40 * time.Minute)
	if err := a.Store.Persist(ctx, devices.Telemetry{Generation: 1, UUID: storage.UUID(), Definition: d, SessionID: "s", Readings: []devices.Reading{
		{ParameterUUID: parameter, Key: "on", Label: "On", DataType: "boolean", Value: true, Quality: "good", ObservedAt: last, ReceivedAt: last}}}); err != nil {
		t.Fatal(err)
	}
	a.definitions[d.DeviceUUID] = d
	a.compatible[d.DeviceUUID] = true
	a.activeSince = map[string]time.Time{d.DeviceUUID: now.Add(-time.Hour)}

	ask := func(organization string, change func(map[string]any)) (int, []stateRunAnswer) {
		body := map[string]any{"organization_uuid": organization, "from": now.Add(-time.Hour).Format(time.RFC3339Nano), "to": now.Add(time.Hour).Format(time.RFC3339Nano), "retention_days": 30, "max_points": 100,
			"series": []map[string]any{{"device_uuid": d.DeviceUUID, "parameter_uuid": parameter, "seen_at": now.Add(-10 * time.Minute)}, {"device_uuid": storage.UUID(), "parameter_uuid": parameter}}}
		if change != nil {
			change(body)
		}
		raw, _ := json.Marshal(body)
		response := httptest.NewRecorder()
		a.stateRunsHTTP(response, httptest.NewRequest(http.MethodPost, "/internal/measurements/states", bytes.NewReader(raw)))
		var answer struct {
			Data struct {
				Series []stateRunAnswer `json:"series"`
			} `json:"data"`
		}
		_ = json.Unmarshal(response.Body.Bytes(), &answer)
		return response.Code, answer.Data.Series
	}
	status, series := ask(org, nil)
	if status != 200 || len(series) != 2 {
		t.Fatalf("%d %+v", status, series)
	}
	one := series[0]
	if one.Presence != "offline" || one.Known || len(one.Timeline) != 3 || one.Timeline[0].Known || one.Timeline[1].Value != true || one.Timeline[2].Known {
		t.Fatalf("an offline device: %+v", one)
	}
	if got := one.Timeline[2].From; got.Sub(now.Add(-10*time.Minute)).Abs() > time.Millisecond {
		t.Errorf("unknown from %s, not from when it was last heard", got)
	}
	if series[1].Known || series[1].Presence != "unknown" || series[1].LastAt != nil {
		t.Errorf("a device the runtime does not serve: %+v", series[1])
	}

	if status, _ = ask(storage.UUID(), nil); status != 404 {
		t.Errorf("another organization's device answered %d", status)
	}
	for name, change := range map[string]func(map[string]any){
		"no readings": func(body map[string]any) { body["series"] = []any{} },
		"no period":   func(body map[string]any) { body["to"] = body["from"] },
		"no device": func(body map[string]any) {
			body["series"] = []map[string]any{{"device_uuid": "x", "parameter_uuid": parameter}}
		},
		"no resolution": func(body map[string]any) { body["max_points"] = 0 },
	} {
		if status, _ = ask(org, change); status != 422 {
			t.Errorf("%s answered %d", name, status)
		}
	}
}

func TestQuietFrom(t *testing.T) {
	last := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	seen := last.Add(30 * time.Minute)
	for name, one := range map[string]struct {
		fresh  time.Duration
		online bool
		seen   *time.Time
		want   time.Duration
	}{
		"online, past its interval":       {10 * time.Minute, true, &seen, 10 * time.Minute},
		"online, waiting for a report":    {0, true, &seen, 0},
		"offline, heard after the report": {0, false, &seen, 30 * time.Minute},
		"offline, interval first":         {10 * time.Minute, false, &seen, 10 * time.Minute},
		"offline, silence first":          {time.Hour, false, &seen, 30 * time.Minute},
		"offline, never heard":            {0, false, nil, 0},
	} {
		if got := quietFrom(one.fresh, one.online, one.seen)(last).Sub(last); got != one.want {
			t.Errorf("%s: %s after the report, not %s", name, got, one.want)
		}
	}
}
