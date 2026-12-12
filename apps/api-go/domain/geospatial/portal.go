package geospatial

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"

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

// The portal's geofences, location bindings and map (spec 041, T056): the PHP
// application's GeofenceController, LocationBindingController and
// LocationMapController, over the same service the integration routes use.

// portalAllowed is DeviceAuthorization::authorize: a row of another organization is not
// found, then the permission is asked for.
func portalAllowed(r *web.Request, owner *access.Bound, permission string) *web.Response {
	in := access.In(r.Context())
	if owner != nil && owner.OrganizationID != in.OrganizationID {
		return api.Message(http.StatusNotFound, "")
	}

	return access.Authorize(r.Context(), permission)
}

func portalOrganization(r *web.Request) Organization {
	in := access.In(r.Context())

	return Organization{ID: in.OrganizationID, UUID: in.OrganizationUUID}
}

func dataOf(value php.Value) *php.Object {
	out := php.NewObject()
	out.Set("data", value)

	return out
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

// pageMeta is the meta the geofence lists write of their paginator.
func pageMeta(page, perPage int, total int64) *php.Object {
	last := int64(math.Max(1, math.Ceil(float64(total)/float64(perPage))))
	meta := php.NewObject()
	meta.Set("current_page", php.Int(int64(page)))
	meta.Set("last_page", php.Int(last))
	meta.Set("total", php.Int(total))

	return meta
}

// GeofencePortalIndex answers `GET /v1/organizations/{organization}/geofences`: the
// organization's geofences by name, those whose name holds `search`, 25 a page.
func GeofencePortalIndex(r *web.Request) *web.Response {
	list, refused, err := GeofenceList(r.Context(), queryFields(r, "search", "page", "per_page"))
	switch {
	case err != nil:
		return web.Fail(err)
	case refused != nil:
		return refused
	}

	return runtime.JSON(list)
}

// GeofenceList is GeofenceController::index of the input as Laravel holds it: a
// query's text, or the automation assistant's JSON.
func GeofenceList(ctx context.Context, fields *php.Object) (*php.Object, *web.Response, error) {
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return nil, refused, nil
	}
	if invalid := rules.Validate(fields, [][2]string{{"search", "sometimes|nullable|string|max:255"}, {"page", "sometimes|integer|min:1"}, {"per_page", "sometimes|integer|min:1|max:100"}}); invalid.Any() {
		return nil, invalid.Response(), nil
	}
	page, perPage := 1, 25
	if value, sent := fields.Get("page"); sent && value != nil {
		page = int(rules.Whole(value))
	}
	if value, sent := fields.Get("per_page"); sent && value != nil {
		perPage = int(rules.Whole(value))
	}
	in := access.In(ctx)
	where, args := `organization_id = ?`, []any{in.OrganizationID}
	// `when(trim(...))`: an empty search, or "0", filters nothing.
	if value, sent := fields.Get("search"); sent && value != nil {
		if search := strings.TrimSpace(rules.String(value)); search != "" && search != "0" {
			where, args = where+` and lower(name) like ?`, append(args, "%"+strings.ToLower(search)+"%")
		}
	}
	total, err := db.SelectOne[int64](ctx, `select count(*) from public.geofences where `+where, args...)
	if err != nil {
		return nil, nil, err
	}
	fences, err := db.Select[Fence](ctx, `select `+fenceColumns+` from public.geofences where `+where+` order by name limit ? offset ?`,
		append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return nil, nil, err
	}
	list := php.List{}
	for i := range fences {
		view, err := View(ctx, &fences[i])
		if err != nil {
			return nil, nil, err
		}
		list = append(list, view)
	}
	out := dataOf(list)
	out.Set("meta", pageMeta(page, perPage, total))

	return out, nil, nil
}

// boundFence is the geofence the path names, of whichever organization.
func boundFence(r *web.Request) (*access.Bound, *Fence, error) {
	bound := access.In(r.Context()).BoundAt("geofence")
	found, err := db.Select[Fence](r.Context(), `select `+fenceColumns+` from public.geofences where id = ?`, bound.ID)
	if err != nil || len(found) == 0 {
		return bound, nil, err
	}

	return bound, &found[0], nil
}

