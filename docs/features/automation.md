# Automation

Automations evaluate committed telemetry in the runtime and act on it: raise an
alert, emit an integration event, or send a device command. There are two engines
([ADR-011](../adr/ADR-011-dag-automation-in-go.md)):

- **DAG automation (workflow v2)**: general typed graphs authored in the visual
  editor. Use this for anything new.
- **Geofence rules (workflow v1)**: the fixed geofence chain that **Hierarchy →
  Geofences** creates behind the scenes. Legacy; kept until geofences move to v2.

Alerts, notifications and the event log are in [alerts](alerts.md).

Code: API [`domain/devices`](../../apps/api-go/domain/devices) (`workflow*.go`) and
[`domain/geospatial`](../../apps/api-go/domain/geospatial); runtime
[`internal/dag`](../../services/runtime/internal/dag),
[`internal/rules`](../../services/runtime/internal/rules),
[`internal/location`](../../services/runtime/internal/location),
[`internal/storage`](../../services/runtime/internal/storage); editor
[`packages/workflow-editor`](../../packages/workflow-editor); portal
[`src/automation`](../../apps/portal/src/automation),
[`src/geospatial`](../../apps/portal/src/geospatial). Contracts:
[`contracts/rules`](../../contracts/rules), [`contracts/location`](../../contracts/location).

## DAG automation

### Turning it on

DAG automation is an opt-in preview per organization (`automation_settings.enabled`,
default off). **Build → Automations** offers **Enable automation preview** to users
with `Workflow.activate`. The same settings hold the organization **emergency
stop**, which blocks activation and cancels every pending action (commands, alerts
and events). The stop does not affect geofence rules.

While automations are off, saving, validating, simulating and activating answer 403
("Automations are turned off in this organization."). Reading doesn't need them on:
the directory, an automation, the node catalogue (`GET dag/node-types`) and saved test
scenarios with their runs need only `Workflow.view`. An automation that came along with a device move can sit in an
organization with automations off; its editor shows its nodes, says automations are
off, holds **Save** and **Activate**, and offers **Turn on automations** to members
with `Workflow.activate` (others are told to ask one, on the **Automations** page).

### Authoring

