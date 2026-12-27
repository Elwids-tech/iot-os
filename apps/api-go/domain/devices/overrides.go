package devices

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
)

// What is out of automatic, by whom and until when (spec 040 FR-018 to FR-021), as the
// PHP application's Overrides and BuildingWrites keep it.
//
// An override point is a command point whose map names the value that means automatic.
// A command observed off that value opens an override; one observed on it closes it.

// settledCommand and lostCommand are the outcomes that start or end an override, and
// those that do not.
var (
	settledCommand = []string{"observed", "already_at_target"}
	lostCommand    = []string{"failed", "timed_out", "uncertain", "cancelled"}
)

// morningHour is when "the next morning" ends where the device is.
const morningHour = 6

/* -------------------------------------------------------------- building writes */

// collectedThrough is the data source a device is collected through, when it is
// collected from a building's server.
type collectedThrough struct {
	AdapterID           int64
	ConnectionID        int64
	AppliedRevisionUUID *string
}

// adapterOf is BuildingWrites::adapterOf.
func adapterOf(ctx context.Context, device int64) (*collectedThrough, error) {
	found, err := db.Select[collectedThrough](ctx, `select a.id as adapter_id, a.adapter_connection_id as connection_id, a.applied_revision_uuid::text as applied_revision_uuid
		from public.device_installations i
		join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id
		join public.device_adapters a on a.id = c.device_adapter_id
		where i.device_id = ? and i.ended_at is null and a.adapter_connection_id is not null
		order by i.id limit 1`, device)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// appliedPointMap is the point map of the data source's applied revision.
func appliedPointMap(ctx context.Context, revision *string, opcuaOnly bool) (*php.Object, error) {
	if revision == nil {
		return php.NewObject(), nil
	}
	found, err := db.Select[string](ctx, `select definition::text from public.device_adapter_revisions where uuid = ?`, *revision)
	if err != nil || len(found) == 0 {
		return php.NewObject(), err
	}
	definition, _ := php.Decode([]byte(found[0]))
	source := lookupPath(definition, "source")
	if opcuaOnly {
		if kind, _ := lookupPath(source, "type").(string); kind != "opcua" {
			return php.NewObject(), nil
		}
	}
	pointMap, _ := php.ObjectOf(lookupPath(source, "point_map"))
	if pointMap == nil {
		pointMap = php.NewObject()
	}

	return pointMap, nil
}

// lookupPath is `$value['a']['b']` of decoded JSON, nil where it leads nowhere.
func lookupPath(value php.Value, keys ...string) php.Value {
	for _, key := range keys {
		object, isArray := php.ObjectOf(value)
		if !isArray {
			return nil
		}
		value, _ = object.Get(key)
	}

	return value
}

// mapCommands is PointMaps::commands: the command of each reading that has one, by key.
func mapCommands(pointMap *php.Object) map[string]*php.Object {
	commands := map[string]*php.Object{}
	readings, _ := pointMap.Get("readings")
	list, _ := php.ObjectOf(readings)
	if list == nil {
		return commands
	}
	for _, key := range list.Keys {
		reading, _ := php.ObjectOf(list.Values[key])
		if reading == nil {
			continue
		}
		command, _ := php.ObjectOf(lookupPath(reading, "command"))
		if command != nil {
			commands[rules.String(lookupPath(reading, "key"))] = command
		}
	}

	return commands
}

// writingRefusal is why a command through the connection cannot be sent, outermost
// switch first; nil when it can.
func writingRefusal(ctx context.Context, connection int64) (map[string]string, error) {
	found, err := db.Select[struct {
		Name         string
		Organization bool
		Enabled      bool
		SignIn       bool
	}](ctx, `select c.name, coalesce(o.building_writes_enabled, false) as organization, c.write_enabled as enabled, c.write_identity is not null as sign_in
		from public.adapter_connections c left join public.organizations o on o.id = c.organization_id where c.id = ?`, connection)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, refuse(api.Message(http.StatusNotFound, "No query results for model [App\\Domain\\DeviceAdapters\\Models\\AdapterConnection]."))
	}
	switches := found[0]
	platform, err := platformsettings.WritesToBuildings(ctx)
	if err != nil {
		return nil, err
	}
	switch {
	case !platform:
		return map[string]string{"reason": "deployment_off", "message": "Writing to a building is turned off for this platform. The platform operator turns it on."}, nil
	case !switches.Organization:
		return map[string]string{"reason": "organization_off", "message": "Writing to a building is turned off for this organization. Platform staff turn it on."}, nil
	case !switches.SignIn:
		return map[string]string{"reason": "no_write_sign_in", "message": "The connection " + switches.Name + " has no write sign-in."}, nil
	case !switches.Enabled:
		return map[string]string{"reason": "connection_off", "message": "Writing is turned off on the connection " + switches.Name + "."}, nil
	}

	return nil, nil
}

