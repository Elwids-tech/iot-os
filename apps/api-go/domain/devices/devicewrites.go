package devices

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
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

// A device's own page and its edits: the PHP application's DeviceController::show,
// store, update, archive and operation.

// Why a device takes no change (DeviceConfigurationService).
const (
	deviceChangedMessage  = "The device changed. Refresh and review the latest revision."
	deviceArchivedMessage = "Archived devices are read-only."
	deviceMovingMessage   = "This device is being moved to another organization. Wait for the move to finish."
)

// deviceAttributeKey is the shape an attribute's name takes; PHP's `$` lets one
// newline end it.
var deviceAttributeKey = regexp.MustCompile(`\A[a-z][a-z0-9_.-]{0,63}\n?\z`)

// ShowDevice answers GET /v1/organizations/{organization}/devices/{device}.
func ShowDevice(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}

	return deviceDetailAnswer(r, in, in.Device.ID, http.StatusOK, nil)
}

// DeviceOperation answers GET .../devices/{device}/operations/{operation}: the device
// and one of its lifecycle operations.
func DeviceOperation(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	operation, err := deviceOperationView(r.Context(), in.Device.ID, r.PathValue("operation"))
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	if operation == nil {
		return api.Message(http.StatusNotFound, "No query results for model ["+deviceOperationClass+"].")
	}

	return deviceDetailAnswer(r, in, in.Device.ID, http.StatusOK, operation)
}

// deviceOperationClass is the PHP class a missing operation is named by.
const deviceOperationClass = `App\Domain\Devices\Models\DeviceOperation`

// deviceOperationView is DeviceView::operation of the device's operation with this
// UUID, or nil.
func deviceOperationView(ctx context.Context, device int64, uuid string) (*Operation, error) {
	found, err := db.Select[struct {
		UUID              string
		TargetState       string
		Kind              string
		Generation        int
		ConfigurationUUID *string
		Status            string
		Diagnostic        *string
		CreatedAt         time.Time
		CompletedAt       *time.Time
	}](ctx, `select uuid::text as uuid, target_state, kind, generation, configuration_uuid::text as configuration_uuid, status, diagnostic, created_at, completed_at
		from public.device_operations where device_id = ? and uuid::text = ? limit 1`, device, strings.ToLower(uuid))
	if err != nil || len(found) == 0 {
		return nil, err
	}
	o := found[0]

	return &Operation{UUID: o.UUID, TargetState: o.TargetState, Kind: o.Kind, Generation: o.Generation, ConfigurationUUID: o.ConfigurationUUID,
		Status: o.Status, Diagnostic: o.Diagnostic, CreatedAt: api.Stamp(o.CreatedAt), CompletedAt: api.StampOrNull(o.CompletedAt)}, nil
}

// deviceDetailAnswer is `['data' => DeviceView::device($device, true)]`, with the
// operation beside it when there is one.
func deviceDetailAnswer(r *web.Request, in *access.Context, device int64, status int, operation *Operation) *web.Response {
	data, err := deviceDetailJSON(r.Context(), in, device)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	if operation == nil {
		return web.JSON(struct {
			Data json.RawMessage `json:"data"`
		}{data}).WithStatus(status)
	}

	return web.JSON(struct {
		Data      json.RawMessage `json:"data"`
		Operation *Operation      `json:"operation"`
	}{data, operation}).WithStatus(status)
}

// deviceFields are the device's own fields from a request, after validation: only those
// sent, as Laravel's validated() keeps them.
type deviceFields struct {
	values  *php.Object
	placing bool
	place   *int64 // the entity, or nil to take it out of the tree
}

