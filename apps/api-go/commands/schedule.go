package commands

import (
	"context"
	"time"

	"go.laravel.com/schedule"

	"app/domain/adapters"
	"app/domain/agents"
	"app/domain/assistant"
	"app/domain/authentication"
	"app/domain/devices"
	"app/domain/integrations"
	"app/domain/reports"
	"app/domain/signup"
	"app/support/build"
	"app/support/operations"
)

// A Task is one of the PHP application's scheduled tasks (routes/console.php) and what
// this build runs in its place, at the same cadence and with the same overlap lock
// (spec 041, T083). Each runs in this process, as a function: the work of the command of
// the same name, without starting a process for it every minute.
type Task struct {
	// PHP is the PHP task: its command line, or a closure's name.
	PHP string
	// Cron is the five-field UTC expression, PHP's.
	Cron string
	// Overlap is the overlap lock's lifetime (withoutOverlapping's minutes), or 0 for no
	// lock. It lapses inside the task's own interval, never Laravel's default 24 hours:
	// a run killed while it held the lock would otherwise skip every run for a day
	// (docs/dev/gotchas.md).
	Overlap time.Duration
	// Background is PHP's runInBackground. Every task here runs alongside the others,
	// so it says only that PHP's does too.
	Background bool
	// Run is the work.
	Run func(ctx context.Context) error
}

// On gives a scheduled task the cadence and the lock.
func (t Task) On(task *schedule.Task) *schedule.Task {
	task.Cron(t.Cron)
	if t.Overlap > 0 {
		task.WithoutOverlappingFor(t.Overlap)
	}

	return task
}

// Tasks is the PHP application's schedule, in its order. The scheduler parity test
// (tests/feature/scheduler_test.go) holds it to the schedule the PHP application has.
var Tasks = []Task{
	{PHP: "operations-heartbeat", Cron: "* * * * *", Run: operations.Scheduler},
	{PHP: "assistant:recover", Cron: "* * * * *", Overlap: 10 * time.Minute, Run: assistant.Recover},
	// An override is released at the second its duration ends (spec 040 SC-006): the run
	// stays for its minute.
	{PHP: "overrides:release --wait=55", Cron: "* * * * *", Overlap: 2 * time.Minute, Background: true, Run: releaseOverridesScheduled},
	{PHP: "devices:prune-ledgers", Cron: "15 3 * * *", Overlap: 2 * time.Hour, Run: devices.PruneLedgers},
	{PHP: "agents:prune", Cron: "30 3 * * *", Overlap: 2 * time.Hour, Run: func(ctx context.Context) error {
		_, _, _, _, err := pruneAgents(ctx)

		return err
	}},
	{PHP: "adapters:prune", Cron: "40 3 * * *", Overlap: 2 * time.Hour, Run: func(ctx context.Context) error {
		_, err := adapters.Prune(ctx)

		return err
	}},
	{PHP: "adapters:check-certificates", Cron: "10 7 * * *", Overlap: 2 * time.Hour, Run: CheckCertificates().scheduled},
	{PHP: "alerts:prune-notifications", Cron: "45 3 * * *", Overlap: 2 * time.Hour, Run: pruneAlertNotifications},
	{PHP: "integrations:prune-stream-sessions", Cron: "50 3 * * *", Overlap: 2 * time.Hour, Run: func(ctx context.Context) error {
		_, err := integrations.PruneStreamSessions(ctx)

		return err
	}},
	{PHP: "passport:purge", Cron: "35 3 * * *", Overlap: 2 * time.Hour, Run: func(ctx context.Context) error {
		return agents.Purge(ctx, true, purgeKeep)
	}},
	{PHP: "auth:prune-kept-sign-ins", Cron: "55 3 * * *", Overlap: 2 * time.Hour, Run: func(ctx context.Context) error {
		_, err := authentication.PruneKeptSignIns(ctx)

		return err
	}},
	{PHP: "sign-ups:prune", Cron: "10 4 * * *", Overlap: 2 * time.Hour, Run: func(ctx context.Context) error {
		_, _, err := signup.Prune(ctx)

		return err
	}},
	// Offline alerts kept aside by a mute that has ended (spec 018). A run that was killed
	// only delays them by a minute.
	{PHP: "connectivity:reveal-muted", Cron: "* * * * *", Overlap: 50 * time.Second, Run: func(ctx context.Context) error {
		_, err := devices.RevealMuted(ctx)

		return err
	}},
	// Reports whose day and time have come. What keeps each period to one draft is the database, so
	// a run that was killed only delays the next by less than a minute.
	{PHP: "reports:prepare", Cron: "* * * * *", Overlap: 50 * time.Second, Run: func(ctx context.Context) error {
		_, err := reports.PrepareDue(ctx)

		return err
	}},
	// The figures of drafts that are gone or were calculated again (spec 046).
	{PHP: "reports:prune", Cron: "40 4 * * *", Overlap: 2 * time.Hour, Run: func(ctx context.Context) error {
		_, _, err := reports.Prune(ctx)

		return err
	}},
	{PHP: "branding:prune-assets", Cron: "20 4 * * *", Overlap: 2 * time.Hour, Run: pruneBrandAssets},
	// Custom domains (spec 036): waiting requests each run, serving ones every 15 minutes.
	{PHP: "branding:check-addresses", Cron: "*/2 * * * *", Overlap: 10 * time.Minute, Run: checkPortalAddresses},
	// Billing (spec 029).
	{PHP: "billing:prune", Cron: "30 3 * * *", Overlap: 2 * time.Hour, Run: PruneBilling().scheduled},
	{PHP: "billing:end-trials", Cron: "5 * * * *", Overlap: 30 * time.Minute, Run: EndTrials().scheduled},
	{PHP: "billing:device-peaks", Cron: "15 0 * * *", Overlap: 2 * time.Hour, Run: RecordDevicePeaks().scheduled},
	{PHP: "billing:retention-warnings", Cron: "0 8 * * *", Overlap: 2 * time.Hour, Run: RetentionWarnings().scheduled},
	{PHP: "billing:draft-invoices", Cron: "10 2 * * *", Overlap: 2 * time.Hour, Run: DraftInvoices().scheduled},
	{PHP: "billing:payment-reminders", Cron: "0 9 * * *", Overlap: 2 * time.Hour, Run: PaymentReminders().scheduled},
	{PHP: "operations-prune-http-buckets", Cron: "*/5 * * * *", Run: operations.PruneHTTPBuckets},
}

func Schedule(ctx context.Context, s *schedule.Schedule) {
	// The scheduler runs no ticks, so its check of the claim is a task of its own.
	s.Call("build-guard", build.Scheduled).EveryFifteenSeconds()
	for _, task := range Tasks {
		task.On(s.Call(task.PHP, task.Run))
	}
}