// GeofencePortalShow answers `GET .../geofences/{geofence}`.
func GeofencePortalShow(r *web.Request) *web.Response {
	bound, fence, err := boundFence(r)
	if err != nil {
		return web.Fail(err)
	}
	if refused := portalAllowed(r, bound, authorization.DeviceView); refused != nil {
		return refused
	}
	view, err := View(r.Context(), fence)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(dataOf(view))
}

// portalWrite is GeofenceController::write: managing devices and turning them on.
func portalWrite(r *web.Request, owner *access.Bound) *web.Response {
	if refused := portalAllowed(r, owner, authorization.DeviceManage); refused != nil {
		return refused
	}

	return portalAllowed(r, owner, authorization.DeviceActivate)
}

// portalInputRules are GeofenceController::input's: unlike the integration's, they
// keep each assignment and its policy whole, as sent.
var portalInputRules = [][2]string{
	{"operation_uuid", "required|uuid"},
	{"expected_revision", "sometimes|integer|min:0"},
	{"name", "required|string|max:255"},
	{"geometry", "required|array:type,coordinates"},
	{"geometry.type", "required|in:Polygon"},
	{"geometry.coordinates", "required|array|size:1"},
	{"geometry.coordinates.0", "required|array|min:4|max:257"},
	{"geometry.coordinates.0.*", "required|array|size:2"},
	{"geometry.coordinates.0.*.0", "required|numeric|between:-180,180"},
	{"geometry.coordinates.0.*.1", "required|numeric|between:-75,75"},
	{"assignments", "required|array|min:1|max:100"},
	{"assignments.*", "required|array:device_uuid,policy"},
	{"assignments.*.device_uuid", "required|uuid|distinct"},
	{"assignments.*.policy", "required|array:outside_for_seconds,max_gap_seconds,minimum_samples,uncertainty_metres"},
	{"assignments.*.policy.outside_for_seconds", "required|integer|between:0,86400"},
	{"assignments.*.policy.max_gap_seconds", "required|integer|between:1,86400"},
	{"assignments.*.policy.minimum_samples", "required|integer|between:1,1000"},
	{"assignments.*.policy.uncertainty_metres", "required|numeric|between:0,100000"},
}

// readPortalInput validates the request's geofence, as GeofenceController::input does.
func readPortalInput(r *web.Request, revision int64) (Input, *web.Response) {
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, portalInputRules); invalid.Any() {
		return Input{}, invalid.Response()
	}
	in := InputOf(fields, revision)
	// validated() keeps each assignment as it was sent: its fields and its policy's in
	// the order they came.
	sent, _ := fields.Get("assignments")
	assignments, _ := php.ObjectOf(sent)
	for i, key := range assignments.Keys {
		one, _ := php.ObjectOf(assignments.Values[key])
		given, _ := one.Get("policy")
		policy, _ := php.ObjectOf(given)
		kept := php.NewObject()
		for _, field := range policy.Keys {
			kept.Set(field, number(policy.Values[field]))
		}
		in.Assignments[i].Policy = kept
		in.Assignments[i].Keys = append([]string(nil), one.Keys...)
	}

	return in, nil
}

