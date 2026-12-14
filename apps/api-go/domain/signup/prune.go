package signup

import (
	"context"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// waitingDays and refusedDays are how long an unconfirmed and a refused sign-up stay
// (PruneSignUps, spec 035 FR-013, research R13).
const (
	waitingDays = 7
	refusedDays = 30
)

// Prune is `sign-ups:prune`: unconfirmed sign-ups go after 7 days and refused ones
// after 30. A completed one stays as the record of where an organization came from,
// without the password it no longer needs.
func Prune(ctx context.Context) (waiting, refused int64, err error) {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	for _, step := range []struct {
		into  *int64
		state string
		days  int
	}{{&waiting, Waiting, waitingDays}, {&refused, Refused, refusedDays}} {
		result, err := db.Exec(ctx, `delete from public.sign_ups where state = ? and created_at < ?`, step.state, now.AddDate(0, 0, -step.days))
		if err != nil {
			return waiting, refused, err
		}
		if *step.into, err = result.RowsAffected(); err != nil {
			return waiting, refused, err
		}
	}
	_, err = db.Exec(ctx, `update public.sign_ups set password = null, updated_at = ? where state = ? and password is not null`, now, Completed)

	return waiting, refused, err
}
