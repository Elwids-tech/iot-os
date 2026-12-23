package dashboards

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// The fields a save records: these with their values, the others only by name
// (SaveDashboard::DIFFED and OPAQUE).
var (
	diffedFields = []string{"name", "folder", "tags"}
	opaqueFields = []string{"widgets", "layouts", "defaults"}
)

// staleMessage is why a save over a dashboard that changed since is refused.
const staleMessage = "This dashboard changed in another session. Your draft is preserved. Reload the latest version before editing again."

// Store answers `POST .../dashboards`: a new dashboard the person owns, open to the
// organization, with its first version.
func Store(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if !in.Can(authorization.DashboardCreate) {
		return api.Message(http.StatusForbidden, "")
	}
	ctx := r.Context()
	document, refusal, err := checkDocument(ctx, in.OrganizationID, input.JSON(r), false)
	if err != nil {
		return web.Fail(err)
	}
	if refusal != nil {
		return refusal
	}
	var made int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		var err error
		made, err = create(ctx, in, document, nil)

		return err
	})
	if err != nil {
		return web.Fail(err)
	}

	return saved(r, in, made, nil)
}

// Update answers `PUT .../dashboards/{dashboard}`: the document saved over the
// dashboard when it is still at the version it was read at.
func Update(r *web.Request) *web.Response {
	in, dashboard, can, refused := authorized(r, toEdit)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	document, refusal, err := checkDocument(ctx, in.OrganizationID, input.JSON(r), true)
	if err != nil {
		return web.Fail(err)
	}
	if refusal != nil {
		return refusal
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		return update(ctx, in, dashboard.ID, document, rules.Whole(get(document, "revision")), "dashboard.updated", nil, nil)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return saved(r, in, dashboard.ID, &can)
}

// Duplicate answers `POST .../dashboards/{dashboard}/duplicate`: a copy under a new
// name, open to the same people as the original, so a copy never widens who sees it.
func Duplicate(r *web.Request) *web.Response {
	in, dashboard, _, denied := authorized(r, toView)
	if denied != nil {
		return denied
	}
	if !in.Can(authorization.DashboardCreate) {
		return api.Message(http.StatusForbidden, "")
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"name", "required|string|max:120"}}); invalid.Any() {
		return invalid.Response()
	}
	named := phpTrim(rules.String(get(fields, "name")))
	if named == "" {
		return refused{"name", "Enter a dashboard name."}.response()
	}
	ctx := r.Context()
	var made int64
	err := db.Transaction(ctx, func(ctx context.Context) error {
		original, err := db.SelectOne[struct {
			Widgets, Layouts string
			Defaults         *string
			Tags             string
			Folder           *string
			Access           string
		}](ctx, `select widgets::text as widgets, layouts::text as layouts, defaults::text as defaults, tags::text as tags, folder, access
			from public.dashboards where id = ?`, dashboard.ID)
		if err != nil {
			return err
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		// The copy is written as PHP writes the original's arrays again.
		copied, err := db.SelectOne[struct{ ID int64 }](ctx, `
			insert into public.dashboards (uuid, organization_id, name, widgets, layouts, defaults, tags, folder, access, revision, created_by, updated_by, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?::jsonb, ?::jsonb, ?::jsonb, ?::jsonb, ?, ?, 1, ?, ?, ?, ?) returning id`,
			in.OrganizationID, named, again(&original.Widgets), again(&original.Layouts), again(original.Defaults), again(&original.Tags), original.Folder, original.Access,
			in.User.ID, in.User.ID, now, now)
		if err != nil {
			return err
		}
		made = copied.ID
		if _, err := db.Exec(ctx, `
			insert into public.dashboard_shares (dashboard_id, role_id, user_id, level, created_at, updated_at)
			select ?, role_id, user_id, level, ?, ? from public.dashboard_shares where dashboard_id = ? order by id`,
			made, now.Format(time.DateTime), now.Format(time.DateTime), dashboard.ID); err != nil {
			return err
		}
		copy, _, err := load(ctx, made)
		if err != nil {
			return err
		}
		if err := snapshot(ctx, made, nil); err != nil {
			return err
		}
		source := map[string]any{"uuid": dashboard.UUID, "name": dashboard.Name}

		return record(ctx, in, copy, "dashboard.duplicated", map[string]any{"source": source}, nil, nil)
	})
	if err != nil {
		return web.Fail(err)
	}

	return saved(r, in, made, nil)
}

