package devices

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/domain/audit"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// What the runtime reports of automations (DagActions::accept and
// WorkflowDeploymentService::event): an intent to act, the answer to a deployment, an
// execution it suspended, and a condition's transitions and a geofence's memberships.
// Each applies inside the report's own transaction, so a report and what it changes
// commit together or not at all.

// invalidReport is a payload the PHP application's validator refuses: the whole
// request answers 422 with its messages, in a batch too.
type invalidReport struct{ invalid *api.Invalid }

func (i *invalidReport) Error() string { return i.invalid.First() }

// errGone is an organization, workflow or deployment that no longer exists. The
// report's transaction is rolled back, inbox row included, and it is acknowledged as
// ignored.
var errGone = errors.New("the report names a record that no longer exists")

// judged is Laravel's validator over a payload.
func judged(p payload, written [][2]string) error {
	fields, _ := php.ObjectOf(rules.From(map[string]any(p)))
	if invalid := rules.Validate(fields, written); invalid.Any() {
		return &invalidReport{invalid}
	}

	return nil
}

var intentRules = [][2]string{
	{"id", "required|string|size:64"}, {"operation_uuid", "required|uuid"}, {"organization_uuid", "required|uuid"}, {"workflow_uuid", "required|uuid"},
	{"node_id", "required|string|max:64"}, {"kind", "required|in:action.command.v1,action.alert.v1,action.event.v1"}, {"expires_at", "required|date"},
	{"occurred_at", "required|date"}, {"config", "required|array"},
}

var referenceRules = [][2]string{{"rule_uuid", "required|uuid"}, {"organization_uuid", "required|uuid"}, {"operation_uuid", "required|uuid"}}

var membershipRules = [][2]string{
	{"transition", "required|array"}, {"transition.id", "required|string|size:64"}, {"transition.type", "required|in:entered,exited"},
	{"transition.definition_hash", "required|string|size:64"}, {"transition.episode", "required|integer|min:0"}, {"transition.occurred_at", "required|date"},
}

var transitionRules = [][2]string{
	{"transition", "required|array"}, {"transition.id", "required|string|size:64"}, {"transition.type", "required|in:activated,cleared"},
	{"transition.definition_hash", "required|string|size:64"}, {"transition.episode", "required|integer|min:1"}, {"transition.occurred_at", "required|date"},
}

var outcomeRules = [][2]string{
	{"generation", "required|integer|min:1"}, {"target", "required|in:active,inactive"}, {"status", "required|in:succeeded,failed"}, {"diagnostic", "nullable|string|max:4000"},
}

// automationTarget is a report's organization, workflow and deployment, the workflow
// and deployment locked when a report changes them.
type automationTarget struct {
	organization struct {
		ID   int64
		UUID string
	}
	workflow   automationWorkflow
	deployment automationDeployment
}

type automationWorkflow struct {
	ID                    int64
	UUID                  string
	Name                  string
	DeploymentGeneration  int64
	DesiredDeploymentUUID *string
	AppliedDeploymentUUID *string
	PendingOperationUUID  *string
	NotificationSettings  *string
}

type automationDeployment struct {
	ID             int64
	UUID           string
	Generation     int64
	Target         string
	Status         string
	Definition     *string
	DefinitionHash *string
	StoppedReason  *string
}

// targetOf finds what a report names, by `firstOrFail` as the PHP application does.
func targetOf(ctx context.Context, organization, workflow, deployment any, lock bool) (*automationTarget, error) {
	var target automationTarget
	organizations, err := db.Select[struct {
		ID   int64
		UUID string
	}](ctx, `select id, uuid::text as uuid from public.organizations where uuid = ? limit 1`, organization)
	if err != nil {
		return nil, err
	}
	if len(organizations) == 0 {
		return nil, errGone
	}
	target.organization = organizations[0]
	locked := ""
	if lock {
		locked = " for update"
	}
	workflows, err := db.Select[automationWorkflow](ctx, `select id, uuid::text as uuid, name, deployment_generation, desired_deployment_uuid::text as desired_deployment_uuid,
		applied_deployment_uuid::text as applied_deployment_uuid, pending_operation_uuid::text as pending_operation_uuid, notification_settings::text as notification_settings
		from public.automation_workflows where organization_id = ? and uuid = ? limit 1`+locked, target.organization.ID, workflow)
	if err != nil {
		return nil, err
	}
	if len(workflows) == 0 {
		return nil, errGone
	}
	target.workflow = workflows[0]
	deployments, err := db.Select[automationDeployment](ctx, `select id, uuid::text as uuid, generation, target, status, definition::text as definition, definition_hash, stopped_reason
		from public.automation_deployments where automation_workflow_id = ? and uuid = ? limit 1`+locked, target.workflow.ID, deployment)
	if err != nil {
		return nil, err
	}
	if len(deployments) == 0 {
		return nil, errGone
	}
	target.deployment = deployments[0]

	return &target, nil
}

