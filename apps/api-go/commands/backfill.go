package commands

import (
	"context"

	"go.laravel.com/console"

	"app/domain/devices"
)

// BackfillNotifications is the PHP application's `notifications:backfill`.
type BackfillNotifications struct{}

func (BackfillNotifications) Name() string { return "notifications:backfill" }

func (BackfillNotifications) Description() string {
	return "Import existing workflow alert history without sending emails"
}

func (BackfillNotifications) Run(ctx context.Context, out *console.Console) error {
	if err := devices.BackfillNotificationEvents(ctx); err != nil {
		return err
	}
	out.Info("Workflow alert history imported. No emails sent.")

	return nil
}
