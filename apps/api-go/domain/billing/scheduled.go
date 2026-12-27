package billing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/str"

	"app/domain/administration"
	"app/domain/audit"
	"app/domain/organizations"
)

// The billing tasks the scheduler runs (spec 029; the PHP application's
// App\Domain\Billing\Console commands). Each takes the time it runs as of: `--now`, or
// the clock.

// How long billing:prune keeps what it prunes (PruneBilling).
const (
	noticeMonths       = 13
	bucketMonths       = 13
	providerEventDays  = 30
	paymentFollowUpDay = 30
)

// ForEach does a scheduled run's work for each of its items, named by `of`. One that fails
// is logged and fails the run, and the others are done all the same; what was done is
// recorded as it is done, so the next run finds only what is left. A run that is stopped
// ends there.
func ForEach[T any](ctx context.Context, items []T, of func(T) string, do func(T) error) error {
	var failed []error
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failed, err)...)
		}
		if err := do(item); err != nil {
			slog.ErrorContext(ctx, "a scheduled run failed for one of its items and goes on with the others", "of", of(item), "error", err)
			failed = append(failed, fmt.Errorf("%s: %w", of(item), err))
		}
	}

	return errors.Join(failed...)
}

func ofAccount(id int64) string { return fmt.Sprintf("billing account %d", id) }

// Pruned is what billing:prune deleted.
type Pruned struct{ Notices, Buckets, Events, Floors int64 }

// Prune is `billing:prune`: email notices and data point buckets older than 13 months,
// Stripe event ids older than 30 days and retention floors that ended.
func Prune(ctx context.Context, now time.Time) (Pruned, error) {
	var pruned Pruned
	before := date.AddMonths(now, -noticeMonths)
	for {
		batch, err := deleted(ctx, `delete from public.billing_notices where id in (select id from public.billing_notices where sent_at < ? order by id limit 1000)`, before)
		if err != nil {
			return pruned, err
		}
		pruned.Notices += batch
		if batch < 1000 {
			break
		}
	}
	// A daily run finds one day of hours per organization.
	var err error
	if pruned.Buckets, err = deleted(ctx, `delete from public.billing_data_point_buckets where hour < ?`, date.AddMonths(now, -bucketMonths)); err != nil {
		return pruned, err
	}
	if pruned.Floors, err = deleted(ctx, `delete from public.telemetry_retention_floors where until <= ?`, now); err != nil {
		return pruned, err
	}
	pruned.Events, err = deleted(ctx, `delete from public.billing_provider_events where received_at < ?`, now.AddDate(0, 0, -providerEventDays))

	return pruned, err
}

func deleted(ctx context.Context, query string, args ...any) (int64, error) {
	result, err := db.Exec(ctx, query, args...)
	if err != nil {
		return 0, err
	}

	return result.RowsAffected()
}

// RecordDevicePeaks is DeviceLimit::recordPeaks (`billing:device-peaks`): every
// account's devices holding a place, as at least this month's peak. It answers how many
// accounts it recorded.
func RecordDevicePeaks(ctx context.Context, now time.Time) (int, error) {
	type held struct {
		Account int64
		Places  int64
	}
	rows, err := db.Select[held](ctx, `select organizations.billing_account_id as account, count(*) as places from public.devices
		join public.organizations on organizations.id = devices.organization_id
		where organizations.deleted_at is null and devices.limit_place_at is not null
		group by organizations.billing_account_id`)
	if err != nil {
		return 0, err
	}
	month := dateText(monthStart(now))
	recorded := 0
	err = ForEach(ctx, rows, func(row held) string { return ofAccount(row.Account) }, func(row held) error {
		if _, err := db.Exec(ctx, `insert into public.billing_device_peaks (billing_account_id, month, peak) values (?, ?::date, ?)
			on conflict (billing_account_id, month) do update set peak = case when excluded.peak > billing_device_peaks.peak then excluded.peak else billing_device_peaks.peak end`,
			row.Account, month, row.Places); err != nil {
			return err
		}
		recorded++

		return nil
	})

	return recorded, err
}

// MonthCount is how many invoices a month has drafted, or how many accounts wait for it.
type MonthCount struct {
	Month time.Time
	Count int
}

// endedMonths is InvoiceDrafter::endedMonths: each ended UTC month since the first plan
// assignment began, oldest first.
func endedMonths(ctx context.Context, now time.Time) ([]time.Time, error) {
	first, err := db.SelectOne[*time.Time](ctx, `select min(started_at) from public.billing_plan_assignments`)
	if err != nil || first == nil {
		return nil, err
	}
	var months []time.Time
	current := monthStart(now)
	for month := monthStart(*first); month.Before(current); month = month.AddDate(0, 1, 0) {
		months = append(months, month)
	}

	return months, nil
}

