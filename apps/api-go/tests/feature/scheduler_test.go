package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/laraveltest"
	"go.laravel.com/schedule"
	"go.laravel.com/storage"

	"app/commands"
	"app/tests"
)

// The scheduler and the console commands (spec 041, T083): every task the PHP
// application schedules and every command it defines has its counterpart here, or a
// stated reason. The PHP lists are recorded from the checkout's PHP application
// (tooling/api-go/record/scheduler.php), so a task or command added there fails these
// tests until this build has it.

// phpTask is one task of the PHP schedule, as the recording holds it.
type phpTask struct {
	Command        *string `json:"command"`
	Name           *string `json:"name"`
	Expression     string  `json:"expression"`
	OverlapMinutes int     `json:"overlap_minutes"`
	Background     bool    `json:"background"`
	OneServer      bool    `json:"one_server"`
}

func (p phpTask) key() string {
	if p.Command != nil {
		return *p.Command
	}
	if p.Name != nil {
		return *p.Name
	}

	return "an unnamed closure"
}

// stayInPHP are the PHP application's commands that this build does not have, and why.
// Each is a developer's or CI's tool that reads the PHP application itself, so it runs
// from apps/api whichever build serves.
var stayInPHP = map[string]string{
	"contract:export":           "writes contracts/openapi from the PHP application's routes and requests",
	"contract:check":            "checks the contract against the PHP application's pending schema list (gate G3)",
	"contract:coverage":         "checks that the PHP test suite exercised every operation (gate G4)",
	"agents:tools":              "exports and checks contracts/agents/tools.json from the PHP tool classes; this build embeds the file",
	"help:validate":             "validates apps/api/resources/help in CI; this build checks the library when it is built",
	"firmware:starter-fixtures": "builds the firmware golden outputs from the contract fixtures in CI",
	"entities:seed-scale":       "local only: seeds a large hierarchy to time spec 009's SC-003",
	"inspire":                   "Laravel's sample command",
}

// describedOtherwise are the commands whose description names the build, and why.
var describedOtherwise = map[string]string{
	"api:claim": "each build claims the database for itself",
}

// waiting are the PHP application's tasks and commands a later part of T083 ports. Two
// sessions port them, each deleting lines in its own block only.
var waiting = map[string]string{
	// Operator commands (the scheduler session): all ported.

	// Deployment and fixture commands (the branding session).
	"deployment:activate-staging":                "a deployment command",
	"deployment:administrator":                   "a deployment command",
	"deployment:quarantine-restore":              "a deployment command",
	"deployment:staging":                         "a deployment command",
	"devices:prepare-environment-sensor-profile": "a local fixture command",
	"devices:prepare-simulator":                  "a local fixture command",
	"devices:prepare-water-meter-profile":        "a local fixture command",
}

