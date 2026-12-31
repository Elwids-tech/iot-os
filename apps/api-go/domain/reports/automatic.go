package reports

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"

	"app/domain/access"
	"app/domain/devices"
	"app/support/outbox"
)

// A report that is sent without review (FR-043, ADR-082). It is decided when the figures of a
// scheduled draft are read. The edition holds only what the platform calculated and wrote, and it is
// issued by the same function as a person's, with no warning accepted. Anything that would stop or
// warn a person, and four things of its own, leave it a draft with the reason.

// Why an automatic edition waits, besides what refuses or warns when a person issues.
const (
	heldLowCoverage = "low_coverage"
	heldChangedByAI = "changed_by_ai"
	heldDraft       = "draft_existed"
	heldEarlier     = "earlier_period"
	heldFailed      = "not_issued"
	heldUnseen      = "no_person_issued"
)

const (
	draftWasThere   = "There was a draft for this period already, or somebody wrote in it."
	laterIsSent     = "Preparing was interrupted, and only the latest period is sent by itself."
	couldNotBeSent  = "It could not be issued by itself."
	nobodyHasSeen   = "The report has no edition left that a person issued."
	changedByAnAI   = "An AI changed the report since a person last issued it."
	needsAnIssued   = "Issue an edition yourself first, so that somebody has seen what readers will get."
	issuedByItself  = "This edition was issued automatically, without review, on the schedule of "
	markIssuedAlone = "issued_automatically"
)

// SendItself is the job that decides for one scheduled draft whose figures are read.
type SendItself struct {
	Edition int64 `json:"edition"`
}

func (SendItself) JobOptions() queue.Options {
	return queue.Options{Queue: "reports", Tries: 3, Backoff: []time.Duration{10 * time.Second, time.Minute}, Timeout: 60 * time.Second}
}

// Handle writes the answer to the draft, in the transaction that queues the emails or the notice.
// So a job that runs twice neither sends nor tells twice.
func (j SendItself) Handle(ctx context.Context) error {
	wrote, uuid := false, ""
	err := db.Transaction(ctx, func(ctx context.Context) error {
		held, one, row, err := j.waiting(ctx)
		if err != nil {
			return err
		}
		if one == nil {
			return j.toldOf(ctx)
		}
		uuid = one.UUID
		if !row.Automatic || row.PausedReason != nil {
			// Whoever scheduled it chose to review it meanwhile.
			if err := held.carryActions(ctx, one); err != nil {
				return err
			}

			return outbox.Dispatch(ctx, Tell{Report: held.ID, What: tellReady})
		}
		in, err := held.owner(ctx, row)
		if err != nil {
			return err
		}
		if in == nil {
			if err := held.hold(ctx, one, "owner", "The person it was prepared for may no longer have it prepared."); err != nil {
				return err
			}

			return held.pause(ctx, pausedByOwner)
		}
		reason, err := held.reasonToWait(ctx, in, one)
		if err != nil {
			return err
		}
		if reason != nil && reason.Code == "calculating" {
			// Somebody refreshed the figures: the end of that calculation asks again.
			return nil
		}
		if reason != nil {
			if err := held.hold(ctx, one, reason.Code, reason.Message); err != nil {
				return err
			}

			return outbox.Dispatch(ctx, Tell{Report: held.ID, What: tellReady})
		}
		if err := issue(ctx, in, held.ID, one.ID, held.Revision, *one.CalculationID, []string{"empty_page"}, &bySchedule, &wrote); err != nil {
			return err
		}
		if _, err = deliver(ctx, in, &held.reportRow, one, &bySchedule); err != nil {
			return err
		}

		// Drafts of earlier periods can wait for this one before their owner is told.
		return outbox.Dispatch(ctx, Tell{Report: held.ID, What: tellReady})
	})
	if err != nil && wrote {
		removeFiles(context.WithoutCancel(ctx), uuid)
	}

	return err
}

// Failed leaves the draft to a person when it could not be issued.
func (j SendItself) Failed(ctx context.Context, _ error) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		held, one, _, err := j.waiting(ctx)
		if err != nil || one == nil {
			return err
		}
		if err := held.hold(ctx, one, heldFailed, couldNotBeSent); err != nil {
			return err
		}

		return outbox.Dispatch(ctx, Tell{Report: held.ID, What: tellReady})
	})
}

// toldOf has the owner told of a draft that was left to a person before this job looked at it.
func (j SendItself) toldOf(ctx context.Context) error {
	reports, err := db.Select[int64](ctx, `select report_id from public.report_editions where id = ? and state = 'draft' and prepared_by_schedule and held_reason is not null and told_at is null`, j.Edition)
	if err != nil || len(reports) == 0 {
		return err
	}

	return outbox.Dispatch(ctx, Tell{Report: reports[0], What: tellReady})
}

