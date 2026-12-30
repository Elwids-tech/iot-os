package authentication

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/analytics"
	"app/support/api"
	request "app/support/input"
	"app/support/platformsettings"
	"app/support/rules"
)

// analyticsView is the person's side of product analytics (spec 055): whether they are
// included, whether they were told, and where the privacy notice is.
type analyticsView struct {
	Included         bool   `json:"included"`
	NoticeSeen       bool   `json:"notice_seen"`
	PrivacyNoticeURL string `json:"privacy_notice_url"`
}

// AnalyticsPerson is the signed-in person as product analytics judges them.
func AnalyticsPerson(r *web.Request) analytics.Person {
	user := Current(r)

	return analytics.Person{ID: user.ID, Super: user.IsSuperAdmin, Impersonated: impersonationOf(r) != nil}
}

// analyticsOf is nil where the person has nothing to be told or to choose: the deployment
// records nobody, or not them.
func analyticsOf(r *web.Request, user *User) (*analyticsView, error) {
	if !analytics.Asks(r, analytics.Person{ID: user.ID, Super: user.IsSuperAdmin, Impersonated: impersonationOf(r) != nil}) {
		return nil, nil
	}
	view, err := db.SelectOne[analyticsView](r, `select product_analytics_opted_out_at is null as included,
			product_analytics_notice_seen_at is not null as notice_seen, '' as privacy_notice_url
		from public.users where id = ?`, user.ID)
	if err != nil {
		return nil, err
	}
	view.PrivacyNoticeURL = platformsettings.Effective(r).PrivacyNoticeURL

	return &view, nil
}

// ChooseAnalytics is a person leaving product analytics, or coming back
// (`v1.me.product-analytics.update`). It is theirs alone: no activity log says it.
func ChooseAnalytics(r *web.Request) *web.Response {
	if !analytics.Asks(r, AnalyticsPerson(r)) {
		return api.Message(http.StatusNotFound, "")
	}
	fields := request.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"included", "required|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	given, _ := fields.Get("included")
	user := Current(r)
	change := `update public.users set product_analytics_opted_out_at = null where id = ?`
	args := []any{user.ID}
	if !rules.Truthy(given) {
		change = `update public.users set product_analytics_opted_out_at = coalesce(product_analytics_opted_out_at, ?) where id = ?`
		args = []any{thisSecond(r), user.ID}
	}
	if _, err := db.Exec(r, change, args...); err != nil {
		return web.Fail(err)
	}
	view, err := analyticsOf(r, user)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]*analyticsView{"data": view})
}

// SawAnalyticsNotice notes when the person was first shown the notice
// (`v1.me.product-analytics.notice`). Nothing they do is recorded before it.
func SawAnalyticsNotice(r *web.Request) *web.Response {
	if !analytics.Asks(r, AnalyticsPerson(r)) {
		return api.Message(http.StatusNotFound, "")
	}
	if _, err := db.Exec(r, `update public.users set product_analytics_notice_seen_at = ?
		where id = ? and product_analytics_notice_seen_at is null`, thisSecond(r), Current(r).ID); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

func thisSecond(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }
