package billing

import (
	"context"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// What platform staff change on a billing account (spec 028 US2, 029 US4 and US6): its
// plan, its allowance and price overrides, and its billing details. Each answers the
// account's page.

type assignmentRow struct {
	ID           int64
	UUID         string
	Kind         string
	PlanID       int64
	PlanUUID     string
	PlanName     string
	StartedAt    time.Time
	TrialEnds    *time.Time
	PlanArchived bool
}

// currentAssignment is PlanAssignments::current, under the account's lock.
func currentAssignment(ctx context.Context, account int64) (*assignmentRow, error) {
	if _, err := db.Select[int64](ctx, `select id from public.billing_accounts where id = ? for update`, account); err != nil {
		return nil, err
	}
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

func endAssignment(ctx context.Context, assignment *assignmentRow, at time.Time, actor *int64, reason string) error {
	_, err := db.Exec(ctx, `update public.billing_plan_assignments set ended_at = ?, ended_by = ?, end_reason = ? where id = ?`,
		at, actor, reason, assignment.ID)

	return err
}

// trialEnded is Trials::ended: the history records how the trial ended, and its owners
// hear when a running trial (not one already unpaid) ends.
func trialEnded(ctx context.Context, account *accountRow, trial *assignmentRow, next *assignmentRow, endedAt time.Time, reason string, actor *int64, email bool) error {
	at := endedAt
	var nextKind any
	if next != nil {
		at, nextKind = next.StartedAt, next.Kind
	}
	if err := audit.Record(ctx, audit.Entry{Action: "billing_account.trial_ended", Actor: actor, Subject: account.subject(),
		Details: map[string]any{"plan": map[string]any{"uuid": trial.PlanUUID, "name": trial.PlanName}, "from": trial.Kind, "to": nextKind,
			"reason": reason, "at": api.Time(at)}}); err != nil {
		return err
	}
	if !email || trial.Kind != "trial" {
		return nil
	}

	return trialEndedMail(ctx, account, trial, next, endedAt)
}

// trialEndedMail is TrialMail::ended, sent once to the owners: the trial, and what the
// account is on now (nil once taken off its plan).
func trialEndedMail(ctx context.Context, account *accountRow, trial *assignmentRow, next *assignmentRow, endedAt time.Time) error {
	at := endedAt
	if next != nil {
		at = next.StartedAt
	}
	card, err := cardText(ctx, account.ID)
	if err != nil {
		return err
	}
	message := BillingMail{Kind: "trial_ended", AccountUUID: account.UUID, AccountName: account.Name, Plan: trial.PlanName,
		LastDay: lastDay(at), Card: card, Payments: config(ctx).PaymentsEnabled(), Removed: next == nil}
	if next != nil {
		message.Charged, message.NextPlan = next.Kind == "paid", next.PlanName
	}
	_, err = sendNotice(ctx, account.ID, "trial_ended", "trial:"+trial.UUID+":ended", message)

	return err
}

// accountOrganizationIDs is RetentionGuard::organizationsOf for one account.
func accountOrganizationIDs(ctx context.Context, account int64) ([]int64, error) {
	return db.Select[int64](ctx, `select id from public.organizations where billing_account_id = ? and deleted_at is null order by id`, account)
}

// changeAccount runs a change in a transaction, guarded for shortened retention when
// `guard` names a reason, sends what it owes once it commits, and answers the page.
func changeAccount(r *web.Request, account *accountRow, guard string, confirmed bool, change func(ctx context.Context) error, more map[string]any) *web.Response {
	committed := &afterCommit{}
	err := db.Transaction(r, func(ctx context.Context) error {
		ctx = committed.collect(ctx)
		if guard == "" {
			return change(ctx)
		}
		organizationIDs, err := accountOrganizationIDs(ctx, account.ID)
		if err != nil {
			return err
		}

		return guardRetention(ctx, organizationIDs, func() error { return change(ctx) }, guard, confirmed)
	})
	switch {
	case input.AnswerOf(err) != nil:
		return input.AnswerOf(err)
	case err != nil:
		return web.Fail(err)
	}
	if err := committed.run(r); err != nil {
		return web.Fail(err)
	}
	fresh, err := accountByUUID(r, account.UUID)
	if err != nil {
		return web.Fail(err)
	}
	detail, err := accountDetail(r, fresh)
	if err != nil {
		return web.Fail(err)
	}
	body := map[string]any{"data": detail}
	for key, value := range more {
		body[key] = value
	}

	return web.JSON(body)
}

// UpdateAccountPlan puts the account on a plan, or takes it off its plan when
// `plan_uuid` is null (`v1.admin.billing-accounts.plan.update`).
func UpdateAccountPlan(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	invalid := rules.Validate(fields, [][2]string{{"confirm_retention", "sometimes|boolean"}, {"plan_uuid", "present|nullable|uuid"}})
	planUUID, _ := fields.Values["plan_uuid"].(string)
	var plan *planRow
	if planUUID != "" && !invalid.Has("plan_uuid") {
		found, err := planByUUID(r, planUUID, false)
		if err != nil {
			return web.Fail(err)
		}
		if found == nil {
			invalid.Add("plan_uuid", "The selected plan uuid is invalid.")
		}
		plan = found
	}
	if invalid.Any() {
		return invalid.Response()
	}
	if plan != nil && plan.ArchivedAt != nil {
		invalid.Add("plan_uuid", "This plan is archived. Restore it before assigning it.")

		return invalid.Response()
	}

	return changeAccount(r, account, "plan_changed", input.Bool(fields.Values["confirm_retention"]), func(ctx context.Context) error {
		open, err := currentAssignment(ctx, account.ID)
		if err != nil {
			return err
		}
		at := stampNow(ctx)
		if plan == nil {
			if open == nil {
				return nil
			}
			if err := endAssignment(ctx, open, at, &user.ID, "removed"); err != nil {
				return err
			}
			if open.Kind != "paid" {
				if err := trialEnded(ctx, account, open, nil, at, "plan_removed", &user.ID, true); err != nil {
					return err
				}
			}
			if err := recheckDeviceLimit(ctx, account.ID); err != nil {
				return err
			}

			return audit.Record(ctx, audit.Entry{Action: "billing_account.plan_removed", Actor: &user.ID, Subject: account.subject(),
				Details: map[string]any{"from": map[string]any{"uuid": open.PlanUUID, "name": open.PlanName}}})
		}
		if open != nil && open.PlanID == plan.ID && open.Kind == "paid" {
			return nil
		}
		if open != nil {
			if err := endAssignment(ctx, open, at, &user.ID, "changed"); err != nil {
				return err
			}
		}
		next := assignmentRow{Kind: "paid", PlanID: plan.ID, PlanUUID: plan.UUID, PlanName: plan.Name, StartedAt: at}
		created, err := db.SelectOne[struct {
			ID   int64
			UUID string
		}](ctx, `insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at, assigned_by)
			values (gen_random_uuid(), ?, ?, 'paid', ?, ?) returning id, uuid::text as uuid`, account.ID, plan.ID, at, user.ID)
		if err != nil {
			return err
		}
		next.ID, next.UUID = created.ID, created.UUID
		if open != nil && open.Kind != "paid" {
			if err := trialEnded(ctx, account, open, &next, at, "plan_changed", &user.ID, true); err != nil {
				return err
			}
		}
		if err := recheckDeviceLimit(ctx, account.ID); err != nil {
			return err
		}
		var from any
		if open != nil {
			from = map[string]any{"uuid": open.PlanUUID, "name": open.PlanName}
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_account.plan_assigned", Actor: &user.ID, Subject: account.subject(),
			Details: map[string]any{"from": from, "to": map[string]any{"uuid": plan.UUID, "name": plan.Name}, "kind": "paid"}})
	}, nil)
}

// OverrideAllowance sets one of the account's allowances apart from its plan
// (`v1.admin.billing-accounts.allowances.update`); null is unlimited.
func OverrideAllowance(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	kind, _ := allowanceKindNamed(r.PathValue("kind"))
	fields := input.JSON(r)
	invalid := rules.Validate(fields, [][2]string{{"confirm_retention", "sometimes|boolean"},
		{"value", "present|nullable|integer|min:0|max:1000000000000"}, {"note", "required|string|max:1000"}})
	if !invalid.Has("value") {
		value := fields.Values["value"]
		switch {
		case kind.Switch:
			if number, isInt := value.(php.Int); !isInt || (number != 0 && number != 1) {
				invalid.Add("value", "Choose on (1) or off (0).")
			}
		case value == nil:
			if !kind.allowsUnlimited() {
				invalid.Add("value", "Retention cannot be unlimited. Enter a number of days.")
			}
		default:
			if whole := rules.Whole(value); whole < kind.Minimum || whole > kind.Maximum {
				invalid.Add("value", "The value must be between "+numberFormat(kind.Minimum)+" and "+numberFormat(kind.Maximum)+".")
			}
		}
	}
	if invalid.Any() {
		return invalid.Response()
	}
	var value *int64
	if fields.Values["value"] != nil {
		whole := rules.Whole(fields.Values["value"])
		value = &whole
	}
	note, _ := fields.Values["note"].(string)
	guard := ""
	if kind.Name == "retention_days" {
		guard = "override"
	}

	return changeAccount(r, account, guard, input.Bool(fields.Values["confirm_retention"]), func(ctx context.Context) error {
		before, err := accountAllowances(ctx, account.ID)
		if err != nil {
			return err
		}
		now := stampNow(ctx)
		if _, err := db.Exec(ctx, `insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, set_by, created_at, updated_at)
			values (?, ?, ?, ?, ?, ?, ?) on conflict (billing_account_id, kind) do update
			set value = excluded.value, note = excluded.note, set_by = excluded.set_by, updated_at = excluded.updated_at`,
			account.ID, kind.Name, value, note, user.ID, now, now); err != nil {
			return err
		}
		if kind.Name == "devices" {
			if err := recheckDeviceLimit(ctx, account.ID); err != nil {
				return err
			}
		}
		was := resolvedOf(before, kind.Name)

		return audit.Record(ctx, audit.Entry{Action: "billing_account.allowance_overridden", Actor: &user.ID, Subject: account.subject(),
			Details: map[string]any{"kind": kind.Name, "from": was.Value, "from_source": was.Source, "to": value, "note": note}})
	}, nil)
}

func resolvedOf(resolved []ResolvedAllowance, kind string) ResolvedAllowance {
	for _, entry := range resolved {
		if entry.Kind == kind {
			return entry
		}
	}

	return ResolvedAllowance{Kind: kind}
}

// RemoveAllowanceOverride lets the account inherit the allowance again
// (`v1.admin.billing-accounts.allowances.destroy`).
func RemoveAllowanceOverride(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	kind, _ := allowanceKindNamed(r.PathValue("kind"))
	// `confirm_retention` may come in the body or the query.
	fields := queryObject(r)
	for key, value := range input.JSON(r).Values {
		fields.Set(key, value)
	}
	if invalid := rules.Validate(fields, [][2]string{{"confirm_retention", "sometimes|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	guard := ""
	if kind.Name == "retention_days" {
		guard = "override"
	}

	return changeAccount(r, account, guard, input.Bool(fields.Values["confirm_retention"]), func(ctx context.Context) error {
		overrides, err := db.Select[struct{ Value *int64 }](ctx, `select value from public.billing_allowance_overrides
			where billing_account_id = ? and kind = ? for update`, account.ID, kind.Name)
		if err != nil || len(overrides) == 0 {
			return err
		}
		if _, err := db.Exec(ctx, `delete from public.billing_allowance_overrides where billing_account_id = ? and kind = ?`, account.ID, kind.Name); err != nil {
			return err
		}
		after, err := accountAllowances(ctx, account.ID)
		if err != nil {
			return err
		}
		if kind.Name == "devices" {
			if err := recheckDeviceLimit(ctx, account.ID); err != nil {
				return err
			}
		}
		now := resolvedOf(after, kind.Name)

		return audit.Record(ctx, audit.Entry{Action: "billing_account.allowance_override_removed", Actor: &user.ID, Subject: account.subject(),
			Details: map[string]any{"kind": kind.Name, "from": overrides[0].Value, "to": now.Value, "to_source": now.Source}})
	}, nil)
}

// OverridePrice sets one of the account's prices from next month; null goes back to the
// plan's (`v1.admin.billing-accounts.prices.update`). The answer adds `effective_from`.
func OverridePrice(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	price := r.PathValue("price")
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"value", "present|nullable|integer|between:0,1000000000000"},
		{"note", "required_with:value|nullable|string|max:1000"}}); invalid.Any() {
		return invalid.Response()
	}
	var value *int64
	if fields.Values["value"] != nil {
		whole := rules.Whole(fields.Values["value"])
		value = &whole
	}
	note := nullableText(fields.Values["note"])
	from := nextMonth(monthStart(date.Now(r)))

	return changeAccount(r, account, "", false, func(ctx context.Context) error {
		before, err := priceOverrideAt(ctx, account.ID, price, from)
		if err != nil {
			return err
		}
		var was *int64
		if before != nil {
			was = before.Value
		}
		if _, err := db.Exec(ctx, `insert into public.billing_price_overrides (billing_account_id, price, effective_from, value, note, set_by, created_at)
			values (?, ?, ?::date, ?, ?, ?, ?) on conflict (billing_account_id, price, effective_from) do update
			set value = excluded.value, note = excluded.note, set_by = excluded.set_by, created_at = excluded.created_at`,
			account.ID, price, dateText(from), value, note, user.ID, stampNow(ctx)); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_account.price_overridden", Actor: &user.ID, Subject: account.subject(),
			Details: map[string]any{"price": price, "from": was, "to": value, "effective_from": dateText(from), "note": note}})
	}, map[string]any{"effective_from": dateText(from)})
}

