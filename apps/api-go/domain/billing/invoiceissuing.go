package billing

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/outbox"
	"app/support/php"
	"app/support/rules"
)

// Issuing a draft and giving credit on an issued invoice (spec 029 FR-034 to FR-036;
// InvoiceIssuer, CreditNotes): each numbered in its own sequence without gaps, fixed for
// good, and mailed with its PDF to the billing contact and each owner.

// lineShape is what makes two lines the same to InvoiceDrafter::linesCurrent.
type lineShape struct {
	Kind                   string
	Quantity               float64
	UnitPrice              int64
	Priced                 bool
	Amount                 int64
	PeriodStart, PeriodEnd string
	Assignment             int64
}

// linesCurrent is InvoiceDrafter::linesCurrent: the draft's lines are still what the
// records give, adjustments and credit aside.
func linesCurrent(ctx context.Context, invoice invoiceRow) (bool, error) {
	stored, err := db.Select[lineShape](ctx, `select kind, quantity::float8 as quantity, coalesce(unit_price, 0) as unit_price, unit_price is not null as priced,
			amount, coalesce(period_start::text, '') as period_start, coalesce(period_end::text, '') as period_end, coalesce(plan_assignment_id, 0) as assignment
		from public.billing_invoice_lines where invoice_id = ? and kind not in ('adjustment', 'credit') order by position`, invoice.ID)
	if err != nil {
		return false, err
	}
	lines, err := computeLines(ctx, invoice.AccountID, invoice.Month)
	if err != nil {
		return false, err
	}
	now := make([]lineShape, len(lines))
	for i, line := range lines {
		now[i] = lineShape{Kind: line.Kind, Quantity: float64(line.Quantity), Priced: line.UnitPrice != nil, Amount: line.Amount,
			PeriodStart: phpText(line.PeriodStart), PeriodEnd: phpText(line.PeriodEnd), Assignment: line.Assignment}
		if line.UnitPrice != nil {
			now[i].UnitPrice = *line.UnitPrice
		}
	}

	return slices.Equal(stored, now), nil
}

// nextNumber takes the next number of a sequence, whose row stays locked until the
// commit, so numbers have no gaps.
func nextNumber(ctx context.Context, sequence, prefix string) (string, error) {
	next, err := db.SelectOne[int64](ctx, `update public.billing_number_sequences set next = next + 1 where name = ? returning next - 1`, sequence)

	return fmt.Sprintf("%s%04d", prefix, next), err
}

func conflict(format string, args ...any) error {
	return input.Refuse(api.Message(http.StatusConflict, fmt.Sprintf(format, args...)))
}

// details is a snapshot as PHP's array cast stores it.
func details(fields ...any) string {
	object := php.NewObject()
	for i := 0; i < len(fields); i += 2 {
		object.Set(fields[i].(string), nullableValue(fields[i+1].(*string)))
	}

	return php.EncodeStored(object, false)
}

// IssueInvoice numbers and fixes a draft, then emails it (`v1.admin.billing.invoices.issue`).
func IssueInvoice(r *web.Request) *web.Response {
	invoice, refused := platformInvoice(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	// So that the records the draft is checked against include a trial past its end.
	if err := endOverdueTrial(r, invoice.AccountID); err != nil {
		return web.Fail(err)
	}
	// The notice and the charge go in with the invoice: a failure leaves the draft, and
	// asking again issues it once.
	var issued invoiceRow
	err := db.Transaction(r, func(ctx context.Context) error {
		if err := issueInvoice(ctx, invoice.ID, user.ID); err != nil {
			return err
		}
		var err error
		if issued, err = reloaded(ctx, invoice.ID); err != nil {
			return err
		}

		return announceInvoice(ctx, issued)
	})
	if refused := input.AnswerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}

	return platformInvoiceAnswer(r, issued, http.StatusOK)
}

