// Package outbox queues a job in the caller's transaction.
//
// queue.Dispatch inside a transaction pushes after the commit, and a push that fails then
// is only reported: db.Transaction returns nil, so the change stands without its job.
// Dispatch writes the database queue's row with the change instead, and a queue that
// refuses the job fails the transaction.
package outbox

import (
	"cmp"
	"context"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
)

// Dispatch queues job with the transaction of ctx, on the default connection. Outside
// one, or when the connection is not the database queue on the default database, it is
// queue.Dispatch.
func Dispatch(ctx context.Context, job any) error { return Pending{}.Dispatch(ctx, job) }

// Pending is a dispatch on another connection or with a delay, as queue.PendingDispatch is.
type Pending struct {
	connection string
	delay      time.Duration
}

// OnConnection starts a dispatch on the named queue connection.
func OnConnection(name string) Pending { return Pending{connection: name} }

// Delay starts a dispatch whose job waits d before a worker takes it.
func Delay(d time.Duration) Pending { return Pending{delay: d} }

// Dispatch is the package's Dispatch, with p's connection and delay.
func (p Pending) Dispatch(ctx context.Context, job any) error {
	app := queue.From(ctx)
	settings := config.From(ctx).Queue.Connections[cmp.Or(p.connection, app.DefaultConnection())]
	// Delays is false where the connection runs jobs at once, as every one does in a test
	// whose default is `sync`.
	if !db.InTransaction(ctx) || settings.Driver != "database" || settings.Connection != "" || !app.Delays(p.connection) {
		_, err := queue.OnConnection(p.connection).Delay(p.delay).Dispatch(ctx, job)

		return err
	}
	// A queue of its own, which encodes the job as the application's does and pushes it
	// with driver: the application's database driver writes outside the caller's
	// transaction.
	q, err := queue.New(queue.Config{Default: "outbox", Jobs: []any{job},
		Connections: map[string]queue.Connection{"outbox": {Driver: driver{table: settings.Table}, Queue: settings.Queue}}})
	if err != nil {
		return err
	}
	// On a connection that counts as committed, the push runs now, on this transaction.
	_, err = q.Delay(p.delay).Dispatch(db.From(ctx).AsCommitted().Context(ctx), job)

	return err
}

// driver only pushes: the database queue's own driver takes the rows.
type driver struct{ table string }

// Push inserts the job on the context's connection.
func (d driver) Push(ctx context.Context, name string, payload []byte, delay time.Duration) error {
	now := date.Now(ctx)

	return db.Table(d.table).Insert(ctx, db.Values{
		"queue": name, "payload": string(payload), "attempts": 0, "available_at": now.Add(max(delay, 0)), "created_at": now,
	})
}

// Reserve finds nothing: no worker reads this queue.
func (driver) Reserve(context.Context, []string) (queue.Reserved, error) { return nil, nil }

// Clear removes nothing.
func (driver) Clear(context.Context, string) (int64, error) { return 0, nil }
