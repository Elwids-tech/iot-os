package billing

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/administration"
	"app/domain/audit"
	"app/domain/organizations"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Platform administrators define plans (spec 028 US1). Editing the allowances of a
// plan in use changes every account on it, so it needs the number of accounts
// confirmed (FR-003), and a shorter retention needs confirming as well (spec 029 US4).

// PlanAllowance is PlanAllowanceResource: `value` is null for unlimited.
type PlanAllowance struct {
	Kind  string `json:"kind"`
	Value *int64 `json:"value"`
}

// PlanResource is PlanResource: `allowances` lists only the kinds the plan sets.
type PlanResource struct {
	UUID          string          `json:"uuid"`
	Name          string          `json:"name"`
	Description   *string         `json:"description"`
	Archived      bool            `json:"archived"`
	ArchivedAt    *string         `json:"archived_at"`
	Allowances    []PlanAllowance `json:"allowances"`
	AccountsCount int             `json:"accounts_count"`
	EverAssigned  bool            `json:"ever_assigned"`
	CreatedAt     *string         `json:"created_at"`
	Prices        PriceSummary    `json:"prices"`
}

// PlanAccount is an account on a plan now, on its page.
type PlanAccount struct {
	UUID  string `json:"uuid"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Since string `json:"since"`
}

// PlanDetail is PlanDetailResource: the accounts on the plan now (up to 100, longest
// first) and its latest history.
type PlanDetail struct {
	PlanResource
	Accounts []PlanAccount  `json:"accounts"`
	History  []HistoryEntry `json:"history"`
}

type planRow struct {
	ID            int64
	UUID          string
	Name          string
	Description   *string
	ArchivedAt    *time.Time
	CreatedAt     *time.Time
	AccountsCount int
	EverAssigned  bool
}

const planColumns = `plan.id, plan.uuid::text as uuid, plan.name, plan.description, plan.archived_at, plan.created_at,
	(select count(*) from public.billing_plan_assignments assignment where assignment.billing_plan_id = plan.id and assignment.ended_at is null) as accounts_count,
	exists (select 1 from public.billing_plan_assignments assignment where assignment.billing_plan_id = plan.id) as ever_assigned`

func (row planRow) subject() *audit.Subject {
	return &audit.Subject{Type: planClass, ID: row.ID, UUID: row.UUID, Name: row.Name}
}

func planByUUID(ctx context.Context, uuid string, lock bool) (*planRow, error) {
	suffix := ``
	if lock {
		suffix = ` for update of plan`
	}
	rows, err := db.Select[planRow](ctx, `select `+planColumns+` from public.billing_plans plan where plan.uuid = ?::uuid`+suffix, uuid)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

func boundPlan(r *web.Request) (*planRow, *web.Response) {
	named := r.PathValue("billingPlan")
	plan, err := planByUUID(r, named, false)
	if err != nil {
		return nil, web.Fail(err)
	}
	if plan == nil {
		return nil, noModel(planClass, named)
	}

	return plan, nil
}

// planAllowances are the kinds each plan sets, in the enum's order.
func planAllowances(ctx context.Context, ids []int64) (map[int64][]PlanAllowance, error) {
	found := map[int64][]PlanAllowance{}
	if len(ids) == 0 {
		return found, nil
	}
	rows, err := db.Select[struct {
		PlanID int64
		Kind   string
		Value  *int64
	}](ctx, `select billing_plan_id as plan_id, kind, value from public.billing_plan_allowances where billing_plan_id in (?)`, db.In(ids))
	if err != nil {
		return nil, err
	}
	for _, kind := range allowanceKinds {
		for _, row := range rows {
			if row.Kind == kind.Name {
				found[row.PlanID] = append(found[row.PlanID], PlanAllowance{row.Kind, row.Value})
			}
		}
	}

	return found, nil
}

func planResources(ctx context.Context, rows []planRow) ([]PlanResource, error) {
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	allowances, err := planAllowances(ctx, ids)
	if err != nil {
		return nil, err
	}
	list := make([]PlanResource, len(rows))
	for i, row := range rows {
		prices, err := planPriceSummary(ctx, row.ID)
		if err != nil {
			return nil, err
		}
		set := allowances[row.ID]
		if set == nil {
			set = []PlanAllowance{}
		}
		list[i] = PlanResource{UUID: row.UUID, Name: row.Name, Description: row.Description, Archived: row.ArchivedAt != nil,
			ArchivedAt: api.TimeOrNull(row.ArchivedAt), Allowances: set, AccountsCount: row.AccountsCount, EverAssigned: row.EverAssigned,
			CreatedAt: api.TimeOrNull(row.CreatedAt), Prices: prices}
	}

	return list, nil
}

// planDetail is PlatformPlanController::detail: the plan read again, with its accounts
// and history.
func planDetail(ctx context.Context, uuid string) (PlanDetail, error) {
	plan, err := planByUUID(ctx, uuid, false)
	if err != nil {
		return PlanDetail{}, err
	}
	if plan == nil {
		return PlanDetail{}, errors.New("billing: the plan is gone")
	}
	resources, err := planResources(ctx, []planRow{*plan})
	if err != nil {
		return PlanDetail{}, err
	}
	accounts, err := db.Select[struct {
		UUID      string
		Name      string
		Kind      string
		StartedAt time.Time
	}](ctx, `select account.uuid::text as uuid, account.name, assignment.kind, assignment.started_at
		from public.billing_plan_assignments assignment join public.billing_accounts account on account.id = assignment.billing_account_id
		where assignment.billing_plan_id = ? and assignment.ended_at is null order by assignment.started_at limit 100`, plan.ID)
	if err != nil {
		return PlanDetail{}, err
	}
	history, err := planHistory(ctx, plan.UUID)
	if err != nil {
		return PlanDetail{}, err
	}
	detail := PlanDetail{PlanResource: resources[0], Accounts: make([]PlanAccount, len(accounts)), History: history}
	for i, account := range accounts {
		detail.Accounts[i] = PlanAccount{account.UUID, account.Name, account.Kind, api.Time(account.StartedAt)}
	}

	return detail, nil
}

func planAnswer(r *web.Request, uuid string, status int, more map[string]any) *web.Response {
	detail, err := planDetail(r, uuid)
	if err != nil {
		return web.Fail(err)
	}
	body := map[string]any{"data": detail}
	for key, value := range more {
		body[key] = value
	}

	return web.JSON(body).WithStatus(status)
}

// Plans lists plans by name (`v1.admin.billing-plans.index`): `archived=0` leaves the
// archived out, `archived=1` lists only them.
func Plans(r *web.Request) *web.Response {
	if _, refused := billingStaff(r); refused != nil {
		return refused
	}
	if invalid := rules.Validate(queryObject(r), [][2]string{{"search", "nullable|string|max:255"}, {"archived", "nullable|in:0,1"}, {"per_page", "nullable|integer"}}); invalid.Any() {
		return invalid.Response()
	}
	query := api.Query(r)
	search, _ := query["search"].(string)
	search = strings.Trim(search, " \t\n\r\x00\x0B")
	archived, _ := query["archived"].(string)
	perPage := perPageOf(r, 25)
	page := api.PageNumber(r)
	where, args := ` where true`, []any{}
	if search != "" {
		where, args = where+` and plan.name::text ilike ?`, append(args, "%"+search+"%")
	}
	switch archived {
	case "0":
		where += ` and plan.archived_at is null`
	case "1":
		where += ` and plan.archived_at is not null`
	}
	total, err := db.SelectOne[int](r, `select count(*) from public.billing_plans plan`+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[planRow](r, `select `+planColumns+` from public.billing_plans plan`+where+` order by plan.name, plan.id limit ? offset ?`,
		append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	list, err := planResources(r, rows)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(api.Paginate(r, list, total, page, perPage))
}

// Plan shows a plan's page (`v1.admin.billing-plans.show`).
func Plan(r *web.Request) *web.Response {
	plan, refused := boundPlan(r)
	if refused != nil {
		return refused
	}
	if _, refused := billingStaff(r); refused != nil {
		return refused
	}

	return planAnswer(r, plan.UUID, http.StatusOK, nil)
}

// planInput is what a plan request sent and passed.
type planInput struct {
	nameGiven, descriptionGiven, allowancesGiven bool
	name                                         string
	description                                  *string
	allowances                                   map[string]*int64
}

// planInvalid is StorePlanRequest and UpdatePlanRequest: the rules, the allowances'
// own names, and the after-check that a name is free regardless of case.
func planInvalid(ctx context.Context, fields *php.Object, editing *planRow) (*api.Invalid, planInput) {
	name := "required|string|max:120"
	if editing != nil {
		name = "sometimes|" + name
	}
	invalid := rules.Validate(fields, [][2]string{{"name", name}, {"description", "sometimes|nullable|string|max:2000"}, {"allowances", "sometimes|array"}})
	if listed, isArray := php.ObjectOf(fields.Values["allowances"]); isArray {
		for _, key := range listed.Keys {
			if _, known := allowanceKindNamed(key); !known {
				names := make([]string, len(allowanceKinds))
				for i, kind := range allowanceKinds {
					names[i] = kind.Name
				}
				invalid.Add("allowances", "The allowances may only set "+strings.Join(names, ", ")+".")

				break
			}
		}
	}
	written, labels := allowanceRules()
	invalid.Merge(rules.ValidateLabelled(fields, written, labels))
	if editing != nil {
		invalid.Merge(rules.Validate(fields, [][2]string{{"confirm_affected", "sometimes|nullable|integer|min:0"}, {"confirm_retention", "sometimes|boolean"}}))
	}
	var values planInput
	if given, present := fields.Get("name"); present {
		values.nameGiven = true
		values.name, _ = given.(string)
		if trimmed := strings.TrimSpace(values.name); trimmed != "" && !invalid.Has("name") {
			var except int64
			if editing != nil {
				except = editing.ID
			}
			taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.billing_plans where lower(name) = ? and id <> ?)`, strings.ToLower(trimmed), except)
			if err == nil && taken {
				invalid.Add("name", "A plan with this name already exists.")
			}
		}
	}
	if given, present := fields.Get("description"); present {
		values.descriptionGiven = true
		if text, isText := given.(string); isText {
			values.description = &text
		}
	}
	if listed, isArray := php.ObjectOf(fields.Values["allowances"]); isArray {
		values.allowancesGiven = true
		values.allowances = map[string]*int64{}
		for _, kind := range allowanceKinds {
			value, present := listed.Get(kind.Name)
			if !present {
				continue
			}
			if value == nil {
				values.allowances[kind.Name] = nil
			} else {
				whole := rules.Whole(value)
				values.allowances[kind.Name] = &whole
			}
		}
	} else if _, present := fields.Get("allowances"); present && fields.Values["allowances"] != nil {
		values.allowancesGiven = true
		values.allowances = map[string]*int64{}
	}

	return invalid, values
}

