package dashboards

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/entities"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Dashboards on the places of the hierarchy: a place's page shows the dashboards attached
// to it. Attaching one gives nobody access to it, so each person sees those they can open.

// placeLimit is how many dashboards one place shows.
const placeLimit = 20

// PlaceIndex answers `GET .../entities/{entity}/dashboards`: the dashboards attached to the
// place that the person can open, in the order they were attached, without archived ones.
func PlaceIndex(r *web.Request) *web.Response {
	place, refused := placeOf(r, entities.PermissionView)
	if refused != nil {
		return refused
	}

	return attached(r, place)
}

// PlaceStore answers `POST .../entities/{entity}/dashboards`: dashboards the person can open
// attached to the place. One that is attached already stays where it is.
func PlaceStore(r *web.Request) *web.Response {
	place, refused := placeOf(r, entities.PermissionManage)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"dashboard_uuids", "required|array|min:1|max:" + strconv.Itoa(placeLimit)}, {"dashboard_uuids.*", "required|uuid|distinct"},
	}); invalid.Any() {
		return invalid.Response()
	}
	if place.Archived {
		return api.Refused("dashboard_uuids", "Restore this place before changing it.")
	}
	var asked []string
	if listed, ok := php.ObjectOf(fields.Values["dashboard_uuids"]); ok {
		for _, key := range listed.Keys {
			asked = append(asked, rules.String(listed.Values[key]))
		}
	}
	ctx := r.Context()
	in := access.In(ctx)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		// One change of a place's dashboards at a time, so the limit holds.
		if _, err := db.Exec(ctx, `select id from public.entities where id = ? for update`, place.ID); err != nil {
			return err
		}
		for _, uuid := range asked {
			found, err := openable(ctx, in, ` where d.organization_id = ? and d.uuid = ?::uuid and d.archived_at is null`, in.OrganizationID, uuid)
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return input.Refuse(api.Refused("dashboard_uuids", "Choose dashboards you can open in this organization."))
			}
			added, err := db.Exec(ctx, `insert into public.entity_dashboards (entity_id, dashboard_id, created_by, created_at) values (?, ?, ?, ?)
				on conflict (entity_id, dashboard_id) do nothing`, place.ID, found[0].ID, in.User.ID, date.Now(ctx).UTC().Truncate(time.Second))
			if err != nil {
				return err
			}
			if n, err := added.RowsAffected(); err != nil {
				return err
			} else if n == 0 {
				continue
			}
			if err := record(ctx, in, found[0], "dashboard.attached", map[string]any{"place": place.Path}, nil, nil); err != nil {
				return err
			}
		}
		held, err := db.SelectOne[int](ctx, `select count(*) from public.entity_dashboards a join public.dashboards d on d.id = a.dashboard_id
			where a.entity_id = ? and d.archived_at is null`, place.ID)
		if err != nil {
			return err
		}
		if held > placeLimit {
			return input.Refuse(api.Refused("dashboard_uuids", "A place shows at most "+strconv.Itoa(placeLimit)+" dashboards."))
		}

		return nil
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return attached(r, place)
}

// PlaceDestroy answers `DELETE .../entities/{entity}/dashboards/{dashboard}`: the dashboard
// leaves the place's page and stays as it is.
func PlaceDestroy(r *web.Request) *web.Response {
	place, refused := placeOf(r, entities.PermissionManage)
	if refused != nil {
		return refused
	}
	in, dashboard, _, refused := authorized(r, toView)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		removed, err := db.Exec(ctx, `delete from public.entity_dashboards where entity_id = ? and dashboard_id = ?`, place.ID, dashboard.ID)
		if err != nil {
			return err
		}
		if n, err := removed.RowsAffected(); err != nil || n == 0 {
			return err
		}

		return record(ctx, in, dashboard, "dashboard.detached", map[string]any{"place": place.Path}, nil, nil)
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// Places answers `GET .../dashboards/{dashboard}/entities`: the places whose pages show the
// dashboard, by path.
func Places(r *web.Request) *web.Response {
	_, dashboard, _, refused := authorized(r, toView)
	if refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), entities.PermissionView); refused != nil {
		return refused
	}
	places, err := db.Select[struct{ UUID, Name, Path string }](r.Context(), `select e.uuid::text as uuid, e.name, e.path from public.entity_dashboards a
		join public.entities e on e.id = a.entity_id where a.dashboard_id = ? and e.archived_at is null order by e.path`, dashboard.ID)
	if err != nil {
		return web.Fail(err)
	}
	list := php.List{}
	for _, place := range places {
		one := php.NewObject()
		one.Set("uuid", place.UUID)
		one.Set("name", place.Name)
		one.Set("path", place.Path)
		list = append(list, one)
	}

	return answer(list)
}

// placeOf is the place the path names, when the person may do what was asked with it and
// may open dashboards at all.
func placeOf(r *web.Request, permission string) (*entities.Place, *web.Response) {
	place, refused := entities.Bound(r)
	if refused != nil {
		return nil, refused
	}
	if refused := access.Authorize(r.Context(), permission); refused != nil {
		return nil, refused
	}
	if !access.In(r.Context()).Can(authorization.DashboardView) {
		return nil, api.Message(http.StatusForbidden, "")
	}

	return place, nil
}

// openable are the dashboards of a query that the person can open.
func openable(ctx context.Context, in *access.Context, query string, args ...any) ([]row, error) {
	all, err := db.Select[row](ctx, selectRows+query, args...)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(all))
	for _, dashboard := range all {
		ids = append(ids, dashboard.ID)
	}
	levels, err := shares.Levels(ctx, in, ids...)
	if err != nil {
		return nil, err
	}
	var can []row
	for _, dashboard := range all {
		if abilitiesWith(in, dashboard, levels[dashboard.ID]).view {
			can = append(can, dashboard)
		}
	}

	return can, nil
}

// attached answers with the place's dashboards.
func attached(r *web.Request, place *entities.Place) *web.Response {
	in := access.In(r.Context())
	shown, err := openable(r.Context(), in, ` join public.entity_dashboards a on a.dashboard_id = d.id
		where a.entity_id = ? and d.organization_id = ? and d.archived_at is null order by a.id`, place.ID, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	list := php.List{}
	for _, dashboard := range shown {
		one := php.NewObject()
		one.Set("uuid", dashboard.UUID)
		one.Set("name", dashboard.Name)
		one.Set("folder", name(dashboard.Folder))
		one.Set("access", dashboard.Access)
		one.Set("updated_at", stamp(dashboard.UpdatedAt))
		list = append(list, one)
	}

	return answer(list)
}
