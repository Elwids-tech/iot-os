package devices

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// What is out of automatic in an organization, and putting it back (spec 040 FR-018 to
// FR-021): the PHP application's OverrideController and the rest of Overrides.

/* ----------------------------------------------------------------- the listing */

// overrideRow is an override with what its view names.
type overrideRow struct {
	ID                   int64
	UUID                 string
	DeviceID             int64
	DeviceUUID           string
	DeviceName           string
	AppliedConfiguration *string
	ParameterUUID        string
	ParameterKey         string
	Value                string
	Automatic            string
	MadeBy               *int64
	AutomationWorkflowID *int64
	CommandUUID          *string
	StartedAt            time.Time
	ReleaseAt            *time.Time
	ReleaseCommandID     *int64
	ReleaseStatus        *string
	ReleaseFailedAt      *time.Time
	ReleaseFailure       *string
	ReleasedAt           *time.Time
	Ended                *string
	ReleasedBy           *int64
	UpdatedAt            *time.Time
}

const overrideColumns = `o.id, o.uuid::text as uuid, o.device_id, d.uuid::text as device_uuid, d.name as device_name,
	d.applied_configuration_uuid::text as applied_configuration, o.parameter_uuid::text as parameter_uuid, o.parameter_key,
	o.value::text as value, o.automatic::text as automatic, o.made_by, o.automation_workflow_id,
	(select c.uuid::text from public.device_commands c where c.id = o.device_command_id) as command_uuid,
	o.started_at, o.release_at, o.release_command_id,
	(select c.status from public.device_commands c where c.id = o.release_command_id) as release_status,
	o.release_failed_at, o.release_failure, o.released_at, o.ended, o.released_by, o.updated_at`

// pointState is what an override point of a collected device reads now.
type pointState struct {
	DeviceID      int64
	DeviceUUID    string
	DeviceName    string
	ParameterUUID string
	ParameterKey  string
	ParameterName string
	StateUUID     string
	Display       *php.Object
	Automatic     php.Value
	Value         php.Value
	Quality       php.Value
	ObservedAt    php.Value
	ReadAt        php.Value
	// Uncertain is a value its source doubted, which a stale one no longer says in Quality.
	Uncertain bool
}

func (s pointState) key() string { return strconv.FormatInt(s.DeviceID, 10) + "|" + s.ParameterUUID }

// listOverrides is Overrides::list: the open overrides of the organization (or one of its
// devices), those the building put back closed first, and the points a person changed
// at the building; with ended, the last hundred that ended instead.
func listOverrides(ctx context.Context, in *access.Context, device *int64, ended bool) ([]map[string]any, error) {
	where := `o.organization_id = ?`
	args := []any{in.OrganizationID}
	if device != nil {
		where += ` and o.device_id = ?`
		args = append(args, *device)
	}
	rows := func(more string) ([]overrideRow, error) {
		return db.Select[overrideRow](ctx, `select `+overrideColumns+` from public.overrides o join public.devices d on d.id = o.device_id where `+where+more, args...)
	}
	if ended {
		found, err := rows(` and o.released_at is not null order by o.released_at desc, o.id limit 100`)
		if err != nil {
			return nil, err
		}

		return overrideViews(ctx, in, found, nil)
	}

	states, err := pointStates(ctx, in.OrganizationID, in.OrganizationUUID, device)
	if err != nil {
		return nil, err
	}
	byKey := map[string]pointState{}
	for _, state := range states {
		byKey[state.key()] = state
	}
	open, err := rows(` and o.released_at is null order by o.started_at, o.id`)
	if err != nil {
		return nil, err
	}
	closed := map[int64]bool{}
	for _, override := range open {
		state, known := byKey[strconv.FormatInt(override.DeviceID, 10)+"|"+override.ParameterUUID]
		if !known {
			continue
		}
		read, readable := readTime(state.ReadAt)
		outstanding := override.ReleaseStatus != nil && !slices.Contains(settledStatuses, *override.ReleaseStatus)
		if !readable || state.Quality != "good" || !sameSetting(state.Value, stored(&override.Automatic)) || outstanding ||
			(override.UpdatedAt != nil && !read.After(*override.UpdatedAt)) {
			continue
		}
		// Put back at the building: closed at the time it was read.
		err := db.Transaction(ctx, func(ctx context.Context) error {
			locked, err := db.Select[openOverride](ctx, `select id, uuid::text as uuid, organization_id, made_by, automatic::text as automatic, parameter_key,
				release_command_id, release_failed_at, release_at from public.overrides where id = ? and released_at is null for update`, override.ID)
			if err != nil || len(locked) == 0 {
				return err
			}
			closed[override.ID] = true

			return closeOverride(ctx, locked[0], override.DeviceUUID, "building", nil, read)
		})
		if err != nil {
			return nil, err
		}
	}
	still := open[:0]
	known := map[string]bool{}
	for _, override := range open {
		if closed[override.ID] {
			continue
		}
		fresh, err := db.Select[bool](ctx, `select released_at is null from public.overrides where id = ?`, override.ID)
		if err != nil {
			return nil, err
		}
		if len(fresh) > 0 && fresh[0] {
			still = append(still, override)
			known[strconv.FormatInt(override.DeviceID, 10)+"|"+override.ParameterUUID] = true
		}
	}
	var atBuilding []pointState
	for _, state := range states {
		if !known[state.key()] && state.Value != nil && (state.Quality == "good" || state.Quality == "stale") && !state.Uncertain && !sameSetting(state.Value, state.Automatic) {
			atBuilding = append(atBuilding, state)
		}
	}

	return overrideViews(ctx, in, still, atBuilding)
}