func recordedList[T any](t *testing.T, name string) []T {
	t.Helper()
	var list []T
	if err := json.Unmarshal(tests.Recorded(t, name).Response.Body, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 {
		t.Fatalf("the recording %s is empty", name)
	}

	return list
}

// Every PHP scheduled task has a task here with the same cadence, the same overlap lock
// and the same placement, and no task here is one PHP does not have.
func Test_scheduler_every_PHP_task_has_its_counterpart(t *testing.T) {
	ours := map[string]commands.Task{}
	for _, task := range commands.Tasks {
		if _, twice := ours[task.PHP]; twice {
			t.Errorf("%s is scheduled twice", task.PHP)
		}
		ours[task.PHP] = task
	}
	theirs := map[string]bool{}
	for _, php := range recordedList[phpTask](t, "scheduler.schedule") {
		key := php.key()
		theirs[key] = true
		task, ok := ours[key]
		if !ok {
			if reason, later := waiting[strings.Fields(key)[0]]; later {
				t.Logf("not yet: %s (%s)", key, reason)

				continue
			}
			t.Errorf("PHP schedules %s (%s), and this build has no task for it: add it to commands.Tasks", key, php.Expression)

			continue
		}
		if task.Cron != php.Expression {
			t.Errorf("%s: PHP runs it at %q, this build at %q", key, php.Expression, task.Cron)
		}
		if want := time.Duration(php.OverlapMinutes) * time.Minute; task.Overlap != want {
			t.Errorf("%s: PHP's overlap lock lasts %s, this build's %s", key, want, task.Overlap)
		}
		if task.Background != php.Background {
			t.Errorf("%s: PHP runs it in the background: %v, this build says %v", key, php.Background, task.Background)
		}
		if php.OneServer {
			t.Errorf("%s: PHP runs it on one server, which this build's tasks do not ask for", key)
		}
		if task.Run == nil {
			t.Errorf("%s has nothing to run", key)
		}
	}
	for key := range ours {
		if !theirs[key] {
			t.Errorf("this build schedules %s, which the PHP application does not", key)
		}
	}
}

// Every command the PHP application defines is a command here, under the same name
// and with the same description, unless it stays with PHP for a stated reason.
func Test_scheduler_every_PHP_command_has_its_counterpart(t *testing.T) {
	ours := map[string]string{}
	for _, command := range commands.All {
		ours[command.Name()] = command.Description()
	}
	theirs := map[string]bool{}
	for _, php := range recordedList[struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}](t, "scheduler.commands") {
		theirs[php.Name] = true
		description, ok := ours[php.Name]
		switch {
		case ok && stayInPHP[php.Name] != "":
			t.Errorf("%s is a command here, and also listed as staying with PHP", php.Name)
		case ok && description != php.Description && describedOtherwise[php.Name] == "":
			t.Errorf("%s: PHP describes it as %q, this build as %q", php.Name, php.Description, description)
		case ok, stayInPHP[php.Name] != "":
		case waiting[php.Name] != "":
			t.Logf("not yet: %s (%s)", php.Name, waiting[php.Name])
		default:
			t.Errorf("PHP has the command %s (%s), and this build does not: port it, or say why it stays with PHP", php.Name, php.Description)
		}
	}
	for name := range stayInPHP {
		if !theirs[name] {
			t.Errorf("%s is listed as staying with PHP, which no longer has it", name)
		}
	}
	for name := range waiting {
		if !theirs[name] {
			t.Errorf("%s is listed as waiting, and PHP no longer has it", name)
		}
	}
	// A scheduled command can be run by hand on either build.
	for _, task := range commands.Tasks {
		name := strings.Fields(task.PHP)[0]
		if strings.Contains(name, ":") {
			if _, ok := ours[name]; !ok {
				t.Errorf("%s is scheduled but is not a command of this build", name)
			}
		}
	}
}

// due reports whether a five-field cron expression of the forms PHP's schedule uses
// (`*`, `*/n`, a number, a list of them) matches the minute: checked here on its own,
// so a task's minutes do not rest on the scheduler's own reading of its expression.
func due(t *testing.T, expression string, at time.Time) bool {
	t.Helper()
	fields := strings.Fields(expression)
	if len(fields) != 5 {
		t.Fatalf("%q is not a five-field expression", expression)
	}
	values := []int{at.Minute(), at.Hour(), at.Day(), int(at.Month()), int(at.Weekday())}
	for i, field := range fields {
		matched := false
		for _, part := range strings.Split(field, ",") {
			switch {
			case part == "*":
				matched = true
			case strings.HasPrefix(part, "*/"):
				n, err := strconv.Atoi(part[2:])
				if err != nil || n <= 0 {
					t.Fatalf("%q: %q", expression, part)
				}
				matched = matched || values[i]%n == 0
			default:
				n, err := strconv.Atoi(part)
				if err != nil {
					t.Fatalf("%q: %q is not a form this check reads", expression, part)
				}
				matched = matched || values[i] == n
			}
		}
		if !matched {
			return false
		}
	}

	return true
}

// counting is a schedule of commands.Tasks whose work only counts its runs, by minute.
type counting struct {
	schedule *schedule.Schedule
	mu       sync.Mutex
	runs     map[string][]time.Time
	// hold keeps a task's run going until the channel is closed.
	hold map[string]chan struct{}
}

func newCounting(t *testing.T, clock func() time.Time) *counting {
	c := &counting{
		schedule: schedule.New(schedule.Config{Cache: cache.New(cache.NewMemoryStore(), ""), Logger: slog.New(slog.DiscardHandler)}),
		runs:     map[string][]time.Time{},
		hold:     map[string]chan struct{}{},
	}
	for _, task := range commands.Tasks {
		name := task.PHP
		task.On(c.schedule.Call(name, func(ctx context.Context) error {
			c.mu.Lock()
			c.runs[name] = append(c.runs[name], clock())
			wait := c.hold[name]
			c.mu.Unlock()
			if wait != nil {
				<-wait
			}

			return nil
		}))
	}
	if err := c.schedule.Check(); err != nil {
		t.Fatal(err)
	}

	return c
}

