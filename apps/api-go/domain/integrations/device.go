package integrations

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authorization"
	"app/domain/devices"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// readDevice is the device row a read answers from.
type readDevice struct {
	ID                           int64
	UUID                         string
	Code                         string
	Name                         string
	Lifecycle                    string
	Presence                     string
	LastSeenAt                   *time.Time
	RuntimeSeenAt                *time.Time
	SiteID                       *int64
	EntityID                     *int64
	AppliedConfigurationUUID     *string
	LastAppliedConfigurationUUID *string
}

const readColumns = `select d.id, d.uuid::text as uuid, d.code, d.name, d.lifecycle, d.presence, d.last_seen_at, d.runtime_seen_at,
	d.site_id, d.entity_id, d.applied_configuration_uuid::text as applied_configuration_uuid, d.last_applied_configuration_uuid::text as last_applied_configuration_uuid`

// Device answers `GET /integration/v1/organizations/{organization}/devices/{uuid}`:
// ReadController::device. A granted device with its profile, site and parameters (spec
// 030, FR-014); where it is, for an application that also reads the hierarchy (spec 009,
// FR-026); and, read with a person's token, what that person could command on it now
// (ADR-033, spec 040 FR-029).
func Device(r *web.Request) *web.Response {
	ctx := r.Context()
	application, abilities := Asking(ctx)
	granted, args := grant(application)
	found, err := db.Select[readDevice](ctx, readColumns+` from public.devices d where `+granted+` and d.uuid = ? limit 1`, append(args, r.PathValue("uuid"))...)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"].")
	}
	device := found[0]

	view := php.NewObject()
	view.Set("uuid", device.UUID)
	view.Set("code", device.Code)
	view.Set("name", device.Name)
	view.Set("lifecycle", device.Lifecycle)
	view.Set("last_seen_at", stamp(device.LastSeenAt))
	presence := device.Presence
	if presence == "online" && (device.RuntimeSeenAt == nil || device.RuntimeSeenAt.Before(date.Now(ctx).Add(-20*time.Second))) {
		presence = "unknown"
	}
	view.Set("presence", presence)

	configuration, err := configurationOf(ctx, device)
	if err != nil {
		return web.Fail(err)
	}
	view.Set("profile", nil)
	if configuration != nil && configuration.ProfileUUID != nil {
		profile := php.NewObject()
		profile.Set("uuid", *configuration.ProfileUUID)
		profile.Set("name", *configuration.ProfileName)
		profile.Set("revision", php.Int(*configuration.Revision))
		view.Set("profile", profile)
	}
	site, err := siteOf(ctx, device.SiteID)
	if err != nil {
		return web.Fail(err)
	}
	view.Set("site", site)
	parameters := php.List{}
	if configuration != nil {
		for _, value := range listOf(configuration.Profile) {
			parameter, _ := php.ObjectOf(value)
			if parameter == nil {
				continue
			}
			parameters = append(parameters, parameterView(parameter))
		}
	}
	view.Set("parameters", parameters)

	if slices.Contains(abilities, "entities:read") {
		entity, points, err := placeOf(ctx, device)
		if err != nil {
			return web.Fail(err)
		}
		view.Set("entity", entity)
		view.Set("points", points)
	}
	if acting := partnerOf(ctx); acting != nil {
		commandable, err := devices.CommandableFor(ctx, device.ID, acting.in.Can(authorization.DeviceCommand))
		if err != nil {
			return web.Fail(err)
		}
		view.Set("commandable_parameters", commandable)
	}

	answer := php.NewObject()
	answer.Set("data", view)

	return runtime.JSON(answer)
}

// readConfiguration is a configuration's profile and where it came from.
type readConfiguration struct {
	Profile     *string
	CreatedAt   int64
	Revision    *int64
	ProfileUUID *string
	ProfileName *string
}

// configurationOf is the device's applied configuration, else the last one it applied.
func configurationOf(ctx context.Context, device readDevice) (*readConfiguration, error) {
	for _, uuid := range []*string{device.AppliedConfigurationUUID, device.LastAppliedConfigurationUUID} {
		if uuid == nil {
			continue
		}
		found, err := db.Select[readConfiguration](ctx, `select c.definition->>'profile_canonical_json' as profile,
			coalesce(extract(epoch from c.created_at), 0)::bigint as created_at, artifact.revision,
			profile.uuid::text as profile_uuid, profile.name as profile_name
			from public.device_configurations c
			left join public.device_profile_artifacts artifact on artifact.id = c.device_profile_artifact_id
			left join public.device_profiles profile on profile.id = artifact.device_profile_id and profile.deleted_at is null
			where c.uuid = ? limit 1`, *uuid)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			return &found[0], nil
		}
	}

	return nil, nil
}

