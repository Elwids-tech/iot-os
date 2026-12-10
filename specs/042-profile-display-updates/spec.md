# Feature Specification: Display Updates for Published Device Profiles

**Feature Branch**: `spec/042-profile-display-updates`

**Created**: 2026-12-09

**Status**: Draft. Awaiting the owner's answers to the [open questions](#open-questions);
no plan or tasks yet.

**Input**: Owner request, after rehearsing a demo: "you should also have the option to
update the existing device profile without always having to publish but should ask for
confirmation if you really want to update and it should show the count of devices that
are going to be affected with an option to open the list of devices on a new browser tab
(with a filter) so we can see the affected devices."

## Context

A device profile drafted by the assistant was published without display hints (a slider
range, a colour picker), so every device on it showed plain text boxes on its Control
tab. Fixing that today takes: edit the profile, publish a new version, then open each
device's Configuration tab, choose the new version and activate it. For a change that
alters nothing a device stores or does, that is one runtime round trip per device.

### What the code does today

- **A device does not read display hints from the profile.** Activation writes an
  immutable configuration snapshot that embeds the whole profile definition as
  `profile_canonical_json`, next to its SHA-256 `profile_hash`
  ([`DeviceConfigurationService::compile`](../../apps/api/app/Domain/Devices/Services/DeviceConfigurationService.php)).
  The runtime recomputes that hash and refuses a mismatch
  ([`profile.go`](../../services/runtime/internal/devices/profile.go)), and the
  configuration row refuses any update
  ([`DeviceConfiguration`](../../apps/api/app/Domain/Devices/Models/DeviceConfiguration.php)).
- **Every reader takes labels and hints from that snapshot**: the portal
  (`appliedProfile` in [`packages/api-client`](../../packages/api-client/src/devices.ts),
  used by the Control tab, measurements and the dashboard editor), dashboards
  ([`DashboardDefinition`](../../apps/api/app/Domain/Dashboards/Services/DashboardDefinition.php),
  `PanelSuggestions`), the Overrides page
  ([`Overrides`](../../apps/api/app/Domain/Devices/Services/Overrides.php)), state and
  colour history ([`DeviceReadings`](../../apps/api/app/Domain/Devices/Services/DeviceReadings.php))
  and the integration API's `decimals`. None reads the profile's live rows.
- **So there are three copies to keep honest**: the profile's editable rows, the
  revision's hashed definition, and each device's hashed snapshot (with a fourth in the
  runtime).
