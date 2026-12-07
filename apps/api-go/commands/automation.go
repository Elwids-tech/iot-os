package commands

import (
	"context"
	"errors"
	"time"

	"go.laravel.com/console"

	"app/domain/devices"
)

// AutomationWorker is the PHP application's `automation:work`: every second it carries
// out the automations' waiting actions (devices.WorkAutomations). An action that sends
// a device command is left for the PHP build until device commands are ported.
type AutomationWorker struct{}

func (*AutomationWorker) Name() string { return "automation:work" }
func (*AutomationWorker) Description() string {
	return "Carry out the automations' alert and event actions (commands are not ported yet)"
}
func (*AutomationWorker) LongRunning() bool { return true }
func (*AutomationWorker) WithTicks() bool   { return true }

func (*AutomationWorker) Run(ctx context.Context, c *console.Console) error {
	report := func(id string, err error) {
		if !errors.Is(err, devices.ErrCommandAction) {
			c.Warn("Automation action " + id + " deferred; durable state retained: " + err.Error())
		}
	}
	for {
		if err := devices.WorkAutomations(ctx, report); err != nil && ctx.Err() == nil {
			c.Warn("The automation worker could not read its actions: " + err.Error())
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
}
