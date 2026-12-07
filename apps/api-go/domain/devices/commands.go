package devices

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// Commands to a device (spec 040): a person prepares one, the runtime is asked whether
// the device can take it, and once confirmed it goes on the outbox for the runtime to
// send; an unconfirmed one can be cancelled. The PHP application's CommandController and
// DeviceCommandService.

// answered is a refusal found inside a transaction: the transaction is rolled back and
// the response given as it is.
type answered struct{ res *web.Response }

func (a *answered) Error() string { return "refused" }

func refuse(res *web.Response) error { return &answered{res} }

// answerOf is the response a refusal carries, or nil for any other error.
func answerOf(err error) *web.Response {
	var refusal *answered
	if errors.As(err, &refusal) {
		return refusal.res
	}

	return nil
}

// invalidValue is a ValidationException on one field.
func invalidValue(field, message string) error {
	invalid := &api.Invalid{}
	invalid.Add(field, message)

	return refuse(invalid.Response())
}

// commandRow is a row of `device_commands`.
type commandRow struct {
	ID                   int64
	UUID                 string
	DeviceID             int64
	ConfigurationID      int64
	ConfigurationUUID    string
	ParameterUUID        string
	IdempotencyKey       string
	Value                string
	Status               string
	OutstandingKey       *string
	CreatedBy            *int64
	ConfirmedAt          *time.Time
	ExpiresAt            time.Time
	SentAt               *time.Time
	CompletedAt          *time.Time
	Diagnostic           *string
	Reason               *string
	PreviousValue        *string
	OverrideDuration     *string
	OverrideReleaseAt    *time.Time
	Origin               *string
	CreatedAt            *time.Time
	AutomationWorkflowID *int64
	ApplicationID        *int64
	ActorName            *string
	ApplicationUUID      *string
	ApplicationName      *string
}

const commandColumns = `c.id, c.uuid::text as uuid, c.device_id, c.device_configuration_id as configuration_id,
	(select k.uuid::text from public.device_configurations k where k.id = c.device_configuration_id) as configuration_uuid,
	c.parameter_uuid::text as parameter_uuid, c.idempotency_key::text as idempotency_key, c.value::text as value, c.status, c.outstanding_key,
	c.created_by, c.confirmed_at, c.expires_at, c.sent_at, c.completed_at, c.diagnostic, c.reason, c.previous_value::text as previous_value,
	c.override_duration, c.override_release_at, c.origin, c.created_at, c.automation_workflow_id, c.integration_application_id as application_id,
	(select u.name from public.users u where u.id = c.created_by) as actor_name,
	(select a.uuid::text from public.integration_applications a where a.id = c.integration_application_id) as application_uuid,
	(select a.name from public.integration_applications a where a.id = c.integration_application_id) as application_name`

func commandsWhere(ctx context.Context, where string, args ...any) ([]commandRow, error) {
	return db.Select[commandRow](ctx, `select `+commandColumns+` from public.device_commands c where `+where, args...)
}

// stored is a JSON column as PHP's `json` cast reads it.
func stored(text *string) php.Value {
	if text == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*text))

	return value
}

// commandApplication is the application a person sent a command through (ADR-033).
type commandApplication struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// CommandView is DeviceView::command.
type CommandView struct {
	UUID              string              `json:"uuid"`
	ParameterUUID     string              `json:"parameter_uuid"`
	Value             json.RawMessage     `json:"value"`
	Status            string              `json:"status"`
	ConfirmedAt       *string             `json:"confirmed_at"`
	ExpiresAt         string              `json:"expires_at"`
	SentAt            *string             `json:"sent_at"`
	CompletedAt       *string             `json:"completed_at"`
	Diagnostic        *string             `json:"diagnostic"`
	Reason            *string             `json:"reason"`
	PreviousValue     json.RawMessage     `json:"previous_value"`
	OverrideDuration  *string             `json:"override_duration"`
	OverrideReleaseAt *string             `json:"override_release_at"`
	Origin            *string             `json:"origin"`
	CreatedAt         *string             `json:"created_at"`
	ActorName         string              `json:"actor_name"`
	Application       *commandApplication `json:"application"`
	ConfigurationUUID string              `json:"configuration_uuid"`
}

