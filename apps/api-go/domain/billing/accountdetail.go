package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/support/api"
)

// What a billing account's page and its lists are made of: its allowances and where
// each comes from, its usage this month, its prices with overrides, and its history.

// ResolvedAllowance is one of an account's allowances and where it comes from
// (`override`, `plan` or `default`; ADR-035).
type ResolvedAllowance struct {
	Kind   string  `json:"kind"`
	Value  *int64  `json:"value"`
	Source string  `json:"source"`
	Note   *string `json:"note"`
}

// accountAllowances is Allowances::all: every kind, in the enum's order.
func accountAllowances(ctx context.Context, account int64) ([]ResolvedAllowance, error) {
	overrides, err := db.Select[struct {
		Kind  string
		Value *int64
		Note  *string
	}](ctx, `select kind, value, note from public.billing_allowance_overrides where billing_account_id = ?`, account)
	if err != nil {
		return nil, err
	}
	plan, err := db.Select[struct {
		Kind  string
		Value *int64
	}](ctx, `select kind, value from public.billing_plan_allowances where billing_plan_id = (
		select billing_plan_id from public.billing_plan_assignments where billing_account_id = ? and ended_at is null limit 1)`, account)
	if err != nil {
		return nil, err
	}
	resolved := make([]ResolvedAllowance, 0, len(allowanceKinds))
	for _, kind := range allowanceKinds {
		entry := ResolvedAllowance{Kind: kind.Name, Value: allowanceDefault(ctx, kind.Name), Source: "default"}
		for _, row := range plan {
			if row.Kind == kind.Name {
				entry = ResolvedAllowance{Kind: kind.Name, Value: row.Value, Source: "plan"}
			}
		}
		for _, row := range overrides {
			if row.Kind == kind.Name {
				entry = ResolvedAllowance{Kind: kind.Name, Value: row.Value, Source: "override", Note: row.Note}
			}
		}
		resolved = append(resolved, entry)
	}

	return resolved, nil
}

func allowanceOf(resolved []ResolvedAllowance, kind string) *int64 {
	for _, entry := range resolved {
		if entry.Kind == kind {
			return entry.Value
		}
	}

	return nil
}

// UsageShare is one organization's part of a month's count.
type UsageShare struct {
	OrganizationUUID string `json:"organization_uuid"`
	Name             string `json:"name"`
	Count            int64  `json:"count"`
}

// MonthlyUsage is UsageResource: an account's use of one kind in a month. Data points
// carry how far the runtime's reports cover it; devices their peak and whether more hold
// a place than the limit allows.
type MonthlyUsage struct {
	Kind          string
	Month         string
	Count         int64
	Allowance     *int64
	Left          *int64
	Overage       int64
	Organizations []UsageShare
	Final, Stale  bool
	ReportedAt    *string
	StaleAfter    int
	Peak          int64
	OverLimit     bool
}

type usageBase struct {
	Kind          string       `json:"kind"`
	Month         string       `json:"month"`
	Count         int64        `json:"count"`
	Allowance     *int64       `json:"allowance"`
	Left          *int64       `json:"left"`
	Overage       int64        `json:"overage"`
	Organizations []UsageShare `json:"organizations"`
}

// MarshalJSON adds the data points' report fields and the devices' peak, as
// UsageResource does for those kinds only.
func (u MonthlyUsage) MarshalJSON() ([]byte, error) {
	base := usageBase{u.Kind, u.Month, u.Count, u.Allowance, u.Left, u.Overage, u.Organizations}
	switch u.Kind {
	case "data_points":
		return json.Marshal(struct {
			usageBase
			Final      bool    `json:"final"`
			ReportedAt *string `json:"reported_at"`
			Stale      bool    `json:"stale"`
			StaleAfter int     `json:"stale_after_seconds"`
		}{base, u.Final, u.ReportedAt, u.Stale, u.StaleAfter})
	case "devices":
		return json.Marshal(struct {
			usageBase
			Peak      int64 `json:"peak_this_month"`
			OverLimit bool  `json:"over_limit"`
		}{base, u.Peak, u.OverLimit})
	}

	return json.Marshal(base)
}

// usageKinds are Usage::COUNTED, in display order.
var usageKinds = []string{"alerts", "sms", "data_points"}

// accountUsage is Usage::forAccount for this month: each counted kind with each
// organization's share, then devices.
func accountUsage(ctx context.Context, account int64, allowances []ResolvedAllowance) ([]MonthlyUsage, error) {
	return accountUsageIn(ctx, account, allowances, monthStart(date.Now(ctx)), true)
}

