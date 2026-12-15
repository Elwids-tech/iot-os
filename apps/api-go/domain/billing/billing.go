// Package billing is the PHP application's Billing domain (specs 023, 028 and 029):
// billing accounts, plans and their allowances and prices, tax rates, the operator's
// billing settings, usage and invoices. The wire is the PHP application's; amounts are
// integers in the minor units of the deployment's one currency.
package billing

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// The PHP classes the billing tables are named by: the subject of their audit events,
// and the model a path that names nothing is answered with.
const (
	taxRateClass = `App\Domain\Billing\Models\TaxRate`
	planClass    = `App\Domain\Billing\Models\BillingPlan`
)

// billingStaff is `can:manage-organizations` on the billing routes: super
// administrators, and platform staff whose role grants managing organizations.
func billingStaff(r *web.Request) (*authentication.User, *web.Response) {
	user := authentication.Current(r)
	if user.IsSuperAdmin {
		return user, nil
	}
	held, err := authorization.Platform(r, user.ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if !held[authorization.PlatformManageOrganizations] {
		return nil, api.Message(http.StatusForbidden, "This action is unauthorized.")
	}

	return user, nil
}

// noModel is the answer to a path that names a row nobody has (route model binding).
func noModel(class, named string) *web.Response {
	return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+class+"] "+named))
}

// config is the deployment's billing settings.
func config(ctx context.Context) settings.Billing { return settings.From(ctx).Billing }

// stampNow is Laravel's `now()` as a timestamp(0) column keeps it.
func stampNow(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }

// monthStart is the first day of the UTC month of a time.
func monthStart(at time.Time) time.Time {
	at = at.UTC()

	return time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// nextMonth is Prices::nextMonth: the first day of the UTC month after a time.
func nextMonth(at time.Time) time.Time { return monthStart(at).AddDate(0, 1, 0) }

// dateText is Carbon's toDateString.
func dateText(at time.Time) string { return at.Format("2006-01-02") }

// numberFormat is PHP's number_format of a whole number: thousands with commas.
func numberFormat(value int64) string {
	text := strconv.FormatInt(value, 10)
	negative := strings.HasPrefix(text, "-")
	text = strings.TrimPrefix(text, "-")
	var out strings.Builder
	for i, c := range text {
		if i > 0 && (len(text)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(c)
	}
	if negative {
		return "-" + out.String()
	}

	return out.String()
}

// moneyFormat is Money::format: "1,250.00", two decimal places.
func moneyFormat(amount int64) string {
	sign := ""
	if amount < 0 {
		sign, amount = "-", -amount
	}
	cents := amount % 100

	return sign + numberFormat(amount/100) + "." + strconv.FormatInt(cents/10, 10) + strconv.FormatInt(cents%10, 10)
}

// emptyArray is what an empty PHP array is in JSON: a list.
func emptyArray[V any](m map[string]V) any {
	if len(m) == 0 {
		return []any{}
	}

	return m
}

// queryObject is the request's query as the validator reads it.
func queryObject(r *web.Request) *php.Object {
	object := php.NewObject()
	for key, value := range api.Query(r) {
		switch value := value.(type) {
		case []any:
			list := make(php.List, len(value))
			for i, item := range value {
				list[i] = item
			}
			object.Set(key, list)
		default:
			object.Set(key, value)
		}
	}

	return object
}

// perPageOf is `(int) $request->query('per_page', $default)`, between 1 and 100.
func perPageOf(r *web.Request, fallback int) int {
	value, given := api.Query(r)["per_page"]
	if !given {
		return fallback
	}
	text, _ := value.(string)

	return min(max(phpInt(text), 1), 100)
}

// phpInt is PHP's `(int)` of text: the leading whole number, else 0.
func phpInt(text string) int {
	text = strings.TrimLeft(text, " \t\n\r\v\f")
	end := 0
	for end < len(text) && (text[end] >= '0' && text[end] <= '9' || end == 0 && (text[end] == '-' || text[end] == '+')) {
		end++
	}
	number, err := strconv.Atoi(text[:end])
	if err != nil {
		if f, ferr := strconv.ParseFloat(text[:end], 64); ferr == nil {
			return int(f)
		}

		return 0
	}

	return number
}

// afterCommit is DB::afterCommit for a billing change: what it registers runs, in order,
// once the change's transaction has committed.
type afterCommit struct{ calls []func(context.Context) error }

type afterCommitKey struct{}

// collect gives a context whose `later` calls wait for this commit.
func (a *afterCommit) collect(ctx context.Context) context.Context {
	return context.WithValue(ctx, afterCommitKey{}, a)
}

// run calls what was registered, after the commit.
func (a *afterCommit) run(ctx context.Context) error {
	for _, call := range a.calls {
		if err := call(ctx); err != nil {
			return err
		}
	}

	return nil
}

// later runs call once the change in ctx commits, or now outside one.
func later(ctx context.Context, call func(context.Context) error) error {
	if waiting, ok := ctx.Value(afterCommitKey{}).(*afterCommit); ok {
		waiting.calls = append(waiting.calls, call)

		return nil
	}

	return call(ctx)
}

// changed runs a change in a transaction, and what it registered with `later` once the
// outermost transaction has committed.
func changed(ctx context.Context, change func(ctx context.Context) error) error {
	if _, waits := ctx.Value(afterCommitKey{}).(*afterCommit); waits {
		return db.Transaction(ctx, change)
	}
	committed := &afterCommit{}
	if err := db.Transaction(ctx, func(ctx context.Context) error { return change(committed.collect(ctx)) }); err != nil {
		return err
	}

	return committed.run(ctx)
}
