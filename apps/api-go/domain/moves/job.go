package moves

import (
	"context"
	"errors"
	"time"

	"go.laravel.com/queue"

	"app/support/settings"
)

// ContinueDeviceMove is the PHP job of that name (spec 031, research R10): it takes a
// move on after the runtime answered one of its stops, or after a successor's
// activation was answered. The device runtime's events dispatch it, and the devices
// package cannot import the moves themselves, so the job lives here and calls what
// package devicemoves sets in Continue.
type ContinueDeviceMove struct {
	Move int64 `json:"moveId"`
}

// JobOptions are the PHP job's: three tries, no backoff, on the default queue.
func (ContinueDeviceMove) JobOptions() queue.Options {
	return queue.Options{Queue: "default", Tries: 3, Timeout: 60 * time.Second}
}

// Continue carries a move on; package devicemoves sets it.
var Continue func(ctx context.Context, move int64) error

// errNoMoves is a job run in a build without package devicemoves.
var errNoMoves = errors.New("device moves are not part of this build")

func (j ContinueDeviceMove) Handle(ctx context.Context) error {
	if Continue == nil {
		return errNoMoves
	}

	return Continue(ctx, j.Move)
}

// Dispatch queues ContinueDeviceMove for the move on the device queue connection, as
// `ContinueDeviceMove::dispatch($id)->afterCommit()` does: inside a transaction it is
// pushed once the transaction commits.
func Dispatch(ctx context.Context, move int64) error {
	_, err := queue.OnConnection(settings.From(ctx).DeviceQueueConnection).Dispatch(ctx, ContinueDeviceMove{Move: move})

	return err
}
