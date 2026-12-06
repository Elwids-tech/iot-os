package devices

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/support/api"
)

// The runtime's usage.data_points.v1 reports (the PHP application's DataPointReports
// and Usage::add; spec 029 US3, ADR-036). Counts are cumulative per organization and
// UTC hour, so only an increase over the highest count seen is counted, for the billing
// account the organization belonged to at that hour. Replays and reports out of order
// change nothing.

// usageSource names the runtime's watermark.
const usageSource = "runtime"

// usageBucketLimit is the most buckets one report may carry.
const usageBucketLimit = 500

func usageRefused(message string) error {
	return &eventError{http.StatusUnprocessableEntity, "The usage.data_points.v1 payload is malformed: " + message}
}

// reportedTime reads a time the runtime wrote. The PHP application reads any text its
// date parser knows; this build reads the forms the runtime writes and holds the
// report for anything else, which the runtime then sends again.
func reportedTime(value any) (time.Time, error) {
	text, isText := value.(string)
	if isText {
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999"} {
			if at, err := time.Parse(layout, text); err == nil {
				// The database keeps whole seconds, as the PHP application writes them.
				return at.UTC().Truncate(time.Second), nil
			}
		}
	}

	return time.Time{}, &laterPart{"a time in a form the runtime does not write"}
}

// datable is the `date` rule for a value that is there: text or a number.
func datable(value any) bool {
	switch value.(type) {
	case string, float64:
		return true
	}

	return false
}

// present is the `required` rule.
func present(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case []any:
		return len(value) > 0
	case map[string]any:
		return len(value) > 0
	}

	return true
}

// wholeNumber is the `integer` rule, and the number.
func wholeNumber(value any) (int64, bool) {
	switch value := value.(type) {
	case float64:
		return int64(value), value == float64(int64(value))
	case bool:
		return phpInteger(value), value
	case string:
		number, err := strconv.ParseInt(strings.TrimPrefix(value, "+"), 10, 64)

		return number, err == nil
	}

	return 0, false
}

// usageBucket is one organization's count for one hour.
type usageBucket struct {
	organization string
	hour         time.Time
	count        int64
}

