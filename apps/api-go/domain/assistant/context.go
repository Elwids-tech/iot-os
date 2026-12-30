package assistant

import (
	"context"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/domain/devices"
	"app/domain/reports"
	"app/support/php"
	"app/support/rules"
)

// What the page showed when the message was sent (FR-009 to FR-012). The browser names
// things by UUID only. Each is looked up with what the person may see, given its name here
// and left out when they may not open it, so the page can never widen what a reply reads.

const pageItemKinds = "device,gateway,profile,adapter,automation,alert,dashboard,entity,report"

// pageContextRules are the fields besides `page`.
var pageContextRules = [][2]string{
	{"page_context.item", "nullable|array"}, {"page_context.item.kind", "required_with:page_context.item|in:" + pageItemKinds},
	{"page_context.item.uuid", "required_with:page_context.item|uuid"},
	{"page_context.selected", "nullable|array|max:20"}, {"page_context.selected.*.kind", "required|in:" + pageItemKinds}, {"page_context.selected.*.uuid", "required|uuid"},
	{"page_context.selected_total", "nullable|integer|min:0"},
	{"page_context.mentions", "nullable|array|max:10"}, {"page_context.mentions.*.kind", "required|in:" + pageItemKinds}, {"page_context.mentions.*.uuid", "required|uuid"},
	{"page_context.range", "nullable|array"}, {"page_context.range.from", "nullable|date|max:40"}, {"page_context.range.to", "nullable|date|max:40"},
	{"page_context.range.preset", "nullable|string|max:40"},
	{"page_context.filters", "nullable|array|max:10"}, {"page_context.filters.*", "string|max:120"},
	{"page_context.editing", "nullable|boolean"},
	{"page_context.can_show", "nullable|array|max:10"}, {"page_context.can_show.*", "in:reports"},
}

// filtersNamed is whether each filter's name is short enough to be one of the portal's.
func filtersNamed(filters php.Value) bool {
	named, isObject := php.ObjectOf(filters)
	if !isObject {
		return true
	}
	for _, name := range named.Keys {
		if utf8.RuneCountInString(name) > 60 {
			return false
		}
	}

	return true
}

// addPage adds to kept what of the page the person shares and may see. What they added to
// the message themselves is theirs to send, whether or not they share the page.
func addPage(ctx context.Context, in *access.Context, kept *php.Object, given php.Value, shared bool) error {
	mentions, err := pageItems(ctx, in, values(lookup(given, "mentions")))
	if err != nil {
		return err
	}
	if len(mentions) > 0 {
		kept.Set("mentions", mentions)
	}
	if shows := values(lookup(given, "can_show")); len(shows) > 0 {
		kept.Set("can_show", shows)
	}
	if !shared {
		return nil
	}
	if item := lookup(given, "item"); item != nil {
		open, err := pageItems(ctx, in, php.List{item})
		if err != nil {
			return err
		}
		if len(open) > 0 {
			kept.Set("item", open[0])
		}
	}
	selected, err := pageItems(ctx, in, values(lookup(given, "selected")))
	if err != nil {
		return err
	}
	if len(selected) > 0 {
		kept.Set("selected", selected)
		total := int64(len(selected))
		if said := lookup(given, "selected_total"); said != nil {
			total = max(total, rules.Whole(said))
		}
		kept.Set("selected_total", php.Int(total))
	}
	if period := lookup(given, "range"); !empty(period) {
		kept.Set("range", object("from", lookup(period, "from"), "to", lookup(period, "to"), "preset", lookup(period, "preset")))
	}
	if filters, isObject := php.ObjectOf(lookup(given, "filters")); isObject && len(filters.Keys) > 0 {
		kept.Set("filters", filters)
	}
	if editing := lookup(given, "editing"); editing != nil && rules.Truthy(editing) {
		kept.Set("editing", true)
	}

	return nil
}

// pageItemSources are the tables of the kinds a permission alone decides.
var pageItemSources = map[string]struct{ permission, query string }{
	"device":     {authorization.DeviceView, `select uuid::text as uuid, name from public.devices where organization_id = ? and uuid = any(?::uuid[])`},
	"gateway":    {authorization.DeviceView, `select uuid::text as uuid, name from public.sparkplug_gateways where organization_id = ? and uuid = any(?::uuid[])`},
	"adapter":    {authorization.DeviceView, `select uuid::text as uuid, name from public.device_adapters where organization_id = ? and uuid = any(?::uuid[])`},
	"entity":     {authorization.DeviceView, `select uuid::text as uuid, name from public.entities where organization_id = ? and uuid = any(?::uuid[])`},
	"profile":    {"DeviceProfile.view", `select uuid::text as uuid, name from public.device_profiles where organization_id = ? and uuid = any(?::uuid[]) and deleted_at is null`},
	"automation": {authorization.WorkflowView, `select uuid::text as uuid, name from public.automation_workflows where organization_id = ? and uuid = any(?::uuid[])`},
	"alert": {authorization.DeviceView, `select a.uuid::text as uuid, coalesce(w.name, d.name, g.name, s.name, a.kind) as name from public.automation_alerts a
		left join public.automation_workflows w on w.id = a.automation_workflow_id left join public.devices d on d.id = a.subject_device_id
		left join public.sparkplug_gateways g on g.id = a.subject_gateway_id left join public.device_adapters s on s.id = a.subject_adapter_id
		where a.organization_id = ? and a.uuid = any(?::uuid[])`},
}