func (c *counting) count(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.runs[name])
}

// Over a whole day, minute by minute, each task runs once in each minute its PHP
// expression names, and in no other.
func Test_scheduler_each_task_runs_once_and_on_time(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	c := newCounting(t, client.Now)
	start := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	for minute := range 24 * 60 {
		// A few seconds into the minute, as schedule:work starts its runs.
		client.TravelTo(start.Add(time.Duration(minute)*time.Minute + 3*time.Second))
		if _, err := c.schedule.Run(ctx, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, task := range commands.Tasks {
		var want []time.Time
		for minute := range 24 * 60 {
			at := start.Add(time.Duration(minute) * time.Minute)
			if due(t, task.Cron, at) {
				want = append(want, at)
			}
		}
		got := c.runs[task.PHP]
		if len(got) != len(want) {
			t.Errorf("%s ran %d times in the day, PHP's expression %q names %d minutes", task.PHP, len(got), task.Cron, len(want))

			continue
		}
		for i := range got {
			if got[i].UTC().Truncate(time.Minute) != want[i] {
				t.Errorf("%s ran at %s, due at %s", task.PHP, got[i].UTC().Format(time.DateTime), want[i].Format(time.DateTime))

				break
			}
		}
	}
}

// A task PHP runs without overlapping is skipped while its last run holds the lock, and
// runs again once the lock lapses, after PHP's lifetime: a run that never finished (the
// process was killed) holds the next ones back for that long, never for Laravel's
// default day.
func Test_scheduler_overlap_locks_skip_and_then_lapse(t *testing.T) {
	for _, task := range commands.Tasks {
		if task.Overlap == 0 {
			continue
		}
		t.Run(task.PHP, func(t *testing.T) {
			client := tests.New(t)
			ctx := client.Context()
			c := newCounting(t, client.Now)
			release := make(chan struct{})
			c.hold[task.PHP] = release

			// The first due minute of the day: its run hangs.
			first := nextDue(t, task.Cron, time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC))
			client.TravelTo(first.Add(time.Second))
			done := make(chan struct{})
			go func() {
				defer close(done)
				c.schedule.Run(ctx, nil)
			}()
			waitFor(t, func() bool { return c.count(task.PHP) == 1 })

			// Each due minute while the lock lasts is skipped.
			lapse := first.Add(time.Second + task.Overlap)
			for at := nextDue(t, task.Cron, first.Add(time.Minute)); at.Before(lapse); at = nextDue(t, task.Cron, at.Add(time.Minute)) {
				client.TravelTo(at)
				if _, err := c.schedule.Run(ctx, nil); err != nil {
					t.Fatal(err)
				}
				if got := c.count(task.PHP); got != 1 {
					t.Fatalf("at %s, while the first run holds the lock, it ran %d times", at.Format(time.DateTime), got)
				}
			}

			// The first due minute after the lock lapsed runs, though the first run never
			// finished.
			client.TravelTo(nextDue(t, task.Cron, lapse))
			again := make(chan struct{})
			go func() {
				defer close(again)
				c.schedule.Run(ctx, nil)
			}()
			waitFor(t, func() bool { return c.count(task.PHP) == 2 })
			close(release)
			<-done
			<-again
		})
	}
}

func nextDue(t *testing.T, expression string, from time.Time) time.Time {
	t.Helper()
	at := from.UTC().Truncate(time.Minute)
	if at.Before(from) {
		at = at.Add(time.Minute)
	}
	for range 2 * 24 * 60 {
		if due(t, expression, at) {
			return at
		}
		at = at.Add(time.Minute)
	}
	t.Fatalf("%q is not due within two days of %s", expression, from)

	return time.Time{}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("waited five seconds")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Each scheduled pruning command does what PHP's does to the same rows, and says what
// PHP's says.
func Test_scheduled_commands_do_what_PHP_does(t *testing.T) {
	for _, run := range []struct{ key, line string }{
		{"scheduler.kept-sign-ins", "auth:prune-kept-sign-ins"},
		{"scheduler.sign-ups", "sign-ups:prune"},
		{"scheduler.stream-sessions", "integrations:prune-stream-sessions"},
		{"scheduler.adapters", "adapters:prune"},
		{"scheduler.agents", "agents:prune"},
		{"scheduler.passport", "passport:purge"},
		{"scheduler.assistant-recover", "assistant:recover"},
		{"scheduler.brand-assets", "branding:prune-assets"},
		{"scheduler.addresses", "branding:check-addresses"},
		{"scheduler.serving-name", "branding:serving-name"},
		{"scheduler.billing-prune", "billing:prune"},
		{"scheduler.billing-trials", "billing:end-trials"},
		{"scheduler.billing-peaks", "billing:device-peaks"},
		{"scheduler.billing-retention", "billing:retention-warnings"},
		{"scheduler.billing-waiting", "billing:draft-invoices"},
		{"scheduler.billing-drafts", "billing:draft-invoices"},
		{"scheduler.billing-payments", "billing:payment-reminders"},
		{"scheduler.certificates", "adapters:check-certificates"},
		{"scheduler.reset-two-step", `auth:reset-two-step Locked-Out@Example.test --reason="Checked by phone"`},
		{"scheduler.reprovision-broker", "devices:reprovision-broker"},
		{"scheduler.notifications-backfill", "notifications:backfill"},
		{"scheduler.checkpoint-running", "devices:recover-workflow-checkpoint --force"},
		{"scheduler.checkpoint-lost", `devices:recover-workflow-checkpoint --force --reason="  NATS volume replaced  "`},
		{"scheduler.timestamp-audit", "adapters:timestamp-audit"},
	} {
		t.Run(run.line, func(t *testing.T) {
			var env map[string]string
			if err := json.Unmarshal(tests.Recorded(t, run.key+".env").Request.Body, &env); err != nil {
				t.Fatal(err)
			}
			output := tests.Recorded(t, run.key+".output")
			var client *laraveltest.Client
			if len(output.Runtimes) == 0 {
				client = tests.NewWithEnv(t, env)
			} else {
				// What the command asked broker-admin or the runtime, asked of the fake.
				delete(env, "DEVICE_BROKER_ADMIN_URL")
				delete(env, "DEVICE_RUNTIME_URL")
				var runtime *tests.Runtime
				client, runtime = tests.NewWithRuntimeEnv(t, env)
				runtime.Expect(run.key, output.Runtimes)
				defer runtime.Done()
			}
			var setup, left, line string
			for into, name := range map[*string]string{&setup: run.key + ".setup", &left: run.key + ".left"} {
				if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, into); err != nil {
					t.Fatal(err)
				}
			}
			line = tests.Recorded(t, run.key+".output").Request.Path
			if line != run.line {
				t.Fatalf("PHP ran %q", line)
			}
			exec(t, client, setup)
			result := client.Command(run.line).AssertExitCode(output.Exit)
			var said string
			if err := json.Unmarshal(tests.Recorded(t, run.key+".output").Response.Body, &said); err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(strings.TrimSpace(said), "\n") {
				// Laravel's components print an INFO badge before the line; this build its own.
				line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "INFO"))
				// A table is drawn in this build's style: its cells are what must be there.
				cells := []string{line}
				switch {
				case strings.HasPrefix(line, "+"):
					cells = nil
				case strings.HasPrefix(line, "|"):
					cells = strings.Split(strings.Trim(line, "|"), "|")
				}
				for _, cell := range cells {
					if cell = strings.TrimSpace(cell); cell != "" && !strings.Contains(result.Stdout+result.Stderr, cell) {
						t.Errorf("the command did not say %q: %s%s", cell, result.Stdout, result.Stderr)
					}
				}
			}
			effects := tests.Recorded(t, run.key+".left")
			if got := value[string](t, client, left); !jsonEqual(t, got, string(effects.Response.Body)) {
				t.Errorf("the command left %s, PHP left %s", got, effects.Response.Body)
			}
		})
	}
}

