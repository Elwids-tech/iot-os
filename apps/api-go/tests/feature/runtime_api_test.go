package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"app/domain/devices"
	"app/tests"
)

const (
	outboxFree   = "00000000-0000-4000-8000-0000000000a1"
	outboxLapsed = "00000000-0000-4000-8000-0000000000a2"
)

var asRuntime = map[string]string{"Authorization": "Bearer " + tests.RuntimeToken}

// The device runtime's snapshot and outbox (spec 041, T062, T063), replayed against
// what the PHP application answered. The leases a claim gives are this build's own, so
// the acknowledgements that need one send it and compare the answer.
func Test_internal_devices_state_and_outbox(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "runtime.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	runtime := tests.NewBrowser(t, client.Client)
	for _, name := range []string{"state.guest", "state.wrong", "state", "claim.guest"} {
		runtime.Replay("runtime." + name)
	}

	var claimed struct {
		Data []struct {
			UUID       string `json:"uuid"`
			LeaseToken string `json:"lease_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(runtime.Replay("runtime.claim").Body), &claimed); err != nil {
		t.Fatal(err)
	}
	leases := map[string]string{}
	for _, row := range claimed.Data {
		leases[row.UUID] = row.LeaseToken
	}
	if leases[outboxFree] == "" || leases[outboxLapsed] == "" || leases[outboxFree] == leases[outboxLapsed] {
		t.Fatalf("the claim gave the leases %v", leases)
	}
	runtime.Replay("runtime.claim.again")

	for _, name := range []string{"guest", "check.empty", "check.text", "check.list", "unknown", "not-a-uuid", "unknown.guest", "unknown.empty", "stale", "held", "published"} {
		runtime.Replay("runtime.ack." + name)
	}
	tests.Matches(t, "runtime.ack", runtime.Send(http.MethodPost, "/api/internal/devices/outbox/"+outboxFree+"/ack",
		map[string]any{"lease_token": leases[outboxFree]}, asRuntime))
	runtime.Replay("runtime.ack.again")

	runtime.Replay("runtime.acknowledge.guest")
	for _, name := range []string{"empty", "none", "text", "keyed", "many", "row", "row.text", "row.uuid", "row.lease"} {
		runtime.Replay("runtime.acknowledge.check." + name)
	}
	var sent struct {
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(tests.Recorded(t, "runtime.acknowledge").Request.Body, &sent); err != nil {
		t.Fatal(err)
	}
	for _, row := range sent.Rows {
		if row["uuid"] == outboxLapsed {
			row["lease_token"] = leases[outboxLapsed]
		}
	}
	tests.Matches(t, "runtime.acknowledge", runtime.Send(http.MethodPost, "/api/internal/devices/outbox/ack", sent, asRuntime))
	organizationEffects(t, client, "runtime.effects")
}

// Without a runtime token of at least 32 characters nobody is the runtime, whatever
// they send (AuthenticateDeviceRuntime).
func Test_internal_devices_need_a_long_runtime_token(t *testing.T) {
	for name, token := range map[string]string{"none": "", "short": "a-token-of-thirty-one-character"} {
		client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": token})
		runtime := tests.NewBrowser(t, client.Client)
		res := runtime.Send(http.MethodGet, "/api/internal/devices/state", nil, map[string]string{"Authorization": "Bearer " + token})
		if res.Status != http.StatusUnauthorized {
			t.Errorf("%s: the snapshot answers %d with the token %q", name, res.Status, token)
		}
	}
}

// Pruning removes what no longer protects against redelivery, and never an outbox row
// that is not published (RuntimeLedgers::prune).
func Test_devices_prune_ledgers(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `insert into public.device_outbox (uuid, type, payload, published_at, created_at) values
		('00000000-0000-4000-8000-0000000000f1', 'device.command.v1', '{}', now() - interval '9 days', now() - interval '9 days'),
		('00000000-0000-4000-8000-0000000000f2', 'device.command.v1', '{}', now() - interval '7 days', now() - interval '9 days'),
		('00000000-0000-4000-8000-0000000000f3', 'device.command.v1', '{}', null, now() - interval '9 days')`)
	exec(t, client, `insert into public.device_inbox (uuid, type, received_at) values
		('00000000-0000-4000-8000-0000000000f4', 'runtime.heartbeat.v1', now() - interval '9 days'),
		('00000000-0000-4000-8000-0000000000f5', 'runtime.heartbeat.v1', now() - interval '7 days')`)

	if err := devices.PruneLedgers(client.Context()); err != nil {
		t.Fatal(err)
	}

	left := value[string](t, client, `select coalesce(string_agg(right(uuid::text, 2), ',' order by uuid), '') from (
		select uuid from public.device_outbox where uuid::text like '00000000-0000-4000-8000-0000000000f%'
		union all select uuid from public.device_inbox where uuid::text like '00000000-0000-4000-8000-0000000000f%') kept`)
	if left != "f2,f3,f5" {
		t.Fatalf("pruning left %s", left)
	}
}
