package commands

import (
	"context"

	"go.laravel.com/schedule"

	"app/support/build"
	"app/support/operations"
)

func Schedule(ctx context.Context, s *schedule.Schedule) {
	// The scheduler runs no ticks, so its check of the claim is a task of its own.
	s.Call("build-guard", build.Scheduled).EveryFifteenSeconds()
	s.Call("operations-heartbeat", operations.Scheduler).EveryMinute()
}
