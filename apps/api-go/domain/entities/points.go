package entities

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/integrations"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// pointsPerPage is EntityPoints::page's page size.
const pointsPerPage = 50

// Points answers GET .../entities/{entity}/points: the points at the entity, or in its
// coverage with `branch=1`, by path, 50 a page, with their latest values (null when
// unknown, never zero), as EntityPoints::page lists them.
func Points(r *web.Request) *web.Response {
	entity, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(r.Context(), PermissionView); refused != nil {
		return refused
	}
	fields := queryFields(r, "branch", "page")
	if invalid := rules.Validate(fields, [][2]string{{"branch", "sometimes|boolean"}, {"page", "sometimes|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	page := 1
	if sent, given := fields.Get("page"); given {
		page, _ = strconv.Atoi(rules.String(sent))
	}
	branch := false
	if sent, given := fields.Get("branch"); given {
		branch = input.Bool(sent)
	}
	ctx := r.Context()
	ids := []int64{entity.ID}
	if branch {
		// The entity's coverage: its branch and its current members' (FR-017).
		found, err := db.Select[int64](ctx, `select descendant_id from public.entity_closure where ancestor_id = ?
			union select branch.descendant_id from public.entity_closure branch
			  join public.entity_memberships membership on membership.member_id = branch.ancestor_id
			 where membership.group_id = ? and membership.ended_at is null`, entity.ID, entity.ID)
		if err != nil {
			return web.Fail(err)
		}
		ids = found
	}
	view, err := pointsPage(ctx, entity, ids, page)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(view)
}

func pointsPage(ctx context.Context, entity *Entity, ids []int64, page int) (*php.Object, error) {
	points, err := integrations.Points(ctx, ids)
	if err != nil {
		return nil, err
	}
	paths := map[int64]string{}
	if len(ids) > 0 {
		rows, err := db.Select[struct {
			ID   int64
			Path string
		}](ctx, `select id, path from public.entities where id in (`+marks(len(ids))+`)`, anyOf(ids)...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			paths[row.ID] = row.Path
		}
	}
	type listed struct {
		integrations.Point
		path, order string
	}
	all := make([]listed, 0, len(points))
	for _, point := range points {
		path := paths[point.Entity] + "/" + point.Name
		all = append(all, listed{Point: point, path: path, order: asciiLower(path) + "|" + strconv.FormatInt(point.Device, 10)})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].order < all[j].order })
	total := len(all)
	from := min((page-1)*pointsPerPage, total)
	slice := all[from:min(from+pointsPerPage, total)]

	// The page's devices, their UUIDs and names.
	devices := map[int64][2]string{}
	var deviceIDs []int64
	for _, point := range slice {
		if _, seen := devices[point.Device]; !seen {
			devices[point.Device] = [2]string{}
			deviceIDs = append(deviceIDs, point.Device)
		}
	}
	var uuids []string
	if len(deviceIDs) > 0 {
		rows, err := db.Select[struct {
			ID   int64
			UUID string
			Name string
		}](ctx, `select id, uuid::text as uuid, name from public.devices where id in (`+marks(len(deviceIDs))+`)`, anyOf(deviceIDs)...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			devices[row.ID] = [2]string{row.UUID, row.Name}
		}
		for _, id := range deviceIDs {
			uuids = append(uuids, devices[id][0])
		}
	}
	latest := latestReadings(ctx, uuids)

	data := php.List{}
	prefix := asciiLower(entity.Path) + "/"
	for _, point := range slice {
		relative := point.path
		if strings.HasPrefix(asciiLower(point.path), prefix) {
			relative = point.path[len(entity.Path)+1:]
		}
		device := php.NewObject()
		device.Set("uuid", devices[point.Device][0])
		device.Set("name", devices[point.Device][1])
		parameter := php.NewObject()
		parameter.Set("uuid", point.ParameterUUID)
		parameter.Set("key", point.Key)
		parameter.Set("label", point.Label)
		parameter.Set("unit", point.Unit)
		view := php.NewObject()
		view.Set("leaf_name", point.Name)
		view.Set("path", point.path)
		view.Set("relative_path", relative)
		view.Set("device", device)
		view.Set("parameter", parameter)
		view.Set("via", point.Via)
		view.Set("state", point.State)
		view.Set("latest", latest[devices[point.Device][0]+"|"+point.ParameterUUID])
		data = append(data, view)
	}
	meta := php.NewObject()
	meta.Set("current_page", php.Int(page))
	meta.Set("last_page", php.Int(max(1, (total+pointsPerPage-1)/pointsPerPage)))
	meta.Set("per_page", php.Int(pointsPerPage))
	meta.Set("total", php.Int(total))
	out := php.NewObject()
	out.Set("data", data)
	out.Set("meta", meta)

	return out, nil
}

// latestReadings asks the runtime for the devices' latest readings in one request
// (research R17): scalars only, by "device UUID|parameter UUID". A runtime that cannot
// answer leaves every value unknown.
func latestReadings(ctx context.Context, uuids []string) map[string]php.Value {
	latest := map[string]php.Value{}
	if len(uuids) == 0 {
		return latest
	}
	organization := access.In(ctx).OrganizationUUID
	devices := strings.Join(uuids, ",")
	answer, refused, err := runtime.Get(ctx, "/internal/measurements/latest-batch", []runtime.Param{
		{Name: "organization_uuid", Value: &organization}, {Name: "devices", Value: &devices}})
	if err != nil || refused != nil {
		return latest
	}
	byDevice, _ := php.ObjectOf(field(answer, "data"))
	if byDevice == nil {
		return latest
	}
	for _, device := range byDevice.Keys {
		readings, _ := field(byDevice.Values[device], "data").(php.List)
		for _, item := range readings {
			reading, _ := php.ObjectOf(item)
			if reading == nil {
				continue
			}
			parameter, named := reading.Get("parameter_uuid")
			value, valued := reading.Get("value")
			if !named || parameter == nil || !valued || !isScalar(value) {
				continue
			}
			entry := php.NewObject()
			entry.Set("value", value)
			entry.Set("quality", field(reading, "quality"))
			entry.Set("observed_at", field(reading, "observed_at"))
			entry.Set("received_at", field(reading, "received_at"))
			latest[device+"|"+rules.String(parameter)] = entry
		}
	}

	return latest
}

// field is a key of a decoded JSON object, nil when it is absent or not an object.
func field(value php.Value, key string) php.Value {
	object, _ := php.ObjectOf(value)
	if object == nil {
		return nil
	}
	found, _ := object.Get(key)

	return found
}

// isScalar is PHP's is_scalar of a decoded JSON value.
func isScalar(value php.Value) bool {
	switch value.(type) {
	case string, bool, php.Int, php.Float:
		return true
	}

	return false
}

// marks are n placeholders for an `in` list.
func marks(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// anyOf is the values for an `in` list.
func anyOf(ids []int64) []any {
	values := make([]any, len(ids))
	for i, id := range ids {
		values[i] = id
	}

	return values
}
