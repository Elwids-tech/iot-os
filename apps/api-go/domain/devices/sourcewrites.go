package devices

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/support/api"
	"app/support/php"
)

// What activating a data source's source (AdapterService::activate) asks of devices:
// package adapters calls these inside its own transaction.

// SourceDevice is AdapterService::activate's device: the organization's device the
// person chose, locked, or a new one by the name given. It must be inactive. It answers
// the device's id.
func SourceDevice(ctx context.Context, organization int64, deviceUUID, name string, actor int64) (int64, error) {
	var id int64
	if deviceUUID != "" {
		found, err := db.Select[int64](ctx, `select id from public.devices where organization_id = ? and uuid = ?::uuid order by id limit 1 for update`, organization, deviceUUID)
		if err != nil {
			return 0, err
		}
		if len(found) == 0 {
			return 0, refuse(api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"]."))
		}
		id = found[0]
	} else {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		made, err := db.SelectOne[int64](ctx, `insert into public.devices (uuid, organization_id, name, code, created_by, updated_by, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, 'device-' || gen_random_uuid()::text, ?, ?, ?, ?) returning id`, organization, name, actor, actor, now, now)
		if err != nil {
			return 0, err
		}
		id = made
	}
	inactive, err := db.SelectOne[bool](ctx, `select lifecycle is distinct from 'archived' and applied_configuration_uuid is null and desired_configuration_uuid is null
		and last_applied_configuration_uuid is null from public.devices where id = ?`, id)
	if err != nil {
		return 0, err
	}
	if !inactive {
		return 0, refuse(api.Message(http.StatusUnprocessableEntity, "Select an inactive virtual device. Replacement with counter adjustments is a separate workflow."))
	}

	return id, nil
}

// ConfigureFromSource is DeviceConfigurationService::saveDraft and ::activate of a
// device a data source's source was just installed on: the draft saved at the device's
// revision, then activated. The device limit's warnings are owed after the commit. Call
// it inside a transaction.
func ConfigureFromSource(ctx context.Context, device, actor int64, draft *php.Object) error {
	revision, err := db.SelectOne[int64](ctx, `select draft_revision from public.devices where id = ?`, device)
	if err != nil {
		return err
	}
	if err := saveDraft(ctx, device, revision, actor, draft); err != nil {
		return err
	}
	warned, err := activate(ctx, device, revision+1, actor, "")
	if err != nil {
		return err
	}

	return owed(ctx, warned)
}

// CarryConfiguration is how PointMaps::carryDevice reconfigures a collected device for
// its data source's command points: DeviceConfigurationService::saveDraft at the device's
// revision, then ::activate, each in its own transaction as PHP runs them, so a draft
// saved stays saved when the activation is refused. A refusal comes back as one
// input.AnswerOf reads.
func CarryConfiguration(ctx context.Context, device, actor int64, draft *php.Object) error {
	var revision int64
	err := db.Transaction(ctx, func(ctx context.Context) error {
		current, err := db.SelectOne[int64](ctx, `select draft_revision from public.devices where id = ?`, device)
		if err != nil {
			return err
		}
		revision = current

		return saveDraft(ctx, device, current, actor, draft)
	})
	if err != nil {
		return err
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		warned, err := activate(ctx, device, revision+1, actor, "")
		if err != nil {
			return err
		}

		return owed(ctx, warned)
	})
}