// pageItems are the things named, with their names, in the order given and each once.
func pageItems(ctx context.Context, in *access.Context, given php.List) (php.List, error) {
	asked := map[string][]string{}
	for _, item := range given {
		kind, _ := lookup(item, "kind").(string)
		uuid, _ := lookup(item, "uuid").(string)
		asked[kind] = append(asked[kind], strings.ToLower(uuid))
	}
	names := map[string]string{}
	for kind, uuids := range asked {
		if kind == "dashboard" {
			for _, uuid := range uuids {
				board, err := dashboards.Find(ctx, in, uuid)
				if err != nil {
					return nil, err
				}
				if board != nil && board.CanView {
					names[kind+uuid] = board.Name
				}
			}

			continue
		}
		if kind == "report" {
			for _, uuid := range uuids {
				report, err := reports.Openable(ctx, in, uuid)
				if err != nil {
					return nil, err
				}
				if report != nil {
					names[kind+uuid] = report.Title
				}
			}

			continue
		}
		source, known := pageItemSources[kind]
		if !known || !in.Can(source.permission) {
			continue
		}
		found, err := db.Select[struct{ UUID, Name string }](ctx, source.query, in.OrganizationID, uuids)
		if err != nil {
			return nil, err
		}
		for _, each := range found {
			names[kind+each.UUID] = each.Name
		}
	}
	items := php.List{}
	for _, item := range given {
		kind, _ := lookup(item, "kind").(string)
		uuid, _ := lookup(item, "uuid").(string)
		uuid = strings.ToLower(uuid)
		if name, open := names[kind+uuid]; open {
			items = append(items, object("kind", kind, "uuid", uuid, "name", name))
			delete(names, kind+uuid)
		}
	}

	return items, nil
}

// sayWhere adds what a place is and what is in it to those on the page or tagged: its type, its
// path and how many devices it has, which a name does not say (spec 046, FR-052).
func (a *workspaceReply) sayWhere(ctx context.Context, page *php.Object) error {
	const kind = "entity"
	found := map[string][]func(*php.Object){}
	note := func(item php.Value, put func(*php.Object)) {
		if lookup(item, "kind") == php.Value(kind) {
			uuid := rules.String(lookup(item, "uuid"))
			found[uuid] = append(found[uuid], put)
		}
	}
	note(page.Values["item"], func(one *php.Object) { page.Set("item", one) })
	for _, name := range []string{"mentions", "selected"} {
		items := slices.Clone(values(page.Values[name]))
		for i, item := range items {
			note(item, func(one *php.Object) {
				items[i] = one
				page.Set(name, items)
			})
		}
	}
	if len(found) == 0 {
		return nil
	}
	in, refused, err := workerAccess(ctx, a.conversation)
	if err != nil || refused != nil {
		return err
	}
	places, err := devices.DescribePlaces(ctx, in, slices.Collect(maps.Keys(found)))
	if err != nil {
		return err
	}
	for uuid, place := range places {
		for _, put := range found[uuid] {
			one := object("kind", kind)
			for _, key := range place.Keys {
				one.Set(key, place.Values[key])
			}
			put(one)
		}
	}

	return nil
}

// pageFor is the page as the provider is told of it. While readings may not go there, an
// alert is left out, and so are the filters: "offline" beside a list of devices says which
// are.
func pageFor(kept php.Value, readings bool) *php.Object {
	page := php.NewObject()
	stored, isObject := php.ObjectOf(kept)
	if !isObject {
		return page
	}
	isAlert := func(item php.Value) bool { return lookup(item, "kind") == php.Value("alert") }
	for _, name := range stored.Keys {
		value := stored.Values[name]
		switch {
		case name == "page" || name == "can_show":
			continue
		case readings:
		case name == "filters", name == "item" && isAlert(value):
			continue
		case name == "selected" || name == "mentions":
			rest := php.List{}
			for _, item := range values(value) {
				if !isAlert(item) {
					rest = append(rest, item)
				}
			}
			if len(rest) == 0 {
				continue
			}
			value = rest
		}
		page.Set(name, value)
	}

	return page
}
