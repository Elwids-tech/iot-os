package commands

import (
	"context"
	"flag"
	"time"

	"go.laravel.com/console"

	"app/domain/integrations"
	"app/domain/signin"
)

// WebhookWorker is the PHP application's `integrations:webhooks-work`: every second a
// step for each enabled webhook (integrations.WorkWebhooks), until it is stopped or
// has run for --max-time seconds; --once takes one pass. Beside it, applications people
// sign in to are told of sign-outs (signin.Notify), so neither waits for the other.
type WebhookWorker struct {
	once    bool
	maxTime int
}

func (*WebhookWorker) Name() string { return "integrations:webhooks-work" }
func (*WebhookWorker) Description() string {
	return "Deliver durable integration webhook notifications"
}
func (*WebhookWorker) LongRunning() bool { return true }
func (*WebhookWorker) WithTicks() bool   { return true }

func (c *WebhookWorker) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.once, "once", false, "Take one pass and stop")
	flags.IntVar(&c.maxTime, "max-time", 3600, "`Seconds` to run before stopping")
}

func (c *WebhookWorker) Run(ctx context.Context, out *console.Console) error {
	ctx, stop := context.WithTimeout(ctx, time.Duration(max(1, c.maxTime))*time.Second)
	defer stop()
	report := func(error) { out.Error("Webhook worker pass failed; durable work will be retried.") }
	notify := func() {
		if err := signin.Notify(ctx, report); err != nil && ctx.Err() == nil {
			report(err)
		}
	}
	if c.once {
		notify()
	} else {
		told := make(chan struct{})
		defer func() { <-told }()
		go func() {
			defer close(told)
			for ctx.Err() == nil {
				notify()
				select {
				case <-ctx.Done():
				case <-time.After(time.Second):
				}
			}
		}()
	}
	var after int64
	for {
		last, err := integrations.WorkWebhooks(ctx, after, report)
		if err != nil && ctx.Err() == nil {
			report(err)
		}
		after = last
		if c.once {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
}