// siteOf is DeviceView::site: the device's site, if it is one still in use.
func siteOf(ctx context.Context, id *int64) (php.Value, error) {
	if id == nil {
		return nil, nil
	}
	found, err := db.Select[struct {
		UUID     string
		Name     string
		Timezone *string
	}](ctx, `select uuid::text as uuid, name, timezone from public.entities
		where id = ? and archived_at is null and entity_type_id in (select id from public.entity_types where key = 'site') limit 1`, *id)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	site := php.NewObject()
	site.Set("uuid", found[0].UUID)
	site.Set("name", found[0].Name)
	site.Set("timezone", text(found[0].Timezone))

	return site, nil
}

// listOf is the `parameters` of a profile stored as JSON text.
func listOf(profile *string) php.List {
	if profile == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*profile))
	parameters, _ := php.ObjectOf(lookup(value, "parameters"))
	if parameters == nil {
		return nil
	}
	list := php.List{}
	for _, key := range parameters.Keys {
		list = append(list, parameters.Values[key])
	}

	return list
}

// lookup is `$value[$key] ?? null` of decoded JSON.
func lookup(value php.Value, key string) php.Value {
	object, _ := php.ObjectOf(value)
	if object == nil {
		return nil
	}
	found, _ := object.Get(key)

	return found
}

// parameterView is one parameter as the read names it (research R9): its label for a
// name and its display precision for decimals.
func parameterView(parameter *php.Object) *php.Object {
	view := php.NewObject()
	uuid, _ := parameter.Get("uuid")
	key, _ := parameter.Get("key")
	view.Set("uuid", uuid)
	view.Set("key", key)
	name := lookup(parameter, "label")
	if name == nil {
		name = key
	}
	view.Set("name", name)
	view.Set("unit", lookup(parameter, "unit"))
	view.Set("data_type", lookup(parameter, "data_type"))
	view.Set("decimals", nil)
	if precision := lookup(lookup(parameter, "display"), "precision"); precision != nil {
		view.Set("decimals", php.Int(rules.Whole(precision)))
	}
	view.Set("accepts_command", rules.Truthy(lookup(parameter, "accepts_command")))
	view.Set("reports_state", rules.Truthy(lookup(parameter, "reports_state")))

	return view
}

// placeOf is ReadController::place: the device's anchor, and the points its parameters
// make at the entities it is placed on, each with its path. Points whose name is taken
// at their entity are left out, as they have no path of their own.
func placeOf(ctx context.Context, device readDevice) (php.Value, php.List, error) {
	var entity php.Value
	if device.EntityID != nil {
		found, err := db.Select[struct{ UUID, Path string }](ctx, `select uuid::text as uuid, path from public.entities where id = ? limit 1`, *device.EntityID)
		if err != nil {
			return nil, nil, err
		}
		if len(found) > 0 {
			anchor := php.NewObject()
			anchor.Set("uuid", found[0].UUID)
			anchor.Set("path", found[0].Path)
			entity = anchor
		}
	}
	at, err := db.Select[int64](ctx, `select entity_id from (
			select entity_id, 0 as source, id from public.entity_placements where device_id = ? and ended_at is null
			union all
			select entity_id, 1 as source, id from public.parameter_placements where device_id = ? and ended_at is null
		) placed order by source, id`, device.ID, device.ID)
	if err != nil {
		return nil, nil, err
	}
	entities := []int64{}
	for _, id := range at {
		if !slices.Contains(entities, id) {
			entities = append(entities, id)
		}
	}
	points, err := pointsAt(ctx, entities)
	if err != nil {
		return nil, nil, err
	}
	paths := map[int64]string{}
	if len(entities) > 0 {
		rows, err := db.Select[struct {
			ID   int64
			Path string
		}](ctx, `select id, path from public.entities where id in (`+marks(len(entities))+`)`, anyOf(entities)...)
		if err != nil {
			return nil, nil, err
		}
		for _, row := range rows {
			paths[row.ID] = row.Path
		}
	}
	type placed struct {
		parameter php.Value
		name      string
		path      string
	}
	mine := []placed{}
	for _, point := range points {
		if point.device == device.ID && point.state == "placed" {
			mine = append(mine, placed{point.parameter, point.name, paths[point.entity] + "/" + point.name})
		}
	}
	sort.SliceStable(mine, func(i, j int) bool { return mine[i].path < mine[j].path })
	list := php.List{}
	for _, point := range mine {
		entry := php.NewObject()
		entry.Set("parameter_uuid", rules.String(point.parameter))
		entry.Set("leaf_name", point.name)
		entry.Set("path", point.path)
		list = append(list, entry)
	}

	return entity, list, nil
}

