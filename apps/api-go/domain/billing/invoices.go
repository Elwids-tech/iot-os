package billing

import (
	"context"
	"encoding/json"
	"time"

	"go.laravel.com/db"

	"app/support/api"
	"app/support/php"
)

// Invoices and credit notes as InvoiceResource, InvoiceDetailResource and
// CreditNoteResource write them (spec 029 FR-032 to FR-036). Owners see issued invoices
// only, without what is for administrators.

const (
	invoiceClass    = `App\Domain\Billing\Models\Invoice`
	creditNoteClass = `App\Domain\Billing\Models\CreditNote`
)

// invoiceColumns reads an invoice with its account, what is still owed and whether a
// card or Checkout payment is pending (Invoice::outstanding, Invoice::paymentProcessing).
const invoiceColumns = `invoice.id, invoice.uuid::text as uuid, invoice.number, invoice.status, invoice.month,
	invoice.billing_account_id as account_id, account.uuid::text as account_uuid, account.name as account_name,
	account.contact_email as account_email, account.billing_address as account_address, account.tax_number as account_tax_number,
	invoice.usage_incomplete, invoice.currency, invoice.subtotal, invoice.tax, invoice.total, invoice.credit_applied, invoice.amount_due,
	case when invoice.status <> 'issued' then invoice.amount_due
		when invoice.payment_status in ('paid', 'paid_outside') then 0
		else greatest(0, invoice.amount_due
			- coalesce((select sum(note.applied) from public.billing_credit_notes note where note.invoice_id = invoice.id), 0)
			- coalesce((select sum(payment.amount) from public.billing_payments payment where payment.invoice_id = invoice.id and payment.status = 'succeeded'), 0))
	end as outstanding,
	invoice.due_at, invoice.payment_status,
	exists (select 1 from public.billing_payments payment where payment.invoice_id = invoice.id and payment.status = 'pending' and payment.method <> 'outside') as processing,
	invoice.drafted_at, invoice.issued_at, invoice.draft_note, invoice.tax_rate_name, invoice.tax_basis_points,
	invoice.operator_details::text as operator_details, invoice.account_details::text as account_details`

const invoiceFrom = ` from public.billing_invoices invoice join public.billing_accounts account on account.id = invoice.billing_account_id`

type invoiceRow struct {
	ID               int64
	UUID             string
	Number           *string
	Status           string
	Month            time.Time
	AccountID        int64
	AccountUUID      string
	AccountName      string
	AccountEmail     *string
	AccountAddress   *string
	AccountTaxNumber *string
	UsageIncomplete  bool
	Currency         string
	Subtotal         int64
	Tax              int64
	Total            int64
	CreditApplied    int64
	AmountDue        int64
	Outstanding      int64
	DueAt            *time.Time
	PaymentStatus    string
	Processing       bool
	DraftedAt        time.Time
	IssuedAt         *time.Time
	DraftNote        *string
	TaxRateName      *string
	TaxBasisPoints   *int64
	OperatorDetails  *string
	AccountDetails   *string
}

// AccountNamed is a billing account by its uuid and name.
type AccountNamed struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// InvoiceResource is an invoice in a list.
type InvoiceResource struct {
	UUID              string       `json:"uuid"`
	Number            *string      `json:"number"`
	Status            string       `json:"status"`
	Month             string       `json:"month"`
	BillingAccount    AccountNamed `json:"billing_account"`
	UsageIncomplete   bool         `json:"usage_incomplete"`
	Currency          string       `json:"currency"`
	Subtotal          int64        `json:"subtotal"`
	Tax               int64        `json:"tax"`
	Total             int64        `json:"total"`
	CreditApplied     int64        `json:"credit_applied"`
	AmountDue         int64        `json:"amount_due"`
	Outstanding       int64        `json:"outstanding"`
	DueAt             *string      `json:"due_at"`
	PaymentStatus     string       `json:"payment_status"`
	PaymentProcessing bool         `json:"payment_processing"`
	DraftedAt         string       `json:"drafted_at"`
	IssuedAt          *string      `json:"issued_at"`
}

func (row invoiceRow) resource() InvoiceResource {
	return InvoiceResource{UUID: row.UUID, Number: row.Number, Status: row.Status, Month: row.Month.Format(time.DateOnly),
		BillingAccount: AccountNamed{row.AccountUUID, row.AccountName}, UsageIncomplete: row.UsageIncomplete, Currency: row.Currency,
		Subtotal: row.Subtotal, Tax: row.Tax, Total: row.Total, CreditApplied: row.CreditApplied, AmountDue: row.AmountDue,
		Outstanding: row.Outstanding, DueAt: api.TimeOrNull(row.DueAt), PaymentStatus: row.PaymentStatus, PaymentProcessing: row.Processing,
		DraftedAt: api.Time(row.DraftedAt), IssuedAt: api.TimeOrNull(row.IssuedAt)}
}

