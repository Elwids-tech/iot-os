package devices

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/administration"
	"app/support/api"
	"app/support/php"
)

// A device as its own page shows it: DeviceView::device($device, detail: true). The
// list's view with, after its place, the parameters placed apart from it, and after
// its attributes what the page needs besides: installations, writing to a building,
// override points, retention, the reporting time zone, the draft and the
// configurations.

// errNoSuchDevice is a device that is gone by the time its view is written.
var errNoSuchDevice = errors.New("devices: no such device")

// deviceDetailJSON writes the device's detail view.
func deviceDetailJSON(ctx context.Context, in *access.Context, id int64) (json.RawMessage, error) {
	found, err := db.Select[row](ctx, `select `+columns+` from public.devices d where d.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, errNoSuchDevice
	}
	shown, err := views(ctx, in, found)
	if err != nil {
		return nil, err
	}
	device, base := found[0], shown[0]
	if behind := base.Candidate; behind != nil && behind.Adapter != nil && behind.Adapter.Serial != nil {
		if behind.Adapter.SourceName, err = adapterSourceName(ctx, behind.Adapter.UUID, *behind.Adapter.Serial); err != nil {
			return nil, err
		}
	}
	hosted := base.Pipe != nil && base.Pipe.Hosted
	encoded, err := json.Marshal(base)
	if err != nil {
		return nil, err
	}
	fields, err := deviceDetailFields(encoded)
	if err != nil {
		return nil, err
	}

	placements, err := deviceDetailParameterPlacements(ctx, device.ID)
	if err != nil {
		return nil, err
	}
	extras, err := deviceDetailExtras(ctx, device, hosted)
	if err != nil {
		return nil, err
	}

	var out bytes.Buffer
	out.WriteByte('{')
	write := func(key string, value json.RawMessage) {
		if out.Len() > 1 {
			out.WriteByte(',')
		}
		name, _ := json.Marshal(key)
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
	}
	for _, field := range fields {
		if field.key == "tags" {
			write("parameter_placements", placements)
		}
		write(field.key, field.value)
	}
	for _, extra := range extras {
		write(extra.key, extra.value)
	}
	out.WriteByte('}')

	return out.Bytes(), nil
}

type deviceDetailField struct {
	key   string
	value json.RawMessage
}

// deviceDetailFields reads a JSON object's fields in their order.
func deviceDetailFields(encoded []byte) ([]deviceDetailField, error) {
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	var fields []deviceDetailField
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, _ := token.(string)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		fields = append(fields, deviceDetailField{key, value})
	}

	return fields, nil
}

// deviceDetailParameterPlacements are the parameters placed apart from the device, each
// with its path (spec 009 US2 AS5).
func deviceDetailParameterPlacements(ctx context.Context, device int64) (json.RawMessage, error) {
	placed, err := db.Select[struct {
		ParameterUUID string `json:"parameter_uuid"`
		Key           string `json:"key"`
		LeafName      string `json:"leaf_name"`
		Path          string `json:"path"`
	}](ctx, `select p.parameter_uuid::text as parameter_uuid, p.parameter_key as key, p.leaf_name, e.path || '/' || p.leaf_name as path
		from public.parameter_placements p join public.entities e on e.id = p.entity_id
		where p.device_id = ? and p.ended_at is null order by p.id`, device)
	if err != nil {
		return nil, err
	}
	if len(placed) == 0 {
		return json.RawMessage(`[]`), nil
	}

	return json.Marshal(placed)
}

// deviceDetailExtras are the fields after the attributes, in their order.
func deviceDetailExtras(ctx context.Context, device row, hosted bool) ([]deviceDetailField, error) {
	var extras []deviceDetailField
	add := func(key string, value any) error {
		encoded, err := json.Marshal(value)
		if err == nil {
			extras = append(extras, deviceDetailField{key, encoded})
		}

		return err
	}
	addRaw := func(key string, value []byte) {
		extras = append(extras, deviceDetailField{key, value})
	}

	// Its installations, newest first; a hosted device's are on another organization's
	// adapter, whose revisions stay there.
	installations, err := db.Select[struct {
		UUID                string     `json:"uuid"`
		ManufacturerSerial  string     `json:"manufacturer_serial"`
		AdapterRevisionUUID *string    `json:"adapter_revision_uuid"`
		StartedAt           time.Time  `json:"-"`
		EndedAt             *time.Time `json:"-"`
		Started             string     `json:"started_at"`
		Ended               *string    `json:"ended_at"`
		OrganizationID      int64      `json:"-"`
	}](ctx, `select uuid::text as uuid, manufacturer_serial, adapter_revision_uuid::text as adapter_revision_uuid, started_at, ended_at,
		'' as started, null::text as ended, organization_id
		from public.device_installations where device_id = ? order by started_at desc limit 20`, device.ID)
	if err != nil {
		return nil, err
	}
	for i := range installations {
		installations[i].Started, installations[i].Ended = api.Stamp(installations[i].StartedAt), api.StampOrNull(installations[i].EndedAt)
		if installations[i].OrganizationID != device.OrganizationID {
			installations[i].AdapterRevisionUUID = nil
		}
	}
	if len(installations) == 0 {
		addRaw("installations", []byte(`[]`))
	} else if err := add("installations", installations); err != nil {
		return nil, err
	}

	// Whether a control can send to a device collected from a building's server, and why not (spec 040).
	writes, err := deviceDetailBuildingWrites(ctx, device)
	if err != nil {
		return nil, err
	}
	if writes == nil {
		addRaw("building_writes", []byte(`null`))
	} else {
		addRaw("building_writes", php.Encode(writes))
	}
	// Its command points that take equipment out of automatic (spec 040 FR-019).
	points := []map[string]any{}
	if writes != nil {
		if adapter, err := adapterOf(ctx, device.ID); err != nil {
			return nil, err
		} else if adapter != nil {
			pointMap, err := appliedPointMap(ctx, adapter.AppliedRevisionUUID, true)
			if err != nil {
				return nil, err
			}
			for _, point := range pointsInOrder(pointMap) {
				points = append(points, map[string]any{"parameter_key": point.key, "automatic": json.RawMessage(php.Encode(point.Automatic))})
			}
		}
	}
	encodedPoints := []byte(`[]`)
	if len(points) > 0 {
		var buffer bytes.Buffer
		buffer.WriteByte('[')
		for i, point := range points {
			if i > 0 {
				buffer.WriteByte(',')
			}
			key, _ := json.Marshal(point["parameter_key"])
			buffer.WriteString(`{"parameter_key":`)
			buffer.Write(key)
			buffer.WriteString(`,"automatic":`)
			buffer.Write(point["automatic"].(json.RawMessage))
			buffer.WriteByte('}')
		}
		buffer.WriteByte(']')
		encodedPoints = buffer.Bytes()
	}
	addRaw("override_points", encodedPoints)

	organization, err := db.SelectOne[struct {
		OverrideDefaultDuration string
		Timezone                *string
	}](ctx, `select override_default_duration, timezone from public.organizations where id = ?`, device.OrganizationID)
	if err != nil {
		return nil, err
	}
	if err := add("override_default_duration", organization.OverrideDefaultDuration); err != nil {
		return nil, err
	}
	retention, err := administration.EffectiveRetentionOf(ctx, device.OrganizationID)
	if err != nil {
		return nil, err
	}
	if err := add("retention", retention); err != nil {
		return nil, err
	}
	zone, err := deviceReportingTimezone(ctx, device.EntityID, device.SiteID, organization.Timezone)
	if err != nil {
		return nil, err
	}
	if err := add("reporting_timezone", zone); err != nil {
		return nil, err
	}

	// The draft, and the profile revision it names.
	stored, err := db.SelectOne[*string](ctx, `select draft::text from public.devices where id = ?`, device.ID)
	if err != nil {
		return nil, err
	}
	var draft php.Value
	if stored != nil {
		draft, _ = php.Decode([]byte(*stored))
	}
	addRaw("draft", php.Encode(draft))
	var artifactUUID string
	if object, isObject := draft.(*php.Object); isObject {
		artifactUUID, _ = object.Values["artifact_uuid"].(string)
	}
	artifact, err := deviceDetailDraftArtifact(ctx, artifactUUID)
	if err != nil {
		return nil, err
	}
	addRaw("draft_artifact", artifact)

	configurations, err := deviceDetailConfigurations(ctx, device.ID, hosted)
	if err != nil {
		return nil, err
	}
	addRaw("configurations", configurations)

	return extras, nil
}

// deviceDetailBuildingWrites is BuildingWrites::forDevice: nil for a device that is not
// collected from a server. The connection is named only inside its own organization.
func deviceDetailBuildingWrites(ctx context.Context, device row) (*php.Object, error) {
	adapter, err := adapterOf(ctx, device.ID)
	if err != nil || adapter == nil {
		return nil, err
	}
	connection, err := db.Select[struct {
		UUID           string
		Name           string
		OrganizationID int64
	}](ctx, `select uuid::text as uuid, name, organization_id from public.adapter_connections where id = ?`, adapter.ConnectionID)
	if err != nil {
		return nil, err
	}
	if len(connection) == 0 {
		return nil, errNoSuchDevice
	}
	refusal, err := writingRefusal(ctx, adapter.ConnectionID)
	if err != nil {
		return nil, err
	}
	// A steady point is reported once every rhythm: a control counts a reading as
	// current for two rhythms and a little.
	pointMap, err := appliedPointMap(ctx, adapter.AppliedRevisionUUID, false)
	if err != nil {
		return nil, err
	}
	rhythm := 300
	if value := lookupPath(pointMap, "rhythm_seconds"); value != nil {
		rhythm = phpIntval(value)
	}

	writes := php.NewObject()
	if connection[0].OrganizationID == device.OrganizationID {
		named := php.NewObject()
		named.Set("uuid", connection[0].UUID)
		named.Set("name", connection[0].Name)
		writes.Set("connection", named)
	} else {
		writes.Set("connection", nil)
	}
	writes.Set("state_within_seconds", php.Int(2*rhythm+30))
	writes.Set("allowed", refusal == nil)
	if refusal == nil {
		writes.Set("reason", nil)
		writes.Set("message", nil)
	} else {
		writes.Set("reason", refusal["reason"])
		writes.Set("message", refusal["message"])
	}

	return writes, nil
}

// phpIntval is PHP's (int) of a decoded JSON value.
func phpIntval(value php.Value) int {
	switch value := value.(type) {
	case php.Int:
		return int(value)
	case php.Float:
		return int(value)
	case bool:
		if value {
			return 1
		}
	case string:
		number := 0
		for i, c := range value {
			if c < '0' || c > '9' {
				if i == 0 && (c == '-' || c == '+') {
					continue
				}

				break
			}
			number = number*10 + int(c-'0')
		}
		if len(value) > 0 && value[0] == '-' {
			return -number
		}

		return number
	}

	return 0
}

// deviceReportingTimezone is DeviceAnchors::timezone: the nearest time zone at or above
// the device's place, else its site's (a device placed before entities), else its
// organization's, else UTC.
func deviceReportingTimezone(ctx context.Context, entity, site *int64, organization *string) (string, error) {
	var zone []*string
	var err error
	switch {
	case entity != nil:
		zone, err = db.Select[*string](ctx, `select e.timezone from public.entity_closure c join public.entities e on e.id = c.ancestor_id
			where c.descendant_id = ? and e.timezone is not null order by c.depth limit 1`, *entity)
	case site != nil:
		zone, err = db.Select[*string](ctx, `select e.timezone from public.entities e join public.entity_types t on t.id = e.entity_type_id
			where e.id = ? and e.archived_at is null and t.key = 'site'`, *site)
	}
	if err != nil {
		return "", err
	}
	if len(zone) > 0 && zone[0] != nil {
		return *zone[0], nil
	}
	if organization != nil {
		return *organization, nil
	}

	return "UTC", nil
}

// deviceDetailDraftArtifact is the profile revision a draft names, with its profile.
func deviceDetailDraftArtifact(ctx context.Context, uuid string) (json.RawMessage, error) {
	if uuid == "" {
		return json.RawMessage(`null`), nil
	}
	found, err := db.Select[struct {
		UUID           string
		Revision       int
		DefinitionHash string
		Definition     string
		Status         string
		CompiledAt     *time.Time
		ProfileUUID    string
	}](ctx, `select a.uuid::text as uuid, a.revision, a.definition_hash, a.definition::text as definition, a.status, a.compiled_at,
		p.uuid::text as profile_uuid
		from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id where a.uuid::text = ? limit 1`, uuid)
	if err != nil || len(found) == 0 {
		return json.RawMessage(`null`), err
	}
	artifact := found[0]
	definition, _ := php.Decode([]byte(artifact.Definition))
	view := php.NewObject()
	view.Set("uuid", artifact.UUID)
	view.Set("revision", php.Int(artifact.Revision))
	view.Set("definition_hash", artifact.DefinitionHash)
	view.Set("definition", definition)
	view.Set("status", artifact.Status)
	view.Set("compiled_at", stampValue(artifact.CompiledAt))
	view.Set("profile_uuid", artifact.ProfileUUID)

	return php.Encode(view), nil
}

// stampValue is a model's datetime as JSON, or null.
func stampValue(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return api.Stamp(*at)
}

// deviceDetailConfigurations are DeviceView::configuration of each of the device's
// configurations, newest revision first.
func deviceDetailConfigurations(ctx context.Context, device int64, hosted bool) (json.RawMessage, error) {
	found, err := db.Select[deviceConfigurationRow](ctx, `select c.uuid::text as uuid, c.revision, c.definition_hash, c.created_at, c.definition::text as definition,
		a.uuid::text as artifact_uuid, a.revision as artifact_revision, p.uuid::text as profile_uuid, p.name as profile_name
		from public.device_configurations c
		left join public.device_profile_artifacts a on a.id = c.device_profile_artifact_id
		left join public.device_profiles p on p.id = a.device_profile_id
		where c.device_id = ? order by c.revision desc, c.id`, device)
	if err != nil {
		return nil, err
	}
	list := php.List{}
	for _, configuration := range found {
		list = append(list, configuration.view(hosted))
	}

	return php.Encode(list), nil
}

// deviceConfigurationRow is a configuration with its profile revision.
type deviceConfigurationRow struct {
	UUID             string
	Revision         int
	DefinitionHash   string
	CreatedAt        *time.Time
	Definition       string
	ArtifactUUID     *string
	ArtifactRevision *int
	ProfileUUID      *string
	ProfileName      *string
}

// view is DeviceView::configuration. A hosted device's snapshot names its source and its
// own installation, not the pipe owner's connection, gateway or adapter (spec 031).
func (c deviceConfigurationRow) view(hosted bool) *php.Object {
	definition, _ := php.Decode([]byte(c.Definition))
	stored := definition
	if hosted {
		// A copy: the profile artifact's UUID below is read from what was stored.
		stored, _ = php.Decode([]byte(c.Definition))
		if object, isObject := definition.(*php.Object); isObject {
			keepOnly := func(key string, keep ...string) {
				value, has := object.Get(key)
				if !has {
					return
				}
				inner, isObject := value.(*php.Object)
				kept := php.NewObject()
				if isObject {
					for _, name := range inner.Keys {
						for _, wanted := range keep {
							if name == wanted {
								kept.Set(name, inner.Values[name])
							}
						}
					}
				}
				object.Set(key, php.Array(kept))
			}
			if _, has := object.Get("source"); has {
				keepOnly("source", "candidate_uuid", "device_id")
			} else {
				object.Set("source", php.List{})
			}
			keepOnly("adapter", "installation_uuid", "manufacturer_serial")
		}
	}
	view := php.NewObject()
	view.Set("uuid", c.UUID)
	view.Set("revision", php.Int(c.Revision))
	view.Set("definition_hash", c.DefinitionHash)
	view.Set("created_at", stampValue(c.CreatedAt))
	view.Set("definition", definition)
	var artifact php.Value
	if c.ArtifactUUID != nil {
		artifact = *c.ArtifactUUID
	} else {
		artifact = lookupPath(stored, "profile_artifact_uuid")
	}
	view.Set("profile_artifact_uuid", artifact)
	view.Set("profile_uuid", optionalText(c.ProfileUUID))
	view.Set("profile_name", optionalText(c.ProfileName))
	if c.ArtifactRevision == nil {
		view.Set("profile_revision", nil)
	} else {
		view.Set("profile_revision", php.Int(*c.ArtifactRevision))
	}

	return view
}

func optionalText(value *string) php.Value {
	if value == nil {
		return nil
	}

	return *value
}
