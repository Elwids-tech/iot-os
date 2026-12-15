package billing

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/pdf"
	"app/support/php"
)

// Invoices and credit notes as PDF (spec 029 FR-032, FR-036; InvoicePdf and its view
// billing/invoice): the same content as the PHP application's, laid out alike and
// typeset here (research R17). A draft shows today's details, an issued document only
// its snapshot.

var (
	inkColor  = pdf.Color{0x1a, 0x1a, 0x1a}
	mutedInk  = pdf.Color{0x66, 0x66, 0x66}
	headerInk = pdf.Color{0x55, 0x55, 0x55}
	draftInk  = pdf.Color{0xb4, 0x53, 0x09}
	strongInk = pdf.Color{0x99, 0x99, 0x99}
	faintInk  = pdf.Color{0xe3, 0xe3, 0xe3}

	documentTitle   = pdf.Style{Size: 13.5, Bold: true, Color: inkColor}
	documentText    = pdf.Style{Size: 7.5, Color: inkColor}
	documentStrong  = pdf.Style{Size: 7.5, Bold: true, Color: inkColor}
	documentMuted   = pdf.Style{Size: 7.5, Color: mutedInk}
	documentWarning = pdf.Style{Size: 7.5, Bold: true, Color: draftInk}
	documentHeading = pdf.Style{Size: 8.25, Bold: true, Color: headerInk, Spacing: 0.33}
)

const (
	headingSpace = 13.5 // above a heading
	headingGap   = 4.5  // between a heading and what it heads
)

// documentParty is the operator's or the account's details as a document shows them.
type documentParty struct {
	Name, Address, TaxNumber, Email, Footer string
}

// documentLine is an invoice line as the document reads it.
type documentLine struct {
	Kind        string
	Description string
	Quantity    string
	UnitPrice   *int64
	Amount      int64
	Note        *string
}

// shown is `! empty(…)`: PHP reads "0" as empty too.
func shown(text string) bool { return text != "" && text != "0" }

// partyOf reads a stored snapshot.
func partyOf(stored, name, address, taxNumber string) documentParty {
	value, _ := php.Decode([]byte(stored))
	details, isObject := php.ObjectOf(value)
	if !isObject {
		return documentParty{}
	}
	text := func(key string) string { return phpText(detailText(details, key)) }

	return documentParty{Name: text(name), Address: text(address), TaxNumber: text(taxNumber),
		Email: text("contact_email"), Footer: text("invoice_footer")}
}

// parties are whom a document is from and to.
func (row invoiceRow) parties(ctx context.Context) (operator, account documentParty, err error) {
	if row.OperatorDetails != nil {
		operator = partyOf(*row.OperatorDetails, "legal_name", "address", "tax_registration_number")
	} else {
		settings, err := billingSettings(ctx)
		if err != nil {
			return operator, account, err
		}
		operator = documentParty{Name: phpText(settings.LegalName), Address: phpText(settings.Address),
			TaxNumber: phpText(settings.TaxRegistrationNumber), Footer: phpText(settings.InvoiceFooter)}
	}
	if row.AccountDetails != nil {
		account = partyOf(*row.AccountDetails, "name", "billing_address", "tax_number")
	} else {
		account = documentParty{Name: row.AccountName, Address: phpText(row.AccountAddress), TaxNumber: phpText(row.AccountTaxNumber), Email: phpText(row.AccountEmail)}
	}

	return operator, account, nil
}

// day is PHP's `j F Y`.
func day(at time.Time) string { return at.UTC().Format("2 January 2006") }

// invoiceDocument begins a document: its title, what it says about itself, and the parties.
func invoiceDocument(title, number string, about []pdf.Run, operator, account documentParty, at time.Time) *pdf.Document {
	document := pdf.New(title+" "+number, at)
	document.Paragraph(title+" "+number, documentTitle)
	document.Space(documentText.Size)
	document.Inline(about...)
	document.Space(documentText.Size + headingSpace)
	from := pdf.Side{Heading: "FROM", Text: []string{operator.Name, operator.Address}}
	if shown(operator.TaxNumber) {
		from.Text = append(from.Text, "Tax number "+operator.TaxNumber)
	}
	to := pdf.Side{Heading: "BILLED TO", Text: []string{account.Name, account.Address}}
	if shown(account.TaxNumber) {
		to.Text = append(to.Text, "Tax number "+account.TaxNumber)
	}
	if shown(account.Email) {
		to.Text = append(to.Text, account.Email)
	}
	document.Sides(from, to, documentHeading, documentText, headingGap, 9)

	return document
}

