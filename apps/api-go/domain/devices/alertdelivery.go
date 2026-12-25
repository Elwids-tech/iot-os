package devices

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/queue"

	"app/domain/branding"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
	"app/support/smtp"
)

// Who an automation alert tells (spec 011, spec 022, spec 033): for each person the
// automation names, an email delivery the alerts worker sends, the bell's copy, and a
// push delivery for those with push on, written with the transition.

const (
	emailChannel  = "email"
	pushChannel   = "push"
	bellType      = "alert"
	alertMessages = "alerts.iot-os.local"
)

// notifyRecipients is the end of AlertProjector::project: the deliveries, the bell's
// copies and the queued emails and pushes of one transition, in its transaction. The
// jobs are queued once the transaction commits, so a transition rolled back sends
// nothing (the PHP application queues them inside it).
func notifyRecipients(ctx context.Context, target *automationTarget, alert workflowAlert, transition map[string]any, settingsOf php.Value) error {
	listed, _ := keyOf(settingsOf, "recipient_ids")
	var recipients []int64
	if object, isArray := php.ObjectOf(listed); isArray {
		for _, key := range object.Keys {
			switch id := object.Values[key].(type) {
			case php.Int:
				recipients = append(recipients, int64(id))
			case string:
				parsed, err := strconv.ParseInt(id, 10, 64)
				if err != nil {
					return errMalformed
				}
				recipients = append(recipients, parsed)
			default:
				return errMalformed
			}
		}
	}
	if len(recipients) == 0 {
		return nil
	}
	// Recipients with push on and a device, when the deployment can push.
	var pushing []int64
	if settings.From(ctx).Push {
		found, err := db.Select[struct{ UserID int64 }](ctx, `select p.user_id from public.notification_preferences p
			where p.user_id = any(?::bigint[]) and p.push_enabled and exists (select 1 from public.push_devices d where d.user_id = p.user_id)`, bigints(recipients))
		if err != nil {
			return err
		}
		for _, row := range found {
			pushing = append(pushing, row.UserID)
		}
	}
	people, err := db.Select[struct{ ID int64 }](ctx, `select id from public.users where id = any(?::bigint[])`, bigints(recipients))
	if err != nil {
		return err
	}
	bell, err := bellOf(ctx, target, alert, transition)
	if err != nil {
		return err
	}
	now := date.Now(ctx)
	clock := now.UTC().Format(time.DateTime)
	for _, recipient := range recipients {
		created, err := db.Select[struct{ UUID string }](ctx, `insert into public.automation_alert_deliveries (uuid, automation_alert_id, recipient_id, type, channel, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?, ?) on conflict (automation_alert_id, recipient_id, type, channel) do nothing returning uuid::text as uuid`,
			alert.ID, recipient, transition["type"], emailChannel, wallClock(now), wallClock(now))
		if err != nil {
			return err
		}
		if len(created) == 0 {
			continue
		}
		if _, err := queue.Dispatch(ctx, DeliverAlertEmail{Delivery: created[0].UUID}); err != nil {
			return err
		}
		// The bell's copy, whatever the person's email preferences; one each, as each
		// carries its own id.
		if slices.ContainsFunc(people, func(p struct{ ID int64 }) bool { return p.ID == recipient }) {
			if _, err := db.Exec(ctx, `insert into public.notifications (id, type, notifiable_type, notifiable_id, data, read_at, created_at, updated_at)
				values (?::uuid, ?, ?, ?, ?::jsonb, null, ?::timestamp, ?::timestamp)`,
				queue.NewID(), bellType, php.User, recipient, bell, clock, clock); err != nil {
				return err
			}
		}
		// Push follows the bell (spec 033, FR-018); the job applies the person's levels
		// and switches.
		if !slices.Contains(pushing, recipient) {
			continue
		}
		pushed, err := db.Select[struct{ UUID string }](ctx, `insert into public.automation_alert_deliveries (uuid, automation_alert_id, recipient_id, type, channel, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?, ?) on conflict (automation_alert_id, recipient_id, type, channel) do nothing returning uuid::text as uuid`,
			alert.ID, recipient, transition["type"], pushChannel, wallClock(now), wallClock(now))
		if err != nil {
			return err
		}
		if len(pushed) > 0 {
			if _, err := queue.Dispatch(ctx, DeliverAlertPush{Delivery: pushed[0].UUID}); err != nil {
				return err
			}
		}
	}

	return nil
}

