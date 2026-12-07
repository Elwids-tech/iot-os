package commands

import (
	"context"
	"strconv"

	"go.laravel.com/console"

	"app/domain/devices"
)

// PruneAlertNotifications is the PHP application's `alerts:prune-notifications`.
type PruneAlertNotifications struct{}

func (*PruneAlertNotifications) Name() string { return "alerts:prune-notifications" }
func (*PruneAlertNotifications) Description() string {
	return "Delete alert notifications older than 90 days"
}

func (*PruneAlertNotifications) Run(ctx context.Context, c *console.Console) error {
	notifications, summaries, err := devices.PruneAlertNotifications(ctx)
	if err != nil {
		return err
	}
	c.Info("Pruned " + strconv.FormatInt(notifications, 10) + " alert notifications.")
	if summaries > 0 {
		c.Info("Pruned " + strconv.FormatInt(summaries, 10) + " push summaries.")
	}

	return nil
}

// pruneAlertNotifications is the scheduled run.
func pruneAlertNotifications(ctx context.Context) error {
	_, _, err := devices.PruneAlertNotifications(ctx)

	return err
}
