package devices

import (
	"context"
	"errors"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/httpclient"
	"go.laravel.com/queue"

	"app/support/outbox"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
	"app/support/webpush"
)

// Alert pushes (spec 033): each transition pushed to every device a recipient has that
// reaches the organization, after the checks email makes; from the fourth activation
// in a minute from one organization, a summary at the minute's end instead.

const (
	// pushBurst activations pushed in a minute open a summary (PushSummary::BURST).
	pushBurst = 3
	// pushWindow is how long a summary gathers (PushSummary::WINDOW_SECONDS).
	pushWindow = 60 * time.Second
	// pushTTL is how long a push service keeps an undelivered push (FR-026).
	pushTTL = 86400
	// pushName is the longest name a push carries.
	pushName = 120
	// summarised is a delivery a summary carries (AlertDelivery::SUMMARISED).
	summarised = "summarised"
	// pushCycles is how many sends a delivery gets before it fails.
	pushCycles = 5
)

var (
	errPushRetry    = errors.New("Push services did not answer; retry scheduled.")
	errSummaryRetry = errors.New("Push services did not answer for a summary; retry scheduled.")
	// keyMismatch is a 403 that says the subscription was made with another key
	// (Apple's VapidPkHashMismatch, Google's "does not correspond"): the device is gone.
	// Any other 403 is this server's problem and must not delete devices.
	keyMismatch = regexp.MustCompile(`(?i)mismatch|(?:does|do)\s?n[o']t\s+(?:correspond|match)`)
)

// pushJobOptions are both push jobs': the alerts queue, a day of tries, and up to ten
// devices at eight seconds each.
func pushJobOptions() queue.Options {
	return queue.Options{
		Queue:    "alerts",
		RetryFor: 24 * time.Hour,
		Backoff:  []time.Duration{10 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute},
		Timeout:  100 * time.Second,
	}
}

