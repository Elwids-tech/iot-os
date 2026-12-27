package feature_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"

	"app/domain/devices"
	"app/tests"
)

// Rules of alert emails and pushes the recorded transitions do not reach: what stops a
// send at the last moment, whose devices are pushed to, retries, and the summary of a
// burst. The fixture is the alerts worker's (push.setup): "Cold room" of Acme
// Manufacturing names Asha (admin@example.test) and others, and Asha has push on with
// one phone, whose push service accepts.

const (
	coldRoom      = "00000000-0000-4000-8000-0000000f0002"
	coldRoomRuns  = "00000000-0000-4000-8000-0000000f0021"
	yardRoomRuns  = "00000000-0000-4000-8000-0000000fa021"
	pushIsRetried = "Push services did not answer; retry scheduled."
	mailIsRetried = "Alert email transport failed; retry scheduled."
)

type alerting struct {
	t        *testing.T
	client   *laraveltest.Client
	jobs     *queuetest.Fake
	services *httpclienttest.Fake
}

// newAlerting is the deployment with its push keys. answer is what the phone's push
// service answers.
func newAlerting(t *testing.T, answer int, more ...string) *alerting {
	t.Helper()
	var keys struct {
		VAPID struct {
			PublicKey  string `json:"publicKey"`
			PrivateKey string `json:"privateKey"`
		}
	}
	if err := json.Unmarshal(tests.Recorded(t, "push.setup").Response.Body, &keys); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken,
		"WEBPUSH_VAPID_PUBLIC_KEY": keys.VAPID.PublicKey, "WEBPUSH_VAPID_PRIVATE_KEY": keys.VAPID.PrivateKey}
	for _, each := range more {
		name, value, _ := strings.Cut(each, "=")
		env[name] = value
	}
	client := tests.NewWithEnv(t, env)
	a := &alerting{t: t, client: client, jobs: queuetest.New(client)}
	a.services = httpclienttest.New(client).Respond("push.example.test/*", httpclienttest.Status(answer)).PreventStrayRequests()
	exec(t, client, recordedSQL(t, "push.setup"))
	exec(t, client, `delete from public.push_devices where label <> 'Phone' or user_id <> (select id from public.users where email = 'admin@example.test')`)

	return a
}

// intend is the runtime's intent to alert that a condition of the execution turned on or
// off, waiting for the automation worker.
func (a *alerting) intend(deployment, kind string, episode int) string {
	a.t.Helper()
	id := fmt.Sprintf("%064s", fmt.Sprintf("%s%s%d", deployment[len(deployment)-4:], kind[:2], episode))
	exec(a.t, a.client, `insert into public.automation_actions (id, organization_id, automation_deployment_id, node_id, kind, status, intent, expires_at, created_at, updated_at)
		select ?, w.organization_id, d.id, a.node_id, a.kind, 'accepted',
				(a.intent::jsonb || jsonb_build_object('id', ?::text, 'transition', ?::text, 'episode', ?::int, 'workflow_uuid', w.uuid))::json, a.expires_at, now(), now()
			from public.automation_actions a, public.automation_deployments d join public.automation_workflows w on w.id = d.automation_workflow_id
			where a.id = rpad('a1', 64, '0') and d.uuid::text = ?`, id, id, kind, episode, deployment)

	return id
}

// transition is a condition of the execution turning on or off, as its action does it.
func (a *alerting) transition(deployment, kind string, episode int) {
	a.t.Helper()
	id := a.intend(deployment, kind, episode)
	if err := devices.TickAction(a.client.Context(), id); err != nil {
		a.t.Fatal(err)
	}
	if done := value[string](a.t, a.client, `select status || coalesce(' ' || diagnostic, '') from public.automation_actions where id = ?`, id); done != "executed" && done != "succeeded" {
		a.t.Fatalf("the transition is %s", done)
	}
}

// delivery is Asha's newest delivery on the channel.
func (a *alerting) delivery(channel string) string {
	a.t.Helper()

	return value[string](a.t, a.client, `select uuid::text from public.automation_alert_deliveries where channel = ?
		and recipient_id = (select id from public.users where email = 'admin@example.test') order by id desc limit 1`, channel)
}

// push runs a push delivery's job.
func (a *alerting) push(delivery string) error {
	return devices.DeliverAlertPush{Delivery: delivery}.Handle(a.client.Context())
}

