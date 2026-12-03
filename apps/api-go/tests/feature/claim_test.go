package feature_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/support/build"
	"app/tests"
)

// `api:claim` and the process guard (spec 041, FR-005, FR-017, SC-010): one test per
// row of specs/041-laravel-go-api/contracts/build.md, as
// apps/api/tests/Feature/Support/Build/ClaimBuildTest.php has for the PHP application.

func heartbeat(t testing.TB, client *laraveltest.Client, name string, age int64) {
	t.Helper()
	exec(t, client, "insert into public.operation_heartbeats (name, seen_at) values (?, ?)", name, time.Now().Unix()-age)
}

func phpJobs(t testing.TB, client *laraveltest.Client, queues ...string) {
	t.Helper()
	for _, queue := range queues {
		exec(t, client, "insert into public.jobs (queue, payload, attempts, available_at, created_at) values (?, '{}', 0, 0, 0)", queue)
	}
}

func owner(t testing.TB, client *laraveltest.Client) string {
	t.Helper()

	return value[string](t, client, "select implementation from public.api_build where id = 1")
}

// stops collects the lines the guard would have stopped the process with.
func stops(t testing.TB) *[]string {
	t.Helper()
	var lines []string
	build.StopUsing(func(line string) { lines = append(lines, line) })
	t.Cleanup(func() { build.StopUsing(nil) })

	return &lines
}

const refusal = "this database is claimed by php; run api:claim to change it"

func TestAClaimNamesThePreviousOwnerAndRecordsWhoClaimed(t *testing.T) {
	client := tests.New(t)

	client.Command("api:claim --by=taskw").AssertSuccessful().
		AssertErrorOutputContains("claimed by go; the previous owner was php")

	type row struct {
		Implementation, Previous, ClaimedBy string
		ClaimedAt                           time.Time
	}
	got := value[row](t, client, "select implementation, previous, claimed_by, claimed_at from public.api_build")
	if got.Implementation != "go" || got.Previous != "php" || got.ClaimedBy != "taskw" {
		t.Fatalf("got %+v", got)
	}
	if age := time.Since(got.ClaimedAt); age < -5*time.Second || age > 5*time.Second {
		t.Fatalf("claimed %s ago", age)
	}
}

func TestClaimingWhatIsAlreadyOwnedChangesNothing(t *testing.T) {
	client := tests.New(t)
	ownedByGo(t, client)
	before := value[time.Time](t, client, "select claimed_at from public.api_build")

	client.Command("api:claim --by=someone").AssertSuccessful().AssertErrorOutputContains("already claimed by go")

	if after := value[time.Time](t, client, "select claimed_at from public.api_build"); !after.Equal(before) {
		t.Fatal("the claim was written again")
	}
	if previous := value[string](t, client, "select previous from public.api_build"); previous != "php" {
		t.Fatalf("previous is now %s", previous)
	}
}

func TestAClaimIsRefusedWhileTheOtherApplicationIsRunning(t *testing.T) {
	client := tests.New(t)
	heartbeat(t, client, "build:php:api@php-api-1", 4)

	client.Command("api:claim").AssertFailed().
		AssertOutputContains("php:api@php-api-1").
		AssertErrorOutputContains("php is still running on this database")

	if owner(t, client) != "php" {
		t.Fatal("the database changed hands")
	}
}

func TestAProcessLastSeenLongAgoDoesNotBlockAClaim(t *testing.T) {
	client := tests.New(t)
	heartbeat(t, client, "build:php:api@php-api-1", build.FreshSeconds+5)
	// The Go application's own heartbeats never count against it.
	heartbeat(t, client, "build:go:queue:work@go-worker-1", 0)

	client.Command("api:claim").AssertSuccessful()

	if owner(t, client) != "go" {
		t.Fatal("the claim did not take")
	}
}

func TestAClaimIsRefusedWhileTheOtherApplicationHasQueuedWork(t *testing.T) {
	client := tests.New(t)
	phpJobs(t, client, "default", "default", "alerts")

	client.Command("api:claim").AssertFailed().
		AssertOutputContains("alerts queue: 1 job").
		AssertOutputContains("default queue: 2 jobs").
		AssertErrorOutputContains("php has unfinished queued work")

	if owner(t, client) != "php" {
		t.Fatal("the database changed hands")
	}
	client.AssertDatabaseCount("public.jobs", 3)
}

