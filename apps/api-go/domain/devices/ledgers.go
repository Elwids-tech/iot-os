package devices

import (
	"context"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// ledgerKeepDays is how long a published outbox row and an inbox entry are kept
// (RuntimeLedgers::KEEP_DAYS): longer than the runtime's 7-day stream retention, so a
// redelivered event is still recognised as a duplicate.
const ledgerKeepDays = 8

// ledgerBatch is the most rows one statement removes.
const ledgerBatch = 10000

// PruneLedgers is `devices:prune-ledgers` (RuntimeLedgers::prune): it removes the
// published outbox rows and inbox entries that no longer protect against redelivery,
// in batches. An outbox row that is not published is never removed.
func PruneLedgers(ctx context.Context) error {
	_, _, err := pruneLedgers(ctx)

	return err
}

// PruneLedgerRows is PruneLedgers with what it removed, for `devices:prune-ledgers`.
func PruneLedgerRows(ctx context.Context) (outbox, inbox int64, err error) { return pruneLedgers(ctx) }

func pruneLedgers(ctx context.Context) (outbox, inbox int64, err error) {
	cutoff := date.Now(ctx).UTC().AddDate(0, 0, -ledgerKeepDays)
	if outbox, err = deleteInBatches(ctx, `delete from public.device_outbox where id in (
		select id from public.device_outbox where published_at < ? limit ?)`, cutoff); err != nil {
		return outbox, 0, err
	}
	inbox, err = deleteInBatches(ctx, `delete from public.device_inbox where uuid in (
		select uuid from public.device_inbox where received_at < ? limit ?)`, cutoff)

	return outbox, inbox, err
}

func deleteInBatches(ctx context.Context, statement string, cutoff any) (int64, error) {
	var deleted int64
	for {
		result, err := db.Exec(ctx, statement, cutoff, ledgerBatch)
		if err != nil {
			return deleted, err
		}
		batch, err := result.RowsAffected()
		if err != nil {
			return deleted, err
		}
		deleted += batch
		if batch < ledgerBatch {
			return deleted, nil
		}
	}
}
