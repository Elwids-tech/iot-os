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
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// keptRevisions is SaveDashboard::KEPT_REVISIONS: the versions listed, newest first.
const keptRevisions = 50

// archivedMessage is SaveDashboard::ARCHIVED.
const archivedMessage = "This dashboard is archived. Restore it before making changes."

// Index answers `GET .../dashboards`: the dashboards the person can open, by name, each
// with what they may do to it. Archived ones are left out unless `archived` is `only`
// or `include`; `archived_count` counts the archived ones they can open.
func Index(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if !in.Can(authorization.DashboardView) {
		return api.Message(http.StatusForbidden, "")
	}
	fields := php.NewObject()
	if asked, sent := api.Query(r)["archived"]; sent {
		fields.Set("archived", rules.From(asked))
	}
	if invalid := rules.Validate(fields, [][2]string{{"archived", "sometimes|nullable|in:only,include"}}); invalid.Any() {
		return invalid.Response()
	}
	filter, _ := fields.Get("archived")

	ctx := r.Context()
	all, err := db.Select[row](ctx, selectRows+` where d.organization_id = ? order by d.name`, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	ids := make([]int64, 0, len(all))
	for _, dashboard := range all {
		ids = append(ids, dashboard.ID)
	}
	levels, err := shares.Levels(ctx, in, ids...)
	if err != nil {
		return web.Fail(err)
	}
	type entry struct {
		dashboard row
		can       abilities
	}
	var listed []entry
	archivedCount := 0
	for _, dashboard := range all {
		can := abilitiesWith(in, dashboard, levels[dashboard.ID])
		if !can.view {
			continue
		}
		archived := dashboard.ArchivedAt != nil
		if archived {
			archivedCount++
		}
		switch filter {
		case "only":
			if !archived {
				continue
			}
		case "include":
		default:
			if archived {
				continue
			}
		}
		listed = append(listed, entry{dashboard, can})
	}
	shown := make([]int64, 0, len(listed))
	for _, item := range listed {
		shown = append(shown, item.dashboard.ID)
	}
	preferences, err := preferencesOf(ctx, in.User.ID, shown)
	if err != nil {
		return web.Fail(err)
	}
	data := php.List{}
	for _, item := range listed {
		view, err := fullView(ctx, in.OrganizationID, item.dashboard, item.can, preferences[item.dashboard.ID])
		if err != nil {
			return web.Fail(err)
		}
		data = append(data, view)
	}
	meta := php.NewObject()
	meta.Set("archived_count", php.Int(archivedCount))
	body := php.NewObject()
	body.Set("data", data)
	body.Set("meta", meta)

	return runtime.JSON(body)
}

// Star answers `PUT .../dashboards/{dashboard}/star`: the person stars a dashboard they
// can open, or takes the star back.
func Star(r *web.Request) *web.Response {
	in, dashboard, can, refused := authorized(r, toView)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"starred", "required|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	starred, _ := fields.Get("starred")
	if _, err := db.Exec(r.Context(), `
		insert into public.dashboard_user (dashboard_id, user_id, starred) values (?, ?, ?)
		on conflict (dashboard_id, user_id) do update set starred = excluded.starred`,
		dashboard.ID, in.User.ID, input.Bool(starred)); err != nil {
		return web.Fail(err)
	}

	return personal(r, in, dashboard, can)
}

// Archive answers `POST .../dashboards/{dashboard}/archive`: the dashboard leaves the
// lists and turns read-only. The owner or Dashboard.manage, as for deleting. Archiving
// is no edit, so the dashboard keeps when it last changed.
func Archive(r *web.Request) *web.Response {
	return archiving(r, true)
}

// Unarchive answers `POST .../dashboards/{dashboard}/restore`: an archived dashboard
// comes back as it was, for the same people.
func Unarchive(r *web.Request) *web.Response {
	return archiving(r, false)
}

func archiving(r *web.Request, archive bool) *web.Response {
	in, dashboard, _, refused := authorized(r, toDelete)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	err := db.Transaction(ctx, func(ctx context.Context) error {
		current, err := db.SelectOne[struct{ ArchivedAt *time.Time }](ctx, `select archived_at from public.dashboards where id = ? for update`, dashboard.ID)
		if err != nil {
			return err
		}
		if (current.ArchivedAt != nil) == archive {
			return nil
		}
		action := "dashboard.unarchived"
		if archive {
			action = "dashboard.archived"
			_, err = db.Exec(ctx, `update public.dashboards set archived_at = ?, archived_by = ? where id = ?`,
				date.Now(ctx).UTC().Truncate(time.Second), in.User.ID, dashboard.ID)
		} else {
			_, err = db.Exec(ctx, `update public.dashboards set archived_at = null, archived_by = null where id = ?`, dashboard.ID)
		}
		if err != nil {
			return err
		}

		return record(ctx, in, dashboard, action, nil, nil, nil)
	})
	if err != nil {
		return web.Fail(err)
	}
	after, _, err := load(ctx, dashboard.ID)
	if err != nil {
		return web.Fail(err)
	}
	state := php.NewObject()
	state.Set("uuid", after.UUID)
	state.Set("archived_at", stamp(after.ArchivedAt))
	state.Set("archived_by", archiverOf(after))

	return answer(state)
}

// Destroy answers `DELETE .../dashboards/{dashboard}`; its versions, shares and the
// people's stars go with it.
func Destroy(r *web.Request) *web.Response {
	in, dashboard, _, refused := authorized(r, toDelete)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `delete from public.dashboards where id = ?`, dashboard.ID); err != nil {
			return err
		}

		return record(ctx, in, dashboard, "dashboard.deleted", nil, nil, nil)
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// revisionRow is a kept version with the name of who saved it.
type revisionRow struct {
	Revision  int64
	Name      string
	Layouts   *string
	Folder    *string
	CreatedAt *time.Time
	Origin    *string
	Widgets   *string
	Defaults  *string
	Tags      *string
	Creator   *string
}

const selectRevisions = `
	select r.revision, r.name, r.layouts::text as layouts, r.folder, r.created_at, r.origin,
	       r.widgets::text as widgets, r.defaults::text as defaults, r.tags::text as tags, creator.name as creator
	  from public.dashboard_revisions r
	  left join public.users creator on creator.id = r.created_by`

// Revisions answers `GET .../dashboards/{dashboard}/revisions`: the versions kept,
// newest first.
func Revisions(r *web.Request) *web.Response {
	_, dashboard, _, refused := authorized(r, toView)
	if refused != nil {
		return refused
	}
	kept, err := db.Select[revisionRow](r.Context(), selectRevisions+` where r.dashboard_id = ? order by r.revision desc limit ?`, dashboard.ID, keptRevisions)
	if err != nil {
		return web.Fail(err)
	}
	list := php.List{}
	for _, revision := range kept {
		item := php.NewObject()
		item.Set("revision", php.Int(revision.Revision))
		item.Set("name", revision.Name)
		item.Set("created_at", stamp(revision.CreatedAt))
		item.Set("origin", name(revision.Origin))
		item.Set("widget_count", php.Int(count(decoded(revision.Widgets))))
		item.Set("updated_by_name", name(revision.Creator))
		list = append(list, item)
	}

	return answer(list)
}

// Revision answers `GET .../dashboards/{dashboard}/revisions/{number}`: one version,
// read as a dashboard is.
func Revision(r *web.Request) *web.Response {
	_, dashboard, _, refused := authorized(r, toView)
	if refused != nil {
		return refused
	}
	number, _ := strconv.ParseInt(r.PathValue("number"), 10, 64)
	found, err := db.Select[revisionRow](r.Context(), selectRevisions+` where r.dashboard_id = ? and r.revision = ? limit 1`, dashboard.ID, number)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, "No query results for model ["+php.DashboardRevision+"].")
	}
	revision := found[0]
	stored := decoded(revision.Widgets)
	widgets := php.Value(php.List{})
	if stored != nil {
		if widgets, err = normalize(stored); err != nil {
			return web.Fail(err)
		}
	}
	view := php.NewObject()
	view.Set("revision", php.Int(revision.Revision))
	view.Set("name", revision.Name)
	view.Set("layouts", decoded(revision.Layouts))
	view.Set("folder", name(revision.Folder))
	view.Set("created_at", stamp(revision.CreatedAt))
	view.Set("widgets", widgets)
	if defaults := decoded(revision.Defaults); defaults != nil {
		view.Set("defaults", defaults)
	} else {
		view.Set("defaults", defaultSettings())
	}
	if tags := decoded(revision.Tags); tags != nil {
		view.Set("tags", tags)
	} else {
		view.Set("tags", php.List{})
	}
	view.Set("widget_count", php.Int(count(stored)))
	view.Set("updated_by_name", name(revision.Creator))

	return answer(view)
}

// count is PHP's `count($value ?? [])` of a decoded column.
func count(value php.Value) int {
	if object, isArray := php.ObjectOf(value); isArray {
		return len(object.Keys)
	}

	return 0
}

// archiverOf is the `archived_by` of Archivable::archiveState.
func archiverOf(dashboard row) php.Value {
	if dashboard.ArchivedAt == nil || dashboard.ArchivedBy == nil {
		return nil
	}
	by := php.NewObject()
	by.Set("user_id", php.Int(*dashboard.ArchivedBy))
	by.Set("name", name(dashboard.Archiver))

	return by
}

// record writes the dashboard's event to the activity log, as ActivityLog::record does
// for a dashboard.
func record(ctx context.Context, in *access.Context, dashboard row, action string, details, changed, old map[string]any) error {
	organization := in.OrganizationID

	return audit.Record(ctx, audit.Entry{
		Action: action, Organization: &organization, Actor: &in.User.ID,
		Subject: &audit.Subject{Type: php.Dashboard, ID: dashboard.ID, UUID: dashboard.UUID, Name: dashboard.Name},
		Details: details, Changed: changed, Old: old,
	})
}
