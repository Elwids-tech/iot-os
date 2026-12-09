package integrations

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/geospatial"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// grantedUUIDs is ApplicationGrant::resolveUuids: the devices the grant covers now.
func grantedUUIDs(ctx context.Context, application *Application) ([]string, error) {
	granted, args := grant(application)

	return db.Select[string](ctx, `select d.uuid::text from public.devices d where `+granted, args...)
}

// fenceIDs are the geofences of the organization that watch a device of the list.
const fenceIDs = `select a.geofence_id from public.geofence_assignments a
	join public.device_location_bindings b on b.id = a.device_location_binding_id
	join public.devices d on d.id = b.device_id
	where a.organization_id = ? and d.uuid::text = any(?::text[])`

func uuidArray(uuids []string) string {
	text := "{"
	for i, uuid := range uuids {
		if i > 0 {
			text += ","
		}
		text += `"` + uuid + `"`
	}

	return text + "}"
}

// geofenceOrganization is the organization the path names, as the service keeps it.
func geofenceOrganization(r *web.Request, application *Application) geospatial.Organization {
	return geospatial.Organization{ID: application.OrganizationID, UUID: organizationUUID(r)}
}

// GeofenceIndex answers `GET .../geofences`: the geofences watching a granted device, by
// name, each with only the granted devices' assignments.
func GeofenceIndex(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	granted, err := grantedUUIDs(ctx, application)
	if err != nil {
		return web.Fail(err)
	}
	fences, err := db.Select[geospatial.Fence](ctx, `select id, uuid::text as uuid, organization_id, name, geometry::text as geometry, revision,
		created_by, updated_by, created_at, updated_at from public.geofences where id in (`+fenceIDs+`) order by name`,
		application.OrganizationID, uuidArray(granted))
	if err != nil {
		return web.Fail(err)
	}
	data := php.List{}
	for i := range fences {
		view, err := geospatial.View(ctx, &fences[i])
		if err != nil {
			return web.Fail(err)
		}
		data = append(data, geospatial.Filtered(view, granted))
	}
	out := php.NewObject()
	out.Set("data", data)

	return runtime.JSON(out)
}

// GeofenceShow answers `GET .../geofences/{uuid}`: a geofence watching a granted device.
func GeofenceShow(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	granted, err := grantedUUIDs(ctx, application)
	if err != nil {
		return web.Fail(err)
	}
	fences, err := db.Select[geospatial.Fence](ctx, `select id, uuid::text as uuid, organization_id, name, geometry::text as geometry, revision,
		created_by, updated_by, created_at, updated_at from public.geofences where organization_id = ? and id in (`+fenceIDs+`) and uuid = ? limit 1`,
		application.OrganizationID, application.OrganizationID, uuidArray(granted), r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if len(fences) == 0 {
		return geospatial.NoFence()
	}
	view, err := geospatial.View(ctx, &fences[0])
	if err != nil {
		return web.Fail(err)
	}
	out := php.NewObject()
	out.Set("data", geospatial.Filtered(view, granted))

	return runtime.JSON(out)
}

// grantCovers is whether every device named is in the grant.
func grantCovers(ctx context.Context, application *Application, requested []string) (bool, error) {
	unique := []string{}
	for _, uuid := range requested {
		if !slices.Contains(unique, uuid) {
			unique = append(unique, uuid)
		}
	}
	granted, args := grant(application)
	counted, err := db.SelectOne[int64](ctx, `select count(*) from public.devices d where `+granted+` and d.uuid::text = any(?::text[])`,
		append(args, uuidArray(unique))...)

	return counted == int64(len(unique)), err
}

// authorizeGeofenceDevices refuses a request naming a device outside the grant.
func authorizeGeofenceDevices(ctx context.Context, application *Application, requested []string) *web.Response {
	covered, err := grantCovers(ctx, application, requested)
	if err != nil {
		return web.Fail(err)
	}
	if !covered {
		return api.Message(http.StatusForbidden, "A requested device is outside the application grant.")
	}

	return nil
}

func assignedDevices(in geospatial.Input) []string {
	devices := []string{}
	for _, assignment := range in.Assignments {
		devices = append(devices, assignment.Device)
	}

	return devices
}

// saved answers a geofence saved and its activation asked for.
func saved(ctx context.Context, r *web.Request, application *Application, fence *geospatial.Fence, in geospatial.Input) *web.Response {
	app := application.UUID
	result, err := geospatial.SaveAndActivate(ctx, geofenceOrganization(r, application), fence, in, nil, &app)
	if refused := input.AnswerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}

	answer := runtime.JSON(result)
	answer.Status = http.StatusAccepted

	return answer
}