// usageCounts applies one report.
func usageCounts(ctx context.Context, p payload, now time.Time) (map[string]any, error) {
	// A version this code does not know can never be processed.
	if p["schema_version"] != float64(1) {
		return nil, &eventError{http.StatusUnprocessableEntity, "Unsupported usage.data_points.v1 schema version."}
	}
	for _, field := range []string{"generated_at", "final_through"} {
		name := strings.ReplaceAll(field, "_", " ")
		if !present(p[field]) {
			return nil, usageRefused("The " + name + " field is required.")
		}
		if !datable(p[field]) {
			return nil, usageRefused("The " + name + " field must be a valid date.")
		}
	}
	given, isThere := p["buckets"]
	if !isThere {
		return nil, usageRefused("The buckets field must be present.")
	}
	list, isList := given.([]any)
	if keyed, isKeyed := given.(map[string]any); isKeyed && len(keyed) == 0 {
		// PHP has one empty array, and it is a list.
		isList = true
	}
	if !isList {
		return nil, usageRefused("The buckets field must be a list.")
	}
	if len(list) > usageBucketLimit {
		return nil, usageRefused("The buckets field must not have more than " + strconv.Itoa(usageBucketLimit) + " items.")
	}
	rows := make([]map[string]any, len(list))
	for i, item := range list {
		rows[i], _ = item.(map[string]any)
	}
	field := func(i int, name string) string { return "The buckets." + strconv.Itoa(i) + "." + name + " field " }
	// The rules run a field at a time over every bucket, as the PHP application's do.
	for i, row := range rows {
		if !present(row["organization_uuid"]) {
			return nil, usageRefused(field(i, "organization_uuid") + "is required.")
		}
		if text, isText := row["organization_uuid"].(string); !isText || !api.IsUUID(text) {
			return nil, usageRefused(field(i, "organization_uuid") + "must be a valid UUID.")
		}
	}
	for i, row := range rows {
		if !present(row["hour"]) {
			return nil, usageRefused(field(i, "hour") + "is required.")
		}
		if !datable(row["hour"]) {
			return nil, usageRefused(field(i, "hour") + "must be a valid date.")
		}
	}
	for i, row := range rows {
		if !present(row["count"]) {
			return nil, usageRefused(field(i, "count") + "is required.")
		}
		count, whole := wholeNumber(row["count"])
		if !whole {
			return nil, usageRefused(field(i, "count") + "must be an integer.")
		}
		if count < 0 {
			return nil, usageRefused(field(i, "count") + "must be at least 0.")
		}
	}
	for i, row := range rows {
		if !present(row["final"]) {
			return nil, usageRefused(field(i, "final") + "is required.")
		}
		switch row["final"] {
		case true, false, float64(0), float64(1), "0", "1":
		default:
			return nil, usageRefused(field(i, "final") + "must be true or false.")
		}
	}

	buckets := make([]usageBucket, len(rows))
	for i, row := range rows {
		hour, err := reportedTime(row["hour"])
		if err != nil {
			return nil, err
		}
		count, _ := wholeNumber(row["count"])
		buckets[i] = usageBucket{organization: strings.ToLower(row["organization_uuid"].(string)), hour: hour, count: count}
	}
	through, err := reportedTime(p["final_through"])
	if err != nil {
		return nil, err
	}
	generated, err := reportedTime(p["generated_at"])
	if err != nil {
		return nil, err
	}
	for _, bucket := range buckets {
		if err := countBucket(ctx, bucket, now); err != nil {
			return nil, err
		}
	}

	return done(), moveWatermark(ctx, through, generated, now)
}

type storedBucket struct {
	Count            int64
	BillingAccountID *int64
}

// countBucket counts what a bucket's report adds to the highest count seen for it.
func countBucket(ctx context.Context, bucket usageBucket, now time.Time) error {
	const read = `select count, billing_account_id from public.billing_data_point_buckets where organization_uuid = ? and hour = ? for update`
	stored, err := db.Select[storedBucket](ctx, read, bucket.organization, bucket.hour)
	if err != nil {
		return err
	}
	if len(stored) == 0 {
		// The account whose assignment covered the hour (spec 023's history), else the
		// organization's account now; none when the organization is unknown.
		if _, err := db.Exec(ctx, `insert into public.billing_data_point_buckets (organization_uuid, hour, count, billing_account_id, updated_at)
			values (?, ?, 0, coalesce(
				(select billing_account_id from public.billing_account_assignments
				  where organization_uuid = ? and started_at <= ? and (ended_at is null or ended_at > ?) order by started_at desc limit 1),
				(select billing_account_id from public.organizations where uuid = ? limit 1)), ?)
			on conflict do nothing`, bucket.organization, bucket.hour, bucket.organization, bucket.hour, bucket.hour, bucket.organization, now); err != nil {
			return err
		}
		if stored, err = db.Select[storedBucket](ctx, read, bucket.organization, bucket.hour); err != nil || len(stored) == 0 {
			return err
		}
	}
	increase := bucket.count - stored[0].Count
	if increase <= 0 {
		return nil
	}
	if _, err := db.Exec(ctx, `update public.billing_data_point_buckets set count = ?, updated_at = ? where organization_uuid = ? and hour = ?`,
		bucket.count, now, bucket.organization, bucket.hour); err != nil {
		return err
	}
	// Readings of an organization nobody ever assigned are recorded and not counted. One
	// deleted since still counts for its account, and in its share under its last name.
	if stored[0].BillingAccountID == nil {
		return nil
	}
	account, err := db.Select[int64](ctx, `select id from public.billing_accounts where id = ?`, *stored[0].BillingAccountID)
	if err != nil || len(account) == 0 {
		return err
	}
	sharers, err := db.Select[usageSharer](ctx, `select id, name from (
		select id, name, 0 as place, null::timestamptz as started_at from public.organizations where uuid = ?
		union all
		select null, organization_name, 1, started_at from public.billing_account_assignments where organization_uuid = ?) known
		order by place, started_at desc limit 1`, bucket.organization, bucket.organization)
	if err != nil {
		return err
	}
	var sharer *usageSharer
	if len(sharers) > 0 {
		sharer = &sharers[0]
		sharer.uuid = bucket.organization
	}

	return addUsage(ctx, account[0], sharer, "data_points", bucket.hour, increase, now)
}