// readTime is when the platform had a reading, which is the clock an override's own
// times are on.
func readTime(value php.Value) (time.Time, bool) {
	text, isText := value.(string)
	if !isText {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, text)

	return at, err == nil
}

// pointStates is Overrides::states: each override point of the organization's collected
// devices, in the order of their names and of the point map, with what it reads now.
func pointStates(ctx context.Context, organization int64, organizationUUID string, only *int64) ([]pointState, error) {
	where := `d.organization_id = ? and d.applied_configuration_uuid is not null`
	args := []any{organization}
	if only != nil {
		where += ` and d.id = ?`
		args = append(args, *only)
	}
	devices, err := db.Select[struct {
		ID                  int64
		UUID                string
		Name                string
		Profile             *string
		AppliedRevisionUUID *string
	}](ctx, `select d.id, d.uuid::text as uuid, d.name,
			(select k.definition->>'profile_canonical_json' from public.device_configurations k where k.device_id = d.id and k.uuid = d.applied_configuration_uuid limit 1) as profile,
			a.applied_revision_uuid::text as applied_revision_uuid
		from public.devices d
		join public.device_installations i on i.device_id = d.id and i.ended_at is null
		join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id
		join public.device_adapters a on a.id = c.device_adapter_id and a.adapter_connection_id is not null
		where `+where+` order by d.name, d.id limit 2000`, args...)
	if err != nil {
		return nil, err
	}
	maps := map[string][]keyedPoint{}
	var found []pointState
	for _, device := range devices {
		revision := ""
		if device.AppliedRevisionUUID != nil {
			revision = *device.AppliedRevisionUUID
		}
		points, cached := maps[revision]
		if !cached {
			pointMap, err := appliedPointMap(ctx, device.AppliedRevisionUUID, false)
			if err != nil {
				return nil, err
			}
			points = pointsInOrder(pointMap)
			maps[revision] = points
		}
		parameters := parametersOf(device.Profile)
		for _, point := range points {
			command := firstWhere(parameters, "key", point.key)
			state := firstWhere(parameters, "key", point.StateKey)
			if command == nil || state == nil {
				continue
			}
			name := point.key
			if label, has := command.Get("label"); has && label != nil {
				name = rules.String(label)
			}
			display, _ := php.ObjectOf(lookupPath(command, "display"))
			found = append(found, pointState{DeviceID: device.ID, DeviceUUID: device.UUID, DeviceName: device.Name,
				ParameterUUID: rules.String(lookupPath(command, "uuid")), ParameterKey: point.key, ParameterName: name,
				StateUUID: rules.String(lookupPath(state, "uuid")), Display: display, Automatic: point.Automatic})
		}
	}

	// What the points read, a hundred devices at a time; a runtime that cannot say
	// invents nothing, and what the platform made is still listed.
	var asked []string
	for _, state := range found {
		if !slices.Contains(asked, state.DeviceUUID) {
			asked = append(asked, state.DeviceUUID)
		}
	}
	for chunk := range slices.Chunk(asked, 100) {
		devicesParam := strings.Join(chunk, ",")
		answer, refused, err := runtime.Get(ctx, "/internal/measurements/latest-batch", []runtime.Param{
			{Name: "organization_uuid", Value: &organizationUUID}, {Name: "devices", Value: &devicesParam}})
		if err != nil || refused != nil {
			continue
		}
		for i, state := range found {
			if !slices.Contains(chunk, state.DeviceUUID) {
				continue
			}
			readings, _ := lookupPath(answer, "data", state.DeviceUUID, "data").(php.List)
			for _, item := range readings {
				reading, isArray := php.ObjectOf(item)
				if !isArray || rules.String(lookupPath(reading, "parameter_uuid")) != state.StateUUID {
					continue
				}
				value := lookupPath(reading, "value")
				if !scalar(value) {
					break
				}
				found[i].Value, found[i].Quality, found[i].ObservedAt = value, lookupPath(reading, "quality"), lookupPath(reading, "observed_at")
				found[i].Uncertain = lookupPath(reading, "uncertain") == true
				found[i].ReadAt = lookupPath(reading, "received_at")
				if found[i].ReadAt == nil {
					found[i].ReadAt = found[i].ObservedAt
				}

				break
			}
		}
	}

	return found, nil
}