// dueAccounts is InvoiceDrafter::dueAccounts: accounts that had a plan during a month
// and have no invoice for it, by name.
func dueAccounts(ctx context.Context, month time.Time) ([]int64, error) {
	return db.Select[int64](ctx, `select account.id from public.billing_accounts account
		where account.deleted_at is null
			and exists (select 1 from public.billing_plan_assignments assignment where assignment.billing_account_id = account.id
				and assignment.started_at < ? and (assignment.ended_at is null or assignment.ended_at > ?))
			and not exists (select 1 from public.billing_invoices invoice where invoice.billing_account_id = account.id and invoice.month::date = ?::date)
		order by account.name`, month.AddDate(0, 1, 0), month, dateText(month))
}

// DraftDue is InvoiceDrafter::draftDue (`billing:draft-invoices`): for each ended month
// whose usage is final, every account due an invoice is drafted. It answers how many,
// by month.
func DraftDue(ctx context.Context, now time.Time) ([]MonthCount, error) {
	months, err := endedMonths(ctx, now)
	if err != nil {
		return nil, err
	}
	var drafted []MonthCount
	var failed error
	for _, month := range months {
		// Usage is reported in order, so no later month is final either.
		final, err := usageFinal(ctx, month)
		if err != nil {
			return drafted, errors.Join(failed, err)
		}
		if !final {
			break
		}
		accounts, err := dueAccounts(ctx, month)
		if err != nil {
			return drafted, errors.Join(failed, err)
		}
		failed = errors.Join(failed, ForEach(ctx, accounts, ofAccount, func(account int64) error {
			if err := draftScheduled(ctx, account, month); err != nil {
				return err
			}
			if len(drafted) == 0 || !drafted[len(drafted)-1].Month.Equal(month) {
				drafted = append(drafted, MonthCount{Month: month})
			}
			drafted[len(drafted)-1].Count++

			return nil
		}))
	}

	return drafted, failed
}

// draftScheduled is InvoiceDrafter::draft without an actor or a note: the daily run
// drafts a month whose usage is final.
func draftScheduled(ctx context.Context, account int64, month time.Time) error {
	if err := endOverdueTrial(ctx, account); err != nil {
		return err
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		rows, err := db.Select[accountRow](ctx, `select `+accountColumns+` from public.billing_accounts account where account.id = ? for update`, account)
		if err != nil || len(rows) == 0 {
			return err
		}
		locked := rows[0]
		final, err := usageFinal(ctx, month)
		if err != nil {
			return err
		}
		now := laravelNow(ctx)
		id, err := db.SelectOne[int64](ctx, `insert into public.billing_invoices (uuid, billing_account_id, month, status, usage_incomplete, draft_note,
				currency, payment_status, drafted_by, drafted_at, created_at, updated_at)
			values (?, ?, ?::date, 'draft', ?, null, ?, 'pending', null, ?, ?, ?) returning id`,
			str.UUID(), locked.ID, dateText(month), !final, config(ctx).Currency, now, now, now)
		if err != nil {
			return err
		}
		if err := fillDraft(ctx, id, locked.ID, month); err != nil {
			return err
		}
		invoice, err := reloaded(ctx, id)
		if err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_invoice.drafted", Subject: invoiceSubject(invoice),
			Details: map[string]any{"billing_account_uuid": locked.UUID, "month": dateText(month), "usage_incomplete": !final, "note": nil}})
	})
}

// Waiting is InvoiceDrafter::waiting for every ended month: how many accounts each
// month's invoices wait for while its usage is not final, oldest month first.
func Waiting(ctx context.Context, now time.Time) ([]MonthCount, error) {
	months, err := endedMonths(ctx, now)
	if err != nil {
		return nil, err
	}
	var waiting []MonthCount
	for _, month := range months {
		if month.AddDate(0, 1, 0).After(now) {
			continue
		}
		final, err := usageFinal(ctx, month)
		if err != nil {
			return waiting, err
		}
		if final {
			continue
		}
		accounts, err := dueAccounts(ctx, month)
		if err != nil {
			return waiting, err
		}
		if len(accounts) > 0 {
			waiting = append(waiting, MonthCount{Month: month, Count: len(accounts)})
		}
	}

	return waiting, nil
}

