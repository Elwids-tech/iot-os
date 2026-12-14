package commands

import (
	"context"
	"flag"
	"fmt"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"

	"app/domain/billing"
)

// The billing tasks of the PHP application (App\Domain\Billing\Console), each with
// `--now` to run as of another time.

// billingTask is a billing command: its name, description and what it does as of a time.
type billingTask struct {
	name, description, nowUsage string
	run                         func(ctx context.Context, now time.Time) ([]string, error)
	now                         string
}

func (b *billingTask) Name() string        { return b.name }
func (b *billingTask) Description() string { return b.description }

func (b *billingTask) Flags(flags *flag.FlagSet) {
	flags.StringVar(&b.now, "now", "", b.nowUsage)
}

func (b *billingTask) Run(ctx context.Context, c *console.Console) error {
	at, err := asOf(ctx, b.now)
	if err != nil {
		return err
	}
	lines, err := b.run(ctx, at)
	for _, line := range lines {
		c.Info(line)
	}

	return err
}

// scheduled is the task the scheduler runs: the command as of the clock.
func (b *billingTask) scheduled(ctx context.Context) error {
	_, err := b.run(ctx, date.Now(ctx))

	return err
}

func PruneBilling() *billingTask {
	return &billingTask{
		name:        "billing:prune",
		description: "Delete billing email notices and data point buckets older than 13 months, Stripe event ids older than 30 days, and retention floors that ended",
		nowUsage:    "Prune as of this `time` instead of now",
		run: func(ctx context.Context, now time.Time) ([]string, error) {
			pruned, err := billing.Prune(ctx, now)
			if err != nil {
				return nil, err
			}

			return []string{fmt.Sprintf("Pruned %d billing notices, %d data point buckets, %d Stripe event ids and %d retention floors.",
				pruned.Notices, pruned.Buckets, pruned.Events, pruned.Floors)}, nil
		},
	}
}

func EndTrials() *billingTask {
	return &billingTask{
		name:        "billing:end-trials",
		description: "End trials that reached their end date, and remind owners 7 days and 1 day before a trial ends",
		nowUsage:    "Run as of this `time` instead of now",
		run: func(ctx context.Context, now time.Time) ([]string, error) {
			ended, reminded, err := billing.EndTrials(ctx, now)
			if err != nil {
				return nil, err
			}

			return []string{fmt.Sprintf("Ended %d trials and sent %d trial reminders.", ended, reminded)}, nil
		},
	}
}

func RecordDevicePeaks() *billingTask {
	return &billingTask{
		name:        "billing:device-peaks",
		description: "Record each billing account's active devices as at least this month's peak",
		nowUsage:    "Record as of this `time` instead of now",
		run: func(ctx context.Context, now time.Time) ([]string, error) {
			accounts, err := billing.RecordDevicePeaks(ctx, now)
			if err != nil {
				return nil, err
			}

			return []string{fmt.Sprintf("Recorded device peaks for %d billing accounts.", accounts)}, nil
		},
	}
}

func RetentionWarnings() *billingTask {
	return &billingTask{
		name:        "billing:retention-warnings",
		description: "Warn owners 7 days before a shortened telemetry retention takes effect",
		nowUsage:    "Warn as of this `time` instead of now",
		run: func(ctx context.Context, now time.Time) ([]string, error) {
			warned, err := billing.RetentionWarnings(ctx, now)
			if err != nil {
				return nil, err
			}

			return []string{fmt.Sprintf("Warned owners about %d retention reductions.", warned)}, nil
		},
	}
}

func DraftInvoices() *billingTask {
	return &billingTask{
		name:        "billing:draft-invoices",
		description: "Draft the invoices of ended months whose usage is final",
		nowUsage:    "Draft as of this `time` instead of now",
		run: func(ctx context.Context, now time.Time) ([]string, error) {
			var lines []string
			drafted, err := billing.DraftDue(ctx, now)
			for _, month := range drafted {
				lines = append(lines, fmt.Sprintf("Drafted %d invoices for %s.", month.Count, month.Month.Format("January 2006")))
			}
			if err != nil {
				return lines, err
			}
			waiting, err := billing.Waiting(ctx, now)
			for _, month := range waiting {
				lines = append(lines, fmt.Sprintf("Usage for %s is not final yet: %d accounts wait.", month.Month.Format("January 2006"), month.Count))
			}

			return lines, err
		},
	}
}

func PaymentReminders() *billingTask {
	return &billingTask{
		name:        "billing:payment-reminders",
		description: "Remind owners of unpaid invoices on their due date and 7 days after, charge saved cards again, and flag accounts past due",
		nowUsage:    "Run as of this `time` instead of now",
		run: func(ctx context.Context, now time.Time) ([]string, error) {
			done, err := billing.PaymentReminders(ctx, now)
			if err != nil {
				return nil, err
			}

			return []string{fmt.Sprintf("Sent %d payment reminders, queued %d card charges; %d billing accounts are past due.", done.Reminders, done.Charges, done.PastDue)}, nil
		},
	}
}