- **Moving a device to another revision is a full activation.** It needs a runtime
  acknowledgement, a device that announces its own births must be online, outstanding
  commands and a pending deployment block it, and the device gets a new applied
  configuration and applied generation. Every automation and geofence bound to the
  device then suspends with `binding_changed` until someone binds it again
  ([automation](../../docs/features/automation.md#when-a-binding-no-longer-holds),
  [ADR-027](../../docs/adr/ADR-027-adapter-fed-activation-and-applied-generation.md)).
- **Groups and descriptions never reach a device.** The compiled definition carries
  neither ([`ProfileDefinitionCompiler`](../../apps/api/app/Domain/DeviceProfiles/Services/ProfileDefinitionCompiler.php)),
  so there is nothing to update for them.
- **The Devices list already filters by profile**: `?profile=<uuid>` in the portal,
  `profile_uuid` in the API, matching a device's applied configuration or, while it is
  inactive, its last applied one
  ([`DeviceDirectory`](../../apps/api/app/Domain/Devices/Services/DeviceDirectory.php)).
  It has no filter for a profile version.

### Designs considered

| | A. Rewrite the published version in place | B. Publish, then move the devices in one confirmed step | C. Keep display outside the hash (recommended) |
| --- | --- | --- | --- |
| What happens | The revision's definition and hash are replaced, and with them every device snapshot and the runtime's copy | A new version is published and each device on the profile is activated on it | A profile keeps a separate, versioned record of labels and display hints for its published parameters; screens lay it over the pinned definition |
| Immutability | Broken three times: revision, device snapshots, runtime copy. History and rollback would show a definition the device never ran | Kept | Definitions, hashes, snapshots and the runtime are untouched. What a version *looks like* can change afterwards, which needs an ADR |
| Devices | Each one needs a runtime round trip to accept the new hash | Each one is activated: must be reachable, no outstanding commands, no pending deployment; some will fail and need a retry list | Not touched. Nothing to fail, works for offline devices |
| Automations and geofences | Keep running only if the runtime swap is invisible, which is new runtime behaviour | **Suspended** on every device moved, until each is bound again | Keep running |
| Effort | Largest, and in the data plane | Large: a bulk run with progress, partial failure and retry | Smallest: one record, one confirmed action, the readers listed above |
| What it can carry | Anything, unsafely | Any change a version can carry | Only what changes no stored value and no behaviour |

**Recommendation: C.** The owner's wish as worded, "update the existing profile", is
design A, and A cannot be done without giving up the hash that lets a device's history
and rollback be trusted. B keeps every rule but suspends automations and needs every
device reachable, which is a poor trade for a colour picker. C gives the same result on
screen in one step, and the rule it bends is narrow enough to write down:
[ADR-058](../../docs/adr/ADR-058-profile-display-updates.md) (draft, in this pull
request).

B stays worth having for changes that do need a version (a new parameter, a
conversion). It is a different feature with its own risks and is listed under
[out of scope](#out-of-scope).

## User Scenarios & Testing

### User Story 1 - Fix how a published profile's devices look, in one step (Priority: P1)

A person who may publish profiles opens a published profile, changes a parameter's
label or display settings, and chooses **Update devices** instead of **Publish**. A
confirmation states what will change and how many devices will show it. On confirming,
every device on the profile shows the new label and control at its next page load. No
version is published and no device is reconfigured.

**Why this priority**: it is the request, and it is the whole value of the feature.

**Independent Test**: publish a profile with a writable number parameter and no hints;
activate two devices on it, one of them bound to a running automation. Set a range and
`display.widget` on the parameter, update devices, and see a slider on both Control
tabs, the same profile version and applied configuration on both devices, and the
automation still running.

**Acceptance Scenarios**:

1. **Given** a published profile whose pending changes are only labels or display
   settings of published parameters, **When** its editor opens the profile, **Then**
   **Update devices** is offered next to **Publish**.
2. **Given** the confirmation is open, **Then** it lists each change as parameter,
   setting, before and after, states the number of devices that will show it, and
   states that no version is published and no device is reconfigured.
3. **Given** the person confirms, **Then** devices on the profile show the new labels
   and controls on the Control tab, measurements, dashboards and the Overrides page
   without any device activation, and the profile shows no unpublished changes.
4. **Given** a device on the profile is offline, has an outstanding command, a pending
   deployment or a saved draft configuration, **Then** it shows the update like any
   other and none of those states change.
5. **Given** an automation or geofence is bound to a device on the profile, **Then** it
   keeps running through the update.
6. **Given** the profile changed since the confirmation was opened, **When** the person
   confirms, **Then** the update is refused with the usual conflict message and nothing
   changes.

### User Story 2 - See which devices are affected (Priority: P1)

The confirmation's device count is a link. It opens the Devices list in a new browser
tab, filtered to the devices that will show the update, so the person can check them
before confirming.

**Why this priority**: the owner asked for it by name, and it is what makes a one-click
change to many devices safe to confirm.

**Independent Test**: with 3 devices on the profile and 2 on another, the confirmation
says 3; the link opens a new tab listing exactly those 3, and the filter shows as an
active filter that can be cleared.

**Acceptance Scenarios**:

1. **Given** the confirmation, **Then** the count equals the total of the Devices list
   the link opens, and both leave archived devices out.
2. **Given** no device is on the profile, **Then** the confirmation says so, and the
   update can still be made so that devices activated later on the published version
   show it.
3. **Given** devices on more than one version of the profile, **Then** the confirmation
   breaks the count down by version, each with its own link.
4. **Given** a person who cannot view devices, **Then** the count shows without a link.

### User Story 3 - Changes that need a version are left for Publish (Priority: P2)

A draft often mixes display fixes with real changes. **Update devices** carries the
display part and leaves the rest pending, saying which changes were left and why.

**Why this priority**: without it the feature only works on a clean draft, and people
will not know why the button is missing.

**Independent Test**: on a published profile, change one label and add one parameter.
The confirmation lists the label under "will update" and the new parameter under "needs
a new version"; after confirming, the label shows on devices and the profile still has
the new parameter as an unpublished change.

**Acceptance Scenarios**:

1. **Given** pending changes of both kinds, **Then** the confirmation lists them in two
   groups, and confirming applies only the first.
2. **Given** pending changes that all need a version, **Then** **Update devices** is
   unavailable with a short reason, and **Publish** works as today.
3. **Given** a display update was made and a version is published later, **Then** the
   new version's own definition holds the same labels and hints.

### Edge Cases

- **A parameter an older version lacks.** A device on a version without the parameter
  shows no change for it; the device still counts as on the profile.
- **A display edit made invalid by the parameter's type** (state labels on a float, a
  range that ends below its start) is refused by the validation publishing already
  runs.
- **Colour.** `display.widget: color` can be updated; the parameter's `format`
  (`hex_color`) is checked when a command is sent, so it stays a versioned change.
  State and colour history must follow the updated widget.
- **Two people update at once.** The second is refused by the profile's
  `draft_revision`, as any draft save is.
- **The count moves between opening and confirming** (a device is activated meanwhile).
  The update is not refused; the activity log records the count at the time it applied.
- **An archived profile** cannot be updated, as it cannot be edited.
- **Profile copies made by a device move** ([spec 031](../031-move-devices-within-account/spec.md))
  are separate profiles in another organization and are not touched.
- **Undo.** There is no rollback button: the person edits the setting back and updates
  again. The log keeps both.
- **Text already sent** (an alert message, an exported report) keeps the label it was
  sent with.

## Requirements

### Functional Requirements

**What can be updated without a version**

- **FR-001**: A display update MUST be limited to published parameters' `label` and
  display settings (`display_config`: `widget`, `min`, `max`, `step`, `precision`,
  `states`, `options`, `aggregation`, `visualization`).
- **FR-002**: A display update MUST NOT carry a parameter's key, kind, data type, unit,
  `format`, capabilities (`reports_state`, `accepts_command`), validation, reporting or
  staleness settings, counter settings, incoming conversion, a calculation, an alarm
  template, a new parameter or a deleted one. Those reach devices only through a
  published version and an activation, as today.
- **FR-003**: The server MUST decide which pending changes are eligible; the portal
  only shows the answer.

**The update**

- **FR-004**: A person with `DeviceProfile.publish` MUST be able to apply the eligible
  pending changes of a published profile in one confirmed action that publishes no
  version, changes no revision's definition or hash, changes no device configuration,
  draft or generation, and sends nothing to the runtime.
- **FR-005**: The update MUST be stored as a versioned, append-only record on the
  profile, so what devices showed at any time can be reconstructed.
- **FR-006**: The update MUST apply to every version of the profile published up to
  that moment. A version published later shows its own definition, which already holds
  the same settings.
- **FR-007**: Everything that shows a parameter of a configured device MUST show the
  updated label and hints: the device's Control and measurement views, dashboards and
  panel suggestions, the Overrides page, automation steps that show state labels, state
  and colour history, the integration API's display fields and the agent tools.
- **FR-008**: After an update that covered every pending change, the profile MUST show
  no unpublished changes; otherwise the remaining changes stay pending.
- **FR-009**: The update MUST be refused on a stale `draft_revision` (409), on an
  archived profile, when the pending changes fail the profile's validation, and when no
  pending change is eligible.
- **FR-010**: The assistant MUST NOT apply a display update; it may propose the edits
  as it does today (constitution, principle V).

**The confirmation**

- **FR-011**: Before applying, the portal MUST show a confirmation that lists each
  change (parameter, setting, before, after), lists the pending changes left for a new
  version with the reason, and states that no version is published and no device is
  reconfigured.
- **FR-012**: The confirmation MUST show the number of affected devices: devices that
  are not archived whose applied configuration, or last applied one while inactive, is
  on a version of the profile. It MUST break the number down by version when there is
  more than one.
- **FR-013**: The count MUST link to the Devices list, opened in a new browser tab and
  filtered to those devices, for people who can view devices. The count and the list's
  total MUST come from the same filter.
- **FR-014**: The Devices list MUST gain a filter by profile version (API
  `profile_revision` with `profile_uuid`; portal `?profile=<uuid>&revision=<n>`), shown
  as an active filter. The existing profile filter is unchanged.

**The record**

- **FR-015**: The activity log MUST record each update on the profile as
  `device_profile.display_updated` with the actor, the update's number, the profile
  version it reached up to, each change with its before and after values, and the
  affected device count in total and by version. No entry is written per device.
- **FR-016**: The profile page MUST show that a display update was made after the last
  publication, with when and by whom.

### Key Entities

- **Display update**: one confirmed set of label and display settings for a profile's
  published parameters, numbered per profile, with who made it, when, and the profile
  version it reaches up to. Never edited or deleted.
- **Device profile revision**: unchanged. Its definition and hash stay as published.
- **Device configuration**: unchanged.

### Contract changes (to be fixed in the plan)

All in `contracts/openapi`, with `packages/api-client` in the same pull request:

- A read on the profile that returns the eligible changes, the changes left for a
  version, and the affected device counts; and a write that applies the update, taking
  `draft_revision`.
- Where a device's configuration is returned, the labels and hints in force, as a field
  beside `profile_canonical_json`. That string and `profile_hash` stay byte for byte
  what was activated.
- `profile_revision` on the devices list.
- No new permission, no change to `device-profile.v2` or `device-configuration.v2`, and
  nothing new between Laravel and the runtime.

The Go build of the API ([spec 041](../041-laravel-go-api/spec.md)) answers these as
not ported until it catches up; PHP stays the source of truth.

## Success Criteria

- **SC-001**: A missing display hint on a published profile is fixed on all its devices
  in under a minute and without opening a device, against one activation per device
  today.
- **SC-002**: After a display update, no device's applied configuration, applied
  generation or profile version has changed, and no automation or geofence was
  suspended by it.
- **SC-003**: The count in the confirmation equals the total of the list its link
  opens, every time.
- **SC-004**: No published revision's definition or hash changes, before or after any
  number of display updates.
- **SC-005**: From the activity log alone, a reviewer can say what a device's control
  looked like on a given day and who changed it.

## Assumptions

- "Without always having to publish" means the owner wants the result on existing
  devices in one step, not specifically that revision rows be rewritten.
- `DeviceProfile.publish` is the right gate: the update changes how devices are shown
  to everyone in the organization, as a publication followed by upgrades would, and it
  changes nothing a device stores or accepts.
- Server-side acceptance of a command is decided by the parameter's type, `format` and
  validation rule, and by a point map's limits
  ([ADR-056](../../docs/adr/ADR-056-writing-to-a-buildings-server.md)), never by a
  display range. A wider slider cannot send a value that was refused before.
- A dashboard panel that stored its own label keeps it; panels that follow the profile
  follow the update.

## Out of scope

- **Publish and upgrade devices in one step** (design B) for changes that need a
  version. Worth its own spec: it needs a bulk run with progress and retries, and an
  answer for the automations it suspends.
- Showing a profile's groups and descriptions on devices. They are not part of a
  published version today.
- Per-device display overrides.
- Changing units, conversions, calculations or anything else in FR-002 without a
  version.

## Open questions

Each has a recommendation; the plan follows it unless the owner says otherwise.

1. **Design C instead of rewriting the version or moving the devices?** Recommended:
   yes, for the reasons in [Designs considered](#designs-considered). Accepting this
   spec proposes [ADR-058](../../docs/adr/ADR-058-profile-display-updates.md).
2. **Which devices does an update reach: every version of the profile, or only the
   latest?** Recommended: every version published so far (FR-006). It matches "the
   devices on this profile", and it makes the existing `?profile=` filter the exact
   affected list. Only the latest would leave older devices with text boxes and need
   the update repeated per version.
3. **Is `DeviceProfile.publish` enough, or should it also need `Device.activate`?**
   Recommended: `DeviceProfile.publish` alone. No device is activated, and asking for
   both would stop a profile author from fixing their own mistake.
4. **Can `display.options` (the choices a whole-number control offers) be updated, or
   only the labels of the choices?** Recommended: labels only for profiles fed by a
   point map, where the choices come from the building's server; the whole list
   elsewhere. Needs a look at spec 040's command points in the plan.
5. **Should the button read "Update devices"?** Alternatives: "Apply to devices",
   "Update display". Recommended: **Update devices**, with the confirmation's title
   "Update how *n* devices show this profile?".
6. **Is a one-step "publish and upgrade devices" still wanted afterwards** for changes
   that need a version? If yes it becomes the next spec; this one does not depend on it.
