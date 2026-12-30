package dashboards

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/entities"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// A panel of any kind can lead to other dashboards: their names stand in its footer
// (`config.dashboard_links`, their UUIDs). A name is never stored, so a renamed dashboard
// keeps its links and nobody reads the name of one they cannot open.

// linksKey is the setting every kind of panel takes.
const linksKey = "dashboard_links"

// MaxLinks is how many dashboards one panel leads to.
const MaxLinks = 10

// LinksOf are the dashboards a panel leads to.
func LinksOf(widget php.Value) []string {
	panel, _ := php.ObjectOf(widget)
	config, _ := php.ObjectOf(get(panel, "config"))
	listed, _ := php.ObjectOf(get(config, linksKey))
	if listed == nil {
		return nil
	}
	var found []string
	for _, key := range listed.Keys {
		found = append(found, strings.ToLower(rules.String(listed.Values[key])))
	}

	return found
}

// AllLinksOf are the dashboards a document's panels lead to, each once.
func AllLinksOf(widgets php.Value) []string {
	var found []string
	all, _ := php.ObjectOf(widgets)
	if all == nil {
		return nil
	}
	for _, key := range all.Keys {
		for _, uuid := range LinksOf(all.Values[key]) {
			if !slices.Contains(found, uuid) {
				found = append(found, uuid)
			}
		}
	}

	return found
}

// SetLinks makes a panel's config lead to these dashboards, each once; none is the absent key.
func SetLinks(config *php.Object, uuids []string) {
	kept := php.List{}
	for _, uuid := range uuids {
		if one := php.Value(strings.ToLower(uuid)); !slices.Contains(kept, one) {
			kept = append(kept, one)
		}
	}
	if len(kept) == 0 {
		config.Delete(linksKey)

		return
	}
	config.Set(linksKey, kept)
}

// checkLinks keeps the links that lead somewhere. One to a dashboard deleted since, or moved
// to another organization, is left out rather than refused: it would keep whoever edits the
// panel next from saving.
func checkLinks(ctx context.Context, organization int64, widgets *php.Object) error {
	named := AllLinksOf(widgets)
	var known []string
	if len(named) > 0 {
		var err error
		if known, err = db.Select[string](ctx, `select uuid::text from public.dashboards where organization_id = ? and uuid = any(?::uuid[])`, organization, named); err != nil {
			return err
		}
	}
	for _, key := range widgets.Keys {
		widget, _ := php.ObjectOf(widgets.Values[key])
		config, _ := php.ObjectOf(get(widget, "config"))
		if _, found := config.Get(linksKey); !found {
			continue
		}
		SetLinks(config, slices.DeleteFunc(LinksOf(widget), func(uuid string) bool { return !slices.Contains(known, uuid) }))
		widget.Set("config", php.Array(config))
		widgets.Set(key, widget)
	}

	return nil
}

// Linked is a dashboard a panel may lead to.
type Linked struct{ UUID, Name string }

// Openable are the dashboards among uuids that the person can open, without archived ones.
func Openable(ctx context.Context, in *access.Context, uuids []string) ([]Linked, error) {
	if len(uuids) == 0 {
		return nil, nil
	}
	found, err := openable(ctx, in, ` where d.organization_id = ? and d.uuid = any(?::uuid[]) and d.archived_at is null`, in.OrganizationID, uuids)
	if err != nil {
		return nil, err
	}
	var can []Linked
	for _, dashboard := range found {
		can = append(can, Linked{dashboard.UUID, dashboard.Name})
	}

	return can, nil
}

// LinkRefused is why a tool may not make a panel lead to these dashboards, or "".
func LinkRefused(ctx context.Context, in *access.Context, uuids []string) (string, error) {
	if len(uuids) > MaxLinks {
		return "A panel links to at most " + strconv.Itoa(MaxLinks) + " dashboards.", nil
	}
	can, err := Openable(ctx, in, uuids)
	if err != nil {
		return "", err
	}
	for _, uuid := range uuids {
		if !slices.ContainsFunc(can, func(one Linked) bool { return one.UUID == strings.ToLower(uuid) }) {
			return "The person can open no dashboard " + uuid + " in this organization. Find it with list_dashboards.", nil
		}
	}

	return "", nil
}

// HasOthers is whether the person can open any dashboard besides this one, or any at all.
func HasOthers(ctx context.Context, in *access.Context, uuid string) (bool, error) {
	found, err := Visible(ctx, in, "", 2)

	return slices.ContainsFunc(found, func(board *Board) bool { return board.UUID != uuid }), err
}

/* ---------------------------------------------------------- found by place */

type shownAt struct{ Dashboard, UUID, Name, Path string }

// placedOn are the places of the organization's dashboards, by path.
func placedOn(ctx context.Context, in *access.Context) ([]shownAt, error) {
	return db.Select[shownAt](ctx, `select d.uuid::text as dashboard, e.uuid::text as uuid, e.name, e.path from public.entity_dashboards a
		join public.entities e on e.id = a.entity_id join public.dashboards d on d.id = a.dashboard_id
		where d.organization_id = ? and d.archived_at is null and e.archived_at is null order by e.path, a.id`, in.OrganizationID)
}

// AllPlaces answers `GET .../dashboard-places`: which places show which dashboards, for
// finding a dashboard by where it belongs. It names only dashboards the person can open.
func AllPlaces(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if !in.Can(authorization.DashboardView) {
		return api.Message(http.StatusForbidden, "")
	}
	if refused := access.Authorize(ctx, entities.PermissionView); refused != nil {
		return refused
	}
	places, err := placedOn(ctx, in)
	if err != nil {
		return web.Fail(err)
	}
	var named []string
	for _, place := range places {
		named = append(named, place.Dashboard)
	}
	can, err := Openable(ctx, in, named)
	if err != nil {
		return web.Fail(err)
	}
	list := php.List{}
	for _, place := range places {
		if slices.ContainsFunc(can, func(one Linked) bool { return one.UUID == place.Dashboard }) {
			list = append(list, object("dashboard_uuid", place.Dashboard, "uuid", place.UUID, "name", place.Name, "path", place.Path))
		}
	}

	return answer(list)
}