// definition is a deployment's definition as PHP reads it: null when there is none.
func (d automationDeployment) definition() php.Value {
	if d.Definition == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*d.Definition))

	return value
}

// keyOf is `$value[$key]` of a PHP array, and whether the key is there.
func keyOf(value php.Value, key string) (php.Value, bool) {
	if object, isArray := php.ObjectOf(value); isArray {
		return object.Get(key)
	}

	return nil, false
}

// automationIntent records an intent to act (DagActions::accept). It is carried out
// later by the automation worker; nothing else happens here.
func automationIntent(ctx context.Context, p payload, now time.Time) (map[string]any, error) {
	if err := judged(p, intentRules); err != nil {
		return nil, err
	}
	target, err := targetOf(ctx, p["organization_uuid"], p["workflow_uuid"], p["operation_uuid"], false)
	if err != nil {
		return nil, err
	}
	config := rules.From(p["config"])
	nodes, _ := keyOf(target.deployment.definition(), "nodes")
	var node php.Value
	if list, isArray := php.ObjectOf(nodes); isArray {
		for _, key := range list.Keys {
			if id, _ := keyOf(list.Values[key], "id"); looseEqual(id, rules.From(p["node_id"])) {
				node = list.Values[key]

				break
			}
		}
	}
	matches := false
	if node != nil {
		kind, hasKind := keyOf(node, "type")
		nodeConfig, hasConfig := keyOf(node, "config")
		if !hasKind || !hasConfig {
			return nil, errMalformed
		}
		if kind == p["kind"] {
			configurations := []php.Value{nodeConfig}
			if kind == "action.command.v1" {
				if configurations, err = commandConfigurations(nodeConfig); err != nil {
					return nil, err
				}
			}
			for _, one := range configurations {
				if looseEqual(one, config) {
					matches = true

					break
				}
			}
		}
	}
	if !matches {
		return nil, &eventError{http.StatusUnprocessableEntity, "Intent does not match immutable deployment."}
	}
	intent, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	expires, _ := rules.ParseTime(p["expires_at"].(string))
	_, err = db.Exec(ctx, `insert into public.automation_actions (id, organization_id, automation_deployment_id, node_id, kind, intent, expires_at, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?::json, ?, ?, ?) on conflict do nothing`,
		p["id"], target.organization.ID, target.deployment.ID, p["node_id"], p["kind"], string(intent), wallClock(expires), now, now)

	return done(), err
}