// bellOf is what the bell shows of a transition, with names as they are now
// (AlertProjector::bell and AlertTransitionNotification::toDatabase).
func bellOf(ctx context.Context, target *automationTarget, alert workflowAlert, transition map[string]any) (string, error) {
	device, err := boundDevice(ctx, target.organization.ID, target.deployment.definition())
	if err != nil {
		return "", err
	}
	occurred, _ := rules.ParseTime(transition["occurred_at"].(string))
	kind := "cleared"
	if transition["type"] == "activated" {
		kind = "activated"
	}
	data := map[string]any{
		"v": 1, "source": "workflow",
		"organization_uuid": target.organization.UUID, "alert_uuid": alert.UUID, "episode": alert.Episode, "transition": kind,
		"occurred_at":   occurred.UTC().Format("2006-01-02T15:04:05Z"),
		"workflow_uuid": target.workflow.UUID, "workflow_name": target.workflow.Name,
		"device_uuid": nil, "device_name": nil,
	}
	if device != nil {
		data["device_uuid"], data["device_name"] = device.UUID, device.Name
	}
	encoded, err := json.Marshal(data)

	return string(encoded), err
}

type namedDevice struct {
	UUID string
	Name string
}

// boundDevice is the device an execution is bound to, as on the Alerts page
// (AlertQuery::boundDevice): its single binding, else its first. Nil when that names no
// device of the organization.
func boundDevice(ctx context.Context, organization int64, definition php.Value) (*namedDevice, error) {
	var bound php.Value
	if binding, has := keyOf(definition, "binding"); has {
		bound, _ = keyOf(binding, "device_uuid")
	}
	if bound == nil {
		if bindings, has := keyOf(definition, "bindings"); has {
			if first, has := keyOf(bindings, "0"); has {
				bound, _ = keyOf(first, "device_uuid")
			}
		}
	}
	text, isText := bound.(string)
	if !isText || text == "" || text == "0" {
		return nil, nil
	}
	found, err := db.Select[namedDevice](ctx, `select uuid::text as uuid, name from public.devices where organization_id = ? and uuid::text = ? limit 1`, organization, text)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

func bigints(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}

	return "{" + strings.Join(parts, ",") + "}"
}

// DeliverAlertEmail is the PHP job of that name on the alerts queue: it sends one
// delivery's email once the recipient may still have it, and tries again for a day.
type DeliverAlertEmail struct {
	Delivery   string `json:"delivery_uuid"`
	Generation int64  `json:"generation"`
}

func (DeliverAlertEmail) JobOptions() queue.Options {
	return queue.Options{
		Queue:    "alerts",
		RetryFor: 24 * time.Hour,
		Backoff:  []time.Duration{10 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute},
		Timeout:  30 * time.Second,
	}
}

// errTransport asks the queue to try a delivery again later.
var errTransport = errors.New("Alert email transport failed; retry scheduled.")

type alertDelivery struct {
	ID              int64
	UUID            string
	AlertID         int64
	RecipientID     int64
	Type            string
	Status          string
	Attempts        int64
	CycleAttempts   int64
	RetryGeneration int64
}

