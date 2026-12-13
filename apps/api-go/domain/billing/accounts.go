package billing

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/administration"
	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Billing accounts for platform staff (spec 023 US2, 028 US2, 029 US6): the list and
// its filters, an account's page, creating, editing and deleting one, and its owners.

const (
	accountClass = `App\Domain\Billing\Models\BillingAccount`
	userClass    = `App\Domain\Shared\Models\User`
)

type accountRow struct {
	ID                 int64
	UUID               string
	Name               string
	ContactEmail       *string
	Notes              *string
	CreatedAt          *time.Time
	BillingAddress     *string
	TaxNumber          *string
	BillingTaxRateID   *int64
	PmType, PmLastFour *string
	PmExpires          *string
	PastDueSince       *time.Time
}

const accountColumns = `account.id, account.uuid::text as uuid, account.name, account.contact_email, account.notes, account.created_at,
	account.billing_address, account.tax_number, account.billing_tax_rate_id, account.pm_type, account.pm_last_four, account.pm_expires, account.past_due_since`

func (a accountRow) subject() *audit.Subject {
	return &audit.Subject{Type: accountClass, ID: a.ID, UUID: a.UUID, Name: a.Name}
}

func accountByUUID(ctx context.Context, uuid string) (*accountRow, error) {
	rows, err := db.Select[accountRow](ctx, `select `+accountColumns+` from public.billing_accounts account
		where account.uuid = ?::uuid and account.deleted_at is null`, uuid)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

// boundAccount is the `{billingAccount}` the path names; a deleted one names nothing.
func boundAccount(r *web.Request) (*accountRow, *web.Response) {
	named := r.PathValue("billingAccount")
	account, err := accountByUUID(r, named)
	if err != nil {
		return nil, web.Fail(err)
	}
	if account == nil {
		return nil, noModel(accountClass, named)
	}

	return account, nil
}

// AccountOwner is BillingAccountOwnerResource.
type AccountOwner struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	Email   string  `json:"email"`
	AddedAt *string `json:"added_at"`
}

func accountOwners(ctx context.Context, ids []int64) (map[int64][]AccountOwner, error) {
	found := map[int64][]AccountOwner{}
	rows, err := db.Select[struct {
		Account   int64
		ID        int64
		Name      string
		Email     string
		CreatedAt *time.Time
	}](ctx, `select owner.billing_account_id as account, person.id, person.name, person.email, owner.created_at
		from public.billing_account_owners owner join public.users person on person.id = owner.user_id
		where owner.billing_account_id = any(?) order by person.name, person.id`, ids)
	for _, row := range rows {
		found[row.Account] = append(found[row.Account], AccountOwner{row.ID, row.Name, row.Email, api.TimeOrNull(row.CreatedAt)})
	}

	return found, err
}

func ownersOf(found map[int64][]AccountOwner, account int64) []AccountOwner {
	if owners := found[account]; owners != nil {
		return owners
	}

	return []AccountOwner{}
}

type openAssignment struct {
	Account     int64
	UUID        string
	Kind        string
	StartedAt   time.Time
	TrialEndsAt *time.Time
	PlanID      int64
	PlanUUID    string
	PlanName    string
	PlanArchive *time.Time
}

func openAssignments(ctx context.Context, ids []int64) (map[int64]openAssignment, error) {
	rows, err := db.Select[openAssignment](ctx, `select assignment.billing_account_id as account, assignment.uuid::text as uuid, assignment.kind,
		assignment.started_at, assignment.trial_ends_at, plan.id as plan_id, plan.uuid::text as plan_uuid, plan.name as plan_name, plan.archived_at as plan_archive
		from public.billing_plan_assignments assignment join public.billing_plans plan on plan.id = assignment.billing_plan_id
		where assignment.billing_account_id = any(?) and assignment.ended_at is null`, ids)
	found := map[int64]openAssignment{}
	for _, row := range rows {
		found[row.Account] = row
	}

	return found, err
}