// left is where a delivery is: its status and diagnostic.
func (a *alerting) left(delivery string) string {
	a.t.Helper()

	return value[string](a.t, a.client, `select status || coalesce(': ' || diagnostic, '') from public.automation_alert_deliveries where uuid::text = ?`, delivery)
}

// another gives Asha one more device like the phone, turned on at an address of the
// organization's billing account, or at the platform's own when it is "".
func (a *alerting) another(label, organization string) {
	a.t.Helper()
	exec(a.t, a.client, `insert into public.portal_addresses (uuid, billing_account_id, kind, host, state, created_at, updated_at)
		select gen_random_uuid(), billing_account_id, 'platform', slug || '.portal.example.test', 'active', now(), now() from public.organizations where slug = ? on conflict do nothing`, organization)
	exec(a.t, a.client, `insert into public.push_devices (uuid, user_id, endpoint, endpoint_hash, public_key, auth_token, content_encoding, label, portal_address_id, created_at, last_synced_at)
		select gen_random_uuid(), user_id, endpoint, md5(?::text) || md5(?::text), public_key, auth_token, content_encoding, ?,
			(select min(p.id) from public.portal_addresses p join public.organizations o on o.billing_account_id = p.billing_account_id where o.slug = ?), now(), now()
			from public.push_devices where label = 'Phone'`, label, label, label, organization)
}

// lateChange happens between a transition and its send and stops it; the delivery
// keeps the reason.
type lateChange struct{ name, change, reason string }

var lateChanges = []lateChange{
	{"removed member", `delete from public.organization_user where user_id = (select id from public.users where email = 'admin@example.test')`, "Recipient access is no longer valid."},
	{"email no longer verified", `update public.users set email_verified_at = null where email = 'admin@example.test'`, "Recipient access is no longer valid."},
	{"lost device view", `delete from public.model_has_roles where model_id = (select id from public.users where email = 'admin@example.test')`, "Recipient access is no longer valid."},
	{"subscription disabled", `update public.automation_workflows set notification_settings = jsonb_set(notification_settings::jsonb, '{enabled}', 'false')`, "Notification subscription was removed or disabled."},
	{"dropped from the recipients", `update public.automation_workflows set notification_settings = jsonb_set(notification_settings::jsonb, '{recipient_ids}',
		(select jsonb_build_array(id) from public.users where email = 'viewer@example.test'))`, "Notification subscription was removed or disabled."},
	{"disable requested", `update public.automation_workflows set desired_deployment_uuid = null`, "Workflow execution has stopped or disable was requested."},
	{"execution stopped", `update public.automation_deployments set stopped_reason = 'Superseded.' where uuid = '` + coldRoomRuns + `'`, "Workflow execution has stopped or disable was requested."},
	{"alert muted", `update public.automation_workflows set alerts_muted_at = now() where uuid = '` + coldRoom + `'`, "The automation's alert is muted."},
	{"execution replaced", `update public.automation_workflows set applied_deployment_uuid = '00000000-0000-4000-8000-0000000f0051' where uuid = '` + coldRoom + `'`, "Workflow execution was replaced."},
}

func Test_alert_push_is_stopped_at_the_last_moment(t *testing.T) {
	ofPush := slices.Concat(lateChanges, []lateChange{
		{"warning level switched off", `update public.notification_preferences set push_levels = '{"critical":true,"warning":false,"info":true,"recovery":false}'`, "Recipient push preferences are off for this level or organization."},
		{"push turned off", `update public.notification_preferences set push_enabled = false`, "Recipient push preferences are off for this level or organization."},
		{"organization switched off", `insert into public.push_organization_mutes (user_id, organization_id, created_at)
			select u.id, o.id, now() from public.users u, public.organizations o where u.email = 'admin@example.test' and o.slug = 'acme-manufacturing'`, "Recipient push preferences are off for this level or organization."},
		{"no device left", `delete from public.push_devices`, "Recipient has no push devices."},
		{"cleared first", `update public.automation_alerts set cleared_at = now()`, "Condition cleared before activation push was sent."},
	})
	for _, stop := range ofPush {
		t.Run(stop.name, func(t *testing.T) {
			a := newAlerting(t, 201)
			a.transition(coldRoomRuns, "activated", 11)
			push := a.delivery("push")
			exec(t, a.client, stop.change)
			if err := a.push(push); err != nil {
				t.Fatal(err)
			}
			if left := a.left(push); left != "cancelled: "+stop.reason {
				t.Errorf("the push is %s", left)
			}
			if sent := a.services.Sent(); len(sent) != 0 {
				t.Errorf("%d pushes were sent", len(sent))
			}
		})
	}
}

