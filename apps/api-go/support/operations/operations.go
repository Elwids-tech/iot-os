// Package operations is what the PHP application's App\Support\Operations writes for
// the operations metrics (spec 041, T049): each worker's heartbeat in
// `public.operation_heartbeats`, read by the metrics endpoint as
// `iot_worker_heartbeat_timestamp_seconds{worker="..."}`.
package operations

import (
	"context"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/support/settings"
)

// beatEvery is how often a process writes its heartbeat at most, as in PHP.
const beatEvery = 15 * time.Second

var last struct {
	sync.Mutex
	at map[string]time.Time
}

// Heartbeat writes that the named process is alive, at most every 15 seconds. An
// empty name is the process's IOT_WORKER_NAME; nothing is written while operations
// are off or the process has no name.
func Heartbeat(ctx context.Context, name string) error {
	deployment := settings.From(ctx)
	if name == "" {
		name = deployment.WorkerName
	}
	if !deployment.OpsEnabled || name == "" {
		return nil
	}
	now := date.Now(ctx)
	last.Lock()
	if last.at == nil {
		last.at = map[string]time.Time{}
	}
	if now.Sub(last.at[name]) < beatEvery {
		last.Unlock()

		return nil
	}
	last.at[name] = now
	last.Unlock()

	_, err := db.Exec(ctx, `insert into public.operation_heartbeats (name, seen_at) values (?, ?)
		on conflict (name) do update set seen_at = excluded.seen_at`, name, now.Unix())

	return err
}

// Tick beats for each queue worker and long-running command, as the PHP application
// beats on each loop of its workers.
var Tick = laravel.Tick{
	Name:        "operations-heartbeat",
	Every:       beatEvery,
	Immediately: true,
	When:        func(host laravel.Host) bool { return host.IsWorker() || host.IsCommand() },
	Run:         func(ctx context.Context) error { return Heartbeat(ctx, "") },
}

// Scheduler is the scheduler's heartbeat, a task every minute as in PHP.
func Scheduler(ctx context.Context) error {
	return Heartbeat(ctx, "scheduler")
}

// PruneHTTPBuckets is the PHP scheduler's five-minute closure: while operations are on,
// the request counts older than an hour, which the metrics no longer read, go.
func PruneHTTPBuckets(ctx context.Context) error {
	if !settings.From(ctx).OpsEnabled {
		return nil
	}
	_, err := db.Exec(ctx, `delete from public.operation_http_buckets where minute < ?`, date.Now(ctx).Unix()-3600)

	return err
}
