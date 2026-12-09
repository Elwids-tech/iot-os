package billing

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Named tax rates in basis points (spec 029 FR-029): archived, never deleted.

// TaxRateResource is TaxRateResource: `basis_points` is hundredths of a percent.
type TaxRateResource struct {
	UUID        string  `json:"uuid"`
	Name        string  `json:"name"`
	BasisPoints int64   `json:"basis_points"`
	Archived    bool    `json:"archived"`
	ArchivedAt  *string `json:"archived_at"`
}

type taxRateRow struct {
	ID          int64
	UUID        string
	Name        string
	BasisPoints int64
	ArchivedAt  *time.Time
}

const taxRateColumns = `id, uuid::text as uuid, name, basis_points, archived_at`

func (row taxRateRow) resource() TaxRateResource {
	return TaxRateResource{UUID: row.UUID, Name: row.Name, BasisPoints: row.BasisPoints, Archived: row.ArchivedAt != nil, ArchivedAt: api.TimeOrNull(row.ArchivedAt)}
}

func (row taxRateRow) subject() *audit.Subject {
	return &audit.Subject{Type: taxRateClass, ID: row.ID, UUID: row.UUID, Name: row.Name}
}

func taxRateByUUID(ctx context.Context, uuid string) (*taxRateRow, error) {
	rows, err := db.Select[taxRateRow](ctx, `select `+taxRateColumns+` from public.billing_tax_rates where uuid = ?::uuid`, uuid)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

// boundTaxRate is the `{taxRate}` the path names.
func boundTaxRate(r *web.Request) (*taxRateRow, *web.Response) {
	named := r.PathValue("taxRate")
	rate, err := taxRateByUUID(r, named)
	if err != nil {
		return nil, web.Fail(err)
	}
	if rate == nil {
		return nil, noModel(taxRateClass, named)
	}

	return rate, nil
}

// TaxRates lists the rates (`v1.admin.billing.tax-rates.index`): current ones first,
// then archived, by name.
func TaxRates(r *web.Request) *web.Response {
	if _, refused := billingStaff(r); refused != nil {
		return refused
	}
	rows, err := db.Select[taxRateRow](r, `select `+taxRateColumns+` from public.billing_tax_rates order by archived_at is not null, name`)
	if err != nil {
		return web.Fail(err)
	}
	list := make([]TaxRateResource, len(rows))
	for i, row := range rows {
		list[i] = row.resource()
	}

	return web.JSON(map[string]any{"data": list})
}

// taxRateInvalid is TaxRateRequest: a unique name and basis points from 0 to 10,000;
// editing sends only what changes.
func taxRateInvalid(ctx context.Context, fields *php.Object, editing *taxRateRow) *api.Invalid {
	presence := "required"
	if editing != nil {
		presence = "sometimes"
	}
	invalid := rules.Validate(fields, [][2]string{{"name", presence + "|string|max:100"}})
	if name, isText := fields.Values["name"].(string); isText {
		var except int64
		if editing != nil {
			except = editing.ID
		}
		taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.billing_tax_rates where name = ? and id <> ?)`, name, except)
		if err == nil && taken {
			invalid.Add("name", "The name has already been taken.")
		}
	}
	more := rules.Validate(fields, [][2]string{{"basis_points", presence + "|integer|between:0,10000"}})
	invalid.Merge(more)

	return invalid
}

// StoreTaxRate adds a rate (`v1.admin.billing.tax-rates.store`).
func StoreTaxRate(r *web.Request) *web.Response {
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := taxRateInvalid(r, fields, nil); invalid.Any() {
		return invalid.Response()
	}
	name := fields.Values["name"].(string)
	points := rules.Whole(fields.Values["basis_points"])
	var created taxRateRow
	err := db.Transaction(r, func(ctx context.Context) error {
		now := stampNow(ctx)
		var err error
		created, err = db.SelectOne[taxRateRow](ctx, `insert into public.billing_tax_rates (uuid, name, basis_points, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?) returning `+taxRateColumns, name, points, now, now)
		if err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_tax_rate.created", Actor: &user.ID, Subject: created.subject(),
			Details: map[string]any{"name": name, "basis_points": points}})
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": created.resource()}).WithStatus(201)
}

// UpdateTaxRate renames a rate or changes its basis points (`v1.admin.billing.tax-rates.update`).
func UpdateTaxRate(r *web.Request) *web.Response {
	rate, refused := boundTaxRate(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := taxRateInvalid(r, fields, rate); invalid.Any() {
		return invalid.Response()
	}
	after := *rate
	if name, given := fields.Values["name"]; given {
		after.Name = name.(string)
	}
	if points, given := fields.Values["basis_points"]; given {
		after.BasisPoints = rules.Whole(points)
	}
	err := db.Transaction(r, func(ctx context.Context) error {
		if after.Name != rate.Name || after.BasisPoints != rate.BasisPoints {
			if _, err := db.Exec(ctx, `update public.billing_tax_rates set name = ?, basis_points = ?, updated_at = ? where id = ?`,
				after.Name, after.BasisPoints, stampNow(ctx), rate.ID); err != nil {
				return err
			}
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_tax_rate.updated", Actor: &user.ID, Subject: after.subject(),
			Details: map[string]any{"from": map[string]any{"name": rate.Name, "basis_points": rate.BasisPoints},
				"to": map[string]any{"name": after.Name, "basis_points": after.BasisPoints}}})
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": after.resource()})
}

// ArchiveTaxRate archives a rate (`v1.admin.billing.tax-rates.archive`); an archived
// one stays as it is.
func ArchiveTaxRate(r *web.Request) *web.Response {
	rate, refused := boundTaxRate(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	if rate.ArchivedAt == nil {
		err := db.Transaction(r, func(ctx context.Context) error {
			now := stampNow(ctx)
			if _, err := db.Exec(ctx, `update public.billing_tax_rates set archived_at = ?, updated_at = ? where id = ?`, now, now, rate.ID); err != nil {
				return err
			}
			rate.ArchivedAt = &now

			return audit.Record(ctx, audit.Entry{Action: "billing_tax_rate.archived", Actor: &user.ID, Subject: rate.subject(),
				Details: map[string]any{"name": rate.Name}})
		})
		if err != nil {
			return web.Fail(err)
		}
	}

	return web.JSON(map[string]any{"data": rate.resource()})
}
