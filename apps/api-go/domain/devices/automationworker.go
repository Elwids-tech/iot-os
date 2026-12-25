package devices

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/php"
	"app/support/rules"
)

// The automation worker carries out the intents the runtime reported
// (DagActions::tick): an alert or an event, once the automation still runs and the
// person who approved it may still run automations, and a device command within the
// grant its deployment was approved with (automationcommands.go). The runtime asks
// before it sends a command an automation requested (DagActions::authorizeDispatch).

const commandKind = "action.command.v1"

// errDeferred is an intent the worker cannot read: it stays as it is and is tried
// again, as the PHP worker reports it and moves on.
var errDeferred = errors.New("the automation action is deferred; its durable state is kept")

// WorkAutomations is one pass of `automation:work`: up to 100 waiting actions, those
// waiting longest first. A failure is reported and the action kept for the next pass.
func WorkAutomations(ctx context.Context, report func(id string, err error)) error {
	ids, err := db.Select[string](ctx, `select id from public.automation_actions
		where status in ('accepted', 'dispatched') order by updated_at limit 100`)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := TickAction(ctx, id); err != nil {
			report(id, err)
		}
	}

	return nil
}

// automationAction is an intent as the worker reads it.
type automationAction struct {
	Status               string
	Kind                 string
	NodeID               string
	Intent               string
	CommandUUID          *string
	ExpiresAt            time.Time
	DispatchAuthorizedAt *time.Time
}

// runningTarget is an action's deployment, its workflow locked, and the
// organization's automation switch locked.
type runningTarget struct {
	automationTarget
	createdBy     *int64
	commandGrants *string
	runs          bool
	switchedOn    bool
}

func runningTargetOf(ctx context.Context, deployment int64) (*runningTarget, error) {
	deployments, err := db.Select[struct {
		automationDeployment
		AutomationWorkflowID int64
		CreatedBy            *int64
		CommandGrants        *string
	}](ctx, `select id, uuid::text as uuid, generation, target, status, definition::text as definition, definition_hash, stopped_reason,
		automation_workflow_id, created_by, command_grants::text as command_grants from public.automation_deployments where id = ?`, deployment)
	if err != nil {
		return nil, err
	}
	if len(deployments) == 0 {
		return nil, errGone
	}
	var target runningTarget
	target.deployment = deployments[0].automationDeployment
	target.createdBy, target.commandGrants = deployments[0].CreatedBy, deployments[0].CommandGrants
	workflows, err := db.Select[struct {
		automationWorkflow
		OrganizationID   int64
		OrganizationUUID string
	}](ctx, `select w.id, w.uuid::text as uuid, w.name, w.deployment_generation, w.desired_deployment_uuid::text as desired_deployment_uuid,
		w.applied_deployment_uuid::text as applied_deployment_uuid, w.pending_operation_uuid::text as pending_operation_uuid,
		w.notification_settings::text as notification_settings, w.alerts_muted_at, w.alerts_muted_until, w.organization_id, (select o.uuid::text from public.organizations o where o.id = w.organization_id) as organization_uuid
		from public.automation_workflows w where w.id = ? for update of w`, deployments[0].AutomationWorkflowID)
	if err != nil {
		return nil, err
	}
	if len(workflows) == 0 {
		return nil, errGone
	}
	target.workflow = workflows[0].automationWorkflow
	target.organization.ID, target.organization.UUID = workflows[0].OrganizationID, workflows[0].OrganizationUUID
	switches, err := db.Select[struct{ Enabled, Stopped bool }](ctx, `select enabled, stopped from public.automation_settings where organization_id = ? for update`, target.organization.ID)
	if err != nil {
		return nil, err
	}
	target.switchedOn = len(switches) > 0 && switches[0].Enabled && !switches[0].Stopped
	// Workflow::runs: applied, still desired, and no request waiting on the runtime.
	w, uuid := target.workflow, target.deployment.UUID
	target.runs = w.PendingOperationUUID == nil && w.DesiredDeploymentUUID != nil && *w.DesiredDeploymentUUID == uuid &&
		w.AppliedDeploymentUUID != nil && *w.AppliedDeploymentUUID == uuid

	return &target, nil
}