// readDeviceFields validates a device's fields as DeviceController::fields does, with
// draft_revision for an edit, and reads the place it names.
func readDeviceFields(ctx context.Context, in *access.Context, fields *php.Object, device *int64) (*deviceFields, *web.Response, error) {
	// The attribute names are checked before anything else, as the rules are built.
	attributeKeys := "_"
	if attributes, _ := fields.Get("attributes"); attributes != nil {
		var keys []string
		switch attributes := attributes.(type) {
		case php.List:
			if len(attributes) > 0 {
				return nil, api.Refused("attributes", "Attribute names start with a lowercase letter and use lowercase letters, digits, dots, dashes or underscores."), nil
			}
		case *php.Object:
			for _, key := range attributes.Keys {
				if php.IntegerKey(key) || !deviceAttributeKey.MatchString(key) {
					return nil, api.Refused("attributes", "Attribute names start with a lowercase letter and use lowercase letters, digits, dots, dashes or underscores."), nil
				}
				keys = append(keys, key)
			}
		}
		if len(keys) > 0 {
			attributeKeys = strings.Join(keys, ",")
		}
	}

	invalid := &api.Invalid{}
	judge := func(path, written string) {
		rules.Validate(fields, [][2]string{{path, written}}).EachMessage(invalid.Add)
	}
	text := func(path string) (string, bool) {
		value, _ := fields.Get(path)
		typed, isText := value.(string)

		return typed, isText
	}

	judge("name", "required|string|max:255")
	judge("code", `required|string|max:128|regex:/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/`)
	if code, _ := fields.Get("code"); code != nil {
		taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.devices where code = ?::text and organization_id = ? and (?::bigint is null or id <> ?::bigint))`,
			phpStringOf(code), in.OrganizationID, device, device)
		if err != nil {
			return nil, nil, err
		}
		if taken {
			invalid.Add("code", "The code has already been taken.")
		}
	}
	judge("serial_number", "nullable|string|max:255")
	judge("description", "nullable|string|max:5000")
	judge("site_uuid", "sometimes|nullable|uuid|prohibits:entity_uuid")
	// Only a well-formed UUID is looked up, as PHP does: the uuid rule has already
	// refused anything else.
	if site, sent := text("site_uuid"); sent && api.IsUUID(site) {
		found, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.entities e join public.entity_types t on t.id = e.entity_type_id
			where e.organization_id = ? and e.uuid = ?::uuid and e.archived_at is null and t.key = 'site')`, in.OrganizationID, site)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			invalid.Add("site_uuid", "The selected site uuid is invalid.")
		}
	}
	judge("entity_uuid", "sometimes|nullable|uuid")
	if entity, sent := text("entity_uuid"); sent && api.IsUUID(entity) {
		found, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.entities where uuid = ?::uuid and organization_id = ? and archived_at is null)`, entity, in.OrganizationID)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			invalid.Add("entity_uuid", "The selected entity uuid is invalid.")
		}
	}
	judge("tags", "sometimes|nullable|array|max:20")
	judge("attributes", "sometimes|nullable|array:"+attributeKeys+"|max:30")
	if device != nil {
		judge("draft_revision", "required|integer|min:1")
	}
	judge("tags.*", "string|min:1|max:32")
	if attributes, isObject := fieldObject(fields, "attributes"); isObject {
		for _, key := range attributes.Keys {
			value := attributes.Values[key]
			switch value := value.(type) {
			case nil, bool, php.Int, php.Float:
				continue
			case string:
				if len([]rune(value)) <= 255 {
					continue
				}
			}
			invalid.Add("attributes."+key, "Attribute values are text up to 255 characters, numbers or true/false.")
		}
	}
	if invalid.Any() {
		return nil, invalid.Response(), nil
	}

	// What validated() keeps: the fields sent that have rules.
	kept := php.NewObject()
	for _, key := range []string{"name", "code", "serial_number", "description", "site_uuid", "entity_uuid", "tags", "attributes", "draft_revision"} {
		if value, sent := fields.Get(key); sent {
			kept.Set(key, value)
		}
	}
	read := &deviceFields{values: kept}
	for _, key := range []string{"site_uuid", "entity_uuid"} {
		value, sent := kept.Get(key)
		if !sent {
			continue
		}
		read.placing, read.place = true, nil
		if value != nil {
			id, err := db.Select[int64](ctx, `select id from public.entities where organization_id = ? and uuid = ?::uuid limit 1`, in.OrganizationID, value.(string))
			if err != nil {
				return nil, nil, err
			}
			if len(id) == 0 {
				return nil, api.Message(http.StatusNotFound, "No query results for model [App\\Domain\\Entities\\Models\\Entity]."), nil
			}
			read.place = &id[0]
		}
		kept.Delete(key)
	}
	// Placing anywhere but a site also needs Entity.manage (spec 009 FR-018).
	if read.place != nil {
		if _, sent := fields.Get("entity_uuid"); sent && !in.Can(deviceEntityManage) {
			return nil, api.Message(http.StatusForbidden, ""), nil
		}
	}
	// Tags trimmed and kept once, ignoring case.
	if value, sent := kept.Get("tags"); sent {
		tags := php.List{}
		var lower []string
		if listed, isList := value.(php.List); isList {
			for _, tag := range listed {
				text := strings.Trim(phpStringOf(tag), " \t\n\r\x00\x0B")
				folded := strings.ToLower(text)
				seen := false
				for _, other := range lower {
					seen = seen || other == folded
				}
				if text != "" && !seen {
					tags = append(tags, text)
					lower = append(lower, folded)
				}
			}
		} else if object, isObject := value.(*php.Object); isObject {
			for _, key := range object.Keys {
				text := strings.Trim(phpStringOf(object.Values[key]), " \t\n\r\x00\x0B")
				folded := strings.ToLower(text)
				seen := false
				for _, other := range lower {
					seen = seen || other == folded
				}
				if text != "" && !seen {
					tags = append(tags, text)
					lower = append(lower, folded)
				}
			}
		}
		kept.Set("tags", tags)
	}
	if value, sent := kept.Get("attributes"); sent {
		if value == nil {
			value = php.List{}
		}
		kept.Delete("attributes")
		kept.Set("custom_attributes", value)
	}

	return read, nil, nil
}

// fieldObject is a field that holds keys, as an object.
func fieldObject(fields *php.Object, path string) (*php.Object, bool) {
	value, _ := fields.Get(path)
	object, isObject := value.(*php.Object)

	return object, isObject
}

// StoreDevice answers POST /v1/organizations/{organization}/devices.
func StoreDevice(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := access.Authorize(r.Context(), authorization.DeviceManage); refused != nil {
		return refused
	}
	read, refused, err := readDeviceFields(r.Context(), in, input.JSON(r), nil)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	if refused != nil {
		return refused
	}

	var made int64
	err = db.Transaction(r.Context(), func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		columns := []string{"uuid", "organization_id", "created_by", "updated_by", "created_at", "updated_at"}
		values := []any{nil, in.OrganizationID, in.User.ID, in.User.ID, now, now}
		for _, key := range read.values.Keys {
			columns = append(columns, key)
			values = append(values, deviceColumnValue(key, read.values.Values[key]))
		}
		marks := make([]string, len(columns))
		for i := range marks {
			marks[i] = "?"
		}
		marks[0] = "gen_random_uuid()"
		values = values[1:]
		id, err := db.SelectOne[int64](ctx, `insert into public.devices (`+strings.Join(columns, ", ")+`) values (`+strings.Join(marks, ", ")+`) returning id`, values...)
		if err != nil {
			return err
		}
		made = id
		if read.place != nil {
			if err := placeDevice(ctx, placementDevice{ID: id, OrganizationID: in.OrganizationID, Lifecycle: "registered"}, *read.place, &in.User.ID, now); err != nil {
				return err
			}
		}
		uuid, err := db.SelectOne[string](ctx, `select uuid::text from public.devices where id = ?`, id)
		if err != nil {
			return err
		}
		organization := in.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "device.registered", Organization: &organization, Actor: &in.User.ID, SubjectUUID: uuid})
	})
	if refused := deviceWriteRefusal(err); refused != nil {
		return refused
	}
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return deviceDetailAnswer(r, in, made, http.StatusCreated, nil)
}

// deviceColumnValue is a validated field as its column stores it: lists and objects as
// the `array` cast writes them.
func deviceColumnValue(key string, value php.Value) any {
	switch key {
	case "tags", "custom_attributes":
		return php.EncodeStored(value, false)
	}
	switch value := value.(type) {
	case nil:
		return nil
	case string:
		return value
	}

	return phpStringOf(value)
}

// deviceWriteRefusal is the answer a refusal inside a device write carries.
func deviceWriteRefusal(err error) *web.Response {
	if answer := answerOf(err); answer != nil {
		return answer
	}
	var placement *placementRefusal
	if errors.As(err, &placement) {
		return api.Refused(placement.field, placement.message)
	}

	return nil
}

// lockedDevice is a device row locked for a change.
type lockedDevice struct {
	ID                       int64
	UUID                     string
	OrganizationID           int64
	Name                     string
	Code                     string
	SerialNumber             *string
	Description              *string
	Tags                     *string
	SiteID                   *int64
	Lifecycle                string
	DraftRevision            int
	DeploymentStatus         string
	DesiredConfigurationUUID *string
	AppliedConfigurationUUID *string
}

// lockDeviceForChange is DeviceConfigurationService::locked: the device, locked, at the revision
// the person saw, not archived and not being moved.
func lockDeviceForChange(ctx context.Context, device int64, revision int64) (lockedDevice, error) {
	found, err := db.Select[lockedDevice](ctx, `select id, uuid::text as uuid, organization_id, name, code, serial_number, description, tags::text as tags, site_id,
		lifecycle, draft_revision, deployment_status, desired_configuration_uuid::text as desired_configuration_uuid,
		applied_configuration_uuid::text as applied_configuration_uuid from public.devices where id = ? for update`, device)
	if err != nil {
		return lockedDevice{}, err
	}
	if len(found) == 0 {
		return lockedDevice{}, refuse(api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"]."))
	}
	locked := found[0]
	if int64(locked.DraftRevision) != revision {
		return locked, refuse(api.Message(http.StatusConflict, deviceChangedMessage))
	}
	if locked.Lifecycle == "archived" {
		return locked, refuse(api.Message(http.StatusUnprocessableEntity, deviceArchivedMessage))
	}
	moving, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_move_devices where outstanding_key = ?)`, locked.ID)
	if err != nil {
		return locked, err
	}
	if moving {
		return locked, refuse(api.Message(http.StatusConflict, deviceMovingMessage))
	}

	return locked, nil
}