func TestClearDiscardsTheOtherApplicationsQueuedWorkAfterListingIt(t *testing.T) {
	client := tests.New(t)
	phpJobs(t, client, "default", "default")
	exec(t, client, "insert into api_go.jobs (queue, payload, attempts, available_at, created_at) select 'default', '{}', 0, now(), now()")

	client.Command("api:claim --clear").AssertSuccessful().
		AssertOutputContains("default queue: 2 jobs").
		AssertErrorOutputContains("discarded the queued work above")

	if owner(t, client) != "go" {
		t.Fatal("the claim did not take")
	}
	client.AssertDatabaseCount("public.jobs", 0)
	client.AssertDatabaseCount("api_go.jobs", 1) // the Go application's own queue is not touched
}

func TestClearDoesNotOverrideARunningProcess(t *testing.T) {
	client := tests.New(t)
	heartbeat(t, client, "build:php:queue:work@php-worker-1", 0)

	client.Command("api:claim --clear").AssertFailed()

	if owner(t, client) != "php" {
		t.Fatal("the database changed hands")
	}
}

func TestASuccessfulClaimSignsOutTheOtherApplicationsPeople(t *testing.T) {
	client := tests.New(t)
	exec(t, client, "insert into public.sessions (id, payload, last_activity) values ('one', '', 0), ('two', '', 0)")

	client.Command("api:claim").AssertSuccessful()

	client.AssertDatabaseCount("public.sessions", 0)
}

func TestStatusPrintsTheRowAndChangesNothing(t *testing.T) {
	client := tests.New(t)
	heartbeat(t, client, "build:php:api@php-api-1", 0)
	phpJobs(t, client, "alerts")

	client.Command("api:claim --status").AssertSuccessful().
		AssertOutputContains("owner: php").
		AssertOutputContains("this application: go").
		AssertOutputContains("running: php:api@php-api-1").
		AssertOutputContains("queued: alerts, 1")

	if owner(t, client) != "php" {
		t.Fatal("--status changed the owner")
	}
}

func TestADatabaseWithoutTheClaimTableBelongsToPHP(t *testing.T) {
	client := tests.New(t)
	asOwner(t, "alter table public.api_build rename to api_build_gone")
	t.Cleanup(func() { asOwner(t, "alter table public.api_build_gone rename to api_build") })

	got, err := build.Owner(client.Context())
	if err != nil || got != "php" {
		t.Fatalf("owner %q, %v", got, err)
	}
}

// SC-010: a guarded command of the Go application does not start on the PHP
// application's database.
func TestAGuardedCommandStopsWhenTheOtherApplicationOwnsTheDatabase(t *testing.T) {
	client := tests.New(t)

	for _, command := range build.Guarded {
		if err := build.Starting(client.Context(), command); err == nil || err.Error() != refusal {
			t.Errorf("%s on the PHP application's database: %v", command, err)
		}
	}

	ownedByGo(t, client)

	for _, command := range build.Guarded {
		if err := build.Starting(client.Context(), command); err != nil {
			t.Errorf("%s on its own database: %v", command, err)
		}
	}
}

func TestOtherCommandsRunOnAnyDatabase(t *testing.T) {
	client := tests.New(t)

	for _, command := range []string{"migrate", "api:claim", "route:list", "list"} {
		if err := build.Starting(client.Context(), command); err != nil {
			t.Errorf("%s: %v", command, err)
		}
	}
	client.AssertDatabaseCount("operation_heartbeats", 0)
}

func TestTheCommandIsTheFirstArgumentThatIsNotAnOption(t *testing.T) {
	for want, args := range map[string][]string{
		"serve":         nil,
		"queue:work":    {"queue:work", "--queue=alerts"},
		"schedule:work": {"-v", "schedule:work"},
		"api:claim":     {"api:claim", "--status"},
	} {
		if got := build.Command(args); got != want {
			t.Errorf("%v is %q; it is %s", args, got, want)
		}
	}
}

func TestAStartingCommandRecordsThatItIsRunning(t *testing.T) {
	client := tests.New(t)
	ownedByGo(t, client)

	for _, command := range []string{"queue:work", "serve"} {
		if err := build.Starting(client.Context(), command); err != nil {
			t.Fatal(err)
		}
	}

	host, _ := os.Hostname()
	for _, name := range []string{"build:go:api@" + host, "build:go:queue:work@" + host} {
		client.AssertDatabaseHas("operation_heartbeats", map[string]any{"name": name})
	}
}

