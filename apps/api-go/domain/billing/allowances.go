package billing

import (
	"context"
	"strconv"

	"go.laravel.com/db"
)

// allowanceKind is AllowanceKind (ADR-035): what a plan can limit. A nil value is
// unlimited, except for retention, where none means the platform's setting applies; the
// switches are 0 or 1.
type allowanceKind struct {
	Name, Label, Attribute string
	Switch, Monthly        bool
	Minimum, Maximum       int64
}

func (k allowanceKind) allowsUnlimited() bool { return k.Name != "retention_days" && !k.Switch }

// allowanceKinds are AllowanceKind::cases(), in their order.
var allowanceKinds = []allowanceKind{
	{Name: "alerts", Label: "alert allowance", Attribute: "alert allowance", Monthly: true, Maximum: 1_000_000_000_000},
	{Name: "sms", Label: "SMS allowance", Attribute: "SMS allowance", Monthly: true, Maximum: 1_000_000_000_000},
	{Name: "devices", Label: "device limit", Attribute: "device limit", Maximum: 1_000_000_000_000},
	{Name: "data_points", Label: "data point allowance", Attribute: "data point allowance", Monthly: true, Maximum: 1_000_000_000_000},
	{Name: "retention_days", Label: "retention period", Attribute: "retention", Minimum: 1, Maximum: 36500},
	{Name: "organizations", Label: "organization limit", Attribute: "organization limit", Maximum: 100000},
	{Name: "branding", Label: "branding", Attribute: "branding", Switch: true, Maximum: 1},
	{Name: "custom_domain", Label: "custom domain", Attribute: "custom domain", Switch: true, Maximum: 1},
	{Name: "hide_powered_by", Label: `hidden "Powered by" line`, Attribute: `hidden "Powered by" line`, Switch: true, Maximum: 1},
}

func allowanceKindNamed(name string) (allowanceKind, bool) {
	for _, kind := range allowanceKinds {
		if kind.Name == name {
			return kind, true
		}
	}

	return allowanceKind{}, false
}

// allowanceRules are PlanAllowanceRules::rules for each kind, with their attributes.
func allowanceRules() ([][2]string, map[string]string) {
	var written [][2]string
	labels := map[string]string{}
	for _, kind := range allowanceKinds {
		rule := "integer|min:" + strconv.FormatInt(kind.Minimum, 10) + "|max:" + strconv.FormatInt(kind.Maximum, 10)
		if kind.allowsUnlimited() {
			rule = "nullable|" + rule
		}
		written = append(written, [2]string{"allowances." + kind.Name, rule})
		labels["allowances."+kind.Name] = kind.Attribute
	}

	return written, labels
}

// allowanceDefault is `billing.defaults`: what an account gets that neither an override
// nor its plan sets.
func allowanceDefault(ctx context.Context, kind string) *int64 {
	var value int64
	switch kind {
	case "sms":
		value = int64(config(ctx).DefaultSMS)
	case "organizations":
		value = 1
	case "branding", "custom_domain", "hide_powered_by":
		value = 0
	default:
		return nil
	}

	return &value
}

// accountAllowance is Allowances::value: the account's override, else its open plan's
// allowance, else the deployment's default.
func accountAllowance(ctx context.Context, account int64, kind string) (*int64, error) {
	rows, err := db.Select[struct {
		Rank  int
		Value *int64
	}](ctx, `
		select 0 as rank, value from public.billing_allowance_overrides where billing_account_id = ? and kind = ?
		union all
		select 1, allowance.value from public.billing_plan_allowances allowance
		  join public.billing_plan_assignments assignment on assignment.billing_plan_id = allowance.billing_plan_id
		 where assignment.billing_account_id = ? and assignment.ended_at is null and allowance.kind = ?
		 order by rank`, account, kind, account, kind)
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		return rows[0].Value, nil
	}

	return allowanceDefault(ctx, kind), nil
}
