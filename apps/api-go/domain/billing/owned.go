package billing

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/administration"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/branding"
	"app/domain/organizations"
	"app/support/api"
	"app/support/input"
	"app/support/php"
)

// What an owner sees and does with the billing accounts they own (spec 023 US3, spec 029
// FR-030 to FR-049): their accounts, a new organization under one, and its issued
// invoices and credit notes. Any account they do not own answers 404.

// OwnedOrganization is an organization of an owned account, and whether the owner is a member.
type OwnedOrganization struct {
	UUID      string  `json:"uuid"`
	Name      string  `json:"name"`
	CreatedAt *string `json:"created_at"`
	Member    bool    `json:"member"`
}

// OwnedPlan is the account's open plan assignment as its owner sees it.
type OwnedPlan struct {
	UUID        string  `json:"uuid"`
	Name        string  `json:"name"`
	Since       string  `json:"since"`
	Kind        string  `json:"kind"`
	TrialEndsAt *string `json:"trial_ends_at"`
}

// OwnedAccount is OwnedBillingAccountResource.
type OwnedAccount struct {
	UUID                  string              `json:"uuid"`
	Name                  string              `json:"name"`
	CreatedAt             *string             `json:"created_at"`
	OrganizationLimit     *int64              `json:"organization_limit"`
	OrganizationsCount    int                 `json:"organizations_count"`
	Organizations         []OwnedOrganization `json:"organizations"`
	Plan                  *OwnedPlan          `json:"plan"`
	PlatformRetentionDays int                 `json:"platform_retention_days"`
	Allowances            []ResolvedAllowance `json:"allowances"`
	Usage                 []MonthlyUsage      `json:"usage"`
	Prices                *PriceSummary       `json:"prices"`
	LatestInvoice         *InvoiceResource    `json:"latest_invoice"`
	PaymentsEnabled       bool                `json:"payments_enabled"`
	PaymentMethod         *PaymentMethod      `json:"payment_method"`
	PastDueSince          *string             `json:"past_due_since"`
}

// OwnedAccounts lists the accounts the signed-in person owns, by name
// (`v1.billing-accounts.index`); at an account's own address, that account alone (spec
// 036, FR-021). Not paginated: one person owns few.
func OwnedAccounts(r *web.Request) *web.Response {
	user := authentication.Current(r).ID
	accounts, err := db.Select[accountRow](r, `select `+accountColumns+` from public.billing_accounts account
		join public.billing_account_owners owner on owner.billing_account_id = account.id
		where owner.user_id = ? and account.deleted_at is null order by account.name`, user)
	if err != nil {
		return web.Fail(err)
	}
	accounts = slices.DeleteFunc(accounts, func(account accountRow) bool { return !branding.Reaches(r, &account.ID) })
	ids := make([]int64, len(accounts))
	for i, account := range accounts {
		ids[i] = account.ID
	}
	plans, err := openAssignments(r, ids)
	if err != nil {
		return web.Fail(err)
	}
	platform, err := administration.RetentionDays(r, nil)
	if err != nil {
		return web.Fail(err)
	}
	sms := config(r).SMSAvailable()
	now := date.Now(r)
	listed := make([]OwnedAccount, 0, len(accounts))
	for _, account := range accounts {
		owned, err := ownedAccount(r, &account, user, plans, platform, sms, now)
		if err != nil {
			return web.Fail(err)
		}
		listed = append(listed, *owned)
	}

	return web.JSON(map[string]any{"data": listed})
}

