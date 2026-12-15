package billing

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Drafts for platform staff (spec 029 FR-031 to FR-034; InvoiceDrafter): drafting a month
// early with a note, recalculating a draft from the records, and adjustments.

// invoiceLine is a line a month's records give (InvoiceDrafter::computeLines).
type invoiceLine struct {
	Kind        string
	Description string
	Quantity    int64
	UnitPrice   *int64
	Amount      int64
	PeriodStart *string
	PeriodEnd   *string
	Assignment  int64
	Note        *string
}

// moneyDivide is Money::divide: rounded half up, away from zero.
func moneyDivide(numerator, denominator int64) int64 {
	value := numerator
	if value < 0 {
		value = -value
	}
	quotient := (value*2 + denominator) / (denominator * 2)
	if numerator < 0 {
		return -quotient
	}

	return quotient
}

// period is "1–15 Nov 2026", or "3 Nov 2026" for one day.
func period(start, stop time.Time) string {
	if start.Equal(stop) {
		return start.Format("2 Jan 2006")
	}

	return start.Format("2") + "–" + stop.Format("2 Jan 2006")
}

type draftAssignment struct {
	ID        int64
	PlanID    int64
	PlanName  string
	Kind      string
	StartedAt time.Time
	EndedAt   *time.Time
}

func (a draftAssignment) inForce(at time.Time) bool {
	return !a.StartedAt.After(at) && (a.EndedAt == nil || a.EndedAt.After(at))
}