// ensureBuildingWrites is BuildingWrites::ensure: a command to a collected device is
// refused unless writing is on three times over, the deployed map marks the reading as a
// command and the value is inside its limits. A device that is not collected passes.
func ensureBuildingWrites(ctx context.Context, device int64, parameter *php.Object, value php.Value) error {
	adapter, err := adapterOf(ctx, device)
	if err != nil || adapter == nil {
		return err
	}
	refusal, err := writingRefusal(ctx, adapter.ConnectionID)
	if err != nil {
		return err
	}
	if refusal != nil {
		return refuse(web.JSON(refusal).WithStatus(http.StatusConflict))
	}

	return insideMap(ctx, adapter, parameter, value)
}

// insidePointMap is BuildingWrites::ensureAllowed: a value the deployed point map does
// not allow is refused, whatever the switches say. A device that is not collected passes.
func insidePointMap(ctx context.Context, device int64, parameter *php.Object, value php.Value) error {
	adapter, err := adapterOf(ctx, device)
	if err != nil || adapter == nil {
		return err
	}

	return insideMap(ctx, adapter, parameter, value)
}

// insideMap is BuildingWrites::ensureInside.
func insideMap(ctx context.Context, adapter *collectedThrough, parameter *php.Object, value php.Value) error {
	pointMap, err := appliedPointMap(ctx, adapter.AppliedRevisionUUID, false)
	if err != nil {
		return err
	}
	key, _ := parameter.Get("key")
	command := mapCommands(pointMap)[rules.String(key)]
	if command == nil {
		return refuse(web.JSON(map[string]string{"reason": "not_a_command_point", "message": "The deployed point map does not mark this reading as a command."}).WithStatus(http.StatusConflict))
	}
	limits, hasLimits := command.Get("limits")
	states, hasStates := command.Get("states")
	inside := true
	switch {
	case hasLimits && limits != nil:
		bounds, _ := limits.(php.List)
		number, isNumber := numberOf(value)
		low, _ := numberOf(index(bounds, 0))
		high, _ := numberOf(index(bounds, 1))
		inside = isNumber && number >= low && number <= high
		if !inside {
			return invalidValue("value", "Send a value from "+rules.String(index(bounds, 0))+" to "+rules.String(index(bounds, 1))+".")
		}
	case hasStates && states != nil:
		_, isInt := value.(php.Int)
		list, _ := states.(php.List)
		inside = isInt && slices.ContainsFunc(list, func(state php.Value) bool { return state == value })
		if !inside {
			return invalidValue("value", "Send one of the states this point may be set to.")
		}
	}

	return nil
}

func index(list php.List, i int) php.Value {
	if i < len(list) {
		return list[i]
	}

	return nil
}

// numberOf is a value that is an int or a float, as a number.
func numberOf(value php.Value) (float64, bool) {
	switch value := value.(type) {
	case php.Int:
		return float64(value), true
	case php.Float:
		return float64(value), true
	}

	return 0, false
}

/* --------------------------------------------------------------------- overrides */

// overridePoint is an override point of a device: its automatic value and the reading
// it reads back on.
type overridePoint struct {
	Automatic php.Value
	StateKey  string
}

// pointsOf is Overrides::pointsOf.
func pointsOf(pointMap *php.Object) map[string]overridePoint {
	points := map[string]overridePoint{}
	for key, command := range mapCommands(pointMap) {
		override, _ := php.ObjectOf(lookupPath(command, "override"))
		if override == nil {
			continue
		}
		automatic, has := override.Get("automatic")
		if !has {
			continue
		}
		stateKey := key
		if state, set := command.Get("state_key"); set && state != nil {
			stateKey = rules.String(state)
		}
		points[key] = overridePoint{Automatic: automatic, StateKey: stateKey}
	}

	return points
}

// overridePoints is Overrides::points: none for a device that is not collected from a
// building's server.
func overridePoints(ctx context.Context, device int64) (map[string]overridePoint, error) {
	adapter, err := adapterOf(ctx, device)
	if err != nil || adapter == nil {
		return map[string]overridePoint{}, err
	}
	pointMap, err := appliedPointMap(ctx, adapter.AppliedRevisionUUID, true)
	if err != nil {
		return nil, err
	}

	return pointsOf(pointMap), nil
}

