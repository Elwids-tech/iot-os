package devices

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
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Where a device is in the organization's hierarchy (spec 009, PlacementController):
// placed at one entity, taken out, and where it has been.

// deviceEntityView is EntityPermission::VIEW.
const deviceEntityView = "Entity.view"

// placementAllowed is PlacementController::authorize: the device seen, the tree managed.
func placementAllowed(r *web.Request, entityPermission string) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}

	return access.Authorize(r.Context(), entityPermission)
}

// lockedPlacementDevice reads what placing needs of the path's device.
func lockedPlacementDevice(ctx context.Context) (placementDevice, string, string, error) {
	found, err := db.Select[struct {
		ID             int64
		OrganizationID int64
		Lifecycle      string
		UUID           string
		Name           string
	}](ctx, `select id, organization_id, lifecycle, uuid::text as uuid, name from public.devices where id = ?`, access.In(ctx).Device.ID)
	if err != nil || len(found) == 0 {
		return placementDevice{}, "", "", err
	}
	d := found[0]

	return placementDevice{ID: d.ID, OrganizationID: d.OrganizationID, Lifecycle: d.Lifecycle}, d.UUID, d.Name, nil
}

// Place answers PUT .../devices/{device}/placement: the device placed at the entity,
// ending where it was, under the leaf names given. 200 whether or not it moved.
func Place(r *web.Request) *web.Response {
	if refused := placementAllowed(r, deviceEntityManage); refused != nil {
		return refused
	}
	ctx := r.Context()
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"entity_uuid", "required|uuid"}, {"leaf_names", "sometimes|array|max:500"}, {"leaf_names.*", "string|max:64"},
	}); invalid.Any() {
		return invalid.Response()
	}
	in := access.In(ctx)
	entity, err := db.Select[struct {
		ID   int64
		UUID string
		Path string
	}](ctx, `select id, uuid::text as uuid, path from public.entities where organization_id = ? and uuid = ?::uuid limit 1`,
		in.OrganizationID, rules.String(fields.Values["entity_uuid"]))
	if err != nil {
		return web.Fail(err)
	}
	if len(entity) == 0 {
		return api.Refused("entity_uuid", "Choose a place in this organization.")
	}
	var leaves *php.Object
	if sent, given := fields.Get("leaf_names"); given {
		leaves = leafNamesOf(sent)
	}
	var placement int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		device, uuid, name, err := lockedPlacementDevice(ctx)
		if err != nil {
			return err
		}
		result, err := placeDeviceAt(ctx, device, entity[0].ID, &in.User.ID, leaves, date.Now(ctx))
		if err != nil {
			return err
		}
		placement = result.ID
		if !result.Created {
			return nil
		}
		organization := device.OrganizationID
		var from any
		if result.FromPath != nil {
			from = *result.FromPath
		}

		return audit.Record(ctx, audit.Entry{Action: "device.placed", Organization: &organization, Actor: &in.User.ID,
			Subject: &audit.Subject{Type: php.Device, ID: device.ID, UUID: uuid, Name: name},
			Details: map[string]any{"entity_uuid": entity[0].UUID, "path": entity[0].Path, "from": from}})
	})
	if refused := deviceWriteRefusal(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}
	views, err := placementViews(ctx, `p.id = ?`, placement)
	if err != nil || len(views) == 0 {
		return web.Fail(err)
	}

	answer := php.NewObject()
	answer.Set("data", views[0])

	return &web.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: php.Encode(answer)}
}

// leafNamesOf is the validated leaf names as PHP holds the array: parameter UUID =>
// name, a list's rows under their indexes.
func leafNamesOf(sent php.Value) *php.Object {
	leaves := php.NewObject()
	switch sent := sent.(type) {
	case *php.Object:
		for _, key := range sent.Keys {
			leaves.Set(key, sent.Values[key])
		}
	case php.List:
		for i, value := range sent {
			leaves.Set(strconv.Itoa(i), value)
		}
	}

	return leaves
}