// actionOf locks an action.
func actionOf(ctx context.Context, id string) (*automationAction, error) {
	actions, err := db.Select[automationAction](ctx, `select status, kind, node_id, intent::text as intent, command_uuid::text as command_uuid, expires_at, dispatch_authorized_at
		from public.automation_actions where id = ? for update`, id)
	if err != nil || len(actions) == 0 {
		return nil, err
	}

	return &actions[0], nil
}

// TickAction carries out one action, in a transaction of its own.
func TickAction(ctx context.Context, id string) error {
	deployments, err := db.Select[int64](ctx, `select automation_deployment_id from public.automation_actions where id = ?`, id)
	if err != nil || len(deployments) == 0 {
		return err
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx).UTC()
		target, err := runningTargetOf(ctx, deployments[0])
		if err != nil {
			return err
		}
		action, err := actionOf(ctx, id)
		if err != nil || action == nil {
			return err
		}
		finish := func(status string, diagnostic *string) error {
			_, err := db.Exec(ctx, `update public.automation_actions set status = ?, diagnostic = ?, updated_at = ? where id = ?`, status, diagnostic, now, id)

			return err
		}
		text := func(message string) *string { return &message }
		if action.CommandUUID != nil {
			return followCommand(ctx, id, action, now)
		}
		if action.Status != "accepted" {
			return nil
		}
		if !target.switchedOn || !target.runs || target.deployment.StoppedReason != nil {
			return finish("cancelled", text("Automation stopped or execution replaced."))
		}
		if !action.ExpiresAt.After(now) {
			return finish("expired", text("Action deadline passed."))
		}
		if action.Kind == commandKind {
			return sendAutomationCommand(ctx, id, target, action, now)
		}
		if target.createdBy == nil {
			return finish("failed", text("Approving user is unavailable."))
		}
		actor, err := actorOf(ctx, *target.createdBy)
		if err != nil {
			return err
		}
		if actor == nil {
			return finish("failed", text("Approving user is unavailable."))
		}
		if may, err := actor.may(ctx, target.organization.ID, "Workflow.activate"); err != nil {
			return err
		} else if !may {
			// The PHP application's abort(403) carries no message.
			return finish("failed", text(""))
		}
		var intent map[string]any
		if err := json.Unmarshal([]byte(action.Intent), &intent); err != nil {
			return errDeferred
		}
		switch action.Kind {
		case "action.alert.v1":
			kind, isText := intent["transition"].(string)
			occurred, hasTime := intent["occurred_at"].(string)
			_, hasEpisode := intent["episode"]
			if !isText || !hasTime || !hasEpisode {
				return errDeferred
			}
			if _, valid := rules.ParseTime(occurred); !valid {
				return errDeferred
			}
			if err := projectAlert(ctx, &target.automationTarget, map[string]any{"id": id, "type": kind, "episode": intent["episode"], "occurred_at": occurred}, now); err != nil {
				return err
			}
		case "action.event.v1":
			if err := journalTriggered(ctx, &target.automationTarget, id, intent, now); err != nil {
				return err
			}
		default:
			return errDeferred
		}

		return finish("succeeded", nil)
	})
}

