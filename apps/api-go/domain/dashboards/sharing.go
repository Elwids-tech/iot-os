package dashboards

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/sharing"
	"app/support/api"
	"app/support/php"
)

// shares are the members and roles a dashboard is shared with.
var shares = sharing.Shares{Table: "public.dashboard_shares", Column: "dashboard_id"}

// Access answers `GET .../dashboards/{dashboard}/access`: who can open the dashboard,
// the organization or only its owner and the shares listed.
func Access(r *web.Request) *web.Response {
	_, dashboard, _, refused := authorized(r, toShare)
	if refused != nil {
		return refused
	}
	view, err := accessView(r.Context(), dashboard.ID)
	if err != nil {
		return web.Fail(err)
	}

	return answer(view)
}

// UpdateAccess answers `PUT .../dashboards/{dashboard}/access`: the access and the
// shares replaced in one step, never with anyone outside the organization.
func UpdateAccess(r *web.Request) *web.Response {
	in, dashboard, _, refused := authorized(r, toShare)
	if refused != nil {
		return refused
	}
	if dashboard.ArchivedAt != nil {
		return api.Message(http.StatusConflict, archivedMessage)
	}
	asked, refused := sharing.Read(r, dashboard.CreatedBy)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	err := db.Transaction(ctx, func(ctx context.Context) error {
		before, err := shares.Summary(ctx, dashboard.ID, dashboard.Access)
		if err != nil {
			return err
		}
		// Eloquent saves only what changed, and touches the dashboard only then.
		if asked.Access != dashboard.Access {
			if _, err := db.Exec(ctx, `update public.dashboards set access = ?, updated_at = ? where id = ?`, asked.Access, date.Now(ctx).UTC().Truncate(time.Second), dashboard.ID); err != nil {
				return err
			}
		}
		if err := shares.Replace(ctx, dashboard.ID, asked); err != nil {
			return err
		}
		after, err := shares.Summary(ctx, dashboard.ID, asked.Access)
		if err != nil {
			return err
		}
		changed, old := before.Changes(after)
		if len(changed) == 0 {
			return nil
		}

		return record(ctx, in, dashboard, "dashboard.access_changed", nil, changed, old)
	})
	if err != nil {
		return web.Fail(err)
	}
	view, err := accessView(ctx, dashboard.ID)
	if err != nil {
		return web.Fail(err)
	}

	return answer(view)
}

// accessView is the controller's accessView: the access, the owner and the shares.
func accessView(ctx context.Context, dashboard int64) (*php.Object, error) {
	found, err := db.SelectOne[struct {
		Access    string
		CreatedBy *int64
		Creator   *string
	}](ctx, `select d.access, d.created_by, u.name as creator from public.dashboards d left join public.users u on u.id = d.created_by where d.id = ?`, dashboard)
	if err != nil {
		return nil, err
	}

	return shares.Shown(ctx, dashboard, found.Access, sharing.Author{ID: found.CreatedBy, Name: found.Creator})
}

// ShareTargets answers `GET .../dashboard-share-targets`: the first roles and members
// of the organization matching a search, for the Share dialog. For people who may make
// or manage dashboards.
func ShareTargets(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if !in.Can(authorization.DashboardCreate) && !in.Can(authorization.DashboardManage) {
		return api.Message(http.StatusForbidden, "")
	}

	return sharing.Targets(r)
}