// filename is PlatformInvoiceController::filename: the number, or the draft's month and account.
func (row invoiceRow) filename() string {
	if row.Number != nil {
		return *row.Number
	}

	return "draft-" + row.Month.Format("2006-01") + "-" + row.AccountUUID
}

func invoicesWhere(ctx context.Context, where string, args ...any) ([]invoiceRow, error) {
	return db.Select[invoiceRow](ctx, `select `+invoiceColumns+invoiceFrom+` where `+where, args...)
}

// CreditNoteResource is a credit note: `applied` came off its invoice, the rest became credit.
type CreditNoteResource struct {
	UUID    string `json:"uuid"`
	Number  string `json:"number"`
	Invoice struct {
		UUID   string  `json:"uuid"`
		Number *string `json:"number"`
	} `json:"invoice"`
	Currency string `json:"currency"`
	Amount   int64  `json:"amount"`
	Applied  int64  `json:"applied"`
	Reason   string `json:"reason"`
	IssuedAt string `json:"issued_at"`
}

type creditNoteRow struct {
	ID            int64
	UUID          string
	Number        string
	InvoiceID     int64
	InvoiceUUID   string
	InvoiceNumber *string
	InvoiceMonth  time.Time
	AccountID     int64
	Currency      string
	Amount        int64
	Applied       int64
	Reason        string
	IssuedAt      time.Time
}

const creditNoteColumns = `note.id, note.uuid::text as uuid, note.number, note.invoice_id, invoice.uuid::text as invoice_uuid,
	invoice.number as invoice_number, invoice.month as invoice_month, invoice.billing_account_id as account_id, invoice.currency,
	note.amount, note.applied, note.reason, note.issued_at
	from public.billing_credit_notes note join public.billing_invoices invoice on invoice.id = note.invoice_id`

func (row creditNoteRow) resource() CreditNoteResource {
	note := CreditNoteResource{UUID: row.UUID, Number: row.Number, Currency: row.Currency, Amount: row.Amount, Applied: row.Applied,
		Reason: row.Reason, IssuedAt: api.Time(row.IssuedAt)}
	note.Invoice.UUID, note.Invoice.Number = row.InvoiceUUID, row.InvoiceNumber

	return note
}

func creditNotesWhere(ctx context.Context, where string, args ...any) ([]CreditNoteResource, error) {
	rows, err := db.Select[creditNoteRow](ctx, `select `+creditNoteColumns+` where `+where, args...)
	if err != nil {
		return nil, err
	}
	notes := make([]CreditNoteResource, 0, len(rows))
	for _, row := range rows {
		notes = append(notes, row.resource())
	}

	return notes, nil
}

// InvoiceLine is one line of an invoice.
type InvoiceLine struct {
	ID          int64   `json:"id"`
	Position    int64   `json:"position"`
	Kind        string  `json:"kind"`
	Description string  `json:"description"`
	Quantity    float64 `json:"quantity"`
	UnitPrice   *int64  `json:"unit_price"`
	Amount      int64   `json:"amount"`
	PeriodStart *string `json:"period_start"`
	PeriodEnd   *string `json:"period_end"`
	Note        *string `json:"note"`
}

// InvoiceUsage is an organization's count of one kind on the invoice.
type InvoiceUsage struct {
	OrganizationUUID string `json:"organization_uuid"`
	OrganizationName string `json:"organization_name"`
	Kind             string `json:"kind"`
	Count            int64  `json:"count"`
}

// InvoicePayment is a card charge, a Checkout payment or a payment recorded by hand.
type InvoicePayment struct {
	UUID          string  `json:"uuid"`
	Method        string  `json:"method"`
	Amount        int64   `json:"amount"`
	Attempt       int64   `json:"attempt"`
	Status        string  `json:"status"`
	FailureReason *string `json:"failure_reason"`
	Note          *string `json:"note"`
	At            string  `json:"at"`
}

// InvoiceDetail is InvoiceDetailResource.
type InvoiceDetail struct {
	InvoiceResource
	DraftNote       *string              `json:"draft_note"`
	UsageFinal      bool                 `json:"usage_final"`
	TaxRateName     *string              `json:"tax_rate_name"`
	TaxBasisPoints  *int64               `json:"tax_basis_points"`
	OperatorDetails json.RawMessage      `json:"operator_details"`
	AccountDetails  json.RawMessage      `json:"account_details"`
	Lines           []InvoiceLine        `json:"lines"`
	Usage           []InvoiceUsage       `json:"usage"`
	CreditNotes     []CreditNoteResource `json:"credit_notes"`
	Payments        []InvoicePayment     `json:"payments"`
	History         []any                `json:"history"`
}

type lineRow struct {
	ID          int64
	Position    int64
	Kind        string
	Description string
	Quantity    float64
	UnitPrice   *int64
	Amount      int64
	PeriodStart *time.Time
	PeriodEnd   *time.Time
	Note        *string
}

