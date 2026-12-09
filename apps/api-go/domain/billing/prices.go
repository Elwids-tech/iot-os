package billing

import (
	"context"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// Plan prices and account overrides (spec 029 FR-027, FR-028, research R12): a change
// applies from the first day of the next UTC month, and month M uses the latest row
// that starts on or before it. A plan with none is free.

// defaultBlockSize is Prices::DEFAULT_BLOCK_SIZE.
const defaultBlockSize = 1_000_000

// priceKinds are PriceKind::values().
var priceKinds = []string{"base_price", "alert_overage_price", "data_point_overage_price"}

// priceSet is what a month is priced at, in minor units.
type priceSet struct {
	BasePrice             int64 `json:"base_price"`
	AlertOveragePrice     int64 `json:"alert_overage_price"`
	DataPointOveragePrice int64 `json:"data_point_overage_price"`
	DataPointBlockSize    int64 `json:"data_point_block_size"`
}

func (p priceSet) value(field string) int64 {
	switch field {
	case "base_price":
		return p.BasePrice
	case "alert_overage_price":
		return p.AlertOveragePrice
	case "data_point_overage_price":
		return p.DataPointOveragePrice
	}

	return p.DataPointBlockSize
}

func (p priceSet) details() map[string]any {
	return map[string]any{"base_price": p.BasePrice, "alert_overage_price": p.AlertOveragePrice,
		"data_point_overage_price": p.DataPointOveragePrice, "data_point_block_size": p.DataPointBlockSize}
}

// planPrices is Prices::planPrices: a plan's prices in force in a month.
func planPrices(ctx context.Context, plan *int64, month time.Time) (priceSet, error) {
	free := priceSet{DataPointBlockSize: defaultBlockSize}
	if plan == nil {
		return free, nil
	}
	rows, err := db.Select[priceSet](ctx, `select base_price, alert_overage_price, data_point_overage_price, data_point_block_size
		from public.billing_plan_prices where billing_plan_id = ? and effective_from <= ?::date order by effective_from desc limit 1`, *plan, dateText(month))
	if err != nil || len(rows) == 0 {
		return free, err
	}

	return rows[0], nil
}

// pricedMonth is a month's prices as the API sends them.
type pricedMonth struct {
	EffectiveFrom string `json:"effective_from"`
	priceSet
}

// PriceSummary is PriceSummary: this month's prices and next month's when a change
// waits (`next` is null otherwise).
type PriceSummary struct {
	Currency string       `json:"currency"`
	Current  pricedMonth  `json:"current"`
	Next     *pricedMonth `json:"next"`
}

func priceSummary(ctx context.Context, at func(month time.Time) (priceSet, error)) (PriceSummary, error) {
	month := monthStart(date.Now(ctx))
	next := nextMonth(month)
	current, err := at(month)
	if err != nil {
		return PriceSummary{}, err
	}
	later, err := at(next)
	if err != nil {
		return PriceSummary{}, err
	}
	summary := PriceSummary{Currency: config(ctx).Currency, Current: pricedMonth{dateText(month), current}}
	if later != current {
		summary.Next = &pricedMonth{dateText(next), later}
	}

	return summary, nil
}

// planPriceSummary is PriceSummary::forPlan.
func planPriceSummary(ctx context.Context, plan int64) (PriceSummary, error) {
	return priceSummary(ctx, func(month time.Time) (priceSet, error) { return planPrices(ctx, &plan, month) })
}