// journalTriggered is DagActions::journal: an automation's event, in its
// organization's stream, named from the action.
func journalTriggered(ctx context.Context, target *automationTarget, id string, intent map[string]any, now time.Time) error {
	bindings, _ := keyOf(target.deployment.definition(), "bindings")
	first, _ := keyOf(bindings, "0")
	device, hasDevice := keyOf(first, "device_uuid")
	config, _ := intent["config"].(map[string]any)
	name, hasName := config["name"]
	workflow, hasWorkflow := intent["workflow_uuid"]
	node, hasNode := intent["node_id"]
	occurredText, _ := intent["occurred_at"].(string)
	occurred, valid := rules.ParseTime(occurredText)
	if !hasDevice || !hasName || !hasWorkflow || !hasNode || !valid {
		return errDeferred
	}
	snapshot, err := json.Marshal(map[string]any{"workflow_uuid": workflow, "action_id": intent["id"], "name": name, "node_id": node})
	if err != nil {
		return err
	}
	organization := target.organization.ID
	if _, err := db.Exec(ctx, `insert into public.integration_streams (organization_id, sequence) values (?, 0) on conflict do nothing`, organization); err != nil {
		return err
	}
	sequence, err := db.SelectOne[int64](ctx, `select sequence from public.integration_streams where organization_id = ? for update`, organization)
	if err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `insert into public.integration_events (uuid, organization_id, sequence, device_uuid, resource_uuid, type, snapshot, occurred_at, recorded_at)
		values (gen_random_uuid(), ?, ?, ?, ?, 'automation.triggered.v1', ?::json, ?, ?)`, organization, sequence+1, rules.String(device), commandKey(id), string(snapshot),
		wallClock(occurred), now); err != nil {
		return err
	}
	_, err = db.Exec(ctx, `update public.integration_streams set sequence = ? where organization_id = ?`, sequence+1, organization)

	return err
}

// commandKey is the UUID an action's command and event are named by.
func commandKey(id string) string {
	return id[0:8] + "-" + id[8:12] + "-4" + id[13:16] + "-a" + id[17:20] + "-" + id[20:32]
}

// approver is the person who approved an automation's deployment.
type approver struct {
	ID           int64
	IsSuperAdmin bool
}