// accountUsageIn is Usage::forAccount for a month, without SMS when the deployment
// cannot send it and the reader is no platform administrator.
func accountUsageIn(ctx context.Context, account int64, allowances []ResolvedAllowance, start time.Time, withSMS bool) ([]MonthlyUsage, error) {
	month := dateText(start)
	earlier := start.Before(monthStart(date.Now(ctx)))
	totals, err := db.Select[struct {
		Kind           string
		Count, Overage int64
	}](ctx, `select kind, count, overage from public.billing_usage where billing_account_id = ? and month = ?::date and kind in ('alerts', 'sms', 'data_points')`, account, month)
	if err != nil {
		return nil, err
	}
	shares, err := db.Select[struct {
		Kind string
		UsageShare
	}](ctx, `select kind, organization_uuid::text as organization_uuid, organization_name as name, count from public.billing_usage_shares
		where billing_account_id = ? and month = ?::date and kind in ('alerts', 'sms', 'data_points') order by organization_name, organization_uuid`, account, month)
	if err != nil {
		return nil, err
	}
	final, reportedAt, stale, err := dataPointReports(ctx, start)
	if err != nil {
		return nil, err
	}
	staleAfter := config(ctx).UsageStaleSeconds
	var usage []MonthlyUsage
	for _, kind := range usageKinds {
		if kind == "sms" && !withSMS {
			continue
		}
		entry := MonthlyUsage{Kind: kind, Month: month, Allowance: allowanceOf(allowances, kind), Organizations: []UsageShare{}}
		for _, total := range totals {
			if total.Kind == kind {
				entry.Count, entry.Overage = total.Count, total.Overage
			}
		}
		for _, share := range shares {
			if share.Kind == kind {
				entry.Organizations = append(entry.Organizations, share.UsageShare)
			}
		}
		if !earlier {
			entry.Left = leftOf(entry.Allowance, entry.Count)
		}
		if kind == "data_points" {
			entry.Final, entry.ReportedAt, entry.Stale, entry.StaleAfter = final, reportedAt, stale, staleAfter
		}
		usage = append(usage, entry)
	}
	if earlier {
		// An earlier month shows its peak.
		peak, err := db.Select[int64](ctx, `select peak from public.billing_device_peaks where billing_account_id = ? and month = ?::date`, account, month)
		if err != nil {
			return nil, err
		}
		var highest int64
		if len(peak) > 0 {
			highest = peak[0]
		}

		return append(usage, MonthlyUsage{Kind: "devices", Month: month, Count: highest, Allowance: allowanceOf(allowances, "devices"),
			Organizations: []UsageShare{}, Peak: highest}), nil
	}
	devices, err := deviceUsage(ctx, account, month, allowanceOf(allowances, "devices"))
	if err != nil {
		return nil, err
	}

	return append(usage, devices), nil
}

func leftOf(allowance *int64, count int64) *int64 {
	if allowance == nil {
		return nil
	}
	left := max(0, *allowance-count)

	return &left
}

// deviceUsage is Usage::deviceUsage for this month: the devices holding a place now and
// each organization's, with the month's peak.
func deviceUsage(ctx context.Context, account int64, month string, allowance *int64) (MonthlyUsage, error) {
	peak, err := db.Select[int64](ctx, `select peak from public.billing_device_peaks where billing_account_id = ? and month = ?::date`, account, month)
	if err != nil {
		return MonthlyUsage{}, err
	}
	placed, err := db.Select[UsageShare](ctx, `select organization.uuid::text as organization_uuid, organization.name, count(*) as count from public.devices device
		join public.organizations organization on organization.id = device.organization_id
		where organization.billing_account_id = ? and organization.deleted_at is null and device.limit_place_at is not null
		group by organization.uuid, organization.name order by organization.name, organization.uuid`, account)
	if err != nil {
		return MonthlyUsage{}, err
	}
	var total int64
	for _, share := range placed {
		total += share.Count
	}
	highest := total
	if len(peak) > 0 {
		highest = max(peak[0], total)
	}
	over := allowance != nil && total > *allowance
	if placed == nil {
		placed = []UsageShare{}
	}

	return MonthlyUsage{Kind: "devices", Month: month, Count: total, Allowance: allowance, Left: leftOf(allowance, total),
		Organizations: placed, Peak: highest, OverLimit: over}, nil
}