func Test_alert_email_is_stopped_at_the_last_moment(t *testing.T) {
	ofEmail := slices.Concat(lateChanges, []lateChange{
		{"email switched off", `update public.notification_preferences set email_enabled = false`, "Recipient email preferences are disabled."},
		{"cleared first", `update public.automation_alerts set cleared_at = now()`, "Condition cleared before activation email was sent."},
	})
	for _, stop := range ofEmail {
		t.Run(stop.name, func(t *testing.T) {
			a := newAlerting(t, 201)
			mails := mailtest.New(a.client)
			a.transition(coldRoomRuns, "activated", 11)
			email := a.delivery("email")
			exec(t, a.client, stop.change)
			if err := (devices.DeliverAlertEmail{Delivery: email}).Handle(a.client.Context()); err != nil {
				t.Fatal(err)
			}
			if left := a.left(email); left != "cancelled: "+stop.reason {
				t.Errorf("the email is %s", left)
			}
			if sent := mails.Emails(); len(sent) != 0 {
				t.Errorf("%d emails were sent", len(sent))
			}
		})
	}
}

// Nobody is owed a push without push on and a device.
func Test_alert_push_needs_push_on_and_a_device(t *testing.T) {
	a := newAlerting(t, 201)
	owed := func(episode int) int64 {
		a.transition(coldRoomRuns, "activated", episode)

		return value[int64](t, a.client, `select count(*) from public.automation_alert_deliveries where channel = 'push'`)
	}
	exec(t, a.client, `update public.notification_preferences set push_enabled = false`)
	if n := owed(11); n != 0 {
		t.Errorf("%d pushes with push off", n)
	}
	exec(t, a.client, `update public.notification_preferences set push_enabled = true`)
	exec(t, a.client, `update public.push_devices set user_id = (select id from public.users where email = 'viewer@example.test')`)
	if n := owed(12); n != 0 {
		t.Errorf("%d pushes to people without a device", n)
	}
}

func Test_alert_push_needs_the_deployments_keys(t *testing.T) {
	a := newAlerting(t, 201, "WEBPUSH_VAPID_PRIVATE_KEY=")
	a.transition(coldRoomRuns, "activated", 11)
	if owed := value[string](t, a.client, `select string_agg(distinct channel, ', ') from public.automation_alert_deliveries`); owed != "email" {
		t.Errorf("owed %s", owed)
	}
}

// A tap opens on the address that subscribed, so a device turned on at another
// billing account's address gets nothing of this organization's.
func Test_alert_push_skips_devices_at_another_accounts_address(t *testing.T) {
	a := newAlerting(t, 201)
	a.another("Own address", "acme-manufacturing")
	a.another("Other address", "beacon-labs")
	if apart := value[int64](t, a.client, `select count(distinct portal_address_id) from public.push_devices where portal_address_id is not null`); apart != 2 {
		t.Fatalf("the devices are at %d addresses", apart)
	}
	a.transition(coldRoomRuns, "activated", 11)
	push := a.delivery("push")
	if err := a.push(push); err != nil {
		t.Fatal(err)
	}
	reached := value[string](t, a.client, `select string_agg(device_label, ', ' order by id) from public.automation_alert_delivery_attempts`)
	if a.left(push) != "sent" || reached != "Phone, Own address" || len(a.services.Sent()) != 2 {
		t.Errorf("the push is %s, tried on %s, sent %d times", a.left(push), reached, len(a.services.Sent()))
	}

	exec(t, a.client, `delete from public.push_devices where label <> 'Other address'`)
	a.transition(coldRoomRuns, "activated", 12)
	push = a.delivery("push")
	if err := a.push(push); err != nil {
		t.Fatal(err)
	}
	if left := a.left(push); left != "cancelled: Recipient has no push devices." || len(a.services.Sent()) != 2 {
		t.Errorf("with only the other address's device the push is %s", left)
	}
}

