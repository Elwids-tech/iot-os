package adapters

import (
	"context"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// Pruned is what `adapters:prune` removed.
type Pruned struct{ Deliveries, Runs, Counts, Reports int64 }

// Prune is `adapters:prune` (PruneAdapterRecords): deliveries, poll runs and outcome
// counts are diagnostics, deliveries and runs kept 7 days, counts and the report ids
// that drop a report sent twice 8 (spec 020, FR-070 to FR-072).
func Prune(ctx context.Context) (Pruned, error) {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	var pruned Pruned
	for _, step := range []struct {
		into      *int64
		statement string
		days      int
	}{
		{&pruned.Deliveries, `delete from public.device_adapter_deliveries where received_at < ?`, 7},
		{&pruned.Runs, `delete from public.device_adapter_poll_runs where started_at < ?`, 7},
		{&pruned.Counts, `delete from public.device_adapter_outcome_counts where bucket < ?`, 8},
		{&pruned.Reports, `delete from public.device_adapter_reports where created_at < ?`, 8},
	} {
		result, err := db.Exec(ctx, step.statement, now.AddDate(0, 0, -step.days))
		if err != nil {
			return pruned, err
		}
		if *step.into, err = result.RowsAffected(); err != nil {
			return pruned, err
		}
	}

	return pruned, nil
}
