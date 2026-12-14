// Package dashboards answers for an organization's dashboards as the PHP
// application's DashboardController does (spec 041, T037).
package dashboards

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/moves"
	"app/support/api"
	"app/support/php"
	"app/support/runtime"
)

// errNotAnArray is a stored document PHP cannot read as the array it expects: there
// the PHP application fails, and so does this one.
var errNotAnArray = errors.New("a stored dashboard document is not the array PHP expects")

// row is a dashboard as the show reads it, with the names of the people it names.
type row struct {
	ID         int64
	UUID       string
	Name       string
	Layouts    *string
	Revision   int64
	Folder     *string
	Access     string
	CreatedBy  *int64
	CreatedAt  *time.Time
	UpdatedAt  *time.Time
	ArchivedAt *time.Time
	ArchivedBy *int64
	Widgets    *string
	Defaults   *string
	Tags       *string
	Creator    *string
	Updater    *string
	Archiver   *string
}

// abilities is what a person may do to one dashboard (DashboardAccess::abilities).
type abilities struct{ view, edit, share, delete bool }

// selectRows reads dashboards with the names of the people they name.
const selectRows = `
	select d.id, d.uuid::text as uuid, d.name, d.layouts::text as layouts, d.revision, d.folder, d.access,
	       d.created_by, d.created_at, d.updated_at, d.archived_at, d.archived_by,
	       d.widgets::text as widgets, d.defaults::text as defaults, d.tags::text as tags,
	       creator.name as creator, updater.name as updater, archiver.name as archiver
	  from public.dashboards d
	  left join public.users creator on creator.id = d.created_by
	  left join public.users updater on updater.id = d.updated_by
	  left join public.users archiver on archiver.id = d.archived_by`

// load reads one dashboard; false when it is gone.
func load(ctx context.Context, id int64) (row, bool, error) {
	found, err := db.Select[row](ctx, selectRows+` where d.id = ?`, id)
	if err != nil || len(found) == 0 {
		return row{}, false, err
	}

	return found[0], true, nil
}

// authorized is the controller's authorizeDashboard: 404 for a dashboard of another
// organization, 403 with a reason when the person cannot open it, and a bare 403 when
// they cannot do what they asked. It answers with the dashboard and what they may do.
func authorized(r *web.Request, ability func(abilities) bool) (*access.Context, row, abilities, *web.Response) {
	in := access.In(r.Context())
	if in.Dashboard == nil || in.Dashboard.OrganizationID != in.OrganizationID {
		return in, row{}, abilities{}, api.Message(http.StatusNotFound, "")
	}
	dashboard, found, err := load(r.Context(), in.Dashboard.ID)
	if err != nil || !found {
		r.Report(err)

		return in, row{}, abilities{}, api.ServerError()
	}
	can, err := abilitiesOf(r.Context(), in, dashboard)
	if err != nil {
		r.Report(err)

		return in, row{}, abilities{}, api.ServerError()
	}
	if !can.view {
		return in, row{}, abilities{}, api.Message(http.StatusForbidden, "You don't have access to this dashboard.")
	}
	if !ability(can) {
		return in, row{}, abilities{}, api.Message(http.StatusForbidden, "")
	}

	return in, dashboard, can, nil
}

func toView(can abilities) bool   { return can.view }
func toEdit(can abilities) bool   { return can.edit }
func toShare(can abilities) bool  { return can.share }
func toDelete(can abilities) bool { return can.delete }

// Show answers `GET .../dashboards/{dashboard}` and records that the person opened it.
func Show(r *web.Request) *web.Response {
	in, dashboard, can, refused := authorized(r, toView)
	if refused != nil {
		return refused
	}

	// Laravel writes `now()` to the second.
	if _, err := db.Exec(r.Context(), `
		insert into public.dashboard_user (dashboard_id, user_id, last_viewed_at) values (?, ?, ?)
		on conflict (dashboard_id, user_id) do update set last_viewed_at = excluded.last_viewed_at`,
		dashboard.ID, in.User.ID, date.Now(r.Context()).UTC().Truncate(time.Second)); err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return personal(r, in, dashboard, can)
}