// scalar is PHP's is_scalar of a decoded JSON value.
func scalar(value php.Value) bool {
	switch value.(type) {
	case nil, php.List, *php.Object:
		return false
	}

	return true
}

// keyedPoint is an override point with the key of its reading.
type keyedPoint struct {
	key string
	overridePoint
}

// pointsInOrder is pointsOf in the point map's order.
func pointsInOrder(pointMap *php.Object) []keyedPoint {
	points := pointsOf(pointMap)
	var ordered []keyedPoint
	readings, _ := php.ObjectOf(lookupPath(pointMap, "readings"))
	if readings == nil {
		return nil
	}
	for _, at := range readings.Keys {
		key := rules.String(lookupPath(readings.Values[at], "key"))
		if point, has := points[key]; has && !slices.ContainsFunc(ordered, func(p keyedPoint) bool { return p.key == key }) {
			ordered = append(ordered, keyedPoint{key, point})
		}
	}

	return ordered
}

type overrideDevice struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

type overridePerson struct {
	UserID int64  `json:"user_id"`
	Name   string `json:"name"`
}

type overrideAutomation struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// overrideViews are Overrides::views: the platform's overrides, then the points changed
// at the building.
func overrideViews(ctx context.Context, in *access.Context, rows []overrideRow, atBuilding []pointState) ([]map[string]any, error) {
	command, others := in.Can(authorization.DeviceCommand), in.Can(authorization.DeviceReleaseOverride)
	var people, workflows []int64
	for _, row := range rows {
		for _, id := range []*int64{row.MadeBy, row.ReleasedBy} {
			if id != nil && !slices.Contains(people, *id) {
				people = append(people, *id)
			}
		}
		if row.AutomationWorkflowID != nil {
			workflows = append(workflows, *row.AutomationWorkflowID)
		}
	}
	names := map[int64]string{}
	if len(people) > 0 {
		found, err := db.Select[struct {
			ID   int64
			Name string
		}](ctx, `select id, name from public.users where id = any(?)`, people)
		if err != nil {
			return nil, err
		}
		for _, one := range found {
			names[one.ID] = one.Name
		}
	}
	automations := map[int64]overrideAutomation{}
	if len(workflows) > 0 {
		found, err := db.Select[struct {
			ID   int64
			UUID string
			Name string
		}](ctx, `select id, uuid::text as uuid, name from public.automation_workflows where id = any(?) and deleted_at is null`, workflows)
		if err != nil {
			return nil, err
		}
		for _, one := range found {
			automations[one.ID] = overrideAutomation{UUID: one.UUID, Name: one.Name}
		}
	}
	person := func(id *int64) *overridePerson {
		if id == nil {
			return nil
		}
		name, known := names[*id]
		if !known {
			name = "Former user"
		}

		return &overridePerson{UserID: *id, Name: name}
	}
	// A device's parameters, from its applied configuration.
	parameters := map[int64]php.List{}
	parameter := func(row overrideRow) (*php.Object, error) {
		list, cached := parameters[row.DeviceID]
		if !cached {
			var profile *string
			if row.AppliedConfiguration != nil {
				found, err := db.Select[*string](ctx, `select definition->>'profile_canonical_json' from public.device_configurations where device_id = ? and uuid = ? limit 1`,
					row.DeviceID, *row.AppliedConfiguration)
				if err != nil {
					return nil, err
				}
				if len(found) > 0 {
					profile = found[0]
				}
			}
			list = parametersOf(profile)
			parameters[row.DeviceID] = list
		}

		return firstWhere(list, "uuid", row.ParameterUUID), nil
	}

	views := make([]map[string]any, 0, len(rows)+len(atBuilding))
	for _, row := range rows {
		found, err := parameter(row)
		if err != nil {
			return nil, err
		}
		label := row.ParameterKey
		var display *php.Object
		if found != nil {
			if given, has := found.Get("label"); has && given != nil {
				label = rules.String(given)
			}
			display, _ = php.ObjectOf(lookupPath(found, "display"))
		}
		value, automatic := stored(&row.Value), stored(&row.Automatic)
		var automation *overrideAutomation
		if row.AutomationWorkflowID != nil {
			if known, has := automations[*row.AutomationWorkflowID]; has {
				automation = &known
			}
		}
		mine := row.MadeBy != nil && *row.MadeBy == in.User.ID
		views = append(views, map[string]any{
			"uuid": row.UUID, "made": "platform", "device": overrideDevice{row.DeviceUUID, row.DeviceName},
			"parameter_uuid": row.ParameterUUID, "parameter_key": row.ParameterKey, "parameter_name": label,
			"value": json.RawMessage(php.Encode(value)), "automatic": json.RawMessage(php.Encode(automatic)),
			"value_label": stateLabel(display, value), "automatic_label": stateLabel(display, automatic),
			"made_by": person(row.MadeBy), "automation": automation, "command_uuid": row.CommandUUID,
			"started_at": api.Stamp(row.StartedAt), "seen_at": nil, "release_at": api.StampOrNull(row.ReleaseAt),
			"releasing":         row.ReleaseCommandID != nil && row.ReleaseFailedAt == nil && row.ReleasedAt == nil,
			"release_failed_at": api.StampOrNull(row.ReleaseFailedAt), "release_failure": row.ReleaseFailure,
			"released_at": api.StampOrNull(row.ReleasedAt), "ended": row.Ended, "released_by": person(row.ReleasedBy),
			"can_release": row.ReleasedAt == nil && ((mine && command) || (!mine && others)),
		})
	}
	for _, state := range atBuilding {
		views = append(views, map[string]any{
			"uuid": nil, "made": "building", "device": overrideDevice{state.DeviceUUID, state.DeviceName},
			"parameter_uuid": state.ParameterUUID, "parameter_key": state.ParameterKey, "parameter_name": state.ParameterName,
			"value": json.RawMessage(php.Encode(state.Value)), "automatic": json.RawMessage(php.Encode(state.Automatic)),
			"value_label": stateLabel(state.Display, state.Value), "automatic_label": stateLabel(state.Display, state.Automatic),
			"made_by": nil, "automation": nil, "command_uuid": nil,
			"started_at": nil, "seen_at": json.RawMessage(php.Encode(state.ObservedAt)), "release_at": nil, "releasing": false,
			"release_failed_at": nil, "release_failure": nil, "released_at": nil, "ended": nil, "released_by": nil,
			// Nobody of the platform made it: whoever may command the device may put it back.
			"can_release": command,
		})
	}

	return views, nil
}

