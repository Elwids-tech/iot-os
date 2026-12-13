package entities

import (
	"context"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// An entity's and a device's place in the tree over time (spec 009, EntityHistory).

// historyPerPage is EntityHistory::PER_PAGE.
const historyPerPage = 50

// History answers GET .../entities/{entity}/history: the entity's changes, the devices
// and points placed at it and taken away, and the groups it joined and left, newest
// first.
func History(r *web.Request) *web.Response {
	entity, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(r.Context(), PermissionView); refused != nil {
		return refused
	}
	page, refused := historyPage(r)
	if refused != nil {
		return refused
	}
	id := entity.ID
	events := `select 'change' as source, id, kind::text as kind, changed_at as at, user_id from public.entity_changes where entity_id = ?
		union all ` + periods("entity_placements", "placement", "device_placed", "device_removed", "entity_id") + `
		union all ` + periods("parameter_placements", "parameter_placement", "point_placed", "point_removed", "entity_id") + `
		union all ` + periods("entity_memberships", "membership", "joined_group", "left_group", "member_id") + `
		union all ` + periods("entity_memberships", "membership", "member_added", "member_removed", "group_id")
	view, err := historyEvents(r.Context(), events, []any{id, id, id, id, id, id, id, id, id}, page)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(view)
}

// DeviceHistory answers GET .../devices/{device}/place-history: the device's placements
// and its parameters' own, newest first.
func DeviceHistory(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return refused
	}
	if refused := access.Authorize(ctx, PermissionView); refused != nil {
		return refused
	}
	page, refused := historyPage(r)
	if refused != nil {
		return refused
	}
	id := in.Device.ID
	events := periods("entity_placements", "placement", "device_placed", "device_removed", "device_id") + `
		union all ` + periods("parameter_placements", "parameter_placement", "point_placed", "point_removed", "device_id")
	view, err := historyEvents(ctx, events, []any{id, id, id, id}, page)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(view)
}

// historyPage is the validated page of a history request.
func historyPage(r *web.Request) (int, *web.Response) {
	fields := queryFields(r, "page")
	if invalid := rules.Validate(fields, [][2]string{{"page", "sometimes|integer|min:1"}}); invalid.Any() {
		return 0, invalid.Response()
	}
	page := 1
	if sent, given := fields.Get("page"); given {
		page, _ = strconv.Atoi(rules.String(sent))
	}

	return page, nil
}

// periods is each period row twice: when it started and, once it has, when it ended.
func periods(table, source, started, ended, column string) string {
	return `select '` + source + `' as source, id, '` + started + `' as kind, started_at as at, started_by as user_id from public.` + table + ` where ` + column + ` = ?
		union all select '` + source + `', id, '` + ended + `', ended_at, ended_by from public.` + table + ` where ` + column + ` = ? and ended_at is not null`
}

type historyRow struct {
	Source string
	ID     int64
	Kind   string
	At     *time.Time
	UserID *int64
}

// historyEvents is a page of events, undated starts oldest of all, an end before a
// start at the same moment.
func historyEvents(ctx context.Context, events string, args []any, page int) (*php.Object, error) {
	total, err := db.SelectOne[int](ctx, `select count(*) from (`+events+`) h`, args...)
	if err != nil {
		return nil, err
	}
	rows, err := db.Select[historyRow](ctx, `select source, id, kind, at, user_id from (`+events+`) h
		order by at is null, at desc, case when kind in ('device_removed', 'point_removed', 'left_group', 'member_removed') then 1 else 0 end, id desc
		limit ? offset ?`, append(args, historyPerPage, (page-1)*historyPerPage)...)
	if err != nil {
		return nil, err
	}
	records, err := historyRecords(ctx, rows)
	if err != nil {
		return nil, err
	}
	data := php.List{}
	for _, row := range rows {
		data = append(data, records.event(row))
	}
	out := php.NewObject()
	out.Set("data", data)
	out.Set("meta", historyMeta(page, total))

	return out, nil
}

func historyMeta(page, total int) *php.Object {
	meta := php.NewObject()
	meta.Set("current_page", php.Int(page))
	meta.Set("last_page", php.Int(max(1, (total+historyPerPage-1)/historyPerPage)))
	meta.Set("per_page", php.Int(historyPerPage))
	meta.Set("total", php.Int(total))

	return meta
}

type changeRecord struct {
	ID                       int64
	OldParentID, NewParentID *int64
	OldPathName, NewPathName *string
	OldTypeID, NewTypeID     *int64
}

