package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"go.laravel.com/db"

	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// An automation's command (DagActions::tick for action.command.v1): sent within the
// grant its deployment was approved with, once the approver may still command the
// device, the device runs the configuration the deployment saw, nothing uncertain
// waits on the point and its cooldown and rate allow it. A refusal on the way fails the
// action with its message; a building's write switch also holds the automation's
// commands, and says why on its deployment.

// followCommand settles an action whose command was already sent: the command's
// outcome, once the device's overdue commands are settled, becomes the action's.
func followCommand(ctx context.Context, id string, action *automationAction, now time.Time) error {
	commands, err := commandsWhere(ctx, `c.uuid::text = ? limit 1`, *action.CommandUUID)
	if err != nil {
		return err
	}
	if len(commands) == 0 {
		return errGone
	}
	device, err := lockDevice(ctx, commands[0].DeviceID)
	if err != nil {
		return err
	}
	if err := expireCommands(ctx, device); err != nil {
		return err
	}
	commands, err = commandsWhere(ctx, `c.id = ?`, commands[0].ID)
	if err != nil {
		return err
	}
	command := commands[0]
	var status string
	switch command.Status {
	case "pending", "prepared":
		status = "accepted"
		if action.DispatchAuthorizedAt != nil {
			status = "dispatched"
		}
	case "sent", "dispatching":
		status = "dispatched"
	case "confirmed", "already_at_target", "observed":
		status = "observed_at_target"
	case "uncertain", "timed_out":
		status = "uncertain"
	default:
		status = "failed"
	}
	if status == "uncertain" {
		if _, err := db.Exec(ctx, `update public.automation_command_targets set uncertain_command_uuid = ?::uuid where device_id = ? and parameter_uuid::text = ?`,
			command.UUID, device.ID, command.ParameterUUID); err != nil {
			return err
		}
	}
	_, err = db.Exec(ctx, `update public.automation_actions set status = ?, diagnostic = ?, updated_at = ? where id = ?`, status, command.Diagnostic, now, id)

	return err
}

// commandTarget is a row of `automation_command_targets`: when an automation last sent
// to a point, how many it sent in the minute, and a command that may have reached it.
type commandTarget struct {
	LastSentAt           *time.Time
	MinuteStart          *time.Time
	MinuteCount          int64
	UncertainCommandUUID *string
}