// announceInvoice emails an invoice just issued and queues the charge of a saved card.
// Both jobs are queued with the transaction.
func announceInvoice(ctx context.Context, issued invoiceRow) error {
	due := ""
	if issued.DueAt != nil {
		due = day(*issued.DueAt)
	}
	if _, err := sendNoticeWithContact(ctx, issued.AccountID, "invoice_issued", "invoice:"+issued.UUID, BillingMail{Kind: "invoice",
		AccountUUID: issued.AccountUUID, AccountName: issued.AccountName, InvoiceUUID: issued.UUID, InvoiceNumber: phpText(issued.Number),
		Month: issued.Month.Format("January 2006"), Currency: issued.Currency, Amount: issued.Total, AmountDue: issued.AmountDue, DueAt: due}); err != nil {
		return err
	}
	// The saved card is charged by the worker; attempts 2 and 3 follow with the reminders.
	if !config(ctx).PaymentsEnabled() || issued.AmountDue <= 0 {
		return nil
	}
	account, err := accountByID(ctx, issued.AccountID, true)
	if err != nil || account == nil || account.PmType == nil {
		return err
	}
	return outbox.Dispatch(ctx, ChargeInvoice{Invoice: issued.ID, Attempt: 1})
}

// issueInvoice is InvoiceIssuer::issue's transaction.
func issueInvoice(ctx context.Context, id, actor int64) error {
	if _, err := db.Select[int64](ctx, `select id from public.billing_invoices where id = ? for update`, id); err != nil {
		return err
	}
	locked, err := reloaded(ctx, id)
	if err != nil {
		return err
	}
	if locked.Status == "issued" {
		return conflict("Invoice %s is already issued.", phpText(locked.Number))
	}
	// A draft of the running month is a preview: issued now, it would charge days to come
	// and leave the rest of the month's overage off every invoice (FR-031).
	month, ends, now := locked.Month.Format("January 2006"), locked.Month.AddDate(0, 1, 0), date.Now(ctx)
	if ends.After(now) {
		return conflict("%s has not ended. Its draft is a preview; issue it from %s.", month, day(ends))
	}
	// Drafted before the month's usage was final, it may lack what came in since (FR-031).
	final, err := usageFinal(ctx, locked.Month)
	if err != nil {
		return err
	}
	if locked.UsageIncomplete && final {
		return conflict("%s's usage is final now. Recalculate the draft, check it, then issue it.", month)
	}
	// The account row serializes its credit: two issues cannot spend it twice.
	if _, err := db.Select[int64](ctx, `select id from public.billing_accounts where id = ? for update`, locked.AccountID); err != nil {
		return err
	}
	current, err := linesCurrent(ctx, locked)
	if err != nil {
		return err
	}
	if !current {
		return conflict("%s's records changed since this draft was calculated. Recalculate the draft, check it, then issue it.", month)
	}
	if err := draftTotals(ctx, locked.ID, locked.AccountID); err != nil {
		return err
	}
	if locked, err = reloaded(ctx, id); err != nil {
		return err
	}
	if locked.Total < 0 {
		invalid := &api.Invalid{}
		invalid.Add("total", "The total is below 0. Reduce the credit adjustments; credit beyond a bill is given with a credit note.")

		return input.Refuse(invalid.Response())
	}

	settings, err := billingSettings(ctx)
	if err != nil {
		return err
	}
	number, err := nextNumber(ctx, "invoice", settings.InvoicePrefix)
	if err != nil {
		return err
	}
	at := laravelNow(ctx)
	if locked.CreditApplied > 0 {
		if _, err := db.Exec(ctx, `insert into public.billing_account_credits (billing_account_id, amount, invoice_id, created_at) values (?, ?, ?, ?)`,
			locked.AccountID, -locked.CreditApplied, locked.ID, at); err != nil {
			return err
		}
	}
	status := "pending"
	if locked.AmountDue == 0 {
		status = "paid"
	}
	operator := details("legal_name", settings.LegalName, "address", settings.Address, "tax_registration_number", settings.TaxRegistrationNumber,
		"invoice_footer", settings.InvoiceFooter)
	account := details("name", &locked.AccountName, "contact_email", locked.AccountEmail, "billing_address", locked.AccountAddress, "tax_number", locked.AccountTaxNumber)
	if _, err := db.Exec(ctx, `update public.billing_invoices set number = ?, status = 'issued', operator_details = ?, account_details = ?, issued_by = ?,
		issued_at = ?, due_at = ?, payment_status = ?, updated_at = ? where id = ?`, number, operator, account, actor, at,
		at.AddDate(0, 0, config(ctx).InvoiceDueDays), status, at, locked.ID); err != nil {
		return err
	}

	return audit.Record(ctx, audit.Entry{Action: "billing_invoice.issued", Actor: &actor, Subject: invoiceSubject(locked),
		Details: map[string]any{"billing_account_uuid": locked.AccountUUID, "number": number, "total": locked.Total, "amount_due": locked.AmountDue}})
}