// AccountPlan is the list's `plan`: the open assignment's plan.
type AccountPlan struct {
	UUID        string  `json:"uuid"`
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`
	TrialEndsAt *string `json:"trial_ends_at"`
}

// AccountListed is BillingAccountResource.
type AccountListed struct {
	UUID               string         `json:"uuid"`
	Name               string         `json:"name"`
	ContactEmail       *string        `json:"contact_email"`
	OrganizationLimit  *int64         `json:"organization_limit"`
	Plan               *AccountPlan   `json:"plan"`
	OrganizationsCount int64          `json:"organizations_count"`
	Owners             []AccountOwner `json:"owners"`
	CreatedAt          *string        `json:"created_at"`
	PastDueSince       *string        `json:"past_due_since"`
}

// Accounts lists the billing accounts by name (`v1.admin.billing-accounts.index`).
func Accounts(r *web.Request) *web.Response {
	if _, refused := billingStaff(r); refused != nil {
		return refused
	}
	if invalid := rules.Validate(queryObject(r), [][2]string{
		{"search", "nullable|string|max:255"}, {"plan", "nullable|string|max:64"}, {"per_page", "nullable|integer"},
		{"usage_at_least", "nullable|integer|between:1,100"}, {"past_due", "nullable|boolean"}, {"trial", "nullable|in:active,ending,ended_unpaid"},
	}); invalid.Any() {
		return invalid.Response()
	}
	query := api.Query(r)
	text := func(key string) string {
		value, _ := query[key].(string)

		return strings.Trim(value, " \t\n\r\x00\x0B")
	}
	search, plan := text("search"), text("plan")
	where, args := ` where account.deleted_at is null`, []any{}
	if search != "" {
		where += ` and (account.name::text ilike ? or account.contact_email::text ilike ?)`
		args = append(args, "%"+search+"%", "%"+search+"%")
	}
	switch plan {
	case "":
	case "none":
		where += ` and not exists (select 1 from public.billing_plan_assignments open where open.billing_account_id = account.id and open.ended_at is null)`
	default:
		where += ` and exists (select 1 from public.billing_plan_assignments open join public.billing_plans plan on plan.id = open.billing_plan_id
			where open.billing_account_id = account.id and open.ended_at is null and plan.uuid = ?::uuid)`
		args = append(args, plan)
	}
	if usage := text("usage_at_least"); usage != "" {
		clause, more := usageAtLeast(r, phpInt(usage))
		where, args = where+` and `+clause, append(args, more...)
	}
	if past := text("past_due"); past == "1" || strings.EqualFold(past, "true") || strings.EqualFold(past, "on") || strings.EqualFold(past, "yes") {
		where += ` and account.past_due_since is not null`
	}
	if trial := text("trial"); trial != "" {
		kind := `open.kind = 'trial'`
		switch trial {
		case "ending":
			kind += ` and open.trial_ends_at is not null and open.trial_ends_at <= ?`
			args = append(args, date.Now(r).AddDate(0, 0, 7))
		case "ended_unpaid":
			kind = `open.kind = 'trial_unpaid'`
		}
		where += ` and exists (select 1 from public.billing_plan_assignments open where open.billing_account_id = account.id and open.ended_at is null and ` + kind + `)`
	}
	perPage, page := perPageOf(r, 25), api.PageNumber(r)
	total, err := db.SelectOne[int](r, `select count(*) from public.billing_accounts account`+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[struct {
		accountRow
		OrganizationsCount int64
	}](r, `select `+accountColumns+`, (select count(*) from public.organizations organization
			where organization.billing_account_id = account.id and organization.deleted_at is null) as organizations_count
		from public.billing_accounts account`+where+` order by account.name, account.id limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	owners, err := accountOwners(r, ids)
	if err != nil {
		return web.Fail(err)
	}
	plans, err := openAssignments(r, ids)
	if err != nil {
		return web.Fail(err)
	}
	list := make([]AccountListed, len(rows))
	for i, row := range rows {
		limit, err := accountAllowance(r, row.ID, "organizations")
		if err != nil {
			return web.Fail(err)
		}
		listed := AccountListed{UUID: row.UUID, Name: row.Name, ContactEmail: row.ContactEmail, OrganizationLimit: limit,
			OrganizationsCount: row.OrganizationsCount, Owners: ownersOf(owners, row.ID), CreatedAt: api.TimeOrNull(row.CreatedAt),
			PastDueSince: api.TimeOrNull(row.PastDueSince)}
		if open, on := plans[row.ID]; on {
			listed.Plan = &AccountPlan{open.PlanUUID, open.PlanName, open.Kind, api.TimeOrNull(open.TrialEndsAt)}
		}
		list[i] = listed
	}

	return web.JSON(api.Paginate(r, list, total, page, perPage))
}

