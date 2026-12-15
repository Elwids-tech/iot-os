package billing

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/rules"
)

// A billing account's trial, for platform staff (spec 029 US8): starting one, changing
// its end or plan, ending it now and turning it into the paid plan. Each answers the
// account's page. Trials::endDue, the hourly run, is not ported here.

// replaceAssignment is PlanAssignments::replace: it closes the open assignment and opens
// the next at one instant, and rechecks the device limit when the plan changes.
func replaceAssignment(ctx context.Context, open *assignmentRow, account int64, plan *planRow, kind string, actor *int64, reason string,
	trialEndsAt *time.Time, at time.Time) (*assignmentRow, error) {
	if open != nil {
		if err := endAssignment(ctx, open, at, actor, reason); err != nil {
			return nil, err
		}
	}
	created, err := db.SelectOne[struct {
		ID   int64
		UUID string
	}](ctx, `insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at, trial_ends_at, assigned_by)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid`, account, plan.ID, kind, at, trialEndsAt, actor)
	if err != nil {
		return nil, err
	}
	next := &assignmentRow{ID: created.ID, UUID: created.UUID, Kind: kind, PlanID: plan.ID, PlanUUID: plan.UUID, PlanName: plan.Name,
		StartedAt: at, TrialEnds: trialEndsAt, PlanArchived: plan.ArchivedAt != nil}
	if open == nil || open.PlanID != plan.ID {
		if err := recheckDeviceLimit(ctx, account); err != nil {
			return nil, err
		}
	}

	return next, nil
}

// assignmentPlan is the plan an open assignment is on.
func assignmentPlan(ctx context.Context, assignment *assignmentRow) (*planRow, error) {
	return planByUUID(ctx, assignment.PlanUUID, false)
}

// trialInput is TrialRequest: the plan, when the trial ends and the confirmation. A
// refusal is the answer to send.
type trialInput struct {
	plan      *planRow
	endsAt    *time.Time
	confirmed bool
}

func readTrial(r *web.Request) (*trialInput, *web.Response) {
	fields := input.JSON(r)
	invalid := rules.ValidateAt(date.Now(r), fields, [][2]string{{"plan_uuid", "sometimes|nullable|uuid"},
		{"ends_at", "present|nullable|date|after:now"}, {"confirm_retention", "sometimes|boolean"}})
	trial := &trialInput{confirmed: input.Bool(fields.Values["confirm_retention"])}
	if uuid, isText := fields.Values["plan_uuid"].(string); isText && !invalid.Has("plan_uuid") {
		found, err := planByUUID(r, uuid, false)
		if err != nil {
			return nil, web.Fail(err)
		}
		if found == nil {
			invalid.Add("plan_uuid", "The selected plan uuid is invalid.")
		}
		trial.plan = found
	}
	// The request's own message for a past end (TrialRequest::messages).
	for i, message := range invalid.Messages("ends_at") {
		if message == "The ends at field must be a date after now." {
			invalid.Messages("ends_at")[i] = "Choose an end date in the future."
		}
	}
	if invalid.Any() {
		return nil, invalid.Response()
	}
	if text, isText := fields.Values["ends_at"].(string); isText {
		at, _ := rules.ParseTime(text)
		at = at.UTC()
		trial.endsAt = &at
	}

	return trial, nil
}

// assignable is Trials::assertAssignable.
func assignable(plan *planRow) *web.Response {
	invalid := &api.Invalid{}
	switch {
	case plan == nil:
		invalid.Add("plan_uuid", "Choose a plan for the trial. This account is on none.")
	case plan.ArchivedAt != nil:
		invalid.Add("plan_uuid", "This plan is archived. Restore it before starting a trial on it.")
	default:
		return nil
	}

	return invalid.Response()
}

func timeText(at *time.Time) any {
	if at == nil {
		return nil
	}

	return api.Time(*at)
}