// sameSetting is Overrides::same: 0 and 0.0 are the same setting, 0 and false are not.
func sameSetting(a, b php.Value) bool {
	x, aNumber := numberOf(a)
	y, bNumber := numberOf(b)
	if aNumber && bNumber {
		return x == y
	}

	return identical(a, b)
}

// parameterKeyOf is the key of a configuration's parameter.
func parameterKeyOf(ctx context.Context, configuration int64, parameterUUID string) (string, bool, error) {
	found, err := db.Select[*string](ctx, `select definition->>'profile_canonical_json' from public.device_configurations where id = ?`, configuration)
	if err != nil || len(found) == 0 {
		return "", false, err
	}
	parameter := firstWhere(parametersOf(found[0]), "uuid", parameterUUID)
	if parameter == nil {
		return "", false, nil
	}
	key, has := parameter.Get("key")
	if !has || key == nil {
		return "", false, nil
	}

	return rules.String(key), true, nil
}

// openOverride is an override still open.
type openOverride struct {
	ID               int64
	UUID             string
	OrganizationID   int64
	MadeBy           *int64
	Automatic        string
	ParameterKey     string
	ReleaseCommandID *int64
	ReleaseFailedAt  *time.Time
	ReleaseAt        *time.Time
}

func openOverrideOf(ctx context.Context, device int64, parameterUUID string, lock bool) (*openOverride, error) {
	query := `select id, uuid::text as uuid, organization_id, made_by, automatic::text as automatic, parameter_key, release_command_id, release_failed_at, release_at
		from public.overrides where device_id = ? and parameter_uuid = ? and released_at is null order by id limit 1`
	if lock {
		query += ` for update`
	}
	found, err := db.Select[openOverride](ctx, query, device, parameterUUID)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// authorizeOverrideCommand is Overrides::authorizeCommand: a person's command that would
// release an override somebody else made needs the permission to release others'.
func authorizeOverrideCommand(ctx context.Context, in *access.Context, device int64, parameterUUID string, value php.Value) (*web.Response, error) {
	open, err := openOverrideOf(ctx, device, parameterUUID, false)
	if err != nil || open == nil || (open.MadeBy != nil && *open.MadeBy == in.User.ID) || !sameSetting(value, stored(&open.Automatic)) {
		return nil, err
	}
	if !in.Can(authorization.DeviceReleaseOverride) {
		return web.JSON(map[string]string{"reason": "not_your_override",
			"message": "Somebody else made this override. Releasing it needs the permission to release overrides others made."}).WithStatus(http.StatusForbidden), nil
	}

	return nil, nil
}

// overrideForCommand is Overrides::forCommand: a command that takes an override point off
// automatic lasts as long as asked, or as long as the organization offers first; any
// other command takes no duration.
func overrideForCommand(ctx context.Context, device commandDevice, parameter commandParameter, parameterUUID string, value php.Value, asked *php.Object) (*string, *time.Time, error) {
	points, err := overridePoints(ctx, device.ID)
	if err != nil {
		return nil, nil, err
	}
	key, _ := parameter.Parameter.Get("key")
	point, isPoint := points[rules.String(key)]
	if key == nil || !isPoint || sameSetting(value, point.Automatic) {
		if asked != nil && len(asked.Keys) > 0 {
			return nil, nil, invalidValue("override", "A duration is for a command that takes equipment out of automatic.")
		}

		return nil, nil, nil
	}
	if asked != nil {
		if at, has := asked.Get("release_at"); has {
			parsed, _ := rules.ParseTime(rules.String(at))
			custom, utc := "custom", parsed.UTC().Truncate(time.Second)
			// Kept in whole seconds, and never released before the time asked for.
			if utc.Before(parsed) {
				utc = utc.Add(time.Second)
			}

			return &custom, &utc, nil
		}
	}
	duration := ""
	if asked != nil {
		if chosen, has := asked.Get("duration"); has {
			duration = rules.String(chosen)
		}
	}
	if duration == "" {
		offered, err := db.Select[*string](ctx, `select override_default_duration from public.organizations where id = ?`, device.OrganizationID)
		if err != nil {
			return nil, nil, err
		}
		if len(offered) > 0 && offered[0] != nil {
			duration = *offered[0]
		}
	}
	if !slices.Contains(overrideDurations, duration) {
		duration = "four_hours"
	}
	releaseAt, err := releaseTime(ctx, device, duration, commandNow(ctx))
	if err != nil {
		return nil, nil, err
	}

	return &duration, releaseAt, nil
}

// releaseTime is Overrides::releaseAt: when an override made now with this duration is
// released; nil for until released.
func releaseTime(ctx context.Context, device commandDevice, duration string, now time.Time) (*time.Time, error) {
	var at time.Time
	switch duration {
	case "one_hour":
		at = now.Add(time.Hour)
	case "four_hours":
		at = now.Add(4 * time.Hour)
	case "next_morning":
		zone, err := reportingZone(ctx, device)
		if err != nil {
			return nil, err
		}
		local := now.In(zone)
		morning := time.Date(local.Year(), local.Month(), local.Day(), morningHour, 0, 0, 0, zone)
		if !morning.After(local) {
			morning = time.Date(local.Year(), local.Month(), local.Day()+1, morningHour, 0, 0, 0, zone)
		}
		at = morning.UTC()
	default:
		return nil, nil
	}

	return &at, nil
}

// reportingZone is DeviceAnchors::timezone: the nearest place above the device's entity
// that names a zone, else its site's, else its organization's, else UTC.
func reportingZone(ctx context.Context, device commandDevice) (*time.Location, error) {
	var zone *string
	switch {
	case device.EntityID != nil:
		found, err := db.Select[*string](ctx, `select e.timezone from public.entity_closure c join public.entities e on e.id = c.ancestor_id
			where c.descendant_id = ? and e.timezone is not null order by c.depth limit 1`, *device.EntityID)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			zone = found[0]
		}
	case device.SiteID != nil:
		found, err := db.Select[*string](ctx, `select timezone from public.sites where id = ?`, *device.SiteID)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			zone = found[0]
		}
	}
	if zone == nil {
		found, err := db.Select[*string](ctx, `select timezone from public.organizations where id = ?`, device.OrganizationID)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			zone = found[0]
		}
	}
	if zone == nil {
		return time.UTC, nil
	}
	location, err := time.LoadLocation(*zone)
	if err != nil {
		return time.UTC, nil
	}

	return location, nil
}