func (c commandRow) view() CommandView {
	actor := "Former user"
	if c.ActorName != nil {
		actor = *c.ActorName
	}
	var application *commandApplication
	if c.ApplicationUUID != nil {
		application = &commandApplication{UUID: *c.ApplicationUUID, Name: deref(c.ApplicationName)}
	}

	return CommandView{
		UUID: c.UUID, ParameterUUID: c.ParameterUUID, Value: php.Encode(stored(&c.Value)), Status: c.Status,
		ConfirmedAt: api.StampOrNull(c.ConfirmedAt), ExpiresAt: api.Stamp(c.ExpiresAt), SentAt: api.StampOrNull(c.SentAt),
		CompletedAt: api.StampOrNull(c.CompletedAt), Diagnostic: c.Diagnostic, Reason: c.Reason, PreviousValue: php.Encode(stored(c.PreviousValue)),
		OverrideDuration: c.OverrideDuration, OverrideReleaseAt: api.StampOrNull(c.OverrideReleaseAt), Origin: c.Origin,
		CreatedAt: api.StampOrNull(c.CreatedAt), ActorName: actor, Application: application, ConfigurationUUID: c.ConfigurationUUID,
	}
}

func deref(text *string) string {
	if text == nil {
		return ""
	}

	return *text
}

// commandDevice is what commanding a device reads of it.
type commandDevice struct {
	ID                       int64
	UUID                     string
	OrganizationID           int64
	OrganizationUUID         string
	Lifecycle                string
	DeploymentStatus         string
	DeploymentGeneration     int64
	AppliedConfigurationUUID *string
	EntityID                 *int64
	SiteID                   *int64
}

const commandDeviceColumns = `d.id, d.uuid::text as uuid, d.organization_id, (select o.uuid::text from public.organizations o where o.id = d.organization_id) as organization_uuid,
	d.lifecycle, d.deployment_status, d.deployment_generation, d.applied_configuration_uuid::text as applied_configuration_uuid, d.entity_id, d.site_id`

// lockDevice is `Device::whereKey($id)->lockForUpdate()->firstOrFail()`.
func lockDevice(ctx context.Context, id int64) (commandDevice, error) {
	found, err := db.Select[commandDevice](ctx, `select `+commandDeviceColumns+` from public.devices d where d.id = ? for update`, id)
	if err != nil {
		return commandDevice{}, err
	}
	if len(found) == 0 {
		return commandDevice{}, refuse(api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"]."))
	}

	return found[0], nil
}

func (d commandDevice) reported() reportedDevice {
	return reportedDevice{ID: d.ID, UUID: d.UUID, OrganizationID: d.OrganizationID, Lifecycle: d.Lifecycle, DeploymentGeneration: d.DeploymentGeneration,
		AppliedConfigurationUUID: d.AppliedConfigurationUUID}
}

// commandNow is now as the commands' columns keep it: UTC, whole seconds.
func commandNow(ctx context.Context) time.Time { return utcNow(ctx) }

// expireCommands settles the device's commands whose time ran out: an unconfirmed one is
// cancelled at its deadline, a sent one is uncertain ten seconds after it, so the
// runtime's own outcome may still arrive (DeviceCommandService::expire).
func expireCommands(ctx context.Context, device commandDevice) error {
	now := commandNow(ctx)
	due, err := commandsWhere(ctx, `c.device_id = ? and c.outstanding_key is not null
		and ((c.status = 'prepared' and c.expires_at <= ?) or (c.status <> 'prepared' and c.expires_at <= ?)) order by c.id`,
		device.ID, now, now.Add(-10*time.Second))
	if err != nil {
		return err
	}
	for _, command := range due {
		status, diagnostic := "uncertain", "No terminal runtime outcome was received before the deadline. Do not assume the command failed to reach the device."
		if command.Status == "prepared" {
			status, diagnostic = "cancelled", "The unconfirmed request expired."
		}
		if _, err := db.Exec(ctx, `update public.device_commands set status = ?, outstanding_key = null, completed_at = ?, diagnostic = ?, updated_at = ? where id = ?`,
			status, now, diagnostic, now, command.ID); err != nil {
			return err
		}
		// A release of the platform's that reached no outcome leaves its override marked (spec 040 FR-020).
		if err := settleOverride(ctx, command.ID); err != nil {
			return err
		}
		if command.ConfirmedAt != nil {
			if err := journalCommand(ctx, device.reported(), command.ID, now); err != nil {
				return err
			}
		}
	}

	return nil
}