// Restore answers `POST .../dashboards/{dashboard}/revisions/{number}/restore`: a kept
// version saved again as the newest, checked as a save is, so devices that left the
// organization since cannot come back. The body carries the version the dashboard was
// read at, as a save's does.
func Restore(r *web.Request) *web.Response {
	in, dashboard, can, refused := authorized(r, toEdit)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	expected := rules.Whole(get(fields, "revision"))
	number, _ := strconv.ParseInt(r.PathValue("number"), 10, 64)
	ctx := r.Context()
	// The stale check comes first: a newer save may have pruned the version or changed
	// what validates.
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lock(ctx, dashboard.ID, expected); err != nil {
			return err
		}
		kept, err := db.Select[struct {
			Name     string
			Layouts  string
			Folder   *string
			Widgets  string
			Defaults *string
			Tags     *string
		}](ctx, `select name, layouts::text as layouts, folder, widgets::text as widgets, defaults::text as defaults, tags::text as tags
			from public.dashboard_revisions where dashboard_id = ? and revision = ? limit 1`, dashboard.ID, number)
		if err != nil {
			return err
		}
		if len(kept) == 0 {
			return input.Refuse(api.Message(http.StatusNotFound, `No query results for model [App\Domain\Dashboards\Models\DashboardRevision].`))
		}
		version := kept[0]
		widgets := php.Value(php.List{})
		if stored := decoded(&version.Widgets); stored != nil {
			if widgets, err = normalize(stored); err != nil {
				return err
			}
		}
		document := php.NewObject()
		document.Set("name", version.Name)
		document.Set("layouts", decoded(&version.Layouts))
		document.Set("folder", name(version.Folder))
		document.Set("widgets", widgets)
		if defaults := decoded(version.Defaults); defaults != nil {
			document.Set("defaults", defaults)
		} else {
			document.Set("defaults", defaultSettings())
		}
		if tags := decoded(version.Tags); tags != nil {
			document.Set("tags", tags)
		} else {
			document.Set("tags", php.List{})
		}
		document.Set("revision", php.Int(expected))
		values, refusal, err := checkDocument(ctx, in.OrganizationID, document, true)
		if err != nil {
			return err
		}
		if refusal != nil {
			return input.Refuse(refusal)
		}

		return update(ctx, in, dashboard.ID, values, expected, "dashboard.restored", map[string]any{"restored_revision": number}, nil)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return saved(r, in, dashboard.ID, &can)
}

// saved answers with the dashboard as it now is, as the person sees it; what they may do
// is worked out again for a dashboard that is new.
func saved(r *web.Request, in *access.Context, id int64, can *abilities) *web.Response {
	ctx := r.Context()
	dashboard, _, err := load(ctx, id)
	if err != nil {
		return web.Fail(err)
	}
	if can == nil {
		found, err := abilitiesOf(ctx, in, dashboard)
		if err != nil {
			return web.Fail(err)
		}
		can = &found
	}

	return personal(r, in, dashboard, *can)
}