func (j DeliverAlertEmail) Handle(ctx context.Context) error {
	var release, retry bool
	err := db.Transaction(ctx, func(ctx context.Context) error {
		found, err := db.Select[alertDelivery](ctx, `select id, uuid::text as uuid, automation_alert_id as alert_id, recipient_id, type, status, attempts, cycle_attempts, retry_generation
			from public.automation_alert_deliveries where uuid::text = ? for update`, j.Delivery)
		if err != nil || len(found) == 0 {
			return err
		}
		delivery := found[0]
		if delivery.RetryGeneration != j.Generation || slices.Contains([]string{"sent", "cancelled", "failed"}, delivery.Status) {
			return nil
		}
		now := date.Now(ctx)
		verdict, err := checkRecipient(ctx, delivery, emailChannel)
		if err != nil {
			return err
		}
		switch {
		case verdict.release:
			release = true

			return nil
		case verdict.cancel != "":
			_, err := db.Exec(ctx, `update public.automation_alert_deliveries set status = 'cancelled', diagnostic = ?, updated_at = ? where id = ?`,
				verdict.cancel, wallClock(now), delivery.ID)

			return err
		}
		delivery.Attempts++
		delivery.CycleAttempts++
		failed := mail.Send(ctx, alertEmail(ctx, delivery, verdict)) != nil
		status, diagnostic, attempt := "sent", (*string)(nil), "accepted"
		var sent *time.Time
		if failed {
			status, attempt = "pending", "transport_failed"
			if delivery.CycleAttempts >= 5 {
				status = "failed"
			}
			reason := "Email transport failed; delivery may be uncertain."
			diagnostic = &reason
		} else {
			at := wallClock(now)
			sent = &at
		}
		if _, err := db.Exec(ctx, `update public.automation_alert_deliveries set status = ?, diagnostic = ?, attempts = ?, cycle_attempts = ?,
				sent_at = coalesce(?, sent_at), updated_at = ? where id = ?`,
			status, diagnostic, delivery.Attempts, delivery.CycleAttempts, sent, wallClock(now), delivery.ID); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.automation_alert_delivery_attempts (automation_alert_delivery_id, attempt, status, created_at) values (?, ?, ?, ?)`,
			delivery.ID, delivery.Attempts, attempt, wallClock(now)); err != nil {
			return err
		}
		retry = failed && status != "failed"

		return nil
	})
	switch {
	case err != nil:
		return err
	case release:
		return queue.Release(30 * time.Second)
	case retry:
		return errTransport
	}

	return nil
}

// Failed gives up on a delivery still waiting once its day of tries is over.
func (j DeliverAlertEmail) Failed(ctx context.Context, _ error) error {
	_, err := db.Exec(ctx, `update public.automation_alert_deliveries set status = 'failed', diagnostic = 'Delivery retry deadline expired or worker failed.', updated_at = ?
		where uuid::text = ? and retry_generation = ? and status = 'pending'`, wallClock(date.Now(ctx)), j.Delivery, j.Generation)

	return err
}

// recipientVerdict is AlertRecipientVerdict: send, cancel with a reason, or wait.
type recipientVerdict struct {
	cancel  string
	release bool
	alert   struct {
		UUID        string
		Episode     int64
		ActivatedAt *time.Time
		ClearedAt   *time.Time
	}
	workflow     automationWorkflow
	definition   php.Value
	email        string
	organization struct {
		ID               int64
		UUID             string
		Name             string
		BillingAccountID *int64
	}
}

// checkRecipient is AlertRecipientCheck::forEmail and ::forPush, the checks every send
// repeats: the alert is an automation's, the recipient is still a verified member who
// may view devices, their preferences allow the channel and level (and for push, a
// device that reaches the organization), the automation still names them and its alert
// is not muted, its execution has not stopped or been replaced, and an activation has not cleared yet.
func checkRecipient(ctx context.Context, delivery alertDelivery, channel string) (*recipientVerdict, error) {
	var verdict recipientVerdict
	alerts, err := db.Select[struct {
		Kind           *string
		UUID           string
		Episode        int64
		ActivatedAt    *time.Time
		ClearedAt      *time.Time
		OrganizationID int64
		WorkflowID     *int64
		DeploymentID   *int64
	}](ctx, `select kind, uuid::text as uuid, episode, activated_at, cleared_at, organization_id, automation_workflow_id as workflow_id, automation_deployment_id as deployment_id
		from public.automation_alerts where id = ?`, delivery.AlertID)
	if err != nil {
		return nil, err
	}
	if len(alerts) == 0 {
		return nil, errors.New("the alert of delivery " + delivery.UUID + " is gone")
	}
	alert := alerts[0]
	if alert.Kind != nil && *alert.Kind != "workflow" {
		verdict.cancel = "Automation alert emails are sent for automation alerts only."
		if channel == pushChannel {
			verdict.cancel = "Automation alert pushes are sent for automation alerts only."
		}

		return &verdict, nil
	}
	verdict.alert.UUID, verdict.alert.Episode, verdict.alert.ActivatedAt, verdict.alert.ClearedAt = alert.UUID, alert.Episode, alert.ActivatedAt, alert.ClearedAt
	workflows, err := db.Select[automationWorkflow](ctx, `select id, uuid::text as uuid, name, deployment_generation, desired_deployment_uuid::text as desired_deployment_uuid,
		applied_deployment_uuid::text as applied_deployment_uuid, pending_operation_uuid::text as pending_operation_uuid, notification_settings::text as notification_settings,
		alerts_muted_at, alerts_muted_until from public.automation_workflows where id = ?`, alert.WorkflowID)
	if err != nil {
		return nil, err
	}
	deployments, err := db.Select[automationDeployment](ctx, `select id, uuid::text as uuid, generation, target, status, definition::text as definition,
		definition_hash, stopped_reason from public.automation_deployments where id = ?`, alert.DeploymentID)
	if err != nil {
		return nil, err
	}
	if len(workflows) == 0 || len(deployments) == 0 {
		return nil, errors.New("the automation of delivery " + delivery.UUID + " is gone")
	}
	workflow, deployment := workflows[0], deployments[0]
	verdict.workflow, verdict.definition = workflow, deployment.definition()
	var notification php.Value
	if workflow.NotificationSettings != nil {
		notification, _ = php.Decode([]byte(*workflow.NotificationSettings))
	}

	users, err := db.Select[struct {
		Email        string
		Verified     bool
		IsSuperAdmin bool
		Member       bool
		EmailEnabled *bool
		Grid         *string
	}](ctx, `select u.email, u.email_verified_at is not null as verified, u.is_super_admin,
			exists (select 1 from public.organization_user m where m.user_id = u.id and m.organization_id = ?) as member,
			p.email_enabled, p.grid::text as grid
		from public.users u left join public.notification_preferences p on p.user_id = u.id where u.id = ?`, alert.OrganizationID, delivery.RecipientID)
	if err != nil {
		return nil, err
	}
	organizations, err := db.Select[struct {
		ID               int64
		UUID             string
		Name             string
		BillingAccountID *int64
	}](ctx, `select id, uuid::text as uuid, name, billing_account_id from public.organizations where id = ?`, alert.OrganizationID)
	if err != nil {
		return nil, err
	}
	allowed := len(users) > 0 && len(organizations) > 0 && users[0].Verified && users[0].Member
	if allowed && !users[0].IsSuperAdmin {
		actor := approver{ID: delivery.RecipientID}
		if allowed, err = actor.may(ctx, alert.OrganizationID, "Device.view"); err != nil {
			return nil, err
		}
	}
	// Workflow alerts carry no severity of their own; every activation is a warning.
	level := "warning"
	if delivery.Type == "cleared" {
		level = "recovery"
	}
	enabled, _ := keyOf(notification, "enabled")
	onClear, _ := keyOf(notification, "notify_on_clear")
	named := false
	if listed, has := keyOf(notification, "recipient_ids"); has {
		if object, isArray := php.ObjectOf(listed); isArray {
			for _, key := range object.Keys {
				if id, isInt := object.Values[key].(php.Int); isInt && int64(id) == delivery.RecipientID {
					named = true
				}
			}
		}
	}
	preference := ""
	if allowed {
		if preference, err = channelPreference(ctx, channel, delivery.RecipientID, organizations[0].ID, organizations[0].BillingAccountID, level, users[0].EmailEnabled, users[0].Grid); err != nil {
			return nil, err
		}
	}
	switch {
	case !allowed:
		verdict.cancel = "Recipient access is no longer valid."
	case preference != "":
		verdict.cancel = preference
	case !rules.Truthy(enabled) || !named || (delivery.Type == "cleared" && !rules.Truthy(onClear)):
		verdict.cancel = "Notification subscription was removed or disabled."
	case workflow.mutedNow(ctx):
		verdict.cancel = "The automation's alert is muted."
	case deployment.StoppedReason != nil || deployment.Status == "failed" || workflow.DesiredDeploymentUUID == nil:
		verdict.cancel = "Workflow execution has stopped or disable was requested."
	case delivery.Type == "activated" && alert.ClearedAt != nil:
		verdict.cancel = "Condition cleared before activation " + channel + " was sent."
	case deployment.Status == "pending":
		verdict.release = true
	case workflow.AppliedDeploymentUUID == nil || *workflow.AppliedDeploymentUUID != deployment.UUID:
		verdict.cancel = "Workflow execution was replaced."
	}
	if verdict.cancel != "" || verdict.release {
		return &verdict, nil
	}
	verdict.email = users[0].Email
	o := organizations[0]
	verdict.organization.ID, verdict.organization.UUID, verdict.organization.Name, verdict.organization.BillingAccountID = o.ID, o.UUID, o.Name, o.BillingAccountID

	return &verdict, nil
}

// emailAllows is Preferences::allows for automation alerts: email on, and the level on
// for automations. A person who never saved preferences has every automation email.
func emailAllows(enabled *bool, grid *string, level string) bool {
	if enabled == nil {
		return true
	}
	if !*enabled || grid == nil {
		return false
	}
	decoded, ok := php.Decode([]byte(*grid))
	if !ok {
		return false
	}
	workflow, _ := keyOf(decoded, "workflow")
	value, _ := keyOf(workflow, level)

	return rules.Truthy(value)
}

// alertEmail is the PHP AlertEmail: plain text about one alert episode that names the
// device and links to the alert and its automation in the portal. A brand in effect
// signs it; the sending address never changes.
func alertEmail(ctx context.Context, delivery alertDelivery, v *recipientVerdict) mail.Message {
	device, _ := boundDevice(ctx, v.organization.ID, v.definition)
	deviceName := ""
	if device != nil {
		deviceName = device.Name
	}
	named := deviceName != "" && deviceName != "0"
	title := v.workflow.Name
	if named && !strings.Contains(strings.ToLower(v.workflow.Name), strings.ToLower(deviceName)) {
		title = v.workflow.Name + " — " + deviceName
	}
	occurred, since, state := v.alert.ClearedAt, "Cleared at", "cleared"
	if delivery.Type == "activated" {
		occurred, since, state = v.alert.ActivatedAt, "Active since", "active"
	}
	when := ""
	if occurred != nil {
		when = occurred.UTC().Format("2 Jan 2006, 15:04:05")
	}
	portal := settings.From(ctx).Portal
	if address, err := branding.MainURL(ctx, v.organization.BillingAccountID); err == nil && address != nil {
		portal = strings.TrimRight(*address, "/")
	}
	link := func(path string) string {
		return portal + "/organizations/" + v.organization.UUID + "/" + path
	}

	var text strings.Builder
	text.WriteString(title + "\n\n")
	text.WriteString(since + " " + when + " UTC\n")
	text.WriteString("Organization: " + v.organization.Name + "\n")
	if named {
		text.WriteString("Device: " + deviceName + "\n")
	}
	text.WriteString("\nOpen this alert: " + link("alerts/"+v.alert.UUID) + "\n")
	text.WriteString("Open the automation: " + link("automation/"+v.workflow.UUID) + "\n\n")
	text.WriteString("Condition clearing and operator acknowledgement are separate. This email does not acknowledge the alert; acknowledge it on the alert page.\n\n")
	text.WriteString("Reference: alert " + v.alert.UUID + ", episode " + strconv.FormatInt(v.alert.Episode, 10) + ".\n")
	text.WriteString("You receive this because you are a recipient of this automation's alerts. Change recipients in Settings → Notifications (" +
		link("settings/notifications") + ") or switch these emails off in Settings → Email.\n")

	message := mail.Message{
		To:      []mail.Address{{Email: v.email}},
		Subject: "IoT alert " + state + ": " + title,
		Text:    text.String(),
		Options: []mail.TransportOption{smtp.MessageID{ID: delivery.UUID + "@" + alertMessages}},
	}
	if v.organization.BillingAccountID != nil {
		if brands, err := branding.InEffect(ctx, []int64{*v.organization.BillingAccountID}); err == nil {
			if brand, has := brands[*v.organization.BillingAccountID]; has {
				message.From = mail.Address{Email: settings.From(ctx).MailFrom, Name: brand.ProductName}
			}
		}
	}

	return message
}

// notificationKeepDays is how long the bell keeps a notification, read or unread
// (PruneAlertNotifications::DAYS, spec 022 FR-012).
const notificationKeepDays = 90

// PruneAlertNotifications is `alerts:prune-notifications`: the bell's notifications
// older than 90 days go, in batches of 1000, and the push summaries beside them. The
// alerts stay.
func PruneAlertNotifications(ctx context.Context) (notifications, summaries int64, err error) {
	cutoff := date.Now(ctx).UTC().AddDate(0, 0, -notificationKeepDays).Format(time.DateTime)
	for {
		result, err := db.Exec(ctx, `delete from public.notifications where id in (
			select id from public.notifications where type = ? and created_at < ?::timestamp limit 1000)`, bellType, cutoff)
		if err != nil {
			return notifications, 0, err
		}
		batch, err := result.RowsAffected()
		if err != nil {
			return notifications, 0, err
		}
		notifications += batch
		if batch < 1000 {
			break
		}
	}
	result, err := db.Exec(ctx, `delete from public.push_summaries where created_at < ?::timestamp at time zone 'UTC'`, cutoff)
	if err != nil {
		return notifications, 0, err
	}
	summaries, err = result.RowsAffected()

	return notifications, summaries, err
}