// commandParameter is the applied configuration's parameter a command sets.
type commandParameter struct {
	ConfigurationID   int64
	ConfigurationUUID string
	Parameter         *php.Object
}

func (p commandParameter) text(key string) string {
	value, _ := p.Parameter.Get(key)
	text, _ := value.(string)

	return text
}

// decodedList is a JSON list read from the database.
func decodedList(text *string) php.List {
	if text == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*text))
	list, _ := value.(php.List)

	return list
}

// firstWhere is `collect($list)->firstWhere($key, $value)` for text.
func firstWhere(list php.List, key, value string) *php.Object {
	for _, item := range list {
		if object, isArray := php.ObjectOf(item); isArray {
			if found, _ := object.Get(key); found == value {
				return object
			}
		}
	}

	return nil
}

func parametersOf(profile *string) php.List {
	if profile == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*profile))
	object, _ := php.ObjectOf(value)
	if object == nil {
		return nil
	}
	parameters, _ := object.Get("parameters")
	list, _ := parameters.(php.List)

	return list
}

// commandable checks that the device runs the configuration and that the parameter takes
// a command of this value, from the profile, the building's switches and limits, and the
// parameter's own rules.
func commandable(ctx context.Context, device commandDevice, configurationUUID, parameterUUID string, value php.Value) (commandParameter, error) {
	if device.Lifecycle != "active" || (device.DeploymentStatus != "applied" && device.DeploymentStatus != "failed") ||
		device.AppliedConfigurationUUID == nil || *device.AppliedConfigurationUUID != configurationUUID {
		return commandParameter{}, refuse(api.Message(http.StatusConflict, "The applied device configuration changed or is unavailable."))
	}
	found, err := db.Select[struct {
		ID       int64
		UUID     string
		Profile  *string
		Mappings *string
	}](ctx, `select id, uuid::text as uuid, definition->>'profile_canonical_json' as profile, (definition->'mappings')::text as mappings
		from public.device_configurations where device_id = ? and uuid = ? limit 1`, device.ID, configurationUUID)
	if err != nil {
		return commandParameter{}, err
	}
	if len(found) == 0 {
		return commandParameter{}, refuse(api.Message(http.StatusNotFound, "No query results for model [App\\Domain\\Devices\\Models\\DeviceConfiguration]."))
	}
	configuration := found[0]
	parameter := firstWhere(parametersOf(configuration.Profile), "uuid", parameterUUID)
	mapping := firstWhere(decodedList(configuration.Mappings), "parameter_uuid", parameterUUID)
	var metric php.Value
	if mapping != nil {
		metric, _ = mapping.Get("command_metric")
	}
	if parameter == nil || !truthyKey(parameter, "accepts_command") || !truthyKey(parameter, "reports_state") || !rules.Truthy(metric) {
		return commandParameter{}, refuse(api.Message(http.StatusUnprocessableEntity, "This parameter has no approved state-setting command mapping."))
	}
	if err := ensureBuildingWrites(ctx, device.ID, parameter, value); err != nil {
		return commandParameter{}, err
	}
	if !validParameterValue(parameter, value) {
		return commandParameter{}, invalidValue("value", "The requested value does not satisfy the applied profile’s type, format or validation rule.")
	}

	return commandParameter{ConfigurationID: configuration.ID, ConfigurationUUID: configuration.UUID, Parameter: parameter}, nil
}

func truthyKey(object *php.Object, key string) bool {
	value, _ := object.Get(key)

	return rules.Truthy(value)
}

// commandValues are a command's fields, as the controller validated them.
type commandValues struct {
	ConfigurationUUID string
	ParameterUUID     string
	IdempotencyKey    string
	Value             php.Value
	// Override is the duration asked for, when one was.
	Override *php.Object
	// Origin, Automation and Application are set by the platform, never by the client.
	Origin      *string
	Automation  *int64
	Application *int64
}