// point is one point at an entity, as EntityPoints::at finds it.
type point struct {
	entity    int64
	device    int64
	parameter php.Value
	name      string
	state     string
	// via is `placement` or `parameter_placement`; key, label and unit are the
	// parameter's as DeviceParameters::of gives them (its placement's key when the
	// configuration no longer has it).
	via        string
	key, label string
	unit       php.Value
}

// pointsAt is EntityPoints::at: every point at the entities, through a device's
// placement or a parameter placement. Among points with one name at one entity
// (ignoring case), the one there first keeps it and a later one is `name_clash`, as is
// a point named like a child entity; a parameter placement whose parameter the device's
// profile no longer has is `not_in_configuration`.
func pointsAt(ctx context.Context, entities []int64) ([]point, error) {
	if len(entities) == 0 {
		return nil, nil
	}
	type placementRow struct {
		ID         int64
		DeviceID   int64
		EntityID   int64
		LeafNames  *string
		StartedAt  int64
		ParamUUID  *string `db:"parameter_uuid"`
		ParamKey   *string `db:"parameter_key"`
		LeafName   *string
		Parameters bool
	}
	in := marks(len(entities))
	placements, err := db.Select[placementRow](ctx, `select id, device_id, entity_id, leaf_names::text as leaf_names,
			coalesce(extract(epoch from started_at), 0)::bigint as started_at, null as parameter_uuid, null as parameter_key, null as leaf_name, false as parameters
			from public.entity_placements where entity_id in (`+in+`) and ended_at is null
		union all
		select id, device_id, entity_id, null, coalesce(extract(epoch from started_at), 0)::bigint, parameter_uuid::text, parameter_key, leaf_name, true
			from public.parameter_placements where entity_id in (`+in+`) and ended_at is null`, append(anyOf(entities), anyOf(entities)...)...)
	if err != nil {
		return nil, err
	}

	// Each device's parameters, from its applied configuration or the last it applied.
	deviceIDs := []int64{}
	placedDevices := []int64{}
	for _, row := range placements {
		if !slices.Contains(deviceIDs, row.DeviceID) {
			deviceIDs = append(deviceIDs, row.DeviceID)
		}
		if !row.Parameters && !slices.Contains(placedDevices, row.DeviceID) {
			placedDevices = append(placedDevices, row.DeviceID)
		}
	}
	type known struct {
		parameters *php.Object // by UUID, in the profile's order
		since      int64
	}
	byDevice := map[int64]known{}
	if len(deviceIDs) > 0 {
		rows, err := db.Select[readDevice](ctx, readColumns+` from public.devices d where d.id in (`+marks(len(deviceIDs))+`)`, anyOf(deviceIDs)...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			configuration, err := configurationOf(ctx, row)
			if err != nil {
				return nil, err
			}
			parameters := php.NewObject()
			entry := known{parameters: parameters}
			if configuration != nil {
				entry.since = configuration.CreatedAt
				// DeviceParameters::of: those with a UUID and a key, by UUID.
				for _, value := range listOf(configuration.Profile) {
					parameter, _ := php.ObjectOf(value)
					uuid, key := lookup(parameter, "uuid"), lookup(parameter, "key")
					if parameter == nil || uuid == nil || key == nil {
						continue
					}
					parameters.Set(rules.String(uuid), parameter)
				}
			}
			byDevice[row.ID] = entry
		}
	}
	// Parameters placed on their own anywhere leave their device's placement.
	elsewhere := map[string]bool{}
	if len(placedDevices) > 0 {
		rows, err := db.Select[struct {
			DeviceID      int64
			ParameterUUID string
		}](ctx, `select device_id, parameter_uuid::text as parameter_uuid from public.parameter_placements
			where device_id in (`+marks(len(placedDevices))+`) and ended_at is null`, anyOf(placedDevices)...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			elsewhere[strconv.FormatInt(row.DeviceID, 10)+"|"+row.ParameterUUID] = true
		}
	}

	type candidate struct {
		point
		missing bool
		order   [3]int64
	}
	candidates := []candidate{}
	for _, row := range placements {
		if row.Parameters {
			continue
		}
		device := byDevice[row.DeviceID]
		// A placement's names date from when it started or, if later, from the
		// configuration that defines them.
		since := max(row.StartedAt, device.since)
		var leafNames *php.Object
		if row.LeafNames != nil {
			decoded, _ := php.Decode([]byte(*row.LeafNames))
			leafNames, _ = php.ObjectOf(decoded)
		}
		for _, uuid := range device.parameters.Keys {
			if elsewhere[strconv.FormatInt(row.DeviceID, 10)+"|"+uuid] {
				continue
			}
			parameter, _ := php.ObjectOf(device.parameters.Values[uuid])
			name := rules.String(lookup(parameter, "key"))
			if leafNames != nil {
				if named, _ := leafNames.Get(uuid); named != nil {
					name = rules.String(named)
				}
			}
			key, label, unit := parameterDetail(parameter)
			candidates = append(candidates, candidate{point: point{entity: row.EntityID, device: row.DeviceID, parameter: uuid, name: name,
				via: "placement", key: key, label: label, unit: unit}, order: [3]int64{since, row.ID, 0}})
		}
	}
	for _, row := range placements {
		if !row.Parameters {
			continue
		}
		uuid := ""
		if row.ParamUUID != nil {
			uuid = *row.ParamUUID
		}
		known, has := byDevice[row.DeviceID].parameters.Get(uuid)
		name := ""
		if row.LeafName != nil {
			name = *row.LeafName
		}
		placed := point{entity: row.EntityID, device: row.DeviceID, parameter: uuid, name: name, via: "parameter_placement"}
		if has {
			parameter, _ := php.ObjectOf(known)
			placed.key, placed.label, placed.unit = parameterDetail(parameter)
		} else if row.ParamKey != nil {
			placed.key, placed.label = *row.ParamKey, *row.ParamKey
		}
		candidates = append(candidates, candidate{point: placed, missing: !has, order: [3]int64{row.StartedAt, row.ID, 1}})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i].order, candidates[j].order
		for k := range a {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}

		return false
	})

	// The names in use: active children's path names, then each point placed.
	children, err := db.Select[struct {
		ParentID int64
		PathName string
	}](ctx, `select parent_id, path_name from public.entities where parent_id in (`+in+`) and archived_at is null`, anyOf(entities)...)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, child := range children {
		taken[strconv.FormatInt(child.ParentID, 10)+"|"+asciiLower(child.PathName)] = true
	}
	points := make([]point, 0, len(candidates))
	for _, candidate := range candidates {
		key := strconv.FormatInt(candidate.entity, 10) + "|" + asciiLower(candidate.name)
		switch {
		case candidate.missing:
			candidate.state = "not_in_configuration"
		case taken[key]:
			candidate.state = "name_clash"
		default:
			candidate.state = "placed"
			taken[key] = true
		}
		points = append(points, candidate.point)
	}

	return points, nil
}

// parameterDetail is a profile parameter's key, label (its key when it has none) and
// unit, as DeviceParameters::of reads them.
func parameterDetail(parameter *php.Object) (string, string, php.Value) {
	key := rules.String(lookup(parameter, "key"))
	label := key
	if named := lookup(parameter, "label"); named != nil {
		label = rules.String(named)
	}

	return key, label, lookup(parameter, "unit")
}

// asciiLower is PHP's strtolower: ASCII letters only.
func asciiLower(text string) string {
	lower := []byte(text)
	for i, c := range lower {
		if c >= 'A' && c <= 'Z' {
			lower[i] = c + ('a' - 'A')
		}
	}

	return string(lower)
}

// marks is n placeholders.
func marks(n int) string {
	if n == 0 {
		return ""
	}
	marks := make([]byte, 0, 3*n)
	for i := range n {
		if i > 0 {
			marks = append(marks, ", "...)
		}
		marks = append(marks, '?')
	}

	return string(marks)
}

// anyOf is the ids as query arguments.
func anyOf(ids []int64) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}

	return args
}