// GeofenceStore answers `POST .../geofences`: a geofence over granted devices, saved
// and turned on.
func GeofenceStore(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	in, refused := geospatial.ReadInput(r, 0)
	if refused != nil {
		return refused
	}
	if refused := authorizeGeofenceDevices(ctx, application, assignedDevices(in)); refused != nil {
		return refused
	}

	return saved(ctx, r, application, nil, in)
}

// fenceInGrant is the organization's geofence the path names, refused (with message)
// when it watches a device outside the grant.
func fenceInGrant(r *web.Request, application *Application, message string) (*geospatial.Fence, *web.Response) {
	ctx := r.Context()
	fence, err := geospatial.FenceOf(ctx, application.OrganizationID, r.PathValue("uuid"))
	if err != nil {
		return nil, web.Fail(err)
	}
	if fence == nil {
		return nil, geospatial.NoFence()
	}
	watched, err := geospatial.DeviceUUIDs(ctx, fence.ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	granted, err := grantedUUIDs(ctx, application)
	if err != nil {
		return nil, web.Fail(err)
	}
	for _, uuid := range watched {
		if !slices.Contains(granted, uuid) {
			return nil, api.Message(http.StatusForbidden, message)
		}
	}

	return fence, nil
}

// GeofenceUpdate answers `PUT .../geofences/{uuid}`: the geofence saved again and its
// devices' workflows turned on, or off for the devices it no longer watches.
func GeofenceUpdate(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	fence, refused := fenceInGrant(r, application, "This geofence contains assignments outside the application grant.")
	if refused != nil {
		return refused
	}
	in, refused := geospatial.ReadInput(r, fence.Revision)
	if refused != nil {
		return refused
	}
	if refused := authorizeGeofenceDevices(ctx, application, assignedDevices(in)); refused != nil {
		return refused
	}

	return saved(ctx, r, application, fence, in)
}

// activationOf is the geofence's activation the path names.
func activationOf(r *web.Request, application *Application) (*geospatial.Batch, *web.Response) {
	fence, refused := fenceInGrant(r, application, "")
	if refused != nil {
		return nil, refused
	}
	batch, err := geospatial.BatchOf(r.Context(), fence.ID, r.PathValue("batch"))
	if err != nil {
		return nil, web.Fail(err)
	}
	if batch == nil {
		return nil, geospatial.NoBatch()
	}

	return batch, nil
}

// GeofenceActivation answers `GET .../geofences/{uuid}/activations/{batch}`: how the
// activation is going, device by device.
func GeofenceActivation(r *web.Request) *web.Response {
	application, _ := Asking(r.Context())
	batch, refused := activationOf(r, application)
	if refused != nil {
		return refused
	}
	view, err := batch.View(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	out := php.NewObject()
	out.Set("data", view)

	return runtime.JSON(out)
}

// GeofenceRetry answers `POST .../activations/{batch}/items/{item}/retry`: a device whose
// activation failed, asked of the runtime again.
func GeofenceRetry(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	batch, refused := activationOf(r, application)
	if refused != nil {
		return refused
	}
	item, err := strconv.ParseInt(r.PathValue("item"), 10, 64)
	if err != nil {
		return api.Message(http.StatusNotFound, "Not found.")
	}
	view, err := batch.Retry(ctx, item)
	if refused := input.AnswerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}
	out := php.NewObject()
	out.Set("data", view)

	return runtime.JSON(out)
}

// LocationMap answers `POST .../location-map/query`: where the granted devices are,
// their trails, and whether each has wandered out of its geofence.
func LocationMap(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, geospatial.MapRules); invalid.Any() {
		return invalid.Response()
	}
	listed, _ := fields.Get("device_uuids")
	uuids, _ := php.ObjectOf(listed)
	requested := []string{}
	for _, key := range uuids.Keys {
		requested = append(requested, rules.String(uuids.Values[key]))
	}
	if refused := authorizeGeofenceDevices(ctx, application, requested); refused != nil {
		return refused
	}
	window, _ := fields.Get("trail_window")
	trails, _ := fields.Get("include_trails")
	var geofence *string
	if named, sent := fields.Get("geofence_uuid"); sent && named != nil {
		uuid := rules.String(named)
		geofence = &uuid
	}
	data, refused, err := geospatial.Map(ctx, geofenceOrganization(r, application), requested, rules.String(window), trails, geofence)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	out := php.NewObject()
	out.Set("data", data)

	return runtime.JSON(out)
}