// Unplace answers DELETE .../devices/{device}/placement: the device taken out of the
// hierarchy (204), placed or not.
func Unplace(r *web.Request) *web.Response {
	if refused := placementAllowed(r, deviceEntityManage); refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		device, uuid, name, err := lockedPlacementDevice(ctx)
		if err != nil {
			return err
		}
		if err := lockEntityTree(ctx, device.OrganizationID); err != nil {
			return err
		}
		current, err := currentPlacement(ctx, device.ID)
		if err != nil || current == nil {
			return err
		}
		path, err := db.Select[string](ctx, `select path from public.entities where id = ?`, current.EntityID)
		if err != nil {
			return err
		}
		if err := endDevicePlacement(ctx, device, &in.User.ID, placementUnplaced, date.Now(ctx)); err != nil {
			return err
		}
		var was any
		if len(path) > 0 {
			was = path[0]
		}
		organization := device.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "device.unplaced", Organization: &organization, Actor: &in.User.ID,
			Subject: &audit.Subject{Type: php.Device, ID: device.ID, UUID: uuid, Name: name}, Details: map[string]any{"path": was}})
	})
	if err != nil {
		return web.Fail(err)
	}

	return &web.Response{Status: http.StatusNoContent}
}

// Placements answers GET .../devices/{device}/placements: where the device has been,
// the current placement first, then newest first, 50 a page.
func Placements(r *web.Request) *web.Response {
	if refused := placementAllowed(r, deviceEntityView); refused != nil {
		return refused
	}
	ctx := r.Context()
	device := access.In(ctx).Device.ID
	page, perPage := api.PageNumber(r), 50
	total, err := db.SelectOne[int](ctx, `select count(*) from public.entity_placements where device_id = ?`, device)
	if err != nil {
		return web.Fail(err)
	}
	views, err := placementViews(ctx, `p.device_id = ? order by p.ended_at is null desc, p.ended_at desc, p.id desc limit ? offset ?`,
		device, perPage, (page-1)*perPage)
	if err != nil {
		return web.Fail(err)
	}

	return phpPage(r, views, total, page, perPage)
}

// placementViews are placements as PlacementResource shows them, with their entity's
// path today.
func placementViews(ctx context.Context, where string, args ...any) (php.List, error) {
	rows, err := db.Select[struct {
		UUID           string
		EntityUUID     string
		EntityName     string
		EntityPath     string
		EntityArchived bool
		StartedAt      *time.Time
		EndedAt        *time.Time
		EndReason      *string
		StartedBy      *int64
		EndedBy        *int64
	}](ctx, `select p.uuid::text as uuid, e.uuid::text as entity_uuid, e.name as entity_name, e.path as entity_path,
			e.archived_at is not null as entity_archived, p.started_at, p.ended_at, p.end_reason, p.started_by, p.ended_by
		from public.entity_placements p join public.entities e on e.id = p.entity_id where `+where, args...)
	if err != nil {
		return nil, err
	}
	views := php.List{}
	for _, row := range rows {
		entity := php.NewObject()
		entity.Set("uuid", row.EntityUUID)
		entity.Set("name", row.EntityName)
		entity.Set("path", row.EntityPath)
		entity.Set("archived", row.EntityArchived)
		view := php.NewObject()
		view.Set("uuid", row.UUID)
		view.Set("entity", entity)
		view.Set("started_at", iso8601Offset(row.StartedAt))
		view.Set("ended_at", iso8601Offset(row.EndedAt))
		view.Set("end_reason", textOrNull(row.EndReason))
		view.Set("started_by", intOrNull(row.StartedBy))
		view.Set("ended_by", intOrNull(row.EndedBy))
		views = append(views, view)
	}

	return views, nil
}

// iso8601Offset is Carbon's toIso8601String, in UTC: 2026-02-01T10:00:00+00:00.
func iso8601Offset(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return at.UTC().Format("2006-01-02T15:04:05-07:00")
}

// phpPage is a page of items as a Laravel resource collection writes it: the
// paginator's links and meta around the items, encoded as PHP encodes them.
func phpPage(r *web.Request, items php.List, total, page, perPage int) *web.Response {
	paged, err := json.Marshal(api.PaginateBare(r, make([]struct{}, len(items)), total, page, perPage))
	if err != nil {
		return web.Fail(err)
	}
	decoded, _ := php.Decode(paged)
	out, _ := php.ObjectOf(decoded)
	out.Set("data", items)

	return &web.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: php.Encode(out)}
}
