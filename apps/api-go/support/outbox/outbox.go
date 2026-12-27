// Package outbox queues a job in the caller's transaction.
//
// queue.Dispatch inside a transaction pushes after the commit, and a push that fails then
// is only reported: db.Transaction returns nil, so the change stands without its job.
// Dispatch writes the database queue's row with the change instead, and a queue that
// refuses the job fails the transaction.
package outbox

import (
	"context"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
)

// Dispatch queues job with the transaction of ctx. Outside one, or when the default queue
// is not the database queue on the default database, it is queue.Dispatch.
func Dispatch(ctx context.Context, job any) error {
	settings := config.From(ctx).Queue.Connections[queue.From(ctx).DefaultConnection()]
	if !db.InTransaction(ctx) || settings.Driver != "database" || settings.Connection != "" {
		_, err := queue.Dispatch(ctx, job)

		return err
	}
	// A queue of its own, which encodes the job as the application's does and pushes it
	// with driver: the application's database driver writes outside the caller's
	// transaction.
	q, err := queue.New(queue.Config{Default: "outbox", Jobs: []any{job}, Connections: map[string]queue.Connection{"outbox": {Driver: driver{}}}})
	if err != nil {
		return err
	}
	// On a connection that counts as committed, the push runs now, on this transaction.
	_, err = q.Dispatch(db.From(ctx).AsCommitted().Context(ctx), job)

	return err
}

// driver only pushes: the database queue's own driver takes the rows.
type driver struct{}

// Push inserts the job on the context's connection.
func (driver) Push(ctx context.Context, name string, payload []byte, delay time.Duration) error {
	settings := config.From(ctx).Queue
	now := date.Now(ctx)

	return db.Table(settings.Connections[settings.Default].Table).Insert(ctx, db.Values{
		"queue": name, "payload": string(payload), "attempts": 0, "available_at": now.Add(max(delay, 0)), "created_at": now,
	})
}

// Reserve finds nothing: no worker reads this queue.
func (driver) Reserve(context.Context, []string) (queue.Reserved, error) { return nil, nil }

// Clear removes nothing.
func (driver) Clear(context.Context, string) (int64, error) { return 0, nil }
