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
		if errors.As(err, &refusal) {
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