// usageAtLeast is Usage::whereUsageAtLeast: an account that has used at least `percent`
// of a limited counted allowance this month, or holds that share of its device places.
func usageAtLeast(ctx context.Context, percent int) (string, []any) {
	allowance := func(kind string) string {
		defaults := `case ` + kind
		for _, name := range []string{"alerts", "sms", "data_points", "devices"} {
			value := "NULL"
			if fallback := allowanceDefault(ctx, name); fallback != nil {
				value = fmt.Sprint(*fallback)
			}
			defaults += fmt.Sprintf(` when '%s' then cast(%s as bigint)`, name, value)
		}

		return `(select case when override.kind is not null then override.value when allowance.kind is not null then allowance.value else ` + defaults + ` end end
			from public.billing_accounts allowance_account
			left join public.billing_allowance_overrides override on override.billing_account_id = allowance_account.id and override.kind = ` + kind + `
			left join public.billing_plan_assignments assignment on assignment.billing_account_id = allowance_account.id and assignment.ended_at is null
			left join public.billing_plan_allowances allowance on allowance.billing_plan_id = assignment.billing_plan_id and allowance.kind = ` + kind + `
			where allowance_account.id = account.id)`
	}
	counted := allowance("usage.kind")
	devices := `(select count(*) from public.devices device join public.organizations organization on organization.id = device.organization_id
		where organization.billing_account_id = account.id and organization.deleted_at is null and device.limit_place_at is not null)`
	limit := allowance(`'devices'`)

	return `(exists (select 1 from public.billing_usage usage where usage.billing_account_id = account.id and usage.month = ?::date
			and usage.kind in ('alerts', 'sms', 'data_points') and usage.count > 0 and ` + counted + ` is not null and usage.count * 100 >= ? * ` + counted + `)
		or (` + devices + ` > 0 and ` + limit + ` is not null and ` + devices + ` * 100 >= ? * ` + limit + `))`,
		[]any{dateText(monthStart(date.Now(ctx))), percent, percent}
}

// AccountOrganization is BillingAccountOrganizationResource.
type AccountOrganization struct {
	UUID         string  `json:"uuid"`
	Name         string  `json:"name"`
	Slug         string  `json:"slug"`
	UsersCount   int64   `json:"users_count"`
	DevicesCount int64   `json:"devices_count"`
	AssignedAt   *string `json:"assigned_at"`
}

// PlanAssignment is PlanAssignmentResource.
type PlanAssignment struct {
	UUID string `json:"uuid"`
	Kind string `json:"kind"`
	Plan struct {
		UUID     string `json:"uuid"`
		Name     string `json:"name"`
		Archived bool   `json:"archived"`
	} `json:"plan"`
	StartedAt   string  `json:"started_at"`
	TrialEndsAt *string `json:"trial_ends_at"`
}

// BillingDetails are the account's invoice address, tax number and tax rate.
type BillingDetails struct {
	BillingAddress *string          `json:"billing_address"`
	TaxNumber      *string          `json:"tax_number"`
	TaxRate        *TaxRateResource `json:"tax_rate"`
}

// PaymentMethod is the saved card: brand, last four digits and expiry, never more.
type PaymentMethod struct {
	Brand    string  `json:"brand"`
	LastFour *string `json:"last_four"`
	Expires  *string `json:"expires"`
}

// AccountDetail is BillingAccountDetailResource.
type AccountDetail struct {
	UUID                  string                `json:"uuid"`
	Name                  string                `json:"name"`
	ContactEmail          *string               `json:"contact_email"`
	Notes                 *string               `json:"notes"`
	OrganizationLimit     *int64                `json:"organization_limit"`
	OrganizationsCount    int                   `json:"organizations_count"`
	CreatedAt             *string               `json:"created_at"`
	PlanAssignment        *PlanAssignment       `json:"plan_assignment"`
	PlatformRetentionDays int                   `json:"platform_retention_days"`
	Allowances            []ResolvedAllowance   `json:"allowances"`
	Prices                *PriceSummary         `json:"prices"`
	PriceOverrides        []PriceOverride       `json:"price_overrides"`
	BillingDetails        BillingDetails        `json:"billing_details"`
	PaymentMethod         *PaymentMethod        `json:"payment_method"`
	PastDueSince          *string               `json:"past_due_since"`
	Usage                 []MonthlyUsage        `json:"usage"`
	Owners                []AccountOwner        `json:"owners"`
	Organizations         []AccountOrganization `json:"organizations"`
	History               []AccountHistoryEntry `json:"history"`
}

