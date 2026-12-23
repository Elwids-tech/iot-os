package devices

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// One parameter placed at an entity on its own, apart from its device (spec 009,
// PointController and ParameterPlacements).

// PlacePoint answers PUT .../devices/{device}/parameters/{parameter}/placement: the
// parameter placed at the entity under a leaf name (its key by default). 200 whether or
// not it moved.
func PlacePoint(r *web.Request) *web.Response {
	if refused := placementAllowed(r, deviceEntityManage); refused != nil {
		return refused
	}
	ctx := r.Context()
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"entity_uuid", "required|uuid"}, {"leaf_name", "sometimes|nullable|string|max:64"}}); invalid.Any() {
		return invalid.Response()
	}
	in := access.In(ctx)
	entity, err := db.Select[struct {
		ID             int64
		Name           string
		Path           string
		Archived       bool
		AcceptsDevices bool
		TypeName       string
	}](ctx, `select e.id, e.name, e.path, e.archived_at is not null as archived, t.accepts_devices, t.name as type_name
		from public.entities e join public.entity_types t on t.id = e.entity_type_id
		where e.organization_id = ? and e.uuid = ?::uuid limit 1`, in.OrganizationID, rules.String(fields.Values["entity_uuid"]))
	if err != nil {
		return web.Fail(err)
	}
	if len(entity) == 0 {
		return api.Refused("entity_uuid", "Choose a place in this organization.")
	}
	place := entity[0]
	uuid := r.PathValue("parameter")
	var placement int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		device, deviceUUID, deviceName, err := lockedPlacementDevice(ctx)
		if err != nil {
			return err
		}
		if err := lockEntityTree(ctx, device.OrganizationID); err != nil {
			return err
		}
		switch {
		case place.Archived:
			return &placementRefusal{"entity_uuid", place.Name + " is archived."}
		case !place.AcceptsDevices:
			return &placementRefusal{"entity_uuid", "Parameters cannot be placed on a " + place.TypeName + "."}
		case device.Lifecycle == "archived":
			return &placementRefusal{"entity_uuid", "Archived devices are read-only."}
		}
		parameters, err := deviceParameterKeys(ctx, device.ID)
		if err != nil {
			return err
		}
		key, known := "", false
		for _, parameter := range parameters {
			if parameter[0] == uuid {
				key, known = parameter[1], true
			}
		}
		if !known {
			return &placementRefusal{"parameter", "This parameter is not in the device's current configuration."}
		}
		leaf := key
		if sent, given := fields.Get("leaf_name"); given && sent != nil && rules.String(sent) != "" {
			leaf = rules.String(sent)
		}
		if !pathNamePattern.MatchString(leaf) {
			return &placementRefusal{"leaf_name", pathNameRule}
		}
		current, err := db.Select[struct {
			ID       int64
			EntityID int64
			LeafName string
		}](ctx, `select id, entity_id, leaf_name from public.parameter_placements where device_id = ? and parameter_uuid = ?::uuid and ended_at is null
			order by id limit 1 for update`, device.ID, uuid)
		if err != nil {
			return err
		}
		if len(current) > 0 && current[0].EntityID == place.ID && current[0].LeafName == leaf {
			placement = current[0].ID

			return nil
		}
		taken, err := pointNamesAt(ctx, place.ID, device.ID, uuid)
		if err != nil {
			return err
		}
		if taken[asciiLowerText(leaf)] {
			return &placementRefusal{"leaf_name", leaf + " is already used at " + place.Path + ". Choose another leaf name."}
		}
		stamp := date.Now(ctx).UTC().Truncate(time.Second)
		if len(current) > 0 {
			if _, err := db.Exec(ctx, `update public.parameter_placements set ended_at = ?, end_reason = 'moved', ended_by = ? where id = ?`,
				stamp, in.User.ID, current[0].ID); err != nil {
				return err
			}
		}
		placement, err = db.SelectOne[int64](ctx, `insert into public.parameter_placements (uuid, organization_id, device_id, parameter_uuid, parameter_key,
				entity_id, leaf_name, started_at, started_by) values (gen_random_uuid(), ?, ?, ?::uuid, ?, ?, ?, ?, ?) returning id`,
			device.OrganizationID, device.ID, uuid, key, place.ID, leaf, stamp, in.User.ID)
		if err != nil {
			return err
		}
		organization := device.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "parameter.placed", Organization: &organization, Actor: &in.User.ID,
			Subject: &audit.Subject{Type: php.Device, ID: device.ID, UUID: deviceUUID, Name: deviceName},
			Details: map[string]any{"parameter": key, "path": place.Path + "/" + leaf}})
	})
	if refused := deviceWriteRefusal(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}
	view, err := parameterPlacementView(ctx, placement)
	if err != nil {
		return web.Fail(err)
	}
	answer := php.NewObject()
	answer.Set("data", view)

	return &web.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: php.Encode(answer)}
}