func ownedAccount(ctx context.Context, account *accountRow, user int64, plans map[int64]openAssignment, platform int, sms bool, now time.Time) (*OwnedAccount, error) {
	organizations, err := db.Select[OwnedOrganization](ctx, `select organization.uuid::text as uuid, organization.name,
		to_char(organization.created_at at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"+00:00"') as created_at,
		exists (select 1 from public.organization_user member where member.organization_id = organization.id and member.user_id = ?) as member
		from public.organizations organization where organization.billing_account_id = ? and organization.deleted_at is null
		order by organization.name`, user, account.ID)
	if err != nil {
		return nil, err
	}
	if organizations == nil {
		organizations = []OwnedOrganization{}
	}
	allowances, err := accountAllowances(ctx, account.ID)
	if err != nil {
		return nil, err
	}
	usage, err := accountUsageIn(ctx, account.ID, allowances, monthStart(now), sms)
	if err != nil {
		return nil, err
	}
	// Switches (spec 036) are read with the account's branding, not listed as limits.
	listedAllowances := make([]ResolvedAllowance, 0, len(allowances))
	for _, allowance := range allowances {
		if described, known := allowanceKindNamed(allowance.Kind); known && described.Switch {
			continue
		}
		if !sms && allowance.Kind == "sms" {
			continue
		}
		listedAllowances = append(listedAllowances, allowance)
	}
	owned := &OwnedAccount{UUID: account.UUID, Name: account.Name, CreatedAt: api.TimeOrNull(account.CreatedAt),
		OrganizationLimit: allowanceOf(allowances, "organizations"), OrganizationsCount: len(organizations), Organizations: organizations,
		PlatformRetentionDays: platform, Allowances: listedAllowances, Usage: usage, PaymentsEnabled: config(ctx).PaymentsEnabled(),
		PastDueSince: api.TimeOrNull(account.PastDueSince)}
	if open, on := plans[account.ID]; on {
		owned.Plan = &OwnedPlan{UUID: open.PlanUUID, Name: open.PlanName, Since: api.Time(open.StartedAt), Kind: open.Kind, TrialEndsAt: api.TimeOrNull(open.TrialEndsAt)}
		prices, err := priceSummary(ctx, func(month time.Time) (priceSet, error) { return accountPrices(ctx, account.ID, &open.PlanID, month) })
		if err != nil {
			return nil, err
		}
		owned.Prices = &prices
	}
	latest, err := invoicesWhere(ctx, `invoice.billing_account_id = ? and invoice.status = 'issued' order by invoice.month desc limit 1`, account.ID)
	if err != nil {
		return nil, err
	}
	if len(latest) > 0 {
		resource := latest[0].resource()
		owned.LatestInvoice = &resource
	}
	if account.PmType != nil {
		owned.PaymentMethod = &PaymentMethod{*account.PmType, account.PmLastFour, account.PmExpires}
	}

	return owned, nil
}

// ownedAccountRow is the account the path names among those the signed-in person owns;
// anything else is PHP's abort(404).
func ownedAccountRow(r *web.Request) (*int64, *web.Response) {
	account, err := ownedAccountID(r, authentication.Current(r).ID, r.PathValue("billingAccount"))
	if err != nil {
		return nil, web.Fail(err)
	}
	if account == nil {
		return nil, api.Message(http.StatusNotFound, "")
	}

	return account, nil
}

// OwnedInvoices lists an owned account's issued invoices, newest month first, and their
// credit notes, newest first (`v1.billing-accounts.invoices.index`).
func OwnedInvoices(r *web.Request) *web.Response {
	account, refused := ownedAccountRow(r)
	if refused != nil {
		return refused
	}
	rows, err := invoicesWhere(r, `invoice.billing_account_id = ? and invoice.status = 'issued' order by invoice.month desc`, *account)
	if err != nil {
		return web.Fail(err)
	}
	invoices := make([]InvoiceResource, 0, len(rows))
	for _, row := range rows {
		invoices = append(invoices, row.resource())
	}
	// The notes of each invoice in turn, then newest first; a tie keeps that order.
	notes, err := creditNotesWhere(r, `invoice.billing_account_id = ? and invoice.status = 'issued'
		order by note.issued_at desc, invoice.month desc, note.id`, *account)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": map[string]any{"invoices": invoices, "credit_notes": notes}})
}

// ownedInvoice is an issued invoice of the owned account the path names.
func ownedInvoice(r *web.Request) (*invoiceRow, *web.Response) {
	account, refused := ownedAccountRow(r)
	if refused != nil {
		return nil, refused
	}
	uuid := r.PathValue("invoice")
	if api.IsUUID(uuid) {
		rows, err := invoicesWhere(r, `invoice.billing_account_id = ? and invoice.uuid = ?::uuid and invoice.status = 'issued'`, *account, uuid)
		if err != nil {
			return nil, web.Fail(err)
		}
		if len(rows) > 0 {
			return &rows[0], nil
		}
	}

	return nil, api.Message(http.StatusNotFound, "No query results for model ["+invoiceClass+"].")
}

// OwnedInvoice shows an issued invoice to its account's owner (`v1.billing-accounts.invoices.show`).
func OwnedInvoice(r *web.Request) *web.Response {
	invoice, refused := ownedInvoice(r)
	if refused != nil {
		return refused
	}
	detail, err := invoiceDetail(r, *invoice, true, nil)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": detail})
}

// OwnedInvoiceCSV downloads an issued invoice as CSV (`v1.billing-accounts.invoices.csv`).
func OwnedInvoiceCSV(r *web.Request) *web.Response {
	invoice, refused := ownedInvoice(r)
	if refused != nil {
		return refused
	}
	body, err := invoiceCSV(r, *invoice)
	if err != nil {
		return web.Fail(err)
	}

	return download(body, invoice.filename()+".csv", "text/csv; charset=utf-8")
}

// ownedCreditNote is a credit note on an invoice of the owned account the path names.
func ownedCreditNote(r *web.Request) (*creditNoteRow, *web.Response) {
	account, refused := ownedAccountRow(r)
	if refused != nil {
		return nil, refused
	}
	uuid := r.PathValue("creditNote")
	if api.IsUUID(uuid) {
		rows, err := db.Select[creditNoteRow](r, `select `+creditNoteColumns+` where note.uuid = ?::uuid and invoice.billing_account_id = ?`, uuid, *account)
		if err != nil {
			return nil, web.Fail(err)
		}
		if len(rows) > 0 {
			return &rows[0], nil
		}
	}

	return nil, api.Message(http.StatusNotFound, "No query results for model ["+creditNoteClass+"].")
}

