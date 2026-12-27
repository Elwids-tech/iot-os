package devices

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authentication"
	"app/domain/moves"
	"app/support/php"
)

// What a device move (spec 031) asks of devices and automations: package devicemoves
// carries a move out with these, inside its own transactions.

// StopForMove is DeviceConfigurationService::deactivate with keepPlace: the device is
// asked to stop and keeps its device-limit place for its successor (research R4). It
// answers the stop's operation UUID; a refusal is an error input.AnswerOf reads.
func StopForMove(ctx context.Context, device, revision, actor int64) (string, error) {
	return deactivate(ctx, device, revision, actor, true)
}

// ActivateForMove is DeviceConfigurationService::activate of a successor, refused or
// not: a refusal rolls back what the activation wrote and comes back as its message,
// PHP's first validation error or the exception's message.
func ActivateForMove(ctx context.Context, device, revision, actor int64) (*string, error) {
	var warned *deviceLimitCheck
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var err error
		warned, err = activate(ctx, device, revision, actor, "")

		return err
	})
	if refused := answerOf(err); refused != nil {
		message := messageOf(refused, "")

		return &message, nil
	}
	if err != nil {
		return nil, err
	}

	return nil, owed(ctx, warned)
}

// ResumeForMove is MoveFailure::resume for one device: the place it kept taken back
// (DeviceLimit::retake) and its last applied configuration asked for again, as the
// system (DeviceLifecycleService::request with no actor). A refusal is the message
// PHP's exception gives, and changes nothing.
func ResumeForMove(ctx context.Context, device int64) (*string, error) {
	locked, err := readConfiguredDeviceForUpdate(ctx, device)
	if err != nil {
		return nil, err
	}
	// The stop kept the place, so this never meets the device limit (research R4).
	retaken, err := takeDevicePlace(ctx, locked, false, date.Now(ctx).UTC())
	if err != nil {
		return nil, err
	}
	if err := owed(ctx, retaken); err != nil {
		return nil, err
	}
	warned, err := requestLifecycle(ctx, device, nil, uuid.NewString(), "active", locked.DeploymentGeneration)
	if refused := answerOf(err); refused != nil {
		message := messageOf(refused, "")

		return &message, nil
	}
	if err != nil {
		return nil, err
	}

	return nil, owed(ctx, warned)
}

// RetakePlace is DeviceLimit::retake: the device takes a place back without a check.
func RetakePlace(ctx context.Context, device int64) error {
	locked, err := readConfiguredDevice(ctx, device)
	if err != nil {
		return err
	}
	retaken, err := takeDevicePlace(ctx, locked, false, date.Now(ctx).UTC())
	if err != nil {
		return err
	}

	return owed(ctx, retaken)
}

// TransferPlace is DeviceLimit::transfer: the successor takes the predecessor's
// device-limit place, inside the cutover's transaction.
func TransferPlace(ctx context.Context, from, to int64) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.devices set limit_place_at = (select limit_place_at from public.devices where id = ?), updated_at = ? where id = ?`,
		from, now, to); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.devices set limit_place_at = null, updated_at = ? where id = ?`, now, from)

	return err
}

// ReleasePlace is DeviceLimit::release: the device gives its place back, if it holds one.
func ReleasePlace(ctx context.Context, device, organization int64) error {
	return releaseDevicePlace(ctx, device, organization, date.Now(ctx).UTC().Truncate(time.Second))
}

// MovedOutPlacement is Placements::archived with the reason `moved_out`: the
// predecessor's place ends and stays its anchor, and nothing of the source's hierarchy
// travels (spec 009, research R7).
func MovedOutPlacement(ctx context.Context, device, organization, actor int64) error {
	now := date.Now(ctx).UTC()
	if err := endDevicePlacement(ctx, placementDevice{ID: device, OrganizationID: organization}, &actor, "moved_out", now); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.parameter_placements set ended_at = ?, end_reason = 'moved_out', ended_by = ? where device_id = ? and ended_at is null`,
		now.Truncate(time.Second), actor, device)

	return err
}

// PlaceMoved is Placements::place of a successor without its own log entry, where the
// mover chose: nothing happens unless the place is still the target's, not archived,
// and takes devices.
func PlaceMoved(ctx context.Context, device, organization, entity, actor int64) error {
	takes, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.entities e join public.entity_types t on t.id = e.entity_type_id
		where e.id = ? and e.organization_id = ? and e.archived_at is null and t.accepts_devices)`, entity, organization)
	if err != nil || !takes {
		return err
	}

	return placeDevice(ctx, placementDevice{ID: device, OrganizationID: organization, Lifecycle: "registered"}, entity, &actor, date.Now(ctx).UTC())
}