// StoreCreditNote gives credit on an issued invoice
// (`v1.admin.billing.invoices.credit-notes.store`): it takes what it can off what the
// invoice still owes, and the rest becomes account credit for the next invoice.
func StoreCreditNote(r *web.Request) *web.Response {
	invoice, refused := platformInvoice(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"amount", "required|integer|min:1"}, {"reason", "required|string|max:1000"}}); invalid.Any() {
		return invalid.Response()
	}
	amount := integerOf(fields.Values["amount"])
	reason, _ := fields.Values["reason"].(string)

	// Everything that follows from the note is done with it: after a failure there is no
	// note, so asking again cannot make a second.
	var note CreditNoteResource
	err := changed(r, func(ctx context.Context) error {
		id, err := creditInvoice(ctx, invoice.ID, amount, reason, user.ID)
		if err != nil {
			return err
		}
		// An invoice credited in full is no longer owed: the account may stop being past
		// due (FR-043).
		if err := refreshPastDue(ctx, invoice.AccountID); err != nil {
			return err
		}
		credited, err := reloaded(ctx, invoice.ID)
		if err != nil {
			return err
		}
		if credited.Outstanding <= 0 {
			if err := later(ctx, func(ctx context.Context) error { return ExpireCheckouts(ctx, invoice.ID) }); err != nil {
				return err
			}
		}
		notes, err := creditNotesWhere(ctx, `note.id = ?`, id)
		if err != nil {
			return err
		}
		note = notes[0]
		_, err = sendNoticeWithContact(ctx, credited.AccountID, "credit_note_issued", "credit_note:"+note.UUID, BillingMail{Kind: "credit_note",
			AccountUUID: credited.AccountUUID, AccountName: credited.AccountName, InvoiceUUID: credited.UUID, InvoiceNumber: phpText(credited.Number),
			CreditNoteUUID: note.UUID, CreditNoteNumber: note.Number, Currency: credited.Currency, Amount: note.Amount, AmountDue: credited.Outstanding})

		return err
	})
	if refused := input.AnswerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": note}).WithStatus(http.StatusCreated)
}