// UpdateBillingDetails sets the address, tax number and tax rate invoices carry
// (`v1.admin.billing-accounts.billing-details.update`); an archived rate is refused
// unless the account already has it.
func UpdateBillingDetails(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	invalid := rules.Validate(fields, [][2]string{{"billing_address", "present|nullable|string|max:2000"},
		{"tax_number", "present|nullable|string|max:64"}, {"tax_rate_uuid", "present|nullable|uuid"}})
	var rate *taxRateRow
	if uuid, isText := fields.Values["tax_rate_uuid"].(string); isText && !invalid.Has("tax_rate_uuid") {
		found, err := taxRateByUUID(r, uuid)
		if err != nil {
			return web.Fail(err)
		}
		if found == nil {
			invalid.Add("tax_rate_uuid", "The selected tax rate uuid is invalid.")
		}
		rate = found
	}
	if invalid.Any() {
		return invalid.Response()
	}
	if rate != nil && rate.ArchivedAt != nil && (account.BillingTaxRateID == nil || *account.BillingTaxRateID != rate.ID) {
		invalid.Add("tax_rate_uuid", "This tax rate is archived. Choose another.")

		return invalid.Response()
	}
	address, number := nullableText(fields.Values["billing_address"]), nullableText(fields.Values["tax_number"])

	return changeAccount(r, account, "", false, func(ctx context.Context) error {
		rateName := func(id *int64) (*string, error) {
			if id == nil {
				return nil, nil
			}
			names, err := db.Select[string](ctx, `select name from public.billing_tax_rates where id = ?`, *id)
			if err != nil || len(names) == 0 {
				return nil, err
			}

			return &names[0], nil
		}
		var rateID *int64
		if rate != nil {
			rateID = &rate.ID
		}
		beforeRate, err := rateName(account.BillingTaxRateID)
		if err != nil {
			return err
		}
		afterRate, err := rateName(rateID)
		if err != nil {
			return err
		}
		changes := map[string]any{}
		for _, field := range []struct {
			name          string
			before, after *string
		}{{"billing_address", account.BillingAddress, address}, {"tax_number", account.TaxNumber, number}, {"tax_rate", beforeRate, afterRate}} {
			if !same(field.before, field.after) {
				changes[field.name] = map[string]any{"from": field.before, "to": field.after}
			}
		}
		if !same(account.BillingAddress, address) || !same(account.TaxNumber, number) || !sameID(account.BillingTaxRateID, rateID) {
			if _, err := db.Exec(ctx, `update public.billing_accounts set billing_address = ?, tax_number = ?, billing_tax_rate_id = ?, updated_at = ? where id = ?`,
				address, number, rateID, stampNow(ctx), account.ID); err != nil {
				return err
			}
		}
		if len(changes) == 0 {
			return nil
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_account.billing_details_updated", Actor: &user.ID, Subject: account.subject(),
			Details: map[string]any{"changes": changes}})
	}, nil)
}

func sameID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}