// settleOverride is Overrides::settled: after a command reached an outcome, the override
// of its point opens, moves or closes, and a release of the platform's that did not
// arrive is marked. Called inside the transaction that stored the outcome.
func settleOverride(ctx context.Context, commandID int64) error {
	rows, err := commandsWhere(ctx, `c.id = ?`, commandID)
	if err != nil || len(rows) == 0 {
		return err
	}
	command := rows[0]
	open, err := openOverrideOf(ctx, command.DeviceID, command.ParameterUUID, true)
	if err != nil {
		return err
	}
	key, hasKey, err := parameterKeyOf(ctx, command.ConfigurationID, command.ParameterUUID)
	if err != nil {
		return err
	}
	var point *overridePoint
	if hasKey {
		points, err := overridePoints(ctx, command.DeviceID)
		if err != nil {
			return err
		}
		if found, isPoint := points[key]; isPoint {
			point = &found
		}
	}
	if point == nil && open == nil {
		return nil
	}
	var automatic php.Value
	if point != nil {
		automatic = point.Automatic
	} else {
		automatic = stored(&open.Automatic)
	}
	value := stored(&command.Value)
	releases := sameSetting(value, automatic)
	device, err := db.Select[struct {
		UUID           string
		OrganizationID int64
		Name           string
	}](ctx, `select uuid::text as uuid, organization_id, name from public.devices where id = ?`, command.DeviceID)
	if err != nil || len(device) == 0 {
		return err
	}
	now := commandNow(ctx)
	if slices.Contains(lostCommand, command.Status) {
		// Only the platform's own release leaves a mark: a person saw theirs fail.
		if open != nil && releases && open.ReleaseCommandID != nil && *open.ReleaseCommandID == command.ID && open.ReleaseFailedAt == nil {
			why := "The release did not reach an outcome."
			if command.Diagnostic != nil && *command.Diagnostic != "" {
				why = *command.Diagnostic
			}

			return releaseFailed(ctx, *open, command.DeviceID, device[0].UUID, device[0].Name, why, now)
		}

		return nil
	}
	if !slices.Contains(settledCommand, command.Status) {
		return nil
	}
	if releases {
		if open != nil {
			ended, by := "released", command.CreatedBy
			if command.Origin != nil && *command.Origin == "override_release" {
				ended, by = "duration", nil
			}

			return closeOverride(ctx, *open, device[0].UUID, ended, by, now)
		}

		return nil
	}
	encoded := string(php.Encode(value))
	automaticText := string(php.Encode(automatic))
	releaseAt := (*string)(nil)
	if command.OverrideReleaseAt != nil {
		text := api.Stamp(*command.OverrideReleaseAt)
		releaseAt = &text
	}
	details := map[string]any{"device_uuid": device[0].UUID, "value": json.RawMessage(encoded), "release_at": releaseAt}
	if open != nil {
		// The newest command is the override now: its value, its person and its duration.
		if _, err := db.Exec(ctx, `update public.overrides set device_command_id = ?, made_by = ?, automation_workflow_id = ?, value = ?::json, automatic = ?::json,
			release_at = ?, release_command_id = null, release_failed_at = null, release_failure = null, updated_at = ? where id = ?`,
			command.ID, command.CreatedBy, command.AutomationWorkflowID, encoded, automaticText, command.OverrideReleaseAt, now, open.ID); err != nil {
			return err
		}
		if err := clearOverrideAlert(ctx, open.UUID, now); err != nil {
			return err
		}
		details["parameter_key"] = open.ParameterKey

		return audit.Record(ctx, audit.Entry{Action: "override.changed", Organization: &open.OrganizationID, Actor: command.CreatedBy, SubjectUUID: open.UUID, Details: details})
	}
	started := now
	if command.CompletedAt != nil {
		started = *command.CompletedAt
	}
	made, err := db.Select[string](ctx, `insert into public.overrides (uuid, organization_id, device_id, parameter_uuid, parameter_key, device_command_id, made_by, automation_workflow_id,
			value, automatic, started_at, release_at, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, ?::json, ?::json, ?, ?, ?, ?) returning uuid::text`,
		device[0].OrganizationID, command.DeviceID, command.ParameterUUID, key, command.ID, command.CreatedBy, command.AutomationWorkflowID,
		encoded, automaticText, started, command.OverrideReleaseAt, now, now)
	if err != nil {
		return err
	}
	details["parameter_key"] = key

	return audit.Record(ctx, audit.Entry{Action: "override.started", Organization: &device[0].OrganizationID, Actor: command.CreatedBy, SubjectUUID: made[0], Details: details})
}