// computeLines is InvoiceDrafter::computeLines: each run of days charged to one plan
// assignment (by the one in force at 00:00), then alert and data point overage.
func computeLines(ctx context.Context, account int64, month time.Time) ([]invoiceLine, error) {
	month = monthStart(month)
	end := month.AddDate(0, 1, 0)
	days := int(end.Sub(month).Hours() / 24)
	assignments, err := db.Select[draftAssignment](ctx, `select assignment.id, assignment.billing_plan_id as plan_id, plan.name as plan_name,
			assignment.kind, assignment.started_at, assignment.ended_at
		from public.billing_plan_assignments assignment join public.billing_plans plan on plan.id = assignment.billing_plan_id
		where assignment.billing_account_id = ? and assignment.started_at < ? and (assignment.ended_at is null or assignment.ended_at > ?)
		order by assignment.started_at`, account, end, month)
	if err != nil {
		return nil, err
	}
	type run struct {
		assignment draftAssignment
		from, to   int
	}
	var runs []run
	for day := 0; day < days; day++ {
		instant := month.AddDate(0, 0, day)
		var found *draftAssignment
		for i := len(assignments) - 1; i >= 0; i-- {
			if assignments[i].inForce(instant) {
				found = &assignments[i]
				break
			}
		}
		if found == nil {
			continue
		}
		if last := len(runs) - 1; last >= 0 && runs[last].assignment.ID == found.ID && runs[last].to == day-1 {
			runs[last].to = day
		} else {
			runs = append(runs, run{*found, day, day})
		}
	}
	lines := []invoiceLine{}
	for _, run := range runs {
		count := int64(run.to - run.from + 1)
		start, stop := month.AddDate(0, 0, run.from), month.AddDate(0, 0, run.to)
		trial := run.assignment.Kind != "paid"
		prices, err := accountPrices(ctx, account, &run.assignment.PlanID, month)
		if err != nil {
			return nil, err
		}
		base := prices.value("base_price")
		line := invoiceLine{Kind: "base_price", Quantity: count, Assignment: run.assignment.ID,
			Description: fmt.Sprintf("%s · %s · %d of %d days at %s a month", run.assignment.PlanName, period(start, stop), count, days, moneyFormat(base)),
			Amount:      moneyDivide(base*count, int64(days))}
		if trial {
			line.Kind, line.Amount = "trial", 0
			line.Description = fmt.Sprintf("%s trial · %s · %d of %d days, not charged", run.assignment.PlanName, period(start, stop), count, days)
		}
		from, to := start.Format(time.DateOnly), stop.Format(time.DateOnly)
		line.PeriodStart, line.PeriodEnd = &from, &to
		lines = append(lines, line)
	}

	overage, err := db.Select[struct {
		Kind      string
		Quantity  int64
		ID        int64
		PlanID    int64
		PlanName  string
		Paid      bool
		StartedAt time.Time
	}](ctx, `select overage.kind, overage.quantity, assignment.id, assignment.billing_plan_id as plan_id, plan.name as plan_name,
			assignment.kind = 'paid' as paid, assignment.started_at
		from public.billing_overage overage
		join public.billing_plan_assignments assignment on assignment.id = overage.plan_assignment_id
		join public.billing_plans plan on plan.id = assignment.billing_plan_id
		where overage.billing_account_id = ? and overage.month::date = ?::date and overage.kind in ('alerts', 'data_points') and overage.quantity > 0`,
		account, month.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	key := func(i int) string {
		kind := "1"
		if overage[i].Kind == "alerts" {
			kind = "0"
		}
		return overage[i].StartedAt.UTC().Format("20060102150405") + "|" + kind
	}
	sort.SliceStable(overage, func(i, j int) bool { return key(i) < key(j) })
	notCharged := "Not charged during trial"
	for _, row := range overage {
		prices, err := accountPrices(ctx, account, &row.PlanID, month)
		if err != nil {
			return nil, err
		}
		var note *string
		if !row.Paid {
			note = &notCharged
		}
		if row.Kind == "alerts" {
			unit := prices.value("alert_overage_price")
			if !row.Paid {
				unit = 0
			}
			noun := "alerts"
			if row.Quantity == 1 {
				noun = "alert"
			}
			lines = append(lines, invoiceLine{Kind: "alert_overage", Quantity: row.Quantity, UnitPrice: &unit, Amount: row.Quantity * unit,
				Description: fmt.Sprintf("Alert overage · %s · %s %s", row.PlanName, numberFormat(row.Quantity), noun), Assignment: row.ID, Note: note})
			continue
		}
		block := max(1, prices.value("data_point_block_size"))
		blocks := (row.Quantity + block - 1) / block
		unit := prices.value("data_point_overage_price")
		if !row.Paid {
			unit = 0
		}
		noun := "blocks"
		if blocks == 1 {
			noun = "block"
		}
		lines = append(lines, invoiceLine{Kind: "data_point_overage", Quantity: blocks, UnitPrice: &unit, Amount: blocks * unit,
			Description: fmt.Sprintf("Data point overage · %s · %s data points in %s %s of %s", row.PlanName, numberFormat(row.Quantity),
				numberFormat(blocks), noun, numberFormat(block)), Assignment: row.ID, Note: note})
	}

	return lines, nil
}

// creditSources is InvoiceDrafter::creditSources: where the credit still unused came from.
func creditSources(ctx context.Context, account int64) ([]string, error) {
	rows, err := db.Select[struct {
		Amount        int64
		Number        *string
		InvoiceNumber *string
	}](ctx, `select credit.amount, note.number, invoice.number as invoice_number
		from public.billing_account_credits credit
		left join public.billing_credit_notes note on note.id = credit.credit_note_id
		left join public.billing_invoices invoice on invoice.id = credit.invoice_id
		where credit.billing_account_id = ? order by credit.id`, account)
	if err != nil {
		return nil, err
	}
	var used int64
	for _, row := range rows {
		if row.Amount < 0 {
			used -= row.Amount
		}
	}
	sources := []string{}
	for _, row := range rows {
		if row.Amount <= 0 {
			continue
		}
		left := row.Amount - used
		used = max(0, used-row.Amount)
		source := row.Number
		if source == nil && row.InvoiceNumber != nil {
			text := "the overpayment of " + *row.InvoiceNumber
			source = &text
		}
		if left > 0 && source != nil {
			sources = append(sources, *source)
		}
	}
	if len(sources) == 0 {
		return []string{"earlier credit"}, nil
	}

	return sources, nil
}

// draftTotals is InvoiceDrafter::totals: subtotal, tax at the account's rate, total, and
// the account's credit after tax as a last `credit` line.
func draftTotals(ctx context.Context, invoice, account int64) error {
	if _, err := db.Exec(ctx, `delete from public.billing_invoice_lines where invoice_id = ? and kind = 'credit'`, invoice); err != nil {
		return err
	}
	subtotal, err := db.SelectOne[int64](ctx, `select coalesce(sum(amount), 0)::bigint from public.billing_invoice_lines where invoice_id = ?`, invoice)
	if err != nil {
		return err
	}
	rates, err := db.Select[struct {
		Name        string
		BasisPoints int64
	}](ctx, `select rate.name, rate.basis_points from public.billing_accounts account
		join public.billing_tax_rates rate on rate.id = account.billing_tax_rate_id where account.id = ?`, account)
	if err != nil {
		return err
	}
	var tax int64
	var rateName *string
	var basisPoints *int64
	if len(rates) > 0 {
		tax = moneyDivide(subtotal*rates[0].BasisPoints, 10_000)
		rateName, basisPoints = &rates[0].Name, &rates[0].BasisPoints
	}
	total := subtotal + tax
	balance, err := db.SelectOne[int64](ctx, `select greatest(0, coalesce(sum(amount), 0))::bigint from public.billing_account_credits where billing_account_id = ?`, account)
	if err != nil {
		return err
	}
	credit := min(max(0, total), balance)
	if credit > 0 {
		sources, err := creditSources(ctx, account)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.billing_invoice_lines (invoice_id, position, kind, description, quantity, unit_price, amount)
			values (?, (select coalesce(max(position), 0) + 1 from public.billing_invoice_lines where invoice_id = ?), 'credit', ?, 1, null, ?)`,
			invoice, invoice, "Credit from "+strings.Join(sources, ", "), -credit); err != nil {
			return err
		}
	}
	_, err = db.Exec(ctx, `update public.billing_invoices set tax_rate_name = ?, tax_basis_points = ?, subtotal = ?, tax = ?, total = ?,
		credit_applied = ?, amount_due = ?, updated_at = ? where id = ?`,
		rateName, basisPoints, subtotal, tax, total, credit, total-credit, laravelNow(ctx), invoice)

	return err
}

// laravelNow is `now()` as Laravel writes it, to the second.
func laravelNow(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }

// fillDraft is InvoiceDrafter::fill: the lines the records give, then the adjustments
// renumbered after them, each organization's usage, and the totals.
func fillDraft(ctx context.Context, invoice, account int64, month time.Time) error {
	if _, err := db.Exec(ctx, `delete from public.billing_invoice_lines where invoice_id = ? and kind <> 'adjustment'`, invoice); err != nil {
		return err
	}
	adjustments, err := db.Select[int64](ctx, `select id from public.billing_invoice_lines where invoice_id = ? order by position`, invoice)
	if err != nil {
		return err
	}
	lines, err := computeLines(ctx, account, month)
	if err != nil {
		return err
	}
	position := 0
	for _, line := range lines {
		position++
		if _, err := db.Exec(ctx, `insert into public.billing_invoice_lines
			(invoice_id, position, kind, description, quantity, unit_price, amount, period_start, period_end, plan_assignment_id, note)
			values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, invoice, position, line.Kind, line.Description, line.Quantity, line.UnitPrice,
			line.Amount, line.PeriodStart, line.PeriodEnd, line.Assignment, line.Note); err != nil {
			return err
		}
	}
	for _, adjustment := range adjustments {
		position++
		if _, err := db.Exec(ctx, `update public.billing_invoice_lines set position = ? where id = ?`, position, adjustment); err != nil {
			return err
		}
	}
	if _, err := db.Exec(ctx, `delete from public.billing_invoice_usage where invoice_id = ?`, invoice); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `insert into public.billing_invoice_usage (invoice_id, organization_uuid, organization_name, kind, count)
		select ?, organization_uuid, organization_name, kind, count from public.billing_usage_shares
		where billing_account_id = ? and month::date = ?::date order by organization_name`, invoice, account, month.Format(time.DateOnly)); err != nil {
		return err
	}

	return draftTotals(ctx, invoice, account)
}

