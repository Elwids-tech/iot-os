package billing

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// Invoices for platform staff (spec 029 FR-031 to FR-036): every account's, drafts
// included, with what is for administrators only, and which ended months still wait
// for final usage.

// PlatformInvoices lists invoices, newest month first (`v1.admin.billing.invoices.index`).
func PlatformInvoices(r *web.Request) *web.Response {
	if _, refused := billingStaff(r); refused != nil {
		return refused
	}
	if invalid := rules.Validate(queryObject(r), [][2]string{
		{"status", "nullable|in:draft,issued"}, {"month", "nullable|date_format:Y-m"}, {"account", "nullable|uuid"},
		{"payment_status", "nullable|in:pending,paid,failed,credited,paid_outside"}, {"unpaid", "nullable|boolean"},
	}); invalid.Any() {
		return invalid.Response()
	}
	query := api.Query(r)
	text := func(key string) string {
		value, _ := query[key].(string)

		return strings.Trim(value, " \t\n\r\x00\x0B")
	}
	where, args := `true`, []any{}
	if status := text("status"); status != "" {
		where, args = where+` and invoice.status = ?`, append(args, status)
	}
	if month := text("month"); month != "" {
		where, args = where+` and invoice.month = ?::date`, append(args, month+"-01")
	}
	if account := text("account"); account != "" {
		where, args = where+` and account.uuid = ?::uuid and account.deleted_at is null`, append(args, account)
	}
	if status := text("payment_status"); status != "" {
		where, args = where+` and invoice.status = 'issued' and invoice.payment_status = ?`, append(args, status)
	}
	if unpaid := text("unpaid"); unpaid == "1" || strings.EqualFold(unpaid, "true") || strings.EqualFold(unpaid, "on") || strings.EqualFold(unpaid, "yes") {
		where += ` and invoice.status = 'issued' and invoice.payment_status in ('pending', 'failed')`
	}
	perPage, page := perPageOf(r, 25), api.PageNumber(r)
	total, err := db.SelectOne[int](r, `select count(*)`+invoiceFrom+` where `+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := invoicesWhere(r, where+` order by invoice.month desc, invoice.number, invoice.id limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	list := make([]InvoiceResource, len(rows))
	for i, row := range rows {
		list[i] = row.resource()
	}

	return web.JSON(api.Paginate(r, list, total, page, perPage))
}

// waitingInvoice is an account whose invoice for an ended month waits for final usage.
type waitingInvoice struct {
	BillingAccount AccountNamed `json:"billing_account"`
	Month          string       `json:"month"`
	WaitingSince   string       `json:"waiting_since"`
	Overdue        bool         `json:"overdue"`
}

// WaitingInvoices lists the accounts whose invoice for an ended month waits for final
// usage, for every month or one (`v1.admin.billing.invoices.waiting`; InvoiceDrafter::waiting).
func WaitingInvoices(r *web.Request) *web.Response {
	if _, refused := billingStaff(r); refused != nil {
		return refused
	}
	if invalid := rules.Validate(queryObject(r), [][2]string{{"month", "nullable|date_format:Y-m"}}); invalid.Any() {
		return invalid.Response()
	}
	now := date.Now(r)
	var months []time.Time
	if text, _ := api.Query(r)["month"].(string); strings.TrimSpace(text) != "" {
		month, _ := time.Parse("2006-01", strings.TrimSpace(text))
		months = []time.Time{month}
	} else {
		first, err := db.SelectOne[*time.Time](r, `select min(started_at) from public.billing_plan_assignments`)
		if err != nil {
			return web.Fail(err)
		}
		if first != nil {
			for month, current := monthStart(*first), monthStart(now); month.Before(current); month = month.AddDate(0, 1, 0) {
				months = append(months, month)
			}
		}
	}
	waiting := []waitingInvoice{}
	for _, month := range months {
		end := month.AddDate(0, 1, 0)
		if end.After(now) {
			continue
		}
		final, err := usageFinal(r, month)
		if err != nil {
			return web.Fail(err)
		}
		if final {
			continue
		}
		accounts, err := db.Select[AccountNamed](r, `select account.uuid::text as uuid, account.name from public.billing_accounts account
			where account.deleted_at is null
				and exists (select 1 from public.billing_plan_assignments assignment where assignment.billing_account_id = account.id
					and assignment.started_at < ? and (assignment.ended_at is null or assignment.ended_at > ?))
				and not exists (select 1 from public.billing_invoices invoice where invoice.billing_account_id = account.id and invoice.month = ?::date)
			order by account.name`, end, month, month.Format(time.DateOnly))
		if err != nil {
			return web.Fail(err)
		}
		overdue := !end.AddDate(0, 0, config(r).InvoiceWaitDays).After(now)
		for _, account := range accounts {
			waiting = append(waiting, waitingInvoice{account, month.Format(time.DateOnly), api.Time(end), overdue})
		}
	}

	return web.JSON(map[string]any{"data": waiting})
}

// platformInvoice is the invoice the path names; route binding answers before the
// permission is checked.
func platformInvoice(r *web.Request) (*invoiceRow, *web.Response) {
	invoice, refused := boundInvoice(r)
	if refused != nil {
		return nil, refused
	}
	if _, refused := billingStaff(r); refused != nil {
		return nil, refused
	}

	return invoice, nil
}

// boundInvoice is the `{invoice}` the path names, before any check: a form request
// validates between the two.
func boundInvoice(r *web.Request) (*invoiceRow, *web.Response) {
	uuid := r.PathValue("invoice")
	rows, err := invoicesWhere(r, `invoice.uuid = ?::uuid`, uuid)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(rows) == 0 {
		// Route binding answers before the no-store middleware.
		return nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+invoiceClass+"] "+uuid))
	}

	return &rows[0], nil
}

// PlatformInvoice shows an invoice with its history (`v1.admin.billing.invoices.show`).
func PlatformInvoice(r *web.Request) *web.Response {
	invoice, refused := platformInvoice(r)
	if refused != nil {
		return refused
	}

	return platformInvoiceAnswer(r, *invoice, http.StatusOK)
}

func platformInvoiceAnswer(ctx context.Context, invoice invoiceRow, status int) *web.Response {
	detail, err := invoiceDetail(ctx, invoice, false, func() ([]any, error) { return invoiceHistory(ctx, invoice) })
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": detail}).WithStatus(status)
}

// PlatformInvoiceCSV downloads an invoice as CSV (`v1.admin.billing.invoices.csv`).
func PlatformInvoiceCSV(r *web.Request) *web.Response {
	invoice, refused := platformInvoice(r)
	if refused != nil {
		return refused
	}
	body, err := invoiceCSV(r, *invoice)
	if err != nil {
		return web.Fail(err)
	}

	return download(body, invoice.filename()+".csv", "text/csv; charset=utf-8")
}

// platformCreditNote is the credit note the path names; route binding answers before the
// permission is checked.
func platformCreditNote(r *web.Request) (*creditNoteRow, *web.Response) {
	uuid := r.PathValue("creditNote")
	rows, err := db.Select[creditNoteRow](r, `select `+creditNoteColumns+` where note.uuid = ?::uuid`, uuid)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(rows) == 0 {
		return nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+creditNoteClass+"] "+uuid))
	}
	if _, refused := billingStaff(r); refused != nil {
		return nil, refused
	}

	return &rows[0], nil
}

// PlatformCreditNoteCSV downloads a credit note as CSV (`v1.admin.billing.credit-notes.csv`).
func PlatformCreditNoteCSV(r *web.Request) *web.Response {
	note, refused := platformCreditNote(r)
	if refused != nil {
		return refused
	}

	return download(creditNoteCSV(*note), note.Number+".csv", "text/csv; charset=utf-8")
}

// InvoiceEvent is one entry of an invoice's history.
type InvoiceEvent struct {
	At          string       `json:"at"`
	Action      string       `json:"action"`
	Actor       *EventPerson `json:"actor"`
	Description *string      `json:"description"`
	Amount      *int64       `json:"amount"`
	Note        *string      `json:"note"`
	Number      *string      `json:"number"`
}

// EventPerson is who did something, by id and name.
type EventPerson struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

var invoiceActions = map[string]string{
	"billing_invoice.drafted": "drafted", "billing_invoice.issued": "issued", "billing_credit_note.issued": "credit_note_issued",
	"billing_invoice.payment_recorded": "payment_recorded", "billing_invoice.payment_succeeded": "payment_succeeded",
	"billing_invoice.payment_failed": "payment_failed", "billing_invoice.payment_amount_mismatch": "payment_amount_mismatch",
	"billing_invoice.overpaid": "overpaid",
}

// invoiceHistory is InvoiceHistory::for: drafting, adjustments, issuing, credit notes and
// payments, newest first, at most 100.
func invoiceHistory(ctx context.Context, invoice invoiceRow) ([]any, error) {
	notes, err := db.Select[struct {
		UUID   string
		Number string
	}](ctx, `select uuid::text as uuid, number from public.billing_credit_notes where invoice_id = ?`, invoice.ID)
	if err != nil {
		return nil, err
	}
	numbers := map[string]string{}
	uuids := []string{}
	for _, note := range notes {
		numbers[note.UUID] = note.Number
		uuids = append(uuids, note.UUID)
	}
	events, err := db.Select[struct {
		Event       string
		CauserID    *int64
		ActorName   *string
		SubjectUUID *string
		Properties  *string
		CreatedAt   time.Time
	}](ctx, `select event.event, event.causer_id, person.name as actor_name, event.subject_uuid::text as subject_uuid,
			event.properties::text as properties, event.created_at
		from public.activity_log event left join public.users person on person.id = event.causer_id
		where (event.subject_uuid = ?::uuid and event.event in ('billing_invoice.drafted', 'billing_invoice.adjusted', 'billing_invoice.issued',
				'billing_invoice.payment_recorded', 'billing_invoice.payment_succeeded', 'billing_invoice.payment_failed',
				'billing_invoice.payment_amount_mismatch', 'billing_invoice.overpaid'))
			or (event.subject_uuid::text = any(?::text[]) and event.event = 'billing_credit_note.issued')
		order by event.created_at desc, event.id desc limit 100`, invoice.UUID, "{"+strings.Join(uuids, ",")+"}")
	if err != nil {
		return nil, err
	}
	history := make([]any, 0, len(events))
	for _, event := range events {
		details := php.NewObject()
		if event.Properties != nil {
			if decoded, ok := php.Decode([]byte(*event.Properties)); ok {
				if object, isObject := php.ObjectOf(decoded); isObject {
					details = object
				}
			}
		}
		action, known := invoiceActions[event.Event]
		if !known {
			action = "recalculated"
			if change, _ := details.Values["change"].(string); change == "adjustment_added" || change == "adjustment_removed" {
				action = change
			}
		}
		entry := InvoiceEvent{At: api.Time(event.CreatedAt), Action: action, Description: detailText(details, "description")}
		if event.CauserID != nil && event.ActorName != nil {
			entry.Actor = &EventPerson{*event.CauserID, *event.ActorName}
		}
		if entry.Amount = detailInt(details, "amount"); entry.Amount == nil {
			entry.Amount = detailInt(details, "received")
		}
		if entry.Note = detailText(details, "note"); entry.Note == nil {
			entry.Note = detailText(details, "reason")
		}
		switch action {
		case "issued":
			entry.Number = detailText(details, "number")
		case "credit_note_issued":
			if event.SubjectUUID != nil {
				if number, has := numbers[*event.SubjectUUID]; has {
					entry.Number = &number
				}
			}
		}
		history = append(history, entry)
	}

	return history, nil
}

// detailText is `isset($details[key]) ? (string) $details[key] : null`.
func detailText(details *php.Object, key string) *string {
	value, set := details.Values[key]
	if !set || value == nil {
		return nil
	}
	text := phpScalarText(value)

	return &text
}

// detailInt is `isset($details[key]) ? (int) $details[key] : null`.
func detailInt(details *php.Object, key string) *int64 {
	value, set := details.Values[key]
	if !set || value == nil {
		return nil
	}
	var number int64
	switch typed := value.(type) {
	case php.Int:
		number = int64(typed)
	case php.Float:
		number = int64(typed)
	case bool:
		if typed {
			number = 1
		}
	case string:
		number = int64(phpInt(typed))
	}

	return &number
}

func phpScalarText(value php.Value) string {
	switch typed := value.(type) {
	case string:
		return typed
	case php.Int:
		return strconv.FormatInt(int64(typed), 10)
	case php.Float:
		return php.FormatFloat(float64(typed))
	case bool:
		if typed {
			return "1"
		}
		return ""
	}

	return "Array"
}