// accountDetail is BillingAccountDetailResource::for.
func accountDetail(ctx context.Context, account *accountRow) (*AccountDetail, error) {
	ids := []int64{account.ID}
	owners, err := accountOwners(ctx, ids)
	if err != nil {
		return nil, err
	}
	organizations, err := db.Select[AccountOrganization](ctx, `select organization.uuid::text as uuid, organization.name, organization.slug,
		(select count(*) from public.organization_user member join public.users person on person.id = member.user_id
			where member.organization_id = organization.id) as users_count,
		(select count(*) from public.devices device where device.organization_id = organization.id) as devices_count,
		(select to_char(started_at at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"+00:00"') from public.billing_account_assignments assignment
			where assignment.organization_id = organization.id and assignment.ended_at is null limit 1) as assigned_at
		from public.organizations organization where organization.billing_account_id = ? and organization.deleted_at is null
		order by organization.name`, account.ID)
	if err != nil {
		return nil, err
	}
	if organizations == nil {
		organizations = []AccountOrganization{}
	}
	plans, err := openAssignments(ctx, ids)
	if err != nil {
		return nil, err
	}
	history, err := accountHistory(ctx, account.ID, account.UUID)
	if err != nil {
		return nil, err
	}
	allowances, err := accountAllowances(ctx, account.ID)
	if err != nil {
		return nil, err
	}
	usage, err := accountUsage(ctx, account.ID, allowances)
	if err != nil {
		return nil, err
	}
	platform, err := administration.RetentionDays(ctx, nil)
	if err != nil {
		return nil, err
	}
	overrides, err := priceOverrideList(ctx, account.ID)
	if err != nil {
		return nil, err
	}
	detail := &AccountDetail{UUID: account.UUID, Name: account.Name, ContactEmail: account.ContactEmail, Notes: account.Notes,
		OrganizationLimit: allowanceOf(allowances, "organizations"), OrganizationsCount: len(organizations), CreatedAt: api.TimeOrNull(account.CreatedAt),
		PlatformRetentionDays: platform, Allowances: allowances, PriceOverrides: overrides,
		BillingDetails: BillingDetails{BillingAddress: account.BillingAddress, TaxNumber: account.TaxNumber},
		PastDueSince:   api.TimeOrNull(account.PastDueSince), Usage: usage, Owners: ownersOf(owners, account.ID), Organizations: organizations, History: history}
	if open, on := plans[account.ID]; on {
		assignment := &PlanAssignment{UUID: open.UUID, Kind: open.Kind, StartedAt: api.Time(open.StartedAt), TrialEndsAt: api.TimeOrNull(open.TrialEndsAt)}
		assignment.Plan.UUID, assignment.Plan.Name, assignment.Plan.Archived = open.PlanUUID, open.PlanName, open.PlanArchive != nil
		detail.PlanAssignment = assignment
		prices, err := priceSummary(ctx, func(month time.Time) (priceSet, error) { return accountPrices(ctx, account.ID, &open.PlanID, month) })
		if err != nil {
			return nil, err
		}
		detail.Prices = &prices
	}
	if account.BillingTaxRateID != nil {
		rates, err := db.Select[taxRateRow](ctx, `select `+taxRateColumns+` from public.billing_tax_rates where id = ?`, *account.BillingTaxRateID)
		if err != nil {
			return nil, err
		}
		if len(rates) > 0 {
			rate := rates[0].resource()
			detail.BillingDetails.TaxRate = &rate
		}
	}
	if account.PmType != nil {
		detail.PaymentMethod = &PaymentMethod{*account.PmType, account.PmLastFour, account.PmExpires}
	}

	return detail, nil
}

func detailResponse(ctx context.Context, account *accountRow, status int) *web.Response {
	detail, err := accountDetail(ctx, account)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": detail}).WithStatus(status)
}

// Account shows an account's page (`v1.admin.billing-accounts.show`).
func Account(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	if _, refused := billingStaff(r); refused != nil {
		return refused
	}

	return detailResponse(r, account, http.StatusOK)
}

var accountEditable = []string{"name", "contact_email", "notes"}

// accountInvalid is Store/UpdateBillingAccountRequest; the form request checks before
// the controller asks who may.
func accountInvalid(fields *php.Object, editing bool) *api.Invalid {
	presence := "required"
	if editing {
		presence = "sometimes|required"
	}
	invalid := rules.Validate(fields, [][2]string{{"name", presence + "|string|max:255"}})
	if value, given := fields.Values["contact_email"]; given && value != nil {
		if text, isText := value.(string); !isText || !authentication.ValidEmail(text) {
			invalid.Add("contact_email", "The contact email field must be a valid email address.")
		}
		invalid.Merge(rules.Validate(fields, [][2]string{{"contact_email", "nullable|max:255"}}))
	}
	invalid.Merge(rules.Validate(fields, [][2]string{{"notes", "sometimes|nullable|string|max:2000"}}))

	return invalid
}