// endOverdueTrial is InvoiceDrafter::endOverdueTrial: a limited trial past its end that
// the hourly run has not ended yet ends now, so a draft charges the days after it.
func endOverdueTrial(ctx context.Context, account int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		open, err := currentAssignment(ctx, account)
		if err != nil || open == nil || open.Kind != "trial" || open.TrialEnds == nil {
			return err
		}
		now := date.Now(ctx)
		if open.TrialEnds.After(now) {
			return nil
		}
		rows, err := db.Select[accountRow](ctx, `select `+accountColumns+` from public.billing_accounts account where account.id = ?`, account)
		if err != nil || len(rows) == 0 {
			return err
		}
		at := *open.TrialEnds
		if now.Before(at) {
			at = now
		}

		return finishTrial(ctx, &rows[0], open, "trial_reached_end", nil, at)
	})
}

// lockedDraft is InvoiceDrafter::lockedDraft: an issued invoice cannot change.
func lockedDraft(ctx context.Context, invoice int64) error {
	status, err := db.SelectOne[string](ctx, `select status from public.billing_invoices where id = ? for update`, invoice)
	if err != nil {
		return err
	}
	if status == "issued" {
		return input.Refuse(api.Message(http.StatusConflict, "This invoice is issued and cannot change. Issue a credit note instead."))
	}

	return nil
}