// dataPointReports is Usage::dataPointReports: final once the runtime's watermark passed
// the month's end; stale when an open month has not been reported for longer than
// BILLING_USAGE_REPORT_STALE_SECONDS.
func dataPointReports(ctx context.Context, month time.Time) (final bool, reportedAt *string, stale bool, err error) {
	marks, err := db.Select[struct{ FinalThrough, ReportedAt time.Time }](ctx,
		`select final_through, reported_at from public.billing_usage_watermarks where source = 'runtime'`)
	if err != nil {
		return false, nil, false, err
	}
	if len(marks) == 0 {
		return false, nil, true, nil
	}
	at := marks[0].ReportedAt.UTC()
	text := at.Format("2006-01-02T15:04:05Z")
	final = !marks[0].FinalThrough.Before(nextMonth(month))
	stale = !final && at.Before(date.Now(ctx).Add(-time.Duration(config(ctx).UsageStaleSeconds)*time.Second))

	return final, &text, stale, nil
}

// PriceOverride is one overridden price this month and next; null is the plan's.
type PriceOverride struct {
	Price     string  `json:"price"`
	Value     *int64  `json:"value"`
	Note      *string `json:"note"`
	NextValue *int64  `json:"next_value"`
	NextNote  *string `json:"next_note"`
}

type overrideRow struct {
	Value *int64
	Note  *string
}