func dateOrNull(at *time.Time) *string {
	if at == nil {
		return nil
	}
	text := at.Format(time.DateOnly)

	return &text
}

// usageFinal is InvoiceDrafter::usageFinal: the runtime has reported the month's data
// points to its end.
func usageFinal(ctx context.Context, month time.Time) (bool, error) {
	final, err := db.Select[bool](ctx, `select coalesce((select final_through >= ((?::date + interval '1 month') at time zone 'UTC')
		from public.billing_usage_watermarks where source = 'runtime'), false)`, month.Format(time.DateOnly))
	if err != nil || len(final) == 0 {
		return false, err
	}

	return final[0], nil
}

// invoiceDetail is InvoiceDetailResource; forOwner leaves out the draft note, adjustment
// and payment notes, and the history.
func invoiceDetail(ctx context.Context, row invoiceRow, forOwner bool, history func() ([]any, error)) (*InvoiceDetail, error) {
	detail := &InvoiceDetail{InvoiceResource: row.resource(), TaxRateName: row.TaxRateName, TaxBasisPoints: row.TaxBasisPoints, History: []any{}}
	if !forOwner {
		detail.DraftNote = row.DraftNote
	}
	final, err := usageFinal(ctx, row.Month)
	if err != nil {
		return nil, err
	}
	detail.UsageFinal = final
	// The stored snapshots keep their keys' order, as the array cast reads them.
	detail.OperatorDetails = json.RawMessage("null")
	if row.OperatorDetails != nil {
		detail.OperatorDetails = storedJSON(*row.OperatorDetails)
	}
	if row.AccountDetails != nil {
		detail.AccountDetails = storedJSON(*row.AccountDetails)
	} else {
		live := php.NewObject()
		live.Set("name", row.AccountName)
		live.Set("contact_email", nullableValue(row.AccountEmail))
		live.Set("billing_address", nullableValue(row.AccountAddress))
		live.Set("tax_number", nullableValue(row.AccountTaxNumber))
		detail.AccountDetails = json.RawMessage(php.EncodeFlags(live, true, true))
	}
	lines, err := db.Select[lineRow](ctx, `select id, position, kind, description, quantity::float8 as quantity, unit_price, amount,
		period_start, period_end, note from public.billing_invoice_lines where invoice_id = ? order by position`, row.ID)
	if err != nil {
		return nil, err
	}
	detail.Lines = make([]InvoiceLine, 0, len(lines))
	for _, line := range lines {
		note := line.Note
		if forOwner && line.Kind == "adjustment" {
			note = nil
		}
		detail.Lines = append(detail.Lines, InvoiceLine{line.ID, line.Position, line.Kind, line.Description, line.Quantity, line.UnitPrice,
			line.Amount, dateOrNull(line.PeriodStart), dateOrNull(line.PeriodEnd), note})
	}
	detail.Usage, err = invoiceUsage(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	detail.CreditNotes, err = creditNotesWhere(ctx, `note.invoice_id = ? order by note.issued_at, note.id`, row.ID)
	if err != nil {
		return nil, err
	}
	payments, err := db.Select[struct {
		UUID          string
		Method        string
		Amount        int64
		Attempt       int64
		Status        string
		FailureReason *string
		Note          *string
		StatusAt      time.Time
	}](ctx, `select uuid::text as uuid, method, amount, attempt, status, failure_reason, note, status_at
		from public.billing_payments where invoice_id = ? order by created_at, id`, row.ID)
	if err != nil {
		return nil, err
	}
	detail.Payments = make([]InvoicePayment, 0, len(payments))
	for _, payment := range payments {
		note := payment.Note
		if forOwner {
			note = nil
		}
		detail.Payments = append(detail.Payments, InvoicePayment{payment.UUID, payment.Method, payment.Amount, payment.Attempt, payment.Status,
			payment.FailureReason, note, api.Time(payment.StatusAt)})
	}
	if history != nil && !forOwner {
		detail.History, err = history()
		if err != nil {
			return nil, err
		}
	}

	return detail, nil
}

// invoiceUsage is InvoicePdf::usage: each organization's counts, by name then kind.
func invoiceUsage(ctx context.Context, invoice int64) ([]InvoiceUsage, error) {
	usage, err := db.Select[InvoiceUsage](ctx, `select organization_uuid::text as organization_uuid, organization_name, kind, count
		from public.billing_invoice_usage where invoice_id = ? order by organization_name, kind`, invoice)
	if usage == nil {
		usage = []InvoiceUsage{}
	}

	return usage, err
}

// storedJSON is a json column as PHP's array cast gives it back.
func storedJSON(text string) json.RawMessage {
	value, _ := php.Decode([]byte(text))

	return json.RawMessage(php.EncodeFlags(value, true, true))
}

func nullableValue(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}