// closeOverride ends an override, and the alert of a release that failed with it.
func closeOverride(ctx context.Context, open openOverride, deviceUUID, ended string, by *int64, at time.Time) error {
	if _, err := db.Exec(ctx, `update public.overrides set released_at = ?, ended = ?, released_by = ?, updated_at = ? where id = ?`, at, ended, by, commandNow(ctx), open.ID); err != nil {
		return err
	}
	if err := clearOverrideAlert(ctx, open.UUID, commandNow(ctx)); err != nil {
		return err
	}

	return audit.Record(ctx, audit.Entry{Action: "override.ended", Organization: &open.OrganizationID, Actor: by, SubjectUUID: open.UUID,
		Details: map[string]any{"device_uuid": deviceUUID, "parameter_key": open.ParameterKey, "ended": ended}})
}

// overrideUnreleased is Alert::OVERRIDE_UNRELEASED.
const overrideUnreleased = "override_unreleased"

func clearOverrideAlert(ctx context.Context, override string, now time.Time) error {
	_, err := db.Exec(ctx, `update public.automation_alerts set cleared_at = ?, updated_at = ? where kind = ? and episode_key like ? and cleared_at is null`,
		now, now, overrideUnreleased, "override:"+override+":%")

	return err
}

// releaseFailed is Overrides::failed: the platform's release did not arrive, so the
// override stays listed, and the people who can command the device are told (FR-020).
func releaseFailed(ctx context.Context, open openOverride, device int64, deviceUUID, deviceName, why string, now time.Time) error {
	why = php.Limit(why, 480)
	if _, err := db.Exec(ctx, `update public.overrides set release_failed_at = ?, release_failure = ?, updated_at = ? where id = ?`, now, why, now, open.ID); err != nil {
		return err
	}
	at := int64(0)
	if open.ReleaseAt != nil {
		at = open.ReleaseAt.Unix()
	}
	episode := "override:" + open.UUID + ":" + strconv.FormatInt(at, 10)
	created, err := db.Select[struct {
		ID   int64
		UUID string
	}](ctx, `insert into public.automation_alerts (uuid, organization_id, kind, severity, episode, episode_key, subject_device_id, activated_at, cause, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, 'warning', 1, ?, ?, ?, 'release_failed', ?, ?) on conflict (episode_key) do nothing returning id, uuid::text as uuid`,
		open.OrganizationID, overrideUnreleased, episode, device, now, now, now)
	if err != nil {
		return err
	}
	var alertUUID string
	if len(created) > 0 {
		alertUUID = created[0].UUID
		if _, err := db.Exec(ctx, `insert into public.automation_alert_devices (automation_alert_id, device_id) values (?, ?)`, created[0].ID, device); err != nil {
			return err
		}
		organization, err := db.SelectOne[string](ctx, `select uuid::text from public.organizations where id = ?`, open.OrganizationID)
		if err != nil {
			return err
		}
		bell := phpArray("v", php.Int(1), "source", "workflow", "organization_uuid", organization, "alert_uuid", alertUUID, "episode", php.Int(1),
			"transition", "activated", "occurred_at", zulu(now), "kind", overrideUnreleased,
			"subject", phpArray("type", "device", "uuid", deviceUUID, "name", deviceName), "workflow_uuid", nil, "workflow_name", nil,
			"device_uuid", deviceUUID, "device_name", deviceName)
		people, err := commanders(ctx, open.OrganizationID)
		if err != nil {
			return err
		}
		clock := now.UTC().Format(time.DateTime)
		for _, person := range people {
			if _, err := db.Exec(ctx, `insert into public.notifications (id, type, notifiable_type, notifiable_id, data, read_at, created_at, updated_at)
				values (?::uuid, ?, ?, ?, ?::jsonb, null, ?::timestamp, ?::timestamp)`, queue.NewID(), bellType, php.User, person, string(php.Encode(bell)), clock, clock); err != nil {
				return err
			}
		}
	} else {
		alertUUID, err = db.SelectOne[string](ctx, `select uuid::text from public.automation_alerts where episode_key = ?`, episode)
		if err != nil {
			return err
		}
	}

	return audit.Record(ctx, audit.Entry{Action: "override.release_failed", Organization: &open.OrganizationID, SubjectUUID: open.UUID,
		Details: map[string]any{"device_uuid": deviceUUID, "parameter_key": open.ParameterKey, "why": why, "alert_uuid": alertUUID}})
}

