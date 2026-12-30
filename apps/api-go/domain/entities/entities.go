package entities

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// entityClass is the class route binding and the activity log name an entity by.
const entityClass = `App\Domain\Entities\Models\Entity`

// Pages of the tree (config/entities.php).
const (
	childrenPage = 100
	searchPage   = 25
)

// Entity is a row of `entities`.
type Entity struct {
	ID             int64      `db:"id"`
	UUID           string     `db:"uuid"`
	OrganizationID int64      `db:"organization_id"`
	TypeID         int64      `db:"entity_type_id"`
	ParentID       *int64     `db:"parent_id"`
	Name           string     `db:"name"`
	PathName       string     `db:"path_name"`
	Depth          int64      `db:"depth"`
	Path           string     `db:"path"`
	Description    *string    `db:"description"`
	Timezone       *string    `db:"timezone"`
	Address        *string    `db:"address"`
	Latitude       *float64   `db:"latitude"`
	Longitude      *float64   `db:"longitude"`
	Attributes     *string    `db:"custom_attributes"`
	Icon           *string    `db:"icon"`
	Color          *string    `db:"color"`
	ArchivedAt     *time.Time `db:"archived_at"`
	ArchivedBy     *int64     `db:"archived_by"`
	CreatedAt      *time.Time `db:"created_at"`
	UpdatedAt      *time.Time `db:"updated_at"`
}

const entityColumns = `e.id, e.uuid::text as uuid, e.organization_id, e.entity_type_id, e.parent_id, e.name, e.path_name, e.depth, e.path, e.description,
	e.timezone, e.address, e.latitude::float8 as latitude, e.longitude::float8 as longitude, e.custom_attributes::text as custom_attributes, e.icon, e.color,
	e.archived_at, e.archived_by, e.created_at, e.updated_at`