// usageSharer is the organization a count is shared to: itself, or what its
// assignments remember of it once it is deleted.
type usageSharer struct {
	ID   *int64
	Name string
	uuid string
}

type planAssignment struct {
	ID          int64
	Kind        string
	Ended       bool
	TrialEndsAt *time.Time
}

// assignmentAt is the plan assignment in force at an instant.
func assignmentAt(ctx context.Context, account int64, at time.Time) (*planAssignment, error) {
	found, err := db.Select[planAssignment](ctx, `select id, kind, ended_at is not null as ended, trial_ends_at from public.billing_plan_assignments
		where billing_account_id = ? and started_at <= ? and (ended_at is null or ended_at > ?) order by started_at desc limit 1`, account, at, at)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// addUsage is Usage::add: it counts a quantity of a monthly kind in the UTC month of
// an instant and records what goes past the allowance as overage, against the plan
// assignment whose prices apply. The account's row for the kind and month is locked,
// so concurrent counts serialize.
func addUsage(ctx context.Context, account int64, sharer *usageSharer, kind string, at time.Time, quantity int64, now time.Time) error {
	month := at.UTC().Format("2006-01") + "-01"
	if _, err := db.Exec(ctx, `insert into public.billing_usage (billing_account_id, kind, month, count, overage, updated_at) values (?, ?, ?::date, 0, 0, ?)
		on conflict do nothing`, account, kind, month, now); err != nil {
		return err
	}
	totals, err := db.Select[struct{ Count, Overage int64 }](ctx, `select count, overage from public.billing_usage
		where billing_account_id = ? and kind = ? and month = ?::date for update`, account, kind, month)
	if err != nil || len(totals) == 0 {
		return err
	}
	// The account's override, else the allowance of its plan, else the deployment's
	// default, which for these kinds is no limit. Counted late for an earlier month, it
	// is the plan of then (spec 029 D9).
	planOf := `select billing_plan_id from public.billing_plan_assignments where billing_account_id = ? and ended_at is null limit 1`
	planArguments := []any{account}
	if month != now.UTC().Format("2006-01")+"-01" {
		planOf = `select billing_plan_id from public.billing_plan_assignments
			where billing_account_id = ? and started_at <= ? and (ended_at is null or ended_at > ?) order by started_at desc limit 1`
		planArguments = []any{account, at, at}
	}
	allowances, err := db.Select[struct{ Value *int64 }](ctx, `select value from (
		select value, 0 as place from public.billing_allowance_overrides where billing_account_id = ? and kind = ?
		union all
		select value, 1 from public.billing_plan_allowances where kind = ? and billing_plan_id = (`+planOf+`)) resolved order by place limit 1`,
		append([]any{account, kind, kind}, planArguments...)...)
	if err != nil {
		return err
	}
	var allowance *int64
	if len(allowances) > 0 {
		allowance = allowances[0].Value
	}
	count := totals[0].Count + quantity
	var over int64
	if allowance != nil {
		over = max(0, min(quantity, count-*allowance))
	}
	if _, err := db.Exec(ctx, `update public.billing_usage set count = ?, overage = ?, updated_at = ? where billing_account_id = ? and kind = ? and month = ?::date`,
		count, totals[0].Overage+over, now, account, kind, month); err != nil {
		return err
	}
	if sharer != nil {
		// Shares are only written under the totals lock, so they need no lock of their own.
		if _, err := db.Exec(ctx, `insert into public.billing_usage_shares (billing_account_id, kind, month, organization_uuid, organization_id, organization_name, count)
			values (?, ?, ?::date, ?, ?, ?, ?)
			on conflict (billing_account_id, organization_uuid, kind, month) do update set organization_id = excluded.organization_id,
				organization_name = excluded.organization_name, count = greatest(0, public.billing_usage_shares.count + excluded.count)`,
			account, kind, month, sharer.uuid, sharer.ID, sharer.Name, quantity); err != nil {
			return err
		}
	}
	if over > 0 {
		// The assignment in force, except that a day which began on a trial stays the
		// trial's until the next 00:00 UTC (spec 029 FR-050).
		priced, err := assignmentAt(ctx, account, at)
		if err != nil {
			return err
		}
		if priced != nil && priced.Kind == "paid" {
			dayStart, err := assignmentAt(ctx, account, at.UTC().Truncate(24*time.Hour))
			if err != nil {
				return err
			}
			if dayStart != nil && dayStart.Kind != "paid" {
				priced = dayStart
			}
		}
		// Past a limited trial's end before the hourly run ended it, the trial ends now:
		// trials are not ported.
		if priced != nil && priced.Kind == "trial" && !priced.Ended && priced.TrialEndsAt != nil && !priced.TrialEndsAt.After(at) {
			return &laterPart{"overage past a trial's end"}
		}
		var assignment *int64
		if priced != nil {
			assignment = &priced.ID
		}
		updated, err := db.Exec(ctx, `update public.billing_overage set quantity = quantity + ?
			where billing_account_id = ? and kind = ? and month = ?::date and plan_assignment_id is not distinct from ?`, over, account, kind, month, assignment)
		if err != nil {
			return err
		}
		if changed, err := updated.RowsAffected(); err != nil {
			return err
		} else if changed == 0 {
			if _, err := db.Exec(ctx, `insert into public.billing_overage (billing_account_id, kind, month, plan_assignment_id, quantity) values (?, ?, ?::date, ?, ?)`,
				account, kind, month, assignment, over); err != nil {
				return err
			}
		}
	}
	// At 80% and at 100% of a limited allowance the account's owners are written to,
	// once a month each (UsageThresholds): the billing emails are not ported, so a count
	// that owes one is held.
	if allowance == nil || count == 0 {
		return nil
	}
	for _, percent := range []int64{80, 100} {
		if count*100 < percent**allowance {
			continue
		}
		owed, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.billing_account_owners where billing_account_id = ?)
			and not exists (select 1 from public.billing_notices where billing_account_id = ? and kind = 'usage_threshold' and key = ?)`,
			account, account, kind+":"+month[:7]+":"+strconv.FormatInt(percent, 10))
		if err != nil {
			return err
		}
		if owed {
			return &laterPart{"a usage threshold email"}
		}
	}

	return nil
}

// moveWatermark moves the watermark forward and records when the runtime last
// reported: when it built the report, not when it arrived, so a backlog reads as late
// (FR-014, SC-005). Both only move forward, and a report is never newer than now.
func moveWatermark(ctx context.Context, through, generated, now time.Time) error {
	reported := generated
	if whole := now.Truncate(time.Second); reported.After(whole) {
		reported = whole
	}
	if _, err := db.Exec(ctx, `insert into public.billing_usage_watermarks (source, final_through, reported_at) values (?, ?, ?) on conflict do nothing`,
		usageSource, through, reported); err != nil {
		return err
	}
	if _, err := db.Select[int64](ctx, `select 1 from public.billing_usage_watermarks where source = ? for update`, usageSource); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.billing_usage_watermarks set final_through = greatest(final_through, ?), reported_at = greatest(reported_at, ?) where source = ?`,
		through, reported, usageSource)

	return err
}