type placementRecord struct {
	ID, EntityID, DeviceID      int64
	EndReason                   *string
	ParameterUUID, ParameterKey string
	LeafName                    string
}

type membershipRecord struct {
	ID, MemberID, GroupID int64
	EndReason             *string
}

// records are the rows behind a page of events, read once per table.
type records struct {
	changes     map[int64]changeRecord
	placements  map[int64]placementRecord
	points      map[int64]placementRecord
	memberships map[int64]membershipRecord
	entities    map[int64]*php.Object
	types       map[int64]*php.Object
	devices     map[int64]*php.Object
	users       map[int64]*php.Object
}

func historyRecords(ctx context.Context, rows []historyRow) (*records, error) {
	ids := map[string][]int64{}
	var users []int64
	for _, row := range rows {
		ids[row.Source] = append(ids[row.Source], row.ID)
		if row.UserID != nil {
			users = append(users, *row.UserID)
		}
	}
	found := &records{changes: map[int64]changeRecord{}, placements: map[int64]placementRecord{}, points: map[int64]placementRecord{},
		memberships: map[int64]membershipRecord{}, entities: map[int64]*php.Object{}, types: map[int64]*php.Object{}, devices: map[int64]*php.Object{},
		users: map[int64]*php.Object{}}
	var entities, types, devices []int64
	if list := ids["change"]; len(list) > 0 {
		changes, err := db.Select[changeRecord](ctx, `select id, old_parent_id, new_parent_id, old_path_name, new_path_name, old_type_id, new_type_id
			from public.entity_changes where id in (`+marks(len(list))+`)`, anyOf(list)...)
		if err != nil {
			return nil, err
		}
		for _, c := range changes {
			found.changes[c.ID] = c
			for _, id := range []*int64{c.OldParentID, c.NewParentID} {
				if id != nil {
					entities = append(entities, *id)
				}
			}
			for _, id := range []*int64{c.OldTypeID, c.NewTypeID} {
				if id != nil {
					types = append(types, *id)
				}
			}
		}
	}
	for _, source := range []string{"placement", "parameter_placement"} {
		list := ids[source]
		if len(list) == 0 {
			continue
		}
		columns := `id, entity_id, device_id, end_reason, '' as parameter_uuid, '' as parameter_key, '' as leaf_name`
		table := "entity_placements"
		if source == "parameter_placement" {
			columns, table = `id, entity_id, device_id, end_reason, parameter_uuid::text as parameter_uuid, parameter_key, leaf_name`, "parameter_placements"
		}
		placements, err := db.Select[placementRecord](ctx, `select `+columns+` from public.`+table+` where id in (`+marks(len(list))+`)`, anyOf(list)...)
		if err != nil {
			return nil, err
		}
		for _, p := range placements {
			if source == "placement" {
				found.placements[p.ID] = p
			} else {
				found.points[p.ID] = p
			}
			entities, devices = append(entities, p.EntityID), append(devices, p.DeviceID)
		}
	}
	if list := ids["membership"]; len(list) > 0 {
		memberships, err := db.Select[membershipRecord](ctx, `select id, member_id, group_id, end_reason from public.entity_memberships
			where id in (`+marks(len(list))+`)`, anyOf(list)...)
		if err != nil {
			return nil, err
		}
		for _, m := range memberships {
			found.memberships[m.ID] = m
			entities = append(entities, m.MemberID, m.GroupID)
		}
	}
	if len(entities) > 0 {
		rows, err := db.Select[struct {
			ID               int64
			UUID, Name, Path string
		}](ctx, `select id, uuid::text as uuid, name, path from public.entities where id in (`+marks(len(entities))+`)`, anyOf(entities)...)
		if err != nil {
			return nil, err
		}
		for _, e := range rows {
			found.entities[e.ID] = summaryOf(e.UUID, e.Name, e.Path)
		}
	}
	if len(types) > 0 {
		rows, err := db.Select[struct {
			ID        int64
			Key, Name string
		}](ctx, `select id, key, name from public.entity_types where id in (`+marks(len(types))+`)`, anyOf(types)...)
		if err != nil {
			return nil, err
		}
		for _, t := range rows {
			view := php.NewObject()
			view.Set("key", t.Key)
			view.Set("name", t.Name)
			found.types[t.ID] = view
		}
	}
	if len(devices) > 0 {
		rows, err := db.Select[struct {
			ID         int64
			UUID, Name string
		}](ctx, `select id, uuid::text as uuid, name from public.devices where id in (`+marks(len(devices))+`)`, anyOf(devices)...)
		if err != nil {
			return nil, err
		}
		for _, d := range rows {
			view := php.NewObject()
			view.Set("uuid", d.UUID)
			view.Set("name", d.Name)
			found.devices[d.ID] = view
		}
	}
	if len(users) > 0 {
		rows, err := db.Select[struct {
			ID   int64
			Name string
		}](ctx, `select id, name from public.users where id in (`+marks(len(users))+`)`, anyOf(users)...)
		if err != nil {
			return nil, err
		}
		for _, u := range rows {
			view := php.NewObject()
			view.Set("id", php.Int(u.ID))
			view.Set("name", u.Name)
			found.users[u.ID] = view
		}
	}

	return found, nil
}