func TestAStartingCommandForgetsProcessesNotSeenForADay(t *testing.T) {
	client := tests.New(t)
	ownedByGo(t, client)
	heartbeat(t, client, "build:php:queue:work@gone", 90000)
	heartbeat(t, client, "build:go:api@gone", 90000)
	heartbeat(t, client, "build:go:queue:work@recent", 3600)
	heartbeat(t, client, "scheduler", 90000)

	if err := build.Starting(client.Context(), "queue:work"); err != nil {
		t.Fatal(err)
	}

	client.AssertDatabaseMissing("operation_heartbeats", map[string]any{"name": "build:php:queue:work@gone"})
	client.AssertDatabaseMissing("operation_heartbeats", map[string]any{"name": "build:go:api@gone"})
	client.AssertDatabaseHas("operation_heartbeats", map[string]any{"name": "build:go:queue:work@recent"})
	client.AssertDatabaseHas("operation_heartbeats", map[string]any{"name": "scheduler"})
}

// The API, the workers and the long-running commands repeat the check as a tick.
func TestARunningProcessStopsOnItsNextTickAfterTheDatabaseChangesHands(t *testing.T) {
	client := tests.New(t)
	stopped := stops(t)
	ownedByGo(t, client)

	if err := client.Tick("build-guard"); err != nil || len(*stopped) != 0 {
		t.Fatalf("on its own database: %v, %v", err, *stopped)
	}
	if seen := value[int64](t, client, "select count(*) from public.operation_heartbeats where name like 'build:go:%'"); seen != 1 {
		t.Fatalf("%d heartbeats after a tick", seen)
	}

	exec(t, client, "update public.api_build set implementation = 'php'")

	if err := client.Tick("build-guard"); err != nil {
		t.Fatal(err)
	}
	if len(*stopped) != 1 || (*stopped)[0] != refusal {
		t.Fatalf("stopped with %v", *stopped)
	}
}

// The scheduler runs no ticks; its check is a scheduled task.
func TestTheSchedulerChecksTheClaimAsATask(t *testing.T) {
	client := tests.New(t)
	stopped := stops(t)

	if err := build.Scheduled(client.Context()); err != nil {
		t.Fatal(err)
	}
	if len(*stopped) != 1 || (*stopped)[0] != refusal {
		t.Fatalf("stopped with %v", *stopped)
	}

	listed := client.Command("schedule:list").AssertSuccessful()
	if !strings.Contains(listed.Stdout+listed.Stderr, "build-guard") {
		t.Fatalf("the schedule does not hold the check:\n%s%s", listed.Stdout, listed.Stderr)
	}
}

func TestTheUnportedLongRunningCommandsExistAndRunTheTicks(t *testing.T) {
	client := tests.New(t)

	listed := client.Command("list").AssertSuccessful()
	for _, command := range []string{"api:claim", "automation:work", "integrations:webhooks-work"} {
		if !strings.Contains(listed.Stdout+listed.Stderr, command) {
			t.Errorf("%s is not a command of this application", command)
		}
	}
}

func TestADatabaseThatCannotBeReadDoesNotStopAProcess(t *testing.T) {
	stopped := stops(t)

	// An application whose database is away: nothing listens on the port.
	options := bootstrap.Options()
	options.Config = config.FromEnv(config.NewEnv(map[string]string{
		"APP_ENV":           "testing",
		"DATABASE_URL":      "postgres://nobody@127.0.0.1:1/nowhere?sslmode=disable&connect_timeout=2",
		"OTEL_SDK_DISABLED": "true",
	}))
	app, err := laravel.New(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	unreadable := app.Context(context.Background())
	if _, err := build.Owner(unreadable); err == nil {
		t.Fatal("the database was read")
	}

	if err := build.Starting(unreadable, "queue:work"); err != nil {
		t.Fatalf("starting: %v", err)
	}
	if err := build.Scheduled(unreadable); err != nil {
		t.Fatalf("the check: %v", err)
	}
	if owner := build.Probe(unreadable); owner != "" {
		t.Fatalf("the probe named %s", owner)
	}
	if len(*stopped) != 0 {
		t.Fatalf("stopped with %v", *stopped)
	}
}