// SetDiagnostic is `$device->forceFill(['diagnostic' => ...])->save()`, the text cut to
// 2000 characters as `mb_substr` cuts it.
func SetDiagnostic(ctx context.Context, device int64, diagnostic string) error {
	if utf8.RuneCountInString(diagnostic) > 2000 {
		diagnostic = string([]rune(diagnostic)[:2000])
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	_, err := db.Exec(ctx, `update public.devices set diagnostic = ?, updated_at = ? where id = ?`, diagnostic, now, device)

	return err
}

// MoverContext is the access context a move's work acts in: the mover in the
// organization, for the parts that ask who acts where.
func MoverContext(organization int64, organizationUUID, organizationName string, mover *authentication.User) *access.Context {
	return &access.Context{OrganizationID: organization, OrganizationUUID: organizationUUID, OrganizationName: organizationName, User: mover}
}

// DeployForMove is DagDeployment::request for a move: the automation turned off with
// the reason given (`moved`, `device_moved`, or none), or on, on behalf of the mover,
// at its current revision and generation under a new operation UUID. A refusal comes
// back as an error input.AnswerOf reads and leaves nothing written.
func DeployForMove(ctx context.Context, in *access.Context, workflow int64, target, reason string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select 1 from public.automation_workflows where id = ? for update`, workflow); err != nil {
			return err
		}
		w, err := loadWorkflow(ctx, workflow)
		if err != nil {
			return err
		}
		_, err = deployAutomation(ctx, in, w, deployRequest{operation: uuid.NewString(), target: target,
			revision: php.Int(w.DraftRevision), expected: php.Int(w.DeploymentGeneration), grants: php.List{}, reason: reason})

		return err
	})
}

// RefusalMessage is the message a refusal error gives, as PHP's exception message or
// first validation error, or "" for an error that is no refusal.
func RefusalMessage(err error) (string, bool) {
	refused := answerOf(err)
	if refused == nil {
		return "", false
	}

	return messageOf(refused, ""), true
}

// AutomationSnapshot is `json_encode($workflow->toArray())` of a freshly read
// automation, as its first revision keeps it.
func AutomationSnapshot(ctx context.Context, workflow int64) (string, error) {
	snapshot, _, err := automationSnapshot(ctx, workflow)

	return snapshot, err
}

// owed sends the device limit's warnings once the caller's transaction commits.
func owed(ctx context.Context, warned *deviceLimitCheck) error {
	if warned == nil {
		return nil
	}

	return db.AfterCommit(ctx, warned.afterCommit)
}

// moveAnswered is RuntimeController's hook for device moves (spec 031): a stop a move
// asked for marks its device stopped (or failed) and takes the move on, and a
// successor's activation answered takes the move on when an automation that moved
// with it waits to start. Each queues ContinueDeviceMove in the report's transaction.
func moveAnswered(ctx context.Context, kind, operation, target string, device int64) error {
	if target == "inactive" {
		rows, err := db.Select[struct {
			ID           int64
			DeviceMoveID int64
		}](ctx, `select id, device_move_id from public.device_move_devices where stop_operation_uuid = ? and state = 'stopping' order by id limit 1`, operation)
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			state := "failed"
			if kind == "device.deactivated.v1" {
				state = "stopped"
			}
			now := date.Now(ctx).UTC().Truncate(time.Second)
			if _, err := db.Exec(ctx, `update public.device_move_devices set state = ?, updated_at = ? where id = ?`, state, now, rows[0].ID); err != nil {
				return err
			}
			if err := moves.Dispatch(ctx, rows[0].DeviceMoveID); err != nil {
				return err
			}
		}
	}
	if target != "active" {
		return nil
	}
	arrived, err := db.Select[int64](ctx, `select device_move_id from public.device_move_devices where successor_device_id = ? order by id limit 1`, device)
	if err != nil || len(arrived) == 0 {
		return err
	}
	// CarriedItems::waiting: a moved automation that arrives running and has not started.
	waiting, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_move_items
		where device_move_id = ? and kind = 'automation' and action = 'move' and arrives_running and attention is null
		  and target_item_id in (select id from public.automation_workflows where deployment_generation = 0))`, arrived[0])
	if err != nil || !waiting {
		return err
	}

	return moves.Dispatch(ctx, arrived[0])
}
