package billing

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/administration"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/branding"
	"app/support/api"
	"app/support/input"
	"app/support/rules"
)

// An account's monthly usage (spec 028 FR-020 to FR-022, spec 029 FR-024): for platform
// staff, for the account's owners, and an organization's own share for its managers.

// usageMonth is UsageMonthRequest: the UTC month `month` names (`YYYY-MM`), this month
// when left out. A refusal is the answer to send.
func usageMonth(r *web.Request) (time.Time, *web.Response) {
	fields := queryObject(r)
	for key, value := range input.JSON(r).Values {
		fields.Set(key, value)
	}
	if invalid := rules.Validate(fields, [][2]string{{"month", "nullable|date_format:Y-m"}}); invalid.Any() {
		return time.Time{}, invalid.Response()
	}
	text, _ := fields.Values["month"].(string)
	if text == "" {
		return monthStart(date.Now(r)), nil
	}
	month, _ := time.Parse("2006-01", text)

	return month, nil
}

func usageAnswer(ctx context.Context, account int64, month time.Time, withSMS bool) *web.Response {
	allowances, err := accountAllowances(ctx, account)
	if err != nil {
		return web.Fail(err)
	}
	usage, err := accountUsageIn(ctx, account, allowances, month, withSMS)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": usage})
}

// AccountUsage is an account's usage in a month for platform staff
// (`v1.admin.billing-accounts.usage.show`).
func AccountUsage(r *web.Request) *web.Response {
	account, refused := boundAccount(r)
	if refused != nil {
		return refused
	}
	if _, refused := billingStaff(r); refused != nil {
		return refused
	}
	month, refused := usageMonth(r)
	if refused != nil {
		return refused
	}

	return usageAnswer(r, account.ID, month, true)
}

// ownedAccountID is the account the path names among those the signed-in person owns and
// can reach at the request's address.
func ownedAccountID(ctx context.Context, user int64, uuid string) (*int64, error) {
	if !api.IsUUID(uuid) {
		return nil, nil
	}
	ids, err := db.Select[int64](ctx, `select account.id from public.billing_accounts account
		join public.billing_account_owners owner on owner.billing_account_id = account.id
		where owner.user_id = ? and account.uuid = ?::uuid and account.deleted_at is null`, user, uuid)
	if err != nil || len(ids) == 0 || !branding.Reaches(ctx, &ids[0]) {
		return nil, err
	}

	return &ids[0], nil
}

// OwnedAccountUsage is an account's usage in a month for its owners, without SMS where
// the deployment sends none (`v1.billing-accounts.usage.show`).
func OwnedAccountUsage(r *web.Request) *web.Response {
	month, refused := usageMonth(r)
	if refused != nil {
		return refused
	}
	account, err := ownedAccountID(r, authentication.Current(r).ID, r.PathValue("billingAccount"))
	if err != nil {
		return web.Fail(err)
	}
	if account == nil {
		return api.Message(http.StatusNotFound, "")
	}

	return usageAnswer(r, *account, month, config(r).SMSAvailable())
}

// organizationUsage is OrganizationUsageResource: the organization's own count, and its
// account's allowance, what is left and the overage.
type organizationUsage struct {
	Kind      string `json:"kind"`
	Month     string `json:"month"`
	Count     int64  `json:"count"`
	Allowance *int64 `json:"allowance"`
	Left      *int64 `json:"left"`
	Overage   int64  `json:"overage"`
}

// OrganizationUsage is what a manager of the organization sees of this month's usage,
// with the retention in effect (`v1.organizations.usage.show`).
func OrganizationUsage(r *web.Request) *web.Response {
	if refused := access.Authorize(r, authorization.DeviceManage); refused != nil {
		return refused
	}
	in := access.In(r)
	found, err := db.Select[struct {
		UUID    string
		Account *int64
	}](r, `select uuid::text as uuid, billing_account_id as account from public.organizations where id = ?`, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	usage := []any{}
	if len(found) > 0 && found[0].Account != nil {
		account := *found[0].Account
		month := monthStart(date.Now(r))
		allowances, err := accountAllowances(r, account)
		if err != nil {
			return web.Fail(err)
		}
		all, err := accountUsageIn(r, account, allowances, month, config(r).SMSAvailable())
		if err != nil {
			return web.Fail(err)
		}
		counts, err := db.Select[struct {
			Kind  string
			Count int64
		}](r, `select kind, count from public.billing_usage_shares where billing_account_id = ? and organization_uuid = ?::uuid and month = ?::date`,
			account, found[0].UUID, dateText(month))
		if err != nil {
			return web.Fail(err)
		}
		for _, kind := range all {
			entry := organizationUsage{Kind: kind.Kind, Month: kind.Month, Allowance: kind.Allowance, Left: kind.Left, Overage: kind.Overage}
			for _, count := range counts {
				if count.Kind == kind.Kind {
					entry.Count = count.Count
				}
			}
			switch kind.Kind {
			case "devices":
				entry.Count = 0
				for _, share := range kind.Organizations {
					if share.OrganizationUUID == found[0].UUID {
						entry.Count = share.Count
					}
				}
				usage = append(usage, struct {
					organizationUsage
					OverLimit bool `json:"over_limit"`
				}{entry, kind.OverLimit})
			case "data_points":
				usage = append(usage, struct {
					organizationUsage
					Final      bool    `json:"final"`
					ReportedAt *string `json:"reported_at"`
					Stale      bool    `json:"stale"`
					StaleAfter int     `json:"stale_after_seconds"`
				}{entry, kind.Final, kind.ReportedAt, kind.Stale, kind.StaleAfter})
			default:
				usage = append(usage, entry)
			}
		}
	}
	retention, err := administration.EffectiveRetentionOf(r, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": usage, "retention": map[string]any{"days": retention.Days, "source": retention.Source,
		"pending_reduction": retention.PendingReduction}})
}