// wallClock is a time as Carbon writes it to the database: its clock in its own zone,
// read as UTC, in whole seconds.
func wallClock(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

// commandConfigurations is CommandSettings::configurations: one configuration per
// selected setting, in key order; a node without settings is its own.
func commandConfigurations(config php.Value) ([]php.Value, error) {
	object, isArray := php.ObjectOf(config)
	if !isArray {
		return nil, errMalformed
	}
	settings, has := object.Get("settings")
	if !has {
		return []php.Value{config}, nil
	}
	chosen, isSettings := php.ObjectOf(settings)
	_, legacyBinding := object.Get("binding")
	_, legacyValue := object.Get("value")
	if !isSettings || len(chosen.Keys) < 1 || len(chosen.Keys) > 32 || legacyBinding || legacyValue {
		return nil, &eventError{http.StatusUnprocessableEntity, "Select 1–32 settings without legacy binding/value fields."}
	}
	keys := append([]string(nil), chosen.Keys...)
	sort.SliceStable(keys, func(i, j int) bool { return phpKeyLess(keys[i], keys[j]) })
	cooldown, _ := object.Get("cooldown_seconds")
	ttl, _ := object.Get("ttl_seconds")
	commands := make([]php.Value, 0, len(keys))
	for _, key := range keys {
		command := php.NewObject()
		var binding php.Value = key
		if php.IntegerKey(key) {
			whole, _ := strconv.ParseInt(key, 10, 64)
			binding = php.Int(whole)
		}
		command.Set("binding", binding)
		command.Set("value", chosen.Values[key])
		command.Set("cooldown_seconds", cooldown)
		command.Set("ttl_seconds", ttl)
		commands = append(commands, command)
	}

	return commands, nil
}

// phpKeyLess is ksort's order: integer keys by number, and otherwise as text.
func phpKeyLess(a, b string) bool {
	if php.IntegerKey(a) && php.IntegerKey(b) {
		x, _ := strconv.ParseInt(a, 10, 64)
		y, _ := strconv.ParseInt(b, 10, 64)

		return x < y
	}

	return a < b
}

// looseEqual is PHP 8's `==`.
func looseEqual(a, b php.Value) bool {
	if a == nil || b == nil {
		other := a
		if a == nil {
			other = b
		}
		if text, isText := other.(string); isText {
			return text == ""
		}

		return !rules.Truthy(other)
	}
	if x, isBool := a.(bool); isBool {
		return x == rules.Truthy(b)
	}
	if y, isBool := b.(bool); isBool {
		return y == rules.Truthy(a)
	}
	left, leftArray := php.ObjectOf(a)
	right, rightArray := php.ObjectOf(b)
	if leftArray || rightArray {
		if !leftArray || !rightArray || len(left.Keys) != len(right.Keys) {
			return false
		}
		for _, key := range left.Keys {
			other, has := right.Get(key)
			if !has || !looseEqual(left.Values[key], other) {
				return false
			}
		}

		return true
	}
	x, xText := a.(string)
	y, yText := b.(string)
	if xText && yText {
		m, mNumber := rules.Numeric(x)
		n, nNumber := rules.Numeric(y)
		if mNumber && nNumber {
			return m == n
		}

		return x == y
	}
	m, mNumber := rules.Numeric(a)
	n, nNumber := rules.Numeric(b)
	if mNumber && nNumber {
		return m == n && !math.IsNaN(m)
	}
	// A number and text that is no number compare as text.
	return rules.String(a) == rules.String(b)
}

// workflowReport applies what the runtime reports of a workflow's execution
// (WorkflowDeploymentService::event).
func workflowReport(ctx context.Context, kind string, p payload, now time.Time) (map[string]any, error) {
	if err := judged(p, referenceRules); err != nil {
		return nil, err
	}
	target, err := targetOf(ctx, p["organization_uuid"], p["rule_uuid"], p["operation_uuid"], true)
	if err != nil {
		return nil, err
	}
	switch kind {
	case "workflow.membership.v1":
		if err := judged(p, membershipRules); err != nil {
			return nil, err
		}
		transition, err := transitionOf(target, p, "Transition does not match execution snapshot.")
		if err != nil {
			return nil, err
		}
		if err := keepTransition(ctx, target, p, now); err != nil {
			return nil, err
		}

		return done(), geofenceEvent(ctx, target, transition, transition["type"].(string), now)
	case "workflow.transition.v1":
		if err := judged(p, transitionRules); err != nil {
			return nil, err
		}
		transition, err := transitionOf(target, p, "Transition does not match the execution snapshot.")
		if err != nil {
			return nil, err
		}
		if err := keepTransition(ctx, target, p, now); err != nil {
			return nil, err
		}
		if err := projectAlert(ctx, target, transition, now); err != nil {
			return nil, err
		}
		fence := "wandering_resolved"
		if transition["type"] == "activated" {
			fence = "wandering_started"
		}

		return done(), geofenceEvent(ctx, target, transition, fence, now)
	case "workflow.suspended.v1":
		reason := ""
		switch given := p["reason"].(type) {
		case nil:
		case map[string]any, []any:
			return nil, errMalformed
		default:
			reason = rules.String(rules.From(given))
		}
		stopped := "binding_changed"
		if strings.HasPrefix(reason, "device_review_required") {
			stopped = "device_review_required"
		}
		if _, err := db.Exec(ctx, `update public.automation_deployments set stopped_reason = ? where id = ?`, stopped, target.deployment.ID); err != nil {
			return nil, err
		}
		// It shows only when it is the applied execution and nothing is pending.
		w := target.workflow
		if w.AppliedDeploymentUUID != nil && *w.AppliedDeploymentUUID == target.deployment.UUID && w.PendingOperationUUID == nil {
			return done(), setWorkflow(ctx, w, w.DesiredDeploymentUUID, w.AppliedDeploymentUUID, nil, "suspended", now)
		}

		return done(), nil
	}

	return deploymentOutcome(ctx, target, p, now)
}

// transitionOf is the payload's transition when it belongs to the execution it names.
func transitionOf(target *automationTarget, p payload, refusal string) (map[string]any, error) {
	transition := p["transition"].(map[string]any)
	d := target.deployment
	if d.Target != "active" || transition["rule_uuid"] != target.workflow.UUID || transition["version_uuid"] != d.UUID || transition["organization_uuid"] != target.organization.UUID {
		return nil, &eventError{http.StatusUnprocessableEntity, refusal}
	}
	binding, has := keyOf(d.definition(), "binding")
	if !has {
		return nil, errMalformed
	}
	bound, has := keyOf(binding, "device_uuid")
	if !has {
		return nil, errMalformed
	}
	if device, isText := transition["device_uuid"].(string); !isText || bound != device || d.DefinitionHash == nil || transition["definition_hash"] != *d.DefinitionHash {
		return nil, &eventError{http.StatusUnprocessableEntity, refusal}
	}

	return transition, nil
}

// keepTransition keeps the transition as history, once.
func keepTransition(ctx context.Context, target *automationTarget, p payload, now time.Time) error {
	transition := p["transition"].(map[string]any)
	kept, err := json.Marshal(transition)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `insert into public.automation_transitions (id, automation_deployment_id, transition, received_at) values (?, ?, ?::json, ?) on conflict do nothing`,
		transition["id"], target.deployment.ID, string(kept), now)

	return err
}