The editor ([`@iot-os/workflow-editor`](../../packages/workflow-editor), React
Flow) shows the node catalogue from the runtime's registry (`GET
workflows/dag/node-types`). Node cards are one header row (icon and the node's
name, or its kind when unnamed) and a summary of the configured value, such as
"Brightness > 80 %" or "RGB LED · alarm on, volume 20 %"; device and parameter
names come from `workflows/dag/resources`. A side with one port has an unlabelled
handle on the card edge; Geofence, Arithmetic, Boolean logic, Correlate inputs and
Branch keep labelled port rows. **Arrange** lays columns out by graph depth from
the measured card sizes and lines each card up with its inputs. Type IDs are under
**Technical details** in the docked settings panel. If the catalogue is
unavailable, existing graphs stay viewable but nodes cannot be added.

Clicking a node opens its settings, with the node's name as the panel title; type
there to rename it. Names are stored with the layout (`layout.labels`, by node ID,
up to 80 characters), so renaming never changes the definition or needs
activation. Settings read in plain words with their unit (labels, choices and order
are in `packages/workflow-editor/src/presentation.ts`; a setting it does not know
falls back to its key). Below them the panel lists what each input takes and where
each output goes, and a name there opens that node. Clicking empty canvas or pressing Escape closes the panel; to edit
another node, click it.

Clicking a connection selects it. Delete or Backspace (the Mac delete key) removes
the selected node or connection while the canvas has focus, never while a field or
menu has it. **Undo** and **Redo** also answer to ⌘Z and ⇧⌘Z, or Ctrl+Z and Ctrl+Shift+Z
(Ctrl+Y); in a text field those keys undo the typing. Without a mouse, press Enter on
an output port and then on an input port to connect them.

The palette's groups fold, and each browser remembers which are closed; a search opens
them all. The editor fills the height of the page.

| Group | Nodes |
| --- | --- |
| Inputs | `source.parameter.v1` (an applied device parameter), `constant.v1` |
| Calculations | `math.v1`, `convert.v1` |
| Conditions | `compare.v1`, `boolean.v1`, `branch.v1`, `hysteresis.v1`, `geofence.v1` |
| Timing & correlation | `window.v1`, `join.v1`, `sustained.v1`, `cooldown.v1` |
| Actions | `action.alert.v1`, `action.event.v1` (integration event), `action.command.v1` (Set device state) |

A unit conversion (`convert.v1`) converts between `C`, `F`, `K`, `Pa`, `kPa`, `bar`, `m`
and `cm`. Its source unit must be the connected parameter's unit, in any spelling the
[unit catalogue](../../contracts/units/v1/units.json) knows: a parameter stored in `°C`
(or `degC`, `℃`) feeds a conversion from `C`. Unit checks on math inputs compare
spellings the same way.

Graph limits: 2–100 nodes, 200 edges, 32 device bindings, at least one action and
at most one alert action ([`compiler.go`](../../services/runtime/internal/dag/compiler.go)).
Validation is side-effect free (`POST workflows/dag/validate`). Layout (positions)
is revisioned separately from the graph, so moving nodes never changes behaviour.

**Set device state** renders the chosen device's applied profile with the same
[controls](../dev/design-system.md#device-controls) as a panel; here a change goes into the
draft and sends nothing. Tick **Set <parameter>** for each value to
change; each ticked setting becomes its own command intent with its own grant.
Settings dispatch independently: not atomic, no ordering guarantee.

### Semantics

- One execution covers the explicitly bound devices; there are no dynamic device
  groups.
- Ports are named and typed. Joining branches from different sources needs a
  `join` node. Unknown, false and skipped stay distinct. Arithmetic has no
  scripting; compound units are rejected.
- `join` and `boolean` take 2–10 inputs, ports `a` to `j`; `c` onwards are optional and
  the editor offers the next free one. A join gives nothing until every connected input
  has a usable value, so one silent device holds back all of them; the execution names
  the inputs it waits for.
- Windows use observed time with UTC epoch alignment: duration 1–86,400 s, slide
  divides duration, at most 100 overlapping windows, lateness 0–3,600 s. Averages
  are arithmetic means of samples. Partial windows after activation are skipped and
  minimum sample counts are mandatory. Closed windows never reopen.
- Freshness is explicit. Invalid, historical, future and pre-activation readings
  never create fresh evidence. Unknown does not clear an active alert.
- A sustained condition restarts its clock only when the condition is known not to
  hold: a false value, or the branch feeding it taking its other side. Unknown input
  (stale, invalid, missing) holds the clock and gives an unknown output, so a gap
  between reports neither restarts the duration, completes it, nor clears an alert
  behind it. When a usable reading returns and still holds, the time in the gap
  counts ([ADR-051](../adr/ADR-051-sustained-condition-holds-through-unknown.md)).
  A branch with no usable input passes the reason on; "branch skipped" means only
  the side not taken.
- A binding's freshness (`fresh_seconds`, 1–86,400) counts from when the reading was
  **observed**, not when it arrived. A reading older than its freshness when it arrives
  is accepted but is already unknown (`stale`), so it can never trigger anything.
  Devices fed by a polling adapter report the vendor's observed time, up to one poll
  interval (plus the vendor's delay) before the reading reaches the runtime. When you
  pick a parameter, the editor sets freshness to the longest of 2 minutes, the
  parameter's `reporting.stale_after_seconds` and twice the device's poll interval.
  It warns when a polled device's freshness is shorter than two intervals.
- The assistant sizes its bindings from the device as well. Its device tools return a
  `suggested_fresh_seconds` for each parameter: the longest of 2 minutes, the
  parameter's `reporting.stale_after_seconds`, and twice each of the device's poll
  interval, its learned reporting interval
  ([offline alerts](alerts.md#offline-after)) and the delay between its newest
  reading's observed time and its arrival, at most 24 hours. The last two cover a
  device that sends late or in batches without a polling adapter; a delay over an
  hour is a kept or replayed reading and is left out. The assistant uses
  that value or a longer one, and says so when it is over 2 minutes. When nothing
  is known about the device itself (`fresh_seconds_basis` is `profile` or `unknown`
  rather than `device`: a new device, one still learning, or a runtime that cannot
  say), it uses the longer of 2 minutes and the profile's time and asks you to check
  the binding's freshness against how often the device really reports.
- Freshness is not a device's *Offline after*
  ([offline alerts](alerts.md#offline-after)). Freshness says how old a reading may be
  when an automation uses it, counted from its observed time; *Offline after* says how
  long a device may be silent before it is offline, counted from receipt. They are
  separate settings with separate clocks, and the editor's freshness default never
  reads *Offline after*. A device that goes silent makes its bindings stale, which only
  makes them unknown, so no automation alert opens or clears because of it; its
  offline alert opens on its own. Use an automation only for what offline alerts do not
  cover, such as one parameter going quiet while the device keeps reporting (spec 014's
  *No data*, not built yet).
- State, timer deadlines and intent identities commit in the same transaction as
  the consumer checkpoint, before the broker acknowledgement. A restart resumes
  from the database.
- Bounds: 10,000 buffered samples per source (exceeding it suspends the execution
  visibly), 1,000 steps per trace, 1,000 evaluations kept per workflow, a 256-plan
  compile cache.

### Testing before activation

- **Simulate** runs the exact saved revision against synthetic steps and a
  synthetic clock; nothing live happens.
- **Saved test scenarios** (Simulation tab) are named, timed steps with
  expectations. Each starts at 0 s on a deterministic clock (2030-01-01 UTC); a
  step advances time or sends one complete message from one bound device. Every
  action node expects zero requests unless you say otherwise; output checks name a
  node and port and a value or unknown. Limits: 50 scenarios per workflow, 100
  steps over seven simulated days, the latest 20 runs kept. Runs record the
  workflow and scenario revisions they tested.

### Activation and grants

`POST workflows/{workflow}/deployments` takes an operation UUID, target state
(`active` or `inactive`), draft revision and expected generation. A 202 means
pending; the runtime acknowledges asynchronously. Retries must reuse the complete
original request.

A refused activation leaves the earlier execution running: the runtime stops it only
when the new one starts. The API then makes that deployment the desired one again, so
its alerts, events and commands keep acting, the automation reads **applied** (or
**suspended**), and the editor shows why the activation was refused. With nothing
running before, the automation reads **failed** and runs nothing. Intents still
`accepted` when the activation was requested were cancelled then and are not retried.

Activation needs **one command grant per command setting**: node, binding, exact
value, cooldown, maximum per minute and an optional expiry (`expires_at`, under one
year; `null` for none). Grants approve exact values, not ranges, and need
`Device.command`, which is checked again before every send, so a grant without an
expiry lasts until the deployment is replaced or disabled or its approver loses that
permission. Deployments and grants are immutable.

#### Commands to a building

A device collected from a building's server ([command points](adapters.md#opc-ua))
is commanded through the same grants, with three additions (spec 040 FR-033 to
FR-035):

- **Limits at the review.** A grant's value must be inside the point map's limits or
  states, or activation is refused with a 422 naming the device and the setting. The
  value is checked again at every send, with the writing switches.
- **Overrides.** A setting that takes equipment out of automatic (an
  [override point](devices.md#overrides)) carries `override_duration` in its grant,
  one of `one_hour`, `four_hours`, `next_morning` or `until_released`; the review
  offers the organization's default first. A duration on any other setting is
  refused. The editor says when a setting takes equipment out of automatic, and when
  a step sets another point of a device that has an override point it offers to set
  that point too, as a command of its own with its own grant.
- **Why commands stopped.** When writing is turned off (for the platform, the
  organization or the connection, or the connection has no write sign-in), or the
  approver no longer holds `Device.command` or `Workflow.activate`, the action fails
  with the reason and the automation keeps it as `commands_held` (`reason`,
  `message`, `at`), shown at the top of the editor. Nothing is sent meanwhile. It
  clears at the next command sent, so turning writing back on resumes the commands;
  an approver who lost the permission needs somebody who holds it to activate again.

In the editor, **Activate** saves pending edits and opens the review. Once an
automation runs, **Save and apply** saves and applies in one step; the review opens
only when the automation sends device commands, and **Save draft** keeps edits
without applying them. Command authorization has no expiry unless the reviewer turns
on **Limit command authorization** and sets the days and rate.

### When a binding no longer holds

The runtime checks every binding when it activates an automation and again on each
evaluation. A failed check refuses the activation, or suspends the running execution
(`workflow.suspended.v1`), with one of these reasons:

| Reason | Meaning | Fix |
| --- | --- | --- |
| `binding_changed: <role>` | The bound device was reconfigured or reactivated, so the binding's configuration or applied generation is no longer the applied one. A refused device activation changes neither | Pick the device again in the bindings and activate |
| `device_review_required: <role>` | The binding holds, but the device's source announced a birth that does not match its approved configuration ([devices](devices.md#configuration-and-activation)) | Review clears when the source announces the approved metrics again, or after the device's configuration is reviewed and activated; then activate the automation |
| `unmapped or incompatible binding: <role>` | The parameter is no longer mapped, or its type or unit changed | Update the binding and activate |

These are the binding reasons. Any other error while evaluating, such as a source
exceeding its sample buffer, also suspends the execution, and the runtime stores the
error's text as the reason
([`storage/dag.go`](../../services/runtime/internal/storage/dag.go)).

The automation list and editor name the device that needs review. The API records a
suspension's `stopped_reason` as `binding_changed` for the other binding reasons,
`device_review_required`, or `evaluation_failed` for any other error. A
suspended execution does not resume when its device's review clears; activate it
again ([ADR-025](../adr/ADR-025-review-follows-current-birth.md)).

A binding names the device's applied configuration and the `applied_generation` it
came with, which `GET workflows/dag/resources` returns as `generation`. A device
configuration that the runtime refuses, for example because its source was offline,
leaves both unchanged. Automations bound to the device keep running, and they can
still be activated while the device's last request shows as failed. Only a pending
device request blocks activation
([ADR-027](../adr/ADR-027-adapter-fed-activation-and-applied-generation.md)).

### Moved devices

When a bound device moves to another organization of the billing account
([moving devices](devices.md#dashboards-and-automations-in-a-move)), its automations
either come along or stay:

- **Moved**: the automation continues in the target on the new device, with a new
  identity, because the runtime ties an automation to one organization. It starts there
  once its devices are active, when it was running, automations are on there, the mover
  can turn automations on there and it sends no device commands; otherwise it arrives
  off and the move's **Done** step lists it. Where automations are off, the move's
  review says so and a mover with `Workflow.activate` there can turn them on as part of
  the move; until someone does, nobody can change or turn it on there. The source's automation is turned off with
  `stopped_reason = moved` and archived as **Moved to *target***, keeping its run
  history; the directory says where it went.
- **Kept**: an automation that still binds the moved device is turned off at cutover
  with a disable deployment whose `stopped_reason` is `device_moved`, and reads
  **suspended**. The editor and directory name the device and where it went, and
  activation answers 409 ("*Device* moved to *target*. Remove it from this automation
  before turning it on.") until a source member removes it from the bindings. An
  automation that was off stays off and refuses activation the same way.

`GET workflows/{w}` carries `moved_devices` (`device_uuid`, `name`,
`organization_name`, `cutover_at`) and, for one archived by a move, `moved_to`; `GET
workflows/dag` rows carry `moved_to`.

### Execution and actions

The **Execution** tab starts with one sentence about now (an alert that is raised, a
duration that is counting and when it is due, a missing reading, or nothing to do),
then a card per deployed step with what it answered and the step that decides the
outcome marked. Below are state bands over the last 6 hours, 24 hours or 7 days
(each switch input, gaps with no fresh reading, each alert), the list of what
changed with unchanged evaluations folded away, and how readings arrive against the
input's freshness. The bands and lists come from `GET {w}/series?hours=`
([`execution-model.ts`](../../apps/portal/src/automation/execution-model.ts)): every
evaluation of the period reduced to each step's status and `out` value, at most
1,000 points, polled every five seconds for the 6 hour view. Selecting a point opens
that evaluation (`GET {w}/timeline/{evaluation}`): its trigger (telemetry or timer),
deployed generation and revision, inputs, outputs and why steps were false, unknown,
suppressed or triggered. Editing a draft never rewrites history. **Explain this execution** opens the assistant on a
stored snapshot of that evaluation ([assistant](assistant.md#automations)).

Actions leave the runtime as `automation.intent.v1` events.
`automation-worker` ([`automationworker.go`](../../apps/api-go/domain/devices/automationworker.go))
re-checks the organization stop, the exact deployment, the deploying user's
`Workflow.activate` and `Device.command`, grants, binding generation, deadlines
and per-target limits, then:

- **Alert**: opens or clears the workflow's alert episode ([alerts](alerts.md)). The
  bell on the node [mutes](alerts.md#muting) its notifications without touching the draft.
  One alert lifecycle per graph; the first binding is the device shown in alert
  and integration views.
- **Event**: journals `automation.triggered.v1` for webhook subscribers.
- **Command**: goes through the normal command pipeline. Just before dispatch the
  runtime re-checks approval with `POST /api/internal/devices/automation-command-check`;
  if the API is unreachable it fails closed.

Command outcomes: accepted, dispatched, observed at target, failed, expired,
uncertain. **Uncertain or timed-out delivery stops further automated commands to
that parameter** until someone reconciles it (`POST
workflows/dag/commands/{command}/reconcile`) with a note and a fresh observation at
the target. Disabling, replacing or stopping cancels pending intents, and so does
requesting an activation until the runtime answers; after the dispatch boundary a
command may already have reached the device.

### Archiving

**Archive…** in the directory's row menu turns an automation off and hides it from
the directory, the organization overview and the workflow pickers. A running
automation gets a disable deployment first; one still being activated is refused
(409) until that finishes. An archived automation opens read-only, with a banner and
**Restore**: its draft, layout and activation get 409. **Restore** brings it back
**off**, so someone chooses when it runs again. The directory says "*n* archived
automations hidden · Show", and the **Archived** filter lists them. Archiving needs
`Workflow.manage` and `Workflow.activate`; restoring needs `Workflow.manage`. Only
DAG automations are archived; geofence workflows follow their geofence (spec 031
FR-037). The organization context includes `capabilities.automation` (`view`,
`manage`, `activate`) so the portal hides what it can't do.

### API

Under `/api/v1/organizations/{organization}/workflows`
([routes](../../apps/api-go/routes/api.go)):

| Endpoint | Purpose | Permission |
| --- | --- | --- |
| `GET dag/node-types`, `GET dag`, `GET {w}`, `GET dag/resources`, `GET dag/health` | Registry, directory (`archived=only\|include`, `meta.archived_count`), read, bindable parameters (`controllable=1` also needs `Device.command`), consumer health | `Workflow.view` |
| `POST dag/validate`, `POST /`, `PUT {w}`, `PUT {w}/layout`, `POST {w}/simulate`, scenario writes and runs | Authoring and testing | `Workflow.manage` |
| `POST {w}/deployments`, `PUT dag/settings`, `POST dag/commands/{c}/reconcile` | Activation, preview and emergency stop, reconciliation | `Workflow.activate` |
| `PUT {w}/alert-mute` | Mute or unmute its alert's notifications | `Workflow.manage` and `Workflow.activate` |
| `POST {w}/archive` | Turn off and hide | `Workflow.manage` and `Workflow.activate` |
| `POST {w}/restore` | Bring back, off | `Workflow.manage` |
| `GET {w}/execution`, `{w}/actions`, `{w}/series`, `{w}/timeline`, `{w}/timeline/{evaluation}` | Runtime state, action outcomes, timeline | `Workflow.view` |

| `GET alert-limits?device[]=…` | Alert limits on up to 100 devices | `Device.view` |

Organization Admin has all three `Workflow.*` permissions; Moderators and Members
have `Workflow.view`.

#### Alert limits

`GET alert-limits` returns, for the asked devices, each value on a device parameter at
which an applied automation raises or clears an alert
([spec 037](../../specs/037-alert-limits-on-charts/spec.md)). It is what a dashboard
uses to draw the limit an automation really alerts at, so it needs `Device.view`, the
same as the alerts list, and no automation permission. Each row names the automation,
the device and parameter, `role` (`raise`, or `clear` for the lower value of a
hysteresis), the `operator` on whose side the alert is raised, the `value` in the
parameter's own unit, the window `aggregate` and `window_seconds` when an average,
minimum or maximum is compared, `held_seconds` when the condition must hold first, and
`combined` when the alert also depends on another condition.

- Rows come from the **applied** deployment only. A draft, an activation the runtime
  has not answered, and a deactivated or archived automation give nothing; a change
  waiting over an applied deployment shows the applied limit. A suspended automation's
  rows have `state: suspended`: it is not checking.
- [`alertlimits.go`](../../apps/api-go/domain/devices/alertlimits.go)
  walks the stored graph from each alert step to its conditions and from each
  condition to the one reading it compares. Nothing is asked of the runtime.
- A limit that cannot be placed exactly on the reading's own value axis is **left
  out**, never approximated: arithmetic before the comparison, two readings compared
  with each other, a count or sum window, a window of a window, a conversion that does
  not start from the parameter's unit or crosses unit families, "not equal", a
  hysteresis on a false branch, a geofence, and any step the walk does not know.
- An alert on a **false branch** is raised on the opposite side, so `gt` is returned
  as `lte`. A limit after a unit conversion is converted back and rounded to 10
  significant digits.
- The cases, and what each returns, are
  [`contracts/rules/v2/alert-limits.fixture.json`](../../contracts/rules/v2/alert-limits.fixture.json).
  The API is tested on every case and the runtime's evaluator is run at and beside
  each probed limit, so the two cannot drift apart unnoticed.
- Devices of another organization and unknown devices give no rows, and the response
  does not say which.

Reference graph: [`contracts/rules/v2/workflow.fixture.json`](../../contracts/rules/v2/workflow.fixture.json).

## Geofences and location

### Location bindings

A **location binding** says which applied configuration parameters are a device's
latitude, longitude (unit `deg`) and optional accuracy (`m`), with freshness
(`max_age_seconds`, 1–86400) and clock-skew limits (`max_future_skew_seconds`, 0–300)
and whether unknown accuracy is allowed (`PUT location-bindings/{device}`). The API
requires both limits; the portal fills in 90 and 5 seconds.
Each save sends the binding's `revision` (0 for a new one); a stale revision gets 409.

In the portal, the device **Overview → Location** card says whether the location is
saved. When the applied profile has parameters whose keys end in latitude and
longitude, **Save location** saves them with the defaults; **Edit**, or **Set up
location** when only the `deg` units suggest coordinates, opens a sheet to choose the
parameters and limits. The sheet refuses coordinates that aren't in `deg` and
accuracy that isn't in `m`, because the runtime would never resolve a fix from them.
The GPS map panel editor lists devices that report coordinates but have no saved
location and sets them up in place. Both need device management.

The runtime resolves one committed event at a time into a **location fix**
([`location.Resolve`](../../services/runtime/internal/location)):

- Both coordinates must come from the same event with equal timestamps and
  provenance, be good quality, in range and in degrees. Values from different
  events are never combined, and there is no fallback to an older event.
- GPS requires `timestamp_source: source`; receipt-time fallbacks, corrected clocks,
  derived and legacy values give an unknown fix.
- Historical fixes can show a point but are never live-eligible.
- Unknown fixes have no point and never imply a safe location.

### Geofences

**Hierarchy → Geofences** draws polygons on a MapLibre map and assigns them to
devices with location bindings. Saving creates one activation batch: for each
assignment, a v1 workflow named "{fence} — {device}" is compiled, saved and
deployed; removed assignments are disabled
([`geofences.go`](../../apps/api-go/domain/geospatial/geofences.go)).
A saved geofence is always reported as saved: an item the runtime rejects, or that
cannot be requested (its device or assignment is gone, or the runtime is
unreachable), is marked failed with a diagnostic, the other items are still
requested, and failed items can be retried, unless a later activation asked the
opposite for that device (409). The request that saves also asks the runtime; a job queued
with the save asks a minute later for what an API that stopped in between left unasked
([`activationjob.go`](../../apps/api-go/domain/geospatial/activationjob.go)). An item, its device's assignment and the
batch settle when the runtime's answer arrives; reading an activation changes neither,
and an answer to an older deployment leaves the current assignment as it is. A
confirmed removal ends the assignment when the last activation also wants the device
off, even if that later request was refused. The
geofence's page lists the items under
**Activation status**, with **Retry activation** in a failed device's ⋯ menu, and its
crossings under **Event history**. The API keeps a rule per device. The editor's
fields set one rule for every device; when an integration has saved different ones, the
page lists each device's rule instead and saving keeps them, until someone chooses
**Use one rule for all**. A device taken off leaves the form at once, though the API lists
its assignment (`removing`) until its rule is off. If that is refused the assignment is
`failed`, as after a refused activation; its `target`, `active` or `inactive`, tells the
two apart. A new geofence keeps one operation UUID until it is
answered: sent again with other content it is made as edited, or answered 409 when an
earlier request had made it, which the page then finds and updates. A change to a saved
geofence whose answer was lost is found the same way, and never overwrites what someone
else saved since. Coordinates and policy values sent as numeric
strings are stored as numbers. Writes need `Device.manage` and
`Device.activate`; reads need `Device.view`. The map's style is a
[platform setting](platform-settings.md#name-links-and-map); without one the map is the
OpenStreetMap raster fallback with attribution. In development `IOT_MAP_STYLE_URL` (Docker)
or `VITE_MAP_STYLE_URL` (Vite) gives its starting value.

Polygon rules (`geofence-rule.v1`): GeoJSON `[longitude, latitude]`, one closed
simple ring of 3–256 vertices, no holes or self-intersections, at least 1 m² and
1 cm edges, at most one degree across, latitudes within ±75°, no dateline or polar
regions. Membership uses a local equirectangular projection; the uncertainty band
is the larger of the configured buffer and reported accuracy, and a point inside
the band is unknown.

Each geofence rule:

- emits **entered / exited** membership transitions, and
- emits **activated / cleared** transitions when the device has been outside for
  the configured duration and sample count (activated) or is seen inside again
  (cleared). Missing, stale or uncertain fixes reset pending evidence and never
  clear an active episode.

Activated/cleared transitions become alert episodes; all four become integration
events (`geofence.entered.v1`, `geofence.exited.v1`,
`geofence.wandering_started.v1`, `geofence.wandering_resolved.v1`)
([events](../reference/events.md#integration-events)). Machine clients can manage
geofences through the integration API ([integrations](integrations.md)). The location map
shows a device's first geofence, or the first with an open alert, so a device wandering
from any of its geofences shows as wandering; a chosen geofence shows that one only.

### Geofence rule execution

Geofence deployments use the same outbox, generation fencing and acknowledgement
as DAGs. Changing the device's applied configuration or applied generation suspends
the rule (`binding_changed`) until it is activated against the new binding; replacing or
disabling freezes it (`superseded`, `disabled`) without inventing a clear. A new
execution starts unknown; episodes are not carried across versions. A geofence rule
whose own definition or state cannot be evaluated is suspended on its own, with the
error as the runtime's stored reason, and the others are still evaluated. A rule the
running build cannot read (an unknown version or a different definition hash, as after
a rollback) suspends nothing: evaluation is retried until a build that reads it runs.

The v1 endpoints (`GET/POST /workflows`, `PUT {w}`, `simulate`, `deployments`,
`transitions`) still check `Device.view`, `Device.manage` and `Device.activate`,
not `Workflow.*`. Hand-authoring v1 graphs is possible only through the API.
`GET /workflows?kind=all` also lists DAG automations, for Settings → Notifications
and the Alerts workflow filter ([alerts](alerts.md#per-workflow-recipients)). Saving or
activating never turns on email; once a saved draft has an alert node, **Alert email** in
the editor header (and a link in the activation review) opens its recipients.

## Shared runtime behaviour

Both engines run in one durable consumer, `workflow-evaluator-v1`, on
`IOT_COMMITTED_TELEMETRY`. Each message's rule state, DAG state, transitions,
intents and the stream checkpoint commit together, then the message is
acknowledged; redelivery after commit is a no-op. Timers are rebuilt from stored
state after a restart; there is no in-memory-only timer.

The checkpoint records the stream's identity, a random ID the runtime keeps in the
stream's metadata, so NATS restarts and limit changes leave it continuous. If the
stream is replaced or retention drops unevaluated readings, the runtime **pauses
automation only** (devices, history and commands keep working), the portal shows
"Automations are paused", and an operator must accept the gap with
`/app/api devices:recover-workflow-checkpoint --reason="..."`
([incident runbook](../ops/incident-runbook.md#workflow-checkpoint-recovery)).
