package commands

import (
	"context"
	"flag"
	"fmt"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/support/build"
)

// Claim makes the Go application the owner of the database. Its options, lines and
// exit codes are the PHP application's `php artisan api:claim`
// (specs/041-laravel-go-api/contracts/build.md).
type Claim struct {
	status bool
	clear  bool
	wait   int
	by     string
}

func (*Claim) Name() string        { return "api:claim" }
func (*Claim) Description() string { return "Make the Go application the owner of this database" }

func (c *Claim) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.status, "status", false, "Print the claim and change nothing")
	flags.BoolVar(&c.clear, "clear", false, "Discard the other application's queued work, after listing it")
	flags.IntVar(&c.wait, "wait", 0, "How many `seconds` to wait for the other application's processes to stop")
	flags.StringVar(&c.by, "by", "", "Who or what is claiming, recorded with the claim")
}

func (c *Claim) Run(ctx context.Context, out *console.Console) error {
	if c.status {
		return c.printStatus(ctx, out)
	}

	deadline := time.Now().Add(time.Duration(max(0, c.wait)) * time.Second)
	var claim build.Result
	for {
		var err error
		if claim, err = build.Claim(ctx, c.clear, c.by); err != nil {
			return err
		}
		if claim.Outcome != build.Running || !time.Now().Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}

	for _, queued := range claim.Queued {
		out.Linef("  %s queue: %d job%s", queued.Queue, queued.Waiting, plural(queued.Waiting))
	}
	switch claim.Outcome {
	case build.Already:
		out.Info("already claimed by " + build.Implementation)
	case build.Claimed:
		if len(claim.Queued) > 0 {
			out.Warn("discarded the queued work above")
		}
		out.Info("claimed by " + build.Implementation + "; the previous owner was " + claim.Previous)
	case build.Running:
		for _, process := range claim.Processes {
			age := max(0, date.Now(ctx).Unix()-process.SeenAt)
			out.Linef("  %s, seen %d second%s ago", process.Name, age, plural(age))
		}
		out.Error(claim.Previous + " is still running on this database: stop the processes above, then claim again")
	case build.HasWork:
		out.Error(claim.Previous + " has unfinished queued work: let it finish, or discard it with --clear")
	}
	if !claim.Succeeded() {
		return console.Exit(1)
	}

	return nil
}

type claimRow struct {
	ClaimedAt *time.Time
	ClaimedBy *string
	Previous  *string
}

func (c *Claim) printStatus(ctx context.Context, out *console.Console) error {
	owner, err := build.Owner(ctx)
	if err != nil {
		return err
	}
	rows, err := db.Select[claimRow](ctx, "select claimed_at, claimed_by, previous from public.api_build where id = 1")
	if err != nil {
		return err
	}
	row := claimRow{}
	if len(rows) == 1 {
		row = rows[0]
	}
	claimedAt := "never"
	if row.ClaimedAt != nil {
		claimedAt = row.ClaimedAt.UTC().Format(time.RFC3339)
	}

	out.Line("owner: " + owner)
	out.Line("claimed at: " + claimedAt)
	out.Line("claimed by: " + orDash(row.ClaimedBy))
	out.Line("previous: " + orDash(row.Previous))
	out.Line("this application: " + build.Implementation)

	processes, err := build.OtherProcesses(ctx)
	if err != nil {
		return err
	}
	for _, process := range processes {
		out.Linef("running: %s, seen %d seconds ago", process.Name, max(0, date.Now(ctx).Unix()-process.SeenAt))
	}
	queued, err := build.OtherQueuedWork(ctx)
	if err != nil {
		return err
	}
	for _, q := range queued {
		out.Line(fmt.Sprintf("queued: %s, %d", q.Queue, q.Waiting))
	}

	return nil
}

func plural(count int64) string {
	if count == 1 {
		return ""
	}

	return "s"
}

func orDash(value *string) string {
	if value == nil || *value == "" {
		return "-"
	}

	return *value
}
