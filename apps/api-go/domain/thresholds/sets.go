package thresholds

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/domain/devices"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// The PHP-shaped class names the activity log and a missing row's 404 name.
const (
	setClass     = `App\Domain\Thresholds\Models\ThresholdSet`
	profileClass = `App\Domain\DeviceProfiles\Models\DeviceProfile`
)

const (
	stale        = "These thresholds were changed by someone else. Reload them and try again."
	notWatchable = "This reading cannot have thresholds."
	notAMember   = "Choose members of this organization who can view devices."
)

func init() {
	access.Bind(access.Binding{Parameter: "set", After: "thresholds", Table: "threshold_sets", Class: setClass, Organization: "organization_id"})
}

// Person is somebody a set names.
type Person struct {
	UserID int64  `json:"user_id"`
	Name   string `json:"name"`
}

// Set is a set of thresholds as the API shows it.
type Set struct {
	UUID           string  `json:"uuid"`
	ProfileUUID    string  `json:"profile_uuid"`
	ParameterUUID  string  `json:"parameter_uuid"`
	ParameterKey   *string `json:"parameter_key"`
	ParameterLabel *string `json:"parameter_label"`
	// DeviceUUID is the device an override is for, or null for the profile's set.
	DeviceUUID *string `json:"device_uuid"`
	Kind       string  `json:"kind"`
	// Unit is the reading's unit when the set was saved.
	Unit             *string         `json:"unit"`
	UnitChanged      bool            `json:"unit_changed"`
	ParameterRemoved bool            `json:"parameter_removed"`
	Definition       json.RawMessage `json:"definition"`
	Recipients       []Person        `json:"recipients"`
	NotifyOnClear    bool            `json:"notify_on_clear"`
	Revision         int             `json:"revision"`
	UpdatedAt        string          `json:"updated_at"`
	UpdatedBy        *Person         `json:"updated_by"`
}

type setRow struct {
	UUID             string
	ProfileUUID      string
	ParameterUUID    string
	ParameterKey     *string
	ParameterLabel   *string
	CurrentUnit      *string
	ParameterRemoved bool
	DeviceUUID       *string
	Kind             string
	Unit             *string
	Definition       string
	Recipients       string
	NotifyOnClear    bool
	Revision         int
	UpdatedAt        time.Time
	UpdatedBy        *int64
	UpdaterName      *string
}

const setQuery = `select s.uuid::text as uuid, p.uuid::text as profile_uuid, s.parameter_uuid::text as parameter_uuid,
		pp.key as parameter_key, pp.label as parameter_label, pp.unit as current_unit, pp.id is null as parameter_removed,
		d.uuid::text as device_uuid, s.kind, s.unit, s.definition::text as definition, s.recipients::text as recipients,
		s.notify_on_clear, s.revision, s.updated_at, s.updated_by, u.name as updater_name
	  from public.threshold_sets s
	  join public.device_profiles p on p.id = s.device_profile_id and p.deleted_at is null
	  left join public.profile_parameters pp on pp.uuid = s.parameter_uuid and pp.device_profile_id = s.device_profile_id
	  left join public.devices d on d.id = s.device_id
	  left join public.users u on u.id = s.updated_by
	 where s.organization_id = ? and (s.device_id is null or d.organization_id = s.organization_id)`

// sets reads the organization's sets that match the condition, the profile's before its
// devices' overrides.
func sets(ctx context.Context, organization int64, condition string, args ...any) ([]Set, error) {
	rows, err := db.Select[setRow](ctx, setQuery+condition+` order by p.name, p.id, pp.sort_order, pp.key, s.parameter_uuid, d.name nulls first, s.id`,
		append([]any{organization}, args...)...)
	if err != nil {
		return nil, err
	}
	people := map[int64]*Person{}
	shown := make([]Set, len(rows))
	for i, row := range rows {
		recipients, err := recipientsOf(ctx, organization, row.Recipients, people)
		if err != nil {
			return nil, err
		}
		shown[i] = Set{
			UUID: row.UUID, ProfileUUID: row.ProfileUUID, ParameterUUID: row.ParameterUUID, ParameterKey: row.ParameterKey,
			ParameterLabel: row.ParameterLabel, DeviceUUID: row.DeviceUUID, Kind: row.Kind, Unit: row.Unit,
			UnitChanged: !row.ParameterRemoved && !sameText(row.Unit, row.CurrentUnit), ParameterRemoved: row.ParameterRemoved,
			Definition: json.RawMessage(row.Definition), Recipients: recipients, NotifyOnClear: row.NotifyOnClear,
			Revision: row.Revision, UpdatedAt: api.Time(row.UpdatedAt),
		}
		if row.UpdatedBy != nil && row.UpdaterName != nil {
			shown[i].UpdatedBy = &Person{UserID: *row.UpdatedBy, Name: *row.UpdaterName}
		}
	}

	return shown, nil
}