func summaryOf(uuid, name, path string) *php.Object {
	view := php.NewObject()
	view.Set("uuid", uuid)
	view.Set("name", name)
	view.Set("path", path)

	return view
}

// event is EntityHistory::event: what changed, who changed it, when.
func (r *records) event(row historyRow) *php.Object {
	view := php.NewObject()
	view.Set("id", row.Source+":"+strconv.FormatInt(row.ID, 10)+":"+row.Kind)
	view.Set("kind", row.Kind)
	view.Set("at", isoOffset(row.At))
	var user php.Value
	if row.UserID != nil {
		if found, known := r.users[*row.UserID]; known {
			user = found
		}
	}
	view.Set("user", user)
	entity := func(id *int64) php.Value {
		if id == nil {
			return nil
		}
		if found, known := r.entities[*id]; known {
			return found
		}

		return nil
	}
	typed := func(id *int64) php.Value {
		if id == nil {
			return nil
		}
		if found, known := r.types[*id]; known {
			return found
		}

		return nil
	}
	device := func(id int64) php.Value {
		if found, known := r.devices[id]; known {
			return found
		}

		return nil
	}
	ending := strings.HasSuffix(row.Kind, "_removed") || row.Kind == "left_group"
	reason := func(text *string) php.Value {
		if !ending || text == nil {
			return nil
		}

		return *text
	}
	text := func(value *string) php.Value {
		if value == nil {
			return nil
		}

		return *value
	}
	switch row.Source {
	case "change":
		c := r.changes[row.ID]
		view.Set("old_parent", entity(c.OldParentID))
		view.Set("new_parent", entity(c.NewParentID))
		view.Set("old_path_name", text(c.OldPathName))
		view.Set("new_path_name", text(c.NewPathName))
		view.Set("old_type", typed(c.OldTypeID))
		view.Set("new_type", typed(c.NewTypeID))
	case "placement":
		p := r.placements[row.ID]
		view.Set("entity", entity(&p.EntityID))
		view.Set("device", device(p.DeviceID))
		view.Set("end_reason", reason(p.EndReason))
	case "parameter_placement":
		p := r.points[row.ID]
		view.Set("entity", entity(&p.EntityID))
		view.Set("device", device(p.DeviceID))
		parameter := php.NewObject()
		parameter.Set("uuid", p.ParameterUUID)
		parameter.Set("key", p.ParameterKey)
		parameter.Set("leaf_name", p.LeafName)
		view.Set("parameter", parameter)
		view.Set("end_reason", reason(p.EndReason))
	case "membership":
		m := r.memberships[row.ID]
		view.Set("member", entity(&m.MemberID))
		view.Set("group", entity(&m.GroupID))
		view.Set("end_reason", reason(m.EndReason))
	}

	return view
}

// isoOffset is Carbon's toIso8601String of a stored time, in UTC.
func isoOffset(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return at.UTC().Format("2006-01-02T15:04:05-07:00")
}