// documentTable is the rows under their header.
func documentTable(header []pdf.Cell, rows []pdf.Row) pdf.Table {
	table := pdf.Table{Note: documentMuted, Across: 4.5, Down: 3, Rows: []pdf.Row{{Cells: header, Style: documentStrong, Below: &strongInk}}}
	for _, row := range rows {
		row.Style, row.Below = documentText, &faintInk
		table.Rows = append(table.Rows, row)
	}

	return table
}

// totalRow is one total; a strong one is bold under a rule.
func totalRow(label, amount string, strong bool) pdf.Row {
	row := pdf.Row{Cells: []pdf.Cell{{Text: label, End: true}, {Text: amount, End: true}}, Style: documentText}
	if strong {
		row.Style, row.Above = documentStrong, &strongInk
	}

	return row
}

// closeDocument adds the operator's footer.
func closeDocument(document *pdf.Document, operator documentParty) ([]byte, error) {
	if shown(operator.Footer) {
		document.Space(18)
		document.Lines(operator.Footer, documentMuted)
	}

	return document.Bytes()
}

// invoicePDF is the invoice as a PDF (InvoicePdf::invoice).
func invoicePDF(ctx context.Context, invoice invoiceRow) ([]byte, error) {
	operator, account, err := invoice.parties(ctx)
	if err != nil {
		return nil, err
	}
	lines, err := db.Select[documentLine](ctx, `select kind, description, quantity::text as quantity, unit_price, amount, note
		from public.billing_invoice_lines where invoice_id = ? order by position`, invoice.ID)
	if err != nil {
		return nil, err
	}
	usage, err := invoiceUsage(ctx, invoice.ID)
	if err != nil {
		return nil, err
	}

	title, number, at := "Draft invoice", "Draft", date.Now(ctx)
	about := []pdf.Run{{Text: invoice.Month.Format("January 2006"), Style: documentMuted}}
	if invoice.Number != nil {
		number = *invoice.Number
	}
	if invoice.Status == "issued" && invoice.IssuedAt != nil {
		title, at = "Invoice", *invoice.IssuedAt
		due := ""
		if invoice.DueAt != nil {
			due = day(*invoice.DueAt)
		}
		about[0].Text += " · issued " + day(at) + " · due " + due
		if invoice.UsageIncomplete {
			about[0].Text += " ·"
			about = append(about, pdf.Run{Text: "Usage possibly incomplete", Style: documentWarning})
		}
	} else {
		about[0].Text += " ·"
		warning := "Not issued"
		if invoice.UsageIncomplete {
			warning += ", usage possibly incomplete"
		}
		about = append(about, pdf.Run{Text: warning, Style: documentWarning})
	}
	document := invoiceDocument(title, number, about, operator, account, at)

	// The account's credit shows once, as a totals row, so the subtotal is the sum of
	// the lines (FR-038).
	credit := ""
	rows := []pdf.Row{}
	for _, line := range lines {
		if line.Kind == "credit" {
			if credit == "" {
				credit = line.Description
			}
			continue
		}
		// An adjustment's note is the administrator's own; the description is what the
		// customer reads.
		note := phpText(line.Note)
		if line.Kind == "adjustment" || !shown(note) {
			note = ""
		}
		price := ""
		if line.UnitPrice != nil {
			price = moneyFormat(*line.UnitPrice)
		}
		rows = append(rows, pdf.Row{Cells: []pdf.Cell{{Text: line.Description, Note: note}, {Text: trimmedQuantity(line.Quantity), End: true},
			{Text: price, End: true}, {Text: moneyFormat(line.Amount), End: true}}})
	}
	document.Space(headingSpace)
	document.Table(&pdf.Run{Text: "CHARGES", Style: documentHeading}, headingGap, documentTable([]pdf.Cell{{Text: "Description"},
		{Text: "Quantity", End: true}, {Text: "Unit price", End: true}, {Text: "Amount (" + invoice.Currency + ")", End: true}}, rows))

	tax := "Tax"
	if invoice.TaxRateName != nil && shown(*invoice.TaxRateName) {
		var points int64
		if invoice.TaxBasisPoints != nil {
			points = *invoice.TaxBasisPoints
		}
		tax += " · " + *invoice.TaxRateName + " " + strings.TrimRight(strings.TrimRight(moneyFormat(points), "0"), ".") + "%"
	}
	totals := pdf.Table{Across: 4.5, Down: 3, Last: 0.25, Rows: []pdf.Row{totalRow("Subtotal", moneyFormat(invoice.Subtotal), false),
		totalRow(tax, moneyFormat(invoice.Tax), false), totalRow("Total", moneyFormat(invoice.Total), true)}}
	if invoice.CreditApplied > 0 {
		if credit == "" {
			credit = "Credit applied"
		}
		totals.Rows = append(totals.Rows, totalRow(credit, "-"+moneyFormat(invoice.CreditApplied), false))
	}
	totals.Rows = append(totals.Rows, totalRow("Amount due", moneyFormat(invoice.AmountDue), true))
	document.Table(nil, 0, totals)

	if len(usage) > 0 {
		kinds := map[string]string{"alerts": "Alerts", "sms": "SMS", "data_points": "Data points", "devices": "Devices"}
		counts := []pdf.Row{}
		for _, entry := range usage {
			kind, known := kinds[entry.Kind]
			if !known {
				kind = entry.Kind
			}
			counts = append(counts, pdf.Row{Cells: []pdf.Cell{{Text: entry.OrganizationName}, {Text: kind}, {Text: numberFormat(entry.Count), End: true}}})
		}
		document.Space(headingSpace)
		document.Table(&pdf.Run{Text: "USAGE BY ORGANIZATION", Style: documentHeading}, headingGap,
			documentTable([]pdf.Cell{{Text: "Organization"}, {Text: "Usage"}, {Text: "Count", End: true}}, counts))
	}

	return closeDocument(document, operator)
}