// nullableText is a validated nullable text field.
func nullableText(value php.Value) *string {
	if text, isText := value.(string); isText {
		return &text
	}

	return nil
}

// StoreAccount creates an account (`v1.admin.billing-accounts.store`).
func StoreAccount(r *web.Request) *web.Response {
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	// The platform's permission is checked before the request's rules (`can:` middleware).
	fields := input.JSON(r)
	if invalid := accountInvalid(fields, false); invalid.Any() {
		return invalid.Response()
	}
	var created *accountRow
	err := db.Transaction(r, func(ctx context.Context) error {
		now := stampNow(ctx)
		row, err := db.SelectOne[accountRow](ctx, `insert into public.billing_accounts as account (uuid, name, contact_email, notes, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?) returning `+accountColumns,
			fields.Values["name"].(string), nullableText(fields.Values["contact_email"]), nullableText(fields.Values["notes"]), now, now)
		if err != nil {
			return err
		}
		created = &row

		return audit.Record(ctx, audit.Entry{Action: "billing_account.created", Actor: &user.ID, SubjectUUID: row.UUID, Details: map[string]any{"name": row.Name}})
	})
	if err != nil {
		return web.Fail(err)
	}

	return detailResponse(r, created, http.StatusCreated)
}

// UpdateAccount edits an account's name, contact email and notes
// (`v1.admin.billing-accounts.update`); an edit that changes nothing records nothing.
func UpdateAccount(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	// The platform's permission is checked before the request's rules (`can:` middleware).
	fields := input.JSON(r)
	if invalid := accountInvalid(fields, true); invalid.Any() {
		return invalid.Response()
	}
	before := map[string]*string{"name": &account.Name, "contact_email": account.ContactEmail, "notes": account.Notes}
	changes := map[string]any{}
	after := *account
	for _, field := range accountEditable {
		value, given := fields.Values[field]
		if !given {
			continue
		}
		next := nullableText(value)
		if same(before[field], next) {
			continue
		}
		changes[field] = map[string]any{"from": before[field], "to": next}
		switch field {
		case "name":
			after.Name = *next
		case "contact_email":
			after.ContactEmail = next
		case "notes":
			after.Notes = next
		}
	}
	if len(changes) == 0 {
		return detailResponse(r, account, http.StatusOK)
	}
	err := db.Transaction(r, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `update public.billing_accounts set name = ?, contact_email = ?, notes = ?, updated_at = ? where id = ?`,
			after.Name, after.ContactEmail, after.Notes, stampNow(ctx), account.ID); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_account.updated", Actor: &user.ID, SubjectUUID: account.UUID, Details: map[string]any{"changes": changes}})
	})
	if err != nil {
		return web.Fail(err)
	}

	return detailResponse(r, &after, http.StatusOK)
}

func same(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}