// create is SaveDashboard::create: the dashboard, its first version and the event. An
// origin (`agent`, `assistant`) is recorded on the version and the event when the save was not the
// person's own; a dashboard either creates starts restricted (ADR-064).
func create(ctx context.Context, in *access.Context, document *php.Object, origin *string) (int64, error) {
	tags := php.Value(php.List{})
	if value, found := document.Get("tags"); found {
		tags = value
	}
	reach := "organization"
	if origin != nil && (*origin == AgentOrigin || *origin == AssistantOrigin) {
		reach = "restricted"
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	made, err := db.SelectOne[struct{ ID int64 }](ctx, `
		insert into public.dashboards (uuid, organization_id, name, widgets, layouts, defaults, tags, folder, access, revision, created_by, updated_by, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?::jsonb, ?::jsonb, ?::jsonb, ?::jsonb, ?, ?, 1, ?, ?, ?, ?) returning id`,
		in.OrganizationID, get(document, "name"), stored(get(document, "widgets")), stored(get(document, "layouts")), storedOrNull(get(document, "defaults")),
		stored(tags), get(document, "folder"), reach, in.User.ID, in.User.ID, now, now)
	if err != nil {
		return 0, err
	}
	if err := snapshot(ctx, made.ID, origin); err != nil {
		return 0, err
	}
	dashboard, _, err := load(ctx, made.ID)
	if err != nil {
		return 0, err
	}
	var details map[string]any
	if origin != nil {
		details = map[string]any{"origin": *origin}
	}

	return made.ID, record(ctx, in, dashboard, "dashboard.created", details, nil, nil)
}

// before is what a save compares: the fields it records, as stored.
type before struct {
	Name                   string
	Folder                 *string
	Tags, Widgets, Layouts *string
	Defaults               *string
	Revision               int64
}

// update is SaveDashboard::update: the document saved over the dashboard when it is still
// at the version given, a new version kept and the event, with the names, folders and
// tags it changed and which of the rest changed.
func update(ctx context.Context, in *access.Context, id int64, document *php.Object, revision int64, action string, details map[string]any, origin *string) error {
	if err := lock(ctx, id, revision); err != nil {
		return err
	}
	was, err := db.SelectOne[before](ctx, `select name, folder, tags::text as tags, widgets::text as widgets, layouts::text as layouts, defaults::text as defaults, revision
		from public.dashboards where id = ?`, id)
	if err != nil {
		return err
	}
	old := map[string]php.Value{"name": was.Name, "folder": name(was.Folder), "tags": decoded(was.Tags),
		"widgets": decoded(was.Widgets), "layouts": decoded(was.Layouts), "defaults": decoded(was.Defaults)}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	sets, args := "revision = ?, updated_by = ?, updated_at = ?", []any{was.Revision + 1, in.User.ID, now}
	after := map[string]php.Value{}
	for key, value := range old {
		after[key] = value
	}
	for _, key := range append(append([]string{}, diffedFields...), opaqueFields...) {
		value, found := document.Get(key)
		if !found {
			continue
		}
		after[key] = value
		switch key {
		case "name", "folder":
			sets += ", " + key + " = ?"
			args = append(args, value)
		case "defaults":
			sets += ", defaults = ?::jsonb"
			args = append(args, storedOrNull(value))
		default:
			sets += ", " + key + " = ?::jsonb"
			args = append(args, stored(value))
		}
	}
	if _, err := db.Exec(ctx, `update public.dashboards set `+sets+` where id = ?`, append(args, id)...); err != nil {
		return err
	}
	if err := snapshot(ctx, id, origin); err != nil {
		return err
	}
	var changed []any
	for _, field := range opaqueFields {
		if !looselyEqual(old[field], after[field]) {
			changed = append(changed, field)
		}
	}
	recorded := map[string]any{}
	for key, value := range details {
		recorded[key] = value
	}
	recorded["revision"] = was.Revision + 1
	if origin != nil {
		recorded["origin"] = *origin
	}
	if len(changed) > 0 {
		recorded["changed"] = changed
	}
	newValues, oldValues := map[string]any{}, map[string]any{}
	for _, field := range diffedFields {
		if _, found := document.Get(field); !found {
			continue
		}
		if !identical(old[field], after[field]) {
			newValues[field] = json.RawMessage(php.Encode(after[field]))
			oldValues[field] = json.RawMessage(php.Encode(old[field]))
		}
	}
	dashboard, _, err := load(ctx, id)
	if err != nil {
		return err
	}

	return record(ctx, in, dashboard, action, recorded, newValues, oldValues)
}

// lock is SaveDashboard::lock: the dashboard locked for the transaction, refused with 409
// when it is archived or another session saved it since the version given.
func lock(ctx context.Context, id, revision int64) error {
	locked, err := db.SelectOne[struct {
		Revision   int64
		ArchivedAt *time.Time
	}](ctx, `select revision, archived_at from public.dashboards where id = ? for update`, id)
	if err != nil {
		return err
	}
	if locked.ArchivedAt != nil {
		return input.Refuse(api.Message(http.StatusConflict, archivedMessage))
	}
	if locked.Revision != revision {
		return input.Refuse(api.Message(http.StatusConflict, staleMessage))
	}

	return nil
}

// snapshot is SaveDashboard::snapshot: the dashboard as it now is kept as a version by
// whoever saved it last, and versions beyond the newest fifty pruned.
func snapshot(ctx context.Context, id int64, origin *string) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `
		insert into public.dashboard_revisions (dashboard_id, revision, name, widgets, layouts, defaults, tags, folder, created_by, origin, created_at, updated_at)
		select id, revision, name, widgets, layouts, defaults, tags, folder, updated_by, ?, ?, ? from public.dashboards where id = ?`, origin, now, now, id); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `
		delete from public.dashboard_revisions
		 where dashboard_id = ? and revision < coalesce((select revision from public.dashboard_revisions where dashboard_id = ? order by revision desc offset ? limit 1), 0)`,
		id, id, keptRevisions-1)

	return err
}