func priceOverrideAt(ctx context.Context, account int64, price string, month time.Time) (*overrideRow, error) {
	rows, err := db.Select[overrideRow](ctx, `select value, note from public.billing_price_overrides
		where billing_account_id = ? and price = ? and effective_from <= ?::date order by effective_from desc limit 1`, account, price, dateText(month))
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

// accountPrices is Prices::for: the plan's prices in a month with the account's overrides.
func accountPrices(ctx context.Context, account int64, plan *int64, month time.Time) (priceSet, error) {
	prices, err := planPrices(ctx, plan, month)
	if err != nil {
		return prices, err
	}
	for _, price := range priceKinds {
		row, err := priceOverrideAt(ctx, account, price, month)
		if err != nil {
			return prices, err
		}
		if row == nil || row.Value == nil {
			continue
		}
		switch price {
		case "base_price":
			prices.BasePrice = *row.Value
		case "alert_overage_price":
			prices.AlertOveragePrice = *row.Value
		case "data_point_overage_price":
			prices.DataPointOveragePrice = *row.Value
		}
	}

	return prices, nil
}

// priceOverrideList is Prices::overrideList.
func priceOverrideList(ctx context.Context, account int64) ([]PriceOverride, error) {
	month := monthStart(date.Now(ctx))
	list := []PriceOverride{}
	for _, price := range priceKinds {
		current, err := priceOverrideAt(ctx, account, price, month)
		if err != nil {
			return nil, err
		}
		next, err := priceOverrideAt(ctx, account, price, nextMonth(month))
		if err != nil {
			return nil, err
		}
		entry := PriceOverride{Price: price}
		if current != nil && current.Value != nil {
			entry.Value, entry.Note = current.Value, current.Note
		}
		if next != nil && next.Value != nil {
			entry.NextValue, entry.NextNote = next.Value, next.Note
		}
		if entry.Value == nil && entry.NextValue == nil {
			continue
		}
		list = append(list, entry)
	}

	return list, nil
}

// AccountChange is one changed field of a history entry, as text.
type AccountChange struct {
	Field string  `json:"field"`
	From  *string `json:"from"`
	To    *string `json:"to"`
}

// AccountHistoryEntry is BillingAccountHistoryResource.
type AccountHistoryEntry struct {
	At           string          `json:"at"`
	Action       string          `json:"action"`
	Actor        *HistoryActor   `json:"actor"`
	Organization *HistoryNamed   `json:"organization,omitempty"`
	User         *HistoryActor   `json:"user,omitempty"`
	Changes      []AccountChange `json:"changes,omitempty"`
}

var historyRank = map[string]int{"created": 0, "updated": 1, "owner_added": 1, "owner_removed": 1, "organization_left": 2, "organization_joined": 3}

var historyActions = map[string]string{
	"billing_account.created": "created", "billing_account.updated": "updated",
	"billing_account.owner_added": "owner_added", "billing_account.owner_removed": "owner_removed",
	"billing_account.plan_assigned": "updated", "billing_account.plan_removed": "updated",
	"billing_account.allowance_overridden": "updated", "billing_account.allowance_override_removed": "updated",
	"billing_account.price_overridden": "updated", "billing_account.billing_details_updated": "updated",
	"billing_account.trial_started": "updated", "billing_account.trial_changed": "updated", "billing_account.trial_ended": "updated",
}

type historyRow struct {
	at           time.Time
	action       string
	actor        *int64
	organization *HistoryNamed
	user         *HistoryActor
	changes      []AccountChange
}

// accountHistory is BillingAccountHistory::for: the account's audit events, the
// organizations that joined and left it, newest first, the latest 100.
func accountHistory(ctx context.Context, account int64, uuid string) ([]AccountHistoryEntry, error) {
	events, err := db.Select[struct {
		Event      string
		CauserID   *int64
		Properties *string
		CreatedAt  time.Time
	}](ctx, `select event, causer_id, properties::text as properties, created_at from public.activity_log
		where subject_uuid = ? and event = any(?) order by created_at desc, id desc limit 100`, uuid, historyEventNames())
	if err != nil {
		return nil, err
	}
	var rows []historyRow
	for _, event := range events {
		details := map[string]any{}
		if event.Properties != nil {
			_ = json.Unmarshal([]byte(*event.Properties), &details)
		}
		row := historyRow{at: event.CreatedAt, action: historyActions[event.Event], actor: event.CauserID}
		switch event.Event {
		case "billing_account.owner_added", "billing_account.owner_removed":
			row.user = &HistoryActor{ID: int64(phpNumber(details["user_id"])), Name: jsonText(details["user_name"])}
		case "billing_account.updated", "billing_account.billing_details_updated":
			row.changes = fieldChanges(details["changes"])
		case "billing_account.price_overridden":
			from := priceText(details["from"])
			to := priceText(details["to"]) + " from " + parseDay(jsonText(details["effective_from"])).Format("2 Jan 2006")
			row.changes = []AccountChange{{jsonText(details["price"]), &from, &to}}
		case "billing_account.plan_assigned", "billing_account.plan_removed":
			row.changes = []AccountChange{{"plan", nestedText(details["from"], "name"), nestedText(details["to"], "name")}}
		case "billing_account.trial_started":
			none, to := "none", trialText(nestedString(details["plan"], "name"), details["ends_at"])
			row.changes = []AccountChange{{"trial", &none, &to}}
		case "billing_account.trial_changed":
			from := trialText(nestedString(details["from"], "plan"), nestedValue(details["from"], "ends_at"))
			to := trialText(nestedString(details["to"], "plan"), nestedValue(details["to"], "ends_at"))
			row.changes = []AccountChange{{"trial", &from, &to}}
		case "billing_account.trial_ended":
			from := nestedString(details["plan"], "name")
			if details["from"] == "trial_unpaid" {
				from += ", ended without a payment method"
			}
			var to string
			switch {
			case details["reason"] == "plan_changed":
				to = "ended by a plan change"
			case details["reason"] == "plan_removed":
				to = "ended when the plan was removed"
			case details["reason"] == "trial_started":
				to = "ended by a new trial"
			case details["reason"] == "account_deleted":
				to = "ended when the account was deleted"
			case details["to"] == "paid":
				to = "paid from " + parseInstant(jsonText(details["at"])).Add(-time.Microsecond).AddDate(0, 0, 1).Format("2 Jan 2006")
			default:
				to = "ended without a payment method"
			}
			row.changes = []AccountChange{{"trial", &from, &to}}
		case "billing_account.allowance_overridden", "billing_account.allowance_override_removed":
			kind := jsonText(details["kind"])
			field := kind
			if kind == "organizations" {
				field = "organization_limit"
			}
			from, to := accountAllowanceText(details["from"], kind), accountAllowanceText(details["to"], kind)
			row.changes = []AccountChange{{field, &from, &to}}
		}
		rows = append(rows, row)
	}
	assignments, err := db.Select[struct {
		OrganizationUUID string
		OrganizationName string
		StartedAt        time.Time
		EndedAt          *time.Time
		AssignedBy       *int64
		EndedBy          *int64
	}](ctx, `select organization_uuid::text as organization_uuid, organization_name, started_at, ended_at, assigned_by, ended_by
		from public.billing_account_assignments where billing_account_id = ? order by started_at desc, id desc limit 100`, account)
	if err != nil {
		return nil, err
	}
	for _, joined := range assignments {
		rows = append(rows, historyRow{at: joined.StartedAt, action: "organization_joined", actor: joined.AssignedBy,
			organization: &HistoryNamed{UUID: joined.OrganizationUUID, Name: joined.OrganizationName}})
	}
	departures, err := db.Select[struct {
		OrganizationUUID string
		OrganizationName string
		EndedAt          time.Time
		EndedBy          *int64
	}](ctx, `select organization_uuid::text as organization_uuid, organization_name, ended_at, ended_by
		from public.billing_account_assignments where billing_account_id = ? and ended_at is not null order by ended_at desc, id desc limit 100`, account)
	if err != nil {
		return nil, err
	}
	for _, left := range departures {
		rows = append(rows, historyRow{at: left.EndedAt, action: "organization_left", actor: left.EndedBy,
			organization: &HistoryNamed{UUID: left.OrganizationUUID, Name: left.OrganizationName}})
	}
	// Timestamps keep whole seconds, so steps of one request tie; the rank keeps their order.
	sortKey := func(row historyRow) string {
		return row.at.UTC().Format("2006-01-02 15:04:05.000000") + strconv.Itoa(historyRank[row.action])
	}
	slices.SortStableFunc(rows, func(a, b historyRow) int { return strings.Compare(sortKey(b), sortKey(a)) })
	if len(rows) > 100 {
		rows = rows[:100]
	}
	names, err := actorNames(ctx, rows)
	if err != nil {
		return nil, err
	}
	entries := make([]AccountHistoryEntry, 0, len(rows))
	for _, row := range rows {
		entry := AccountHistoryEntry{At: api.Time(row.at), Action: row.action, Organization: row.organization, User: row.user, Changes: row.changes}
		if row.actor != nil {
			if name, known := names[*row.actor]; known {
				entry.Actor = &HistoryActor{ID: *row.actor, Name: name}
			}
		}
		entries = append(entries, entry)
	}

	return entries, nil
}

func historyEventNames() []string {
	names := make([]string, 0, len(historyActions))
	for name := range historyActions {
		names = append(names, name)
	}
	slices.Sort(names)

	return names
}

func actorNames(ctx context.Context, rows []historyRow) (map[int64]string, error) {
	var ids []int64
	for _, row := range rows {
		if row.actor != nil {
			ids = append(ids, *row.actor)
		}
	}
	names := map[int64]string{}
	if len(ids) == 0 {
		return names, nil
	}
	found, err := db.Select[struct {
		ID   int64
		Name string
	}](ctx, `select id, name from public.users where id = any(?)`, ids)
	for _, user := range found {
		names[user.ID] = user.Name
	}

	return names, err
}

// fieldChanges reads `changes` as BillingAccountChange::text writes each value.
func fieldChanges(raw any) []AccountChange {
	changes, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	// jsonb keeps its keys shorter first, and PHP decodes them in that order.
	var list []AccountChange
	for _, field := range sortedKeys(changes) {
		change, _ := changes[field].(map[string]any)
		list = append(list, AccountChange{field, changeText(change["from"]), changeText(change["to"])})
	}

	return list
}

func accountAllowanceText(value any, kind string) string {
	if described, known := allowanceKindNamed(kind); known && described.Switch {
		if phpNumber(value) == 1 {
			return "On"
		}

		return "Off"
	}
	if value == nil {
		return "Unlimited"
	}

	return jsonText(value)
}

func trialText(plan string, endsAt any) string {
	if endsAt == nil {
		return plan + ", no end date"
	}

	return plan + " until " + parseInstant(jsonText(endsAt)).Add(-time.Microsecond).Format("2 Jan 2006")
}

func priceText(value any) string {
	if value == nil {
		return "the plan price"
	}

	return moneyFormat(int64(phpNumber(value)))
}

func nestedValue(value any, key string) any {
	object, _ := value.(map[string]any)

	return object[key]
}

func nestedString(value any, key string) string { return jsonText(nestedValue(value, key)) }

func nestedText(value any, key string) *string {
	return changeText(nestedValue(value, key))
}

// jsonText is PHP's (string) cast of a decoded JSON value.
func jsonText(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	case bool:
		if value {
			return "1"
		}

		return ""
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case json.Number:
		return value.String()
	}

	return fmt.Sprint(value)
}

func phpNumber(value any) float64 {
	switch value := value.(type) {
	case float64:
		return value
	case bool:
		if value {
			return 1
		}
	case string:
		number, _ := strconv.ParseFloat(strings.TrimSpace(value), 64)

		return number
	case json.Number:
		number, _ := value.Float64()

		return number
	}

	return 0
}

func parseDay(text string) time.Time {
	at, err := time.Parse(time.DateOnly, text)
	if err != nil {
		return parseInstant(text)
	}

	return at
}

func parseInstant(text string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", time.DateOnly} {
		if at, err := time.Parse(layout, text); err == nil {
			return at.UTC()
		}
	}

	return time.Now().UTC()
}