// sendAutomationCommand sends the command an accepted, current action asks for.
func sendAutomationCommand(ctx context.Context, id string, target *runningTarget, action *automationAction, now time.Time) error {
	finish := func(status string, diagnostic *string, command *string) error {
		_, err := db.Exec(ctx, `update public.automation_actions set status = ?, diagnostic = ?, updated_at = ?, command_uuid = coalesce(?::uuid, command_uuid) where id = ?`,
			status, diagnostic, now, command, id)

		return err
	}
	fail := func(message string) error { return finish("failed", &message, nil) }
	grant := grantOf(target, action)
	if grant == nil || !grantCurrent(grant, now) {
		return fail("Command authorization expired.")
	}
	binding := bindingOf(target, grant)
	deviceUUID, _ := keyOf(binding, "device_uuid")
	devices, err := db.Select[struct {
		ID                       int64
		Name                     string
		AppliedConfigurationUUID *string
		AppliedGeneration        *int64
	}](ctx, `select id, name, applied_configuration_uuid::text as applied_configuration_uuid, applied_generation from public.devices
		where organization_id = ? and uuid::text = ? limit 1 for update`, target.organization.ID, rules.String(deviceUUID))
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		return errGone
	}
	device := devices[0]
	var actor *approver
	var actorName string
	if target.createdBy != nil {
		if actor, err = actorOf(ctx, *target.createdBy); err != nil {
			return err
		}
	}
	may := actor != nil
	for _, permission := range []string{"Workflow.activate", authorization.DeviceCommand} {
		if !may {
			break
		}
		if may, err = actor.may(ctx, target.organization.ID, permission); err != nil {
			return err
		}
	}
	if !may {
		// Commands stop, and the automation says why, until somebody who may activates it again (spec 040 FR-035).
		who := "The person who approved its commands"
		if actor != nil {
			if actorName, err = db.SelectOne[string](ctx, `select name from public.users where id = ?`, actor.ID); err != nil {
				return err
			}
			who = actorName + ", who approved its commands,"
		}
		message := who + " can no longer control " + device.Name + ". Somebody who can must activate this automation again."
		if err := holdCommands(ctx, target.deployment.ID, "approver_lost_permission", message, now); err != nil {
			return err
		}

		return fail(message)
	}
	configuration, _ := keyOf(binding, "configuration_uuid")
	generation, _ := keyOf(binding, "generation")
	if device.AppliedConfigurationUUID == nil || !strictEqual(*device.AppliedConfigurationUUID, configuration) ||
		device.AppliedGeneration == nil || !strictEqual(php.Int(*device.AppliedGeneration), generation) {
		return fail("Target configuration changed.")
	}
	parameterValue, _ := keyOf(binding, "parameter_uuid")
	parameter := rules.String(parameterValue)
	value, _ := keyOf(grant, "value")
	// Putting back an override somebody else made needs the approver to be allowed to.
	if refused, err := approverOverrideRefusal(ctx, actor, target.organization.ID, device.ID, parameter, value); err != nil {
		return err
	} else if refused != "" {
		return fail(refused)
	}
	if _, err := db.Exec(ctx, `insert into public.automation_command_targets (device_id, parameter_uuid) values (?, ?::uuid) on conflict do nothing`, device.ID, parameter); err != nil {
		return err
	}
	targets, err := db.Select[commandTarget](ctx, `select last_sent_at, minute_start, minute_count, uncertain_command_uuid::text as uncertain_command_uuid
		from public.automation_command_targets where device_id = ? and parameter_uuid::text = ? for update`, device.ID, parameter)
	if err != nil {
		return err
	}
	point := targets[0]
	// Uncertain commands a person sent count too: they may also have reached this actuator.
	unsure := point.UncertainCommandUUID != nil
	if !unsure {
		if unsure, err = db.SelectOne[bool](ctx, `select exists (select 1 from public.device_commands where device_id = ? and parameter_uuid::text = ? and status in ('uncertain', 'timed_out')
			and uuid not in (select command_uuid from public.automation_command_reconciliations))`, device.ID, parameter); err != nil {
			return err
		}
	}
	if unsure {
		return fail("Reconcile uncertain command delivery before further automation.")
	}
	cooldown, _ := keyOf(grant, "cooldown_seconds")
	seconds, _ := numberOf(cooldown)
	if point.LastSentAt != nil && point.LastSentAt.Add(time.Duration(seconds*float64(time.Second))).After(now) {
		return finish("suppressed", text("Target cooldown."), nil)
	}
	sameMinute := point.MinuteStart != nil && point.MinuteStart.Add(time.Minute).After(now)
	count := int64(0)
	if sameMinute {
		count = point.MinuteCount
	}
	limit, _ := keyOf(grant, "max_per_minute")
	if most, isNumber := numberOf(limit); isNumber && float64(count) >= most {
		return finish("suppressed", text("Target rate limit."), nil)
	}
	values := commandValues{ConfigurationUUID: rules.String(configuration), ParameterUUID: parameter, IdempotencyKey: commandKey(id), Value: value,
		Automation: &target.workflow.ID}
	if duration, _ := keyOf(grant, "override_duration"); duration != nil {
		asked := php.NewObject()
		asked.Set("duration", duration)
		values.Override = asked
	}
	// The value is checked against the point's limits again here, and writing must be on (FR-033, FR-035).
	var command commandRow
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if !action.ExpiresAt.After(now) {
			return refuse(api.Message(http.StatusConflict, "Automation action expired."))
		}
		prepared, err := prepareCommand(ctx, device.ID, values, actor.ID)
		if err != nil {
			return err
		}
		command, err = confirmCommand(ctx, device.ID, prepared.ID, actor.ID, &action.ExpiresAt, id)

		return err
	})
	if err != nil {
		res := answerOf(err)
		if res == nil || res.Status >= http.StatusInternalServerError {
			return err
		}
		message, reason := refusalText(res.Body)
		if buildingWritesOff(reason) {
			if err := holdCommands(ctx, target.deployment.ID, reason, message, now); err != nil {
				return err
			}
		}

		return fail(message)
	}
	if err := holdCommands(ctx, target.deployment.ID, "", "", now); err != nil {
		return err
	}
	start := now
	if sameMinute {
		start = *point.MinuteStart
	}
	if _, err := db.Exec(ctx, `update public.automation_command_targets set last_sent_at = ?, minute_start = ?, minute_count = ? where device_id = ? and parameter_uuid::text = ?`,
		now, start, count+1, device.ID, parameter); err != nil {
		return err
	}
	status := "accepted"
	if command.Status == "already_at_target" {
		status = "observed_at_target"
	}
	if err := finish(status, nil, &command.UUID); err != nil {
		return err
	}
	organization, by := target.organization.ID, actor.ID

	return audit.Record(ctx, audit.Entry{Action: "automation.command_requested", Organization: &organization, Actor: &by, SubjectUUID: command.UUID,
		Details: map[string]any{"action_id": id, "deployment_uuid": target.deployment.UUID}})
}