// personal answers with the dashboard as the person sees it: the view with their star
// and when they last opened it.
func personal(r *web.Request, in *access.Context, dashboard row, can abilities) *web.Response {
	preferences, err := preferencesOf(r.Context(), in.User.ID, []int64{dashboard.ID})
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	view, err := fullView(r.Context(), in.OrganizationID, dashboard, can, preferences[dashboard.ID])
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return answer(view)
}

// preference is a person's row of dashboard_user.
type preference struct {
	DashboardID  int64
	Starred      bool
	LastViewedAt *time.Time
}

// preferencesOf reads the person's stars and visits of the dashboards, by dashboard.
func preferencesOf(ctx context.Context, user int64, ids []int64) (map[int64]*preference, error) {
	found := map[int64]*preference{}
	if len(ids) == 0 {
		return found, nil
	}
	rows, err := db.Select[preference](ctx, `select dashboard_id, starred, last_viewed_at from public.dashboard_user where user_id = ? and dashboard_id = any(?)`, user, ids)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		found[rows[i].DashboardID] = &rows[i]
	}

	return found, nil
}

// fullView is the controller's view(): the dashboard, the person's preference and the
// names of who made and last changed it.
func fullView(ctx context.Context, organization int64, dashboard row, can abilities, mine *preference) (*php.Object, error) {
	view, err := viewOf(ctx, organization, dashboard, can)
	if err != nil {
		return nil, err
	}
	starred, viewed := false, (*time.Time)(nil)
	if mine != nil {
		starred, viewed = mine.Starred, mine.LastViewedAt
	}
	view.Set("starred", starred)
	view.Set("last_viewed_at", stamp(viewed))
	view.Set("created_by_name", name(dashboard.Creator))
	view.Set("updated_by_name", name(dashboard.Updater))

	return view, nil
}

// answer is `['data' => $value]`.
func answer(value php.Value) *web.Response {
	data := php.NewObject()
	data.Set("data", value)

	return runtime.JSON(data)
}

// abilitiesOf is DashboardAccess::abilities for one dashboard.
func abilitiesOf(ctx context.Context, in *access.Context, dashboard row) (abilities, error) {
	levels, err := sharedLevels(ctx, in, []int64{dashboard.ID})
	if err != nil {
		return abilities{}, err
	}

	return abilitiesWith(in, dashboard, levels[dashboard.ID]), nil
}

// abilitiesWith is DashboardAccess::abilitiesWith: Dashboard.view is the floor,
// Dashboard.manage opens everything, the owner may edit, share and delete, and a
// restricted dashboard opens only to its owner and the people and roles it is shared
// with. A share grants view or edit, never share or delete.
func abilitiesWith(in *access.Context, dashboard row, shared string) abilities {
	if !in.Can(authorization.DashboardView) {
		return abilities{}
	}
	if in.Can(authorization.DashboardManage) {
		return abilities{true, true, true, true}
	}
	owner := dashboard.CreatedBy != nil && *dashboard.CreatedBy == in.User.ID
	view := owner || dashboard.Access != "restricted" || shared != ""

	return abilities{view: view, edit: view && (owner || shared == "edit"), share: owner, delete: owner}
}

// sharedLevels is DashboardAccess::sharedLevels: the strongest level each dashboard is
// shared with the person, directly or through one of their roles here.
func sharedLevels(ctx context.Context, in *access.Context, ids []int64) (map[int64]string, error) {
	levels := map[int64]string{}
	if len(ids) == 0 {
		return levels, nil
	}
	shares, err := db.Select[struct {
		DashboardID int64
		Level       string
	}](ctx, `
		select share.dashboard_id, share.level from public.dashboard_shares share
		 where share.dashboard_id = any(?)
		   and (share.user_id = ? or share.role_id in (
		       select assignment.role_id from public.model_has_roles assignment
		        where assignment.model_type = ? and assignment.model_id = ? and assignment.organization_id = ?))
		 order by share.id`,
		ids, in.User.ID, php.User, in.User.ID, in.OrganizationID)
	if err != nil {
		return nil, err
	}
	for _, share := range shares {
		if levels[share.DashboardID] != "edit" {
			levels[share.DashboardID] = share.Level
		}
	}

	return levels, nil
}