// BranchAt answers GET .../entities/{entity}/branch-at?time=…: the devices and points
// placed in the entity's branch at a past time, with the tree as it was then, by device
// name; `existed` is false when the entity had not been made yet.
func BranchAt(r *web.Request) *web.Response {
	entity, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(r.Context(), PermissionView); refused != nil {
		return refused
	}
	fields := queryFields(r, "time", "page")
	if invalid := rules.Validate(fields, [][2]string{{"time", "required|date|before_or_equal:now"}, {"page", "sometimes|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	page := 1
	if sent, given := fields.Get("page"); given {
		page, _ = strconv.Atoi(rules.String(sent))
	}
	at, _ := rules.ParseTime(rules.String(fields.Values["time"]))
	when := at.UTC().Format("2006-01-02 15:04:05")
	ctx := r.Context()
	branch, err := db.Select[int64](ctx, `with recursive
		before as (
			select distinct on (entity_id) entity_id, new_parent_id from public.entity_changes
			where organization_id = ? and kind in ('created', 'moved') and changed_at <= ?::timestamp
			order by entity_id, changed_at desc, id desc
		),
		after as (
			select distinct on (entity_id) entity_id, kind, old_parent_id from public.entity_changes
			where organization_id = ? and kind in ('created', 'moved') and changed_at > ?::timestamp
			order by entity_id, changed_at, id
		),
		parents as (
			select e.id,
				case when b.entity_id is not null then b.new_parent_id when a.kind = 'moved' then a.old_parent_id else e.parent_id end as parent_id
			from public.entities e
			left join before b on b.entity_id = e.id
			left join after a on a.entity_id = e.id
			where e.organization_id = ? and (b.entity_id is not null or a.kind is distinct from 'created')
		),
		branch as (
			select id from parents where id = ?
			union
			select p.id from parents p join branch on p.parent_id = branch.id
		)
		select id from branch`, entity.OrganizationID, when, entity.OrganizationID, when, entity.OrganizationID, entity.ID)
	if err != nil {
		return web.Fail(err)
	}
	data := php.List{}
	total := 0
	if len(branch) > 0 {
		open := `p.entity_id in (` + marks(len(branch)) + `) and (p.started_at is null or p.started_at <= ?::timestamp) and (p.ended_at is null or p.ended_at > ?::timestamp)`
		args := append(anyOf(branch), when, when)
		union := `select 'device' as kind, p.device_id, p.entity_id, null::varchar as parameter_key, null::varchar as leaf_name, p.started_at, p.ended_at, 0 as rank
				from public.entity_placements p where ` + open + `
			union all select 'point', p.device_id, p.entity_id, p.parameter_key, p.leaf_name, p.started_at, p.ended_at, 1
				from public.parameter_placements p where ` + open
		both := append(append([]any{}, args...), args...)
		total, err = db.SelectOne[int](ctx, `select count(*) from (`+union+`) r join public.devices d on d.id = r.device_id`, both...)
		if err != nil {
			return web.Fail(err)
		}
		rows, err := db.Select[struct {
			Kind         string
			EntityID     int64
			ParameterKey *string
			LeafName     *string
			StartedAt    *time.Time
			EndedAt      *time.Time
			DeviceUUID   string
			DeviceName   string
		}](ctx, `select r.kind, r.entity_id, r.parameter_key, r.leaf_name, r.started_at, r.ended_at, d.uuid::text as device_uuid, d.name as device_name
			from (`+union+`) r join public.devices d on d.id = r.device_id
			order by d.name, d.id, r.rank, r.leaf_name limit ? offset ?`, append(both, historyPerPage, (page-1)*historyPerPage)...)
		if err != nil {
			return web.Fail(err)
		}
		var entityIDs []int64
		for _, row := range rows {
			entityIDs = append(entityIDs, row.EntityID)
		}
		summaries := map[int64]*php.Object{}
		if len(entityIDs) > 0 {
			found, err := db.Select[struct {
				ID               int64
				UUID, Name, Path string
			}](ctx, `select id, uuid::text as uuid, name, path from public.entities where id in (`+marks(len(entityIDs))+`)`, anyOf(entityIDs)...)
			if err != nil {
				return web.Fail(err)
			}
			for _, e := range found {
				summaries[e.ID] = summaryOf(e.UUID, e.Name, e.Path)
			}
		}
		for _, row := range rows {
			device := php.NewObject()
			device.Set("uuid", row.DeviceUUID)
			device.Set("name", row.DeviceName)
			view := php.NewObject()
			view.Set("kind", row.Kind)
			view.Set("device", device)
			if summary, known := summaries[row.EntityID]; known {
				view.Set("entity", summary)
			} else {
				view.Set("entity", nil)
			}
			view.Set("parameter_key", textValue(row.ParameterKey))
			view.Set("leaf_name", textValue(row.LeafName))
			view.Set("started_at", isoOffset(row.StartedAt))
			view.Set("ended_at", isoOffset(row.EndedAt))
			data = append(data, view)
		}
	}
	meta := historyMeta(page, total)
	meta.Set("existed", len(branch) > 0)
	out := php.NewObject()
	out.Set("data", data)
	out.Set("meta", meta)

	return runtime.JSON(out)
}

func textValue(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