// OwnedCreditNoteCSV downloads a credit note as CSV (`v1.billing-accounts.credit-notes.csv`).
func OwnedCreditNoteCSV(r *web.Request) *web.Response {
	note, refused := ownedCreditNote(r)
	if refused != nil {
		return refused
	}

	return download(creditNoteCSV(*note), note.Number+".csv", "text/csv; charset=utf-8")
}

// download is PlatformInvoiceController::download.
func download(body, filename, contentType string) *web.Response {
	return web.Text(body).
		WithHeader("Content-Type", contentType).
		WithHeader("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(filename, `"`, "")+`"`).
		WithHeader("Cache-Control", "no-store, private")
}

// StoreOwnedOrganization creates an organization under an account the signed-in person
// owns, with them as its administrator (`v1.billing-accounts.organizations.store`;
// OwnerOrganizations::create). The account is locked while its organization limit is
// checked.
func StoreOwnedOrganization(r *web.Request) *web.Response {
	fields := input.JSON(r)
	invalid := &api.Invalid{}
	if err := administration.NameAndNullableSlug(r, fields.Values["name"], fields.Values["slug"], invalid); err != nil {
		return web.Fail(err)
	}
	if invalid.Any() {
		return invalid.Response()
	}
	name, _ := fields.Values["name"].(string)
	slug, _ := fields.Values["slug"].(string)
	user := authentication.Current(r)

	var made *organizations.Organization
	var refused *web.Response
	err := db.Transaction(r, func(ctx context.Context) error {
		uuid := r.PathValue("billingAccount")
		var account *accountRow
		if api.IsUUID(uuid) {
			rows, err := db.Select[accountRow](ctx, `select `+accountColumns+` from public.billing_accounts account
				where account.uuid = ?::uuid and account.deleted_at is null and exists (select 1 from public.billing_account_owners owner
					where owner.billing_account_id = account.id and owner.user_id = ?) for update`, uuid, user.ID)
			if err != nil {
				return err
			}
			if len(rows) > 0 && branding.Reaches(ctx, &rows[0].ID) {
				account = &rows[0]
			}
		}
		if account == nil {
			refused = api.Message(http.StatusNotFound, "")
			return nil
		}
		allowances, err := accountAllowances(ctx, account.ID)
		if err != nil {
			return err
		}
		if limit := allowanceOf(allowances, "organizations"); limit != nil {
			count, err := db.SelectOne[int64](ctx, `select count(*) from public.organizations where billing_account_id = ? and deleted_at is null`, account.ID)
			if err != nil {
				return err
			}
			if count >= *limit {
				noun := "organizations"
				if *limit == 1 {
					noun = "organization"
				}
				full := &api.Invalid{}
				full.Add("billing_account", fmt.Sprintf("This billing account allows %d %s. Ask the platform operator to raise the limit.", *limit, noun))
				refused = full.Response()
				return nil
			}
		}
		if slug == "" {
			slug, err = organizations.FreeSlug(ctx, name)
			if err != nil {
				return err
			}
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		organization, err := db.SelectOne[organizations.Organization](ctx, `insert into public.organizations (uuid, name, slug, billing_account_id, created_at, updated_at)
			values (?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid, name, slug, billing_account_id`, str.UUID(), name, slug, account.ID, now, now)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.billing_account_assignments
			(billing_account_id, organization_id, organization_uuid, organization_name, started_at, assigned_by)
			values (?, ?, ?, ?, ?, ?)`, account.ID, organization.ID, organization.UUID, organization.Name, now, user.ID); err != nil {
			return err
		}
		if err := administration.EnsureDefaultRoles(ctx, organization); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.organization_user (organization_id, user_id) values (?, ?)`, organization.ID, user.ID); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
			select id, ?, ?, ? from public.roles where organization_id = ? and name = 'organization-admin'`,
			php.User, user.ID, organization.ID, organization.ID); err != nil {
			return err
		}
		subject := &audit.Subject{Type: php.Organization, ID: organization.ID, UUID: organization.UUID, Name: organization.Name}
		if err := audit.Record(ctx, audit.Entry{Action: "organization.created", Organization: &organization.ID, Actor: &user.ID, Subject: subject,
			Details: map[string]any{
				"slug":            organization.Slug,
				"billing_account": map[string]any{"uuid": account.UUID, "name": account.Name},
				"source":          "owner",
			}}); err != nil {
			return err
		}
		made = &organization

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}

	return web.JSON(map[string]any{"data": map[string]string{"uuid": made.UUID, "name": made.Name, "slug": made.Slug}}).WithStatus(http.StatusCreated)
}