// Someone of another organization forced into the recipients gets nothing.
func Test_alert_push_and_email_never_reach_another_organizations_person(t *testing.T) {
	a := newAlerting(t, 201)
	mails := mailtest.New(a.client)
	exec(t, a.client, `update public.automation_deployments set created_by = (select id from public.users where email = 'super@example.test') where uuid = '`+coldRoomRuns+`'`)
	exec(t, a.client, `delete from public.organization_user where user_id = (select id from public.users where email = 'admin@example.test')
		and organization_id = (select id from public.organizations where slug = 'acme-manufacturing')`)
	a.transition(coldRoomRuns, "activated", 11)
	if member := value[bool](t, a.client, `select exists (select 1 from public.organization_user where user_id = (select id from public.users where email = 'admin@example.test'))`); !member {
		t.Fatal("Asha belongs to no other organization")
	}
	push, email := a.delivery("push"), a.delivery("email")
	if err := a.push(push); err != nil {
		t.Fatal(err)
	}
	if err := (devices.DeliverAlertEmail{Delivery: email}).Handle(a.client.Context()); err != nil {
		t.Fatal(err)
	}
	for _, delivery := range []string{push, email} {
		if left := a.left(delivery); left != "cancelled: Recipient access is no longer valid." {
			t.Errorf("the delivery is %s", left)
		}
	}
	if len(a.services.Sent())+len(mails.Emails()) != 0 {
		t.Error("something was sent")
	}
}

// A push service that does not answer is tried five times, and then the push failed.
func Test_alert_push_is_retried_five_times(t *testing.T) {
	a := newAlerting(t, 503)
	a.transition(coldRoomRuns, "activated", 11)
	push := a.delivery("push")
	for try := 1; try <= 5; try++ {
		err := a.push(push)
		if try < 5 && (err == nil || err.Error() != pushIsRetried || a.left(push) != "pending: "+pushIsRetried) {
			t.Fatalf("try %d: %v, %s", try, err, a.left(push))
		}
		if try == 5 && err != nil {
			t.Fatalf("the last try: %v", err)
		}
	}
	if left := a.left(push); left != "failed: "+pushIsRetried {
		t.Errorf("the push is %s", left)
	}
	if n := value[int64](t, a.client, `select count(*) from public.automation_alert_delivery_attempts where status = 'transport_failed' and response_status = 503`); n != 5 {
		t.Errorf("%d tries were recorded", n)
	}
	if !value[bool](t, a.client, `select last_failed_at is not null and last_failure like '503%' from public.push_devices`) {
		t.Error("the phone does not say its push failed")
	}
	// Another run of a finished job does nothing.
	if err := a.push(push); err != nil || len(a.services.Sent()) != 5 {
		t.Errorf("run once more: %v, %d sent", err, len(a.services.Sent()))
	}
}

// A push whose every device is gone failed at once, and the devices with it.
func Test_alert_push_fails_when_every_device_is_gone(t *testing.T) {
	a := newAlerting(t, 404)
	a.transition(coldRoomRuns, "activated", 11)
	push := a.delivery("push")
	if err := a.push(push); err != nil {
		t.Fatal(err)
	}
	if left := a.left(push); left != "failed: No device accepted the push." {
		t.Errorf("the push is %s", left)
	}
	if n := value[int64](t, a.client, `select count(*) from public.push_devices`); n != 0 {
		t.Errorf("%d devices are left", n)
	}
}

// The queue may run a job twice; the push goes once.
func Test_alert_push_dispatched_twice_sends_once(t *testing.T) {
	a := newAlerting(t, 201)
	a.another("Tablet", "")
	a.transition(coldRoomRuns, "activated", 11)
	push := a.delivery("push")
	for range 2 {
		if err := a.push(push); err != nil {
			t.Fatal(err)
		}
	}
	if left := value[string](t, a.client, `select status || ' ' || attempts || ' ' || devices_total || ' ' || devices_reached from public.automation_alert_deliveries where uuid::text = ?`, push); left != "sent 1 2 2" || len(a.services.Sent()) != 2 {
		t.Errorf("the push is %s, sent %d times", left, len(a.services.Sent()))
	}
}

// burst sends activations 1 to n of the execution, each at once.
func (a *alerting) burst(deployment string, episodes ...int) {
	a.t.Helper()
	for _, episode := range episodes {
		a.transition(deployment, "activated", episode)
		if err := a.push(a.delivery("push")); err != nil {
			a.t.Fatal(err)
		}
	}
}