// creditNotePDF is the credit note as a PDF (InvoicePdf::creditNote): its reason, what
// came off its invoice and what became credit.
func creditNotePDF(ctx context.Context, note creditNoteRow) ([]byte, error) {
	invoices, err := invoicesWhere(ctx, `invoice.id = ?`, note.InvoiceID)
	if err != nil {
		return nil, err
	}
	operator, account, err := invoices[0].parties(ctx)
	if err != nil {
		return nil, err
	}
	number := phpText(note.InvoiceNumber)
	document := invoiceDocument("Credit note", note.Number, []pdf.Run{{Text: note.InvoiceMonth.Format("January 2006") + " · on invoice " + number +
		" · issued " + day(note.IssuedAt), Style: documentMuted}}, operator, account, note.IssuedAt)
	document.Space(headingSpace)
	document.Table(&pdf.Run{Text: "CREDIT", Style: documentHeading}, headingGap, documentTable(
		[]pdf.Cell{{Text: "Reason"}, {Text: "Amount (" + note.Currency + ")", End: true}},
		[]pdf.Row{{Cells: []pdf.Cell{{Text: note.Reason}, {Text: moneyFormat(note.Amount), End: true}}}}))
	document.Table(nil, 0, pdf.Table{Across: 4.5, Down: 3, Rows: []pdf.Row{
		totalRow("Taken off invoice "+number, moneyFormat(note.Applied), false),
		totalRow("Credit for the next invoice", moneyFormat(note.Amount-note.Applied), false),
	}})

	return closeDocument(document, operator)
}

// trimmedQuantity is a decimal column without its trailing zeros.
func trimmedQuantity(quantity string) string {
	if !strings.Contains(quantity, ".") {
		return quantity
	}

	return strings.TrimRight(strings.TrimRight(quantity, "0"), ".")
}

func downloadPDF(body []byte, err error, number string) *web.Response {
	if err != nil {
		return web.Fail(err)
	}

	return download(string(body), number+".pdf", "application/pdf")
}

// PlatformInvoicePDF downloads an invoice, a draft too (`v1.admin.billing.invoices.pdf`).
func PlatformInvoicePDF(r *web.Request) *web.Response {
	invoice, refused := platformInvoice(r)
	if refused != nil {
		return refused
	}
	body, err := invoicePDF(r, *invoice)

	return downloadPDF(body, err, invoice.filename())
}

// PlatformCreditNotePDF downloads a credit note (`v1.admin.billing.credit-notes.pdf`).
func PlatformCreditNotePDF(r *web.Request) *web.Response {
	note, refused := platformCreditNote(r)
	if refused != nil {
		return refused
	}
	body, err := creditNotePDF(r, *note)

	return downloadPDF(body, err, note.Number)
}

// OwnedInvoicePDF downloads an issued invoice (`v1.billing-accounts.invoices.pdf`).
func OwnedInvoicePDF(r *web.Request) *web.Response {
	invoice, refused := ownedInvoice(r)
	if refused != nil {
		return refused
	}
	body, err := invoicePDF(r, *invoice)

	return downloadPDF(body, err, invoice.filename())
}

// OwnedCreditNotePDF downloads a credit note (`v1.billing-accounts.credit-notes.pdf`).
func OwnedCreditNotePDF(r *web.Request) *web.Response {
	note, refused := ownedCreditNote(r)
	if refused != nil {
		return refused
	}
	body, err := creditNotePDF(r, *note)

	return downloadPDF(body, err, note.Number)
}