// portalSaved answers a geofence saved and its activation asked for, by the person.
func portalSaved(r *web.Request, fence *Fence, in Input) *web.Response {
	ctx := r.Context()
	actor := access.In(ctx).User.ID
	result, err := SaveAndActivate(ctx, portalOrganization(r), fence, in, &actor, nil)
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

// GeofencePortalStore answers `POST .../geofences`: a geofence saved and turned on.
func GeofencePortalStore(r *web.Request) *web.Response {
	if refused := portalWrite(r, nil); refused != nil {
		return refused
	}
	in, refused := readPortalInput(r, 0)
	if refused != nil {
		return refused
	}

	return portalSaved(r, nil, in)
}

// GeofencePortalUpdate answers `PUT .../geofences/{geofence}`.
func GeofencePortalUpdate(r *web.Request) *web.Response {
	bound, fence, err := boundFence(r)
	if err != nil {
		return web.Fail(err)
	}
	if refused := portalWrite(r, bound); refused != nil {
		return refused
	}
	in, refused := readPortalInput(r, fence.Revision)
	if refused != nil {
		return refused
	}

	return portalSaved(r, fence, in)
}

// portalBatch is the path's activation, when it is the path geofence's in this
// organization.
func portalBatch(r *web.Request, fence *access.Bound) (*Batch, *web.Response) {
	ctx := r.Context()
	in := access.In(ctx)
	bound := in.BoundAt("batch")
	row, err := batchWhere(ctx, `id = ?`, bound.ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if row == nil || row.OrganizationID != in.OrganizationID || row.GeofenceID != fence.ID {
		return nil, api.Message(http.StatusNotFound, "")
	}

	return &Batch{row: row}, nil
}

// GeofencePortalActivation answers `GET .../geofences/{geofence}/activations/{batch}`.
func GeofencePortalActivation(r *web.Request) *web.Response {
	bound := access.In(r.Context()).BoundAt("geofence")
	if refused := portalAllowed(r, bound, authorization.DeviceView); refused != nil {
		return refused
	}
	batch, refused := portalBatch(r, bound)
	if refused != nil {
		return refused
	}
	view, err := batch.View(r.Context())
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(dataOf(view))
}

// GeofencePortalRetry answers `POST .../activations/{batch}/items/{item}/retry`.
func GeofencePortalRetry(r *web.Request) *web.Response {
	bound := access.In(r.Context()).BoundAt("geofence")
	if refused := portalWrite(r, bound); refused != nil {
		return refused
	}
	batch, refused := portalBatch(r, bound)
	if refused != nil {
		return refused
	}
	item, err := strconv.ParseInt(r.PathValue("item"), 10, 64)
	if err != nil {
		return api.Message(http.StatusNotFound, "Not found.")
	}
	view, err := batch.Retry(r.Context(), item)
	if refused := input.AnswerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(dataOf(view))
}

// GeofencePortalEvents answers `GET .../geofences/{geofence}/events`: what the geofence
// saw, newest first, each event's snapshot as it was kept, 25 a page.
func GeofencePortalEvents(r *web.Request) *web.Response {
	ctx := r.Context()
	bound := access.In(ctx).BoundAt("geofence")
	if refused := portalAllowed(r, bound, authorization.DeviceView); refused != nil {
		return refused
	}
	fields := queryFields(r, "page", "per_page")
	if invalid := rules.Validate(fields, [][2]string{{"page", "sometimes|integer|min:1"}, {"per_page", "sometimes|integer|min:1|max:100"}}); invalid.Any() {
		return invalid.Response()
	}
	perPage := 25
	if value, sent := fields.Get("per_page"); sent {
		perPage = int(rules.Whole(value))
	}
	page := api.PageNumber(r)
	in := access.In(ctx)
	total, err := db.SelectOne[int64](ctx, `select count(*) from public.geofence_events where organization_id = ? and geofence_id = ?`, in.OrganizationID, bound.ID)
	if err != nil {
		return web.Fail(err)
	}
	snapshots, err := db.Select[string](ctx, `select snapshot::text from public.geofence_events where organization_id = ? and geofence_id = ?
		order by occurred_at desc, id desc limit ? offset ?`, in.OrganizationID, bound.ID, perPage, (page-1)*perPage)
	if err != nil {
		return web.Fail(err)
	}
	list := php.List{}
	for _, snapshot := range snapshots {
		decoded, ok := php.Decode([]byte(snapshot))
		if !ok {
			return web.Fail(errBrokenSnapshot)
		}
		list = append(list, decoded)
	}
	out := dataOf(list)
	out.Set("meta", pageMeta(page, perPage, total))

	return runtime.JSON(out)
}

var errBrokenSnapshot = jsonError("a geofence event's snapshot is not JSON")

type jsonError string

func (e jsonError) Error() string { return string(e) }

// LocationBindingIndex answers `GET .../location-bindings`: every device's location
// binding, as they were made.
func LocationBindingIndex(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := portalAllowed(r, nil, authorization.DeviceView); refused != nil {
		return refused
	}
	organization := portalOrganization(r)
	bindings, err := db.Select[bindingRow](ctx, `select `+bindingColumns+` from public.device_location_bindings b join public.devices d on d.id = b.device_id
		where b.organization_id = ? order by b.id`, organization.ID)
	if err != nil {
		return web.Fail(err)
	}
	list := php.List{}
	for _, binding := range bindings {
		list = append(list, binding.portalView(organization.UUID))
	}

	return runtime.JSON(dataOf(list))
}

// portalView is LocationBindingController::view: the binding with its device's name.
func (b bindingRow) portalView(organization string) *php.Object {
	view := b.view(organization)
	named := php.NewObject()
	for _, key := range view.Keys {
		if key == "pairing" {
			named.Set("device_name", b.DeviceName)
		}
		named.Set(key, view.Values[key])
	}

	return named
}

// bindingRules are LocationBindingController::update's.
var bindingRules = [][2]string{
	{"revision", "sometimes|integer|min:0"},
	{"configuration_uuid", "required|uuid"},
	{"latitude_parameter_uuid", "required|uuid"},
	{"longitude_parameter_uuid", "required|uuid|different:latitude_parameter_uuid"},
	{"accuracy_parameter_uuid", "nullable|uuid|different:latitude_parameter_uuid|different:longitude_parameter_uuid"},
	{"max_age_seconds", "required|integer|between:1,86400"},
	{"max_future_skew_seconds", "required|integer|between:0,300"},
	{"allow_unknown_accuracy", "required|boolean"},
}

// LocationBindingUpdate answers `PUT .../location-bindings/{device}`: which parameters
// of the device's applied profile carry its location, saved over the revision the
// person read.
func LocationBindingUpdate(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(ctx, authorization.DeviceManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, bindingRules); invalid.Any() {
		return invalid.Response()
	}
	text := func(name string) *string {
		value, sent := fields.Get(name)
		if !sent || value == nil {
			return nil
		}
		written := rules.String(value)

		return &written
	}
	configurationUUID := *text("configuration_uuid")
	device, err := db.SelectOne[struct {
		AppliedConfiguration     *string `db:"applied_configuration_uuid"`
		LastAppliedConfiguration *string `db:"last_applied_configuration_uuid"`
		AppliedGeneration        *int64  `db:"applied_generation"`
		DeploymentGeneration     int64   `db:"deployment_generation"`
	}](ctx, `select applied_configuration_uuid::text as applied_configuration_uuid, last_applied_configuration_uuid::text as last_applied_configuration_uuid,
		applied_generation, deployment_generation from public.devices where id = ?`, in.Device.ID)
	if err != nil {
		return web.Fail(err)
	}
	configurations, err := db.Select[struct {
		UUID       string `db:"uuid"`
		Definition string `db:"definition"`
	}](ctx, `select uuid::text as uuid, definition::text as definition from public.device_configurations where device_id = ? and uuid = ? limit 1`, in.Device.ID, configurationUUID)
	if err != nil {
		return web.Fail(err)
	}
	if len(configurations) == 0 {
		return api.Message(http.StatusNotFound, "No query results for model [App\\Domain\\Devices\\Models\\DeviceConfiguration].")
	}
	configuration := configurations[0]
	if !sameText(device.AppliedConfiguration, &configuration.UUID) && !sameText(device.LastAppliedConfiguration, &configuration.UUID) {
		return api.Message(http.StatusUnprocessableEntity, "Use the current applied device configuration.")
	}
	var definition struct {
		Canonical string `json:"profile_canonical_json"`
	}
	if err := json.Unmarshal([]byte(configuration.Definition), &definition); err != nil {
		return web.Fail(err)
	}
	var profile struct {
		Parameters []struct {
			UUID any `json:"uuid"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal([]byte(definition.Canonical), &profile); err != nil {
		return web.Fail(err)
	}
	known := map[string]bool{}
	for _, parameter := range profile.Parameters {
		if uuid, isText := parameter.UUID.(string); isText {
			known[uuid] = true
		}
	}
	accuracy := text("accuracy_parameter_uuid")
	for _, selected := range []*string{text("latitude_parameter_uuid"), text("longitude_parameter_uuid"), accuracy} {
		// array_filter drops an empty one.
		if selected != nil && *selected != "" && *selected != "0" && !known[*selected] {
			return api.Message(http.StatusUnprocessableEntity, "Every location parameter must belong to the applied profile.")
		}
	}
	generation := device.DeploymentGeneration
	if device.AppliedGeneration != nil {
		generation = *device.AppliedGeneration
	}
	generation = max(1, generation)
	var revision int64
	if value, sent := fields.Get("revision"); sent {
		revision = rules.Whole(value)
	}
	maxAge, _ := fields.Get("max_age_seconds")
	skew, _ := fields.Get("max_future_skew_seconds")
	unknown, _ := fields.Get("allow_unknown_accuracy")
	organization := portalOrganization(r)
	var saved *bindingRow
	err = db.Transaction(ctx, func(ctx context.Context) error {
		existing, err := db.Select[struct {
			ID       int64  `db:"id"`
			UUID     string `db:"uuid"`
			Revision int64  `db:"revision"`
		}](ctx, `select id, uuid::text as uuid, revision from public.device_location_bindings where organization_id = ? and device_id = ? limit 1 for update`,
			organization.ID, in.Device.ID)
		if err != nil {
			return err
		}
		var current int64
		if len(existing) > 0 {
			current = existing[0].Revision
		}
		if current != revision {
			return refuse(api.Message(http.StatusConflict, "The location binding changed. Reload before saving."))
		}
		at := now(ctx)
		values := []any{configurationUUID, generation, *text("latitude_parameter_uuid"), *text("longitude_parameter_uuid"), accuracy,
			rules.Whole(maxAge), rules.Whole(skew), input.Bool(unknown), current + 1, in.User.ID}
		var uuid string
		if len(existing) > 0 {
			uuid = existing[0].UUID
			_, err = db.Exec(ctx, `update public.device_location_bindings set configuration_uuid = ?, generation = ?, latitude_parameter_uuid = ?, longitude_parameter_uuid = ?,
				accuracy_parameter_uuid = ?, max_age_seconds = ?, max_future_skew_seconds = ?, allow_unknown_accuracy = ?, revision = ?, updated_by = ?, updated_at = ?
				where id = ?`, append(values, stored(at), existing[0].ID)...)
		} else {
			uuid, err = db.SelectOne[string](ctx, `insert into public.device_location_bindings (configuration_uuid, generation, latitude_parameter_uuid, longitude_parameter_uuid,
				accuracy_parameter_uuid, max_age_seconds, max_future_skew_seconds, allow_unknown_accuracy, revision, updated_by, organization_id, device_id, uuid, created_at, updated_at)
				values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, gen_random_uuid(), ?, ?) returning uuid::text`,
				append(values, organization.ID, in.Device.ID, stored(at), stored(at))...)
		}
		if err != nil {
			return err
		}
		organizationID, actor := organization.ID, in.User.ID
		if err := audit.Record(ctx, audit.Entry{Action: "location_binding.saved", Organization: &organizationID, Actor: &actor, SubjectUUID: uuid,
			Details: map[string]any{"revision": current + 1}}); err != nil {
			return err
		}
		rows, err := db.Select[bindingRow](ctx, `select `+bindingColumns+` from public.device_location_bindings b join public.devices d on d.id = b.device_id where b.uuid = ?`, uuid)
		if err != nil {
			return err
		}
		saved = &rows[0]

		return nil
	})
	if refused := input.AnswerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(dataOf(saved.portalView(organization.UUID)))
}

// LocationMapPortal answers `POST .../location-map/query`: where the organization's
// devices are, as the integration's map does for a grant.
func LocationMapPortal(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := portalAllowed(r, nil, authorization.DeviceView); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, MapRules); invalid.Any() {
		return invalid.Response()
	}
	listed, _ := fields.Get("device_uuids")
	uuids, _ := php.ObjectOf(listed)
	requested := []string{}
	for _, key := range uuids.Keys {
		requested = append(requested, rules.String(uuids.Values[key]))
	}
	organization := portalOrganization(r)
	counted, err := db.SelectOne[int64](ctx, `select count(*) from public.devices where organization_id = ? and uuid = any(?::uuid[])`,
		organization.ID, textArray(requested))
	if err != nil {
		return web.Fail(err)
	}
	if counted != int64(len(requested)) {
		return api.Message(http.StatusNotFound, "")
	}
	window, _ := fields.Get("trail_window")
	trails, _ := fields.Get("include_trails")
	var geofence *string
	if named, sent := fields.Get("geofence_uuid"); sent && named != nil {
		uuid := rules.String(named)
		geofence = &uuid
	}
	data, refused, err := Map(ctx, organization, requested, rules.String(window), trails, geofence)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}

	return runtime.JSON(dataOf(data))
}

// textArray is a PostgreSQL text array literal of UUIDs.
func textArray(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = `"` + value + `"`
	}

	return "{" + strings.Join(quoted, ",") + "}"
}