// summary runs the job of the organization's summary, and says where it is left.
func (a *alerting) summary(organization string) string {
	a.t.Helper()
	uuid := value[string](a.t, a.client, `select s.uuid::text from public.push_summaries s join public.organizations o on o.id = s.organization_id where o.slug = ?`, organization)
	if err := (devices.DeliverPushSummary{Summary: uuid}).Handle(a.client.Context()); err != nil {
		a.t.Fatal(err)
	}

	return value[string](a.t, a.client, `select status || ' ' || alert_count || coalesce(': ' || diagnostic, '') from public.push_summaries where uuid::text = ?`, uuid)
}

func Test_alert_push_burst_reaches_a_phone_four_times(t *testing.T) {
	a := newAlerting(t, 201)
	for episode := 11; episode <= 30; episode++ {
		a.burst(coldRoomRuns, episode)
	}
	if queued := a.jobs.Pushed[devices.DeliverPushSummary](); len(queued) != 1 {
		t.Errorf("%d summaries were queued", len(queued))
	}
	a.client.Travel(61 * time.Second)
	for range 2 {
		if left := a.summary("acme-manufacturing"); left != "sent 17" {
			t.Errorf("the summary is %s", left)
		}
	}
	if sent := len(a.services.Sent()); sent != 4 {
		t.Errorf("%d pushes were sent", sent)
	}
	// After the window an activation goes on its own again.
	a.burst(coldRoomRuns, 31)
	if left := a.left(a.delivery("push")); left != "sent" || len(a.services.Sent()) != 5 {
		t.Errorf("the next activation is %s", left)
	}
}

func Test_alert_push_summary_is_cancelled(t *testing.T) {
	for _, stop := range []lateChange{
		{"every alert cleared", `update public.automation_alerts set cleared_at = now()`, "Every alert in the summary has cleared."},
		{"removed member", lateChanges[0].change, lateChanges[0].reason},
		{"push turned off", `update public.notification_preferences set push_enabled = false`, "Recipient push preferences are off for this level or organization."},
	} {
		t.Run(stop.name, func(t *testing.T) {
			a := newAlerting(t, 201)
			a.burst(coldRoomRuns, 11, 12, 13, 14)
			exec(t, a.client, stop.change)
			a.client.Travel(61 * time.Second)
			if left := a.summary("acme-manufacturing"); left != "cancelled 1: "+stop.reason || len(a.services.Sent()) != 3 {
				t.Errorf("the summary is %s, %d sent", left, len(a.services.Sent()))
			}
		})
	}
}

// A second organization's burst in the same minute is counted, summarised and named
// apart from the first's.
func Test_alert_push_summaries_are_each_organizations_own(t *testing.T) {
	a := newAlerting(t, 201)
	exec(t, a.client, `do $$
declare
    harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
    boss bigint := (select id from public.users where email = 'super@example.test');
    made bigint;
begin
    insert into public.automation_settings (organization_id, enabled, stopped, revision) values (harbour, true, false, 1)
        on conflict (organization_id) do update set enabled = true, stopped = false;
    insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, created_at, updated_at, deployment_generation, deployment_status,
            desired_deployment_uuid, applied_deployment_uuid, notification_settings)
        select '00000000-0000-4000-8000-0000000fa002', harbour, 'Yard room', workflow, definition, definition_hash, created_at, updated_at, 1, 'applied',
            '`+yardRoomRuns+`', '`+yardRoomRuns+`', notification_settings from public.automation_workflows where uuid = '`+coldRoom+`' returning id into made;
    insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, definition, definition_hash, status, created_by, created_at, completed_at)
        select '`+yardRoomRuns+`', made, 1, 1, 'active', definition, definition_hash, 'succeeded', boss, created_at, completed_at
          from public.automation_deployments where uuid = '`+coldRoomRuns+`';
end
$$`)
	a.burst(coldRoomRuns, 11, 12, 13, 14)
	a.burst(yardRoomRuns, 11, 12, 13, 14)
	states := value[string](t, a.client, `select string_agg(o.slug || ' ' || d.status, ', ' order by d.id) from public.automation_alert_deliveries d
		join public.automation_alerts a on a.id = d.automation_alert_id join public.organizations o on o.id = a.organization_id where d.channel = 'push'`)
	const each = "%[1]s sent, %[1]s sent, %[1]s sent, %[1]s summarised"
	if want := fmt.Sprintf(each, "acme-manufacturing") + ", " + fmt.Sprintf(each, "harbour-shop"); states != want {
		t.Errorf("the pushes are %s", states)
	}
	a.client.Travel(61 * time.Second)
	for _, organization := range []string{"acme-manufacturing", "harbour-shop"} {
		if left := a.summary(organization); left != "sent 1" {
			t.Errorf("the summary of %s is %s", organization, left)
		}
	}
	sent := a.services.Sent()
	if len(sent) != 8 {
		t.Fatalf("%d pushes were sent", len(sent))
	}
	harbour := value[string](t, a.client, `select replace(uuid::text, '-', '') from public.organizations where slug = 'harbour-shop'`)
	if topic := sent[7].Header.Get("Topic"); topic != harbour {
		t.Errorf("the last summary's topic is %s", topic)
	}
}