// channelPreference is the part of the recipient check that differs by channel: the
// reason a person's preferences stop this send, or "".
func channelPreference(ctx context.Context, channel string, user, organization int64, account *int64, level string, emailEnabled *bool, grid *string) (string, error) {
	if channel != pushChannel {
		if emailAllows(emailEnabled, grid, level) {
			return "", nil
		}

		return "Recipient email preferences are disabled.", nil
	}
	allows, err := pushAllows(ctx, user, organization, level)
	if err != nil || !allows {
		return "Recipient push preferences are off for this level or organization.", err
	}
	// Devices at another account's address do not count: the alert cannot open there.
	reaching, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.push_devices d where d.user_id = ? and `+reaches+`)`, user, account)
	if err != nil || !reaching {
		return "Recipient has no push devices.", err
	}

	return "", nil
}

// reaches is PushDevice::scopeReaching on `d`, the organization's billing account the
// one parameter: a device at the platform's own address, or at an address of that
// account.
const reaches = `(d.portal_address_id is null or d.portal_address_id in (select a.id from public.portal_addresses a where a.billing_account_id = ?))`

// pushAllows is Preferences::pushAllows: push on, this level on, and the organization
// not switched off.
func pushAllows(ctx context.Context, user, organization int64, level string) (bool, error) {
	rows, err := db.Select[struct {
		Enabled bool
		Levels  *string
		Muted   bool
	}](ctx, `select coalesce(p.push_enabled, false) as enabled, p.push_levels::text as levels,
			exists (select 1 from public.push_organization_mutes m where m.user_id = ? and m.organization_id = ?) as muted
		from (select ?::bigint as user_id) u left join public.notification_preferences p on p.user_id = u.user_id`, user, organization, user)
	if err != nil || len(rows) == 0 || !rows[0].Enabled || rows[0].Levels == nil || rows[0].Muted {
		return false, err
	}
	levels, _ := php.Decode([]byte(*rows[0].Levels))
	on, _ := keyOf(levels, level)

	return rules.Truthy(on), nil
}

// pushDevice is a push_devices row; endpoint and keys are encrypted with APP_KEY.
type pushDevice struct {
	ID              int64
	Label           string
	Endpoint        string
	PublicKey       string
	AuthToken       string
	ContentEncoding string
}

// pushResult is PushResult: how one device's push service answered.
type pushResult struct {
	outcome string
	status  *int
	reason  string
}

// fanOut is PushFanOut: one push to every device a person has, and what came of it.
type fanOut struct {
	results []struct {
		label  string
		result pushResult
	}
}

func (f fanOut) total() int { return len(f.results) }

func (f fanOut) reached() int {
	reached := 0
	for _, r := range f.results {
		if r.result.outcome == "accepted" {
			reached++
		}
	}

	return reached
}

// retryable is a push none accepted while one failed in passing.
func (f fanOut) retryable() bool {
	return f.reached() == 0 && slices.ContainsFunc(f.results, func(r struct {
		label  string
		result pushResult
	}) bool {
		return r.result.outcome == "transport_failed"
	})
}

func (f fanOut) diagnostic() *string {
	var text string
	switch {
	case f.reached() > 0:
		return nil
	case f.total() == 0:
		text = "Recipient has no push devices."
	case f.retryable():
		text = "Push services did not answer; retry scheduled."
	default:
		text = "No device accepted the push."
	}

	return &text
}

// pushToDevices sends payload to the person's devices that reach the organization, in
// the order they registered, and keeps each device's state: reached, failed, or
// deleted once its push service says the subscription is gone.
func pushToDevices(ctx context.Context, user int64, account *int64, payload *php.Object) (fanOut, error) {
	var out fanOut
	devices, err := db.Select[pushDevice](ctx, `select d.id, d.label, d.endpoint, d.public_key, d.auth_token, d.content_encoding
		from public.push_devices d where d.user_id = ? and `+reaches+` order by d.id`, user, account)
	if err != nil {
		return out, err
	}
	body := []byte(php.EncodeStored(payload, true))
	headers := pushHeaders(payload)
	for _, device := range devices {
		result, err := pushOne(ctx, device, body, headers)
		if err != nil {
			return out, err
		}
		out.results = append(out.results, struct {
			label  string
			result pushResult
		}{device.Label, result})
	}

	return out, nil
}

// pushOne is PushSender::send: the push, and the device's state after it: reached,
// failed, or deleted once its push service says the subscription is gone.
func pushOne(ctx context.Context, device pushDevice, body []byte, headers map[string]string) (pushResult, error) {
	result := sendPush(ctx, device, body, headers)
	now := utcNow(ctx)
	var err error
	switch result.outcome {
	case "accepted":
		_, err = db.Exec(ctx, `update public.push_devices set last_reached_at = ? where id = ?`, now, device.ID)
	case "gone":
		_, err = db.Exec(ctx, `delete from public.push_devices where id = ?`, device.ID)
	default:
		status := "no response"
		if result.status != nil {
			status = strconv.Itoa(*result.status)
		}
		_, err = db.Exec(ctx, `update public.push_devices set last_failed_at = ?, last_failure = ? where id = ?`,
			now, php.Limit(strings.TrimSpace(status+" "+result.reason), 255), device.ID)
	}

	return result, err
}

// sendPush is PushSender::send without the bookkeeping: encrypt for the device, send,
// and read the answer.
func sendPush(ctx context.Context, device pushDevice, body []byte, headers map[string]string) pushResult {
	subscription := webpush.Subscription{Encoding: device.ContentEncoding}
	for _, field := range []struct {
		into  *string
		value string
	}{{&subscription.Endpoint, device.Endpoint}, {&subscription.PublicKey, device.PublicKey}, {&subscription.Auth, device.AuthToken}} {
		plain, err := crypt.DecryptString(ctx, field.value)
		if err != nil {
			return pushResult{outcome: "rejected", reason: "Could not encrypt for this browser: " + decryptReason(err)}
		}
		*field.into = plain
	}
	message, err := webpush.Encrypt(subscription, body, settings.From(ctx).VAPID, date.Now(ctx).UTC())
	if err != nil {
		return pushResult{outcome: "rejected", reason: "Could not encrypt for this browser: " + err.Error()}
	}
	request := httpclient.ConnectTimeout(3*time.Second).Timeout(8*time.Second).Body(message.Body, message.Headers["Content-Type"])
	for name, value := range message.Headers {
		if name != "Content-Type" {
			request = request.Header(name, value)
		}
	}
	for name, value := range headers {
		request = request.Header(name, value)
	}
	response, err := request.Post(ctx, subscription.Endpoint)
	if err != nil {
		return pushResult{outcome: "transport_failed", reason: err.Error()}
	}
	status := response.Status
	reason := ""
	if status >= 400 {
		reason = reasonPhrase(status)
	}
	switch {
	case status >= 200 && status < 300:
		return pushResult{outcome: "accepted", status: &status}
	case status == 404 || status == 410 || (status == 403 && keyMismatch.MatchString(string(response.Body)+" "+reason)):
		return pushResult{outcome: "gone", status: &status, reason: reason}
	case status >= 400 && status < 500 && status != 429:
		return pushResult{outcome: "rejected", status: &status, reason: reason}
	}

	return pushResult{outcome: "transport_failed", status: &status, reason: reason}
}

// reasonPhrase is what the PHP client reports of a push service's error: the status's
// reason phrase, or that the service answered with the status.
func reasonPhrase(status int) string {
	if text := http.StatusText(status); text != "" {
		return text
	}

	return "Push service responded with status code " + strconv.Itoa(status)
}

// decryptReason is Laravel's DecryptException message for an encrypted column that
// does not decrypt.
func decryptReason(err error) string {
	switch {
	case errors.Is(err, crypt.ErrInvalidMAC):
		return "The MAC is invalid."
	case errors.Is(err, crypt.ErrInvalidPayload):
		return "The payload is invalid."
	}

	return "Could not decrypt the data."
}

// pushHeaders is AlertPushPayload::options: a day to deliver, activations first, and
// one Topic per alert (per organization for a summary) so an undelivered push is
// replaced, not stacked.
func pushHeaders(payload *php.Object) map[string]string {
	kind, _ := payload.Get("kind")
	headers := map[string]string{"TTL": strconv.Itoa(pushTTL), "Urgency": "normal"}
	if kind == "activated" {
		headers["Urgency"] = "high"
	}
	var topic php.Value
	switch kind {
	case "activated", "cleared":
		alert, _ := payload.Get("alert")
		if object, ok := alert.(*php.Object); ok {
			topic, _ = object.Get("uuid")
		}
	case "summary":
		organization, _ := payload.Get("organization")
		if object, ok := organization.(*php.Object); ok {
			topic, _ = object.Get("uuid")
		}
	}
	if text, ok := topic.(string); ok {
		headers["Topic"] = strings.ReplaceAll(text, "-", "")
	}

	return headers
}

// phpArray builds a PHP array in key order.
func phpArray(pairs ...any) *php.Object {
	o := php.NewObject()
	for i := 0; i+1 < len(pairs); i += 2 {
		o.Set(pairs[i].(string), pairs[i+1])
	}

	return o
}

// utcNow is now as the database keeps times: UTC, whole seconds.
func utcNow(ctx context.Context) time.Time { return wallClock(date.Now(ctx).UTC()) }

// zulu is Carbon's toIso8601ZuluString.
func zulu(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// DeliverAlertPush is the PHP job of that name on the alerts queue: it pushes one
// delivery's transition once the recipient may still have it, and tries again for a
// day while no push service answered.
type DeliverAlertPush struct {
	Delivery   string `json:"delivery_uuid"`
	Generation int64  `json:"generation"`
}

func (DeliverAlertPush) JobOptions() queue.Options { return pushJobOptions() }

func (j DeliverAlertPush) Handle(ctx context.Context) error {
	var release, retry bool
	err := db.Transaction(ctx, func(ctx context.Context) error {
		found, err := db.Select[alertDelivery](ctx, `select id, uuid::text as uuid, automation_alert_id as alert_id, recipient_id, type, status, attempts, cycle_attempts, retry_generation
			from public.automation_alert_deliveries where uuid::text = ? for update`, j.Delivery)
		if err != nil || len(found) == 0 {
			return err
		}
		delivery := found[0]
		if delivery.RetryGeneration != j.Generation || slices.Contains([]string{"sent", "cancelled", "failed", summarised}, delivery.Status) {
			return nil
		}
		now := date.Now(ctx).UTC()
		cancel := func(reason string) error {
			_, err := db.Exec(ctx, `update public.automation_alert_deliveries set status = 'cancelled', diagnostic = ?, updated_at = ? where id = ?`,
				reason, wallClock(now), delivery.ID)

			return err
		}
		if !settings.From(ctx).Push {
			return cancel("Push is not configured on this deployment.")
		}
		verdict, err := checkRecipient(ctx, delivery, pushChannel)
		if err != nil {
			return err
		}
		switch {
		case verdict.release:
			release = true

			return nil
		case verdict.cancel != "":
			return cancel(verdict.cancel)
		}
		if delivery.Type == "activated" {
			joined, err := summarise(ctx, delivery, verdict.organization.ID)
			if err != nil || joined {
				return err
			}
		}
		payload, err := transitionPayload(ctx, delivery, verdict)
		if err != nil {
			return err
		}
		delivery.Attempts++
		delivery.CycleAttempts++
		sent, err := pushToDevices(ctx, delivery.RecipientID, verdict.organization.BillingAccountID, payload)
		if err != nil {
			return err
		}
		for _, row := range sent.results {
			if _, err := db.Exec(ctx, `insert into public.automation_alert_delivery_attempts (automation_alert_delivery_id, attempt, status, device_label, response_status, created_at)
				values (?, ?, ?, ?, ?, ?)`, delivery.ID, delivery.Attempts, row.result.outcome, row.label, row.result.status, utcNow(ctx)); err != nil {
				return err
			}
		}
		status, sentAt := pushStatus(sent, delivery.CycleAttempts, date.Now(ctx).UTC())
		if _, err := db.Exec(ctx, `update public.automation_alert_deliveries set status = ?, sent_at = coalesce(?, sent_at), attempts = ?, cycle_attempts = ?,
				devices_total = ?, devices_reached = ?, diagnostic = ?, updated_at = ? where id = ?`,
			status, sentAt, delivery.Attempts, delivery.CycleAttempts, sent.total(), sent.reached(), sent.diagnostic(), utcNow(ctx), delivery.ID); err != nil {
			return err
		}
		retry = status == "pending"

		return nil
	})
	switch {
	case err != nil:
		return err
	case release:
		return queue.Release(30 * time.Second)
	case retry:
		return errPushRetry
	}

	return nil
}

// Failed gives up on a delivery still waiting once its day of tries is over.
func (j DeliverAlertPush) Failed(ctx context.Context, err error) error {
	return DeliverAlertEmail(j).Failed(ctx, err)
}

// pushStatus is where a send leaves a delivery or summary: sent once any device took
// it, waiting while a push service may yet answer, failed otherwise.
func pushStatus(sent fanOut, cycles int64, now time.Time) (string, *time.Time) {
	if sent.reached() > 0 {
		at := wallClock(now)

		return "sent", &at
	}
	if sent.retryable() && cycles < pushCycles {
		return "pending", nil
	}

	return "failed", nil
}

// summarise is FR-024, decided one person at a time under a lock on their preferences
// row: join the organization's open summary, or open one once three activations were
// pushed in the last minute. Deliveries link to the summary, so windows never overlap
// and an alert is counted once.
func summarise(ctx context.Context, delivery alertDelivery, organization int64) (bool, error) {
	if _, err := db.Exec(ctx, `select 1 from public.notification_preferences where user_id = ? for update`, delivery.RecipientID); err != nil {
		return false, err
	}
	now := date.Now(ctx).UTC()
	open, err := db.Select[struct{ ID int64 }](ctx, `select id from public.push_summaries where user_id = ? and organization_id = ? and status = 'pending' and window_ends_at > ? limit 1`,
		delivery.RecipientID, organization, wallClock(now))
	if err != nil {
		return false, err
	}
	if len(open) == 0 {
		recent, err := db.SelectOne[int64](ctx, `select count(*) from public.automation_alert_deliveries d join public.automation_alerts a on a.id = d.automation_alert_id
			where a.organization_id = ? and d.recipient_id = ? and d.channel = ? and d.type = 'activated' and d.status = 'sent' and d.sent_at >= ?`,
			organization, delivery.RecipientID, pushChannel, wallClock(now.Add(-pushWindow)))
		if err != nil || recent < pushBurst {
			return false, err
		}
		ends := wallClock(now.Add(pushWindow))
		created, err := db.Select[struct {
			ID   int64
			UUID string
		}](ctx, `insert into public.push_summaries (uuid, user_id, organization_id, window_started_at, window_ends_at, status, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, 'pending', ?, ?) returning id, uuid::text as uuid`,
			delivery.RecipientID, organization, wallClock(now), ends, wallClock(now), wallClock(now))
		if err != nil {
			return false, err
		}
		if err := outbox.Delay(pushWindow).Dispatch(ctx, DeliverPushSummary{Summary: created[0].UUID}); err != nil {
			return false, err
		}
		open = []struct{ ID int64 }{{created[0].ID}}
	}
	_, err = db.Exec(ctx, `update public.automation_alert_deliveries set status = ?, push_summary_id = ?, diagnostic = null, updated_at = ? where id = ?`,
		summarised, open[0].ID, wallClock(now), delivery.ID)

	return err == nil, err
}

// transitionPayload is AlertPushPayload::transition, an alert-push.v1 body: names and
// times only, never readings, comments or anyone's details.
func transitionPayload(ctx context.Context, delivery alertDelivery, v *recipientVerdict) (*php.Object, error) {
	alert, err := db.Select[struct {
		Severity string
		Device   *string
	}](ctx, `select a.severity, (select d.name from public.automation_alert_devices ad join public.devices d on d.id = ad.device_id
			where ad.automation_alert_id = a.id order by d.name limit 1) as device
		from public.automation_alerts a where a.id = ?`, delivery.AlertID)
	if err != nil || len(alert) == 0 {
		return nil, err
	}
	severity := alert[0].Severity
	if !slices.Contains([]string{"critical", "warning", "info"}, severity) {
		severity = "warning"
	}
	var device php.Value
	if alert[0].Device != nil && *alert[0].Device != "" {
		device = php.Limit(*alert[0].Device, pushName)
	}
	kind, occurred := "activated", v.alert.ActivatedAt
	if delivery.Type == "cleared" {
		kind, occurred = "cleared", v.alert.ClearedAt
	}
	at := date.Now(ctx).UTC()
	if occurred != nil {
		at = *occurred
	}
	return phpArray(
		"v", php.Int(1),
		"kind", kind,
		"organization", phpArray("uuid", v.organization.UUID, "name", php.Limit(v.organization.Name, pushName)),
		"alert", phpArray("uuid", v.alert.UUID, "severity", severity, "automation", php.Limit(v.workflow.Name, pushName), "device", device),
		"occurred_at", zulu(at),
		"count", nil,
		"url", "/organizations/"+v.organization.UUID+"/alerts/"+v.alert.UUID,
	), nil
}

// DeliverPushSummary is the PHP job of that name: when a burst's window ends, one push
// of "{count} more alerts" for the organization, opening its active, unacknowledged
// alerts. It rechecks the person as each delivery does, and counts only the
// deliveries linked to it.
type DeliverPushSummary struct {
	Summary string `json:"summary_uuid"`
}

func (DeliverPushSummary) JobOptions() queue.Options { return pushJobOptions() }

func (j DeliverPushSummary) Handle(ctx context.Context) error {
	var wait time.Duration
	var retry bool
	err := db.Transaction(ctx, func(ctx context.Context) error {
		found, err := db.Select[struct {
			ID             int64
			UserID         int64
			OrganizationID int64
			WindowEndsAt   time.Time
			Status         string
			Attempts       int64
			CycleAttempts  int64
		}](ctx, `select id, user_id, organization_id, window_ends_at, status, attempts, cycle_attempts from public.push_summaries where uuid::text = ? for update`, j.Summary)
		if err != nil || len(found) == 0 || found[0].Status != "pending" {
			return err
		}
		summary := found[0]
		now := date.Now(ctx).UTC()
		ends := summary.WindowEndsAt
		if ends.After(now) {
			wait = time.Duration(max(1, math.Ceil(ends.Sub(now).Seconds()))) * time.Second

			return nil
		}
		counts, err := db.SelectOne[struct{ Linked, Active, Muted int64 }](ctx, `select count(*) as linked, count(*) filter (where cleared_at is null and not muted) as active,
				count(*) filter (where muted) as muted
			from (select a.cleared_at, w.alerts_muted_at is not null and (w.alerts_muted_until is null or w.alerts_muted_until > ?) as muted
				from public.automation_alert_deliveries d join public.automation_alerts a on a.id = d.automation_alert_id
				left join public.automation_workflows w on w.id = a.automation_workflow_id where d.push_summary_id = ?) linked`, now, summary.ID)
		if err != nil {
			return err
		}
		organizations, err := db.Select[struct {
			UUID             string
			Name             string
			BillingAccountID *int64
		}](ctx, `select uuid::text as uuid, name, billing_account_id from public.organizations where id = ?`, summary.OrganizationID)
		if err != nil {
			return err
		}
		reason := ""
		switch allowed, err := mayViewDevices(ctx, summary.UserID, summary.OrganizationID); {
		case err != nil:
			return err
		case !settings.From(ctx).Push:
			reason = "Push is not configured on this deployment."
		case !allowed || len(organizations) == 0:
			reason = "Recipient access is no longer valid."
		default:
			allows, err := pushAllows(ctx, summary.UserID, summary.OrganizationID, "warning")
			switch {
			case err != nil:
				return err
			case !allows:
				reason = "Recipient push preferences are off for this level or organization."
			case counts.Active == 0 && counts.Muted > 0:
				reason = "Every alert in the summary has cleared or is muted."
			case counts.Linked == 0 || counts.Active == 0:
				reason = "Every alert in the summary has cleared."
			}
		}
		if reason != "" {
			_, err := db.Exec(ctx, `update public.push_summaries set status = 'cancelled', diagnostic = ?, alert_count = ?, updated_at = ? where id = ?`,
				reason, counts.Linked, wallClock(now), summary.ID)

			return err
		}
		organization := organizations[0]
		payload := phpArray(
			"v", php.Int(1),
			"kind", "summary",
			"organization", phpArray("uuid", organization.UUID, "name", php.Limit(organization.Name, pushName)),
			"alert", nil,
			"occurred_at", zulu(ends),
			"count", php.Int(max(1, counts.Linked-counts.Muted)),
			"url", "/organizations/"+organization.UUID+"/alerts?condition=active&acknowledged=0",
		)
		sent, err := pushToDevices(ctx, summary.UserID, organization.BillingAccountID, payload)
		if err != nil {
			return err
		}
		summary.Attempts++
		summary.CycleAttempts++
		status, sentAt := pushStatus(sent, summary.CycleAttempts, date.Now(ctx).UTC())
		if _, err := db.Exec(ctx, `update public.push_summaries set alert_count = ?, attempts = ?, cycle_attempts = ?, devices_total = ?, devices_reached = ?,
				diagnostic = ?, status = ?, sent_at = coalesce(?, sent_at), updated_at = ? where id = ?`,
			counts.Linked, summary.Attempts, summary.CycleAttempts, sent.total(), sent.reached(), sent.diagnostic(), status, sentAt, utcNow(ctx), summary.ID); err != nil {
			return err
		}
		retry = status == "pending"

		return nil
	})
	switch {
	case err != nil:
		return err
	case wait > 0:
		return queue.Release(wait)
	case retry:
		return errSummaryRetry
	}

	return nil
}

// Failed gives up on a summary still waiting once its day of tries is over.
func (j DeliverPushSummary) Failed(ctx context.Context, _ error) error {
	_, err := db.Exec(ctx, `update public.push_summaries set status = 'failed', diagnostic = 'Summary retry deadline expired or worker failed.', updated_at = ?
		where uuid::text = ? and status = 'pending'`, utcNow(ctx), j.Summary)

	return err
}

// mayViewDevices is the access part of the recipient check: a verified member of the
// organization who may view its devices.
func mayViewDevices(ctx context.Context, user, organization int64) (bool, error) {
	rows, err := db.Select[struct {
		Verified     bool
		IsSuperAdmin bool
		Member       bool
	}](ctx, `select u.email_verified_at is not null as verified, u.is_super_admin,
			exists (select 1 from public.organization_user m where m.user_id = u.id and m.organization_id = ?) as member
		from public.users u where u.id = ?`, organization, user)
	if err != nil || len(rows) == 0 || !rows[0].Verified || !rows[0].Member {
		return false, err
	}
	if rows[0].IsSuperAdmin {
		return true, nil
	}
	actor := approver{ID: user}

	return actor.may(ctx, organization, "Device.view")
}