// stateLabel is StateLabels::for: the label a parameter gives a value, or null.
func stateLabel(display *php.Object, value php.Value) *string {
	if value == nil || display == nil {
		return nil
	}
	states, _ := lookupPath(display, "states").(php.List)
	for _, item := range states {
		state, isArray := php.ObjectOf(item)
		if !isArray {
			continue
		}
		label, isText := lookupPath(state, "label").(string)
		if !isText || strings.TrimSpace(label) == "" {
			continue
		}
		known := lookupPath(state, "value")
		_, knownBool := known.(bool)
		_, valueBool := value.(bool)
		x, xNumeric := numericValue(known)
		y, yNumeric := numericValue(value)
		same := identical(known, value)
		if !knownBool && !valueBool && xNumeric && yNumeric {
			same = x == y
		}
		if same {
			return &label
		}
	}

	return nil
}

// numericValue is PHP's is_numeric and float cast of a decoded value.
func numericValue(value php.Value) (float64, bool) {
	if number, isNumber := numberOf(value); isNumber {
		return number, true
	}
	text, isText := value.(string)
	if !isText {
		return 0, false
	}
	number, err := strconv.ParseFloat(strings.TrimLeft(strings.TrimRight(text, " \t\n\r\v\f"), " \t\n\r\v\f"), 64)

	return number, err == nil && strings.TrimRight(text, " \t\n\r\v\f") == text
}