func entityWhere(ctx context.Context, where string, args ...any) (*Entity, error) {
	found, err := db.Select[Entity](ctx, `select `+entityColumns+` from public.entities e where `+where+` limit 1`, args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// iso is Carbon's toIso8601String of a `timestamp` column, which the application keeps in UTC.
func iso(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return at.UTC().Format("2006-01-02T15:04:05-07:00")
}

func textOf(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

func floatOf(number *float64) php.Value {
	if number == nil {
		return nil
	}

	return php.Float(*number)
}

// typeSummary is `['key' => ..., 'name' => ...]` of an entity's type.
func typeSummary(t *Type) *php.Object {
	summary := php.NewObject()
	summary.Set("key", t.Key)
	summary.Set("name", t.Name)

	return summary
}

// summaryRow is an entity in a list, with what EntitySummaryResource needs beside it.
type summaryRow struct {
	Entity
	TypeKey  string  `db:"type_key"`
	TypeName string  `db:"type_name"`
	Parent   *string `db:"parent_uuid"`
	Children int64   `db:"active_children"`
}

const summaryColumns = entityColumns + `, t.key as type_key, t.name as type_name, p.uuid::text as parent_uuid,
	(select count(*) from public.entities c where c.parent_id = e.id and c.archived_at is null) as active_children`

const summaryFrom = ` from public.entities e join public.entity_types t on t.id = e.entity_type_id left join public.entities p on p.id = e.parent_id`

// view is EntitySummaryResource.
func (s *summaryRow) view() *php.Object {
	view := php.NewObject()
	view.Set("uuid", s.UUID)
	view.Set("name", s.Name)
	view.Set("path_name", s.PathName)
	view.Set("path", s.Path)
	view.Set("depth", php.Int(s.Depth))
	view.Set("type", typeSummary(&Type{Key: s.TypeKey, Name: s.TypeName}))
	view.Set("parent_uuid", textOf(s.Parent))
	view.Set("icon", textOf(s.Icon))
	view.Set("color", textOf(s.Color))
	view.Set("children_count", php.Int(s.Children))
	view.Set("archived_at", iso(s.ArchivedAt))

	return view
}

// summaries is a page of entities as EntitySummaryResource::collection writes it.
func summaries(r *web.Request, where, order string, args []any, page, perPage int) *web.Response {
	ctx := r.Context()
	total, err := db.SelectOne[int64](ctx, `select count(*)`+summaryFrom+` where `+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[summaryRow](ctx, `select `+summaryColumns+summaryFrom+` where `+where+` order by `+order+` limit ? offset ?`,
		append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	views := php.List{}
	for i := range rows {
		views = append(views, rows[i].view())
	}
	// The paginator's links and meta, as Laravel writes them, around this page's items.
	paged, err := json.Marshal(api.PaginateBare(r, make([]struct{}, len(rows)), int(total), page, perPage))
	if err != nil {
		return web.Fail(err)
	}
	decoded, _ := php.Decode(paged)
	out, _ := php.ObjectOf(decoded)
	out.Set("data", views)

	return runtime.JSON(out)
}

// queryFields are the request's query values the rules name, as Laravel reads them.
func queryFields(r *web.Request, names ...string) *php.Object {
	fields, query := php.NewObject(), api.Query(r)
	for _, name := range names {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}

	return fields
}

// sentText is a validated field's text, or nothing when it was not sent or is null
// (an empty string arrives as null, as ConvertEmptyStringsToNull leaves it).
func sentText(fields *php.Object, name string) (string, bool) {
	value, sent := fields.Get(name)
	if !sent || value == nil {
		return "", false
	}
	text := rules.String(value)

	return text, text != ""
}

// Index answers `GET /v1/organizations/{organization}/entities`: one level of the tree,
// the children of `parent` or the top level, by name, 100 a page.
func Index(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, PermissionView); refused != nil {
		return refused
	}
	fields := queryFields(r, "parent", "archived", "page")
	if invalid := rules.Validate(fields, [][2]string{{"parent", "sometimes|nullable|uuid"}, {"archived", "sometimes|nullable|in:only,with"}, {"page", "sometimes|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	in := access.In(ctx)
	if _, err := EnsureSite(ctx, in.OrganizationID); err != nil {
		return web.Fail(err)
	}
	where, args := `e.organization_id = ?`, []any{in.OrganizationID}
	if uuid, sent := sentText(fields, "parent"); sent {
		parent, err := entityWhere(ctx, `e.organization_id = ? and e.uuid = ?`, in.OrganizationID, uuid)
		if err != nil {
			return web.Fail(err)
		}
		if parent == nil {
			return api.Message(http.StatusNotFound, "No query results for model ["+entityClass+"].")
		}
		where, args = where+` and e.parent_id = ?`, append(args, parent.ID)
	} else {
		where += ` and e.parent_id is null`
	}
	switch archived, _ := sentText(fields, "archived"); archived {
	case "only":
		where += ` and e.archived_at is not null`
	case "":
		where += ` and e.archived_at is null`
	}

	return summaries(r, where, `lower(e.name), e.id`, args, api.PageNumber(r), childrenPage)
}

// likeEscaped is the search text with `\`, `%` and `_` taken literally.
func likeEscaped(text string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text)
}

// Search answers `GET .../entities/search`: active entities whose name or path holds
// the text, shallowest first, 25 a page.
func Search(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, PermissionView); refused != nil {
		return refused
	}
	fields := queryFields(r, "q", "page")
	if invalid := rules.Validate(fields, [][2]string{{"q", "required|string|min:2|max:200"}, {"page", "sometimes|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	q, _ := fields.Get("q")
	needle := "%" + likeEscaped(strings.ToLower(rules.String(q))) + "%"
	in := access.In(ctx)
	where := `e.organization_id = ? and e.archived_at is null and (lower(e.name) like ? escape '\' or lower(e.path) like ? escape '\')`

	return summaries(r, where, `e.depth, e.path`, []any{in.OrganizationID, needle, needle}, api.PageNumber(r), searchPage)
}

// ancestors are EntityTree::ancestors: from the top down.
func ancestors(ctx context.Context, entity *Entity) ([]Entity, error) {
	return db.Select[Entity](ctx, `select `+entityColumns+` from public.entities e join public.entity_closure c on c.ancestor_id = e.id
		where c.descendant_id = ? and c.depth > 0 order by c.depth desc`, entity.ID)
}

// effectiveTimezone is EntityTree::effectiveTimezone: the nearest time zone at or above
// the entity, else the organization's, else UTC.
func effectiveTimezone(ctx context.Context, entity *Entity) (string, error) {
	zones, err := db.Select[string](ctx, `select e.timezone from public.entities e join public.entity_closure c on c.ancestor_id = e.id
		where c.descendant_id = ? and e.timezone is not null order by c.depth limit 1`, entity.ID)
	if err != nil {
		return "", err
	}
	if len(zones) > 0 {
		return zones[0], nil
	}
	organization, err := db.Select[*string](ctx, `select timezone from public.organizations where id = ?`, entity.OrganizationID)
	if err != nil {
		return "", err
	}
	if len(organization) > 0 && organization[0] != nil {
		return *organization[0], nil
	}

	return "UTC", nil
}

// outsideRules is EntityTypes::outsideRules: `parent_type` when the type no longer
// allows the parent, `naming` when the path name no longer follows the template.
func outsideRules(ctx context.Context, entity *Entity, t *Type) (php.List, error) {
	var parent *Type
	if entity.ParentID != nil {
		found, err := typeWhere(ctx, `id = (select entity_type_id from public.entities where id = ?)`, *entity.ParentID)
		if err != nil {
			return nil, err
		}
		parent = found
	}
	broken := php.List{}
	if !t.allowsParent(parent) {
		broken = append(broken, "parent_type")
	}
	if t.NamingTemplate != nil && !templateMatches(*t.NamingTemplate, entity.PathName) {
		broken = append(broken, "naming")
	}

	return broken, nil
}

// attributesOf is the stored attributes as an object, `{}` when there are none.
func attributesOf(stored *string) php.Value {
	if stored != nil {
		if decoded, ok := php.Decode([]byte(*stored)); ok {
			if object, isObject := decoded.(*php.Object); isObject {
				return object
			}
			if list, isList := decoded.(php.List); isList && len(list) > 0 {
				object, _ := php.ObjectOf(list)

				return object
			}
		}
	}

	return php.NewObject()
}

// entityView is EntityResource: one entity with its breadcrumb, effective time zone and
// the rules it breaks now.
func entityView(ctx context.Context, entity *Entity) (*php.Object, error) {
	t, err := typeWhere(ctx, `id = ?`, entity.TypeID)
	if err != nil {
		return nil, err
	}
	var parentUUID php.Value
	if entity.ParentID != nil {
		parent, err := entityWhere(ctx, `e.id = ?`, *entity.ParentID)
		if err != nil {
			return nil, err
		}
		parentUUID = parent.UUID
	}
	above, err := ancestors(ctx, entity)
	if err != nil {
		return nil, err
	}
	breadcrumb := php.List{}
	for _, ancestor := range above {
		item := php.NewObject()
		item.Set("uuid", ancestor.UUID)
		item.Set("name", ancestor.Name)
		item.Set("path_name", ancestor.PathName)
		breadcrumb = append(breadcrumb, item)
	}
	zone, err := effectiveTimezone(ctx, entity)
	if err != nil {
		return nil, err
	}
	children, err := db.SelectOne[int64](ctx, `select count(*) from public.entities where parent_id = ? and archived_at is null`, entity.ID)
	if err != nil {
		return nil, err
	}
	broken, err := outsideRules(ctx, entity, t)
	if err != nil {
		return nil, err
	}
	view := php.NewObject()
	view.Set("uuid", entity.UUID)
	view.Set("name", entity.Name)
	view.Set("path_name", entity.PathName)
	view.Set("path", entity.Path)
	view.Set("depth", php.Int(entity.Depth))
	view.Set("type", typeSummary(t))
	view.Set("parent_uuid", parentUUID)
	view.Set("ancestors", breadcrumb)
	view.Set("description", textOf(entity.Description))
	view.Set("timezone", textOf(entity.Timezone))
	view.Set("effective_timezone", zone)
	view.Set("address", textOf(entity.Address))
	view.Set("latitude", floatOf(entity.Latitude))
	view.Set("longitude", floatOf(entity.Longitude))
	view.Set("attributes", attributesOf(entity.Attributes))
	view.Set("icon", textOf(entity.Icon))
	view.Set("color", textOf(entity.Color))
	view.Set("children_count", php.Int(children))
	view.Set("outside_rules", broken)
	view.Set("archived_at", iso(entity.ArchivedAt))
	view.Set("created_at", iso(entity.CreatedAt))
	view.Set("updated_at", iso(entity.UpdatedAt))

	return view, nil
}

// boundEntity is the entity the path names: another organization's is not found.
func boundEntity(r *web.Request) (*Entity, *web.Response) {
	in := access.In(r.Context())
	bound := in.BoundAt("entity")
	if bound.OrganizationID != in.OrganizationID {
		return nil, api.Message(http.StatusNotFound, "")
	}
	found, err := entityWhere(r.Context(), `e.id = ?`, bound.ID)
	if err != nil {
		return nil, web.Fail(err)
	}

	return found, nil
}

// Place is an entity as other domains name it.
type Place struct {
	ID       int64
	UUID     string
	Path     string
	Archived bool
}

// Bound is the entity the path names, or a 404 for another organization's.
func Bound(r *web.Request) (*Place, *web.Response) {
	found, refused := boundEntity(r)
	if refused != nil {
		return nil, refused
	}

	return &Place{ID: found.ID, UUID: found.UUID, Path: found.Path, Archived: found.ArchivedAt != nil}, nil
}

// Show answers `GET .../entities/{entity}`.
func Show(r *web.Request) *web.Response {
	entity, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(r.Context(), PermissionView); refused != nil {
		return refused
	}
	view, err := entityView(r.Context(), entity)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(dataOf(view))
}

// PathNameSuggestion answers `GET .../entities/path-name-suggestion`: a path name made
// from a display name, empty when none can be made.
func PathNameSuggestion(r *web.Request) *web.Response {
	if refused := access.Authorize(r.Context(), PermissionView); refused != nil {
		return refused
	}
	fields := queryFields(r, "name")
	if invalid := rules.Validate(fields, [][2]string{{"name", "required|string|max:120"}}); invalid.Any() {
		return invalid.Response()
	}
	name, _ := fields.Get("name")
	suggestion := php.NewObject()
	suggestion.Set("path_name", SuggestPathName(rules.String(name)))

	return runtime.JSON(dataOf(suggestion))
}