// viewOf is the controller's view() up to the person's own preferences, in its order.
func viewOf(ctx context.Context, organization int64, dashboard row, can abilities) (*php.Object, error) {
	stored := decoded(dashboard.Widgets)
	moved, err := movedDevices(ctx, organization, stored)
	if err != nil {
		return nil, err
	}
	widgets := php.Value(php.List{})
	if stored != nil {
		if widgets, err = normalize(stored); err != nil {
			return nil, err
		}
	}
	archived := dashboard.ArchivedAt != nil

	view := php.NewObject()
	view.Set("uuid", dashboard.UUID)
	view.Set("name", dashboard.Name)
	view.Set("layouts", decoded(dashboard.Layouts))
	view.Set("revision", php.Int(dashboard.Revision))
	view.Set("folder", name(dashboard.Folder))
	view.Set("access", dashboard.Access)
	view.Set("created_by", id(dashboard.CreatedBy))
	view.Set("created_at", stamp(dashboard.CreatedAt))
	view.Set("updated_at", stamp(dashboard.UpdatedAt))
	view.Set("archived_at", stamp(dashboard.ArchivedAt))
	var archiver php.Value
	if archived && dashboard.ArchivedBy != nil {
		by := php.NewObject()
		by.Set("user_id", php.Int(*dashboard.ArchivedBy))
		by.Set("name", name(dashboard.Archiver))
		archiver = by
	}
	view.Set("archived_by", archiver)
	view.Set("moved_devices", moved)
	abilities := php.NewObject()
	abilities.Set("edit", can.edit && !archived)
	abilities.Set("share", can.share && !archived)
	abilities.Set("delete", can.delete)
	view.Set("abilities", abilities)
	view.Set("widgets", widgets)
	if defaults := decoded(dashboard.Defaults); defaults != nil {
		view.Set("defaults", defaults)
	} else {
		view.Set("defaults", defaultSettings())
	}
	if tags := decoded(dashboard.Tags); tags != nil {
		view.Set("tags", tags)
	} else {
		view.Set("tags", php.List{})
	}

	return view, nil
}

// defaultSettings is DashboardDefinition::defaults().
func defaultSettings() php.Value {
	rangeOf := php.NewObject()
	rangeOf.Set("mode", "relative")
	rangeOf.Set("preset", "6h")
	defaults := php.NewObject()
	defaults.Set("range", rangeOf)
	defaults.Set("timezone", "browser")
	defaults.Set("refresh", php.Int(5))

	return defaults
}

// normalize is DashboardDefinition::normalize, the read-time upgrade of legacy panels:
// every panel is schema 2 with a title, a description and full sources, and a legacy
// panel's thresholds move into its sources. It changes nothing stored.
func normalize(widgets php.Value) (php.Value, error) {
	all, ok := php.ObjectOf(widgets)
	if !ok {
		return nil, errNotAnArray
	}
	for _, key := range all.Keys {
		widget, ok := php.ObjectOf(all.Values[key])
		if !ok {
			return nil, errNotAnArray
		}
		version, _ := widget.Get("schema_version")
		legacy := below2(version)
		config := php.NewObject()
		if stored, _ := widget.Get("config"); stored != nil {
			if config, ok = php.ObjectOf(stored); !ok {
				return nil, errNotAnArray
			}
		}
		rules, _ := config.Get("thresholds")
		if rules == nil {
			rules = php.List{}
		}
		widget.Set("schema_version", php.Int(2))
		if title, _ := widget.Get("title"); title == nil {
			widget.Set("title", "Status")
		}
		if description, _ := widget.Get("description"); description == nil {
			widget.Set("description", "Live parameter state")
		}
		storedSources, _ := config.Get("sources")
		sources := php.NewObject()
		if storedSources != nil {
			if sources, ok = php.ObjectOf(storedSources); !ok {
				return nil, errNotAnArray
			}
		}
		for _, at := range sources.Keys {
			source, ok := php.ObjectOf(sources.Values[at])
			if !ok {
				return nil, errNotAnArray
			}
			sources.Values[at] = filledSource(source, legacy, rules)
		}
		config.Set("sources", php.Array(sources))
		config.Delete("thresholds")
		widget.Set("config", php.Array(config))
		all.Values[key] = php.Array(widget)
	}

	return php.Array(all), nil
}