/* -------------------------------------------------------------- putting one back */

// releaseOverride is Overrides::release: the automatic value, sent as the person's own
// command. It works for an override made at the building too, which has no row.
func releaseOverride(ctx context.Context, in *access.Context, parameterUUID string) (commandRow, error) {
	device := in.Device.ID
	configurations, err := db.Select[struct {
		ID   int64
		UUID string
	}](ctx, `select k.id, k.uuid::text as uuid from public.device_configurations k join public.devices d on d.id = k.device_id
		where k.device_id = ? and k.uuid = d.applied_configuration_uuid limit 1`, device)
	if err != nil {
		return commandRow{}, err
	}
	if len(configurations) == 0 {
		return commandRow{}, refuse(api.Message(http.StatusConflict, "The device has no applied configuration."))
	}
	configuration := configurations[0]
	open, err := openOverrideOf(ctx, device, parameterUUID, false)
	if err != nil {
		return commandRow{}, err
	}
	points, err := overridePoints(ctx, device)
	if err != nil {
		return commandRow{}, err
	}
	key, _, err := parameterKeyOf(ctx, configuration.ID, parameterUUID)
	if err != nil {
		return commandRow{}, err
	}
	point, isPoint := points[key]
	if !isPoint && open == nil {
		return commandRow{}, refuse(api.Message(http.StatusUnprocessableEntity, "This parameter is not an override point."))
	}
	automatic := point.Automatic
	if !isPoint {
		automatic = stored(&open.Automatic)
	}
	if refused, err := authorizeOverrideCommand(ctx, in, device, parameterUUID, automatic); err != nil {
		return commandRow{}, err
	} else if refused != nil {
		return commandRow{}, refuse(refused)
	}
	command, err := sendCommand(ctx, device, commandValues{ConfigurationUUID: configuration.UUID, ParameterUUID: parameterUUID,
		IdempotencyKey: str.UUID(), Value: automatic}, in.User.ID)
	if err != nil {
		return commandRow{}, err
	}
	if open != nil {
		err = audit.Record(ctx, audit.Entry{Action: "override.release_asked", Organization: &open.OrganizationID, Actor: &in.User.ID, SubjectUUID: open.UUID,
			Details: map[string]any{"device_uuid": in.Device.UUID, "parameter_key": open.ParameterKey, "command_uuid": command.UUID}})
	}

	return command, err
}

/* ----------------------------------------------------------- the timed release */

// ReleaseDueOverrides is Overrides::releaseDue: the overrides whose duration ended are
// put back, one command each, sent once (FR-019, FR-020), and releases whose outcome
// never arrived are settled. It returns how many releases were sent.
func ReleaseDueOverrides(ctx context.Context) (int, error) {
	now := commandNow(ctx)
	due, err := db.Select[int64](ctx, `select id from public.overrides where released_at is null and release_at is not null and release_at <= ?
		and release_command_id is null and release_failed_at is null order by release_at, id limit 500`, now)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, id := range due {
		released, err := releaseOne(ctx, id)
		if err != nil {
			return sent, err
		}
		if released {
			sent++
		}
	}
	// A release whose outcome the runtime never reported becomes uncertain once its
	// deadline passed, as any command does, and then counts as not released.
	waiting, err := db.Select[struct {
		DeviceID         int64
		ReleaseCommandID int64
	}](ctx, `select device_id, release_command_id from public.overrides where released_at is null and release_command_id is not null and release_failed_at is null order by id limit 500`)
	if err != nil {
		return sent, err
	}
	for _, override := range waiting {
		err := db.Transaction(ctx, func(ctx context.Context) error {
			found, err := db.Select[commandDevice](ctx, `select `+commandDeviceColumns+` from public.devices d where d.id = ? for update`, override.DeviceID)
			if err != nil || len(found) == 0 {
				return err
			}
			if err := expireCommands(ctx, found[0]); err != nil {
				return err
			}
			status, err := db.Select[string](ctx, `select status from public.device_commands where id = ?`, override.ReleaseCommandID)
			if err != nil || len(status) == 0 || !slices.Contains(settledStatuses, status[0]) {
				return err
			}

			return settleOverride(ctx, override.ReleaseCommandID)
		})
		if err != nil {
			return sent, err
		}
	}

	return sent, nil
}