// DestroyAccount soft deletes an account with no organizations and no issued invoices
// (`v1.admin.billing-accounts.destroy`): its drafts go, its plan ends, and its portal
// addresses are released.
func DestroyAccount(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	var conflict string
	err := db.Transaction(r, func(ctx context.Context) error {
		if _, err := db.Select[int64](ctx, `select id from public.billing_accounts where id = ? for update`, account.ID); err != nil {
			return err
		}
		count, err := db.SelectOne[int](ctx, `select count(*) from public.organizations where billing_account_id = ? and deleted_at is null`, account.ID)
		if err != nil {
			return err
		}
		if count > 0 {
			noun := "organizations"
			if count == 1 {
				noun = "organization"
			}
			conflict = fmt.Sprintf("Move this billing account's %d %s before deleting it.", count, noun)

			return nil
		}
		issued, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.billing_invoices where billing_account_id = ? and status = 'issued')`, account.ID)
		if err != nil {
			return err
		}
		if issued {
			conflict = "This billing account has issued invoices, so it cannot be deleted."

			return nil
		}
		if _, err := db.Exec(ctx, `delete from public.billing_invoices where billing_account_id = ? and status = 'draft'`, account.ID); err != nil {
			return err
		}
		now := stampNow(ctx)
		open, err := db.Select[struct {
			UUID     string
			Kind     string
			PlanUUID string
			PlanName string
		}](ctx, `update public.billing_plan_assignments assignment set ended_at = ?, ended_by = ?, end_reason = 'account_deleted'
			from public.billing_plans plan where plan.id = assignment.billing_plan_id and assignment.billing_account_id = ? and assignment.ended_at is null
			returning assignment.uuid::text as uuid, assignment.kind, plan.uuid::text as plan_uuid, plan.name as plan_name`, now, user.ID, account.ID)
		if err != nil {
			return err
		}
		for _, ended := range open {
			if ended.Kind == "paid" {
				continue
			}
			if err := audit.Record(ctx, audit.Entry{Action: "billing_account.trial_ended", Actor: &user.ID, Subject: account.subject(),
				Details: map[string]any{"plan": map[string]any{"uuid": ended.PlanUUID, "name": ended.PlanName}, "from": ended.Kind, "to": nil,
					"reason": "account_deleted", "at": api.Time(now)}}); err != nil {
				return err
			}
		}
		if _, err := db.Exec(ctx, `update public.billing_accounts set deleted_at = ?, updated_at = ? where id = ?`, now, now, account.ID); err != nil {
			return err
		}
		if err := releaseAddresses(ctx, account, &user.ID, "account_deleted"); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_account.deleted", Actor: &user.ID, SubjectUUID: account.UUID, Details: map[string]any{"name": account.Name}})
	})
	if err != nil {
		return web.Fail(err)
	}
	if conflict != "" {
		return api.Message(http.StatusConflict, conflict)
	}

	return web.NoContent()
}

// releaseAddresses is PortalAddresses::releaseAll: the account's live portal addresses
// stop serving, the portal name first.
func releaseAddresses(ctx context.Context, account *accountRow, actor *int64, reason string) error {
	released, err := db.Select[string](ctx, `with live as (
			select id, host, case kind when 'name' then 0 else 1 end as rank from public.portal_addresses
			where billing_account_id = ? and state not in ('released', 'lapsed') for update)
		update public.portal_addresses address set state = 'released', released_at = ?, redirect_to_id = null, updated_at = ?
		from live where address.id = live.id returning live.host`, account.ID, stampNow(ctx), stampNow(ctx))
	if err != nil {
		return err
	}
	for _, host := range released {
		if err := audit.Record(ctx, audit.Entry{Action: "portal_address.released", Actor: actor, Subject: account.subject(),
			Details: map[string]any{"host": host, "reason": reason}}); err != nil {
			return err
		}
	}

	return nil
}

// boundOwner is the `{user}` the path names.
func boundOwner(r *web.Request) (*AccountOwner, *web.Response) {
	named := r.PathValue("user")
	rows, err := db.Select[AccountOwner](r, `select id, name, email from public.users where id = ?`, phpInt(named))
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(rows) == 0 {
		return nil, noModel(userClass, named)
	}

	return &rows[0], nil
}

// AddAccountOwner lets someone see the account and create organizations under it
// (`v1.admin.billing-accounts.owners.update`); it answers the owners by name.
func AddAccountOwner(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	owner, refused := boundOwner(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r, func(ctx context.Context) error {
		added, err := db.Exec(ctx, `insert into public.billing_account_owners (billing_account_id, user_id, added_by, created_at) values (?, ?, ?, ?)
			on conflict do nothing`, account.ID, owner.ID, user.ID, stampNow(ctx))
		if err != nil {
			return err
		}
		if count, _ := added.RowsAffected(); count == 0 {
			return nil
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_account.owner_added", Actor: &user.ID, SubjectUUID: account.UUID,
			Details: map[string]any{"user_id": owner.ID, "user_name": owner.Name}})
	})
	if err != nil {
		return web.Fail(err)
	}
	owners, err := accountOwners(r, []int64{account.ID})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": ownersOf(owners, account.ID)})
}

// RemoveAccountOwner takes someone off the account's owners
// (`v1.admin.billing-accounts.owners.destroy`).
func RemoveAccountOwner(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	owner, refused := boundOwner(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r, func(ctx context.Context) error {
		removed, err := db.Exec(ctx, `delete from public.billing_account_owners where billing_account_id = ? and user_id = ?`, account.ID, owner.ID)
		if err != nil {
			return err
		}
		if count, _ := removed.RowsAffected(); count == 0 {
			return nil
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_account.owner_removed", Actor: &user.ID, SubjectUUID: account.UUID,
			Details: map[string]any{"user_id": owner.ID, "user_name": owner.Name}})
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}