// commandFields are the request's fields as Laravel's middleware leaves them: text
// trimmed, blank text null, numbers whole or not as they were sent.
func commandFields(r *web.Request) *php.Object {
	if !r.IsJSON() {
		return php.NewObject()
	}
	body, err := io.ReadAll(r.Body)
	if err != nil || len(bytes.TrimSpace(body)) == 0 {
		return php.NewObject()
	}
	decoded, isJSON := php.Decode(body)
	if !isJSON {
		return php.NewObject()
	}
	fields, isArray := php.ObjectOf(trimmedValue(decoded))
	if !isArray {
		return php.NewObject()
	}

	return fields
}

// trimmedValue is TrimStrings and ConvertEmptyStringsToNull at any depth.
func trimmedValue(value php.Value) php.Value {
	switch value := value.(type) {
	case string:
		if value = strings.Trim(value, " \t\n\r\x00\x0B"); value == "" {
			return nil
		}

		return value
	case php.List:
		for i, item := range value {
			value[i] = trimmedValue(item)
		}
	case *php.Object:
		for key, item := range value.Values {
			value.Values[key] = trimmedValue(item)
		}
	}

	return value
}

// overrideDurations are what a person is offered (Overrides::DURATIONS).
var overrideDurations = []string{"one_hour", "four_hours", "next_morning", "until_released"}

var commandRules = [][2]string{
	{"configuration_uuid", "required|uuid"}, {"parameter_uuid", "required|uuid"}, {"idempotency_key", "required|uuid"}, {"value", "present"},
	{"override", "sometimes|array:duration,release_at|min:1"},
	{"override.duration", "sometimes|prohibits:override.release_at|in:" + strings.Join(overrideDurations, ",")},
	{"override.release_at", "sometimes|date|after:now|before:+31 days"},
}

// commandRequest validates a command's fields and refuses one that would release
// somebody else's override (CommandController::values).
func commandRequest(r *web.Request, in *access.Context, device int64) (commandValues, *web.Response) {
	fields := commandFields(r)
	if invalid := rules.ValidateAt(date.Now(r.Context()), fields, commandRules); invalid.Any() {
		return commandValues{}, invalid.Response()
	}
	text := func(key string) string {
		value, _ := fields.Get(key)
		found, _ := value.(string)

		return found
	}
	values := commandValues{ConfigurationUUID: text("configuration_uuid"), ParameterUUID: text("parameter_uuid"), IdempotencyKey: text("idempotency_key")}
	values.Value, _ = fields.Get("value")
	if override, sent := fields.Get("override"); sent {
		values.Override, _ = php.ObjectOf(override)
		if values.Override == nil {
			values.Override = php.NewObject()
		}
	}
	if refused, err := authorizeOverrideCommand(r.Context(), in, device, values.ParameterUUID, values.Value); err != nil {
		r.Report(err)

		return commandValues{}, api.ServerError()
	} else if refused != nil {
		return commandValues{}, refused
	}

	return values, nil
}

// sender names who sent an outstanding command: the automation, else the person,
// through the application they used.
func sender(ctx context.Context, command commandRow) (string, error) {
	if command.AutomationWorkflowID != nil {
		names, err := db.Select[string](ctx, `select name from public.automation_workflows where id = ?`, *command.AutomationWorkflowID)
		if err != nil {
			return "", err
		}
		if len(names) == 0 {
			return "the automation that was removed", nil
		}

		return "the automation " + names[0], nil
	}
	person := "a former user"
	if command.ActorName != nil {
		person = *command.ActorName
	}
	if command.ApplicationName != nil {
		return person + " through " + *command.ApplicationName, nil
	}

	return person, nil
}

