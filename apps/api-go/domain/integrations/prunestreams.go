package integrations

import (
	"context"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// StreamKeepDays is how long a telemetry stream session's row is kept
// (StreamSessions::KEEP_DAYS): past it, it counts against no limit and interests no
// operator.
const StreamKeepDays = 30

// PruneStreamSessions is `integrations:prune-stream-sessions` (StreamSessions::prune):
// it deletes the sessions opened more than StreamKeepDays ago.
func PruneStreamSessions(ctx context.Context) (int64, error) {
	result, err := db.Exec(ctx, `delete from public.integration_stream_sessions where opened_at < ?`,
		date.Now(ctx).UTC().AddDate(0, 0, -StreamKeepDays))
	if err != nil {
		return 0, err
	}

	return result.RowsAffected()
}