// waiting is the draft with its report and schedule, held for the transaction. The draft is null
// once it was decided.
func (j SendItself) waiting(ctx context.Context) (*heldReport, *editionRow, *scheduleRow, error) {
	found, err := db.Select[int64](ctx, `select e.report_id from public.report_editions e join public.report_schedules s on s.report_id = e.report_id
		 where e.id = ? and e.state = 'draft' and e.prepared_by_schedule and e.held_reason is null and e.told_at is null`, j.Edition)
	if err != nil || len(found) == 0 {
		return nil, nil, nil, err
	}
	held, err := lockedReport(ctx, found[0])
	if err != nil {
		return nil, nil, nil, err
	}
	rows, err := schedulesOf(ctx, held.ID)
	if err != nil || rows[held.ID] == nil {
		return nil, nil, nil, err
	}
	// Read again now that nobody can change it.
	one, err := edition(ctx, held.ID, `e.id = ? and e.state = 'draft' and e.held_reason is null and e.told_at is null`, j.Edition)

	return held, one, rows[held.ID], err
}

// reasonToWait is the first thing a person has to look at, null when there is none.
func (h *heldReport) reasonToWait(ctx context.Context, in *access.Context, one *editionRow) (*Remark, error) {
	texts, err := one.texts()
	if err != nil {
		return nil, err
	}
	if len(texts) > 0 {
		return &Remark{Code: heldDraft, Message: draftWasThere}, nil
	}
	// The edition that a person issued can have been deleted since the schedule was saved.
	if seen, err := personIssued(ctx, h.ID); err != nil || !seen {
		return &Remark{Code: heldUnseen, Message: nobodyHasSeen}, err
	}
	changed, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.report_revisions v where v.report_id = ? and v.origin is not null
		and v.created_at >= (select max(e.issued_at) from public.report_editions e where e.report_id = v.report_id and e.state = 'issued' and not e.issued_automatically))`, h.ID)
	if err != nil {
		return nil, err
	}
	if changed {
		return &Remark{Code: heldChangedByAI, Message: changedByAnAI}, nil
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	c, row, err := one.composer(ctx, in, &h.reportRow, now)
	if err != nil {
		return nil, err
	}
	blocks, warnings, err := c.remarks(c.compose(), row, now)
	if err != nil {
		return nil, err
	}
	for _, remark := range append(blocks, warnings...) {
		// A page without content is left out, and nobody was to write one.
		if remark.Code != "empty_page" {
			return &remark, nil
		}
	}
	if full, err := fullReport(ctx, h.ID, c.at.unit); err != nil || full != nil {
		return full, err
	}
	if low := c.uncovered(); low != "" {
		return &Remark{Code: heldLowCoverage, Message: low}, nil
	}

	return nil, nil
}

// uncovered names the readings that cover less than 90% of the period, the least first.
func (c *composer) uncovered() string {
	type gap struct {
		reading string
		covered float64
	}
	var found []gap
	seen := map[Reading]bool{}
	for _, q := range c.asked {
		answer, reading := c.answers[q.Key()], Reading{q.Device, q.Parameter}
		if answer == nil || !q.From.Equal(c.at.from) || seen[reading] || answer.HasReadings() && answer.Covered >= devices.LowCoverage {
			continue
		}
		seen[reading] = true
		one := gap{reading: answer.Device + "'s " + answer.Reading}
		if answer.HasReadings() {
			one.covered = answer.Covered
		}
		found = append(found, one)
	}
	if len(found) == 0 {
		return ""
	}
	slices.SortStableFunc(found, func(a, b gap) int {
		switch {
		case a.covered < b.covered:
			return -1
		case a.covered > b.covered:
			return 1
		}

		return 0
	})
	said := found[0].reading + " has readings for " + number(roundTo(found[0].covered, 1), 1) + "% of " + c.at.name(false)
	if more := len(found) - 1; more > 0 {
		said += ", and " + strconv.Itoa(more) + " more for less than 90%"
	}

	return said + "."
}

// hold leaves the draft to a person, with why, and with the open actions that an automatic edition
// leaves out.
func (h *heldReport) hold(ctx context.Context, one *editionRow, code, message string) error {
	if err := h.carryActions(ctx, one); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.report_editions set held_reason = ?, held_message = ? where id = ? and state = 'draft'`, code, message, one.ID)

	return err
}

// carryActions gives a draft that was to be sent by itself the open actions, once it is a person's.
func (h *heldReport) carryActions(ctx context.Context, one *editionRow) error {
	texts, err := one.texts()
	if err != nil || len(texts) > 0 {
		return err
	}
	carried, err := actionsBefore(h.editions, one.period()).carried(h.definition)
	if err != nil || len(carried) == 0 {
		return err
	}
	written, err := json.Marshal(carried)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `update public.report_editions set texts = ?::jsonb where id = ? and state = 'draft'`, string(written), one.ID)

	return err
}

// leaveToReview is for the drafts that were to be sent by themselves when that is switched off.
func (h *heldReport) leaveToReview(ctx context.Context) error {
	for i := range h.editions {
		if one := &h.editions[i]; one.State == draft && one.PreparedBySchedule && one.HeldReason == nil {
			if err := h.carryActions(ctx, one); err != nil {
				return err
			}
		}
	}

	return nil
}

// personIssued is whether a person issued an edition of the report.
func personIssued(ctx context.Context, report int64) (bool, error) {
	return db.SelectOne[bool](ctx, `select exists (select 1 from public.report_editions where report_id = ? and state = 'issued' and not issued_automatically)`, report)
}