// prepareCommand stores an unconfirmed command once the runtime says the device can
// take it; the same idempotency key again returns the command it made.
func prepareCommand(ctx context.Context, deviceID int64, values commandValues, actor int64) (commandRow, error) {
	var made commandRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		device, err := lockDevice(ctx, deviceID)
		if err != nil {
			return err
		}
		if err := expireCommands(ctx, device); err != nil {
			return err
		}
		parameter, err := commandable(ctx, device, values.ConfigurationUUID, values.ParameterUUID, values.Value)
		if err != nil {
			return err
		}
		existing, err := commandsWhere(ctx, `c.device_id = ? and c.idempotency_key = ? limit 1`, device.ID, values.IdempotencyKey)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			same := existing[0]
			if same.CreatedBy == nil || *same.CreatedBy != actor || same.ConfigurationID != parameter.ConfigurationID ||
				same.ParameterUUID != values.ParameterUUID || !identical(stored(&same.Value), values.Value) {
				return refuse(api.Message(http.StatusConflict, "This idempotency key belongs to a different request."))
			}
			made = same

			return nil
		}
		held, err := commandsWhere(ctx, `c.device_id = ? and c.parameter_uuid = ? and c.outstanding_key is not null limit 1`, device.ID, values.ParameterUUID)
		if err != nil {
			return err
		}
		if len(held) > 0 {
			by, err := sender(ctx, held[0])
			if err != nil {
				return err
			}

			return refuse(api.Message(http.StatusConflict, "A command for this parameter is already outstanding, sent by "+by+". Wait for its outcome."))
		}
		check := phpArray("organization_uuid", device.OrganizationUUID, "device_uuid", device.UUID, "configuration_uuid", values.ConfigurationUUID,
			"parameter_uuid", values.ParameterUUID, "idempotency_key", values.IdempotencyKey, "value", values.Value)
		if _, refused, err := runtime.Post(ctx, "/internal/command-check", check); err != nil {
			return err
		} else if refused != nil {
			return refuse(refused)
		}
		duration, releaseAt, err := overrideForCommand(ctx, device, parameter, values.ParameterUUID, values.Value, values.Override)
		if err != nil {
			return err
		}
		now := commandNow(ctx)
		created, err := db.Select[int64](ctx, `insert into public.device_commands (uuid, device_id, device_configuration_id, parameter_uuid, idempotency_key, value, created_by,
				outstanding_key, expires_at, origin, automation_workflow_id, integration_application_id, override_duration, override_release_at, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?::jsonb, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) returning id`,
			device.ID, parameter.ConfigurationID, values.ParameterUUID, values.IdempotencyKey, string(php.Encode(values.Value)), actor,
			device.UUID+":"+values.ParameterUUID, now.Add(5*time.Minute), values.Origin, values.Automation, values.Application, duration, releaseAt, now, now)
		if err != nil {
			return err
		}
		rows, err := commandsWhere(ctx, `c.id = ?`, created[0])
		if err != nil {
			return err
		}
		made = rows[0]
		organization := device.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "command.prepared", Organization: &organization, Actor: &actor, SubjectUUID: made.UUID,
			Details: map[string]any{"device_uuid": device.UUID, "parameter_uuid": made.ParameterUUID, "value": json.RawMessage(php.Encode(stored(&made.Value)))}})
	})

	return made, err
}