func invoiceSubject(invoice invoiceRow) *audit.Subject {
	return &audit.Subject{Type: invoiceClass, ID: invoice.ID, UUID: invoice.UUID}
}

// reloaded is the invoice as it now is.
func reloaded(ctx context.Context, id int64) (invoiceRow, error) {
	rows, err := invoicesWhere(ctx, `invoice.id = ?`, id)
	if err != nil {
		return invoiceRow{}, err
	}

	return rows[0], nil
}

// writeInvoice runs a change in a transaction and answers with the invoice's page, or
// with the refusal the change returned.
func writeInvoice(r *web.Request, status int, change func(ctx context.Context) (int64, error)) *web.Response {
	var id int64
	err := changed(r, func(ctx context.Context) error {
		var err error
		id, err = change(ctx)
		return err
	})
	if refused := input.AnswerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}
	invoice, err := reloaded(r, id)
	if err != nil {
		return web.Fail(err)
	}

	return platformInvoiceAnswer(r, invoice, status)
}

// DraftInvoice drafts an account's invoice for a month now, before its usage is final,
// with a note (`v1.admin.billing-accounts.invoices.store`).
func DraftInvoice(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"month", "required|date_format:Y-m"}, {"note", "required|string|max:1000"}}); invalid.Any() {
		return invalid.Response()
	}
	text, _ := fields.Values["month"].(string)
	month, _ := time.Parse("2006-01", text)
	note, _ := fields.Values["note"].(string)
	if month.After(monthStart(date.Now(r))) {
		invalid := &api.Invalid{}
		invalid.Add("month", "A month that has not started cannot be invoiced.")
		return invalid.Response()
	}
	if err := endOverdueTrial(r, account.ID); err != nil {
		return web.Fail(err)
	}

	return writeInvoice(r, http.StatusCreated, func(ctx context.Context) (int64, error) {
		rows, err := db.Select[accountRow](ctx, `select `+accountColumns+` from public.billing_accounts account where account.id = ? for update`, account.ID)
		if err != nil {
			return 0, err
		}
		locked := rows[0]
		end := month.AddDate(0, 1, 0)
		planned, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.billing_plan_assignments where billing_account_id = ?
			and started_at < ? and (ended_at is null or ended_at > ?))`, locked.ID, end, month)
		if err != nil {
			return 0, err
		}
		if !planned {
			invalid := &api.Invalid{}
			invalid.Add("month", fmt.Sprintf("%s had no plan in %s, so there is nothing to invoice.", locked.Name, month.Format("January 2006")))
			return 0, input.Refuse(invalid.Response())
		}
		taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.billing_invoices where billing_account_id = ? and month = ?::date)`,
			locked.ID, month.Format(time.DateOnly))
		if err != nil {
			return 0, err
		}
		if taken {
			return 0, input.Refuse(api.Message(http.StatusConflict, fmt.Sprintf("%s already has an invoice for %s.", locked.Name, month.Format("January 2006"))))
		}
		final, err := usageFinal(ctx, month)
		if err != nil {
			return 0, err
		}
		now := laravelNow(ctx)
		id, err := db.SelectOne[int64](ctx, `insert into public.billing_invoices (uuid, billing_account_id, month, status, usage_incomplete, draft_note,
				currency, payment_status, drafted_by, drafted_at, created_at, updated_at)
			values (?, ?, ?::date, 'draft', ?, ?, ?, 'pending', ?, ?, ?, ?) returning id`,
			str.UUID(), locked.ID, month.Format(time.DateOnly), !final, note, config(ctx).Currency, user.ID, now, now, now)
		if err != nil {
			return 0, err
		}
		if err := fillDraft(ctx, id, locked.ID, month); err != nil {
			return 0, err
		}
		invoice, err := reloaded(ctx, id)
		if err != nil {
			return 0, err
		}

		return id, audit.Record(ctx, audit.Entry{Action: "billing_invoice.drafted", Actor: &user.ID, Subject: invoiceSubject(invoice),
			Details: map[string]any{"billing_account_uuid": locked.UUID, "month": month.Format(time.DateOnly), "usage_incomplete": !final, "note": note}})
	})
}