// described is the device's edited fields with its site by name, as DeviceController::
// described gives them to the activity log.
func (d lockedDevice) described(ctx context.Context) (map[string]any, error) {
	var site any
	if d.SiteID != nil {
		names, err := db.Select[string](ctx, `select e.name from public.entities e join public.entity_types t on t.id = e.entity_type_id
			where e.id = ? and e.archived_at is null and t.key = 'site'`, *d.SiteID)
		if err != nil {
			return nil, err
		}
		if len(names) > 0 {
			site = names[0]
		}
	}
	var tags any
	if d.Tags != nil {
		decoded, _ := php.Decode([]byte(*d.Tags))
		tags = json.RawMessage(php.Encode(decoded))
	}

	return map[string]any{"name": d.Name, "code": d.Code, "serial_number": d.SerialNumber, "description": d.Description, "tags": tags, "attributes": nil, "site": site}, nil
}

// UpdateDevice answers PATCH /v1/organizations/{organization}/devices/{device}.
func UpdateDevice(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceManage); refused != nil {
		return refused
	}
	read, refused, err := readDeviceFields(r.Context(), in, input.JSON(r), &in.Device.ID)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	if refused != nil {
		return refused
	}
	revision, _ := read.values.Get("draft_revision")
	read.values.Delete("draft_revision")

	err = db.Transaction(r.Context(), func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		locked, err := lockDeviceForChange(ctx, in.Device.ID, rules.Whole(revision))
		if err != nil {
			return err
		}
		before, err := locked.described(ctx)
		if err != nil {
			return err
		}
		sets := []string{"draft_revision = draft_revision + 1", "updated_by = ?", "updated_at = ?"}
		args := []any{in.User.ID, now}
		for _, key := range read.values.Keys {
			sets = append(sets, key+" = ?")
			args = append(args, deviceColumnValue(key, read.values.Values[key]))
		}
		if _, err := db.Exec(ctx, `update public.devices set `+strings.Join(sets, ", ")+` where id = ?`, append(args, locked.ID)...); err != nil {
			return err
		}
		if read.placing {
			placed := placementDevice{ID: locked.ID, OrganizationID: locked.OrganizationID, Lifecycle: locked.Lifecycle}
			if read.place != nil {
				err = placeDevice(ctx, placed, *read.place, &in.User.ID, now)
			} else {
				err = endDevicePlacement(ctx, placed, &in.User.ID, placementUnplaced, now)
			}
			if err != nil {
				return err
			}
		}
		after, err := lockDeviceForChange(ctx, locked.ID, int64(locked.DraftRevision)+1)
		if err != nil {
			return err
		}
		now2, err := after.described(ctx)
		if err != nil {
			return err
		}
		changed, old := map[string]any{}, map[string]any{}
		for _, key := range []string{"name", "code", "serial_number", "description", "tags", "attributes", "site"} {
			was, is := deviceAuditValue(before[key]), deviceAuditValue(now2[key])
			if was != is {
				changed[key], old[key] = now2[key], before[key]
			}
		}
		organization := locked.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "device.updated", Organization: &organization, Actor: &in.User.ID,
			Subject: &audit.Subject{Type: php.Device, ID: after.ID, UUID: after.UUID, Name: after.Name}, Changed: changed, Old: old})
	})
	if refused := deviceWriteRefusal(err); refused != nil {
		return refused
	}
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return deviceDetailAnswer(r, in, in.Device.ID, http.StatusOK, nil)
}

