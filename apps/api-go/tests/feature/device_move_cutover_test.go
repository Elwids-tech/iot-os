package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/domain/devicemoves"
	"app/domain/moves"
	"app/support/conformance"
	"app/tests"
)

// Confirming device moves and their cutover (spec 041, Part 13h-2), replayed in the
// order the PHP application answered them, each at the time it was answered: the
// confirmation refused, made and repeated; the runtime's report that the running
// device stopped; and the queued ContinueDeviceMove job, run as the worker would, that
// moves the devices, their dashboard and automation, and copies their profile. A
// second move fails at its cutover and resumes the device it stopped; a third, of a
// device that never ran, moves while it is confirmed. A device an adapter feeds moves to
// the same source and its adapter is redeployed; one an OPC UA adapter feeds is refused
// as not available. What the moves left must match.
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
			refusedOPCUAMove(t, asha, example)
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
	// The pipe's adapter was redeployed once after its move; the PLC's collector was not.
	if count := value[int64](t, client, `select count(*) from api_go.jobs where payload::text like '%DeployAdapter%'`); count != 1 {
		t.Fatalf("%d DeployAdapter jobs were queued, not one", count)
	}
	organizationEffects(t, client, "cutover.effects")
}

// refusedOPCUAMove sends the PLC's confirmation, which PHP answered by moving it and
// redeploying the OPC UA collector that feeds it: this build does not deploy OPC UA data
// sources, so it refuses the move as not available and moves nothing.
func refusedOPCUAMove(t *testing.T, asha *tests.Browser, example tests.Example) {
	t.Helper()
	at, err := time.Parse(time.RFC3339, example.At)
	if err != nil {
		t.Fatal(err)
	}
	asha.Clock(at)
	res := asha.Send(example.Request.Method, example.Request.Path, example.Request.Body, map[string]string{"Origin": tests.Origin})
	if res.Status != http.StatusNotImplemented {
		t.Fatalf("the PLC's move answered %d, not the not-available response: %s", res.Status, res.Body)
	}
	var body conformance.NotAvailable
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Operation == nil || *body.Operation != devicemoves.AdapterMoves || body.Reason != conformance.NotPorted {
		t.Errorf("refused as %s", res.Body)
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
	if err := (moves.ContinueDeviceMove{Move: move}).Handle(client.Context()); err != nil {
		t.Fatal(err)
	}
	runtime.Done()
}