// NextDueOverride is when the next override falls due, among those still waiting for
// their time; nil when none does.
func NextDueOverride(ctx context.Context) (*time.Time, error) {
	next, err := db.Select[*time.Time](ctx, `select min(release_at) from public.overrides where released_at is null and release_at is not null and release_at > ?
		and release_command_id is null and release_failed_at is null`, commandNow(ctx))
	if err != nil || len(next) == 0 {
		return nil, err
	}

	return next[0], nil
}

// releaseOne sends one override's release, or marks it failed with the reason.
func releaseOne(ctx context.Context, id int64) (bool, error) {
	released := false
	err := db.Transaction(ctx, func(ctx context.Context) error {
		// The device first, as everything that settles its commands and overrides locks it.
		// Taken after the override it could deadlock with one of those, and the release that
		// lost would count as refused.
		of, err := db.SelectOne[int64](ctx, `select device_id from public.overrides where id = ?`, id)
		if err != nil {
			return err
		}
		if _, err := lockDevice(ctx, of); err != nil {
			return err
		}
		locked, err := db.Select[openOverride](ctx, `select id, uuid::text as uuid, organization_id, made_by, automatic::text as automatic, parameter_key,
			release_command_id, release_failed_at, release_at from public.overrides where id = ? and released_at is null for update`, id)
		if err != nil || len(locked) == 0 {
			return err
		}
		open := locked[0]
		now := commandNow(ctx)
		if open.ReleaseCommandID != nil || open.ReleaseFailedAt != nil || open.ReleaseAt == nil || open.ReleaseAt.After(now) {
			return nil
		}
		device, err := db.SelectOne[struct {
			ID                   int64
			UUID                 string
			Name                 string
			AppliedConfiguration *string
			CommandBy            *int64
		}](ctx, `select d.id, d.uuid::text as uuid, d.name, d.applied_configuration_uuid::text as applied_configuration,
				(select c.created_by from public.device_commands c where c.id = o.device_command_id) as command_by
			from public.overrides o join public.devices d on d.id = o.device_id where o.id = ?`, id)
		if err != nil {
			return err
		}
		actor := int64(0)
		if open.MadeBy != nil {
			actor = *open.MadeBy
		} else if device.CommandBy != nil {
			actor = *device.CommandBy
		}
		origin := "override_release"
		configuration := ""
		if device.AppliedConfiguration != nil {
			configuration = *device.AppliedConfiguration
		}
		parameter, err := db.SelectOne[string](ctx, `select parameter_uuid::text from public.overrides where id = ?`, id)
		if err != nil {
			return err
		}
		// A savepoint of its own: a refusal undoes what preparing the command wrote, and
		// the mark below still commits.
		command, err := sendCommand(ctx, device.ID, commandValues{ConfigurationUUID: configuration, ParameterUUID: parameter,
			IdempotencyKey: releaseKey(open.UUID, open.ReleaseAt), Value: stored(&open.Automatic), Origin: &origin}, actor)
		if err != nil {
			why := refusalWords(err)
			if answerOf(err) == nil {
				slog.ErrorContext(ctx, "an override's release could not be sent", "override", open.UUID, "error", err)
			}

			return releaseFailed(ctx, open, device.ID, device.UUID, device.Name, why, commandNow(ctx))
		}
		// Already on automatic settles at once, and has closed the override.
		if _, err := db.Exec(ctx, `update public.overrides set release_command_id = ?, updated_at = ? where id = ? and released_at is null`, command.ID, commandNow(ctx), id); err != nil {
			return err
		}
		released = true

		return audit.Record(ctx, audit.Entry{Action: "override.release_sent", Organization: &open.OrganizationID, SubjectUUID: open.UUID,
			Details: map[string]any{"device_uuid": device.UUID, "parameter_key": open.ParameterKey, "command_uuid": command.UUID, "for_user_id": open.MadeBy}})
	})

	return released, err
}