// A clear that was pushed is not one of the three activations a minute.
func Test_alert_push_of_a_clear_does_not_open_a_summary(t *testing.T) {
	a := newAlerting(t, 201)
	a.burst(coldRoomRuns, 11, 12)
	a.transition(coldRoomRuns, "cleared", 11)
	if err := a.push(a.delivery("push")); err != nil {
		t.Fatal(err)
	}
	a.burst(coldRoomRuns, 13)
	if left := a.left(a.delivery("push")); left != "sent" || len(a.services.Sent()) != 4 {
		t.Errorf("the third activation is %s, %d sent", left, len(a.services.Sent()))
	}
	a.burst(coldRoomRuns, 14)
	if left := a.left(a.delivery("push")); left != "summarised" {
		t.Errorf("the fourth activation is %s", left)
	}
}

// A mail server that does not answer is tried five times, and then the email failed.
// Sent again by hand, the delivery starts a new round, and the round before it can
// neither send nor give up.
func Test_alert_email_is_retried_five_times_and_sent_again(t *testing.T) {
	t.Setenv("MAIL_HOST", "127.0.0.1")
	t.Setenv("MAIL_PORT", "1")
	a := newAlerting(t, 201, "MAIL_MAILER=smtp")
	a.transition(coldRoomRuns, "activated", 11)
	email := a.delivery("email")
	run := func(generation int64) error {
		return devices.DeliverAlertEmail{Delivery: email, Generation: generation}.Handle(a.client.Context())
	}
	for try := 1; try <= 5; try++ {
		err := run(0)
		if try < 5 && (err == nil || err.Error() != mailIsRetried || a.left(email) != "pending: Email transport failed; delivery may be uncertain.") {
			t.Fatalf("try %d: %v, %s", try, err, a.left(email))
		}
		if try == 5 && err != nil {
			t.Fatalf("the last try: %v", err)
		}
	}
	if left := a.left(email); left != "failed: Email transport failed; delivery may be uncertain." {
		t.Fatalf("the email is %s", left)
	}

	asha := tests.NewBrowser(t, a.client.Client)
	asha.SignIn("admin@example.test")
	path := value[string](t, a.client, `select '/api/v1/organizations/' || o.uuid || '/alerts/' || a.uuid || '/deliveries/' || d.uuid || '/retry' from public.automation_alert_deliveries d
		join public.automation_alerts a on a.id = d.automation_alert_id join public.organizations o on o.id = a.organization_id where d.uuid::text = ?`, email)
	if res := asha.Send(http.MethodPost, path, map[string]any{"retry_generation": 0}, nil); res.Status != http.StatusAccepted {
		t.Fatalf("sending again answers %d %s", res.Status, res.Body)
	}
	queued := a.jobs.Pushed[devices.DeliverAlertEmail]()
	if last := queued[len(queued)-1].Job; last.Delivery != email || last.Generation != 1 {
		t.Errorf("queued %+v", last)
	}
	mails := mailtest.New(a.client)
	if err := run(0); err != nil {
		t.Error(err)
	}
	if err := (devices.DeliverAlertEmail{Delivery: email}).Failed(a.client.Context(), errors.New("too late")); err != nil {
		t.Error(err)
	}
	if left := a.left(email); left != "pending" || len(mails.Emails()) != 0 {
		t.Fatalf("the round before left the email %s", left)
	}
	for range 2 {
		if err := run(1); err != nil {
			t.Error(err)
		}
	}
	if left := value[string](t, a.client, `select status || ' ' || attempts || ' ' || cycle_attempts from public.automation_alert_deliveries where uuid::text = ?`, email); left != "sent 6 1" || len(mails.Emails()) != 1 {
		t.Errorf("the email is %s, sent %d times", left, len(mails.Emails()))
	}
}