// RecalculateInvoice rebuilds a draft from the records, keeping its adjustments
// (`v1.admin.billing.invoices.recalculate`).
func RecalculateInvoice(r *web.Request) *web.Response {
	invoice, refused := platformInvoice(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	if err := endOverdueTrial(r, invoice.AccountID); err != nil {
		return web.Fail(err)
	}

	return writeInvoice(r, http.StatusOK, func(ctx context.Context) (int64, error) {
		if err := lockedDraft(ctx, invoice.ID); err != nil {
			return 0, err
		}
		final, err := usageFinal(ctx, invoice.Month)
		if err != nil {
			return 0, err
		}
		if final {
			if _, err := db.Exec(ctx, `update public.billing_invoices set usage_incomplete = false, updated_at = ? where id = ? and usage_incomplete`,
				laravelNow(ctx), invoice.ID); err != nil {
				return 0, err
			}
		}
		if err := fillDraft(ctx, invoice.ID, invoice.AccountID, invoice.Month); err != nil {
			return 0, err
		}

		return invoice.ID, audit.Record(ctx, audit.Entry{Action: "billing_invoice.adjusted", Actor: &user.ID, Subject: invoiceSubject(*invoice),
			Details: map[string]any{"change": "recalculated"}})
	})
}

// AddAdjustment puts a charge (positive) or credit (negative) on a draft, with a note
// (`v1.admin.billing.invoices.adjustments.store`).
func AddAdjustment(r *web.Request) *web.Response {
	invoice, refused := platformInvoice(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"description", "required|string|max:255"},
		{"amount", "required|integer|between:-1000000000000,1000000000000|not_in:0"}, {"note", "required|string|max:1000"}}); invalid.Any() {
		return invalid.Response()
	}
	description, _ := fields.Values["description"].(string)
	note, _ := fields.Values["note"].(string)
	amount := integerOf(fields.Values["amount"])

	return writeInvoice(r, http.StatusOK, func(ctx context.Context) (int64, error) {
		if err := lockedDraft(ctx, invoice.ID); err != nil {
			return 0, err
		}
		line, err := db.SelectOne[int64](ctx, `insert into public.billing_invoice_lines
				(invoice_id, position, kind, description, quantity, unit_price, amount, note, created_by)
			values (?, (select coalesce(max(position), 0) + 1 from public.billing_invoice_lines where invoice_id = ?), 'adjustment', ?, 1, ?, ?, ?, ?)
			returning id`, invoice.ID, invoice.ID, description, amount, amount, note, user.ID)
		if err != nil {
			return 0, err
		}
		if err := draftTotals(ctx, invoice.ID, invoice.AccountID); err != nil {
			return 0, err
		}

		return invoice.ID, audit.Record(ctx, audit.Entry{Action: "billing_invoice.adjusted", Actor: &user.ID, Subject: invoiceSubject(*invoice),
			Details: map[string]any{"change": "adjustment_added", "line_id": line, "description": description, "amount": amount, "note": note}})
	})
}

