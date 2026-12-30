package administration

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/analytics"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/organizations"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// ProductAnalytics answers `GET /v1/organizations/{organization}/product-analytics`
// (`v1.organizations.product-analytics.show`): whether what the organization's people do in
// the portal is recorded (spec 055), and whether anybody chose that.
func ProductAnalytics(r *web.Request) *web.Response {
	organization, _, refused := productAnalyticsOf(r)
	if refused != nil {
		return refused
	}

	return productAnalyticsAnswer(organization)
}

// UpdateProductAnalytics answers `PUT /v1/organizations/{organization}/product-analytics`
// (`v1.organizations.product-analytics.update`). A change is audited.
func UpdateProductAnalytics(r *web.Request) *web.Response {
	organization, user, refused := productAnalyticsOf(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"included", "required|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	given, _ := fields.Get("included")
	included := rules.Truthy(given)

	if chosen := organization.ProductAnalytics; chosen == nil || *chosen != included {
		before := analytics.Included(chosen, organization.OwnBrand)
		err := db.Transaction(r, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, `update public.organizations set product_analytics = ?, updated_at = ? where id = ?`,
				included, date.Now(ctx).UTC().Truncate(time.Second), organization.ID); err != nil {
				return err
			}

			return audit.Record(ctx, audit.Entry{
				Action:       "organization.product_analytics_changed",
				Organization: &organization.ID,
				Actor:        &user.ID,
				Subject:      &audit.Subject{Type: php.Organization, ID: organization.ID, UUID: organization.UUID, Name: organization.Name},
				Details:      map[string]any{"included": included},
				Changed:      map[string]any{"product_analytics": included},
				Old:          map[string]any{"product_analytics": before},
			})
		})
		if err != nil {
			return web.Fail(err)
		}
		organization.ProductAnalytics = &included
	}

	return productAnalyticsAnswer(organization)
}

// productAnalyticsOf is the organization the path names and the person, when they may choose
// for it and there is anything to choose.
func productAnalyticsOf(r *web.Request) (*organizations.Organization, *authentication.User, *web.Response) {
	if !analytics.OnDeployment(r) {
		return nil, nil, api.Message(http.StatusNotFound, "")
	}

	return securityOf(r)
}

func productAnalyticsAnswer(organization *organizations.Organization) *web.Response {
	type choice struct {
		Included bool `json:"included"`
		// Chosen: somebody of the organization chose it. Until then, own_brand decides.
		Chosen   bool `json:"chosen"`
		OwnBrand bool `json:"own_brand"`
	}

	return web.JSON(map[string]choice{"data": {
		Included: analytics.Included(organization.ProductAnalytics, organization.OwnBrand),
		Chosen:   organization.ProductAnalytics != nil,
		OwnBrand: organization.OwnBrand,
	}})
}

// mostActivity is the largest request of activity: fifty at their longest are well under it.
const mostActivity = 64 << 10

// ReceiveActivity answers `POST /v1/organizations/{organization}/activity`
// (`v1.organizations.activity.store`): what a person did in the portal, as the page says it.
// It is checked against the list and sent on after the answer. A page is told how many were
// allowed, never why others were not.
func ReceiveActivity(r *web.Request) *web.Response {
	in := access.In(r)
	body, err := io.ReadAll(io.LimitReader(r.Body, mostActivity+1))
	if err != nil {
		return web.Fail(err)
	}
	if len(body) > mostActivity {
		return api.Message(http.StatusRequestEntityTooLarge, "Send less activity at once.")
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"session", `required|string|regex:/^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-7[0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$/`},
		{"app", "required|array"},
		{"app.version", `required|string|max:64|regex:/^[A-Za-z0-9._-]+$/`},
		{"app.device", "required|string|in:phone,desktop"},
		{"app.installed", "required|boolean"},
		{"activities", "required|array|max:50"},
		{"activities.*.id", "required|uuid"},
		{"activities.*.name", "required|string"},
		{"activities.*.ago", "required|integer|min:0|max:3600000"},
		{"activities.*.can_manage", "required|boolean"},
		{"activities.*.details", "present|array"},
	}); invalid.Any() {
		return invalid.Response()
	}
	batch := batchOf(fields)

	person := authentication.AnalyticsPerson(r)
	recorded, err := analytics.Recorded(r, in.OrganizationID, person)
	if err != nil {
		return web.Fail(err)
	}
	accepted := 0
	if recorded {
		request, allowed, err := analytics.Prepare(r, in.OrganizationUUID, person, batch)
		if err != nil {
			return web.Fail(err)
		}
		if request != nil {
			accepted = allowed
			r.Background(request.Send)
		}
	}

	return web.JSON(struct {
		Accepted int `json:"accepted"`
		Dropped  int `json:"dropped"`
	}{accepted, len(batch.Activities) - accepted}).WithStatus(http.StatusAccepted)
}

// batchOf reads a batch whose shape has been checked.
func batchOf(fields *php.Object) analytics.Batch {
	part := func(of *php.Object, name string) *php.Object {
		value, _ := of.Get(name)
		object, _ := php.ObjectOf(value)

		return object
	}
	text := func(of *php.Object, name string) string {
		value, _ := of.Get(name)
		read, _ := value.(string)

		return read
	}
	flag := func(of *php.Object, name string) bool {
		value, _ := of.Get(name)

		return rules.Truthy(value)
	}
	app, given := part(fields, "app"), part(fields, "activities")
	batch := analytics.Batch{Session: text(fields, "session"), Version: text(app, "version"), Device: text(app, "device"), Installed: flag(app, "installed")}
	for _, key := range given.Keys {
		each := part(given, key)
		ago, _ := each.Get("ago")
		batch.Activities = append(batch.Activities, analytics.Activity{ID: text(each, "id"), Name: text(each, "name"),
			Ago: time.Duration(rules.Whole(ago)) * time.Millisecond, CanManage: flag(each, "can_manage"), Details: part(each, "details")})
	}

	return batch
}