// releaseKey is the idempotency key of an override's release: one command an override
// and a release time, however often the job runs.
func releaseKey(override string, releaseAt *time.Time) string {
	at := ""
	if releaseAt != nil {
		at = strconv.FormatInt(releaseAt.Unix(), 10)
	}
	sum := md5.Sum([]byte("override-release:" + override + ":" + at))
	hash := hex.EncodeToString(sum[:])

	return hash[0:8] + "-" + hash[8:12] + "-4" + hash[13:16] + "-8" + hash[17:20] + "-" + hash[20:32]
}

// refusalWords is Overrides::words: what a refused release says, in the refusal's words.
func refusalWords(err error) string {
	message := ""
	if refused := answerOf(err); refused != nil {
		var body struct {
			Message any                 `json:"message"`
			Errors  map[string][]string `json:"errors"`
		}
		if json.Unmarshal(refused.Body, &body) == nil {
			message, _ = body.Message.(string)
			if len(body.Errors) > 0 {
				// The first field's first message, as the validator listed them.
				message = firstError(refused.Body)
			}
		}
	}
	if message == "" {
		message = "The release could not be sent."
	}

	return php.Limit(message, 480)
}

// firstError is the first message of a validation refusal's errors, in their order.
func firstError(body []byte) string {
	decoded, _ := php.Decode(body)
	errors, _ := php.ObjectOf(lookupPath(decoded, "errors"))
	if errors == nil {
		return ""
	}
	for _, key := range errors.Keys {
		if list, isList := errors.Values[key].(php.List); isList && len(list) > 0 {
			return rules.String(list[0])
		}
	}

	return ""
}

/* ------------------------------------------------------------------ the routes */

// Overrides answers GET /v1/organizations/{organization}/overrides: the open overrides,
// or with `state=ended` the last hundred that ended.
func Overrides(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	// What the query asks, as Laravel's middleware leaves it.
	fields := php.NewObject()
	for name, values := range r.URL.Query() {
		fields.Set(name, trimmedValue(values[len(values)-1]))
	}
	if invalid := rules.Validate(fields, [][2]string{{"state", "sometimes|in:open,ended"}}); invalid.Any() {
		return invalid.Response()
	}
	state, _ := fields.Get("state")
	views, err := listOverrides(r.Context(), in, nil, state == "ended")
	if err != nil {
		return web.Fail(err)
	}
	duration, err := db.SelectOne[string](r.Context(), `select override_default_duration from public.organizations where id = ?`, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": views, "meta": map[string]any{"default_duration": duration, "durations": overrideDurations}})
}

// DeviceOverrides answers GET .../devices/{device}/overrides.
func DeviceOverrides(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	views, err := listOverrides(r.Context(), in, &in.Device.ID, false)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": views})
}

// ReleaseOverride answers POST .../devices/{device}/overrides/release.
func ReleaseOverride(r *web.Request) *web.Response {
	in, refused := commanding(r)
	if refused != nil {
		return refused
	}
	fields := commandFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"parameter_uuid", "required|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	parameter, _ := fields.Get("parameter_uuid")
	command, err := releaseOverride(r.Context(), in, rules.String(parameter))

	return commandAnswer(r, http.StatusCreated, command, err)
}

// UpdateOverrideDuration answers PUT /v1/organizations/{organization}/settings/override-duration:
// the duration an override is offered first (FR-019).
func UpdateOverrideDuration(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := access.Authorize(r.Context(), authorization.DeviceManage); refused != nil {
		return refused
	}
	fields := commandFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"default_duration", "required|in:" + strings.Join(overrideDurations, ",")}}); invalid.Any() {
		return invalid.Response()
	}
	given, _ := fields.Get("default_duration")
	duration := rules.String(given)
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		before, err := db.SelectOne[string](ctx, `select override_default_duration from public.organizations where id = ? for update`, in.OrganizationID)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.organizations set override_default_duration = ?, updated_at = ? where id = ?`, duration, commandNow(ctx), in.OrganizationID); err != nil {
			return err
		}
		entry := audit.Entry{Action: "organization.override_duration.updated", Organization: &in.OrganizationID, Actor: &in.User.ID,
			Subject: &audit.Subject{Type: php.Organization, ID: in.OrganizationID, UUID: in.OrganizationUUID, Name: in.OrganizationName},
			Details: map[string]any{"default_duration": duration}}
		if before != duration {
			entry.Changed, entry.Old = map[string]any{"default_duration": duration}, map[string]any{"default_duration": before}
		}

		return audit.Record(ctx, entry)
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": map[string]any{"default_duration": duration, "durations": overrideDurations}})
}
