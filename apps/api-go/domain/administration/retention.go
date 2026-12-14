package administration

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/organizations"
	"app/support/api"
)

// defaultRetentionDays is `devices.default_retention_days`: what the platform keeps
// without a default of its own.
const defaultRetentionDays = 400

// Retention is RetentionService::inspection: the retention in effect for the platform
// or one organization, where it comes from, and how its cleanups went.
type Retention struct {
	Days             int               `json:"days"`
	Source           string            `json:"source"`
	OverrideDays     *int              `json:"override_days"`
	Revision         int               `json:"revision"`
	PlatformDays     int               `json:"platform_days"`
	DefaultDays      int               `json:"default_days"`
	BillingDays      *int              `json:"billing_days"`
	PendingReduction *PendingReduction `json:"pending_reduction"`
	Cutoff           string            `json:"cutoff"`
	CleanupDays      int               `json:"cleanup_days"`
	Cleanup          any               `json:"cleanup"`
	CleanupFailures  int               `json:"cleanup_failures"`
}

// PendingReduction is the shorter period running grace floors still hold back.
type PendingReduction struct {
	Days  int             `json:"days"`
	From  string          `json:"from"`
	Steps []ReductionStep `json:"steps"`
}

// ReductionStep is a date cleanup shortens and the period it keeps from then.
type ReductionStep struct {
	Days int    `json:"days"`
	From string `json:"from"`
}

// retentionSetting is a row of telemetry_retention_settings.
type retentionSetting struct {
	Days     *int
	Revision int
}