// setWorkflow writes where a workflow's deployments stand, when that changed.
func setWorkflow(ctx context.Context, w automationWorkflow, desired, applied, pending *string, status string, now time.Time) error {
	_, err := db.Exec(ctx, `update public.automation_workflows set desired_deployment_uuid = ?::uuid, applied_deployment_uuid = ?::uuid, pending_operation_uuid = ?::uuid,
			deployment_status = ?, updated_at = ?
		where id = ? and (desired_deployment_uuid, applied_deployment_uuid, pending_operation_uuid, deployment_status) is distinct from (?::uuid, ?::uuid, ?::uuid, ?)`,
		desired, applied, pending, status, now.UTC().Format("2006-01-02 15:04:05"), w.ID, desired, applied, pending, status)

	return err
}

// deploymentOutcome is the runtime's answer to a deployment: it completes the
// deployment and, when it is the one the workflow waits for, moves the workflow's
// pointers (Workflow::deploymentSucceeded and ::deploymentRefused).
func deploymentOutcome(ctx context.Context, target *automationTarget, p payload, now time.Time) (map[string]any, error) {
	if err := judged(p, outcomeRules); err != nil {
		return nil, err
	}
	d, w := target.deployment, target.workflow
	generation, isWhole := rules.From(p["generation"]).(php.Int)
	if !isWhole || int64(generation) != d.Generation || p["target"] != d.Target {
		return nil, &eventError{http.StatusUnprocessableEntity, "Deployment outcome does not match its request."}
	}
	if d.Status != "pending" {
		return done(), nil
	}
	status := p["status"].(string)
	if _, err := db.Exec(ctx, `update public.automation_deployments set status = ?, diagnostic = ?, completed_at = ? where id = ?`, status, p["diagnostic"], now, d.ID); err != nil {
		return nil, err
	}
	if w.PendingOperationUUID == nil || *w.PendingOperationUUID != d.UUID || w.DeploymentGeneration != d.Generation {
		return done(), nil
	}
	if status == "failed" {
		// The runtime refuses without stopping the execution already running, so that
		// one stays desired and keeps acting.
		state := "failed"
		var desired *string
		if w.AppliedDeploymentUUID != nil {
			applied, err := db.Select[struct {
				UUID          string
				StoppedReason *string
			}](ctx, `select uuid::text as uuid, stopped_reason from public.automation_deployments where uuid = ? limit 1`, *w.AppliedDeploymentUUID)
			if err != nil {
				return nil, err
			}
			if len(applied) > 0 {
				desired, state = &applied[0].UUID, "applied"
				if applied[0].StoppedReason != nil {
					state = "suspended"
				}
			}
		}
		if err := setWorkflow(ctx, w, desired, w.AppliedDeploymentUUID, nil, state, now); err != nil {
			return nil, err
		}
	} else {
		// The deployment applied before stops: superseded by an activation, or with the
		// reason a deactivation gives (a device move), or disabled.
		var why *string
		if d.Target == "inactive" {
			why = d.StoppedReason
		}
		if w.AppliedDeploymentUUID != nil {
			reason := "disabled"
			switch {
			case why != nil:
				reason = *why
			case d.Target == "active":
				reason = "superseded"
			}
			if _, err := db.Exec(ctx, `update public.automation_deployments set stopped_reason = ? where uuid = ? and stopped_reason is null`, reason, *w.AppliedDeploymentUUID); err != nil {
				return nil, err
			}
		}
		var applied *string
		state := "applied"
		if d.Target == "active" {
			applied = &d.UUID
			if d.StoppedReason != nil {
				state = "suspended"
			}
		} else {
			state = "inactive"
			if why != nil && *why == movedReason {
				state = "suspended"
			}
		}
		if err := setWorkflow(ctx, w, w.DesiredDeploymentUUID, applied, nil, state, now); err != nil {
			return nil, err
		}
	}

	return done(), audit.Record(ctx, audit.Entry{Action: "workflow.deployment_" + status, Organization: &target.organization.ID, SubjectUUID: w.UUID,
		Details: map[string]any{"operation_uuid": d.UUID}})
}

