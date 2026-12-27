package app

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/sparkplug"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/sparkplug/pb"
	"google.golang.org/protobuf/proto"
)

const commandID = "5b1f8a52-7f0c-4c55-9a4e-2f6d0c1e7a10"

func resultPacket(edge, device, body string) sparkplug.Packet {
	return sparkplug.Packet{Topic: sparkplug.Topic{Group: "adapters-org", Kind: "DDATA", Edge: edge, Device: device}, BodyKind: commandResultKind, Body: []byte(body)}
}

func holding() *Application {
	return &Application{
		definitions: map[string]devices.Definition{"device": {DeviceUUID: "device", Source: devices.Source{ConnectionUUID: "connection", EdgeNodeID: "adapter-a", DeviceID: "src-1"}}},
		pending:     map[string]*pendingCommand{commandID: {Request: devices.Command{UUID: commandID, DeviceUUID: "device"}, SentAt: time.Now(), Sent: true}},
	}
}

func TestRefusedResultFailsItsCommandWithTheReason(t *testing.T) {
	for reason, words := range commandRefusals {
		a := holding()
		body := `{"command_uuid":"` + commandID + `","outcome":"refused","reason":"` + reason + `","status":null,"at":"2026-11-29T16:00:00Z"}`
		if !a.refuseCommand(devices.Connection{UUID: "connection"}, resultPacket("adapter-a", "src-1", body)) {
			t.Fatalf("%s: the command was not failed", reason)
		}
		p := a.pending[commandID]
		if p.Outcome != "failed" || p.Reason != reason || p.Diagnostic != words {
			t.Fatalf("%s: got %q %q %q", reason, p.Outcome, p.Reason, p.Diagnostic)
		}
	}
}

func TestRefusalNamesTheServersStatus(t *testing.T) {
	a := holding()
	body := `{"command_uuid":"` + commandID + `","outcome":"refused","reason":"out_of_range","status":{"code":2151415808,"name":"BadOutOfRange"},"at":"2026-11-29T16:00:00Z"}`
	a.refuseCommand(devices.Connection{UUID: "connection"}, resultPacket("adapter-a", "src-1", body))
	if got, want := a.pending[commandID].Diagnostic, commandRefusals["out_of_range"]+" The server answered BadOutOfRange."; got != want {
		t.Fatalf("got %q", got)
	}
}

func TestAReasonTheRuntimeDoesNotKnowIsStillARefusal(t *testing.T) {
	a := holding()
	body := `{"command_uuid":"` + commandID + `","outcome":"refused","reason":"something_new","status":null}`
	if !a.refuseCommand(devices.Connection{UUID: "connection"}, resultPacket("adapter-a", "src-1", body)) || a.pending[commandID].Reason != "refused" {
		t.Fatal("an unknown reason must fail the command as refused")
	}
}

func TestAcceptedLeavesTheCommandPending(t *testing.T) {
	a := holding()
	body := `{"command_uuid":"` + commandID + `","outcome":"accepted","status":{"code":0,"name":"Good"},"at":"2026-11-29T16:00:00Z"}`
	if a.refuseCommand(devices.Connection{UUID: "connection"}, resultPacket("adapter-a", "src-1", body)) || a.pending[commandID].Outcome != "" {
		t.Fatal("an accepted write is not an outcome: only a reading observes a command")
	}
}

func TestAResultIsUsedOnlyFromTheCommandedDevice(t *testing.T) {
	body := `{"command_uuid":"` + commandID + `","outcome":"refused","reason":"not_found","status":null}`
	cases := map[string]func(a *Application) bool{
		"another device": func(a *Application) bool {
			return a.refuseCommand(devices.Connection{UUID: "connection"}, resultPacket("adapter-a", "src-2", body))
		},
		"another edge node": func(a *Application) bool {
			return a.refuseCommand(devices.Connection{UUID: "connection"}, resultPacket("adapter-b", "src-1", body))
		},
		"another connection": func(a *Application) bool {
			return a.refuseCommand(devices.Connection{UUID: "other"}, resultPacket("adapter-a", "src-1", body))
		},
		"not a result": func(a *Application) bool {
			return a.refuseCommand(devices.Connection{UUID: "connection"}, resultPacket("adapter-a", "src-1", "{"))
		},
		"an unknown command": func(a *Application) bool {
			delete(a.pending, commandID)
			return a.refuseCommand(devices.Connection{UUID: "connection"}, resultPacket("adapter-a", "src-1", body))
		},
		"a decided command": func(a *Application) bool {
			a.pending[commandID].Outcome = "observed"
			return a.refuseCommand(devices.Connection{UUID: "connection"}, resultPacket("adapter-a", "src-1", body)) || a.pending[commandID].Outcome != "observed"
		},
	}
	for name, run := range cases {
		if a := holding(); run(a) {
			t.Fatalf("%s: the result was used", name)
		}
	}
}

func TestACommandCarriesItsIdOnlyWhenAsked(t *testing.T) {
	metric, err := sparkplug.EncodeMetric("temperature_setpoint", "Double", 23.0)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", commandID} {
		raw, err := commandPayload(metric, time.UnixMilli(sdkFixtureTime), id)
		if err != nil {
			t.Fatal(err)
		}
		var payload pb.Payload
		if err = proto.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.GetUuid() != id || (id == "") != (payload.Uuid == nil) || len(payload.Metrics) != 1 {
			t.Fatalf("id %q: got uuid %q", id, payload.GetUuid())
		}
	}
}

// The status name is the adapter's text and goes into a text column, which takes no
// NUL and no half of a character.
func TestTheServersStatusNameCanAlwaysBeStored(t *testing.T) {
	a := holding()
	name := `Bad\u0000` + strings.Repeat("é", 100)
	body := `{"command_uuid":"` + commandID + `","outcome":"refused","reason":"out_of_range","status":{"code":1,"name":"` + name + `"}}`
	a.refuseCommand(devices.Connection{UUID: "connection"}, resultPacket("adapter-a", "src-1", body))
	got := a.pending[commandID].Diagnostic
	if !utf8.ValidString(got) || strings.ContainsRune(got, 0) || !strings.Contains(got, "Bad") {
		t.Fatalf("got %q", got)
	}
}
