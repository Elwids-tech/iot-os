package billing

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/db"

	"app/support/api"
)

// Invoices and credit notes as CSV, as InvoicePdf::csv and InvoicePdf::creditNoteCsv
// write them with fputcsv (`,`, `"`, no escape character, `\n` line ends).

type csvWriter struct{ out strings.Builder }

// row is fputcsv: a field is quoted when it holds the delimiter, the quote, a space, a
// tab or a line break, with quotes doubled inside.
func (w *csvWriter) row(values ...any) {
	for i, value := range values {
		if i > 0 {
			w.out.WriteByte(',')
		}
		text := csvText(value)
		if strings.ContainsAny(text, ",\" \t\r\n") {
			text = `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
		}
		w.out.WriteString(text)
	}
	w.out.WriteByte('\n')
}

func csvText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case *string:
		if typed == nil {
			return ""
		}
		return *typed
	case int64:
		return strconv.FormatInt(typed, 10)
	case *int64:
		if typed == nil {
			return ""
		}
		return strconv.FormatInt(*typed, 10)
	default:
		return fmt.Sprint(typed)
	}
}

// spreadsheetText is InvoicePdf::text: a cell that starts like a formula gets a leading `'`.
func spreadsheetText(value *string) *string {
	if value == nil || *value == "" || !strings.ContainsRune("=+-@\t\r", rune((*value)[0])) {
		return value
	}
	text := "'" + *value

	return &text
}

func plainText(value string) *string { return spreadsheetText(&value) }

// decimal is InvoicePdf::decimal: minor units as `0.00`, empty for none.
func decimal(amount *int64) string {
	if amount == nil {
		return ""
	}
	sign, value := "", *amount
	if value < 0 {
		sign, value = "-", -value
	}

	return fmt.Sprintf("%s%d.%02d", sign, value/100, value%100)
}

func decimalOf(amount int64) string { return decimal(&amount) }

// invoiceCSV is a header, the lines, the totals, then each organization's usage. The
// account's credit is a totals row, not a line, so the lines add up to the subtotal.
func invoiceCSV(ctx context.Context, invoice invoiceRow) (string, error) {
	lines, err := db.Select[struct {
		Position    int64
		Kind        string
		Description string
		Quantity    string
		UnitPrice   *int64
		Amount      int64
		Note        *string
	}](ctx, `select position, kind, description, quantity::text as quantity, unit_price, amount, note
		from public.billing_invoice_lines where invoice_id = ? order by position`, invoice.ID)
	if err != nil {
		return "", err
	}
	usage, err := invoiceUsage(ctx, invoice.ID)
	if err != nil {
		return "", err
	}
	number := "draft"
	if invoice.Number != nil {
		number = *invoice.Number
	}
	w := &csvWriter{}
	w.row("invoice", number, "month", invoice.Month.Format("2006-01"), "currency", invoice.Currency)
	w.row()
	w.row("position", "kind", "description", "quantity", "unit_price", "amount", "note")
	var credit *string
	for _, line := range lines {
		if line.Kind == "credit" {
			if credit == nil {
				description := line.Description
				credit = &description
			}
			continue
		}
		// An adjustment's note is for administrators; the description is what the customer reads.
		note := line.Note
		if line.Kind == "adjustment" {
			note = nil
		}
		quantity := line.Quantity
		if strings.Contains(quantity, ".") {
			quantity = strings.TrimRight(strings.TrimRight(quantity, "0"), ".")
		}
		w.row(line.Position, line.Kind, plainText(line.Description), quantity, decimal(line.UnitPrice), decimalOf(line.Amount), spreadsheetText(note))
	}
	w.row()
	w.row("subtotal", decimalOf(invoice.Subtotal))
	w.row("tax", decimalOf(invoice.Tax), spreadsheetText(invoice.TaxRateName), invoice.TaxBasisPoints)
	w.row("total", decimalOf(invoice.Total))
	w.row("credit_applied", decimalOf(invoice.CreditApplied), spreadsheetText(credit))
	w.row("amount_due", decimalOf(invoice.AmountDue))
	w.row()
	w.row("organization_uuid", "organization", "kind", "count")
	for _, entry := range usage {
		w.row(entry.OrganizationUUID, plainText(entry.OrganizationName), entry.Kind, entry.Count)
	}

	return w.out.String(), nil
}

// creditNoteCSV is a header, then the note's reason and amounts.
func creditNoteCSV(note creditNoteRow) string {
	w := &csvWriter{}
	w.row("credit_note", note.Number, "invoice", note.InvoiceNumber, "month", note.InvoiceMonth.Format("2006-01"), "currency", note.Currency)
	w.row("issued_at", api.Time(note.IssuedAt))
	w.row()
	w.row("reason", plainText(note.Reason))
	w.row("amount", decimalOf(note.Amount))
	w.row("taken_off_invoice", decimalOf(note.Applied))
	w.row("credit_for_next_invoice", decimalOf(note.Amount-note.Applied))

	return w.out.String()
}