// StartTrial starts a trial now, on the account's plan unless another is named
// (`v1.admin.billing-accounts.trial.store`).
func StartTrial(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	trial, refused := readTrial(r)
	if refused != nil {
		return refused
	}
	plan := trial.plan
	if plan == nil {
		open, err := assignmentNow(r, account.ID)
		if err != nil {
			return web.Fail(err)
		}
		if open != nil {
			if plan, err = assignmentPlan(r, open); err != nil {
				return web.Fail(err)
			}
		}
	}
	if refused := assignable(plan); refused != nil {
		return refused
	}

	return changeAccount(r, account, "trial", trial.confirmed, func(ctx context.Context) error {
		open, err := currentAssignment(ctx, account.ID)
		if err != nil {
			return err
		}
		if open != nil && open.Kind == "trial" {
			return input.Refuse(api.Message(http.StatusConflict, "This billing account is already on a trial. Change or end it instead."))
		}
		at := stampNow(ctx)
		next, err := replaceAssignment(ctx, open, account.ID, plan, "trial", &user.ID, "changed", trial.endsAt, at)
		if err != nil {
			return err
		}
		// A trial that had ended without a card ends for good when a new one starts.
		if open != nil && open.Kind == "trial_unpaid" {
			if err := trialEnded(ctx, account, open, next, at, "trial_started", &user.ID, true); err != nil {
				return err
			}
		}
		var from any
		if open != nil {
			from = map[string]any{"uuid": open.PlanUUID, "name": open.PlanName, "kind": open.Kind}
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_account.trial_started", Actor: &user.ID, Subject: account.subject(),
			Details: map[string]any{"plan": map[string]any{"uuid": plan.UUID, "name": plan.Name}, "ends_at": timeText(trial.endsAt), "from": from}})
	}, nil)
}

// assignmentNow is PlanAssignments::current without the lock.
func assignmentNow(ctx context.Context, account int64) (*assignmentRow, error) {
	rows, err := db.Select[assignmentRow](ctx, `select assignment.id, assignment.uuid::text as uuid, assignment.kind, plan.id as plan_id,
		plan.uuid::text as plan_uuid, plan.name as plan_name, assignment.started_at, assignment.trial_ends_at as trial_ends,
		plan.archived_at is not null as plan_archived
		from public.billing_plan_assignments assignment join public.billing_plans plan on plan.id = assignment.billing_plan_id
		where assignment.billing_account_id = ? and assignment.ended_at is null limit 1`, account)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

// openTrial is Trials::openTrial: the open trial, under the account's lock.
func openTrial(ctx context.Context, account int64) (*assignmentRow, error) {
	open, err := currentAssignment(ctx, account)
	if err != nil {
		return nil, err
	}
	if open == nil || open.Kind != "trial" {
		return nil, input.Refuse(api.Message(http.StatusConflict, "This billing account is not on a trial."))
	}

	return open, nil
}

// ChangeTrial moves the open trial's end (null: none) and can move it to another plan
// (`v1.admin.billing-accounts.trial.update`).
func ChangeTrial(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	trial, refused := readTrial(r)
	if refused != nil {
		return refused
	}

	return changeAccount(r, account, "trial", trial.confirmed, func(ctx context.Context) error {
		open, err := openTrial(ctx, account.ID)
		if err != nil {
			return err
		}
		from := map[string]any{"plan": open.PlanName, "ends_at": timeText(open.TrialEnds)}
		name := open.PlanName
		if trial.plan != nil && trial.plan.ID != open.PlanID {
			if refused := assignable(trial.plan); refused != nil {
				return input.Refuse(refused)
			}
			if _, err := replaceAssignment(ctx, open, account.ID, trial.plan, "trial", &user.ID, "changed", trial.endsAt, stampNow(ctx)); err != nil {
				return err
			}
			name = trial.plan.Name
		} else if _, err := db.Exec(ctx, `update public.billing_plan_assignments set trial_ends_at = ? where id = ?`, trial.endsAt, open.ID); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_account.trial_changed", Actor: &user.ID, Subject: account.subject(),
			Details: map[string]any{"from": from, "to": map[string]any{"plan": name, "ends_at": timeText(trial.endsAt)}}})
	}, nil)
}

