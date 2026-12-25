package thresholds

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// maxEffective is how many devices one effective read takes.
const maxEffective = 100

// Where a device's thresholds for a reading come from.
const (
	sourceProfile = "profile"
	sourceDevice  = "device"
)

// Effective is one reading's thresholds as they apply to a device.
type Effective struct {
	ParameterUUID  string  `json:"parameter_uuid"`
	ParameterKey   string  `json:"parameter_key"`
	ParameterLabel string  `json:"parameter_label"`
	SetUUID        string  `json:"set_uuid"`
	Source         string  `json:"source"`
	Kind           string  `json:"kind"`
	Unit           *string `json:"unit"`
	// UnitChanged is set when the device's reading is in another unit than the set was
	// written for: its numbers no longer mean what they did.
	UnitChanged bool            `json:"unit_changed"`
	Definition  json.RawMessage `json:"definition"`
}

// DeviceThresholds is what applies to one device.
type DeviceThresholds struct {
	DeviceUUID string      `json:"device_uuid"`
	Thresholds []Effective `json:"thresholds"`
}

// running is a device with the profile of the configuration it runs, or last ran.
type running struct {
	ID        int64
	UUID      string
	ProfileID *int64
	// Definition is that configuration's profile document.
	Definition *string
}

type applied struct {
	UUID          string
	ParameterUUID string
	ProfileID     int64
	DeviceID      *int64
	Kind          string
	Unit          *string
	Definition    string
}

// EffectiveRead answers GET /v1/organizations/{organization}/thresholds/effective: for
// each device, the thresholds of each reading of its profile, its own override before the
// profile's.
func EffectiveRead(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return refused
	}
	in := access.In(ctx)
	uuids, refused := askedDevices(r)
	if refused != nil {
		return refused
	}
	shown, missing, err := effective(ctx, in.OrganizationID, uuids)
	if err != nil {
		return web.Fail(err)
	}
	if missing != "" {
		return api.Message(404, "No query results for model ["+php.Device+"] "+missing)
	}

	return web.JSON(map[string]any{"data": shown})
}

// askedDevices are the UUIDs of `devices`, comma separated, each once.
func askedDevices(r *web.Request) ([]string, *web.Response) {
	text := ""
	if value, sent := api.Query(r)["devices"]; sent {
		text, _ = rules.From(value).(string)
	}
	uuids := []string{}
	for part := range strings.SplitSeq(text, ",") {
		if uuid := strings.ToLower(strings.TrimSpace(part)); uuid != "" && !slices.Contains(uuids, uuid) {
			uuids = append(uuids, uuid)
		}
	}
	switch {
	case len(uuids) == 0:
		return nil, api.Refused("devices", "The devices field is required.")
	case len(uuids) > maxEffective:
		return nil, api.Refused("devices", "Ask for at most "+strconv.Itoa(maxEffective)+" devices.")
	}
	fields, checks := php.NewObject(), [][2]string{}
	for i, uuid := range uuids {
		name := "device_" + strconv.Itoa(i)
		fields.Set(name, uuid)
		checks = append(checks, [2]string{name, "uuid"})
	}
	if rules.Validate(fields, checks).Any() {
		return nil, api.Refused("devices", "Each device is a UUID.")
	}

	return uuids, nil
}

// Applying is what applies to each of uuids that is a device of the organization.
func Applying(ctx context.Context, organization int64, uuids []string) ([]DeviceThresholds, error) {
	found, err := db.Select[struct{ UUID string }](ctx, `select uuid::text as uuid from public.devices where organization_id = ? and uuid = any(?::uuid[])`, organization, uuids)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	known := make([]string, len(found))
	for i, one := range found {
		known[i] = one.UUID
	}
	shown, _, err := effective(ctx, organization, known)

	return shown, err
}

// effective is what applies to the organization's devices, in the order asked. missing is
// the first UUID that is not a device of the organization.
func effective(ctx context.Context, organization int64, uuids []string) (shown []DeviceThresholds, missing string, err error) {
	found, err := db.Select[running](ctx, `select d.id, d.uuid::text as uuid, a.device_profile_id as profile_id,
			coalesce(c.definition->>'profile_canonical_json', a.definition::text) as definition
		  from public.devices d
		  left join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid) and c.device_id = d.id
		  left join public.device_profile_artifacts a on a.id = c.device_profile_artifact_id
		 where d.organization_id = ? and d.uuid = any(?::uuid[])`, organization, uuids)
	if err != nil {
		return nil, "", err
	}
	byUUID := map[string]running{}
	deviceIDs, profileIDs := []int64{}, []int64{}
	for _, one := range found {
		byUUID[one.UUID] = one
		deviceIDs = append(deviceIDs, one.ID)
		if one.ProfileID != nil && !slices.Contains(profileIDs, *one.ProfileID) {
			profileIDs = append(profileIDs, *one.ProfileID)
		}
	}
	for _, uuid := range uuids {
		if _, known := byUUID[uuid]; !known {
			return nil, uuid, nil
		}
	}
	rows := []applied{}
	if len(profileIDs) > 0 {
		rows, err = db.Select[applied](ctx, `select s.uuid::text as uuid, s.parameter_uuid::text as parameter_uuid, s.device_profile_id as profile_id,
				s.device_id, s.kind, s.unit, s.definition::text as definition
			  from public.threshold_sets s
			  join public.device_profiles p on p.id = s.device_profile_id and p.deleted_at is null
			 where s.organization_id = ? and s.device_profile_id = any(?) and (s.device_id is null or s.device_id = any(?))`,
			organization, profileIDs, deviceIDs)
		if err != nil {
			return nil, "", err
		}
	}
	shown = make([]DeviceThresholds, len(uuids))
	for i, uuid := range uuids {
		shown[i] = DeviceThresholds{DeviceUUID: uuid, Thresholds: thresholdsOf(byUUID[uuid], rows)}
	}

	return shown, "", nil
}

// thresholdsOf are the sets that apply to one device, in its profile's parameter order. A
// set of a reading the configuration no longer has, or that changed to another kind, does
// not apply.
func thresholdsOf(device running, rows []applied) []Effective {
	listed := []Effective{}
	if device.ProfileID == nil || device.Definition == nil {
		return listed
	}
	var definition struct {
		Parameters []struct {
			UUID     string  `json:"uuid"`
			Key      string  `json:"key"`
			Label    string  `json:"label"`
			Kind     string  `json:"kind"`
			DataType string  `json:"data_type"`
			Unit     *string `json:"unit"`
		} `json:"parameters"`
	}
	if json.Unmarshal([]byte(*device.Definition), &definition) != nil {
		return listed
	}
	for _, reading := range definition.Parameters {
		var chosen *applied
		for i := range rows {
			row := &rows[i]
			if row.ProfileID != *device.ProfileID || row.ParameterUUID != strings.ToLower(reading.UUID) ||
				row.DeviceID != nil && *row.DeviceID != device.ID {
				continue
			}
			if chosen == nil || row.DeviceID != nil {
				chosen = row
			}
		}
		if chosen == nil || chosen.Kind != kindOf(reading.Kind, reading.DataType) {
			continue
		}
		source := sourceProfile
		if chosen.DeviceID != nil {
			source = sourceDevice
		}
		listed = append(listed, Effective{
			ParameterUUID: chosen.ParameterUUID, ParameterKey: reading.Key, ParameterLabel: reading.Label, SetUUID: chosen.UUID,
			Source: source, Kind: chosen.Kind, Unit: chosen.Unit, UnitChanged: !sameText(chosen.Unit, reading.Unit),
			Definition: json.RawMessage(chosen.Definition),
		})
	}

	return listed
}