func actorOf(ctx context.Context, id int64) (*approver, error) {
	found, err := db.Select[approver](ctx, `select id, is_super_admin from public.users where id = ?`, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// may is DagAuthorization::authorize and DeviceAuthorization::authorize without a
// resource: a member of the organization holding the permission there, or a super
// administrator.
func (a *approver) may(ctx context.Context, organization int64, permission string) (bool, error) {
	if a.IsSuperAdmin {
		return true, nil
	}
	member, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.organization_user where user_id = ? and organization_id = ?)`, a.ID, organization)
	if err != nil || !member {
		return false, err
	}
	held, err := authorization.HeldBy(ctx, a.ID)
	if err != nil {
		return false, err
	}

	return held.In(organization, permission), nil
}

// AutomationCommandCheck answers POST /internal/devices/automation-command-check: the
// runtime asks, right before it first sends an automation's command, whether it still
// may. It may when the automation still runs with the grant its deployment was
// approved with, its device is as the deployment saw it, and the approver may still
// run automations and command the device. The action is then dispatched.
func AutomationCommandCheck(r *web.Request) *web.Response {
	fields, _ := php.ObjectOf(rules.From(map[string]any(authentication.Fields(r))))
	if invalid := rules.Validate(fields, [][2]string{{"action_id", "required|string|size:64"}, {"command_uuid", "required|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	id, _ := fields.Get("action_id")
	command, _ := fields.Get("command_uuid")
	ctx := r.Context()
	deployments, err := db.Select[int64](ctx, `select automation_deployment_id from public.automation_actions where id = ?`, id)
	if err != nil {
		return web.Fail(err)
	}
	allowed := false
	if len(deployments) > 0 {
		err = db.Transaction(r, func(ctx context.Context) error {
			allowed, err = authorizeDispatch(ctx, id.(string), command.(string), deployments[0])

			return err
		})
		if err != nil {
			return web.Fail(err)
		}
	}

	return web.JSON(map[string]bool{"allowed": allowed})
}

func authorizeDispatch(ctx context.Context, id, command string, deployment int64) (bool, error) {
	now := date.Now(ctx).UTC()
	target, err := runningTargetOf(ctx, deployment)
	if err != nil {
		return false, err
	}
	action, err := actionOf(ctx, id)
	if err != nil {
		return false, err
	}
	if !target.switchedOn || action == nil || action.CommandUUID == nil || *action.CommandUUID != command || (action.Status != "accepted" && action.Status != "dispatched") ||
		!action.ExpiresAt.After(now) || !target.runs || target.deployment.StoppedReason != nil {
		return false, nil
	}
	grant := grantOf(target, action)
	if grant == nil || !grantCurrent(grant, now) {
		return false, nil
	}
	if target.createdBy == nil {
		return false, nil
	}
	actor, err := actorOf(ctx, *target.createdBy)
	if err != nil || actor == nil {
		return false, err
	}
	bound := bindingOf(target, grant)
	deviceUUID, _ := keyOf(bound, "device_uuid")
	devices, err := db.Select[struct {
		Lifecycle                string
		AppliedConfigurationUUID *string
		AppliedGeneration        *int64
	}](ctx, `select lifecycle, applied_configuration_uuid::text as applied_configuration_uuid, applied_generation from public.devices
		where organization_id = ? and uuid::text = ? limit 1`, target.organization.ID, rules.String(deviceUUID))
	if err != nil || len(devices) == 0 {
		return false, err
	}
	device := devices[0]
	configuration, _ := keyOf(bound, "configuration_uuid")
	generation, _ := keyOf(bound, "generation")
	if device.Lifecycle != "active" || device.AppliedConfigurationUUID == nil || !strictEqual(configuration, *device.AppliedConfigurationUUID) ||
		device.AppliedGeneration == nil || !strictEqual(generation, php.Int(*device.AppliedGeneration)) {
		return false, nil
	}
	for _, permission := range []string{"Workflow.activate", authorization.DeviceCommand} {
		if may, err := actor.may(ctx, target.organization.ID, permission); err != nil || !may {
			return false, err
		}
	}
	_, err = db.Exec(ctx, `update public.automation_actions set status = 'dispatched', dispatch_authorized_at = coalesce(dispatch_authorized_at, ?), updated_at = ? where id = ?`, now, now, id)

	return err == nil, err
}

// grantOf is the deployment's grant for an action: the first one for its node, its
// binding and its value, compared as PHP's `===` does.
func grantOf(target *runningTarget, action *automationAction) php.Value {
	intent, _ := php.Decode([]byte(action.Intent))
	config, _ := keyOf(intent, "config")
	binding, _ := keyOf(config, "binding")
	value, _ := keyOf(config, "value")
	var grants php.Value
	if target.commandGrants != nil {
		grants, _ = php.Decode([]byte(*target.commandGrants))
	}
	if listed, isArray := php.ObjectOf(grants); isArray {
		for _, key := range listed.Keys {
			one := listed.Values[key]
			node, _ := keyOf(one, "node_id")
			role, _ := keyOf(one, "binding")
			granted, _ := keyOf(one, "value")
			if strictEqual(node, action.NodeID) && strictEqual(role, binding) && strictEqual(granted, value) {
				return one
			}
		}
	}

	return nil
}

// grantCurrent is DagActions::grantCurrent: a grant without an expiry stays current.
func grantCurrent(grant php.Value, now time.Time) bool {
	expires, _ := keyOf(grant, "expires_at")
	if expires == nil {
		return true
	}
	at, valid := rules.ParseTime(rules.String(expires))

	return valid && at.After(now)
}

// bindingOf is the deployment's binding a grant names (`firstWhere('role', ...)`).
func bindingOf(target *runningTarget, grant php.Value) php.Value {
	role, _ := keyOf(grant, "binding")
	bindings, _ := keyOf(target.deployment.definition(), "bindings")
	if listed, isArray := php.ObjectOf(bindings); isArray {
		for _, key := range listed.Keys {
			if named, _ := keyOf(listed.Values[key], "role"); looseEqual(named, role) {
				return listed.Values[key]
			}
		}
	}

	return nil
}

// strictEqual is PHP's `===` of decoded JSON: the same type and value, and for arrays
// the same keys in the same order.
func strictEqual(a, b php.Value) bool {
	left, leftArray := php.ObjectOf(a)
	right, rightArray := php.ObjectOf(b)
	if leftArray || rightArray {
		if !leftArray || !rightArray || len(left.Keys) != len(right.Keys) {
			return false
		}
		for i, key := range left.Keys {
			if right.Keys[i] != key || !strictEqual(left.Values[key], right.Values[key]) {
				return false
			}
		}

		return true
	}

	return a == b
}