// EndTrials is `billing:end-trials`: trials that reached their end date end
// (Trials::endDue), and owners hear 7 days and 1 day before a trial ends. It answers
// how many ended and how many reminders went out.
func EndTrials(ctx context.Context, now time.Time) (int, int, error) {
	due, err := db.Select[int64](ctx, `select assignment.billing_account_id from public.billing_plan_assignments assignment
		join public.billing_accounts account on account.id = assignment.billing_account_id and account.deleted_at is null
		where assignment.ended_at is null and assignment.kind = 'trial' and assignment.trial_ends_at is not null and assignment.trial_ends_at <= ?
		order by assignment.id`, now)
	if err != nil {
		return 0, 0, err
	}
	ended := 0
	failed := ForEach(ctx, due, ofAccount, func(account int64) error {
		done, err := endIfDue(ctx, account, now)
		if done && err == nil {
			ended++
		}

		return err
	})

	type ending struct {
		Account     int64
		AccountUUID string
		AccountName string
		PlanName    string
		TrialEnds   time.Time
	}
	trials, err := db.Select[ending](ctx, `select account.id as account, account.uuid::text as account_uuid, account.name as account_name, plan.name as plan_name,
			assignment.trial_ends_at as trial_ends
		from public.billing_plan_assignments assignment
		join public.billing_accounts account on account.id = assignment.billing_account_id and account.deleted_at is null
		join public.billing_plans plan on plan.id = assignment.billing_plan_id
		where assignment.ended_at is null and assignment.kind = 'trial' and assignment.trial_ends_at is not null
			and assignment.trial_ends_at > ? and assignment.trial_ends_at <= ?
		order by assignment.id`, now, now.AddDate(0, 0, 7))
	if err != nil {
		return ended, 0, errors.Join(failed, err)
	}
	reminded := 0
	err = ForEach(ctx, trials, func(trial ending) string { return ofAccount(trial.Account) }, func(trial ending) error {
		step := "7d"
		if !trial.TrialEnds.After(now.AddDate(0, 0, 1)) {
			step = "1d"
		}
		card, err := cardText(ctx, trial.Account)
		if err != nil {
			return err
		}
		// By account and end date: a trial moved to another plan keeps its reminders.
		key := fmt.Sprintf("trial:%s:%s:%s", trial.AccountUUID, dateText(trial.TrialEnds.UTC()), step)
		sent, err := sendNotice(ctx, trial.Account, "trial_reminder", key, BillingMail{Kind: "trial_reminder", AccountUUID: trial.AccountUUID,
			AccountName: trial.AccountName, Plan: trial.PlanName, LastDay: lastDay(trial.TrialEnds), Card: card, Payments: config(ctx).PaymentsEnabled()})
		if sent && err == nil {
			reminded++
		}

		return err
	})

	return ended, reminded, errors.Join(failed, err)
}

// endIfDue is Trials::endIfDue: the account's trial ends from its end once that has
// passed, but never later than now.
func endIfDue(ctx context.Context, account int64, asOf time.Time) (bool, error) {
	done := false
	err := db.Transaction(ctx, func(ctx context.Context) error {
		// Changed since it was read: converted, ended or extended meanwhile.
		open, err := currentAssignment(ctx, account)
		if err != nil || open == nil || open.Kind != "trial" || open.TrialEnds == nil || open.TrialEnds.After(asOf) {
			return err
		}
		rows, err := db.Select[accountRow](ctx, `select `+accountColumns+` from public.billing_accounts account where account.id = ?`, account)
		if err != nil || len(rows) == 0 {
			return err
		}
		at := *open.TrialEnds
		if now := date.Now(ctx); now.Before(at) {
			at = now
		}
		done = true

		return finishTrial(ctx, &rows[0], open, "trial_reached_end", nil, at)
	})

	return done, err
}

// EndTrialIfDue is Trials::endIfDue for the usage counts: overage counted between a
// trial's end and the hourly run is priced on what follows the trial.
func EndTrialIfDue(ctx context.Context, account int64, asOf time.Time) (bool, error) {
	return endIfDue(ctx, account, asOf)
}

// RetentionWarnings is `billing:retention-warnings`: owners hear 7 days before a
// shortened telemetry retention takes effect, once per organization and day. It
// answers how many warnings went out.
func RetentionWarnings(ctx context.Context, now time.Time) (int, error) {
	type reduction struct {
		ID           int64
		Organization int64
		Until        time.Time
	}
	floors, err := db.Select[reduction](ctx, `select id, organization_id as organization, until from public.telemetry_retention_floors
		where warned_at is null and until > ? and until <= ? order by id`, now, now.AddDate(0, 0, 7))
	if err != nil {
		return 0, err
	}
	warned := 0
	err = ForEach(ctx, floors, func(floor reduction) string { return fmt.Sprintf("organization %d", floor.Organization) }, func(floor reduction) error {
		sent, err := warnFloor(ctx, floor.Organization, floor.Until)
		if err != nil {
			return err
		}
		if sent {
			warned++
		}
		_, err = db.Exec(ctx, `update public.telemetry_retention_floors set warned_at = ? where id = ?`, now, floor.ID)

		return err
	})

	return warned, err
}