// workflowAlert is an alert of a workflow's execution.
type workflowAlert struct {
	ID                     int64
	UUID                   string
	Episode                int64
	ActivatedAt            *time.Time
	ClearedAt              *time.Time
	AcknowledgedAt         *time.Time
	ActivationTransitionID *string
	ClearTransitionID      *string
	StoppedReason          *string
}

const workflowAlertColumns = `id, uuid::text as uuid, episode, activated_at, cleared_at, acknowledged_at, activation_transition_id, clear_transition_id, stopped_reason`

// projectAlert is AlertProjector::project: a transition opens or closes its episode's
// alert, once, with its line in the event log, its event for applications and its
// audit entry, and counts an activation against the account's allowance; then the
// people the automation names are told (notifyRecipients).
func projectAlert(ctx context.Context, target *automationTarget, transition map[string]any, now time.Time) error {
	d, w := target.deployment, target.workflow
	episode := phpInteger(transition["episode"])
	alerts, err := db.Select[struct{ ID int64 }](ctx, `select id from public.automation_alerts where automation_deployment_id = ? and episode = ? limit 1`, d.ID, episode)
	if err != nil {
		return err
	}
	if len(alerts) == 0 {
		id, err := db.SelectOne[int64](ctx, `insert into public.automation_alerts (uuid, organization_id, automation_workflow_id, automation_deployment_id, episode, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?, ?) returning id`, target.organization.ID, w.ID, d.ID, episode, now, now)
		if err != nil {
			return err
		}
		// Every device the execution reads, so the alert is found from each of them.
		read, err := json.Marshal(readDevices(d.definition()))
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.automation_alert_devices (automation_alert_id, device_id)
			select ?, id from public.devices where organization_id = ? and uuid::text in (select value from jsonb_array_elements_text(?::jsonb))`,
			id, target.organization.ID, string(read)); err != nil {
			return err
		}
		alerts = append(alerts, struct{ ID int64 }{id})
	}
	locked, err := db.Select[workflowAlert](ctx, `select `+workflowAlertColumns+` from public.automation_alerts where id = ? for update`, alerts[0].ID)
	if err != nil || len(locked) == 0 {
		return err
	}
	alert := locked[0]
	active := transition["type"] == "activated"
	column, stamp, done := "clear_transition_id", "cleared_at", alert.ClearTransitionID
	if active {
		column, stamp, done = "activation_transition_id", "activated_at", alert.ActivationTransitionID
	}
	// Ended when its device moved; the runtime's late transitions change nothing.
	if done != nil || (alert.StoppedReason != nil && *alert.StoppedReason == movedReason) {
		return nil
	}
	occurred, _ := rules.ParseTime(transition["occurred_at"].(string))
	if _, err := db.Exec(ctx, `update public.automation_alerts set `+column+` = ?, `+stamp+` = ?, updated_at = ? where id = ?`,
		transition["id"], wallClock(occurred), now, alert.ID); err != nil {
		return err
	}
	if reread, err := db.Select[workflowAlert](ctx, `select `+workflowAlertColumns+` from public.automation_alerts where id = ?`, alert.ID); err != nil || len(reread) == 0 {
		return err
	} else {
		alert = reread[0]
	}
	if active {
		if err := countAlert(ctx, target.organization.ID, now); err != nil {
			return err
		}
	}
	summary := "Workflow condition cleared; episode " + strconv.FormatInt(alert.Episode, 10) + "."
	status := "resolved"
	if active {
		summary, status = "Workflow condition activated; episode "+strconv.FormatInt(alert.Episode, 10)+".", "firing"
	}
	if err := recordNotification(ctx, notice{source: "workflow", event: alert.UUID + ":" + transition["type"].(string), incident: alert.UUID,
		organization: target.organization.ID, severity: "warning", status: status, title: w.Name, summary: summary,
		link: "/organizations/" + target.organization.UUID + "/alerts/" + alert.UUID, occurred: wallClock(occurred).Format("2006-01-02 15:04:05")}, now); err != nil {
		return err
	}
	if err := journalAlert(ctx, target, alert, transition["type"].(string), now); err != nil {
		return err
	}
	if err := audit.Record(ctx, audit.Entry{Action: "alert." + transition["type"].(string), Organization: &target.organization.ID, SubjectUUID: alert.UUID,
		Details: map[string]any{"transition_id": transition["id"], "episode": alert.Episode}}); err != nil {
		return err
	}
	// A late activation fills history without reopening or notifying an already
	// cleared episode, and a clear that comes first never invents an activation.
	if (active && alert.ClearedAt != nil) || (!active && alert.ActivatedAt == nil) {
		return nil
	}
	var settings php.Value
	if w.NotificationSettings != nil {
		settings, _ = php.Decode([]byte(*w.NotificationSettings))
	}
	enabled, _ := keyOf(settings, "enabled")
	onClear, _ := keyOf(settings, "notify_on_clear")
	if !rules.Truthy(enabled) || (!active && !rules.Truthy(onClear)) || d.StoppedReason != nil {
		return nil
	}

	return notifyRecipients(ctx, target, alert, transition, settings)
}

// countAlert counts one alert against the organization's billing account in the
// month the platform records it, as overage past the allowance; it never stops the
// alert.
func countAlert(ctx context.Context, organization int64, now time.Time) error {
	found, err := db.Select[struct {
		Account *int64
		ID      int64
		Name    string
		UUID    string
	}](ctx, `select billing_account_id as account, id, name, uuid::text as uuid from public.organizations where id = ?`, organization)
	if err != nil || len(found) == 0 || found[0].Account == nil {
		return err
	}
	exists, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.billing_accounts where id = ?)`, *found[0].Account)
	if err != nil || !exists {
		return err
	}
	o := found[0]
	id := o.ID

	return addUsage(ctx, *o.Account, &usageSharer{ID: &id, Name: o.Name, uuid: o.UUID}, "alerts", now, 1, now)
}