// confirmCommand confirms a prepared command: asked of the runtime once more, it is
// either already where it was asked to be or goes on the outbox, with a deadline of 30
// seconds, or the automation's own when that comes sooner.
func confirmCommand(ctx context.Context, deviceID, commandID, actor int64, deadline *time.Time, actionID string) (commandRow, error) {
	var confirmed commandRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		device, err := lockDevice(ctx, deviceID)
		if err != nil {
			return err
		}
		if err := expireCommands(ctx, device); err != nil {
			return err
		}
		locked, err := db.Select[int64](ctx, `select id from public.device_commands where device_id = ? and id = ? for update`, device.ID, commandID)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return refuse(api.Message(http.StatusNotFound, "No query results for model ["+php.DeviceCommand+"]."))
		}
		rows, err := commandsWhere(ctx, `c.id = ?`, commandID)
		if err != nil {
			return err
		}
		command := rows[0]
		if command.CreatedBy == nil || *command.CreatedBy != actor {
			return refuse(api.Message(http.StatusForbidden, "Only the user who prepared this command may confirm it."))
		}
		if command.ConfirmedAt != nil {
			confirmed = command

			return nil
		}
		now := commandNow(ctx)
		if command.Status != "prepared" || !command.ExpiresAt.After(now) {
			return refuse(api.Message(http.StatusConflict, "Prepare a new command; this request is no longer confirmable."))
		}
		value := stored(&command.Value)
		parameter, err := commandable(ctx, device, command.ConfigurationUUID, command.ParameterUUID, value)
		if err != nil {
			return err
		}
		answer, refused, err := runtime.Post(ctx, "/internal/command-check", phpArray("organization_uuid", device.OrganizationUUID, "device_uuid", device.UUID,
			"configuration_uuid", parameter.ConfigurationUUID, "parameter_uuid", command.ParameterUUID, "value", value))
		if err != nil {
			return err
		}
		if refused != nil {
			return refuse(refused)
		}
		check, _ := php.ObjectOf(answer)
		if check == nil {
			check = php.NewObject()
		}
		alreadyValue, _ := check.Get("already_at_target")
		already := rules.Truthy(alreadyValue)
		current, knowsCurrent := check.Get("current_value")
		var previous *string
		if current != nil {
			text := string(php.Encode(current))
			previous = &text
		}
		expires := now.Add(30 * time.Second)
		if deadline != nil && deadline.Before(expires) {
			expires = *deadline
		}
		status, completed, outstanding := "pending", (*time.Time)(nil), command.OutstandingKey
		if already {
			status, completed, outstanding = "already_at_target", &now, nil
		}
		if _, err := db.Exec(ctx, `update public.device_commands set status = ?, confirmed_at = ?, previous_value = ?::json, expires_at = ?, completed_at = ?,
			outstanding_key = ?, updated_at = ? where id = ?`, status, now, previous, expires, completed, outstanding, now, command.ID); err != nil {
			return err
		}
		if !already {
			session, _ := check.Get("session_id")
			payload := phpArray("command_uuid", command.UUID, "generation", php.Int(device.DeploymentGeneration), "organization_uuid", device.OrganizationUUID,
				"device_uuid", device.UUID, "configuration_uuid", parameter.ConfigurationUUID, "parameter_uuid", command.ParameterUUID, "value", value,
				"confirmed_at", api.Time(now), "expires_at", api.Time(expires), "session_id", session)
			if actionID != "" {
				payload.Set("automation_action_id", actionID)
			}
			if _, err := db.Exec(ctx, `insert into public.device_outbox (uuid, type, payload, created_at) values (gen_random_uuid(), 'device.command.v1', ?::jsonb, ?)`,
				string(php.Encode(payload)), now); err != nil {
				return err
			}
		}
		details := map[string]any{"status": status}
		if knowsCurrent {
			details["previous_value"] = json.RawMessage(php.Encode(current))
		}
		if command.Origin != nil {
			details["origin"] = *command.Origin
		}
		organization := device.OrganizationID
		if err := audit.Record(ctx, audit.Entry{Action: "command.confirmed", Organization: &organization, Actor: &actor, SubjectUUID: command.UUID, Details: details}); err != nil {
			return err
		}
		if already {
			// Nothing is sent, and the point is where the command wanted it: an override starts or ends here.
			if err := settleOverride(ctx, command.ID); err != nil {
				return err
			}
			if err := journalCommand(ctx, device.reported(), command.ID, now); err != nil {
				return err
			}
		}
		rows, err = commandsWhere(ctx, `c.id = ?`, command.ID)
		if err != nil {
			return err
		}
		confirmed = rows[0]

		return nil
	})

	return confirmed, err
}

// sendCommand prepares and confirms a command in one step.
func sendCommand(ctx context.Context, deviceID int64, values commandValues, actor int64) (commandRow, error) {
	var sent commandRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		prepared, err := prepareCommand(ctx, deviceID, values, actor)
		if err != nil {
			return err
		}
		sent, err = confirmCommand(ctx, deviceID, prepared.ID, actor, nil, "")

		return err
	})

	return sent, err
}

// identical is PHP's `===` of two decoded JSON values: the same types, and an array's
// keys in the same order.
func identical(a, b php.Value) bool {
	switch a := a.(type) {
	case php.List:
		other, isList := b.(php.List)
		if !isList || len(a) != len(other) {
			return false
		}
		for i := range a {
			if !identical(a[i], other[i]) {
				return false
			}
		}

		return true
	case *php.Object:
		other, isObject := b.(*php.Object)
		if !isObject || !slices.Equal(a.Keys, other.Keys) {
			return false
		}
		for _, key := range a.Keys {
			if !identical(a.Values[key], other.Values[key]) {
				return false
			}
		}

		return true
	}

	return a == b
}

/* ------------------------------------------------------------------ the routes */

func commandAnswer(r *web.Request, status int, command commandRow, err error) *web.Response {
	if refused := answerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return web.JSON(map[string]any{"data": command.view()}).WithStatus(status)
}