// allowanceDetails is the allowance map as an event records it.
func allowanceDetails(allowances map[string]*int64) any {
	if len(allowances) == 0 {
		return []any{}
	}
	out := map[string]any{}
	for kind, value := range allowances {
		if value == nil {
			out[kind] = nil
		} else {
			out[kind] = *value
		}
	}

	return out
}

func writeAllowances(ctx context.Context, plan int64, allowances map[string]*int64) error {
	for _, kind := range allowanceKinds {
		value, present := allowances[kind.Name]
		if !present {
			continue
		}
		if _, err := db.Exec(ctx, `insert into public.billing_plan_allowances (billing_plan_id, kind, value) values (?, ?, ?)`, plan, kind.Name, value); err != nil {
			return err
		}
	}

	return nil
}

// StorePlan adds a plan (`v1.admin.billing-plans.store`).
func StorePlan(r *web.Request) *web.Response {
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	invalid, values := planInvalid(r, input.JSON(r), nil)
	if invalid.Any() {
		return invalid.Response()
	}
	var uuid string
	err := db.Transaction(r, func(ctx context.Context) error {
		now := stampNow(ctx)
		created, err := db.SelectOne[planRow](ctx, `insert into public.billing_plans (uuid, name, description, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?) returning id, uuid::text as uuid, name`, values.name, values.description, now, now)
		if err != nil {
			return err
		}
		uuid = created.UUID
		if err := writeAllowances(ctx, created.ID, values.allowances); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_plan.created", Actor: &user.ID, Subject: created.subject(),
			Details: map[string]any{"name": created.Name, "allowances": allowanceDetails(values.allowances)}})
	})
	if err != nil {
		return web.Fail(err)
	}

	return planAnswer(r, uuid, http.StatusCreated, nil)
}

