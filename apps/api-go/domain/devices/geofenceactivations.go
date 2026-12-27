package devices

import (
	"context"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// A geofence activation asks for one deployment per device (package geospatial). The
// answer to each comes here with the workflow's, so the geofence says what runs whether
// or not anybody reads the activation.

// geofenceAnswer is an activation's item and the deployment it asked for, answered.
type geofenceAnswer struct {
	Item       int64
	Batch      int64
	Assignment *int64
	Target     string
	Workflow   int64
	Generation int64
	Status     string
	Diagnostic *string
}

// answeredGeofenceItems is the items the runtime has answered, each with its deployment.
// Whoever deploys an automation chooses the operation's UUID, so that alone does not make
// a deployment the item's: it is of the activation's organization, of the assignment's own
// workflow while there is one, and to the item's target.
const answeredGeofenceItems = ` from public.geofence_activation_items i
	join public.geofence_activation_batches b on b.id = i.geofence_activation_batch_id
	join public.automation_deployments d on d.uuid = i.operation_uuid and d.target = i.target and d.status <> 'pending'
	join public.automation_workflows w on w.id = d.automation_workflow_id and w.organization_id = b.organization_id
	left join public.geofence_assignments a on a.id = i.geofence_assignment_id
	where (a.id is null or a.automation_workflow_id = w.id) `

// UnsettledGeofenceOperations is the operations of the activation that the runtime has
// answered and that no item says so of: those answered before answers were settled as
// they arrive.
func UnsettledGeofenceOperations(ctx context.Context, batch int64) ([]string, error) {
	return db.Select[string](ctx, `select i.operation_uuid::text`+answeredGeofenceItems+`and b.id = ? and i.status <> d.status order by i.id`, batch)
}

// SettleGeofenceActivation carries the runtime's answer to a deployment into the
// geofence activation item that asked for it, its activation and its assignment: one
// turned on is active, one turned off is gone, a refusal is noted. An operation of no
// geofence, or without an answer yet, changes nothing.
//
// Only what was asked last says how the assignment stands. An answer that a later
// deployment has overtaken, or a later activation still to be asked or refused before
// it was asked, settles its own item alone; but one turned off is gone when that is what
// the last activation wants too.
func SettleGeofenceActivation(ctx context.Context, operation string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		answered := func(ctx context.Context) ([]geofenceAnswer, error) {
			return db.Select[geofenceAnswer](ctx, `select i.id as item, i.geofence_activation_batch_id as batch, i.geofence_assignment_id as assignment, i.target,
					w.id as workflow, d.generation, d.status, coalesce(d.diagnostic, i.diagnostic) as diagnostic`+answeredGeofenceItems+`and i.operation_uuid = ?`, operation)
		}
		found, err := answered(ctx)
		if err != nil || len(found) == 0 {
			return err
		}
		// The workflow first, as a report and a save lock it, then the activation, so two
		// answers of one activation do not each miss the other's.
		if _, err := db.Exec(ctx, `select 1 from public.automation_workflows where id = ? for update`, found[0].Workflow); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `select 1 from public.geofence_activation_batches where id = ? for update`, found[0].Batch); err != nil {
			return err
		}
		if found, err = answered(ctx); err != nil || len(found) == 0 {
			return err
		}
		one, now := found[0], date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.geofence_activation_items set status = ?, diagnostic = ?, updated_at = ?
			where id = ? and (status <> ? or diagnostic is distinct from ?)`, one.Status, one.Diagnostic, now, one.Item, one.Status, one.Diagnostic); err != nil {
			return err
		}
		if err := settleGeofenceAssignment(ctx, one, now); err != nil {
			return err
		}

		return RollUpGeofenceActivation(ctx, one.Batch)
	})
}

// settleGeofenceAssignment is what the answer makes of the assignment, when nothing was
// asked for it since.
func settleGeofenceAssignment(ctx context.Context, one geofenceAnswer, now time.Time) error {
	if one.Assignment == nil {
		return nil
	}
	// Locked before the look for a later activation, which a save adds under this lock.
	if _, err := db.Exec(ctx, `select 1 from public.geofence_assignments where id = ? for update`, *one.Assignment); err != nil {
		return err
	}
	overtaken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.automation_deployments where automation_workflow_id = ? and generation > ?)`,
		one.Workflow, one.Generation)
	if err != nil || overtaken {
		return err
	}
	later, err := db.Select[struct {
		Target string
		Asked  bool
	}](ctx, `select later.target, exists (select 1 from public.automation_deployments asked where asked.uuid = later.operation_uuid and asked.automation_workflow_id = ?) as asked
		from public.geofence_activation_items later where later.geofence_assignment_id = ? and later.id > ? order by later.id`, one.Workflow, *one.Assignment, one.Item)
	if err != nil {
		return err
	}
	off := one.Status == "succeeded" && one.Target == "inactive"
	if stillOff := off && len(later) > 0 && later[len(later)-1].Target == "inactive"; !stillOff {
		for _, item := range later {
			if !item.Asked {
				return nil
			}
		}
	}
	switch {
	case off:
		_, err = db.Exec(ctx, `delete from public.geofence_assignments where id = ?`, *one.Assignment)
	case one.Status == "succeeded":
		_, err = db.Exec(ctx, `update public.geofence_assignments set status = 'active', applied_geofence_revision = desired_geofence_revision,
			diagnostic = null, updated_at = ? where id = ? and (status <> 'active' or applied_geofence_revision is distinct from desired_geofence_revision
			or diagnostic is not null)`, now, *one.Assignment)
	default:
		_, err = db.Exec(ctx, `update public.geofence_assignments set status = 'failed', diagnostic = ?, updated_at = ?
			where id = ? and (status <> 'failed' or diagnostic is distinct from ?)`, one.Diagnostic, now, *one.Assignment, one.Diagnostic)
	}

	return err
}

// RollUpGeofenceActivation makes an activation's status its items': pending while one
// is, a partial failure when one failed, and succeeded otherwise.
func RollUpGeofenceActivation(ctx context.Context, batch int64) error {
	_, err := db.Exec(ctx, `update public.geofence_activation_batches b set status = now.status, updated_at = ?
		from (select case when count(*) filter (where status = 'pending') > 0 then 'pending' when count(*) filter (where status = 'failed') > 0 then 'partial_failure'
			else 'succeeded' end as status from public.geofence_activation_items where geofence_activation_batch_id = ?) now
		where b.id = ? and b.status <> now.status`, date.Now(ctx).UTC().Truncate(time.Second), batch, batch)

	return err
}