// Commands answers GET /v1/organizations/{organization}/devices/{device}/commands: the
// device's last hundred commands, newest first, once those whose time ran out are settled.
func Commands(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	var listed []commandRow
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		found, err := db.Select[commandDevice](ctx, `select `+commandDeviceColumns+` from public.devices d where d.id = ?`, in.Device.ID)
		if err != nil || len(found) == 0 {
			return err
		}
		if err := expireCommands(ctx, found[0]); err != nil {
			return err
		}
		listed, err = commandsWhere(ctx, `c.device_id = ? order by c.id desc limit 100`, in.Device.ID)

		return err
	})
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	views := make([]CommandView, len(listed))
	for i, command := range listed {
		views[i] = command.view()
	}

	return web.JSON(map[string]any{"data": views}).WithStatus(http.StatusOK)
}

func commanding(r *web.Request) (*access.Context, *web.Response) {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return nil, refused
	}

	return in, access.Authorize(r.Context(), authorization.DeviceCommand)
}

// PrepareCommand answers POST .../devices/{device}/commands.
func PrepareCommand(r *web.Request) *web.Response {
	in, refused := commanding(r)
	if refused != nil {
		return refused
	}
	values, refused := commandRequest(r, in, in.Device.ID)
	if refused != nil {
		return refused
	}
	command, err := prepareCommand(r.Context(), in.Device.ID, values, in.User.ID)

	return commandAnswer(r, http.StatusCreated, command, err)
}

// SendCommand answers POST .../devices/{device}/commands/send: prepared and confirmed at once.
func SendCommand(r *web.Request) *web.Response {
	in, refused := commanding(r)
	if refused != nil {
		return refused
	}
	values, refused := commandRequest(r, in, in.Device.ID)
	if refused != nil {
		return refused
	}
	command, err := sendCommand(r.Context(), in.Device.ID, values, in.User.ID)

	return commandAnswer(r, http.StatusCreated, command, err)
}

// ConfirmCommand answers POST .../devices/{device}/commands/{command}/confirm.
func ConfirmCommand(r *web.Request) *web.Response {
	in, refused := commanding(r)
	if refused != nil {
		return refused
	}
	if in.Command.DeviceID != in.Device.ID {
		return api.Message(http.StatusNotFound, "")
	}
	if invalid := rules.Validate(commandFields(r), [][2]string{{"confirmed", "required|accepted"}}); invalid.Any() {
		return invalid.Response()
	}
	command, err := confirmCommand(r.Context(), in.Device.ID, in.Command.ID, in.User.ID, nil, "")

	return commandAnswer(r, http.StatusOK, command, err)
}

// CancelCommand answers POST .../devices/{device}/commands/{command}/cancel: one's own
// command, while it is unconfirmed.
func CancelCommand(r *web.Request) *web.Response {
	in, refused := commanding(r)
	if refused != nil {
		return refused
	}
	if in.Command.DeviceID != in.Device.ID || in.Command.CreatedBy == nil || *in.Command.CreatedBy != in.User.ID {
		return api.Message(http.StatusNotFound, "")
	}
	var cancelled commandRow
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		if _, err := lockDevice(ctx, in.Device.ID); err != nil {
			return err
		}
		rows, err := commandsWhere(ctx, `c.id = ?`, in.Command.ID)
		if err != nil {
			return err
		}
		if len(rows) == 0 || rows[0].Status != "prepared" {
			return refuse(api.Message(http.StatusConflict, "Only an unconfirmed command can be cancelled."))
		}
		now := commandNow(ctx)
		if _, err := db.Exec(ctx, `update public.device_commands set status = 'cancelled', outstanding_key = null, completed_at = ?, updated_at = ? where id = ?`,
			now, now, in.Command.ID); err != nil {
			return err
		}
		if err := audit.Record(ctx, audit.Entry{Action: "command.cancelled", Organization: &in.OrganizationID, Actor: &in.User.ID, SubjectUUID: rows[0].UUID}); err != nil {
			return err
		}
		rows, err = commandsWhere(ctx, `c.id = ?`, in.Command.ID)
		cancelled = rows[0]

		return err
	})

	return commandAnswer(r, http.StatusOK, cancelled, err)
}
