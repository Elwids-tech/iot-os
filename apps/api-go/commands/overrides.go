package commands

import (
	"context"
	"flag"
	"strconv"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"

	"app/domain/devices"
)

// ReleaseOverrides is the PHP application's `overrides:release`: the overrides whose
// duration ended are put back, once each (spec 040).
type ReleaseOverrides struct {
	wait int
}

func (*ReleaseOverrides) Name() string { return "overrides:release" }
func (*ReleaseOverrides) Description() string {
	return "Release the overrides whose duration ended, once each (spec 040)"
}

func (c *ReleaseOverrides) Flags(flags *flag.FlagSet) {
	flags.IntVar(&c.wait, "wait", 0, "`Seconds` to stay and release the overrides that fall due meanwhile")
}

func (c *ReleaseOverrides) Run(ctx context.Context, out *console.Console) error {
	sent, err := releaseOverrides(ctx, time.Duration(max(0, c.wait))*time.Second)
	if err != nil {
		return err
	}
	out.Info("Sent " + strconv.Itoa(sent) + " override releases.")

	return nil
}

// releaseOverrides releases what is due, then stays for the given time and releases
// each override at the second it falls due, not at the next run (spec 040 SC-006). One
// clock, the application's: an override's times are on it, and a frozen clock (tests)
// must not leave the run waiting for a time that never comes.
func releaseOverrides(ctx context.Context, wait time.Duration) (int, error) {
	sent, err := devices.ReleaseDueOverrides(ctx)
	if err != nil {
		return sent, err
	}
	until := date.Now(ctx).Add(wait)
	for {
		next, err := devices.NextDueOverride(ctx)
		if err != nil || next == nil || !next.Before(until) {
			return sent, err
		}
		pause := time.Until(next.Add(200 * time.Millisecond))
		if pause > 0 {
			select {
			case <-ctx.Done():
				return sent, nil
			case <-time.After(pause):
			}
		}
		if date.Now(ctx).Before(*next) {
			return sent, nil
		}
		more, err := devices.ReleaseDueOverrides(ctx)
		sent += more
		if err != nil {
			return sent, err
		}
	}
}

// releaseOverridesScheduled is the scheduled run, every minute, staying for most of it.
func releaseOverridesScheduled(ctx context.Context) error {
	_, err := releaseOverrides(ctx, 55*time.Second)

	return err
}