// warnFloor is one floor of RetentionWarnings: from the period kept before the day's
// first step to the one after its last, so two reductions minutes apart are one change.
func warnFloor(ctx context.Context, organization int64, until time.Time) (bool, error) {
	found, err := organizations.ByID(ctx, organization)
	if err != nil || found == nil || found.BillingAccountID == nil {
		return false, err
	}
	accounts, err := db.Select[struct {
		UUID string
		Name string
	}](ctx, `select uuid::text as uuid, name from public.billing_accounts where id = ? and deleted_at is null`, *found.BillingAccountID)
	if err != nil || len(accounts) == 0 {
		return false, err
	}
	effective, err := administration.EffectiveRetentionOf(ctx, organization)
	if err != nil || effective.PendingReduction == nil {
		return false, err
	}
	steps := effective.PendingReduction.Steps
	day := dateText(until.UTC())
	first, last := -1, -1
	for i, step := range steps {
		if strings.HasPrefix(step.From, day) {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return false, nil
	}
	from := effective.CleanupDays
	if first > 0 {
		from = steps[first-1].Days
	}

	return sendNotice(ctx, *found.BillingAccountID, "retention_warning", found.UUID+":"+day, BillingMail{
		Kind: "retention_reduced", AccountUUID: accounts[0].UUID, AccountName: accounts[0].Name, Organization: found.Name,
		FromDays: from, ToDays: steps[last].Days, DeletionFrom: steps[first].From, Reminder: true,
	})
}

// Reminded is what billing:payment-reminders did.
type Reminded struct{ Reminders, Charges, PastDue int }

// PaymentReminders is `billing:payment-reminders`: owners hear on an unpaid invoice's
// due date and 7 days after, saved cards are charged again, and accounts with an
// overdue invoice are flagged past due. Each charge is queued (ChargeInvoice), attempt 2
// on the due date and 3 seven days after, unless one as late was already made.
func PaymentReminders(ctx context.Context, now time.Time) (Reminded, error) {
	var done Reminded
	today := dateText(now.UTC())
	invoices, err := db.Select[invoiceRow](ctx, `select `+invoiceColumns+invoiceFrom+`
		where invoice.status = 'issued' and invoice.payment_status in ('pending', 'failed') and invoice.due_at is not null
			and invoice.due_at::date <= ?::date and invoice.due_at::date >= ?::date
		order by invoice.id`, today, dateText(now.UTC().AddDate(0, 0, -paymentFollowUpDay)))
	if err != nil {
		return done, err
	}
	failed := ForEach(ctx, invoices, func(invoice invoiceRow) string { return ofAccount(invoice.AccountID) }, func(invoice invoiceRow) error {
		// Nothing to ask for while Stripe has not answered a payment; the step goes out later if it fails.
		if invoice.Outstanding <= 0 || invoice.Processing {
			return nil
		}
		step, attempt := "due", 2
		if dateText(invoice.DueAt.UTC().AddDate(0, 0, 7)) <= today {
			step, attempt = "due+7", 3
		}
		dueAt := invoice.DueAt.UTC().Format("2 January 2006")
		sent, err := sendNotice(ctx, invoice.AccountID, "payment_reminder", "invoice:"+invoice.UUID+":"+step, BillingMail{
			Kind: "payment_reminder", AccountUUID: invoice.AccountUUID, AccountName: invoice.AccountName, InvoiceUUID: invoice.UUID,
			InvoiceNumber: textOrEmpty(invoice.Number), Currency: invoice.Currency, Amount: invoice.Outstanding, DueAt: dueAt,
		})
		if err != nil {
			return err
		}
		if sent {
			done.Reminders++
		}
		if !config(ctx).PaymentsEnabled() {
			return nil
		}
		tried, err := db.SelectOne[bool](ctx, `select (select pm_type from public.billing_accounts where id = ?) is null
			or exists (select 1 from public.billing_payments where invoice_id = ? and attempt >= ?)`, invoice.AccountID, invoice.ID, attempt)
		if err != nil || tried {
			return err
		}
		if _, err := queue.Dispatch(ctx, ChargeInvoice{Invoice: invoice.ID, Attempt: attempt}); err != nil {
			return err
		}
		done.Charges++

		return nil
	})

	accounts, err := db.Select[int64](ctx, `select account.id from public.billing_accounts account where account.deleted_at is null
		and (account.past_due_since is not null or exists (select 1 from public.billing_invoices invoice where invoice.billing_account_id = account.id
			and invoice.status = 'issued' and invoice.payment_status in ('pending', 'failed') and invoice.due_at < ?))
		order by account.id`, now)
	if err != nil {
		return done, errors.Join(failed, err)
	}
	err = ForEach(ctx, accounts, ofAccount, func(account int64) error {
		if err := refreshPastDueAt(ctx, account, now); err != nil {
			return err
		}
		flagged, err := db.SelectOne[bool](ctx, `select past_due_since is not null from public.billing_accounts where id = ?`, account)
		if flagged {
			done.PastDue++
		}

		return err
	})

	return done, errors.Join(failed, err)
}