// approverOverrideRefusal is Overrides::authorizeCommand for the approver: a command that
// would release an override somebody else made needs the permission to release
// others' overrides. It answers the refusal's message, or "" to go on.
func approverOverrideRefusal(ctx context.Context, actor *approver, organization, device int64, parameter string, value php.Value) (string, error) {
	open, err := openOverrideOf(ctx, device, parameter, false)
	if err != nil || open == nil || (open.MadeBy != nil && *open.MadeBy == actor.ID) || !sameSetting(value, stored(&open.Automatic)) {
		return "", err
	}
	if may, err := actor.may(ctx, organization, authorization.DeviceReleaseOverride); err != nil || may {
		return "", err
	}

	return "Somebody else made this override. Releasing it needs the permission to release overrides others made.", nil
}

// holdCommands is DagActions::hold: why the running deployment's commands are not being
// sent, or, with no reason, clears it once one is sent again.
func holdCommands(ctx context.Context, deployment int64, reason, message string, now time.Time) error {
	if reason == "" {
		_, err := db.Exec(ctx, `update public.automation_deployments set commands_held = null where id = ? and commands_held is not null`, deployment)

		return err
	}
	held := php.NewObject()
	held.Set("reason", reason)
	held.Set("message", message)
	held.Set("at", now.UTC().Format("2006-01-02T15:04:05+00:00"))
	_, err := db.Exec(ctx, `update public.automation_deployments set commands_held = ? where id = ?`, php.EncodeStored(held, false), deployment)

	return err
}

// refusalText is a refusal's message, as the PHP worker reads it from the exception or
// the response it carries, and the reason a building's refusal gives.
func refusalText(body []byte) (string, string) {
	var answer map[string]any
	message, reason := "The command was refused.", ""
	if json.Unmarshal(body, &answer) != nil {
		return message, reason
	}
	if said, isText := answer["message"].(string); isText {
		message = said
	}
	if why, isText := answer["reason"].(string); isText {
		reason = why
	}

	return message, reason
}

// buildingWritesOff is BuildingWrites::isSwitchedOff: the refusals that hold an
// automation's commands until writing is turned on again.
func buildingWritesOff(reason string) bool {
	switch reason {
	case "deployment_off", "organization_off", "no_write_sign_in", "connection_off":
		return true
	}

	return false
}
