package feature_test

import (
	"testing"
	"time"

	"app/support/operations"
	"app/tests"
)

// Worker heartbeats (spec 041, T049): the row the PHP application's
// Operations::heartbeat writes, read by the operations metrics.
func TestAWorkerBeatsUnderItsNameWhileOperationsAreOn(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_OPS_ENABLED": "true", "IOT_WORKER_NAME": "go-test-alerts"})
	ctx := client.Context()

	if err := operations.Heartbeat(ctx, ""); err != nil {
		t.Fatal(err)
	}
	seen := value[int64](t, client, `select seen_at from public.operation_heartbeats where name = 'go-test-alerts'`)
	if now := time.Now().Unix(); seen < now-5 || seen > now+1 {
		t.Errorf("seen at %d, now %d", seen, now)
	}

	// At most every 15 seconds.
	exec(t, client, `update public.operation_heartbeats set seen_at = 1 where name = 'go-test-alerts'`)
	if err := operations.Heartbeat(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if again := value[int64](t, client, `select seen_at from public.operation_heartbeats where name = 'go-test-alerts'`); again != 1 {
		t.Errorf("beat again within 15 seconds (%d)", again)
	}

	// The scheduler beats under its own name.
	if err := operations.Scheduler(ctx); err != nil {
		t.Fatal(err)
	}
	if !value[bool](t, client, `select exists (select 1 from public.operation_heartbeats where name = 'scheduler')`) {
		t.Error("the scheduler did not beat")
	}
}

func TestNothingBeatsWhileOperationsAreOff(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_OPS_ENABLED": "false", "IOT_WORKER_NAME": "go-test-off"})
	if err := operations.Heartbeat(client.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if value[bool](t, client, `select exists (select 1 from public.operation_heartbeats where name = 'go-test-off')`) {
		t.Error("a worker beat with operations off")
	}
}