// filledSource is `[...defaults, ...$source]`: the source's own keys replace the
// defaults, and its integer keys follow them, numbered again.
func filledSource(source *php.Object, legacy bool, rules php.Value) php.Value {
	base := php.NewObject()
	if legacy {
		base.Set("label", "Below range")
	} else {
		base.Set("label", "Current")
	}
	base.Set("color", "#64748b")
	filled := php.NewObject()
	filled.Set("label", "")
	filled.Set("unit", nil)
	filled.Set("data_type", "number")
	filled.Set("format", nil)
	filled.Set("display_widget", nil)
	filled.Set("precision", nil)
	filled.Set("color", "#2563eb")
	filled.Set("base", base)
	if legacy {
		filled.Set("thresholds", rules)
	} else {
		filled.Set("thresholds", php.List{})
	}
	next := 0
	for _, key := range source.Keys {
		if php.IntegerKey(key) {
			filled.Set(itoa(next), source.Values[key])
			next++

			continue
		}
		filled.Set(key, source.Values[key])
	}

	return php.Array(filled)
}

// below2 is PHP 8's `$version < 2` for a schema version as stored; a missing one is 1.
func below2(version php.Value) bool {
	switch version := version.(type) {
	case nil:
		return true
	case php.Int:
		return version < 2
	case php.Float:
		return version < 2
	case bool:
		return !version
	case string:
		if number, ok := numeric(version); ok {
			return number < 2
		}

		return version < "2"
	}

	return false
}

// movedDevices is MovedDevices::among over DashboardRewrite::devices: the devices the
// stored panels name that moved to another organization, with where each went.
func movedDevices(ctx context.Context, organization int64, widgets php.Value) (php.Value, error) {
	named, err := devicesNamed(widgets)
	if err != nil {
		return nil, err
	}

	return moves.Among(ctx, organization, named)
}

// devicesNamed is DashboardRewrite::devices: the device UUIDs the panels name in
// their sources, their devices and their map, each once, in order.
func devicesNamed(widgets php.Value) ([]string, error) {
	if widgets == nil {
		return nil, nil
	}
	all, ok := php.ObjectOf(widgets)
	if !ok {
		return nil, errNotAnArray
	}
	var named []string
	for _, key := range all.Keys {
		widget, ok := php.ObjectOf(all.Values[key])
		if !ok {
			return nil, errNotAnArray
		}
		panel, err := panelDevices(widget)
		if err != nil {
			return nil, err
		}
		for _, uuid := range panel {
			if !slices.Contains(named, uuid) {
				named = append(named, uuid)
			}
		}
	}

	return named, nil
}

// panelDevices is DashboardRewrite::named: the device UUIDs one panel names in its
// sources, its devices and its map, each once, in order.
func panelDevices(widget *php.Object) ([]string, error) {
	config := php.NewObject()
	if stored, _ := widget.Get("config"); stored != nil {
		var ok bool
		if config, ok = php.ObjectOf(stored); !ok {
			return nil, errNotAnArray
		}
	}
	var values []php.Value
	for _, field := range []string{"sources", "devices"} {
		rows, _ := config.Get(field)
		if rows == nil {
			continue
		}
		list, ok := php.ObjectOf(rows)
		if !ok {
			return nil, errNotAnArray
		}
		for _, at := range list.Keys {
			if entry, ok := php.ObjectOf(list.Values[at]); ok {
				if value, found := entry.Get("device_uuid"); found {
					values = append(values, value)
				}
			}
		}
	}
	if stored, _ := config.Get("location_device_uuids"); stored != nil {
		list, ok := php.ObjectOf(stored)
		if !ok {
			return nil, errNotAnArray
		}
		for _, at := range list.Keys {
			values = append(values, list.Values[at])
		}
	}
	var named []string
	for _, value := range values {
		if uuid, ok := value.(string); ok && !slices.Contains(named, uuid) {
			named = append(named, uuid)
		}
	}

	return named, nil
}

// decoded is a stored JSON column as Laravel's array cast reads it.
func decoded(stored *string) php.Value {
	if stored == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*stored))

	return value
}

func name(value *string) php.Value {
	if value == nil {
		return nil
	}

	return *value
}

func id(value *int64) php.Value {
	if value == nil {
		return nil
	}

	return php.Int(*value)
}

func stamp(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return api.Stamp(*at)
}

func itoa(n int) string { return strconv.Itoa(n) }

// numeric is PHP 8's reading of a numeric string, surrounding whitespace allowed.
func numeric(text string) (float64, bool) {
	number, err := strconv.ParseFloat(strings.TrimSpace(text), 64)

	return number, err == nil
}
