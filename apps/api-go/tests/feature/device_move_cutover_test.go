package feature_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/domain/moves"
	"app/tests"
)

// Confirming device moves and their cutover (spec 041, Part 13h-2), replayed in the
// order the PHP application answered them, each at the time it was answered: the
// confirmation refused, made and repeated; the runtime's report that the running
// device stopped; and the queued ContinueDeviceMove job, run as the worker would, that
// moves the devices, their dashboard and automation, and copies their profile. A
// second move fails at its cutover and resumes the device it stopped; a third, of a
// device that never ran, moves while it is confirmed. A device an adapter feeds moves to
// the same source and its adapter is redeployed, an OPC UA collector's too. What the
// moves left must match.
func Test_v1_device_move_cutover(t *testing.T) {
	// The move's job is queued, as on the PHP deployment: kept, then run by the test.
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"QUEUE_CONNECTION": "database"})
	exec(t, client, recordedSQL(t, "cutover.setup"))

	clock := func(at time.Time) { client.TravelTo(at) }
	asha := tests.NewBrowser(t, client.Client)
	asha.Clock, asha.Runtime = clock, runtime
	asha.Replay("cutover.login.csrf-cookie")
	asha.Replay("cutover.login")
	reporter := tests.NewBrowser(t, client.Client)
	reporter.Clock = clock

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "cutover.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 25 {
		t.Fatalf("only %d steps were recorded", len(order))
	}
	for _, name := range order {
		switch example := tests.Recorded(t, name); {
		case example.Request.Method == "SQL":
			exec(t, client, recordedSQL(t, name))
		case example.Request.Method == "JOB":
			replayMoveJob(t, client, runtime, name)
		case name == "cutover.store.plc":
			// Recorded after the effects compared below.
		case strings.HasPrefix(example.Request.Path, "/api/internal/"):
			arrived(t, client, reporter, example)
			reporter.Replay(name)
		default:
			asha.Replay(name)
		}
	}
	if status := value[string](t, client, `select status from public.device_moves where operation_uuid = '00000000-0000-4000-8000-000000993901'`); status != "completed" {
		t.Fatalf("the move confirmed here is %s, not completed", status)
	}
	// The pipe's adapter was redeployed once after its move.
	const redeployed = `select count(*) from api_go.jobs where payload::text like '%DeployAdapter%'`
	if count := value[int64](t, client, redeployed); count != 1 {
		t.Fatalf("%d DeployAdapter jobs were queued, not one", count)
	}
	organizationEffects(t, client, "cutover.effects")

	asha.Replay("cutover.store.plc")
	if count := value[int64](t, client, redeployed); count != 2 {
		t.Errorf("after the PLC's move %d DeployAdapter jobs were queued, not two", count)
	}
	left := value[string](t, client, `select s.organization_id || ' ' || (select count(*) from public.device_installations i where i.device_id = s.id and i.ended_at is null
			and i.device_adapter_candidate_id = 993156) || ' ' || (select count(*) from public.device_installations i where i.device_id = r.predecessor_device_id and i.ended_at is null)
		from public.device_move_devices r join public.devices s on s.id = r.successor_device_id where r.predecessor_device_id = 993109`)
	if left != "2 1 0" {
		t.Errorf("the PLC's move left %s", left)
	}
}

// arrived points a runtime report about a successor at the one this application made:
// the successor and the configuration its activation asked for are made at the cutover,
// so the recorded report names PHP's.
func arrived(t *testing.T, client *laraveltest.Client, reporter *tests.Browser, example tests.Example) {
	t.Helper()
	var event struct {
		Payload struct {
			DeviceUUID        string `json:"device_uuid"`
			ConfigurationUUID string `json:"configuration_uuid"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(example.Request.Body, &event); err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(event.Payload.DeviceUUID, "00000000-") {
		return
	}
	device := value[string](t, client, `select d.uuid::text from public.devices d join public.device_move_devices r on r.successor_device_id = d.id
		where d.deployment_status = 'pending'`)
	configuration := value[string](t, client, `select desired_configuration_uuid::text from public.devices where uuid = ?::uuid`, device)
	reporter.Rewrite = map[string]string{event.Payload.DeviceUUID: device, event.Payload.ConfigurationUUID: configuration}
}

// replayMoveJob runs the move's one queued ContinueDeviceMove, at the time PHP's worker
// ran it, against a fake runtime that expects what PHP's asked it.
func replayMoveJob(t *testing.T, client *laraveltest.Client, runtime *tests.Runtime, name string) {
	t.Helper()
	example := tests.Recorded(t, name)
	var job struct {
		Operation string `json:"operation"`
	}
	if err := json.Unmarshal(example.Request.Body, &job); err != nil {
		t.Fatal(err)
	}
	queued := `from api_go.jobs where payload::text like '%ContinueDeviceMove%'`
	if count := value[int64](t, client, `select count(*) `+queued); count != 1 {
		t.Fatalf("%s: %d ContinueDeviceMove jobs were queued, not one", name, count)
	}
	exec(t, client, `delete `+queued)
	at, err := time.Parse(time.RFC3339, example.At)
	if err != nil {
		t.Fatal(err)
	}
	client.TravelTo(at)
	runtime.Expect(name, example.Runtimes)
	move := value[int64](t, client, `select id from public.device_moves where operation_uuid = ?::uuid`, job.Operation)
	// Delivered again once it is over, the job asks the runtime nothing and changes nothing
	// the effects are compared by.
	for range 2 {
		if err := (moves.ContinueDeviceMove{Move: move}).Handle(client.Context()); err != nil {
			t.Fatal(err)
		}
		runtime.Done()
	}
}
