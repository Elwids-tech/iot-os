package billing

import (
	"context"
	"errors"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/rules"
)

// The operator's billing details and number prefixes (spec 029 FR-029): one row, edited
// with its revision so two administrators cannot overwrite each other.

// settingsFields are BillingSettings::FIELDS, in their order.
var settingsFields = []string{"legal_name", "address", "tax_registration_number", "invoice_footer", "invoice_prefix", "credit_note_prefix"}

type settingsRow struct {
	LegalName             *string
	Address               *string
	TaxRegistrationNumber *string
	InvoiceFooter         *string
	InvoicePrefix         string
	CreditNotePrefix      string
	Revision              int
	UpdatedAt             *string
}

func (row settingsRow) field(name string) *string {
	switch name {
	case "legal_name":
		return row.LegalName
	case "address":
		return row.Address
	case "tax_registration_number":
		return row.TaxRegistrationNumber
	case "invoice_footer":
		return row.InvoiceFooter
	case "invoice_prefix":
		return &row.InvoicePrefix
	}

	return &row.CreditNotePrefix
}

// SettingsResource is BillingSettings::get: `currency` and `payments_enabled` are the
// deployment's and read-only.
type SettingsResource struct {
	LegalName             *string `json:"legal_name"`
	Address               *string `json:"address"`
	TaxRegistrationNumber *string `json:"tax_registration_number"`
	InvoiceFooter         *string `json:"invoice_footer"`
	InvoicePrefix         string  `json:"invoice_prefix"`
	CreditNotePrefix      string  `json:"credit_note_prefix"`
	Revision              int     `json:"revision"`
	Currency              string  `json:"currency"`
	PaymentsEnabled       bool    `json:"payments_enabled"`
	UpdatedAt             *string `json:"updated_at"`
}

const settingsColumns = `legal_name, address, tax_registration_number, invoice_footer, invoice_prefix, credit_note_prefix, revision, updated_at::text as updated_at`

func billingSettings(ctx context.Context) (SettingsResource, error) {
	rows, err := db.Select[settingsRow](ctx, `select `+settingsColumns+` from public.billing_settings where id = 1`)
	if err != nil {
		return SettingsResource{}, err
	}
	row := settingsRow{InvoicePrefix: "INV-", CreditNotePrefix: "CN-"}
	if len(rows) > 0 {
		row = rows[0]
	}
	deployment := config(ctx)

	return SettingsResource{LegalName: row.LegalName, Address: row.Address, TaxRegistrationNumber: row.TaxRegistrationNumber,
		InvoiceFooter: row.InvoiceFooter, InvoicePrefix: row.InvoicePrefix, CreditNotePrefix: row.CreditNotePrefix, Revision: row.Revision,
		Currency: deployment.Currency, PaymentsEnabled: deployment.PaymentsEnabled(), UpdatedAt: row.UpdatedAt}, nil
}

// BillingSettings shows the operator's billing settings (`v1.admin.billing.settings.show`).
func BillingSettings(r *web.Request) *web.Response {
	if _, refused := billingStaff(r); refused != nil {
		return refused
	}
	current, err := billingSettings(r)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": current})
}

var errSettingsStale = errors.New("Billing settings changed. Refresh before saving.")

// phpText is `(string)` of a column or a value PHP read: null is empty.
func phpText(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// UpdateBillingSettings saves them (`v1.admin.billing.settings.update`): a stale
// revision is refused.
func UpdateBillingSettings(r *web.Request) *web.Response {
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	prefix := `required|string|max:16|regex:/^[A-Za-z0-9_\/-]+$/`
	if invalid := rules.Validate(fields, [][2]string{
		{"revision", "required|integer|min:0"},
		{"legal_name", "present|nullable|string|max:255"},
		{"address", "present|nullable|string|max:2000"},
		{"tax_registration_number", "present|nullable|string|max:64"},
		{"invoice_footer", "present|nullable|string|max:2000"},
		{"invoice_prefix", prefix},
		{"credit_note_prefix", prefix},
	}); invalid.Any() {
		return invalid.Response()
	}
	revision := int(rules.Whole(fields.Values["revision"]))
	values := map[string]*string{}
	for _, name := range settingsFields {
		if text, isText := fields.Values[name].(string); isText {
			values[name] = &text
		} else {
			values[name] = nil
		}
	}
	err := db.Transaction(r, func(ctx context.Context) error {
		rows, err := db.Select[settingsRow](ctx, `select `+settingsColumns+` from public.billing_settings where id = 1 for update`)
		if err != nil {
			return err
		}
		if len(rows) == 0 || rows[0].Revision != revision {
			return errSettingsStale
		}
		changes := map[string]any{}
		for _, name := range settingsFields {
			if before := rows[0].field(name); phpText(before) != phpText(values[name]) {
				changes[name] = map[string]any{"from": before, "to": values[name]}
			}
		}
		if _, err := db.Exec(ctx, `update public.billing_settings set legal_name = ?, address = ?, tax_registration_number = ?, invoice_footer = ?,
			invoice_prefix = ?, credit_note_prefix = ?, revision = ?, updated_by = ?, updated_at = ? where id = 1`,
			values["legal_name"], values["address"], values["tax_registration_number"], values["invoice_footer"],
			values["invoice_prefix"], values["credit_note_prefix"], revision+1, user.ID, stampNow(ctx)); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_settings.updated", Actor: &user.ID, Details: map[string]any{"changes": emptyArray(changes)}})
	})
	switch {
	case errors.Is(err, errSettingsStale):
		return api.Message(http.StatusConflict, err.Error())
	case err != nil:
		return web.Fail(err)
	}
	current, err := billingSettings(r)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": current})
}