// readDevices is DeploymentGraph::readDeviceUuids: the devices an execution reads. A
// rule's single binding; else the bindings its source nodes read, or the first when
// none says.
func readDevices(definition php.Value) []string {
	if binding, has := keyOf(definition, "binding"); has {
		if single, has := keyOf(binding, "device_uuid"); has && single != nil {
			if text, isText := single.(string); isText {
				if api.IsUUID(text) {
					return []string{text}
				}

				return []string{}
			}
		}
	}
	var bindings []php.Value
	if listed, has := keyOf(definition, "bindings"); has {
		if object, isArray := php.ObjectOf(listed); isArray {
			for _, key := range object.Keys {
				if _, isArray := php.ObjectOf(object.Values[key]); isArray {
					bindings = append(bindings, object.Values[key])
				}
			}
		}
	}
	roles := map[string]bool{}
	if nodes, has := keyOf(definition, "nodes"); has {
		if object, isArray := php.ObjectOf(nodes); isArray {
			for _, key := range object.Keys {
				node := object.Values[key]
				if kind, _ := keyOf(node, "type"); kind == "source.parameter.v1" {
					config, _ := keyOf(node, "config")
					if role, _ := keyOf(config, "binding"); role != nil {
						if text, isText := role.(string); isText && text != "" {
							roles[text] = true
						}
					}
				}
			}
		}
	}
	read := bindings
	if len(roles) == 0 {
		read = bindings[:min(1, len(bindings))]
	} else {
		read = nil
		for _, binding := range bindings {
			role, _ := keyOf(binding, "role")
			if roles[rules.String(role)] {
				read = append(read, binding)
			}
		}
	}
	uuids := []string{}
	seen := map[string]bool{}
	for _, binding := range read {
		uuid, _ := keyOf(binding, "device_uuid")
		if text, isText := uuid.(string); isText && api.IsUUID(text) && !seen[text] {
			seen[text] = true
			uuids = append(uuids, text)
		}
	}

	return uuids
}

