# Devices

Registering devices, connecting them over Sparkplug B, activating a configuration,
reading measurements and history, and sending confirmed commands. Profiles are in
[device profiles](device-profiles.md); vendor MQTT devices in [adapters](adapters.md).

Code: API [`domain/devices`](../../apps/api-go/domain/devices), runtime
[`internal/app`](../../services/runtime/internal/app),
[`internal/devices`](../../services/runtime/internal/devices),
[`internal/sparkplug`](../../services/runtime/internal/sparkplug),
[`internal/storage`](../../services/runtime/internal/storage); portal
[`src/devices`](../../apps/portal/src/devices). In-product help:
[`resources/help/devices.md`](../../apps/api-go/resources/help/devices.md) and related
articles.

## Ownership

The API owns device records, sources, configuration drafts and immutable
snapshots, command authorization and audit, sites and retention settings. The
runtime owns Sparkplug sessions, mapping, conversions, calculations, validation,
storage in TimescaleDB, latest values and command transport. They exchange work
through outboxes over internal HTTP
([ADR-014](../adr/ADR-014-control-plane-data-plane-http-integration.md)).

One broker and **one active runtime** are supported; a Postgres advisory lock
rejects a second runtime, or makes it wait when it is started as a standby
(`IOT_RUNTIME_STANDBY=true`). The holder checks its lock session every two seconds
and exits when it is gone, so a database restart or a lost database connection
restarts the runtime instead of leaving it running without the lock (ADR-046).

## Sources: connections, gateways, discovery

In **Connect → Connections**, create a broker connection and apply its broker
access; in **Fleet → Gateways**, register gateways (Sparkplug edge nodes) and
apply their access. Each gateway has its own page: a properties rail with its
connection and technical details, beside two tabs, **Devices** (the devices behind
it) and **Sources** (what it announces, with a link to discovery). The address keeps
the tab (`?tab=sources`), so links and reloads open it. A connection is
one Sparkplug group with its own namespace; each gateway gets scoped credentials.
The API provisions them through the broker's admin API
([`domain/broker`](../../apps/api-go/domain/broker/broker.go)).
Provisioning retries reuse saved records; registration does not imply a live
connection. Credentials never appear in public APIs or profile artifacts.

When a gateway connects, its NBIRTH and DBIRTH certificates create **discovered
sources** with the announced metrics, listed under **Connect → Discovery**, where
they can be onboarded or rejected. A source's `birth_revision` changes when
metric names or types change. A source can belong to at most one non-archived
device.

Firmware for a gateway comes from its **Firmware** dialog, on the gateway's page and in
the gateway list's row menu; it replaced **Get credentials**. The dialog picks the
gateway's node profile, up to 8 device types (`IOTOS_MAX_DEVICE_TYPES`) and a target:

- **Preselected**: the choices saved on the gateway (`firmware_selection`, the same for
  everyone who opens it). With nothing saved, the node is the organization's published
  `gateway-health` profile, otherwise the SDK's default health metrics, and the device
  types are the profiles of the devices already behind the gateway.