// RemoveAdjustment takes an adjustment off a draft (`v1.admin.billing.invoices.adjustments.destroy`).
func RemoveAdjustment(r *web.Request) *web.Response {
	invoice, refused := platformInvoice(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	lines, err := db.Select[struct {
		ID          int64
		Kind        string
		Description string
		Amount      int64
	}](r, `select id, kind, description, amount from public.billing_invoice_lines where invoice_id = ? and id = ?`, invoice.ID, phpInt(r.PathValue("line")))
	if err != nil {
		return web.Fail(err)
	}
	if len(lines) == 0 {
		return api.Message(http.StatusNotFound, "No query results for model [App\\Domain\\Billing\\Models\\InvoiceLine].")
	}
	line := lines[0]

	return writeInvoice(r, http.StatusOK, func(ctx context.Context) (int64, error) {
		if err := lockedDraft(ctx, invoice.ID); err != nil {
			return 0, err
		}
		if line.Kind != "adjustment" {
			return 0, input.Refuse(api.Message(http.StatusNotFound, ""))
		}
		if _, err := db.Exec(ctx, `delete from public.billing_invoice_lines where id = ?`, line.ID); err != nil {
			return 0, err
		}
		if err := draftTotals(ctx, invoice.ID, invoice.AccountID); err != nil {
			return 0, err
		}

		return invoice.ID, audit.Record(ctx, audit.Entry{Action: "billing_invoice.adjusted", Actor: &user.ID, Subject: invoiceSubject(*invoice),
			Details: map[string]any{"change": "adjustment_removed", "description": line.Description, "amount": line.Amount}})
	})
}

// integerOf is a validated `integer` field as PHP's (int) reads it.
func integerOf(value php.Value) int64 {
	switch typed := value.(type) {
	case php.Int:
		return int64(typed)
	case php.Float:
		return int64(typed)
	case string:
		return int64(phpInt(strings.TrimSpace(typed)))
	case bool:
		if typed {
			return 1
		}
	}

	return 0
}

// RecordPayment records a payment made another way, such as a bank transfer, whether or
// not cards are on (`v1.admin.billing.invoices.payments.store`; Payments::recordOutside).
func RecordPayment(r *web.Request) *web.Response {
	invoice, refused := platformInvoice(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"amount", "required|integer|min:1"}, {"note", "required|string|max:1000"}}); invalid.Any() {
		return invalid.Response()
	}
	amount := integerOf(fields.Values["amount"])
	note, _ := fields.Values["note"].(string)

	return writeInvoice(r, http.StatusCreated, func(ctx context.Context) (int64, error) {
		if _, err := db.Select[int64](ctx, `select id from public.billing_invoices where id = ? for update`, invoice.ID); err != nil {
			return 0, err
		}
		locked, err := reloaded(ctx, invoice.ID)
		if err != nil {
			return 0, err
		}
		if locked.Status != "issued" {
			return 0, input.Refuse(api.Message(http.StatusConflict, "Only an issued invoice takes payments."))
		}
		if amount < 1 || amount > locked.Outstanding {
			message := "Nothing is owed on this invoice."
			if locked.Outstanding > 0 {
				message = fmt.Sprintf("Enter an amount above 0 and up to %s, what is still owed.", moneyFormat(locked.Outstanding))
			}
			invalid := &api.Invalid{}
			invalid.Add("amount", message)
			return 0, input.Refuse(invalid.Response())
		}
		now := laravelNow(ctx)
		payment := str.UUID()
		if _, err := db.Exec(ctx, `insert into public.billing_payments (uuid, invoice_id, amount, method, status, note, recorded_by, status_at, created_at, updated_at)
			values (?, ?, ?, 'outside', 'succeeded', ?, ?, ?, ?, ?)`, payment, locked.ID, amount, note, user.ID, now, now, now); err != nil {
			return 0, err
		}
		if err := settle(ctx, locked.ID); err != nil {
			return 0, err
		}
		if err := audit.Record(ctx, audit.Entry{Action: "billing_invoice.payment_recorded", Actor: &user.ID, Subject: invoiceSubject(locked),
			Details: map[string]any{"amount": amount, "note": note}}); err != nil {
			return 0, err
		}
		_, err = sendNotice(ctx, locked.AccountID, "receipt", "payment:"+payment, BillingMail{Kind: "receipt", AccountUUID: locked.AccountUUID,
			AccountName: locked.AccountName, InvoiceUUID: locked.UUID, InvoiceNumber: textOrEmpty(locked.Number), Currency: locked.Currency, Amount: amount})

		return locked.ID, err
	})
}

