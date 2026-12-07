package commands

import (
	"context"
	"time"

	"go.laravel.com/schedule"

	"app/domain/devices"
	"app/support/build"
	"app/support/operations"
)

func Schedule(ctx context.Context, s *schedule.Schedule) {
	// The scheduler runs no ticks, so its check of the claim is a task of its own.
	s.Call("build-guard", build.Scheduled).EveryFifteenSeconds()
	s.Call("operations-heartbeat", operations.Scheduler).EveryMinute()
	// The PHP application's `devices:prune-ledgers`, at the same time of day.
	s.Call("devices-prune-ledgers", devices.PruneLedgers).DailyAt("03:15").WithoutOverlappingFor(2 * time.Hour)
	// The PHP application's `alerts:prune-notifications`, at the same time of day.
	s.Call("alerts-prune-notifications", pruneAlertNotifications).DailyAt("03:45").WithoutOverlappingFor(2 * time.Hour)
	// The PHP application's `overrides:release --wait=55`, every minute.
	s.Call("overrides-release", releaseOverridesScheduled).EveryMinute().WithoutOverlappingFor(2 * time.Minute)
}