func sameText(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// recipientsOf names the recipients who may still be told: one who has left the
// organization or can no longer view its devices is left out, as a save would refuse them.
func recipientsOf(ctx context.Context, organization int64, stored string, known map[int64]*Person) ([]Person, error) {
	var ids []int64
	if err := json.Unmarshal([]byte(stored), &ids); err != nil {
		return nil, err
	}
	listed := []Person{}
	for _, id := range ids {
		person, seen := known[id]
		if !seen {
			may, err := devices.MayReceiveAlerts(ctx, organization, id)
			if err != nil {
				return nil, err
			}
			if may {
				name, err := db.SelectOne[string](ctx, `select name from public.users where id = ?`, id)
				if err != nil {
					return nil, err
				}
				person = &Person{UserID: id, Name: name}
			}
			known[id] = person
		}
		if person != nil {
			listed = append(listed, *person)
		}
	}

	return listed, nil
}

// Index answers GET /v1/organizations/{organization}/thresholds: the organization's sets,
// of one profile or one device's overrides when asked.
func Index(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return refused
	}
	in := access.In(ctx)
	fields, query := php.NewObject(), api.Query(r)
	for _, name := range []string{"profile", "device"} {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}
	if invalid := rules.Validate(fields, [][2]string{{"profile", "sometimes|nullable|uuid"}, {"device", "sometimes|nullable|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	condition, args := "", []any{}
	if named, _ := fields.Values["profile"].(string); named != "" {
		profile, err := profileOf(ctx, in.OrganizationID, named)
		if err != nil {
			return web.Fail(err)
		}
		if profile == nil {
			return api.Message(http.StatusNotFound, "No query results for model ["+profileClass+"] "+named)
		}
		condition, args = condition+" and s.device_profile_id = ?", append(args, profile.ID)
	}
	if named, _ := fields.Values["device"].(string); named != "" {
		device, err := deviceOf(ctx, in.OrganizationID, named)
		if err != nil {
			return web.Fail(err)
		}
		if device == nil {
			return api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"] "+named)
		}
		condition, args = condition+" and s.device_id = ?", append(args, device.ID)
	}
	shown, err := sets(ctx, in.OrganizationID, condition, args...)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": shown})
}

type profile struct {
	ID   int64
	UUID string
	Name string
}

// profileOf is the organization's profile with this UUID, or nil.
func profileOf(ctx context.Context, organization int64, uuid string) (*profile, error) {
	found, err := db.Select[profile](ctx, `select id, uuid::text as uuid, name from public.device_profiles
		where uuid = ?::uuid and organization_id = ? and deleted_at is null`, uuid, organization)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

type device struct {
	ID   int64
	UUID string
	Name string
	// ProfileID is the profile of the configuration the device runs, or last ran.
	ProfileID *int64
}

// deviceOf is the organization's device with this UUID, or nil.
func deviceOf(ctx context.Context, organization int64, uuid string) (*device, error) {
	found, err := db.Select[device](ctx, `select d.id, d.uuid::text as uuid, d.name, a.device_profile_id as profile_id
		  from public.devices d
		  left join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid) and c.device_id = d.id
		  left join public.device_profile_artifacts a on a.id = c.device_profile_artifact_id
		 where d.uuid = ?::uuid and d.organization_id = ?`, uuid, organization)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

type parameter struct {
	Key             string
	Label           string
	Kind            string
	DataType        string
	Unit            *string
	ValidationLogic *string
}

// options are the values an on/off or choice reading can take, nil when the profile does
// not list them.
func (p parameter) options() []string {
	if p.DataType == "boolean" {
		return []string{"true", "false"}
	}
	if p.ValidationLogic == nil {
		return nil
	}
	var logic struct {
		Rule struct {
			In []json.RawMessage `json:"in"`
		} `json:"rule"`
	}
	var options []string
	if json.Unmarshal([]byte(*p.ValidationLogic), &logic) != nil || len(logic.Rule.In) != 2 || json.Unmarshal(logic.Rule.In[1], &options) != nil {
		return nil
	}

	return options
}

type setValues struct {
	profileID     int64
	parameterUUID string
	deviceID      *int64
	kind          string
	unit          *string
	definition    *Definition
	recipients    []int64
	notifyOnClear bool
}

// Save answers PUT /v1/organizations/{organization}/thresholds: it makes or replaces the
// set of one reading of a profile, or one device's override of it.
func Save(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.ThresholdManage); refused != nil {
		return refused
	}
	in := access.In(ctx)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"profile", "required|uuid"},
		{"parameter", "required|uuid"},
		{"device", "sometimes|nullable|uuid"},
		{"revision", "required|integer|min:0"},
		{"definition", "required|array"},
		{"recipients", "present|array|max:20"},
		{"recipients.*", "required|integer|distinct|min:1"},
		{"notify_on_clear", "sometimes|boolean"},
	}); invalid.Any() {
		return invalid.Response()
	}
	profileUUID, _ := fields.Values["profile"].(string)
	parameterUUID, _ := fields.Values["parameter"].(string)
	named, _ := fields.Values["device"].(string)
	found, about, override, wanted, refused, err := subjectOf(ctx, in.OrganizationID, profileUUID, parameterUUID, named)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	checked := subject{kind: wanted.kind, options: about.options()}
	if wanted.kind == KindCounter {
		if checked.retentionDays, err = devices.RetentionDays(ctx, in.OrganizationID); err != nil {
			return web.Fail(err)
		}
	}
	definition, invalid := parse(fields.Values["definition"], checked)
	if invalid.Any() {
		return invalid.Response()
	}
	recipients, refused, err := recipientIDs(ctx, in.OrganizationID, fields.Values["recipients"])
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	wanted.definition, wanted.recipients = definition, recipients
	if sent, given := fields.Values["notify_on_clear"]; given {
		wanted.notifyOnClear = input.Bool(sent)
	}
	revision := int(rules.Whole(fields.Values["revision"]))

	var saved string
	err = db.Transaction(ctx, func(ctx context.Context) error {
		saved, err = store(ctx, in, wanted, revision, func(previous *stored) audit.Entry {
			return savedEntry(in, found, about, override, wanted, previous)
		})

		return err
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}
	shown, err := sets(ctx, in.OrganizationID, " and s.uuid = ?::uuid", saved)
	if err != nil {
		return web.Fail(err)
	}
	if len(shown) == 0 {
		return api.Message(http.StatusNotFound, "")
	}

	return web.JSON(map[string]any{"data": shown[0]})
}

// subjectOf is what a set is about: the profile, its reading, the device of an override,
// and the values of the set that follow from them. refused is why there can be none.
func subjectOf(ctx context.Context, organization int64, profileUUID, parameterUUID, deviceUUID string) (
	found *profile, about parameter, override *device, wanted setValues, refused *web.Response, err error) {
	if found, err = profileOf(ctx, organization, profileUUID); err != nil {
		return
	}
	if found == nil {
		refused = api.Message(http.StatusNotFound, "No query results for model ["+profileClass+"] "+profileUUID)

		return
	}
	readings, err := db.Select[parameter](ctx, `select key, label, kind, data_type, unit, validation_logic::text as validation_logic
		from public.profile_parameters where uuid = ?::uuid and device_profile_id = ?`, parameterUUID, found.ID)
	if err != nil {
		return
	}
	if len(readings) == 0 {
		refused = api.Refused("parameter", "This profile has no such reading.")

		return
	}
	about = readings[0]
	kind := kindOf(about.Kind, about.DataType)
	if kind == "" {
		refused = api.Refused("parameter", notWatchable)

		return
	}
	if deviceUUID != "" {
		if override, err = deviceOf(ctx, organization, deviceUUID); err != nil {
			return
		}
		if override == nil {
			refused = api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"] "+deviceUUID)

			return
		}
		if override.ProfileID == nil || *override.ProfileID != found.ID {
			refused = api.Refused("device", "This device does not use this profile.")

			return
		}
	}
	wanted = setValues{profileID: found.ID, parameterUUID: strings.ToLower(parameterUUID), kind: kind, unit: about.Unit, notifyOnClear: true}
	if override != nil {
		wanted.deviceID = &override.ID
	}

	return
}