// UnplacePoint answers DELETE .../devices/{device}/parameters/{parameter}/placement:
// the parameter back with its device's placement (204), placed apart or not.
func UnplacePoint(r *web.Request) *web.Response {
	if refused := placementAllowed(r, deviceEntityManage); refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	uuid := r.PathValue("parameter")
	err := db.Transaction(ctx, func(ctx context.Context) error {
		device, deviceUUID, deviceName, err := lockedPlacementDevice(ctx)
		if err != nil {
			return err
		}
		if err := lockEntityTree(ctx, device.OrganizationID); err != nil {
			return err
		}
		current, err := db.Select[struct {
			ID           int64
			ParameterKey string
			LeafName     string
			Path         *string
		}](ctx, `select p.id, p.parameter_key, p.leaf_name, e.path from public.parameter_placements p left join public.entities e on e.id = p.entity_id
			where p.device_id = ? and p.parameter_uuid::text = ? and p.ended_at is null order by p.id limit 1 for update of p`, device.ID, uuid)
		if err != nil || len(current) == 0 {
			return err
		}
		if _, err := db.Exec(ctx, `update public.parameter_placements set ended_at = ?, end_reason = 'unplaced', ended_by = ? where id = ?`,
			date.Now(ctx).UTC().Truncate(time.Second), in.User.ID, current[0].ID); err != nil {
			return err
		}
		path := ""
		if current[0].Path != nil {
			path = *current[0].Path
		}
		organization := device.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "parameter.unplaced", Organization: &organization, Actor: &in.User.ID,
			Subject: &audit.Subject{Type: php.Device, ID: device.ID, UUID: deviceUUID, Name: deviceName},
			Details: map[string]any{"parameter": current[0].ParameterKey, "path": path + "/" + current[0].LeafName}})
	})
	if err != nil {
		return web.Fail(err)
	}

	return &web.Response{Status: http.StatusNoContent}
}

// parameterPlacementView is a parameter placement as ParameterPlacementResource shows
// it, with its entity's path today.
func parameterPlacementView(ctx context.Context, id int64) (*php.Object, error) {
	row, err := db.Select[struct {
		UUID          string
		ParameterUUID string
		ParameterKey  string
		LeafName      string
		EntityUUID    string
		EntityName    string
		EntityPath    string
		StartedAt     *time.Time
		EndedAt       *time.Time
	}](ctx, `select p.uuid::text as uuid, p.parameter_uuid::text as parameter_uuid, p.parameter_key, p.leaf_name, e.uuid::text as entity_uuid,
			e.name as entity_name, e.path as entity_path, p.started_at, p.ended_at
		from public.parameter_placements p join public.entities e on e.id = p.entity_id where p.id = ?`, id)
	if err != nil || len(row) == 0 {
		return nil, err
	}
	p := row[0]
	entity := php.NewObject()
	entity.Set("uuid", p.EntityUUID)
	entity.Set("name", p.EntityName)
	entity.Set("path", p.EntityPath)
	view := php.NewObject()
	view.Set("uuid", p.UUID)
	view.Set("parameter_uuid", p.ParameterUUID)
	view.Set("parameter_key", p.ParameterKey)
	view.Set("leaf_name", p.LeafName)
	view.Set("path", p.EntityPath+"/"+p.LeafName)
	view.Set("entity", entity)
	view.Set("started_at", iso8601Offset(p.StartedAt))
	view.Set("ended_at", iso8601Offset(p.EndedAt))

	return view, nil
}

// asciiLowerText is PHP's strtolower: ASCII letters only.
func asciiLowerText(text string) string {
	lower := []byte(text)
	for i, c := range lower {
		if c >= 'A' && c <= 'Z' {
			lower[i] = c + ('a' - 'A')
		}
	}

	return string(lower)
}