// EndTrial ends the open trial now: the paid plan with a saved card, else "trial ended,
// no payment method" (`v1.admin.billing-accounts.trial.end`).
func EndTrial(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}

	return changeAccount(r, account, "", false, func(ctx context.Context) error {
		open, err := openTrial(ctx, account.ID)
		if err != nil {
			return err
		}

		return finishTrial(ctx, account, open, "trial_ended_by_admin", &user.ID, stampNow(ctx))
	}, nil)
}

// finishTrial is Trials::finish. A card saved after the end, before this ran: the trial
// ended without one, and the card is charged from when it was saved (FR-050).
func finishTrial(ctx context.Context, account *accountRow, trial *assignmentRow, reason string, actor *int64, at time.Time) error {
	card, err := db.SelectOne[struct {
		PmType  *string
		SavedAt *time.Time
	}](ctx, `select pm_type, pm_saved_at as saved_at from public.billing_accounts where id = ?`, account.ID)
	if err != nil {
		return err
	}
	var savedAt *time.Time
	if card.PmType != nil && card.SavedAt != nil && card.SavedAt.After(at) {
		savedAt = card.SavedAt
	}
	kind := "trial_unpaid"
	if card.PmType != nil && savedAt == nil {
		kind = "paid"
	}
	plan, err := assignmentPlan(ctx, trial)
	if err != nil {
		return err
	}
	next, err := replaceAssignment(ctx, trial, account.ID, plan, kind, actor, reason, nil, at)
	if err != nil {
		return err
	}
	if savedAt == nil {
		return trialEnded(ctx, account, trial, next, at, reason, actor, true)
	}
	paid, err := replaceAssignment(ctx, next, account.ID, plan, "paid", nil, "payment_method_added", nil, *savedAt)
	if err != nil {
		return err
	}
	if err := trialEnded(ctx, account, trial, next, at, reason, actor, false); err != nil {
		return err
	}
	if err := trialEnded(ctx, account, next, paid, *savedAt, "payment_method_added", nil, true); err != nil {
		return err
	}

	// One email, saying where it ends up.
	return trialEndedMail(ctx, account, trial, paid, at)
}

// ConvertTrial turns a trial, or one that ended without a card, into the paid plan at
// once (`v1.admin.billing-accounts.trial.convert`).
func ConvertTrial(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}

	return changeAccount(r, account, "", false, func(ctx context.Context) error {
		open, err := currentAssignment(ctx, account.ID)
		if err != nil {
			return err
		}
		if open == nil || (open.Kind != "trial" && open.Kind != "trial_unpaid") {
			return input.Refuse(api.Message(http.StatusConflict, "This billing account is not on a trial."))
		}
		plan, err := assignmentPlan(ctx, open)
		if err != nil {
			return err
		}
		at := stampNow(ctx)
		next, err := replaceAssignment(ctx, open, account.ID, plan, "paid", &user.ID, "trial_converted", nil, at)
		if err != nil {
			return err
		}

		return trialEnded(ctx, account, open, next, at, "trial_converted", &user.ID, true)
	}, nil)
}

// paymentMethodAdded is Trials::paymentMethodAdded: a card saved on an account whose
// trial ended without one starts the paid plan at once, charged from the next day
// (FR-050). During a trial a card changes nothing until the trial ends.
func paymentMethodAdded(ctx context.Context, account *accountRow) error {
	open, err := currentAssignment(ctx, account.ID)
	if err != nil || open == nil || open.Kind != "trial_unpaid" {
		return err
	}
	plan, err := assignmentPlan(ctx, open)
	if err != nil {
		return err
	}
	at := stampNow(ctx)
	next, err := replaceAssignment(ctx, open, account.ID, plan, "paid", nil, "payment_method_added", nil, at)
	if err != nil {
		return err
	}

	return trialEnded(ctx, account, open, next, at, "payment_method_added", nil, true)
}