// Carbon's words for a whole number of hours, as passport:purge prints them.
func Test_passport_purge_names_the_time_as_Carbon_does(t *testing.T) {
	client := tests.New(t)
	for hours, want := range map[int]string{168: "1 week", 24: "1 day", 50: "2 days", 1: "1 hour", 5: "5 hours", 24 * 14: "2 weeks", 24 * 31: "1 month"} {
		result := client.Command(fmt.Sprintf("passport:purge --expired --hours=%d", hours)).AssertSuccessful()
		if line := "Purged items expired for more than " + want + "."; !strings.Contains(result.Stdout+result.Stderr, line) {
			t.Errorf("%d hours: %s%s", hours, result.Stdout, result.Stderr)
		}
	}
	if result := client.Command("passport:purge --revoked").AssertSuccessful(); !strings.Contains(result.Stdout+result.Stderr, "Purged revoked items.") {
		t.Errorf("%s%s", result.Stdout, result.Stderr)
	}
}

// branding:prune-assets also deletes a folder of images no row names once all its files
// are older than a day, as an upload that never wrote its row leaves; one a row names,
// or with a recent file, stays.
func Test_branding_prune_assets_deletes_orphaned_folders(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	disk := storage.Use("local")
	kept := "00000000-0000-4000-8000-0000000e8101"
	exec(t, client, `insert into public.brand_assets (uuid, billing_account_id, role, content_hash, variants, created_at, updated_at)
		values (?, (select id from public.billing_accounts where name = 'Acme Group'), 'logo', repeat('c', 64), '{}', now(), now())`, kept)
	for _, path := range []string{"branding/" + kept + "/logo.png", "branding/00000000-0000-4000-8000-0000000e8102/logo.png"} {
		if err := disk.Put(ctx, path, []byte("png")); err != nil {
			t.Fatal(err)
		}
	}
	// The files were written just now: nothing is old enough yet.
	if result := client.Command("branding:prune-assets").AssertSuccessful(); !strings.Contains(result.Stdout+result.Stderr, "Deleted 0 replaced or orphaned brand images.") {
		t.Fatalf("%s%s", result.Stdout, result.Stderr)
	}
	later := client.Now().Add(49 * time.Hour).UTC().Format(time.RFC3339)
	if result := client.Command("branding:prune-assets --now=" + later).AssertSuccessful(); !strings.Contains(result.Stdout+result.Stderr, "Deleted 1 replaced or orphaned brand images.") {
		t.Fatalf("%s%s", result.Stdout, result.Stderr)
	}
	for path, want := range map[string]bool{"branding/" + kept: true, "branding/00000000-0000-4000-8000-0000000e8102": false} {
		if got, err := disk.DirectoryExists(ctx, path); err != nil || got != want {
			t.Errorf("%s is there: %v (%v)", path, got, err)
		}
	}
}

