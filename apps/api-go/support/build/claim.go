package build

import (
	"context"

	"go.laravel.com/db"
)

// Outcome is how a claim ended.
type Outcome string

const (
	Claimed Outcome = "claimed"
	Already Outcome = "already"
	Running Outcome = "running"
	HasWork Outcome = "queued"
)

// Result is what one attempt to claim the database found.
type Result struct {
	Outcome   Outcome
	Previous  string
	Processes []Process
	Queued    []Queued
}

func (r Result) Succeeded() bool { return r.Outcome == Claimed || r.Outcome == Already }

// Claim makes the Go application the owner, in one transaction with the checks.
//
// It is refused while the PHP application has a process with a fresh heartbeat or
// unfinished queued work; clear discards that work instead. A successful change of
// owner deletes the PHP application's database sessions, so everyone signs in again
// (FR-017).
func Claim(ctx context.Context, clear bool, by string) (Result, error) {
	var result Result
	err := db.Transaction(ctx, func(ctx context.Context) error {
		owners, err := db.Select[string](ctx, "select implementation from public.api_build where id = 1 for update")
		if err != nil {
			return err
		}
		result = Result{Previous: Other}
		if len(owners) == 1 {
			result.Previous = owners[0]
		}
		if result.Previous == Implementation {
			result.Outcome = Already

			return nil
		}

		if result.Processes, err = OtherProcesses(ctx); err != nil {
			return err
		}
		if len(result.Processes) > 0 {
			result.Outcome = Running

			return nil
		}

		if result.Queued, err = OtherQueuedWork(ctx); err != nil {
			return err
		}
		if len(result.Queued) > 0 && !clear {
			result.Outcome = HasWork

			return nil
		}
		if len(result.Queued) > 0 {
			if _, err := db.Exec(ctx, "delete from public.jobs"); err != nil {
				return err
			}
		}

		if exists, err := tableExists(ctx, "public.sessions"); err != nil {
			return err
		} else if exists {
			if _, err := db.Exec(ctx, "delete from public.sessions"); err != nil {
				return err
			}
		}

		var claimedBy any
		if by != "" {
			claimedBy = by
		}
		_, err = db.Exec(ctx,
			`insert into public.api_build (id, implementation, claimed_at, claimed_by, previous)
			 values (1, ?, now(), ?, ?)
			 on conflict (id) do update set implementation = excluded.implementation,
			   claimed_at = excluded.claimed_at, claimed_by = excluded.claimed_by, previous = excluded.previous`,
			Implementation, claimedBy, result.Previous)
		result.Outcome = Claimed

		return err
	})

	return result, err
}