// journalAlert is EventJournal::alert: a workflow alert's change, once, in its
// organization's stream for the applications granted its device.
func journalAlert(ctx context.Context, target *automationTarget, alert workflowAlert, change string, now time.Time) error {
	organization := target.organization.ID
	if _, err := db.Exec(ctx, `insert into public.integration_streams (organization_id, sequence) values (?, 0) on conflict do nothing`, organization); err != nil {
		return err
	}
	sequence, err := db.SelectOne[int64](ctx, `select sequence from public.integration_streams where organization_id = ? for update`, organization)
	if err != nil {
		return err
	}
	kind := "alert." + change + ".v1"
	known, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.integration_events where resource_uuid = ? and type = ?)`, alert.UUID, kind)
	if err != nil || known {
		return err
	}
	occurred := alert.ActivatedAt
	switch change {
	case "cleared":
		occurred = alert.ClearedAt
	case "acknowledged":
		occurred = alert.AcknowledgedAt
	}
	device, err := snapshotDevice(ctx, target, alert)
	if err != nil {
		return err
	}
	stopped, err := db.SelectOne[*string](ctx, `select stopped_reason from public.automation_deployments where id = ?`, target.deployment.ID)
	if err != nil {
		return err
	}
	condition := "active"
	if alert.ClearedAt != nil {
		condition = "cleared"
	}
	snapshot, err := json.Marshal(struct {
		UUID                   string  `json:"uuid"`
		Episode                int64   `json:"episode"`
		ActivatedAt            *string `json:"activated_at"`
		ClearedAt              *string `json:"cleared_at"`
		AcknowledgedAt         *string `json:"acknowledged_at"`
		Condition              string  `json:"condition"`
		WorkflowUUID           string  `json:"workflow_uuid"`
		WorkflowName           string  `json:"workflow_name"`
		DeviceUUID             *string `json:"device_uuid"`
		ExecutionStoppedReason *string `json:"execution_stopped_reason"`
	}{alert.UUID, alert.Episode, carbonJSON(alert.ActivatedAt), carbonJSON(alert.ClearedAt), carbonJSON(alert.AcknowledgedAt), condition,
		target.workflow.UUID, target.workflow.Name, device, stopped})
	if err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `insert into public.integration_events (uuid, organization_id, sequence, device_uuid, resource_uuid, type, snapshot, occurred_at, recorded_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, ?::json, ?, ?)`, organization, sequence+1, device, alert.UUID, kind, string(snapshot), occurred, now); err != nil {
		return err
	}
	_, err = db.Exec(ctx, `update public.integration_streams set sequence = ? where organization_id = ?`, sequence+1, organization)

	return err
}

// carbonJSON is a time as Carbon writes it to JSON.
func carbonJSON(t *time.Time) *string {
	if t == nil {
		return nil
	}
	text := t.UTC().Format("2006-01-02T15:04:05.000000Z")

	return &text
}

// snapshotDevice is the one device an alert's snapshot names (AlertSnapshot::device):
// a rule's single binding; for a DAG automation the first device it reads that the
// alert lists, else its first binding.
func snapshotDevice(ctx context.Context, target *automationTarget, alert workflowAlert) (*string, error) {
	definition := target.deployment.definition()
	binding, _ := keyOf(definition, "binding")
	if single, _ := keyOf(binding, "device_uuid"); single != nil {
		text := rules.String(single)

		return &text, nil
	}
	listed, err := db.Select[string](ctx, `select d.uuid::text from public.automation_alert_devices l join public.devices d on d.id = l.device_id where l.automation_alert_id = ?`, alert.ID)
	if err != nil {
		return nil, err
	}
	for _, uuid := range readDevices(definition) {
		for _, one := range listed {
			if one == uuid {
				return &uuid, nil
			}
		}
	}
	bindings, _ := keyOf(definition, "bindings")
	first, _ := keyOf(bindings, "0")
	if bound, _ := keyOf(first, "device_uuid"); bound != nil {
		text := rules.String(bound)

		return &text, nil
	}

	return nil, nil
}

// geofenceEvent is GeofenceEventJournal::record: a transition of a workflow that
// watches a geofence becomes the geofence's event, once, and its event for
// applications.
func geofenceEvent(ctx context.Context, target *automationTarget, transition map[string]any, kind string, now time.Time) error {
	assignments, err := db.Select[struct {
		ID, OrganizationID, GeofenceID, BindingID int64
		UUID                                      string
	}](ctx, `select id, organization_id, geofence_id, device_location_binding_id as binding_id, uuid::text as uuid from public.geofence_assignments
		where automation_workflow_id = ? order by id limit 1`, target.workflow.ID)
	if err != nil || len(assignments) == 0 {
		return err
	}
	assignment := assignments[0]
	known, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.geofence_events where transition_id = ?)`, transition["id"])
	if err != nil || known {
		return err
	}
	devices, err := db.Select[string](ctx, `select d.uuid::text from public.device_location_bindings b join public.devices d on d.id = b.device_id where b.id = ?`, assignment.BindingID)
	if err != nil {
		return err
	}
	fences, err := db.Select[struct{ UUID, Name string }](ctx, `select uuid::text as uuid, name from public.geofences where id = ?`, assignment.GeofenceID)
	if err != nil {
		return err
	}
	if len(devices) == 0 || len(fences) == 0 {
		return errGone
	}
	event, has := transition["event_id"]
	if !has {
		return errMalformed
	}
	if !rules.Truthy(rules.From(event)) {
		event = nil
	}
	source, err := bound(event)
	if err != nil {
		return err
	}
	uuid, err := db.SelectOne[string](ctx, `select gen_random_uuid()::text`)
	if err != nil {
		return err
	}
	snapshot, err := json.Marshal(struct {
		UUID            string `json:"uuid"`
		GeofenceUUID    string `json:"geofence_uuid"`
		GeofenceName    string `json:"geofence_name"`
		AssignmentUUID  string `json:"assignment_uuid"`
		DeviceUUID      string `json:"device_uuid"`
		Type            string `json:"type"`
		SourceEventUUID any    `json:"source_event_uuid"`
		OccurredAt      any    `json:"occurred_at"`
	}{uuid, fences[0].UUID, fences[0].Name, assignment.UUID, devices[0], kind, source, transition["occurred_at"]})
	if err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `insert into public.geofence_events (uuid, organization_id, geofence_id, geofence_assignment_id, transition_id, type, source_event_uuid, snapshot, occurred_at, recorded_at)
		values (?, ?, ?, ?, ?, ?, ?, ?::json, ?::timestamptz, ?)`, uuid, assignment.OrganizationID, assignment.GeofenceID, assignment.ID, transition["id"], kind, source,
		string(snapshot), transition["occurred_at"], now); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `insert into public.integration_streams (organization_id, sequence) values (?, 0) on conflict do nothing`, assignment.OrganizationID); err != nil {
		return err
	}
	sequence, err := db.SelectOne[int64](ctx, `select sequence from public.integration_streams where organization_id = ? for update`, assignment.OrganizationID)
	if err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `insert into public.integration_events (uuid, organization_id, sequence, device_uuid, resource_uuid, type, snapshot, occurred_at, recorded_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, ?::json, ?::timestamptz, ?)`, assignment.OrganizationID, sequence+1, devices[0], uuid, "geofence."+kind+".v1",
		string(snapshot), transition["occurred_at"], now); err != nil {
		return err
	}
	_, err = db.Exec(ctx, `update public.integration_streams set sequence = ? where organization_id = ?`, sequence+1, assignment.OrganizationID)

	return err
}

// ReadDevices is readDevices for the integration API's alert snapshot.
func ReadDevices(definition php.Value) []string { return readDevices(definition) }
