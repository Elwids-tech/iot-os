package authentication

import (
	"context"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// keptPruneDays is how long a kept sign-in stays after it ended or expired
// (PruneKeptSignIns::DAYS, spec 033).
const keptPruneDays = 30

// PruneKeptSignIns is `auth:prune-kept-sign-ins`: it deletes the kept sign-ins that
// ended or expired more than 30 days ago, a thousand at a time.
func PruneKeptSignIns(ctx context.Context) (int64, error) {
	cutoff := date.Now(ctx).UTC().AddDate(0, 0, -keptPruneDays)
	var deleted int64
	for {
		result, err := db.Exec(ctx, `delete from public.kept_sign_ins where id in (
			select id from public.kept_sign_ins where ended_at < ? or expires_at < ? limit 1000)`, cutoff, cutoff)
		if err != nil {
			return deleted, err
		}
		batch, err := result.RowsAffected()
		if err != nil {
			return deleted, err
		}
		deleted += batch
		if batch < 1000 {
			return deleted, nil
		}
	}
}