func retentionSettingOf(ctx context.Context, scope string) (*retentionSetting, error) {
	rows, err := db.Select[retentionSetting](ctx, `select days, revision from public.telemetry_retention_settings where scope_key = ?`, scope)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

func scopeOf(organization *organizations.Organization) string {
	if organization == nil {
		return "platform"
	}

	return "organization:" + organization.UUID
}

// billingRetentionDays is the retention allowance of the organization's billing
// account: its override, else its open plan's, else none (`billing.defaults` sets none).
func billingRetentionDays(ctx context.Context, organization *organizations.Organization) (*int, error) {
	if organization == nil || organization.BillingAccountID == nil {
		return nil, nil
	}
	rows, err := db.Select[struct {
		Found bool
		Value *int
	}](ctx, `
		select true as found, case
		     when exists (select 1 from public.billing_allowance_overrides override
		                   where override.billing_account_id = account.id and override.kind = 'retention_days')
		       then (select override.value from public.billing_allowance_overrides override
		              where override.billing_account_id = account.id and override.kind = 'retention_days' limit 1)
		     else (select allowance.value from public.billing_plan_allowances allowance
		            where allowance.kind = 'retention_days' and allowance.billing_plan_id = (
		              select assignment.billing_plan_id from public.billing_plan_assignments assignment
		               where assignment.billing_account_id = account.id and assignment.ended_at is null
		               order by assignment.id limit 1) limit 1)
		   end::integer as value
		  from public.billing_accounts account
		 where account.id = ? and account.deleted_at is null`, *organization.BillingAccountID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return rows[0].Value, nil
}

// effectiveRetention is RetentionService::effective.
func effectiveRetention(ctx context.Context, organization *organizations.Organization) (Retention, error) {
	platform, err := retentionSettingOf(ctx, "platform")
	if err != nil {
		return Retention{}, err
	}
	var override *retentionSetting
	if organization != nil {
		if override, err = retentionSettingOf(ctx, scopeOf(organization)); err != nil {
			return Retention{}, err
		}
	}
	billing, err := billingRetentionDays(ctx, organization)
	if err != nil {
		return Retention{}, err
	}
	platformDays := defaultRetentionDays
	if platform != nil && platform.Days != nil {
		platformDays = *platform.Days
	}
	effective := Retention{PlatformDays: platformDays, DefaultDays: defaultRetentionDays, BillingDays: billing}
	switch {
	case override != nil && override.Days != nil:
		effective.Days, effective.Source = *override.Days, "organization"
	case billing != nil:
		effective.Days, effective.Source = *billing, "billing_account"
	case platform != nil && platform.Days != nil:
		effective.Days, effective.Source = *platform.Days, "platform"
	default:
		effective.Days, effective.Source = defaultRetentionDays, "default"
	}
	own := platform
	if organization != nil {
		own = override
	}
	if own != nil {
		effective.OverrideDays, effective.Revision = own.Days, own.Revision
	}
	now := date.Now(ctx).UTC()
	effective.Cutoff = now.AddDate(0, 0, -effective.Days).Format("2006-01-02T15:04:05-07:00")
	effective.CleanupDays = effective.Days
	if organization != nil {
		if effective.PendingReduction, err = pendingReduction(ctx, organization.ID, effective.Days, now); err != nil {
			return Retention{}, err
		}
		floor, err := db.SelectOne[*int](ctx, `select max(days) from public.telemetry_retention_floors
			where organization_id = ? and until > ?`, organization.ID, now)
		if err != nil {
			return Retention{}, err
		}
		if floor != nil {
			effective.CleanupDays = max(effective.Days, *floor)
		}
	}

	return effective, nil
}

// pendingReduction is RetentionService::pendingReduction: each date a running floor
// ends and the shorter period cleanup keeps from then.
func pendingReduction(ctx context.Context, organization int64, days int, now time.Time) (*PendingReduction, error) {
	floors, err := db.Select[struct {
		Days  int
		Until time.Time
	}](ctx, `select days, until from public.telemetry_retention_floors
		where organization_id = ? and until > ? and days > ? order by until, id`, organization, now, days)
	if err != nil {
		return nil, err
	}
	kept := days
	for _, floor := range floors {
		kept = max(kept, floor.Days)
	}
	var steps []ReductionStep
	for i, floor := range floors {
		next := days
		for _, later := range floors[i+1:] {
			next = max(next, later.Days)
		}
		from := floor.Until.UTC().Format("2006-01-02T15:04:05Z")
		if next < kept {
			if len(steps) > 0 && steps[len(steps)-1].From == from {
				steps = steps[:len(steps)-1]
			}
			steps = append(steps, ReductionStep{next, from})
			kept = next
		}
	}
	if len(steps) == 0 {
		return nil, nil
	}
	last := steps[len(steps)-1]

	return &PendingReduction{Days: last.Days, From: last.From, Steps: steps}, nil
}

// retentionInspection is RetentionService::inspection: the effective retention with
// the last cleanup and how many organizations' last cleanup failed.
func retentionInspection(ctx context.Context, organization *organizations.Organization) (Retention, error) {
	inspection, err := effectiveRetention(ctx, organization)
	if err != nil {
		return inspection, err
	}
	where, args := ``, []any{}
	if organization != nil {
		where, args = ` and organization_id = ?`, append(args, organization.ID)
	}
	last, err := db.Select[struct {
		At         string
		Properties string
	}](ctx, `select created_at::text as at, properties::text as properties from public.activity_log
		where event = 'retention.cleanup'`+where+` order by id desc limit 1`, args...)
	if err != nil {
		return inspection, err
	}
	if len(last) > 0 {
		cleanup := map[string]any{}
		if err := json.Unmarshal([]byte(last[0].Properties), &cleanup); err != nil {
			return inspection, err
		}
		if _, set := cleanup["at"]; !set {
			cleanup["at"] = last[0].At
		}
		inspection.Cleanup = cleanup
	}
	inspection.CleanupFailures, err = db.SelectOne[int](ctx, `select count(*) from public.activity_log
		where id in (select max(id) from public.activity_log where event = 'retention.cleanup' group by organization_id)
		  and properties->>'status' = 'failed'`+where, args...)

	return inspection, err
}

// retentionKeeper is the `can:manage-retention` gate: super administrators, and
// platform staff whose role grants it.
func retentionKeeper(r *web.Request) (*authentication.User, *web.Response) {
	user := authentication.Current(r)
	if user.IsSuperAdmin {
		return user, nil
	}
	held, err := authorization.Platform(r, user.ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if !held[authorization.PlatformManageRetention] {
		return nil, api.Message(http.StatusForbidden, "This action is unauthorized.")
	}

	return user, nil
}

// retentionTarget is the organization the path names, or nil for the platform's own
// setting; the binding answers before the gate, as in the PHP application.
func retentionTarget(r *web.Request) (*organizations.Organization, *authentication.User, *web.Response) {
	var organization *organizations.Organization
	if r.PathValue("organization") != "" {
		found, refused := bound(r)
		if refused != nil {
			return nil, nil, refused
		}
		organization = found
	}
	user, refused := retentionKeeper(r)

	return organization, user, refused
}

// PlatformRetention shows the retention in effect (`v1.admin.settings.telemetry-retention.show`
// and the organization's `v1.admin.organizations.settings.telemetry-retention.show`).
func PlatformRetention(r *web.Request) *web.Response {
	organization, _, refused := retentionTarget(r)
	if refused != nil {
		return refused
	}
	inspection, err := retentionInspection(r, organization)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": inspection})
}

var (
	errRetentionStale     = errors.New("Retention settings changed. Refresh before saving.")
	errRetentionUnconfirm = errors.New("Confirm the shorter retention period. Older measurements will be permanently deleted during cleanup.")
)

// retentionNumber is one of the update's integer fields under Laravel's `integer`,
// `min` and `max` rules; ok is false when a message was recorded.
func retentionNumber(invalid *api.Invalid, field, label string, value any, least, most int64) (int64, bool) {
	number, isInteger := integerOf(value)
	if !isInteger {
		invalid.Add(field, "The "+label+" field must be an integer.")
		// The size rules still run: on a number its value, on a list its length.
		size, measured := math.NaN(), false
		switch value := value.(type) {
		case float64:
			size, measured = value, true
		case string:
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
				size, measured = parsed, true
			} else {
				size = float64(len([]rune(value)))
			}
		case []any:
			if len(value) < int(least) {
				invalid.Add(field, "The "+label+" field must have at least "+strconv.FormatInt(least, 10)+" items.")
			}

			return 0, false
		}
		if size < float64(least) {
			invalid.Add(field, "The "+label+" field must be at least "+strconv.FormatInt(least, 10)+".")
		}
		if measured && most >= 0 && size > float64(most) {
			invalid.Add(field, "The "+label+" field must not be greater than "+strconv.FormatInt(most, 10)+".")
		}

		return 0, false
	}
	switch {
	case number < least:
		invalid.Add(field, "The "+label+" field must be at least "+strconv.FormatInt(least, 10)+".")
	case most >= 0 && number > most:
		invalid.Add(field, "The "+label+" field must not be greater than "+strconv.FormatInt(most, 10)+".")
	default:
		return number, true
	}

	return 0, false
}

// UpdatePlatformRetention sets the platform's default or an organization's override
// (`…telemetry-retention.update`): a stale revision is refused, and a shorter period
// must be confirmed. A confirmed shorter override ends a billing change's grace.
func UpdatePlatformRetention(r *web.Request) *web.Response {
	organization, user, refused := retentionTarget(r)
	if refused != nil {
		return refused
	}
	fields := authentication.Fields(r)
	invalid := &api.Invalid{}
	var days *int
	daysValue, daysPresent := fields["days"]
	switch {
	case !daysPresent:
		invalid.Add("days", "The days field must be present.")
	case daysValue != nil:
		if number, ok := retentionNumber(invalid, "days", "days", daysValue, 1, 36500); ok {
			value := int(number)
			days = &value
		}
	}
	revision := 0
	if revisionValue := fields["revision"]; !authentication.Filled(revisionValue) {
		invalid.Add("revision", "The revision field is required.")
	} else if number, ok := retentionNumber(invalid, "revision", "revision", revisionValue, 0, -1); ok {
		revision = int(number)
	}
	confirmed := false
	if value, present := fields["confirmed_reduction"]; present {
		truth, isBoolean := phpBoolean(value)
		if !isBoolean {
			invalid.Add("confirmed_reduction", "The confirmed reduction field must be true or false.")
		}
		confirmed = truth
	}
	if invalid.Any() {
		return invalid.Response()
	}

	err := db.Transaction(r, func(ctx context.Context) error {
		return UpdateRetention(ctx, organization, days, revision, confirmed, user.ID)
	})
	switch {
	case errors.Is(err, errRetentionStale):
		return api.Message(http.StatusConflict, err.Error())
	case errors.Is(err, errRetentionUnconfirm):
		return api.Message(http.StatusUnprocessableEntity, err.Error())
	case err != nil:
		return web.Fail(err)
	}
	inspection, err := retentionInspection(r, organization)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": inspection})
}

// RetentionOrganization is RetentionOrganizationResource: enough to choose one.
type RetentionOrganization struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// RetentionOrganizations is the settings page's organization picker
// (`v1.admin.settings.telemetry-retention.organizations`): name or slug containing the
// search, by name, for anyone who may manage retention.
func RetentionOrganizations(r *web.Request) *web.Response {
	if _, refused := retentionKeeper(r); refused != nil {
		return refused
	}
	search, _ := api.Query(r)["search"].(string)
	search = strings.Trim(search, " \t\n\r\x00\x0B")
	perPage := min(max(perPageOf(r), 1), 100)
	page := api.PageNumber(r)
	where, args := ` where deleted_at is null`, []any{}
	if search != "" {
		where, args = where+` and (name::text ilike ? or slug::text ilike ?)`, append(args, "%"+search+"%", "%"+search+"%")
	}
	total, err := db.SelectOne[int](r, `select count(*) from public.organizations`+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[RetentionOrganization](r, `select uuid::text as uuid, name from public.organizations`+where+`
		order by name, id limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(api.Paginate(r, rows, total, page, perPage))
}

// UpdateRetention is RetentionService::update, inside the caller's transaction: the
// organization's (or, for nil, the platform's) retention override set to days (nil
// to fall back), at the revision the caller read; a shortening needs confirmed. It
// answers errRetentionStale and errRetentionUnconfirm as PHP's 409 and 422.
func UpdateRetention(ctx context.Context, organization *organizations.Organization, days *int, revision int, confirmed bool, actor int64) error {
	scope := scopeOf(organization)
	now := date.Now(ctx).UTC().Truncate(time.Second)
	var organizationID *int64
	if organization != nil {
		organizationID = &organization.ID
	}
	// Default changes serialize with overrides, so a reduction is judged against one default.
	if _, err := db.Exec(ctx, `insert into public.telemetry_retention_settings (scope_key, revision, created_at, updated_at)
		values ('platform', 0, ?, ?) on conflict do nothing`, now, now); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `select id from public.telemetry_retention_settings where scope_key = 'platform' for update`); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `insert into public.telemetry_retention_settings (scope_key, organization_id, revision, created_at, updated_at)
		values (?, ?, 0, ?, ?) on conflict do nothing`, scope, organizationID, now, now); err != nil {
		return err
	}
	current, err := db.SelectOne[int](ctx, `select revision from public.telemetry_retention_settings where scope_key = ? for update`, scope)
	if err != nil {
		return err
	}
	if current != revision {
		return errRetentionStale
	}
	before, err := effectiveRetention(ctx, organization)
	if err != nil {
		return err
	}
	after := defaultRetentionDays
	switch {
	case days != nil:
		after = *days
	case organization != nil && before.BillingDays != nil:
		after = *before.BillingDays
	case organization != nil:
		platform, err := effectiveRetention(ctx, nil)
		if err != nil {
			return err
		}
		after = platform.Days
	}
	if after < before.Days && !confirmed {
		return errRetentionUnconfirm
	}
	if _, err := db.Exec(ctx, `update public.telemetry_retention_settings set days = ?, revision = ?, updated_by = ?, updated_at = ?
		where scope_key = ?`, days, revision+1, actor, now, scope); err != nil {
		return err
	}
	subject := ""
	if organization != nil {
		subject = organization.UUID
		if after < before.Days {
			if _, err := db.Exec(ctx, `delete from public.telemetry_retention_floors where organization_id = ?`, organization.ID); err != nil {
				return err
			}
		}
	}
	if err := audit.Record(ctx, audit.Entry{
		Action: "telemetry.retention.updated", Organization: organizationID, Actor: &actor, SubjectUUID: subject,
		Details: map[string]any{"before_days": before.Days, "after_days": after, "override_days": days},
	}); err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{"scope": scope, "revision": revision + 1})
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `insert into public.device_outbox (uuid, type, payload, created_at)
		values (gen_random_uuid(), 'settings.retention.changed.v1', ?::jsonb, ?)`, string(payload), now)

	return err
}