- **Download starter**: a credential-free [firmware starter](embedded-sdk.md#firmware-starters),
  for anyone who may view profiles.
- **Download settings** (`POST gateways/{gateway}/connection-settings`) and **Download
  full kit** (`POST gateways/{gateway}/firmware-kit`): only with
  `Device.manage-connections`. A starter or kit downloaded by such a person saves the
  choices on the gateway.

The dialog confirms downloads in place rather than in a toast. The portal shows no server
commands; an operator with server access can still export a gateway's private
configuration:

```sh
/app/api devices:export-gateway <gateway-uuid> --output=/tmp/gateway.json \
  --broker=ssl://<host>:8883 --ca=/path/on/gateway/ca.crt
```

The export refuses to overwrite an existing file.

### A device adapter's gateway

Each [device adapter](adapters.md) has a gateway record of its own, its *publisher*:
the broker login its runtime publishes with, edge node `adapter-<adapter uuid>` in the
organization's `adapters-<organization uuid>` connection. The data plane needs it, since
its edge node identifies the source of every reading the adapter delivers and its
discovered sources hang off it, but nobody runs, flashes or registers it. So people see
the adapter in its place:

- **Fleet → Gateways** lists only the gateways people run (`GET gateways?kind=gateway`),
  and **Register gateway** offers only the organization's own connections; registering
  one on the adapters connection is refused.
- `/gateways/<publisher uuid>`, from an older link or an alert, opens the adapter's page.
- The device list's **Gateway** column, discovery and the telemetry viewer show
  **Adapter: *name***; the device page and its configuration's source show an
  **Adapter** field instead of **Gateway**. Each links to the adapter.
- It has no **Firmware** dialog: connection settings, full kits and starters for it are
  refused, its credentials stay with the adapter runtime, and devices are never set up
  or bulk onboarded through it by hand (they are activated from the adapter).

In the API every gateway carries `adapter` (`uuid`, `name`) for a publisher and null
otherwise, wherever it appears: the gateways list, a discovered source's `gateway` and a
device's `candidate.gateway`. `GET gateways?kind=adapter` lists only the publishers;
without `kind`, both are listed.

## Onboarding a Sparkplug device

**Devices → Add device** (or **Connect a device** from a published profile) is the
guided path:

1. Choose **direct** (the device publishes as its own edge node and gets its own
   connection and gateway) or an **existing gateway** (set its downstream device
   ID, or choose [**The gateway itself**](#the-gateway-itself)), pick a published
   profile and name the device.
2. For a direct device, download the connection kit ZIP (`device-config.json`,
   `ca.crt`, `quickstart.md`) or copy the settings. **I’m writing the firmware**
   reveals a target picker, **Download starter** (a credential-free starter for the
   device's profile, for anyone at this step) and **Download firmware kit** (the starter
   with this device's settings, with `Device.manage-connections`). A device behind a
   gateway gets no kit: the gateway already holds the connection, and its credentials
   leave the platform only in the gateway's own firmware settings.
3. Start the publisher. The wizard waits for the birth and suggests mappings from
   announced metrics to profile parameters. Samples at this stage are previews.
4. Review validation and activate. The setup completes only after runtime
   acknowledgement and good-quality stored readings for every reported parameter.

**Save and exit** keeps the setup; resume it from the device's **Connectivity**
tab. Kits are private and not cacheable. Direct devices authenticate with
username and password over verified TLS; the CA in the kit verifies the broker
and is not a client certificate. Set `DEVICE_MQTT_PUBLIC_URL` to an `ssl://`
host covered by the broker certificate (`localhost` only works for a simulator
on the same machine) and `DEVICE_MQTT_CA_FILE` to the public CA path.

For firmware written against the SDK, a direct device's **Device actions** menu has a
**Firmware** group for people with `Device.manage-connections`: **Download settings**
(the `config/` files to unpack into a [starter](embedded-sdk.md#firmware-starters), plus
the three kit files) and **Download firmware kit** (a starter for the device's profile
and a chosen target, with the settings in place). Both provision first when needed, are
private and not cacheable, and are recorded as `device.connection-settings.downloaded`
and `device.firmware-kit.downloaded`.

Without the wizard: register a device (name and organization-unique code), then
on its **Configuration** tab pick the source, profile and exact published
revision, map parameters, validate and activate.

### The gateway itself

A gateway's own metrics, from its NBIRTH and NDATA, are a discovered source with no
device ID ([spec 026](../../specs/026-embedded-gateway-sdk/spec.md), User Story 6). They
are onboarded as a device like any other source: from Discovery, or in the wizard by
choosing an existing gateway and **The gateway itself** instead of a device ID.
`POST device-onboardings` then carries `"source": "node"` in place of
`source_device_id` (exactly one of the two in gateway mode) and stores the setup with
`source_device_id = ''`. The usual rule applies: one setup per gateway and source, so
a gateway's own metrics are onboarded once. Archiving or moving a device releases its
setup (`released_at`), after which the source can be onboarded again once no device
holds it. Step 2 lists the gateway's identifiers and
the metrics its node birth must carry instead of a connection kit.

The wizard suggests the organization's **gateway health profile** (code
`gateway-health`, category `gateways`), or offers **Create gateway health profile** to
people with `DeviceProfile.create` and `DeviceProfile.publish`.
`POST device-profiles/gateway-health` creates and publishes it once per organization
from the SDK's [health metrics](embedded-sdk.md#gateway-health) (`uptime` and
`reconnects` as counters that start a new segment on a reboot, `connection_type` as an
enum of `ethernet`, `wifi`, `cellular` and `other`, and every metric stale after 180 s,
three health intervals) and records `device_profile.gateway_health.created`. It returns
201 when it created the profile and 200 with the existing one, edited or not, otherwise.

### Bulk onboarding

Many sources of one type behind one gateway are onboarded in one action
([spec 026](../../specs/026-embedded-gateway-sdk/spec.md), User Story 5). People
choose the sources; nothing is onboarded automatically.

1. In **Connect → Discovery**, filter by the gateway. With `Device.manage` and
   `Device.activate`, rows can be selected. **Select all N matching** loads every
   source matching the filter and search, so the selection spans pages. Sources
   that already have a device, are being set up, are ignored, come through an
   adapter, or are the gateway's own source cannot be selected.
2. **Bulk actions → Onboard selected** opens a dialog: a published profile, a name pattern
   (`{device_id}` is required; `{gateway}` and `{n}`, the source's place in the
   sorted selection, are optional) with a preview, and a match summary that flags
   sources whose birth lacks a metric the profile needs. A run takes at most 500
   sources; split larger selections.
3. The run panel on the Discovery page polls the run. Each source becomes a device
   with a generated name, the code `<edge node id>-<device id>` (lowercased, with a
   numeric suffix on a clash), the profile's suggested mappings and an activation
   request. Items read **active** only once the runtime acknowledges their device.
   **Retry failed** re-queues the failed items, including those held at the device
   limit; skipped sources do not match the profile and need their own setup.

Mappings come from the profile's direct Sparkplug bindings when the birth has
their metric, else from the birth metric named like the parameter's key or label
(`mappingsForSource` in [`bulk.go`](../../apps/api-go/domain/devices/bulk.go)).
A source missing a metric, or announcing a type the parameter cannot take, is
skipped with the reason (`missing metric flow_rate`, `datatype String for number
parameter level`) and the rest continue. An item whose source already has a device
is skipped as `already onboarded`, so repeating a run never creates a second device.
At the billing account's [device limit](#device-limit), the ones that fit are
activated, and each source beyond the limit stays registered: its device, setup and
draft are kept without the activation request, and its item fails with the limit's
message, so **Retry failed** activates the same device once the limit is raised.

The run (`device_bulk_onboardings`, one `device_bulk_onboarding_items` row per
source) is keyed by the client's `operation_uuid` and a hash of the request: the
same request returns the same run, a different one is 409. The
[`OnboardDiscoveredSources`](../../apps/api-go/domain/devices/bulk.go)
job works through it on the `default` database queue, 50 items per job, claiming
each item under a row lock. Each item does what a single setup does, in one
transaction: a gateway-mode setup (`device.onboarding.started` with
`bulk_run_uuid`), a draft, the compile checks and the activation request (all but the
request are kept when the device limit refuses it). The run
then rolls up to `succeeded`, `partial_failure` or `failed`, and the activity log
records `device.bulk_onboarding.started`, `.retried` and `.finished`. An activation
against a live birth asks for no rebirth, and one whose gateway is still announcing
its device waits for that birth. The others share the runtime's per-gateway rebirth
throttle (one request per 30 s), so a run causes a few rebirths at most, not one per
device.

### Configuration and activation

The Configuration tab ([`ConfigurationSection.tsx`](../../apps/portal/src/devices/ConfigurationSection.tsx))
says what feeds the device, then lists its readings: the metric the device sends, with the
sample from its last birth, and the reading it is saved as. Rows are grouped by
`mappingGroup` in [`mapping.ts`](../../apps/portal/src/devices/mapping.ts): needs attention,
set for this device, matched by name, and not sent by this device yet. One row at a time
opens for editing. A bar at the bottom names what differs from the applied configuration
and is there only while something does. **History** lists what each configuration changed
and rolls back.

- The **draft** holds source, profile revision and mappings. It is versioned
  (`draft_revision`); conflicting saves return 409 and keep your edits.
- **Validate** checks the saved draft against current samples: missing metrics,
  type mismatches, constraints, unsupported calculations.
- **Activate** creates an immutable configuration snapshot (pinned profile
  revision and hash, parameter UUIDs, source, mappings) and asks the runtime to
  apply it. It becomes **applied** only on runtime acknowledgement.
- The runtime checks the configuration against the source's live birth, and the
  source's current values become the first readings. A device that announces its own
  births must be online. When its gateway is online but has not announced it yet,
  as a gateway that paces its births does for up to half a minute after a rebirth,
  the activation waits up to 90 s for the device's birth. A source fed by a
  [device adapter](adapters.md) is announced by the platform's adapter, so when it
  has not announced itself since the adapter restarted, the runtime checks the
  source's last stored birth instead. The configuration then applies with presence
  unknown until the device reports, which can be a day for a polled tracker
  ([ADR-027](../adr/ADR-027-adapter-fed-activation-and-applied-generation.md)).
- A refused activation keeps the previous applied snapshot and its **applied
  generation**. `deployment_generation` counts requests, and `applied_generation`
  is the request that applied the current snapshot. Automations bind to the applied
  one, so a refusal leaves them running
  ([automation](automation.md#when-a-binding-no-longer-holds)).
- Publishing a profile never upgrades devices. Upgrades and rollback are explicit
  configuration operations using revisions of the same profile.
- A birth that no longer matches the applied configuration (a mapped metric is
  missing or its datatype changed) sets **review required**: commands are refused
  and automations bound to the device stop with `device_review_required`
  ([automation](automation.md#when-a-binding-no-longer-holds)). Review follows the
  source's current birth: the next birth that matches the configuration again
  clears it, as does a new activation
  ([ADR-025](../adr/ADR-025-review-follows-current-birth.md)). Compatible alias
  changes refresh the session without touching approved mappings.
- Each inbound mapping has a `conversion_mode`: `profile` (use the parameter's
  incoming conversion), `custom` (override it) or `none`. Activation stores the
  resolved settings in the snapshot, so rollback reproduces them
  ([conversions](device-profiles.md#incoming-conversions-and-calculations)).

### Lifecycle

The Overview tab's lifecycle switch follows the last runtime-confirmed state.
Both directions need confirmation, and the button stays locked until the matching
acknowledgement arrives.

`POST devices/{device}/lifecycle` takes `operation_uuid`, `target_state`
(`active` or `inactive`) and `expected_generation`; `GET
devices/{device}/operations/{operation_uuid}` recovers a lost response. Identical
retries are idempotent; conflicting or concurrent transitions are rejected.
Reactivation reuses `last_applied_configuration_uuid` without applying draft edits.
Deactivation blocks new commands; when processed, the runtime closes ingestion and
dispatch, cancels unsent work and marks possibly-sent work uncertain. Nothing is
replayed on reactivation. Deactivated devices can be archived, which keeps
history and releases the source.

#### Device limit

Active devices count against the device limit of the organization's billing account
([billing](billing.md#device-limit), [spec 029](../../specs/029-billing-tier-limits/spec.md)
US2). A device holds a place (`devices.limit_place_at`) from the moment its activation
is **accepted**, not when the runtime confirms it, until its deactivation is accepted
or it is archived.

- At the limit, activating a registered device or reactivating a deactivated one is
  refused with 422 on `device`: "Your billing account's device limit (50) is reached.
  Deactivate a device or contact the platform operator." It names no account or other
  organization, and the device stays as it was.
- Registering devices, editing drafts, and activating a new configuration on (or
  rolling back) an active device are never refused.
- A failed first activation or reactivation gives its place back. A failed
  reconfiguration keeps it, and a failed deactivation takes it back, because the
  device is still running.
- A lowered limit, or an organization moving into the account, deactivates nothing:
  the account shows as over its limit until devices are deactivated.

## Moving devices

A person who holds `Device.move` in two organizations of the same billing account can
move up to 100 devices from one to the other
([spec 031](../../specs/031-move-devices-within-account/spec.md),
[ADR-039](../adr/ADR-039-hosted-devices-and-moves.md)). There is no acceptance step:
holding the permission in both organizations is the consent.

**In the portal**, select devices in **Devices** and choose **Bulk actions → Move to organization**,
or choose **Move to organization…** in a device's menu. Four steps follow:

1. **Where to**: the other organizations of the billing account where you can move
   devices. An owner of the account with room for another organization can type a new
   name to create one; they become its Organization Admin and the move continues there.
2. **What comes along**: each device with its name, code and site in the target, how
   it reports (an adapter or gateway stays with its owner) and anything that blocks it;
   each dashboard and automation that uses the devices, with a choice made for it
   ([below](#dashboards-and-automations-in-a-move)); what ends, and which profile
   versions are copied; and **Include readings from before the move**, off by default
   ([below](#measurements-and-history-across-a-move)). Edits are checked again as you
   type. A blocked device keeps **Next** disabled. Accepting every preselected choice is
   enough.
3. **Confirm**: the move in sentences. Anything to be archived is listed on its own and
   needs its own tick before **Move**. Nothing changes before this.
4. **Done**: the move waits for the runtime to stop the active devices, with no
   timeout, then links the moved devices and the dashboards and automations moved,
   copied, kept or archived, and lists anything that needs someone in the target, such
   as an automation to turn on. You can close it; the move continues.

**What moves.** Each device is archived in the source as **Moved to *target*** and
keeps its history there. A new device in the target, **Moved from *source***, takes
its name, code (or `<code>-2` when the target already uses it), tags, attributes, the
chosen site and a copy of its last applied configuration, on a copy of its profile
version (one copy per version and organization). An active device arrives active when
you can activate devices in the target; otherwise it arrives inactive, ready for a
member who can. The device limit's count and the month's peak don't change.

**What stays.** Adapters and gateways stay with the organization that owns them and
keep feeding the moved device, which is then a *hosted device*. A device behind a
gateway on one of the owner's connections, including the gateway's own metrics device,
keeps its source and activates in the target against the gateway's live birth; the
gateway stays the owner's even when every device behind it moves. The target sees the
pipe's kind, name, owner and whether it is online (**Reports through**), never its
settings, credentials, connection, Discovery or the gateway behind an adapter, and it
commands its hosted device as its own. The owner sees the source **In use in
*target*** and nothing of the device. Integration applications keep reading the
archived device and never see the new one.

**What ends.** Open alerts on the device end as **Device moved** (a gateway's offline
alert stays open while it lists a device that stays behind the gateway), geofence
assignments are removed, unsent commands are cancelled and possibly sent ones become
uncertain. The device's setup on a gateway source is released, so the owner can onboard
the source again once no device holds it. Afterwards a gateway's offline episodes follow
ownership: its owner's alert lists its own devices, and each organization it hosts
devices for gets an alert of its own that names the gateway only
([hosted gateway alerts](alerts.md#gateways)).
Readings that arrive between the stop and the start are stored for neither
organization; the gap is usually seconds.

### Dashboards and automations in a move

Every dashboard and automation of the source that uses a moving device is listed, as
using only moving devices or other devices too, with these choices (the first is
preselected; archiving never is):

| What | Uses | Choices |
| --- | --- | --- |
| Dashboard | only moving devices | **Move**, **Keep in *source***, **Archive in *source*** |
| Dashboard | other devices too | **Copy the moving devices' panels**, **Don't copy** |
| Automation | only moving devices | **Move**, **Keep in *source***, **Archive in *source*** |
| Automation | other devices too | **Keep in *source***, **Archive in *source*** |

A choice that needs a permission you lack isn't offered: `Dashboard.create` in the
target to move or copy a dashboard, `Workflow.manage` there to move an automation, and
in the source the dashboard's ownership or `Dashboard.manage`, or `Workflow.manage` and
`Workflow.activate`, to archive. Each row says what the choice leaves out. When a row
also uses devices that stay, **Add *n* devices to this move** adds them and every row
is worked out again.

- **A moved dashboard** leaves the source with its name, layout, panel settings and
  versions, each panel pointing at the new devices. Its owner and its shares with
  members of the target stay; role shares and shares with anyone else are dropped and
  listed, and you become the owner when its owner isn't a member of the target. A panel
  that names a geofence, or an automation that doesn't come along, loses that reference.
- **A copied dashboard** is a new dashboard in the target with only the moving devices'
  panels and panel sources, owned by you and shared with no one. Panels left with
  nothing are listed. The original stays as it was.
- **A moved automation** continues in the target on the new devices. Alert recipients
  who aren't members of the target able to view devices are removed and listed. It
  keeps running only when it was running, automations are on in the target, you can
  turn automations on there, it sends no device commands and its devices arrive
  active; it starts there once they are. Otherwise it arrives off, and **Done** lists
  it to turn on. The source's automation is turned off and archived as **Moved to
  *target***, with its run history.
- **Automations turned off in the target**: a moved automation can't be changed or
  turned on there until automations are turned on, and the review says so. When you
  hold `Workflow.activate` there, **Turn on automations in *target*** (unticked) turns
  them on as part of the move, as **Enable automation preview** on its **Automations**
  page would. Otherwise **Done** lists the automation until someone turns them on; its
  editor still shows its nodes ([automation](automation.md#turning-it-on)).
- **A kept dashboard** doesn't change. Its panels keep showing the archived devices'
  history up to the move, marked **Moved to *target***, and it saves as before.
- **A kept automation** that still uses a moved device is turned off and suspended,
  naming the device, and can't be turned on until a source member removes the device
  from it ([automation](automation.md#moved-devices)).
- **Archived** dashboards and automations are hidden behind **Show archived**, as they
  are outside moves; an archived automation is turned off.

No dashboard or automation ends up using devices of two organizations.

Not yet: directly connected devices can't be moved (a later pull request of spec 031).
An organization with hosted devices, or one in a move, can't leave its billing account
or be deleted.

### Measurements and history across a move

With **Include readings from before the move**, the target's members read each moved
device's readings from before the move in its history: charts, the records table and
its CSV export, dashboard panels, the assistant's and agents' measurement tools, the
API (`GET devices/{device}/measurements/history`, `records`, `state-history`,
`increase`) and applications' `telemetry/history` and `telemetry/records`
(US6, [research R18](../../specs/031-move-devices-within-account/research.md)).
Nothing is copied:

- **Where they stay.** The readings stay stored for the source, under the source's
  retention, and the target sees them for as long as the source keeps them. The API
  decides each crossing and asks the runtime once for the new device and once for
  each earlier part of its move chain, each under the organization it was recorded
  in, then joins the answers; the runtime never
  reads across organizations.
- **Labelled.** Every reading carries `recorded_in`: `source` for the archived
  device's, `self` for the device's own. The device page's chart and dashboard
  time-series panels shade the span recorded in the source and mark the move (the
  device page also names the source in its tooltip); state timelines name it on those
  segments, and consumption panels say so; the records table starts a **Recorded in
  *source* before the move** group; a CSV that holds such readings gains a
  `recorded_in` column.
- **Joined.** Both answers use one bucket width, so the bucket that holds the cutover
  combines the two from their counts (and is labelled `source`), and the line breaks
  only where the readings paused. Records continue page by page from the device's own
  into the archived device's, under the same `limit`. A state timeline runs up to the
  cutover, then on; counter buckets add up. Consumption between the device's last
  reading before the move and its first after isn't counted.
- **The whole history moves.** A move with the option brings everything the device's
  history showed, earlier moves included
  ([ADR-041](../adr/ADR-041-shared-history-follows-every-move.md)): moved A→B→C with
  both moves sharing, C reads B's and A's readings, each under the organization that
  recorded it. A move without the option ends the chain for the devices after it, except
  for their own organizations' readings. When a moving device already holds readings
  from earlier moves, the review adds **1 device also brings the readings from before
  its earlier moves…**
- **Moved back.** A device moved back to an organization it was in reconnects to the
  readings it recorded there, whatever the option said on each move
  ([ADR-040](../adr/ADR-040-moved-back-devices-read-their-own-readings.md)). They are
  that organization's own readings, read under its retention up to the cutover the
  device left at, and labelled `self`; stopping or leaving the account doesn't end
  them. A→B→A reads A's readings, then B's if the move back shared them, then the
  device's own; A→B→C→A reads A's, then C's if shared, and B's if both later moves
  shared. The move's review
  says **1 device returns to *A* and reconnects to the readings it recorded there
  before.** Records page newest first through every part.
- **Stopping.** It ends what crossed that move for every device after it. On the
  archived device, a source member with `Device.move` chooses
  **Stop sharing history** (`POST devices/{device}/link/history` with
  `{"enabled": false}`, recorded as `device_link.history_stopped` in both
  organizations). Sharing also stops for good when either organization leaves the
  billing account (`stopped_reason: left_account`). It can't be turned back on. The
  device's `link.history` (`included`, `stopped_at`, `stopped_reason`) shows where it
  stands on both sides.

## The device page's Overview

A line under the device's name says where it is, its profile, what brings its readings in
(its gateway or adapter) and its dashboards. **All details** beside it opens the rest:
serial number, site, tags, attributes, configuration, hardware, place history and the
device's ID. The Overview itself is one column, with nothing beside the readings:

1. **Latest measurements**, with the trend and, once set, the thresholds of each reading.
   A value that is not good says its quality and why under it (once, in the header, when
   that holds for every reading), and a reading more than five
   minutes behind the newest says its own age.
2. The chart, over the same time range as the trends. It starts with the readings that
   compare best (the most that share a unit and are close in value), and its picker holds
   every numeric reading, up to six at a time. Each unit has its own plot. Then the
   **Location** of a device with a position.
3. **Activity**: active alerts, then the alerts and commands of the last seven days. It is
   not drawn when there are none.

### On a phone

The Overview ([`PhoneOverview.tsx`](../../apps/portal/src/devices/PhoneOverview.tsx)) is in the
order of what one asks first:

1. The most severe open automation alert, with the same row and check as in
   [Alerts](alerts.md#on-a-phone), and how many more there are. That the device is offline
   is in the notice over the tabs.
2. The main reading: the same one as in the device's row in the list
   ([`device-readings`](#measurements-and-history)), with its value, age, range and chart. The chart
   draws the thresholds and the limit of the alert that watches it. Its range, 6 hours at
   first, holds for every trend on the page.
3. The other readings as tiles, twelve at most, then **All 31 readings**, which opens
   **Data**. A tile gives its age when the reading lags, and its quality when that is not
   good. Writable parameters have no tile, since their control shows the value. Tapping a
   reading opens a sheet with its chart, lowest and highest value and thresholds, and
   **Set thresholds** and **Add to dashboard**.
4. **Controls**, only for a device with writable parameters. There is no Control tab:
   `/control` and `/controls` open the Overview at the controls, and **Commands and
   history** opens `/commands`, a screen of its own.
5. Activity, location and **Details** (code, place, profile, dashboards, state).

**Data** lists every reading, with a search from thirteen on, and charts the ones you
choose together. Every action of the device is in **More actions**, and one that cannot be
used now says why.

## Offline detection

Every active device is watched for going offline, and an open offline alert is what
the device page and list show as offline ([offline alerts](alerts.md#offline-alerts)).
Presence still comes from births, deaths and the broker connection; the alert adds the
cases presence cannot see, such as a sensor that goes quiet behind a live gateway or a
vendor device behind an adapter.

- **List.** While a connectivity alert concerning a device is open, the device shows
  **Offline** with its cause ("missed check-in", "death certificate", or "offline
  because gateway *name* is offline"), even when its presence still reads online. Each
  row of `GET devices` carries `offline_alert` (`{uuid, kind, cause, since, subject}`,
  null when none is open). The **Offline** status filter includes these devices,
  **Online** excludes them, and the **Offline alert** filter lists only them.
- **Adapter devices.** A device fed by a [device adapter](adapters.md) is never shown
  offline because its adapter restarted, was redeployed or was paused. It shows unknown
  with the reason ("Adapter restarting; waiting for it to reconnect", or "adapter
  paused") until the adapter is back and the device reports. Review
  ([ADR-025](../adr/ADR-025-review-follows-current-birth.md)) never makes a device
  offline either.
- **Offline notice.** An offline device says so once, above its tabs' content: for how long
  and why, and how often it usually reports, with links to the open alert and to the panel
  below.
- **Offline detection panel.** The device's **Connectivity** tab has an **Offline detection** panel with
  the runtime's view: the monitoring state, when the platform last heard from the
  device (receipt time), when its newest reading was observed, its reporting interval,
  its poll interval if it is polled, and the [offline settings](#offline-settings) in
  effect with where each comes from. The connection settings are below it.
- **States.** **Waiting for first report** (nothing heard since monitoring started),
  **Learning how often it reports** (fewer than three check-ins, so not judged by
  silence yet), **Monitored**, **Going offline** (within the grace period),
  **Offline**, **Coming back**, **Paused by the platform**, **Adapter restarting** or
  **Adapter paused** (an interruption), and **Offline since before monitoring
  started** for a device that was already silent when monitoring began.

`GET devices/{device}/connectivity` (`Device.view`) returns the device's own settings
(`overrides`, with their `revision`), the `effective` ones (`enabled`, `style`,
`offline_after_seconds`, `grace_seconds`, `severity`, `poll_interval_seconds`), where
each comes from (`inherited_from`: `device`, `profile`, `default`, `automatic` or
`adapter`), `style_locked` (`{reason: "adapter"}` or null), the runtime's `state`, a
`warning` when *Offline after* is too short, the open `alert` and the `mute` in effect.
The control plane reads the state from the runtime's `GET /internal/connectivity` on
request; when the runtime cannot be reached the state is `unknown`, and an inactive
device reads `inactive` without asking it.

### Offline settings

A device profile sets how its devices are watched, on its **Offline alerts** tab, and a
device can differ with **Change settings** on its **Connectivity** tab. What a device
leaves alone follows its profile, and what the profile leaves alone is the default
([`connectivitysettings.go`](../../apps/api-go/domain/devices/connectivitysettings.go)):

| Setting | Choices | Default |
| --- | --- | --- |
| Offline alerts | On, off | On |
| Connection | Stays connected, connects to report ([what they mean](alerts.md#detection)) | Stays connected |
| Offline after | 1 minute to 7 days, or automatic | [Automatic](alerts.md#offline-after) |
| Grace period | 0 to 60 minutes | 2 minutes |
| Severity | Critical, warning, info | Warning |

- Settings take effect when saved (`Device.manage`), without publishing the profile or
  activating the device. The runtime is told of each device whose detection changes, and
  of a data source's new poll interval when it is deployed; it also reads every device's
  settings again each 30 seconds.
- A device a [device adapter](adapters.md) feeds always connects to report.
- A device cannot return to **Automatic** while its profile sets an *Offline after*.
- **Too short.** When a set *Offline after* is shorter than a device's reporting interval
  plus its poll interval, the device would be alerted while it works. Its page says so and
  offers the automatic value; the profile lists up to 20 such devices, slowest first.
- Turning offline alerts off ends an open alert as **Offline alerts turned off**. Turned on
  again, the device is watched from its next packet.
- Two people saving at once: the later one is told and loads the saved settings (409).
- A device that [moves](#moving-devices) keeps its own settings, and a copied profile keeps
  its settings.

## Measurements and history

The device page has **Overview**, **Data** (measurements and history),
**Control** (controls and command log), **Configuration** and **Connectivity**.
Visible device queries poll every five seconds; pending commands every second.

The runtime decodes Sparkplug with the official Tahu protobuf (pinned in
[`contracts/sparkplug`](../../contracts/sparkplug)) and handles STATE, births and
deaths, aliases, sequence wrap and duplicates, missing births and bounded rebirth
requests ([Sparkplug reference](../reference/sparkplug.md)).

- **Quality.** Invalid readings (bad value, type change, failed conversion,
  validation or calculation input) are stored as diagnostics. They keep the last
  valid value visible and expose invalid current quality separately. Retained
  values from a restored cache are not a current session; staleness also follows
  the profile's reporting hints.
- **Source quality.** A connector source such as OPC UA
  ([spec 038](../../specs/038-opc-ua-connector/spec.md)) says how far its server vouches
  for each value, as the Sparkplug properties `quality` and `quality_reason`. A **bad**
  value is stored as invalid with the server's reason ("No communication with the
  device") and its current value is unknown, not the last valid one. An **uncertain**
  value is stored with its value and the quality `uncertain`; charts and the device page
  show it, labelled. Its current value goes stale when a good one would, and then keeps the
  server's reason. Rules, calculations, commands and location treat only `good` as
  usable, so an uncertain value never triggers or confirms anything; a rule that should
  act on uncertain values is a later choice of the rule, not the default.
- **Timestamp source.** `source` is the device's own time, `receipt` the platform's,
  and `server` a time at which a server confirmed the value on its periodic read (an OPC
  UA rhythm report). A source time more than 5 minutes ahead or a day behind is replaced
  by the receipt time and labelled `receipt`.
- **Values.** Scalars, booleans, strings and dates. Arbitrary Sparkplug datasets,
  templates and custom codecs are not supported. 64-bit integers outside
  JavaScript's safe range produce diagnostics.
- **Storage.** TimescaleDB keeps deduplicated history and durable latest state. A
  re-sent sample with the same source timestamp and value is stored once.
  Observation chunks are compressed after two days.
- **Counted readings.** Every stored reading, valid, invalid (a diagnostic) or
  calculated, counts once against the billing account's monthly data point allowance;
  a duplicate message or re-sent sample counts nothing. The runtime counts them in the
  storing transaction and reports cumulative hourly counts
  ([billing](billing.md#data-points), [events](../reference/events.md#data-point-usage)).
  Readings past the allowance are still stored.
- **Time basis.** The portal's history endpoint always asks the runtime for
  observed time with configuration revisions of the same type and unit merged, so
  a backlog uploaded after an outage appears when it was measured. The runtime's
  default, used by the integration API, is receipt time with one series per
  configuration.
- **Queries.** History takes a required `from` and `to` (the portal's device page
  opens on the last 24 hours) and respects retention. Numeric
  aggregation returns average, minimum, maximum and count and preserves gaps.
  Queries accept 10–1000 target points; more than 2000 resulting points returns an
  error rather than truncating.
- After a new configuration is activated, a parameter without a new value shows
  the previous configuration's value marked stale, while type and unit match.

### Counters

A monotonic counter that goes down never invalidates readings: it starts a new
segment (`counter_event: reset`) or, when `counter_config.rollover_at` is set and
the jump fits, wraps (`counter_event: rollover`). `reset_behavior: diagnose` also
adds a review diagnostic.

`GET devices/{device}/measurements/increase` returns consumption per `15m`, `1h`,
`1d`, `1w`, `1mo` or `1y`, with days and months starting in the device's reporting
time zone (site, else organization, else UTC). Increases are computed in observed
order; a delta across a unit change is not counted; `partial` marks buckets that
extend past the range. Calculations in a buffered batch use only that batch's
inputs.

### Comparing readings

`POST measurements/comparison` compares one to four readings over one period, or one
reading over two to four periods, and answers finished figures with the difference and
percentage of the second against the first (spec 045,
[`comparison.go`](../../apps/api-go/domain/devices/comparison.go)). Everything compared has
one unit and one kind:

| Kind | Figures |
| --- | --- |
| Number | Average of the readings, average over time, lowest and highest; with a `limit`, the time above and below it, the average on each side, and how often the reading rose above it |
| Counter | Total, and the average, highest and lowest `bucket` (a day unless asked), cut in each device's own time zone |
| State | Time in each state, and the number of changes |

A value holds until the next one, or for three times the usual spacing when the next is later
than that, so a pause counts neither above nor below a limit. A value equal to the limit
counts as above. `notes` say what to know first: devices in different time zones, a period
older than the readings kept, readings for less than 90% of a period, the two averages more
than 5% apart, a first or last bucket cut by the period (in the total only), and states that
changed too often to count. It is limited to 30 a minute for each person, apart from every
other limit. The runtime reads each series once, in `GET /internal/measurements/summary`.

### What many counters used

`total_usage` ([`totalusage.go`](../../apps/api-go/domain/devices/totalusage.go)) is a tool of
the [assistant](assistant.md#charts-and-comparisons) and of [agents](agents.md), not an
operation of the API. It takes 1 to 30 counters of one unit, one of each device, and one
period, and answers:

| Field | What it holds |
| --- | --- |
| `together` | What they used in all, and how many devices that counts |
| `largest_first` | What each used, its share of the total and how much of the period has readings, the largest first |
| `without_readings` | Devices with no readings in the period. They are not in the total: what they used is unknown, not zero |
| `notes` | Which devices have readings for less than 90% of the period, or none from its start because they are no longer kept |

It reads as a comparison of counters does, so both give a device the same figure. Four
devices are read at a time, and all of them within 45 seconds, or it asks for a shorter
period. Mixed units, a reading that is not a counter and two counters of one device are
refused.

### Figures for groups

`group_figures` ([`groupfigures.go`](../../apps/api-go/domain/devices/groupfigures.go) reads,
[`grouped.go`](../../apps/api-go/domain/devices/grouped.go) calculates) is a tool of the
[assistant](assistant.md#questions-about-places) and of [agents](agents.md). The portal asks the
same with `POST measurements/groups`, to show the groups below an answer again, and with `opened`
for the devices of one of them. It answers one figure for each group of devices: by place, profile, tag or device. It
combines devices with the function that reports use, so a line has one total in an answer and in
a [report](reports.md).

- **Figures**: those of a report for one reading, the latest average, lowest and highest, how many
  devices are online, and alerts.
- **Limits**: 100 readings over one period, 50 when it is compared with another, and 500 devices
  for what is true now. More is refused with the size of each place below. Everything is read
  within 45 seconds, four readings at a time.
- **Main meters.** A counter that has others at places below it, and measured at least 90% of what
  they did, stands apart from the sum with the difference. One that measured less is an ordinary
  machine: it is in the sum, and a note names it.
- **What is not in the figure is named**: devices without readings, with another unit or without a
  place, and those that moved during the period.

`node tooling/verify-places.mjs` makes a simulated plant on the local stack, asks through an
agent's connection and compares every answer with its own calculation.

### States of many readings

`POST measurements/states` answers the states of up to 30 boolean or enum readings over one
period, for a [board](dashboards.md#state-board-and-wall) (spec 051,
[`states.go`](../../apps/api-go/domain/devices/states.go)). Each entry of `series` names a
device, a parameter and, when it is not the usual, the values that count as `running`; the
period is `period` (`today`, `7d`, `month`) or `from` and `to`. For each it answers:

- `state`: `running`, `stopped` or `unknown`. It is unknown when the latest-value rule calls
  the value stale. `last_reading_at` says when it was last heard.
- `since`, and `since_exact: false` when the beginning is older than the seven days before the
  period that are searched.
- `running_ms`, `stopped_ms` and `unknown_ms` up to `until`, and `running_percent`, which is of
  the known time only.
- `timeline`, in at most a few hundred parts; `sampled` when it is coarser than the readings.

It counts running, reporting and not reporting over all of them. A reading whose device is gone
or in another organization has `available: false` and is unknown. Time before a device moved to
the organization has no data. The runtime reads all of them in one internal request,
`POST /internal/measurements/states`.

## Sites, tags and attributes

Devices are placed in the organization's [hierarchy](hierarchy.md) (**Devices →
Hierarchy**, which replaced Locations; old `/sites` links redirect): sites, areas,
lines, buildings and any other places, with types, presets, points, groups and history
([spec 009](../../specs/009-entity-hierarchy/spec.md),
[ADR-054](../adr/ADR-054-organization-hierarchy.md)). The device form chooses a place
with a searchable picker showing paths (`site_uuid` or `entity_uuid`, or
`PUT devices/{device}/placement`), and the list places, moves or takes out [many devices
at once](hierarchy.md#placing-many-devices); the device list and alerts filter by a place's
coverage; the Data tab offers **Place this parameter**; **History** beside a device's
place shows where it and its separately placed parameters have been. Sites are the
top-level entities of the reserved Site type and hold an IANA time zone and optional
address and coordinates. A device's site is the nearest site at or above where it is
placed, and its reporting time zone is the nearest time zone at or above that place,
else the organization's (Settings → General), else UTC. Daily, monthly and shift totals
use that zone so every viewer sees the same totals; timestamps still display in the
viewer's zone. An archived device keeps its last place. Sites are not an access
boundary.

Devices carry up to 20 tags (unique, case-insensitive) and 30 attributes (keys
start with a lowercase letter; values are text up to 255 characters, numbers or
booleans). The device list filters by site, tag and profile and sorts on the
server (`sort=name|code|last_seen|created`, `-` for descending). Clicking a device
code copies it in full, and the button beside a name copies the name. **Quick edit**
in a row's ⋯ menu changes the name, description and tags without leaving the list.
When someone else saved the device meanwhile, it is refused once: the fields you did not
edit then show their values, and saving again keeps those.

## Thresholds

A device follows the thresholds of its [profile](device-profiles.md)'s readings. In its
Overview, the **Latest measurements** table shows each reading's ranges, the one the
latest value is in, and **This device's own values** where it does not follow the
profile. A person with `Threshold.manage` sets different values for this device from the
reading's row (the gauge button), and returns to the profile's from the same editor with
**Follow the profile**. For them the table also lists the readings that have not reported
yet, so thresholds can be set before the first one arrives; counters have none here.
[Dashboard panels](dashboards.md#thresholds-of-a-reading) that follow a reading use the
same ranges.

## Commands and controls

A parameter is controllable when it has `reports_state` and `accepts_command` and
its mapping has an outbound command metric, whatever its kind (a setpoint collected
from a building is a measurement); a derived parameter never is. Two ways to send:

- **Controls** (device Control tab and dashboard Controls panels) render a control
  from the parameter's type and `display.widget`: switch, choices, slider, number,
  text or colour ([device controls](../dev/design-system.md#device-controls)). A switch,
  a choice and letting go of a slider send at once. What is typed, stepped, moved with
  the keyboard or picked as a colour sends on **Set** or Enter; leaving the field keeps
  the choice and sends nothing. A control shows the reported value, and what it is being
  set to beside it, until the device reports the change.
  `POST devices/{device}/commands/send` prepares and confirms in one audited step.
- **Prepare and confirm** (`POST devices/{device}/commands`, then `/confirm`) shows
  the target before sending.

Rules for both:

- One outstanding request per parameter. Idempotency keys prevent duplicates.
- Confirmation rechecks permission, constraints, applied configuration and a live
  compatible session; dispatch checks session and deadline again. Offline, stale,
  incompatible or unauthorized controls cannot send, and offline commands are not
  queued.
- Confirmation starts a 30-second deadline. Only a later live reading of good quality in
  the same session and configuration that matches the target makes a command
  **observed**. The runtime checks every reading its storage consumer handles for the
  current configuration, including a batch that storage discarded rather than
  kept. A fresh
  matching value reports **already at target** without sending. Broker
  acknowledgement never completes a command.
- Uncertain sends, and commands claimed when the runtime restarts, are **never
  resent**. The API waits ten seconds past the deadline for the runtime's outcome
  before marking delivery uncertain.
- Audit records actor, value, configuration and outcome.

Dashboard previews and edit mode never send commands. Command permission is
separate from dashboard permission.

**A device collected from a building's server** (spec 040,
[ADR-056](../adr/ADR-056-writing-to-a-buildings-server.md)) is controllable where its
data source's point map marks a reading as a
[command point](adapters.md#opc-ua). Preparing, confirming and each automated send are
refused with a reason (`409` with `reason` and `message`) unless writing is on for the
platform ([platform features](platform-settings.md)), the organization and the
connection, the connection has a write sign-in, and the deployed map still marks the
reading as a command; a value outside the map's limits is refused as invalid. The
device's `building_writes` says the same before anything is tried, and the Control tab
shows the reason in place of sending. A refused command is not prepared, asked of the
runtime or published. Otherwise it is a command like any other, [written to the building
by the adapter](adapters.md#delivering-a-command): the server taking the write does not
complete it, the reading that shows the point's state does. When the server or the
adapter refuses, the command fails at once with a `reason` (`not_allowed`,
`out_of_range`, `wrong_type`, `not_writable`, `not_found`, `rate_limited`,
`no_connection`, `refused`) and words the control and the command list show, with the
server's own status name. A device that is not collected from a server is commanded
exactly as before.

A control needs a current reading of the state it changes. A device that reports by
itself must have reported within 30 seconds; a collected point is reported once every
rhythm while it is steady, so its reading counts as current for two rhythms and 30
seconds (`building_writes.state_within_seconds`).

Every command keeps `previous_value`: what the parameter read when the command was
confirmed, where the runtime had a usable reading. The command list shows it under the
value sent, and the activity log records it with the confirmation.

**Three senders, one path.** A command comes from:

- a person in the portal;
- an automation, through the command grants a person approved
  ([automation](automation.md#commands-to-a-building));
- a partner application acting for the person who connected it
  ([integrations](integrations.md#applications-acting-for-a-person),
  [ADR-033](../adr/ADR-033-partner-applications-act-for-a-person.md)).

All three go through [`commands.go`](../../apps/api-go/domain/devices/commands.go), with the same rules, deadline, refusals
and audit. A command an application sent records the application
(`device_commands.integration_application_id`), and the command list reads
"A. Person through Twin Studio". Each status after confirmation is also a
`command.status.v1` event for applications granted the device.

### Overrides

An **override point** is a command point whose map names the value that means
automatic (a blind group's mode, with 0 for Auto). A command that sets it to anything
else takes the equipment out of its own automatic control, and the platform keeps
track of that until it is put back (spec 040, FR-018 to FR-021;
[`overrides.go`](../../apps/api-go/domain/devices/overrides.go)).

- **Opened and closed by what the building reports.** An override exists once a command
  to an override point is *observed* off its automatic value, and ends when one is
  observed on it. A command that was sent and never observed overrides nothing. A later
  command off automatic is the same override, with the newest command's value, person
  and duration.
- **A duration is offered.** The control offers one hour, four hours, until the next
  morning (06:00 where the device is, by its place's time zone) and until released,
  with the organization's default chosen first (four hours until changed, on the
  Overrides page, with `Device.manage`). The API takes it on the command as
  `override: {"duration": ...}`, or `{"release_at": ...}` for a time of the caller's
  own within 31 days; without it the default applies. A command that overrides
  nothing takes no duration (`422`).
- **Released by the platform when the duration ends.** `overrides:release` is started
  every minute, releases what is due and stays for 55 seconds, sending each release that
  falls due meanwhile within the second. One due in the minute's last seconds waits for
  the next run, a few seconds later; none is sent early. It sends the automatic value as
  a command of its own, once: it is the person's command (`created_by`), marked
  `origin: override_release`, and the command list shows it as the platform's, for that
  person. A point already back on automatic closes the override without a write.
- **A release that fails is not retried.** When the release is refused (writing turned
  off, the connection down), fails, times out or stays uncertain, the override stays
  listed as **Not released** with the reason, and an alert of kind
  `override_unreleased` is raised on the device and sent to the bell of everyone who
  holds `Device.command` in the organization. Nothing tries again until a person
  releases it; the alert clears when the override ends or is changed.
- **Releasing** sends the automatic value as the person's own command
  (`POST devices/{d}/overrides/release`, or the automatic value through the control).
  Their own override needs `Device.command`; one somebody else made also needs
  `Device.release-override`, and is refused with `reason: not_your_override`
  otherwise.
- **Made at the building.** A point that reads off its automatic value with no override
  of the platform's is listed as overridden at the building, with no person and no
  start, only when it was last read. A value its server called uncertain is not, even once
  it is stale. The platform never releases it on its own; anyone who may command the
  device may. An override of the platform's whose point reads
  automatic again, with no release of the platform's on its way, was put back at the
  building and is closed as such when the list is next read.
- **Made by an automation.** An automation's command to an override point lasts as
  its grant says (`override_duration`, chosen at the review; see
  [automation](automation.md#commands-to-a-building)). Its override belongs to the
  person who approved the grant, is listed with the automation (`automation` on the
  row), and is released like any other. An automation that sends the automatic value
  to somebody else's override needs its approver to hold `Device.release-override`.

The device's Control tab shows the duration picker on an override point, and for an
overridden one who did it, since when and until when, with **Release to automatic**.
While what is overridden cannot be read, the controls of a device with an override
point send nothing: an overridden point would look like one that is not.
**Overrides** (under Fleet, where device adapters are on) lists everything out of
automatic in the organization and what ended, with Release on each row.
`override.started`, `override.changed`, `override.release_sent`,
`override.release_failed`, `override.release_asked` and `override.ended` are in the
activity log.

An override belongs to the device it was made on: moving the device to another
organization does not carry it.

## Telemetry viewer

**Tools → Telemetry viewer** captures raw traffic from one gateway (optionally one
device) for 1, 5 or 10 minutes. It needs device view and manage permissions
because captures can include unassigned sources.

- **Live stream**: decoded Sparkplug metrics and original bytes per packet, with
  filters and pause.
- **Processing stages**: received values, mappings, conversion output, validation,
  derived readings and persistence result for the same sample.
- **AI troubleshoot**: sends one selected sample's decoded values and processing
  evidence (never wire bytes) to the assistant, which answers beside the page. It
  changes nothing: configuration, saving and activation stay manual.
- **Suspension**: a user with activation permission can stop one device's new
  packets reaching production storage during a capture. Suspended samples are not
  replayed; expiry, resume, stop or a runtime restart releases it. After a restart the
  capture is gone and the runtime says so when it is next read.

Captures are runtime memory only: 32 sessions globally, 4 per organization, 200
messages per session, 64 KiB per sample, at most 10 minutes. Export JSON to keep a
snapshot. A clustered runtime would need capture routing.

## Retention

Retention resolves the organization override, else its billing account's retention
(the plan's `retention_days` or an account override,
[billing](billing.md#retention)), else the saved platform default, else **400 days**
([`EffectiveRetentionOf`](../../apps/api-go/domain/administration/retentionfor.go), `source` `organization`, `billing_account`,
`platform` or `default`). Platform administrators with
`PlatformAdministration.manage-retention` change the override and the platform default
in admin (**Settings → Retention**); reductions there require confirmation of the
deletion cutoff and apply at the next cleanup. The page's organization picker lists
only each organization's name, through a route of its own, so `manage-retention`
needs no `manage-organizations` to choose one. A billing change that shortens
retention instead waits 30 days: until then cleanup keeps the previous period, and
**Settings → Retention** shows the pending reduction ("7 days from 8 Dec 2026"). A
confirmed shorter override set there during that wait ends it, and applies at the next
cleanup too. Cleanup runs at startup and every 24 hours per organization
by receipt time, in bounded batches that work on compressed chunks, and reports
pending or failed passes in admin. Configuration, command audit and latest state
are not part of history cleanup. Increasing retention cannot restore deleted data.

## API

Organization routes are under `/api/v1/organizations/{organization}`
([`routes/api.go`](../../apps/api-go/routes/api.go)):

| Resource | Operations |
| --- | --- |
| `devices` | List (filters, `sort`; rows carry `offline_alert`), register, read, edit, archive |
| `device-readings?devices[]=…` | For 1–100 devices: the one `reading` that stands for each, and the `alert` that made it so. It is what the most severe active automation alert watches (not one of an automation that is muted now, or of an execution that has stopped, which nothing clears), or else the first reading in the order of its profile that the device has reported; a location, a list, bytes and a moment are passed over, and a reading that never had a valid value comes last. Null means it never reported, unless `meta.readings_available` is false: then the runtime did not answer. A list asks for this after its rows ([why this reading](../../specs/056-phone-app/research.md#r7-the-main-reading)) |
| `devices/{d}/connectivity`, `device-profiles/{p}/connectivity` | Read and save the [offline settings](#offline-settings), with the runtime's monitoring state or the profile's reporting check |
| `device-onboardings`, `devices/{d}/onboarding`, `.../connection-kit` | Guided setup (including a gateway's own source), provisioning, kit download |
| `devices/{d}/connection-settings`, `devices/{d}/firmware-kit`, `gateways/{g}/connection-settings`, `gateways/{g}/firmware-kit` | Firmware settings and full kits (spec 027) |
| `devices/{d}/configuration`, `mapping-suggestions`, `validate` | Draft, suggestions, validation |
| `devices/{d}/activate`, `deactivate`, `lifecycle`, `operations/{op}` | Acknowledged configuration and lifecycle operations |
| `devices/{d}/measurements/latest`, `history`, `records`, `state-history`, `increase` | Latest values, aggregated and raw history, state timelines, counter consumption |
| `measurements/comparison` | [Comparing readings](#comparing-readings) |
| `measurements/groups` | [Figures for groups](#figures-for-groups) |
| `measurements/states` | [States of many readings](#states-of-many-readings) |
| `devices/{d}/commands`, `commands/send`, `commands/{c}/confirm`, `cancel` | Command log and sending |
| `overrides` (`state=open\|ended`), `devices/{d}/overrides`, `devices/{d}/overrides/release`, `settings/override-duration` | [Overrides](#overrides): what is out of automatic, releasing, the duration offered first |
| `sparkplug-connections`, `gateways` (`kind=gateway\|adapter`), `discovery-candidates` | Sources and discovery review |
| `gateways/{g}/bulk-onboardings`, `bulk-onboardings/{run}`, `.../retry` | Bulk onboarding runs |
| `sites`, `settings/timezone` | Sites (deprecated: the hierarchy's Site entities) and organization time zone |
| `entity-types`, `entity-presets`, `entities`, `devices/{device}/placement(s)`, `entities/{entity}/devices` | The entity hierarchy and where devices are (spec 009) |
| `telemetry-captures` | Telemetry viewer |
| `runtime-status` | Runtime and automation readiness for the portal |
| `device-move-targets`, `device-moves/preview`, `device-moves`, `device-moves/{move}` | [Moving devices](#moving-devices): targets, review, confirm, progress ([contract](../../specs/031-move-devices-within-account/contracts/platform-api.md)) |
| `devices/{d}/link/history` | Stop sharing the readings from before a move ([history across a move](#measurements-and-history-across-a-move)) |

Admin, all with `PlatformAdministration.manage-retention`:
`GET/PUT /api/v1/admin/settings/telemetry-retention`,
`/api/v1/admin/organizations/{organization}/settings/telemetry-retention`, and
`GET /api/v1/admin/settings/telemetry-retention/organizations` (the picker: uuid and
name, `search` by name or slug, `page`, `per_page`).

## Permissions

| Permission | Allows | Built-in roles |
| --- | --- | --- |
| `Device.view` | Read devices, measurements, sources | Admin, Moderator, Member |
| `Device.manage` | Register, edit, map, validate | Admin |
| `Device.manage-connections` | Broker connections, gateways, connection kits, firmware settings and kits | Admin |
| `Device.activate` | Activate, deactivate, roll back, suspend during capture; bulk onboarding also needs `Device.manage` | Admin |
| `Device.command` | Send commands | Admin |
| `Device.move` | Move devices to another organization of the billing account; needed in both | Admin |
| `Adapter.write-access` | Give a connection to a building's server its write sign-in, and turn its writing on or off (spec 040) | Admin |
| `Device.release-override` | Release an [override](#overrides) somebody else made (spec 040) | Admin |
| `Threshold.manage` | Set and remove the [thresholds](../../specs/048-parameter-thresholds/spec.md) of a profile's readings and of one device; given to whoever held `Device.manage` (spec 048) | Admin |

`Device.command`, `Adapter.write-access` and `Device.release-override` are listed
under **Control** on the role page. No built-in role but the organization
administrator holds any of them; a custom role can be given each separately.

Knowing another organization's UUID never bypasses these checks.

## Failure behaviour

- **Runtime restart**: durable configuration and latest state load before
  subscribing; control needs a fresh compatible birth; claimed commands become
  uncertain without replay. Open offline episodes stay open, and every device's
  silence restarts at the runtime's start.
- **Broker interruption**: presence becomes unavailable and controls block; TLS
  reconnect, Host STATE and rebirth restore the session. No offline alert opens or
  clears for it; silence restarts when the connection is restored.
- **Adapter restart or redeploy**: the adapter's devices show unknown, not offline,
  and the time it was down is left out of their silence
  ([offline alerts](alerts.md#interruptions)).
- **Edge node out of step** (sequence gap, unknown alias or metric, datatype
  change, data before a birth): only that edge node and its devices, or only the
  one device that sent data before its DBIRTH, become unknown until a rebirth.
  Other gateways and devices on the same broker connection keep their presence.
- **NATS interruption**: readiness fails; outboxes and durable consumers resume
  without duplicate storage or dispatch. JetStream keeps seven days within byte
  limits; exhausted capacity needs an operator ([monitoring](../ops/monitoring.md)).
- **Database interruption**: bounded timeouts surface the failure; recovery
  restores durable state and retries cleanup.
- **Provisioning failure**: fix broker reachability, then reapply connection or
  gateway access.

Simulator interoperability is tested; formal Sparkplug conformance and real
hardware behaviour are not ([simulators](../dev/simulators-and-fixtures.md)).