// deviceAuditValue is a described value to compare, as JSON.
func deviceAuditValue(value any) string {
	switch value := value.(type) {
	case *string:
		if value == nil {
			return "null"
		}
		encoded, _ := json.Marshal(*value)

		return string(encoded)
	}
	encoded, _ := json.Marshal(value)

	return string(encoded)
}

// ArchiveDevice answers POST .../devices/{device}/archive.
func ArchiveDevice(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceManage); refused != nil {
		return refused
	}
	revision, refused := deviceDraftRevision(r)
	if refused != nil {
		return refused
	}

	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		locked, err := lockDeviceForChange(ctx, in.Device.ID, revision)
		if err != nil {
			return err
		}
		if locked.AppliedConfigurationUUID != nil || locked.DesiredConfigurationUUID != nil || locked.DeploymentStatus == "pending" {
			return refuse(api.Message(http.StatusUnprocessableEntity, "Deactivate the device and wait for runtime acknowledgement before archiving."))
		}
		if _, err := db.Exec(ctx, `update public.devices set lifecycle = 'archived', reserved_source_uuid = null, draft_revision = draft_revision + 1, updated_at = ?
			where id = ?`, now, locked.ID); err != nil {
			return err
		}
		// The source is free for another device (spec 031, R3 and R7).
		if _, err := db.Exec(ctx, `update public.device_installations set ended_at = ?, ended_reason = 'archived', updated_at = ?
			where id = (select id from public.device_installations where device_id = ? and ended_at is null order by id limit 1 for update)`, now, now, locked.ID); err != nil {
			return err
		}
		// Its placement ends; it keeps that place as its anchor (spec 009, US2 AS6).
		if err := archivedDevicePlacement(ctx, placementDevice{ID: locked.ID, OrganizationID: locked.OrganizationID, Lifecycle: "archived"}, &in.User.ID, now); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.device_onboardings set released_at = ?, updated_at = ? where device_id = ? and released_at is null`, now, now, locked.ID); err != nil {
			return err
		}
		if err := releaseDevicePlace(ctx, locked.ID, locked.OrganizationID, now); err != nil {
			return err
		}
		organization := locked.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "device.archived", Organization: &organization, Actor: &in.User.ID, SubjectUUID: locked.UUID})
	})
	if refused := deviceWriteRefusal(err); refused != nil {
		return refused
	}
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return deviceDetailAnswer(r, in, in.Device.ID, http.StatusOK, nil)
}

// releaseDevicePlace is DeviceLimit::release for a device that may hold no place.
func releaseDevicePlace(ctx context.Context, device, organization int64, now time.Time) error {
	placed, err := db.SelectOne[bool](ctx, `select limit_place_at is not null from public.devices where id = ?`, device)
	if err != nil || !placed {
		return err
	}

	return releasePlace(ctx, reportedDevice{ID: device, OrganizationID: organization}, now)
}

// deviceDraftRevision is DeviceController::revision: the draft revision the person saw.
func deviceDraftRevision(r *web.Request) (int64, *web.Response) {
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"draft_revision", "required|integer|min:1"}}); invalid.Any() {
		return 0, invalid.Response()
	}
	value, _ := fields.Get("draft_revision")

	return rules.Whole(value), nil
}