// creditInvoice is CreditNotes::issue's transaction.
func creditInvoice(ctx context.Context, invoice, amount int64, reason string, actor int64) (int64, error) {
	if _, err := db.Select[int64](ctx, `select id from public.billing_invoices where id = ? for update`, invoice); err != nil {
		return 0, err
	}
	locked, err := reloaded(ctx, invoice)
	if err != nil {
		return 0, err
	}
	if locked.Status != "issued" {
		return 0, conflict("Only an issued invoice can have a credit note. Adjust the draft instead.")
	}
	if _, err := db.Select[int64](ctx, `select id from public.billing_accounts where id = ? for update`, locked.AccountID); err != nil {
		return 0, err
	}
	credited, err := db.SelectOne[int64](ctx, `select coalesce(sum(amount), 0)::bigint from public.billing_credit_notes where invoice_id = ?`, invoice)
	if err != nil {
		return 0, err
	}
	if creditable := locked.Total - credited; amount > creditable {
		invalid := &api.Invalid{}
		invalid.Add("amount", fmt.Sprintf("Enter an amount above 0 and up to %s, the part of the invoice not yet credited.", moneyFormat(max(0, creditable))))

		return 0, input.Refuse(invalid.Response())
	}
	settings, err := billingSettings(ctx)
	if err != nil {
		return 0, err
	}
	number, err := nextNumber(ctx, "credit_note", settings.CreditNotePrefix)
	if err != nil {
		return 0, err
	}
	applied, at, uuid := min(amount, locked.Outstanding), laravelNow(ctx), str.UUID()
	id, err := db.SelectOne[int64](ctx, `insert into public.billing_credit_notes (uuid, invoice_id, number, amount, applied, reason, issued_by, issued_at)
		values (?, ?, ?, ?, ?, ?, ?, ?) returning id`, uuid, invoice, number, amount, applied, reason, actor, at)
	if err != nil {
		return 0, err
	}
	if amount > applied {
		if _, err := db.Exec(ctx, `insert into public.billing_account_credits (billing_account_id, amount, credit_note_id, created_at) values (?, ?, ?, ?)`,
			locked.AccountID, amount-applied, id, at); err != nil {
			return 0, err
		}
	}
	if applied > 0 && applied == locked.Outstanding {
		if _, err := db.Exec(ctx, `update public.billing_invoices set payment_status = 'credited', updated_at = ? where id = ?`, at, invoice); err != nil {
			return 0, err
		}
	}

	return id, audit.Record(ctx, audit.Entry{Action: "billing_credit_note.issued", Actor: &actor, Subject: &audit.Subject{Type: creditNoteClass, ID: id, UUID: uuid},
		Details: map[string]any{"invoice_uuid": locked.UUID, "invoice_number": phpText(locked.Number), "amount": amount, "applied": applied, "reason": reason}})
}

// document is InvoiceDocumentMail: an issued invoice or credit note, its PDF attached.
func (m BillingMail) document(link string) (string, string) {
	subject := fmt.Sprintf("Invoice %s for %s: %s", m.InvoiceNumber, m.Month, m.AccountName)
	lead := fmt.Sprintf("Invoice %s for the billing account %s, for %s, is attached.", m.InvoiceNumber, m.AccountName, m.Month)
	label := "Total"
	if m.Kind == "credit_note" {
		subject = fmt.Sprintf("Credit note %s on invoice %s: %s", m.CreditNoteNumber, m.InvoiceNumber, m.AccountName)
		lead = fmt.Sprintf("Credit note %s on invoice %s for the billing account %s is attached.", m.CreditNoteNumber, m.InvoiceNumber, m.AccountName)
		label = "Credit"
	} else {
		link += "&invoice=" + m.InvoiceUUID
	}
	due := "Nothing"
	if m.AmountDue > 0 {
		due = m.Currency + " " + moneyFormat(m.AmountDue)
		if m.DueAt != "" {
			due += ", due " + m.DueAt
		}
	}

	// PHP's mailable has a public `amount`, which its view reads in place of the formatted
	// one, so the line is in minor units without a currency. It changes there first.
	return subject, strings.Join([]string{lead, label + ": " + m.Currency + " " + moneyFormat(m.Amount) + "\nStill to pay: " + due,
		"Open the billing account: " + link, "You receive this as the billing contact or an owner of this billing account."}, "\n\n") + "\n"
}

// attachments is the document's PDF, made when the email is sent: an issued document
// never changes, so it cannot go stale.
func (m BillingMail) attachments(ctx context.Context) ([]mail.Attachment, error) {
	var body []byte
	var name string
	switch m.Kind {
	case "invoice":
		rows, err := invoicesWhere(ctx, `invoice.uuid = ?::uuid`, m.InvoiceUUID)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("no invoice %s", m.InvoiceUUID)
		}
		if body, err = invoicePDF(ctx, rows[0]); err != nil {
			return nil, err
		}
		name = m.InvoiceNumber
	case "credit_note":
		rows, err := db.Select[creditNoteRow](ctx, `select `+creditNoteColumns+` where note.uuid = ?::uuid`, m.CreditNoteUUID)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("no credit note %s", m.CreditNoteUUID)
		}
		if body, err = creditNotePDF(ctx, rows[0]); err != nil {
			return nil, err
		}
		name = m.CreditNoteNumber
	default:
		return nil, nil
	}

	return []mail.Attachment{mail.AttachData(body, name+".pdf").WithMime("application/pdf")}, nil
}