// settle is Payments::settle: an invoice paid in full is marked paid (paid_outside when
// the last payment was), its Checkout pages still open are closed once the change
// commits, and the account's past-due flag is brought up to date. One already settled,
// credited included, keeps its status.
func settle(ctx context.Context, invoice int64) error {
	locked, err := reloaded(ctx, invoice)
	if err != nil {
		return err
	}
	if locked.PaymentStatus != "paid" && locked.PaymentStatus != "paid_outside" && locked.PaymentStatus != "credited" {
		owed, err := db.SelectOne[int64](ctx, `select (? - coalesce((select sum(applied) from public.billing_credit_notes where invoice_id = ?), 0)
			- coalesce((select sum(amount) from public.billing_payments where invoice_id = ? and status = 'succeeded'), 0))::bigint`,
			locked.AmountDue, invoice, invoice)
		if err != nil {
			return err
		}
		if owed <= 0 {
			if _, err := db.Exec(ctx, `update public.billing_invoices set payment_status = case when (select method from public.billing_payments
					where invoice_id = ? and status = 'succeeded' order by status_at desc nulls last, id desc limit 1) = 'outside' then 'paid_outside' else 'paid' end,
				updated_at = ? where id = ?`, invoice, laravelNow(ctx), invoice); err != nil {
				return err
			}
			if locked, err = reloaded(ctx, invoice); err != nil {
				return err
			}
		}
	}
	if locked.Outstanding <= 0 {
		if err := later(ctx, func(ctx context.Context) error { return ExpireCheckouts(ctx, invoice) }); err != nil {
			return err
		}
	}

	return refreshPastDue(ctx, locked.AccountID)
}

// refreshPastDue is Payments::refreshPastDue: past due from the first day an issued
// invoice is unpaid after its due date, cleared once none is.
func refreshPastDue(ctx context.Context, account int64) error {
	return refreshPastDueAt(ctx, account, date.Now(ctx))
}

// refreshPastDueAt is Payments::refreshPastDue as of a time: billing:payment-reminders
// runs as of `--now`.
func refreshPastDueAt(ctx context.Context, account int64, now time.Time) error {
	overdue, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.billing_invoices invoice where invoice.billing_account_id = ?
		and invoice.status = 'issued' and invoice.payment_status in ('pending', 'failed') and invoice.due_at < ?
		and invoice.amount_due - coalesce((select sum(applied) from public.billing_credit_notes where invoice_id = invoice.id), 0)
			- coalesce((select sum(amount) from public.billing_payments where invoice_id = invoice.id and status = 'succeeded'), 0) > 0)`, account, now)
	if err != nil {
		return err
	}
	if overdue {
		_, err = db.Exec(ctx, `update public.billing_accounts set past_due_since = ?, updated_at = ? where id = ? and past_due_since is null`,
			now.UTC().Truncate(time.Second), laravelNow(ctx), account)
	} else {
		_, err = db.Exec(ctx, `update public.billing_accounts set past_due_since = null, updated_at = ? where id = ? and past_due_since is not null`,
			laravelNow(ctx), account)
	}

	return err
}

// textOrEmpty is PHP's (string) of a nullable string.
func textOrEmpty(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