// With card payments on, billing:payment-reminders sends its reminders and flags, then
// stops at a saved card due a charge: charging needs the Stripe port, which this build
// does not have yet.
func Test_billing_payment_reminders_stop_at_a_card_charge(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"STRIPE_SECRET": "sk_test_scheduler", "STRIPE_WEBHOOK_SECRET": "whsec_scheduler"})
	exec(t, client, `insert into public.billing_accounts (id, uuid, name, pm_type, pm_last_four, created_at, updated_at)
		values (989109, '00000000-0000-4000-8000-000000989109', 'Scheduler Card', 'visa', '4242', now(), now())`)
	exec(t, client, `insert into public.billing_account_owners (billing_account_id, user_id, created_at)
		values (989109, (select id from public.users where email = 'admin@example.test'), now())`)
	exec(t, client, `insert into public.billing_invoices (uuid, billing_account_id, month, status, number, currency, amount_due, due_at, payment_status, drafted_at, issued_at, created_at, updated_at)
		values ('00000000-0000-4000-8000-0000000e9701', 989109, '2026-01-01', 'issued', 'SCH-CARD', 'USD', 500, now() - interval '1 hour', 'pending', now(), now(), now(), now())`)
	result := client.Command("billing:payment-reminders").AssertFailed()
	if text := result.Stdout + result.Stderr; !strings.Contains(text, "Stripe port") {
		t.Errorf("the command said %s", text)
	}
	if sent := value[int64](t, client, `select count(*) from public.billing_notices where billing_account_id = 989109 and key like '%:due'`); sent != 1 {
		t.Errorf("%d reminders", sent)
	}
}
