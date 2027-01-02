# Alerts and notifications

Alerts are episodes raised by automations (a geofence rule that has seen a device
outside long enough, or a DAG's alert action) or by the platform itself when a device
or gateway goes offline ([offline alerts](#offline-alerts)). The **Alerts** inbox lists
them with acknowledgement, assignment, comments and email delivery status. The
**Event log** also records service monitoring alerts and watchdog failures.

Code: API [`alerts.go`](../../apps/api-go/domain/devices/alerts.go),
[`runtimeworkflows.go`](../../apps/api-go/domain/devices/runtimeworkflows.go) (automation alerts),
[`runtimeconnectivity.go`](../../apps/api-go/domain/devices/runtimeconnectivity.go) (offline alerts),
[`alertdelivery.go`](../../apps/api-go/domain/devices/alertdelivery.go) (email),
[`notifications.go`](../../apps/api-go/domain/devices/notifications.go); runtime
[`internal/app/connectivity.go`](../../services/runtime/internal/app/connectivity.go);
portal [`src/alerts`](../../apps/portal/src/alerts). Help:
[`alerts.md`](../../apps/api-go/resources/help/alerts.md),
[`alert-notifications.md`](../../apps/api-go/resources/help/alert-notifications.md).

## Episodes

Each deployment and episode number has exactly one alert; each offline episode has
one too, keyed by `episode_key`. Its condition is **active** until the runtime reports
it cleared (`cleared_at`).

- Projection of the runtime transition, the alert, its audit record, the event-log
  entry, the integration event and queued email jobs commit in one transaction. For a
  geofence or offline transition that is the runtime inbox's transaction. A DAG alert
  action is first stored as an intent in the inbox transaction; the automation worker
  projects it shortly after, in its own transaction
  ([`automationworker.go`](../../apps/api-go/domain/devices/automationworker.go)).
  Replayed runtime events cannot create a second alert or a second email.
- **Acknowledgement** records the first actor and time and is idempotent. It does
  not clear the condition or stop notifications. Several alerts can be
  acknowledged at once.
- **Who may acknowledge** (spec 053): people with `Device.manage`, and anyone the alert
  told, while they are a member with `Device.view`. *Told* is a delivery of that alert to
  them, whatever became of its email or push, since the bell's copy is written with it.
  It gives acknowledging that alert and nothing else: assigning, commenting, deliveries and
  acknowledging by automation and device still need `Device.manage`. `may_acknowledge` on
  an alert, and on the alert of a bell notification, is the answer for the person asking.
- **Assignment**: at most one assignee, who must be an organization member
  (`PUT alerts/{alert}/assignee` with `{user_id}` or `null`). Recorded in the
  audit log only.
- **Comments** are append-only; clients supply a UUID so retries are safe.
- Disabling, replacing or suspending a workflow keeps the last condition and shows
  the stop reason; no false "cleared" is invented. Unknown or stale data never
  clears an episode.
- A clear that arrives before its activation fills a historical cleared episode;
  the late activation does not reopen it or send a stale email.

The Alerts page is a table ([`DataTable`](../dev/design-system.md)). Repeats of one
workflow on one device (or of one offline subject) share a row, and **Repeats** counts
them. The tabs choose the condition, active first; the figures above them count what
needs attention, whatever the filters. The search looks at the automation's name, the
kind, the device, gateway or adapter, and the place. Acknowledgement, kind, device,
place, workflow, **Assigned to me** and Grouped or Individual sit behind **Filters**; the
workflow filter lists geofence workflows and DAG automations. All of it is in the
address, so a filtered list can be shared.

An alert opens in a sheet over the table, at its own address; on phones it is a page.

### On a phone

At phone width ([spec 056](../../specs/056-phone-app/spec.md)) the page is a list with three
views, each with its count:

- **For you**: active alerts you were told of or are assigned (`for=me`). The page opens here
  when there is one, otherwise on **All active**. It chooses once a visit, and an address that
  names a view or a filter wins (`viewOf` in `model.ts`).
- **All active**, and **Cleared**. Active and cleared together is **Both** in the filters.

The active views put what nobody has acknowledged first and the rest under it, each part with its
number and its own **Show more**. A row says what the alert is, why (the newest value with its age
and the limit, when it was last heard, or the kind), where, how long and who has it. The values come
from `alert-readings` after the list; when they cannot be read the list says so once.

The check on a row acknowledges it, by alert UUID. A row of several asks the API for their UUIDs
with the list's own filters first, so **For you** never acknowledges somebody else's alerts. Without
`Device.manage` a row has a check when its newest alert told you; a row of several has one only in
**For you**, and leaves out an alert that is there because it is assigned to you. The check turns
until the API has answered, and a refusal stays on the row: nothing is shown as acknowledged before
it is.

Search and filters are icons in the header. **More actions** has **What I was told** (the
[bell](#in-app-notifications)'s list, sound, **Mark all read** and push), the event log, **Select**,
sorting and notification settings.

### What the detail shows

An alert opens with its state and how long, the automation (or the offline kind) as
the heading, and the device and site under it, with **Assignee** and **Acknowledge
alert** beside them. Then, in order:

- **What happened.** An offline alert says since when the subject has been offline,
  with the cause, when it was last heard and the threshold on one line; **Offline
  details** unfolds the rest. An automation alert says what crossed which limit
  ("Flow rate went above 10 L/min.") and draws that reading around the episode with
  the limit across it and the episode shaded. Both come from `trigger` (below). The
  alert stores no value, so the figure under the chart is the newest reading (the
  last one shown, once the alert has cleared) and is labelled as such.
- A few facts: activated, cleared when it has, acknowledgement, the workflow, and
  dashboards that use the device when there are any.
- One row for repeats ("Raised 12 times on this device"), which unfolds the recent
  occurrences (open from the start except on phones) and carries **Show all** and
  **Acknowledge all cleared**.
- **Activity**: activation, each delivery attempt, deliveries that were never sent
  and why, acknowledgement, assignment, comments and the clear, in time order, with
  the comment box under it. **Delivery details** unfolds the table with devices
  reached, attempts and **Retry**; it starts open,
  on phones only when a delivery failed.

On a phone the same parts stand in another order: severity, how long and the title; what
happened, with the newest value large and the limit beside it; the facts, with the device, place and
assignee among them; repeats; activity; deliveries. The bar at the bottom has **Ask why**, which
opens the assistant with the alert attached and a question that is written but not sent, and
**Acknowledge alert**, or who acknowledged it and when.

`trigger` is on one alert only (`GET alerts/{uuid}`, acknowledge and assign), never in
lists, and null for geofence and offline alerts. It is read from the frozen definition
of the execution that raised the alert, for the alert step its activation names (or
the definition's only one):

- `readings`: up to five `{device_uuid, parameter_uuid, name, unit}` that feed the
  step. `name` is null for a device that is gone or belongs to another organization.
- `condition`: `{kind: "compare", operator, value}` or
  `{kind: "hysteresis", activate_above, clear_below}`, and only when one comparison of
  one reading decides the alert with nothing rescaling in between (a source, a
  window, sustained and cooldown steps are allowed). Otherwise null: the portal then
  names the readings and draws the first one without a limit.
- `sustained_seconds` and `window` (`{aggregate, duration_seconds}`) when those steps
  are present.

### Kinds

Every alert has a `kind` and a `severity`:

| Kind | Shown as | Raised by |
| --- | --- | --- |
| `workflow` | Automation | A geofence rule or a DAG alert action; always `warning` |
| `device_offline` | Device offline | The runtime, for one device ([offline alerts](#offline-alerts)) |
| `gateway_offline` | Gateway offline | The runtime, for a gateway and the devices behind it |
| `connection_lost` | Connection lost | Reserved for a lost vendor broker or failing vendor API; nothing raises it yet |
| `override_unreleased` | Override not released | The API, when the platform's release of an [override](devices.md#overrides) at the end of its duration did not arrive; `warning`, about one device, cleared when the override ends |

Offline alerts ([spec 018](../../specs/018-device-offline-alerts/spec.md)) have no
workflow and name a device, gateway or adapter instead. `automation_alert_devices`
lists the devices each alert concerns: every device a workflow alert's execution reads
(when it names devices of the organization), or every device an offline alert covers.
An automation that compares two devices' readings lists both; a device it only sends
commands to is not listed ([spec 037](../../specs/037-alert-limits-on-charts/spec.md)).
The `device` filter matches any device an alert lists, so it finds an automation's
alert from each device it reads and a gateway alert that lists the device. A workflow
alert that lists none, because its bound device names no device record, is found by
that bound device. The alert's own `device_uuid` and `device_name` are still its first
binding. Integration reads, the `alert.*.v1`
events and the per-workflow emails cover workflow alerts only.

### Alert allowance

Automation alerts count against the alert allowance of the organization's billing
account ([billing](billing.md#usage), [spec 028](../../specs/028-pricing-plans/spec.md)
US3). The allowance **never stops an alert**.

- An alert counts once, when `AlertProjector` first records its activation, in the
  same transaction. Replayed runtime transitions and DAG alert actions stop at the
  projector's guard, so they never count again.
- Clears, acknowledgements, assignments, comments and offline alerts count nothing.
- It counts in the UTC month the platform records it, not when it occurred, so a
  late report after an outage never changes a past month.
- Past the allowance, an alert is recorded, shown in the inbox and the event log, and
  emailed exactly as before. It counts as one alert of overage for the month,
  recorded against the plan the account was on and priced on that month's invoice (at
  0 during a trial, [billing](billing.md#prices-and-invoices)).
- Without a plan or an override the allowance is unlimited, so alerts are counted but
  never overage.

## Offline alerts

Every active device is watched for going offline without anyone building an
automation. An offline alert opens and clears by itself and appears on the Alerts
page, in the Event log, on the device page and in the device list. **Nothing is sent
for it yet**: no email, no bell notification and no integration event, because personal
subscriptions and routes are not built yet. Device profiles and devices can
[change the defaults](devices.md#offline-settings) below, and planned work can be
[muted](#muting-offline-alerts).

### Detection

The runtime judges each monitored device, gateway and adapter source on its 5-second
maintenance tick ([`connectivity.go`](../../services/runtime/internal/app/connectivity.go)).
It asks the control plane nothing per packet and keeps detecting while the control
plane is down; episodes recorded meanwhile arrive later with their true times.

- **Heard.** Any packet the runtime receives for a source counts as hearing from it:
  birth, data or death, before validation, so a rejected packet still proves the
  device is alive. Node packets (NBIRTH, NDATA, NDEATH) count for the edge node and
  its own device, never for the devices behind it. On an adapter's edge
  (group `adapters-<organization uuid>`) only a DDATA with at least one reading not
  marked historical counts: the adapter's births and deaths are its own, a birth it
  announces again after a restart repeats an old reading, and a historical reading is
  a backfill or a re-read ([adapters](adapters.md#how-it-fits-together)).
- **Silence** is measured by receipt time, never the device's clock, from an anchor:
  the later of the last packet heard, the runtime's start and the moment its broker
  connection was last restored. Activating a new configuration does not move it.
- **Connection style.** A *stays connected* device (the default) is offline when it,
  or the edge node it sits behind, sends a death certificate, or when its silence
  passes its *Offline after*. A *connects to report* device disconnects by design, so
  deaths are ignored, only silence counts, and its next report clears an open episode
  at once. Devices fed by a [device adapter](adapters.md) always use connects to
  report: the adapter never sends a death of its own for them.
- **Grace period.** An episode opens only after the device has been offline for its grace
  period without a break, 2 minutes unless set, and clears only after it has been back
  as long. A shorter drop leaves no alert, only the presence history.
- **Causes.** **Death certificate** (the device, or the direct device's edge node,
  sent one), **Missed check-in** (silence past *Offline after*) and **Gateway
  offline** (the gateway a device sits behind sent its death certificate). **Connection
  lost** is reserved for vendor connections.
- **Severity** is the device's setting when the alert opens, `warning` unless set. An
  alert of several devices takes the highest among them.

### Offline after

*Offline after* is the silence after which a device counts as offline. A profile or a
device can [set it](devices.md#offline-settings), from 1 minute to 7 days; otherwise it is
**automatic**:

```text
offline after = clamp(ceil_to_minute(3 × reporting interval + poll interval), 15 minutes, 7 days)
```

- The **reporting interval** is the median gap between the device's recent
  **check-ins**, by observed time. The runtime keeps the last 65 distinct observed
  times, none older than 7 days, ignoring gaps of zero or less. Readings less than 10
  seconds apart form a run; a run spanning less than 10 seconds is one check-in (a
  device that sends a few messages at once), and the gaps inside it are left out. A
  longer run is a device reporting more often than every 10 seconds, and each of its
  readings is a check-in; so is each reading of the oldest run when all 65 times are
  kept, because it may have begun before them. A sensor sending two messages a second
  apart every two hours therefore reports every two hours, not every second. Observed
  time is used because a polled device's readings arrive in bursts whose receipt gaps
  are near zero; a constant clock offset cancels out in a gap.
- The **poll interval** is the running adapter revision's interval for a device fed by
  a [polling adapter](adapters.md#http-polling), zero otherwise. A healthy polled
  device can be silent for up to its interval plus one poll.
- A device is **learning** until it has three check-ins in that window. While it
  learns it is not judged by silence; a death certificate still counts for a stays
  connected device. A silence in progress is never a gap, so a device that stops does
  not raise its own threshold; one that slows down raises it as the new gaps complete.
- On start the runtime seeds the gaps from the last 7 days of stored observations, in
  batches of devices, without delaying ingestion; a device is learning until its batch
  is read.

A device reporting every 2 minutes behind a 5-minute poll gets 15 minutes (3 × 2 + 5 is
11, raised to the minimum); a device reporting hourly gets 3 hours; a daily one 3 days.
Each alert keeps the threshold it used, whether it was automatic, and the intervals it
came from.

### Muting offline alerts

A mute keeps new offline alerts out of sight during planned work. Someone with
`Device.manage` sets one on a device, a gateway, a place or a device profile, for 1 or 8
hours, 1 day or until a chosen time at most 30 days ahead, with an optional reason
([`connectivitymutes.go`](../../apps/api-go/domain/devices/connectivitymutes.go)).

- **What it covers.** A gateway's mute covers the devices behind it; a place's, every
  device in it and below it, and the members of a group; a profile's, the devices that use
  it. A gateway or connection alert is muted when its gateway is, or when every device it
  lists is.
- **The alert is kept.** Detection does not stop. An alert that opens while muted is
  recorded with `suppressed_at`: it is left out of the inbox, the sidebar's count, the
  Overview and the Event log, and **Filters → Muted** on the Alerts page shows it. The
  device still shows as offline.
- **When the mute ends**, by itself or early, an alert that is still open appears in the
  inbox and the Event log. One that cleared meanwhile stays hidden. `connectivity:reveal-muted`
  looks every minute; ending a mute early reveals at once.
- **An alert that was open already** stays in the inbox.
- **Automations are not affected**; an automation's alert has its own mute, the bell on its
  Alert node.

Active mutes are listed at the top of the Alerts page and shown on the device, gateway,
place and profile they are set on; a device also shows one that covers it. They say until
when, who set it and why. A mute does not follow a device to another organization.

### Interruptions

Anything on the platform's side that stops it hearing from devices neither opens nor
clears an episode, and an episode already open stays open through it.

- **Runtime restart or deploy.** Silence restarts at the runtime's start: a device that
  died during the restart is alerted only after its full *Offline after* (plus grace)
  from then.
- **Broker connection lost.** Devices on the connection show unknown and are not
  judged; silence restarts when the connection is restored.
- **Adapter restart, redeploy or pause.** An adapter's node death (a redeploy, which
  activating a device through it causes, a restart, a platform deploy replacing its
  runtime, or a pause) is platform-side. Its devices show **unknown** ("Adapter
  restarting; waiting for it to reconnect", or "adapter paused") rather than offline,
  are not judged while it lasts, and the time the adapter was down is left out of each
  device's silence when its next node birth arrives. Activating trackers one after
  another therefore never postpones an alert for one that stays silent.
- **Device reasons are not interruptions.** A device in review
  ([ADR-025](../adr/ADR-025-review-follows-current-birth.md)) or with a failed
  telemetry hand-off is still sending, so it is neither offline nor paused.

### Gateways

An edge node with two or more monitored definitions that stay connected (its devices,
and the gateway's own device if it has one) is a **gateway**. Its death certificate,
or the node and every monitored device behind it going silent past their thresholds,
opens one **Gateway offline** alert that lists the affected devices; they show
"offline because gateway *name* is offline" and open no episodes of their own while it
is open. A device already in its own open episode keeps it. When the gateway returns,
each device that has still not reported is judged by its own *Offline after*, counted
from the gateway's return. An edge with one monitored definition (a direct device) is
a device alert. Adapter edges are never gateways.

**Hosted devices.** A gateway on one organization's connection can also serve devices
of other organizations of its billing account, which moved there
([moving devices](devices.md#moving-devices), [spec 031](../../specs/031-move-devices-within-account/spec.md)).
Each organization gets its own episode and alert, listing only its own devices:

- The gateway's own organization, the pipe owner, gets the **Gateway offline** alert
  for its devices behind the gateway, as above (key
  `gateway:<connection>/<edge>#<episode>`). It gets none when every device behind the
  gateway is hosted elsewhere.
- Each hosted organization gets a **Gateway offline** alert for its devices (key
  `gateway:<connection>/<edge>@<its organization uuid>#<episode>`). It names the gateway
  only: `subject` is `{type: "gateway", uuid: null, name}`, with no link, and the gateway
  never appears in that organization's gateway lists. Its devices show "offline because
  gateway *name* is offline".

The runtime marks a hosted episode with `subject.pipe_organization_uuid`
([events](../reference/events.md#offline-episodes)). The control plane resolves the
gateway in that organization and records the alert only when both organizations share a
billing account and every device the episode lists is a hosted device on that gateway;
otherwise the event changes nothing.

### Rollout, stopping and history

- **Monitoring starts with the next packet.** A device that has sent nothing since
  monitoring started shows "waiting for first report" and is never alerted. One already
  silent when monitoring started (at release, or later when it is activated) shows
  "offline since before monitoring started" instead of opening an episode, and is
  watched from its next packet.
- **Stop reasons.** Deactivating a device, or removing what was monitored, ends an open
  episode with a stop reason (`device_deactivated`, `definition_removed`, and
  `monitoring_disabled` when its offline alerts are turned off) instead of clearing it.
  The alert is no longer active and shows the reason.
- **Device moved.** When a device moves to another organization, the platform ends its
  open alerts in the source as `device_moved` (**Device moved**) at the cutover, and
  relabels those its stop ended as `device_deactivated` during the move. The runtime's
  later transitions for such an episode change nothing. An automation's alert ends
  when any device it reads moves, as its execution stops then. A gateway alert ends this way
  only when every device it lists moved; while it lists a device that stays behind the
  gateway, it stays open for that device.
- **Transitions.** The runtime writes each opened, cleared or stopped transition with
  its outbox event in one transaction (`device.connectivity.v1`,
  [events](../reference/events.md#runtime-events-runtime--api)). The control plane
  deduplicates the event and keys the alert by `episode_key` (`<subject>#<episode>`):
  an `opened` it already has is ignored, and a `cleared` or `stopped` whose `opened`
  never arrived records a historical alert.
- Acknowledging, assigning and commenting work as for automation alerts, with the
  same permissions (offline alerts tell nobody yet, so acknowledging one needs
  `Device.manage`). Acknowledging never clears or silences the episode.

## Email

Email covers automation alerts only; offline alerts send no email yet.

### Per-workflow recipients

**Settings → Notifications** lists every workflow, geofence workflows and DAG
automations together, with its kind and email state. Email is **off by default**.
Per workflow you choose up to 20 verified members who can view devices, and whether
to send a recovery email when the alert clears (`notify_on_clear`). Settings are
revisioned separately from the workflow draft; stale updates return 409. A geofence
workflow's page can also activate and disable it; a DAG automation's page shows its
state and links to the automation editor, where it is activated with its command
grants.

- One activation email per episode and recipient; recovery is optional. No
  reminders, escalation, cooldowns, SMS or push. Alerts past the
  [alert allowance](#alert-allowance) are emailed too.
- The plain-text email ([`alertdelivery.go`](../../apps/api-go/domain/devices/alertdelivery.go))
  names the organization and the bound device and links to the alert, the automation
  and **Settings → Notifications** under `FRONTEND_URL`, so the recipient can
  acknowledge from the portal in one click.
- If the alert clears before its activation email is sent, that email is cancelled.
- A [muted](#muting) automation sends nothing, and mail still waiting is cancelled.
- The worker rechecks membership, verification, permission, subscription, personal
  preferences and the applied execution before every send; losing access or
  disabling notifications cancels pending mail.

### Muting

A DAG automation's alert can be muted from the bell on its **Alert** node, for 1 hour,
8 hours, 1 day or until someone unmutes it (spec 047,
[`alertmute.go`](../../apps/api-go/domain/devices/alertmute.go)). While it is muted
nobody gets an email, a push or a bell notification. The alert is still recorded,
listed, counted against the [allowance](#alert-allowance) and sent to integrations, and
the automation's commands and events go on.

- It takes effect at once: `PUT workflows/{w}/alert-mute` with `muted` and optional
  `minutes` (1 to 43,200) neither saves nor activates, and needs `Workflow.manage` and
  `Workflow.activate`. Archived automations answer 409, geofence workflows 422. The
  activity log records it.
- It is per automation, as a graph has at most one alert node, and holds for everyone.
  A timed mute ends by itself.
- An alert raised while muted (`automation_alerts.muted`) stays unannounced: it sends no
  recovery notice either, even after unmuting. One announced before the mute sends no
  recovery notice if it clears while muted.
- `alert_mute` on the automation and in the directory says since when, until when and by
  whom. The node and the automations list show it to everyone who can view them.

### Personal preferences

**Settings → Email** is a per-person grid that applies across organizations:
sources (workflow, service, watchdog) by level (critical, warning, info, and
**Cleared** for recovery mail), plus **Turn off all emails**, which also stops
[support ticket](support.md) emails; those have their own switch below the grid. Workflow email needs
both the personal choice and the workflow subscription. Account email (password
resets, invitations) ignores these preferences.

### Delivery

Jobs run on the `alerts` queue (database connection, `after_commit=false`) in the
separate `alerts-worker`, inserted in the same transaction as the alert. Failures
retry with backoff (10 s, 30 s, 2 min, 10 min) within 24 hours, up to five recorded
attempts. Each delivery has a stable `Message-ID`.

**SMTP cannot be exactly-once.** A crash after the server accepted a message but
before the database commit can send a duplicate. `sent` means the SMTP server
accepted it, not that anyone read it. Managers can retry a failed delivery from the
alert detail; the retry keeps the delivery UUID and Message-ID, adds a new cycle
of up to five attempts and is fenced by `retry_generation` (stale requests return
409). Sent, pending and cancelled deliveries cannot be retried.

## In-app notifications

Every page header of an organization has a **bell** beside **Assistant** and **Help**
for people who can view devices ([spec 022](../../specs/022-alert-bell/spec.md)). It
counts the person's unread alert notifications there and opens a list of them, newest
first, 20 at a time with **Show older**: automation, device, **Activated** or
**Cleared**, when, and whether the alert is still active.

- **Who gets them**: the same recipients as email. Each activation, and each clear when
  recovery is on, adds one notification per recipient, written with the delivery and
  whatever the person's email preferences. Being added later does not show older
  alerts; leaving the organization or losing device view hides the bell. Offline alerts
  have no recipients yet, so they never reach the bell; they still count in the
  sidebar's **Alerts** badge.
- **Read**: selecting a notification, opening the alert from anywhere (an email link,
  the Alerts page) or **Mark all read** marks it read. Mark all read stops at the
  newest one listed, so an alert that arrives meanwhile stays unread. The sidebar's
  **Alerts** badge is different: it counts the organization's unacknowledged alerts.
- **Acknowledge** on a notification whose alert is active and that nobody has
  acknowledged, for a person who may. It also reads that alert's notifications, and the
  list stays open.
- **Waiting for you**: the API also answers how many active, unacknowledged alerts you
  were told of or are assigned (`waiting`), whether or not you read their
  notifications. Once a notification is removed (see Retention), an alert that is not
  assigned to you is no longer among yours. It is the number on the phone's **Alerts** tab
  and decides whether Alerts opens on **For you**.
- **On a phone** there is no bell, except on a dashboard in kiosk mode: **What I was told**
  (`alerts/told`, under **More actions** on Alerts) has its list, sound and **Mark all read**.
- **Sound**: a short two-note chime, synthesized in the browser, for a new activation
  (never for a clear, and never for what was already there when the page loaded).
  Several arrivals between checks chime once, and one tab of the browser plays it.
  Browsers allow sound only after you click or type in the page once; **Sound for new
  alerts in this browser** in the bell turns it off for every tab of that browser.
  Screen readers hear "New alert: …" either way.
- **Polling**: each tab checks every 15 s while visible and every 60 s in the
  background, so a background chime can be up to a minute late; a browser that
  freezes background tabs plays nothing until the tab is shown again.
- **Retention**: notifications are removed after 90 days, read or not. The alerts
  themselves stay on the Alerts page.

Code: API [`bell.go`](../../apps/api-go/domain/devices/bell.go) and `notifyRecipients` in
[`alertdelivery.go`](../../apps/api-go/domain/devices/alertdelivery.go);
portal [`src/alerts/bell`](../../apps/portal/src/alerts/bell); kit
[`NotificationBell`](../../packages/ui/src/components/notification-bell.tsx).

## Push notifications

Push puts an alert on a person's phone or computer even when the portal is closed
([spec 033](../../specs/033-pwa-web-push/spec.md),
[ADR-047](../adr/ADR-047-progressive-web-app-before-native-apps.md)). It works only
while the deployment has a push key (`WEBPUSH_VAPID_*`,
[release](../ops/release.md)); without one every push control is hidden.

- **Who gets them**: exactly the bell's recipients. Each activation, and each clear
  when recovery is on, adds a push delivery beside the bell row, in the same
  transaction, for a recipient who has push on and at least one device. Managers have
  no push setting; each person chooses.
- **Levels and switches**: per person, across organizations: **Critical**,
  **Warning**, **Info** and **Cleared**, and one on/off switch per organization. The
  first device turns push on with every activation level and Cleared off. Workflow
  alerts are all `warning` until [spec 011](../../specs/011-notification-channels/spec.md)
  adds a severity per automation.
- **Devices**: one per browser, at most ten per person; an eleventh replaces the one
  unused longest. Endpoints and keys are encrypted and never returned. Registering an
  endpoint another person held releases it. Signing out on a browser removes its
  device; a password reset removes all of them; removing a device also ends its kept
  sign-in and its session.
- **Before each send** the job repeats the email checks (membership, verification,
  device view, subscription, execution, an activation not already cleared), then the
  person's push level and organization switch, through the shared
  `checkRecipient` ([`alertdelivery.go`](../../apps/api-go/domain/devices/alertdelivery.go)).
- **Delivery**: one encrypted push per device through the browser vendor's push
  service, on the `alerts` queue. `sent` means at least one push service accepted it;
  per-device results are the delivery's history rows. No answer, 429 or 5xx is retried
  with the email backoff. 404, 410, and a 403 that names a key mismatch remove the
  device and are not retried; any other 4xx, or keys the server can't encrypt to, fail
  that device only. A push undelivered after 24 hours expires (`TTL`).
- **Bursts**: after three activation pushes to one person from one organization
  within a minute, further activations join a summary (`summarised`), sent once at the
  end of its minute as "{count} more alerts", opening the active, unacknowledged list.
  Cleared pushes don't count toward the three. Each alert is still in the bell.
- **Message**: [`alert-push.v1`](../../contracts/push/v1/alert-push.v1.schema.json):
  organization, severity, automation, device, transition and time; never readings.
  `Topic` per alert (or organization for a summary) lets a push service replace an
  undelivered push with the next one.
  [`alert-push.v2`](../../contracts/push/v2/alert-push.v2.schema.json) adds `escalated`,
  *Nobody has answered*, with who is told next (spec 053). The service worker already reads
  both; the API sends version 1 only.

Code: API [`alertpush.go`](../../apps/api-go/domain/devices/alertpush.go),
[`pushdevices.go`](../../apps/api-go/domain/devices/pushdevices.go).

### In the portal

- **My notifications** (user menu, or **Settings → My notifications**, replacing Email
  preferences; old `settings/email` links land there) holds the **Push notifications**
  panel above the alert email settings. It is hidden when the deployment has no push
  key.
- **Turning it on**: **Turn on push on this device** asks for notification permission
  from the click, subscribes with the deployment's public key, registers the browser
  with a label such as *Chrome on Android*, and sends a test push. The bell's footer
  offers the same button until this browser has a device, or links to My notifications
  where the browser can't (iPhone and iPad outside the Home Screen app, blocked
  notifications, no push support), which explains why.
- **What gets pushed**: the switch, levels and organizations save together with the
  sticky bar; a stale revision reloads them with a message. **Turn off push
  everywhere** saves at once. Organization switches keep the bell unchanged.
- **Devices**: label, added and last reached, with **This device**, **Send test** and
  **Remove**. Removing this browser's own device signs it out, as signing out does.
- **Each start** compares the browser's subscription with the API: a rotated
  subscription is registered again, someone else's is released and dropped, and one
  the API no longer knows tells the person *Push stopped on this device* with **Turn on
  again**. Starts without a subscription make no request.
- **The service worker** shows each push with
  [`toNotification`](../../apps/portal/src/pwa/notification.ts) (a generic
  notification for anything it can't read), and a tap focuses an open window and
  navigates it through the router, so unsaved edits get the usual question, or opens a
  new one. It never opens a path outside `/organizations/` and `/settings/`.
- **Deliveries** on an alert list email and push together, with **Channel**, **Devices**
  (`reached of total`) and **Retry** for failed rows of either; a push carried by a
  summary reads *In summary*.

Code: portal [`src/pwa/push.ts`](../../apps/portal/src/pwa/push.ts),
[`src/alerts/MyNotifications.tsx`](../../apps/portal/src/alerts/MyNotifications.tsx),
[`src/sw.ts`](../../apps/portal/src/sw.ts); tests
[`e2e/push-settings.spec.ts`](../../apps/portal/e2e/push-settings.spec.ts) and
[`src/pwa/notification.test.ts`](../../apps/portal/src/pwa/notification.test.ts).

## Event log

**Alerts → Event log** records, per organization, workflow alert transitions,
offline alert transitions (source `connectivity`, with the alert's severity and a link
to it), service monitoring alerts and independent watchdog failures. Every entry reads
**Active** while it needs attention and **Cleared** afterwards, with severity
(critical, warning, info) shown as text as well as colour. It refreshes every 15
seconds. Members see events for organizations where they can view devices; service
and watchdog events and their email columns are for super administrators.

### Monitoring ingest

- Alertmanager posts to `POST /api/internal/notifications/alertmanager` with
  `NOTIFICATION_INGEST_TOKEN` (at least 32 characters). Repeats of one incident
  update a seen count without new mail; a late "firing" cannot reopen a resolved
  incident.
- Service email goes only to `NOTIFICATION_OPERATOR_EMAIL`, which must belong to a
  super administrator.
- The independent database-host watchdog reads the operator's preferences from
  `/api/internal/notifications/watchdog-preferences`, caches them, and replays its
  locally stored events to `/api/internal/notifications/watchdog` after an outage
  ([pilot](../ops/pilot.md#monitoring-and-watchdog)).
- `/app/api notifications:backfill` imports existing workflow history without
  sending mail.

Release tooling switches Alertmanager to the webhook route when the token is
configured. Only the few alerts that mean the API cannot take alerts (API or database
host down, notification delivery failing) also go by direct SMTP
([monitoring](../ops/monitoring.md#notifications)); every other alert goes only
through the notification center, which applies the operator's preferences.

## API

Under `/api/v1/organizations/{organization}`:

| Method and path | Purpose | Permission |
| --- | --- | --- |
| `GET alerts` | List; `condition=active\|cleared`, `acknowledged=0\|1`, `device`, `workflow`, `assignee`, `search` (automation, kind, device, gateway, adapter or place), `for=me` (only the alerts you were told of or are assigned; counts of a group too), `sort=activated\|-activated\|-severity` (default newest first; `-severity` is the most severe first, newest first within each, and does not go with `group`), repeatable `kind[]` (`workflow`, `device_offline`, `gateway_offline`, `connection_lost`, `override_unreleased`), `muted=0\|1` (default 0 hides the alerts a [mute](#muting-offline-alerts) keeps out of sight, 1 lists only those), `per_page` 1–100 | `Device.view` |
| `GET alerts/{uuid}`, `GET alerts/{uuid}/comments` | Detail (`kind`, `severity`, device, the devices it concerns as `devices` (at most 100, by name) with `devices_total`, acknowledgement, assignee, stop reason, and `trigger` for automation alerts ([what the detail shows](#what-the-detail-shows))), comments; the workflow fields are null for other kinds. `place` is `{uuid, name, path}` of where the device or gateway stands, or the one place all listed devices share, else null; list rows have it too. `may_acknowledge` says whether the person asking may acknowledge it. Offline alerts add `subject` (`{type, uuid, name}` of the device, gateway or adapter; `uuid` is null for another organization's gateway that serves hosted devices), `site`, `cause`, `offline_since`, `last_seen_at`, `last_observed_at`, `threshold_seconds`, `threshold_automatic`, `reporting_interval_seconds`, `poll_interval_seconds`, `grace_seconds`, `stopped_reason`, `muted`, `held` and `held_count`; these are null (or false and 0) for automation alerts | `Device.view` |
| `GET alert-readings?alerts[]=…` | For 1–100 alerts: the reading each `watched` (device, name, unit, precision, `limit`, `sustained_seconds`) and that `reading` now (`value`, `quality`, `uncertain`, `source_bad`, `observed_at`, `received_at`). `limit` and `reading` are null unless one comparison of one reading decides the alert; `meta.readings_available` is false when the runtime did not answer, and the rest is still sent. A list asks for this after its rows, and never waits for it | `Device.view` |
| `POST alerts/{uuid}/acknowledge`, `POST alerts/acknowledge` | Acknowledge one, or several: `{alert_uuids}`, or every one of `{workflow_uuid, device_uuid}` | `Device.manage`; or `Device.view` for alerts that told the person, by `alert_uuids` only (one that did not refuses them all) |
| `PUT alerts/{uuid}/assignee`, `POST alerts/{uuid}/comments` | Assign, comment (max 5000 characters) | `Device.manage` |
| `GET alerts/{uuid}/deliveries`, `POST .../deliveries/{d}/retry` | Delivery history by `channel` (`email` or `push`; push rows add `devices_total`, `devices_reached` and one history row per device with `device_label` and `response_status`), retry with `{retry_generation}` on the delivery's own channel | `Device.manage` |
| `GET connectivity/mutes` | The [mutes](#muting-offline-alerts) in effect (`target_type` and `target_uuid` for one target, `include_ended=1` for past ones too) | `Device.view` |
| `POST connectivity/mutes` | `{uuid, target_type, target_uuid, until, reason}`; `target_type` is `device`, `gateway`, `place` or `profile`, and the client's `uuid` makes a retry safe | `Device.manage` |
| `POST connectivity/mutes/{uuid}/end` | End a mute early | `Device.manage` |
| `GET workflows?kind=all` | Geofence workflows and DAG automations, each with `kind` (`geofence` or `automation`); without `kind=all`, geofence workflows only | `Device.view` |
| `GET/PUT workflows/{uuid}/notifications`, `GET workflows/{uuid}/notification-recipients` | Recipients and options (`{revision, enabled, notify_on_clear, recipient_ids}`; reads also return `workflow_kind`) | `Device.manage` |
| `GET alert-notifications` | Your own alert notifications here, newest first, 20 per `page`, with `meta.unread` and each alert's condition, `acknowledged_at` and `may_acknowledge` now; each has the alert's `kind`, a `subject` (`{type, uuid, name}`, null for workflow alerts) and a `workflow` (null for other kinds) | Member with `Device.view` |
| `GET alert-notifications/summary` | `{unread, newest_unread_activation_id, waiting}`, polled by the bell; `waiting` counts the active, unacknowledged alerts of `for=me`, without the offline alerts a [mute](#muting-offline-alerts) keeps out of sight | Member with `Device.view` |
| `POST alert-notifications/read` | Mark read with exactly one of `{ids}` (1–100), `{up_to}` (every id up to it) or `{alert_uuid}`; answers with the summary | Member with `Device.view` |

`acknowledged_by`, `assigned_to` and `recipient_ids` are integer user ids
([ADR-013](../adr/ADR-013-integer-user-ids.md)). Personal preferences and the event
log are under `/api/v1/notifications/*` (signed-in user, no organization prefix),
and so is push: `GET/PUT notifications/push` (availability, public key, switch, levels
and `revision`, organizations, devices), `PUT notifications/push/organizations/{org}`
(`{enabled}`), `POST notifications/push/devices` (register), `POST
notifications/push/devices/sync`, `DELETE notifications/push/devices/{uuid}` and
`POST notifications/push/devices/{uuid}/test` (six a minute).
A device's offline state is on `GET devices` (`offline_alert`) and `GET
devices/{device}/connectivity` ([devices](devices.md#offline-detection)).

Each delivery the platform records for a recipient also writes one alert notification
for that person (the `notifications` table, `type` `alert`), in the same
transaction and whatever their email preferences. The `alert-notifications` operations
only ever read or change the signed-in person's own; someone who is not a current
member with `Device.view` (a visiting super administrator, a member without device view)
gets an empty list, a zero summary and a no-op `read`. Notification ids are UUIDv7, so
they sort by time. `alerts:prune-notifications` removes them after 90 days, read or not
(daily at 03:45), and deleting an organization removes its own.

Alert, comment, delivery and attempt retention is not configurable yet.
