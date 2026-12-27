package geospatial

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/queue"

	"app/domain/devices"
	"app/support/outbox"
)

// Whoever saves a geofence, moves a device or retries an item asks the runtime right
// after the change is committed, and a save's answer says how that went. A stop between
// the two would leave the items pending for ever, so AskGeofenceActivation is queued with
// the change and asks for what was not asked for by then.

// askedWithin is how long the request that made an activation has to ask for its items.
const askedWithin = time.Minute

// AskGeofenceActivation asks the runtime for the items of an activation that nobody asked
// for; when all were, it does nothing.
type AskGeofenceActivation struct {
	Batch int64 `json:"batch"`
}

func (AskGeofenceActivation) JobOptions() queue.Options {
	return queue.Options{Queue: "default", Tries: 3, Backoff: []time.Duration{time.Minute, 10 * time.Minute}, Timeout: 5 * time.Minute}
}

// askLater queues AskGeofenceActivation in the transaction that makes the items.
func askLater(ctx context.Context, batch int64) error {
	return outbox.Delay(askedWithin).Dispatch(ctx, AskGeofenceActivation{Batch: batch})
}

// unasked is an item nobody asked the runtime for: one asked for has a deployment of its
// own workflow under its operation UUID, or was refused and has failed.
const unasked = `i.status = 'pending' and not exists (select 1 from public.automation_deployments d where d.uuid = i.operation_uuid
	and (i.geofence_assignment_id is null or d.automation_workflow_id = (select automation_workflow_id from public.geofence_assignments where id = i.geofence_assignment_id)))`

func (j AskGeofenceActivation) Handle(ctx context.Context) error {
	items, err := db.Select[int64](ctx, `select i.id from public.geofence_activation_items i where i.geofence_activation_batch_id = ? and `+unasked+` order by i.id`, j.Batch)
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := db.Transaction(ctx, func(ctx context.Context) error { return j.ask(ctx, item) }); err != nil {
			return err
		}
	}

	return nil
}

// ask asks for one item, unless somebody else has meanwhile. An item that a later
// activation of the device has overtaken fails: asked for now, it would undo that one, or
// start the rule it made again. One that failed is no reason not to ask.
func (j AskGeofenceActivation) ask(ctx context.Context, item int64) error {
	// The workflow and then the assignment, as settling an answer locks them: a request for
	// the device under way ends before the look, and a save adds its items after it.
	for _, lock := range []string{
		`select 1 from public.automation_workflows where id = (select a.automation_workflow_id from public.geofence_assignments a
			join public.geofence_activation_items i on i.geofence_assignment_id = a.id where i.id = ?) for update`,
		`select 1 from public.geofence_assignments where id = (select geofence_assignment_id from public.geofence_activation_items where id = ?) for update`,
	} {
		if _, err := db.Exec(ctx, lock, item); err != nil {
			return err
		}
	}
	waiting, err := db.Select[bool](ctx, `select exists (select 1 from public.geofence_activation_items later
			where later.geofence_assignment_id = i.geofence_assignment_id and later.id > i.id and (later.target <> i.target or later.status <> 'failed'))
		from public.geofence_activation_items i where i.id = ? and `+unasked, item)
	if err != nil || len(waiting) == 0 {
		return err
	}
	if overtaken := waiting[0]; !overtaken {
		return dispatch(ctx, j.Batch, item)
	}
	if _, err := db.Exec(ctx, `update public.geofence_activation_items set status = 'failed', diagnostic = 'A later activation has changed this device.', updated_at = ? where id = ?`,
		now(ctx), item); err != nil {
		return err
	}

	return devices.RollUpGeofenceActivation(ctx, j.Batch)
}