// recipientIDs are the recipients sent, each of whom must be able to be told.
func recipientIDs(ctx context.Context, organization int64, sent php.Value) ([]int64, *web.Response, error) {
	listed, _ := php.ObjectOf(sent)
	ids := []int64{}
	for i, key := range listed.Keys {
		id := rules.Whole(listed.Values[key])
		may, err := devices.MayReceiveAlerts(ctx, organization, id)
		if err != nil {
			return nil, nil, err
		}
		if !may {
			return nil, api.Refused("recipients."+strconv.Itoa(i), notAMember), nil
		}
		ids = append(ids, id)
	}

	return ids, nil, nil
}

// stored is a set as it was before a save.
type stored struct {
	ID            int64
	UUID          string
	Unit          *string
	Definition    string
	Recipients    string
	NotifyOnClear bool
	Revision      int
}

const storedColumns = `id, uuid::text as uuid, unit, definition::text as definition, recipients::text as recipients, notify_on_clear, revision`

// store writes the set, refusing a save made from another revision than the stored one.
// It returns the set's UUID.
func store(ctx context.Context, in *access.Context, wanted setValues, revision int, entry func(*stored) audit.Entry) (string, error) {
	device := ""
	if wanted.deviceID != nil {
		device = strconv.FormatInt(*wanted.deviceID, 10)
	}
	// Two first saves of one set: the second waits, then finds the row and its revision.
	if _, err := db.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended(?, 0))`,
		"threshold:"+strconv.FormatInt(in.OrganizationID, 10)+":"+wanted.parameterUUID+":"+device); err != nil {
		return "", err
	}
	found, err := db.Select[stored](ctx, `select `+storedColumns+` from public.threshold_sets
		where organization_id = ? and parameter_uuid = ?::uuid and device_id is not distinct from ? for update`,
		in.OrganizationID, wanted.parameterUUID, wanted.deviceID)
	if err != nil {
		return "", err
	}
	var previous *stored
	current := 0
	if len(found) > 0 {
		previous, current = &found[0], found[0].Revision
	}
	if revision != current {
		return "", input.Refuse(api.Message(http.StatusConflict, stale))
	}
	definition, err := json.Marshal(wanted.definition)
	if err != nil {
		return "", err
	}
	recipients, err := json.Marshal(wanted.recipients)
	if err != nil {
		return "", err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	var saved string
	if previous == nil {
		saved, err = db.SelectOne[string](ctx, `insert into public.threshold_sets (uuid, organization_id, device_profile_id, parameter_uuid, device_id,
				kind, unit, definition, recipients, notify_on_clear, revision, created_by, updated_by, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?::uuid, ?, ?, ?, ?::jsonb, ?::jsonb, ?, 1, ?, ?, ?, ?) returning uuid::text`,
			in.OrganizationID, wanted.profileID, wanted.parameterUUID, wanted.deviceID, wanted.kind, wanted.unit, string(definition),
			string(recipients), wanted.notifyOnClear, in.User.ID, in.User.ID, now, now)
	} else {
		saved = previous.UUID
		_, err = db.Exec(ctx, `update public.threshold_sets set device_profile_id = ?, kind = ?, unit = ?, definition = ?::jsonb, recipients = ?::jsonb,
				notify_on_clear = ?, revision = revision + 1, updated_by = ?, updated_at = ? where id = ?`,
			wanted.profileID, wanted.kind, wanted.unit, string(definition), string(recipients), wanted.notifyOnClear, in.User.ID, now, previous.ID)
	}
	if err != nil {
		return "", err
	}

	return saved, audit.Record(ctx, entry(previous))
}

// savedEntry is the activity log's entry for a save: what it set, and for a set that
// was there, only what changed with what it was.
func savedEntry(in *access.Context, of *profile, about parameter, override *device, wanted setValues, previous *stored) audit.Entry {
	after := map[string]any{"definition": wanted.definition, "recipients": wanted.recipients, "notify_on_clear": wanted.notifyOnClear, "unit": wanted.unit}
	var before map[string]any
	if previous != nil {
		before = map[string]any{"definition": json.RawMessage(previous.Definition), "recipients": json.RawMessage(previous.Recipients),
			"notify_on_clear": previous.NotifyOnClear, "unit": previous.Unit}
		for _, field := range []string{"definition", "recipients", "notify_on_clear", "unit"} {
			if sameJSON(after[field], before[field]) {
				delete(after, field)
				delete(before, field)
			}
		}
	}
	action, subject := "device_profile.thresholds.saved", &audit.Subject{Type: profileClass, ID: of.ID, UUID: of.UUID, Name: of.Name}
	if override != nil {
		action, subject = "device.thresholds.saved", &audit.Subject{Type: php.Device, ID: override.ID, UUID: override.UUID, Name: override.Name}
	}
	organization := in.OrganizationID

	return audit.Entry{Action: action, Organization: &organization, Actor: &in.User.ID, Subject: subject,
		Details: map[string]any{"parameter": about.Label, "parameter_key": about.Key}, Changed: after, Old: before}
}

// sameJSON is whether two values are the same document, whatever the order of their keys.
func sameJSON(a, b any) bool {
	decode := func(value any) any {
		encoded, err := json.Marshal(value)
		var decoded any
		if err == nil {
			err = json.Unmarshal(encoded, &decoded)
		}
		if err != nil {
			return err
		}

		return decoded
	}

	return reflect.DeepEqual(decode(a), decode(b))
}

// Destroy answers DELETE /v1/organizations/{organization}/thresholds/{set}: a removed
// override leaves its device to follow the profile again.
func Destroy(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.ThresholdManage); refused != nil {
		return refused
	}
	in := access.In(ctx)
	bound := in.BoundAt("set")
	if bound.OrganizationID != in.OrganizationID {
		return api.Message(http.StatusNotFound, "")
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		removed, err := db.Select[struct {
			ParameterUUID string
			ProfileID     int64
			ProfileUUID   string
			ProfileName   string
			DeviceID      *int64
			Definition    string
			Recipients    string
		}](ctx, `select s.parameter_uuid::text as parameter_uuid, p.id as profile_id, p.uuid::text as profile_uuid, p.name as profile_name,
				s.device_id, s.definition::text as definition, s.recipients::text as recipients
			  from public.threshold_sets s join public.device_profiles p on p.id = s.device_profile_id
			 where s.id = ? for update of s`, bound.ID)
		if err != nil {
			return err
		}
		if len(removed) == 0 {
			return input.Refuse(api.Message(http.StatusNotFound, ""))
		}
		row := removed[0]
		if _, err := db.Exec(ctx, `delete from public.threshold_sets where id = ?`, bound.ID); err != nil {
			return err
		}
		organization := in.OrganizationID
		entry := audit.Entry{Action: "device_profile.thresholds.deleted", Organization: &organization, Actor: &in.User.ID,
			Subject: &audit.Subject{Type: profileClass, ID: row.ProfileID, UUID: row.ProfileUUID, Name: row.ProfileName},
			Old:     map[string]any{"definition": json.RawMessage(row.Definition), "recipients": json.RawMessage(row.Recipients)},
			Changed: map[string]any{"definition": nil, "recipients": nil}, Details: map[string]any{}}
		if row.DeviceID != nil {
			of, err := db.SelectOne[device](ctx, `select id, uuid::text as uuid, name from public.devices where id = ?`, *row.DeviceID)
			if err != nil {
				return err
			}
			entry.Action, entry.Subject = "device.thresholds.deleted", &audit.Subject{Type: php.Device, ID: of.ID, UUID: of.UUID, Name: of.Name}
		}
		labels, err := db.Select[parameter](ctx, `select key, label from public.profile_parameters where uuid = ?::uuid and device_profile_id = ?`,
			row.ParameterUUID, row.ProfileID)
		if err != nil {
			return err
		}
		if len(labels) > 0 {
			entry.Details = map[string]any{"parameter": labels[0].Label, "parameter_key": labels[0].Key}
		}

		return audit.Record(ctx, entry)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}
