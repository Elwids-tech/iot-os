package reports

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/support/outbox"
)

const (
	// preparingFor is how long one run of the task prepares reports. The next goes on.
	preparingFor = 40 * time.Second
	// remindAfter is how long a scheduled draft waits before its owner is reminded.
	remindAfter = 3 * 24 * time.Hour
)

// bySchedule is the origin of what a schedule prepared, in the activity log.
var bySchedule = "schedule"

// PrepareDue is `reports:prepare`, every minute: it prepares the reports whose day and time have
// come, the longest due first, and reminds of drafts that wait. Each period is a transaction that
// moves the schedule on together with making the draft, so neither a second scheduler nor a restart
// prepares it twice or leaves it out. The figures are read by the reports worker.
func PrepareDue(ctx context.Context) (prepared int, err error) {
	var failed []int64
	var failures []error
	for began := time.Now(); time.Since(began) < preparingFor; {
		id, made, err := prepareNext(ctx, failed)
		if err != nil {
			if id == 0 {
				return prepared, errors.Join(append(failures, err)...)
			}
			// The others are prepared all the same, and this one is tried again in a minute.
			failed, failures = append(failed, id), append(failures, fmt.Errorf("report %d: %w", id, err))

			continue
		}
		if id == 0 {
			break
		}
		if made {
			prepared++
		}
	}

	return prepared, errors.Join(append(failures, remind(ctx))...)
}

// prepareNext takes one report that is due through one period, and is its id, 0 when none is.
func prepareNext(ctx context.Context, but []int64) (id int64, made bool, err error) {
	err = db.Transaction(ctx, func(ctx context.Context) error {
		// The report is what everybody who changes it or its schedule locks. One that somebody is
		// saving is taken in the next run.
		due, err := db.Select[int64](ctx, `select r.id from public.reports r join public.report_schedules s on s.report_id = r.id
			join public.organizations o on o.id = r.organization_id and o.deleted_at is null
			where s.paused_reason is null and s.next_run_at <= ? and r.id <> all(?)
			order by s.next_run_at, r.id limit 1 for update of r skip locked`, date.Now(ctx).UTC(), append([]int64{}, but...))
		if err != nil || len(due) == 0 {
			return err
		}
		id = due[0]
		held, err := lockedReport(ctx, id)
		if err != nil {
			return err
		}
		rows, err := schedulesOf(ctx, id)
		if err != nil {
			return err
		}
		made, err = held.prepareDue(ctx, rows[id])

		return err
	})

	return id, made, err
}

// prepareDue prepares the schedule's period and moves the schedule to the one after it.
func (h *heldReport) prepareDue(ctx context.Context, row *scheduleRow) (bool, error) {
	in, err := h.owner(ctx, row)
	if err != nil {
		return false, err
	}
	if in == nil {
		return false, h.pause(ctx, pausedByOwner)
	}
	when, err := row.timing()
	if err != nil {
		return false, err
	}
	// The devices can have moved to another zone since the schedule was saved.
	name, err := zoneOf(ctx, in.OrganizationID, h.definition)
	if err != nil {
		return false, err
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		return false, err
	}
	period := row.next()
	if at, _ := when.runsAt(period, zone); at.After(date.Now(ctx)) {
		return false, h.moveTo(ctx, period, at, name)
	}
	made := false
	next := when.next(period, h.definition.Period.Unit)
	at, _ := when.runsAt(next, zone)
	// After an interruption readers get the latest period only.
	missed := row.Automatic && !at.After(date.Now(ctx))
	switch one := editionOver(h.editions, period); {
	case one == nil && h.drafts() >= maxDrafts:
		return false, h.pause(ctx, pausedByDrafts)
	case one == nil:
		texts := Texts{}
		// What is sent by itself has no text of a person.
		if !row.Automatic || missed {
			if texts, err = editionBefore(h.editions, period).carried(h.definition); err != nil {
				return false, err
			}
		}
		id, err := h.begin(ctx, in, period, name, 1, texts, &bySchedule)
		if err != nil {
			return false, err
		}
		if missed {
			err = markPrepared(ctx, id, heldEarlier, laterIsSent)
		} else {
			err = markPrepared(ctx, id, "", "")
		}
		if err != nil {
			return false, err
		}
		made = true
	case one.State == draft:
		// Somebody began it before the period was over: its figures are read to the end now.
		if err := calculate(ctx, in, h.definition, one.ID, true); err != nil {
			return false, err
		}
		if row.Automatic {
			err = markPrepared(ctx, one.ID, heldDraft, draftWasThere)
		} else {
			err = markPrepared(ctx, one.ID, "", "")
		}
		if err != nil {
			return false, err
		}
		made = true
	}

	return made, h.moveTo(ctx, next, at, name)
}

// markPrepared notes that a schedule prepared the draft, and why it is not sent by itself, if so.
func markPrepared(ctx context.Context, edition int64, reason, message string) error {
	_, err := db.Exec(ctx, `update public.report_editions set prepared_by_schedule = true, held_reason = nullif(?, ''), held_message = nullif(?, '') where id = ?`, reason, message, edition)

	return err
}

func (h *heldReport) moveTo(ctx context.Context, period span, at time.Time, zone string) error {
	_, err := db.Exec(ctx, `update public.report_schedules set next_starts_on = ?::date, next_ends_on = ?::date, next_run_at = ?, timezone = ? where report_id = ?`,
		period.first.Format(day), period.last.Format(day), at, zone, h.ID)

	return err
}

// owner is the person the report is prepared as, null when they may not have that done any more.
func (h *heldReport) owner(ctx context.Context, row *scheduleRow) (*access.Context, error) {
	if row.OwnerID == nil {
		return nil, nil
	}
	in, err := personIn(ctx, *row.OwnerID, h.OrganizationID)
	if err != nil || in == nil {
		return nil, err
	}
	if can, err := abilitiesOf(ctx, in, &h.reportRow); err != nil || !can.Schedule {
		return nil, err
	}

	return in, nil
}

// pause stops the schedule until somebody saves it again, and says so by email.
func (h *heldReport) pause(ctx context.Context, reason string) error {
	if _, err := db.Exec(ctx, `update public.report_schedules set paused_reason = ? where report_id = ?`, reason, h.ID); err != nil {
		return err
	}

	return outbox.Dispatch(ctx, Tell{Report: h.ID, What: tellPaused})
}

// remind asks once more for the scheduled drafts that have waited for three days. All that wait in
// a report are in one message, so a daily report does not send one every day.
func remind(ctx context.Context) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		reports, err := db.Select[int64](ctx, `with old as (
				select distinct e.report_id from public.report_editions e join public.report_schedules s on s.report_id = e.report_id and s.paused_reason is null
				 where e.state = 'draft' and e.prepared_by_schedule and e.reminded_at is null and e.told_at <= ?)
			update public.report_editions e set reminded_at = ? from old
			 where e.report_id = old.report_id and e.state = 'draft' and e.prepared_by_schedule and e.told_at is not null
			returning e.report_id`, now.Add(-remindAfter), now)
		if err != nil {
			return err
		}
		slices.Sort(reports)
		for _, id := range slices.Compact(reports) {
			if err := outbox.Dispatch(ctx, Tell{Report: id, What: tellReminder}); err != nil {
				return err
			}
		}

		return nil
	})
}