// commanders are the organization's members who may command its devices.
func commanders(ctx context.Context, organization int64) ([]int64, error) {
	members, err := db.Select[struct {
		ID           int64
		IsSuperAdmin bool
	}](ctx, `select u.id, u.is_super_admin from public.users u join public.organization_user m on m.user_id = u.id where m.organization_id = ? order by u.id`, organization)
	if err != nil {
		return nil, err
	}
	var allowed []int64
	for _, member := range members {
		if member.IsSuperAdmin {
			allowed = append(allowed, member.ID)

			continue
		}
		held, err := authorization.HeldBy(ctx, member.ID)
		if err != nil {
			return nil, err
		}
		if held.In(organization, authorization.DeviceCommand) {
			allowed = append(allowed, member.ID)
		}
	}

	return allowed, nil
}

/* ------------------------------------------------------------- parameter values */

// validParameterValue is ParameterValue::validate: the value has the parameter's type,
// format and rule.
func validParameterValue(parameter *php.Object, value php.Value) bool {
	kind, _ := parameter.Get("data_type")
	valid := false
	switch kind {
	case "boolean":
		_, valid = value.(bool)
	case "integer":
		whole, isInt := value.(php.Int)
		valid = isInt && whole <= 9007199254740991 && whole >= -9007199254740991
	case "number":
		number, isNumber := numberOf(value)
		valid = isNumber && !math.IsInf(number, 0) && !math.IsNaN(number)
	case "enum", "string":
		text, isText := value.(string)
		valid = isText && len([]rune(text)) <= 65536
	case "timestamp":
		text, isText := value.(string)
		_, parsed := rules.ParseTime(text)
		valid = isText && parsed
	case "bytes":
		text, isText := value.(string)
		valid = isText && strictBase64(text)
	}
	if format, _ := parameter.Get("format"); format == "hex_color" {
		text, isText := value.(string)
		valid = valid && isText && hexColour.MatchString(text)
	}
	if validation, _ := parameter.Get("validation"); valid && rules.Truthy(validation) {
		rule := lookupPath(validation, "rule")
		result, err := evaluate(rule, map[string]php.Value{"value": value})
		valid = err == nil && rules.Truthy(result)
	}

	return valid
}