// stored is a document as a model's array cast writes it.
func stored(value php.Value) string {
	return php.EncodeStored(value, false)
}

// storedOrNull is stored, or null for null.
func storedOrNull(value php.Value) *string {
	if value == nil {
		return nil
	}
	text := stored(value)

	return &text
}

// again is a stored array read and written again, as PHP copies one: `{}` comes back as
// `[]`.
func again(text *string) *string {
	if text == nil {
		return nil
	}
	value := decoded(text)
	if value == nil {
		return nil
	}

	return storedOrNull(value)
}

// identical is PHP's `===` of two values: arrays with the same keys in the same order
// and identical values.
func identical(a, b php.Value) bool {
	x, xArray := php.ObjectOf(a)
	y, yArray := php.ObjectOf(b)
	if xArray || yArray {
		if !xArray || !yArray || len(x.Keys) != len(y.Keys) {
			return false
		}
		for i, key := range x.Keys {
			if y.Keys[i] != key || !identical(x.Values[key], y.Values[key]) {
				return false
			}
		}

		return true
	}

	return a == b
}

// looselyEqual is PHP's `==` of two values: arrays with the same keys, in any order,
// and loosely equal values.
func looselyEqual(a, b php.Value) bool {
	x, xArray := php.ObjectOf(a)
	y, yArray := php.ObjectOf(b)
	if xArray && yArray {
		if len(x.Keys) != len(y.Keys) {
			return false
		}
		for _, key := range x.Keys {
			other, found := y.Get(key)
			if !found || !looselyEqual(x.Values[key], other) {
				return false
			}
		}

		return true
	}
	if xArray || yArray {
		// An array equals null and false only when it is empty.
		var array *php.Object
		other := b
		if xArray {
			array = x
		} else {
			array, other = y, a
		}

		return (other == nil || other == false) && len(array.Keys) == 0
	}
	if a == nil || b == nil {
		return rules.Truthy(a) == rules.Truthy(b)
	}
	if x, isBool := a.(bool); isBool {
		return x == rules.Truthy(b)
	}
	if y, isBool := b.(bool); isBool {
		return y == rules.Truthy(a)
	}
	first, firstNumber := rules.Numeric(a)
	second, secondNumber := rules.Numeric(b)
	if firstNumber && secondNumber {
		return first == second
	}

	return rules.String(a) == rules.String(b)
}