// UpdatePlan changes a plan (`v1.admin.billing-plans.update`); `allowances`, when sent,
// is the plan's complete set.
func UpdatePlan(r *web.Request) *web.Response {
	plan, refused := boundPlan(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	invalid, values := planInvalid(r, fields, plan)
	if invalid.Any() {
		return invalid.Response()
	}
	var confirm *int64
	if value := fields.Values["confirm_affected"]; value != nil {
		whole := rules.Whole(value)
		confirm = &whole
	}
	confirmRetention := input.Bool(fields.Values["confirm_retention"])

	committed := &afterCommit{}
	err := db.Transaction(r, func(ctx context.Context) error {
		ctx = committed.collect(ctx)
		change := func() error { return applyPlanUpdate(ctx, plan, values, user.ID, confirm) }
		if !values.allowancesGiven {
			return change()
		}
		organizationIDs, err := db.Select[int64](ctx, `select organization.id from public.organizations organization
			where organization.deleted_at is null and organization.billing_account_id in (
				select billing_account_id from public.billing_plan_assignments where billing_plan_id = ? and ended_at is null)
			order by organization.id`, plan.ID)
		if err != nil {
			return err
		}

		return guardRetention(ctx, organizationIDs, change, "plan_edited", confirmRetention)
	})
	switch {
	case input.AnswerOf(err) != nil:
		return input.AnswerOf(err)
	case err != nil:
		return web.Fail(err)
	}
	if err := committed.run(r); err != nil {
		return web.Fail(err)
	}

	return planAnswer(r, plan.UUID, http.StatusOK, nil)
}

// applyPlanUpdate is Plans::applyUpdate, under the plan's lock.
func applyPlanUpdate(ctx context.Context, plan *planRow, values planInput, actor int64, confirm *int64) error {
	locked, err := planByUUID(ctx, plan.UUID, true)
	if err != nil {
		return err
	}
	changes := map[string]any{}
	name, description := locked.Name, locked.Description
	if values.nameGiven && values.name != locked.Name {
		changes["name"] = map[string]any{"from": locked.Name, "to": values.name}
		name = values.name
	}
	if values.descriptionGiven && !samePointer(values.description, locked.Description) {
		changes["description"] = map[string]any{"from": locked.Description, "to": values.description}
		description = values.description
	}
	allowanceChanges := map[string]any{}
	if values.allowancesGiven {
		before, err := db.Select[struct {
			Kind  string
			Value *int64
		}](ctx, `select kind, value from public.billing_plan_allowances where billing_plan_id = ?`, locked.ID)
		if err != nil {
			return err
		}
		current := map[string]*int64{}
		for _, row := range before {
			current[row.Kind] = row.Value
		}
		for _, kind := range allowanceKinds {
			from, hadFrom := current[kind.Name]
			to, hasTo := values.allowances[kind.Name]
			if hadFrom != hasTo || (hadFrom && !samePointer(from, to)) {
				allowanceChanges[kind.Name] = map[string]any{"from": allowanceDetail(from, hadFrom), "to": allowanceDetail(to, hasTo)}
			}
		}
	}
	if len(allowanceChanges) > 0 {
		if affected := locked.AccountsCount; affected > 0 && (confirm == nil || *confirm != int64(affected)) {
			noun := "accounts"
			if affected == 1 {
				noun = "account"
			}

			return input.Refuse(web.JSON(map[string]any{
				"message":           fmt.Sprintf("This changes the allowances of %d billing %s. Confirm to apply it to all of them.", affected, noun),
				"affected_accounts": affected,
			}).WithStatus(http.StatusConflict))
		}
		if _, err := db.Exec(ctx, `delete from public.billing_plan_allowances where billing_plan_id = ?`, locked.ID); err != nil {
			return err
		}
		if err := writeAllowances(ctx, locked.ID, values.allowances); err != nil {
			return err
		}
		if _, devices := allowanceChanges["devices"]; devices {
			accounts, err := db.Select[int64](ctx, `select account.id from public.billing_accounts account
				where exists (select 1 from public.billing_plan_assignments assignment
					where assignment.billing_account_id = account.id and assignment.ended_at is null and assignment.billing_plan_id = ?)
				and account.deleted_at is null order by account.id`, locked.ID)
			if err != nil {
				return err
			}
			for _, account := range accounts {
				if err := recheckDeviceLimit(ctx, account); err != nil {
					return err
				}
			}
		}
	}
	if len(changes) == 0 && len(allowanceChanges) == 0 {
		return nil
	}
	if len(changes) > 0 {
		if _, err := db.Exec(ctx, `update public.billing_plans set name = ?, description = ?, updated_at = ? where id = ?`, name, description, stampNow(ctx), locked.ID); err != nil {
			return err
		}
	}
	locked.Name = name

	return audit.Record(ctx, audit.Entry{Action: "billing_plan.updated", Actor: &actor, Subject: locked.subject(),
		Details: map[string]any{"changes": emptyArray(changes), "allowances": emptyArray(allowanceChanges)}})
}

// allowanceDetail is one side of an allowance change: the value, or "default" where
// the plan sets none.
func allowanceDetail(value *int64, set bool) any {
	switch {
	case !set:
		return "default"
	case value == nil:
		return nil
	}

	return *value
}

func samePointer[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}

// recheckDeviceLimit is DeviceLimit::recheck: the month's peak raised to the devices
// holding a place now, and the 80% and 100% warnings checked once the change commits.
func recheckDeviceLimit(ctx context.Context, account int64) error {
	count, err := db.SelectOne[int64](ctx, `select count(*) from public.devices where limit_place_at is not null
		and organization_id in (select id from public.organizations where billing_account_id = ? and deleted_at is null)`, account)
	if err != nil {
		return err
	}
	month := dateText(monthStart(date.Now(ctx)))
	if _, err := db.Exec(ctx, `insert into public.billing_device_peaks (billing_account_id, month, peak) values (?, ?::date, ?)
		on conflict (billing_account_id, month) do update set peak = case when excluded.peak > billing_device_peaks.peak then excluded.peak else billing_device_peaks.peak end`,
		account, month, count); err != nil {
		return err
	}
	limit, err := accountAllowance(ctx, account, "devices")
	if err != nil {
		return err
	}

	return later(ctx, func(ctx context.Context) error {
		return CheckThresholds(ctx, account, "devices", month, count, limit)
	})
}

// guardRetention is RetentionGuard::around: a change that shortens organizations'
// telemetry retention needs confirming (409 otherwise); once confirmed, each shortened
// organization keeps its previous period for the grace days, and its account's owners
// hear of it once the change commits.
func guardRetention(ctx context.Context, organizationIDs []int64, change func() error, reason string, confirmed bool) error {
	type retained struct {
		organization *organizations.Organization
		days         int
	}
	measure := func() (map[int64]retained, error) {
		days := map[int64]retained{}
		for _, id := range organizationIDs {
			organization, err := organizations.ByID(ctx, id)
			if err != nil {
				return nil, err
			}
			if organization == nil {
				continue
			}
			effective, err := administration.RetentionDays(ctx, organization)
			if err != nil {
				return nil, err
			}
			days[id] = retained{organization, effective}
		}

		return days, nil
	}
	before, err := measure()
	if err != nil {
		return err
	}
	if err := change(); err != nil {
		return err
	}
	after, err := measure()
	if err != nil {
		return err
	}
	var shortened []int64
	for _, id := range organizationIDs {
		now, measured := after[id]
		if !measured {
			continue
		}
		if was, known := before[id]; known && now.days < was.days {
			shortened = append(shortened, id)
		}
	}
	if len(shortened) == 0 {
		return nil
	}
	until := date.Now(ctx).UTC().AddDate(0, 0, config(ctx).RetentionGraceDays)
	if !confirmed {
		listed := make([]map[string]any, len(shortened))
		for i, id := range shortened {
			listed[i] = map[string]any{"uuid": after[id].organization.UUID, "name": after[id].organization.Name,
				"from_days": before[id].days, "to_days": after[id].days}
		}
		noun := "organizations"
		if len(shortened) == 1 {
			noun = "organization"
		}

		return input.Refuse(web.JSON(map[string]any{
			"message": fmt.Sprintf("This shortens telemetry retention for %d %s. History older than the new period will be deleted from %s. Confirm to apply it.",
				len(shortened), noun, until.Format("2 January 2006")),
			"retention": map[string]any{"deletion_from": until.Format("2006-01-02T15:04:05Z"), "organizations": listed},
		}).WithStatus(http.StatusConflict))
	}
	floors := map[int64]int64{}
	for _, id := range shortened {
		floor, err := db.SelectOne[int64](ctx, `insert into public.telemetry_retention_floors (organization_id, days, until, reason, created_at) values (?, ?, ?, ?, ?) returning id`,
			id, before[id].days, until, reason, stampNow(ctx))
		if err != nil {
			return err
		}
		floors[id] = floor
	}

	return later(ctx, func(ctx context.Context) error {
		for _, id := range shortened {
			if err := warnRetention(ctx, after[id].organization, floors[id], before[id].days, after[id].days, until); err != nil {
				return err
			}
		}

		return nil
	})
}

// warnRetention is RetentionGuard::warn: one email per reduction, keyed by its floor, so
// a second change the same day is emailed too.
func warnRetention(ctx context.Context, organization *organizations.Organization, floor int64, fromDays, toDays int, until time.Time) error {
	if organization.BillingAccountID == nil {
		return nil
	}
	accounts, err := db.Select[struct {
		UUID string
		Name string
	}](ctx, `select uuid::text as uuid, name from public.billing_accounts where id = ? and deleted_at is null`, *organization.BillingAccountID)
	if err != nil || len(accounts) == 0 {
		return err
	}
	_, err = sendNotice(ctx, *organization.BillingAccountID, "retention_reduction", fmt.Sprintf("%s:floor:%d", organization.UUID, floor), BillingMail{
		Kind: "retention_reduced", AccountUUID: accounts[0].UUID, AccountName: accounts[0].Name, Organization: organization.Name,
		FromDays: fromDays, ToDays: toDays, DeletionFrom: until.Format("2006-01-02T15:04:05Z"),
	})

	return err
}

// SetPlanPrices sets a plan's prices from next month (`v1.admin.billing-plans.prices.update`);
// the answer says from when.
func SetPlanPrices(r *web.Request) *web.Response {
	plan, refused := boundPlan(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	price := "required|integer|between:0,1000000000000"
	if invalid := rules.Validate(fields, [][2]string{{"base_price", price}, {"alert_overage_price", price}, {"data_point_overage_price", price},
		{"data_point_block_size", "required|integer|between:1,1000000000"}}); invalid.Any() {
		return invalid.Response()
	}
	values := priceSet{BasePrice: rules.Whole(fields.Values["base_price"]), AlertOveragePrice: rules.Whole(fields.Values["alert_overage_price"]),
		DataPointOveragePrice: rules.Whole(fields.Values["data_point_overage_price"]), DataPointBlockSize: rules.Whole(fields.Values["data_point_block_size"])}
	from := nextMonth(date.Now(r))
	err := db.Transaction(r, func(ctx context.Context) error {
		before, err := planPrices(ctx, &plan.ID, from)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.billing_plan_prices (billing_plan_id, effective_from, base_price, alert_overage_price, data_point_overage_price,
				data_point_block_size, set_by, created_at) values (?, ?::date, ?, ?, ?, ?, ?, ?)
			on conflict (billing_plan_id, effective_from) do update set base_price = excluded.base_price, alert_overage_price = excluded.alert_overage_price,
				data_point_overage_price = excluded.data_point_overage_price, data_point_block_size = excluded.data_point_block_size,
				set_by = excluded.set_by, created_at = excluded.created_at`,
			plan.ID, dateText(from), values.BasePrice, values.AlertOveragePrice, values.DataPointOveragePrice, values.DataPointBlockSize, user.ID, stampNow(ctx)); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_plan.prices_set", Actor: &user.ID, Subject: plan.subject(),
			Details: map[string]any{"effective_from": dateText(from), "from": before.details(), "to": values.details()}})
	})
	if err != nil {
		return web.Fail(err)
	}

	return planAnswer(r, plan.UUID, http.StatusOK, map[string]any{"effective_from": dateText(from)})
}

// archivePlan archives or restores a plan; one already so stays as it is.
func archivePlan(r *web.Request, archive bool) *web.Response {
	plan, refused := boundPlan(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	if (plan.ArchivedAt != nil) != archive {
		err := db.Transaction(r, func(ctx context.Context) error {
			now := stampNow(ctx)
			var at *time.Time
			action := "billing_plan.restored"
			if archive {
				at, action = &now, "billing_plan.archived"
			}
			if _, err := db.Exec(ctx, `update public.billing_plans set archived_at = ?, updated_at = ? where id = ?`, at, now, plan.ID); err != nil {
				return err
			}

			return audit.Record(ctx, audit.Entry{Action: action, Actor: &user.ID, Subject: plan.subject(), Details: map[string]any{"name": plan.Name}})
		})
		if err != nil {
			return web.Fail(err)
		}
	}

	return planAnswer(r, plan.UUID, http.StatusOK, nil)
}

// ArchivePlan archives a plan (`v1.admin.billing-plans.archive`).
func ArchivePlan(r *web.Request) *web.Response { return archivePlan(r, true) }

// RestorePlan restores an archived plan (`v1.admin.billing-plans.restore`).
func RestorePlan(r *web.Request) *web.Response { return archivePlan(r, false) }

var errPlanAssigned = errors.New("This plan has been assigned to a billing account, so it cannot be deleted. Archive it instead.")

// DestroyPlan deletes a plan never assigned (`v1.admin.billing-plans.destroy`); one that
// was is a 409.
func DestroyPlan(r *web.Request) *web.Response {
	plan, refused := boundPlan(r)
	if refused != nil {
		return refused
	}
	user, refused := billingStaff(r)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r, func(ctx context.Context) error {
		locked, err := planByUUID(ctx, plan.UUID, true)
		if err != nil {
			return err
		}
		if locked.EverAssigned {
			return errPlanAssigned
		}
		if _, err := db.Exec(ctx, `delete from public.billing_plans where id = ?`, locked.ID); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "billing_plan.deleted", Actor: &user.ID, SubjectUUID: locked.UUID, Details: map[string]any{"name": locked.Name}})
	})
	switch {
	case errors.Is(err, errPlanAssigned):
		return api.Message(http.StatusConflict, err.Error())
	case err != nil:
		return web.Fail(err)
	}

	return web.NoContent()
}
