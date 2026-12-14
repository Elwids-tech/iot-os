package adapters

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"go.laravel.com/db"
)

// What a device move (spec 031, research R3) asks of adapters: package devicemoves
// installs a successor on its predecessor's adapter source in the cutover, and the
// adapters it touched are redeployed once after the commit.

// RedeploysOPCUA is whether redeploying the adapter after a move would deploy an OPC UA
// data source, which this build does not do yet (OPCUADeployments): AdapterService::
// redeployOnce leaves a failed or never deployed adapter alone, and redeploys the
// running revision of any other.
func RedeploysOPCUA(ctx context.Context, adapterID int64) (bool, error) {
	found, err := db.Select[struct {
		Status  string
		Applied *string
	}](ctx, `select status, applied_revision_uuid::text as applied from public.device_adapters where id = ?`, adapterID)
	if err != nil || len(found) == 0 || found[0].Status == "failed" || found[0].Applied == nil {
		return false, err
	}
	revision, err := revisionByUUID(ctx, adapterID, *found[0].Applied)
	if err != nil || revision == nil {
		return false, err
	}

	return text(get(get(decoded(&revision.Definition), "source"), "type")) == "opcua", nil
}

// RedeployOnce is AdapterService::redeployOnce, called after the commit: each adapter
// once with its running revision, so its publisher stamps the installations a move
// ended and started. A paused adapter stays paused; a failed or never deployed one is
// left alone, and one that refuses (a deployment pending) is logged and takes the new
// installations with its next deployment.
func RedeployOnce(ctx context.Context, adapterIDs []int64, actor int64) error {
	ids := slices.Clone(adapterIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return nil
	}
	adapters, err := db.Select[adapterRow](ctx, `select `+adapterColumns+` from public.device_adapters where id in (?) order by id`, db.In(ids))
	if err != nil {
		return err
	}
	for _, adapter := range adapters {
		if adapter.Status == "failed" || adapter.Applied == nil {
			continue
		}
		action := "deploy"
		if adapter.Status == "paused" {
			action = "pause"
		}
		made, err := operation(ctx, adapter.ID, action, actor, adapter.Applied, "")
		var refusal *answer
		var missing *notPorted
		if errors.As(err, &refusal) || errors.As(err, &missing) {
			slog.WarnContext(ctx, "An adapter was not redeployed.", "adapter_uuid", adapter.UUID, "reason", err.Error())

			continue
		}
		if err != nil {
			return err
		}
		if err := queueDeployment(ctx, made); err != nil {
			return err
		}
	}

	return nil
}
