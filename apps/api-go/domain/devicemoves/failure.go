package devicemoves

import (
	"context"
	"log/slog"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/audit"
	"app/domain/devices"
)

// A move that can't finish (MoveFailure, spec 031 research R1): a refused stop, a
// failed re-check or a cutover error. The source ends as it started: each device the
// move stopped is resumed with its last applied configuration, as the system, keeping
// the device-limit place it never gave up. A device whose stop the runtime has not
// answered yet stays in the move until it does, and is resumed then.

// failMove is MoveFailure::fail inside the caller's transaction, which holds the
// move's lock: nothing unless the move is stopping.
func failMove(ctx context.Context, id int64, reason string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		move, err := db.SelectOne[struct {
			UUID                 string
			Status               string
			SourceOrganizationID int64
			TargetOrganizationID int64
		}](ctx, `select uuid::text as uuid, status, source_organization_id, target_organization_id from public.device_moves where id = ?`, id)
		if err != nil {
			return err
		}
		if move.Status != "stopping" {
			return nil
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.device_moves set status = 'failed', failure_reason = ?, finished_at = ?, updated_at = ? where id = ?`,
			reason, now, now, id); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.device_move_devices set state = 'failed', outstanding_key = null, updated_at = ?
			where device_move_id = ? and state in ('waiting', 'failed')`, now, id); err != nil {
			return err
		}
		if err := resume(ctx, id); err != nil {
			return err
		}
		source, err := organizationOf(ctx, move.SourceOrganizationID, true)
		if err != nil {
			return err
		}
		target, err := organizationOf(ctx, move.TargetOrganizationID, true)
		if err != nil {
			return err
		}
		subject := &audit.Subject{Type: moveClass, ID: id, UUID: move.UUID}
		var sourceName, targetName any
		var sourceID, targetID *int64
		if source != nil {
			sourceName, sourceID = source.Name, &source.ID
		}
		if target != nil {
			targetName, targetID = target.Name, &target.ID
		}
		if err := audit.Record(ctx, audit.Entry{Action: "device_move.failed", Organization: sourceID, Subject: subject,
			Details: map[string]any{"target": targetName, "reason": reason}}); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "device_move.failed", Organization: targetID, Subject: subject,
			Details: map[string]any{"source": sourceName, "reason": reason}})
	})
}

// resume is MoveFailure::resume: the devices of a failed move that the runtime has
// stopped are resumed. Called again when a late stop is acknowledged.
func resume(ctx context.Context, id int64) error {
	rows, err := db.Select[struct {
		ID                  int64
		PredecessorDeviceID int64
		WasActive           bool
	}](ctx, `select id, predecessor_device_id, was_active from public.device_move_devices where device_move_id = ? and state = 'stopped' order by id for update`, id)
	if err != nil {
		return err
	}
	for _, row := range rows {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		// Out of the move first, so the device takes ordinary requests again.
		if _, err := db.Exec(ctx, `update public.device_move_devices set state = 'failed', outstanding_key = null, updated_at = ? where id = ?`, now, row.ID); err != nil {
			return err
		}
		device, err := db.SelectOne[struct {
			UUID      string
			Lifecycle string
		}](ctx, `select uuid::text as uuid, lifecycle from public.devices where id = ? for update`, row.PredecessorDeviceID)
		if err != nil {
			return err
		}
		if device.Lifecycle != "deactivated" || !row.WasActive {
			continue
		}
		refused, err := devices.ResumeForMove(ctx, row.PredecessorDeviceID)
		if err != nil {
			return err
		}
		if refused != nil {
			slog.WarnContext(ctx, "A device stopped for a failed move could not be resumed.", "device_uuid", device.UUID, "reason", *refused)
			if err := devices.SetDiagnostic(ctx, row.PredecessorDeviceID, "The move failed and the device could not be resumed: "+*refused); err != nil {
				return err
			}
		}
	}

	return nil
}

// Continue is ContinueDeviceMove::handle: it takes a move on after the runtime answered
// one of its stops. Idempotent: it does nothing until every device has stopped. A
// refused stop fails the move, and so does a cutover that can't complete; a failed
// move resumes devices whose late stop arrives afterwards. After cutover, a
// successor's runtime answer may let a moved automation start.
func Continue(ctx context.Context, id int64) error {
	found, err := db.Select[string](ctx, `select status from public.device_moves where id = ?`, id)
	if err != nil || len(found) == 0 {
		return err
	}
	switch found[0] {
	case "completed":
		return startItems(ctx, id)
	case "failed":
		return db.Transaction(ctx, func(ctx context.Context) error {
			if _, err := lockMove(ctx, id); err != nil {
				return err
			}

			return resume(ctx, id)
		})
	}
	refused, err := db.Select[struct {
		Name       string
		Diagnostic *string
	}](ctx, `select d.name, d.diagnostic from public.device_move_devices row join public.devices d on d.id = row.predecessor_device_id
		where row.device_move_id = ? and row.state = 'failed' order by row.id limit 1`, id)
	if err != nil {
		return err
	}
	if found[0] == "stopping" && len(refused) > 0 {
		reason := "The runtime could not stop " + refused[0].Name + "."
		if refused[0].Diagnostic != nil && *refused[0].Diagnostic != "" {
			reason = "The runtime could not stop " + refused[0].Name + ": " + *refused[0].Diagnostic
		}

		return failLocked(ctx, id, reason)
	}
	if err := runCutover(ctx, id); err != nil {
		slog.ErrorContext(ctx, "A device move's cutover failed.", "move", id, "error", err)

		return failLocked(ctx, id, "The move could not be completed, so nothing moved. Try it again.")
	}

	return nil
}

// failLocked is ContinueDeviceMove::fail: the move failed under both organizations'
// locks and its own.
func failLocked(ctx context.Context, id int64, reason string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		ends, err := db.SelectOne[struct {
			SourceOrganizationID int64
			TargetOrganizationID int64
		}](ctx, `select source_organization_id, target_organization_id from public.device_moves where id = ?`, id)
		if err != nil {
			return err
		}
		if err := lockOrganizations(ctx, ends.SourceOrganizationID, ends.TargetOrganizationID); err != nil {
			return err
		}
		if _, err := lockMove(ctx, id); err != nil {
			return err
		}

		return failMove(ctx, id, reason)
	})
}
