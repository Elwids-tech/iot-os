# Feature Specification: Migrate Devices to a New Profile Version

**Feature Branch**: `spec/042-profile-display-updates` (named before the design changed)

**Created**: 2026-12-09

**Status**: Draft, deferred (owner, 2026-12-09): to be planned and built after the
Go build of the API becomes the switch ([spec 041](../041-laravel-go-api/spec.md),
[ADR-057](../../docs/adr/ADR-057-laravel-go-api-build.md)), so it is built once, not
in PHP and then ported. The [open questions](#open-questions) wait until then; no plan
or tasks yet. **Planned together with
[spec 043](../043-correct-parameter-units/spec.md)** (owner, 2026-12-19), whose
correction reuses this migration run: see [its plan](../043-correct-parameter-units/plan.md).

**Input**: Owner request, after rehearsing a demo: "you should also have the option to
update the existing device profile without always having to publish but should ask for
confirmation if you really want to update and it should show the count of devices that
are going to be affected with an option to open the list of devices on a new browser tab
(with a filter) so we can see the affected devices." Shown a first draft that kept
display settings outside the published version, the owner chose the simpler model
(2026-12-09): "How about an option [to] migrate the devices of the existing version to
the new version?"

## Context

A device profile drafted by the assistant was published without display hints (a slider
range, a colour picker), so every device on it showed plain text boxes on its Control
tab. Fixing that today takes: edit the profile, publish a new version, then open each
device's Configuration tab, choose the new version and activate it, one device at a
time.

This spec keeps every rule about versions as it is and removes the per-device work:
after publishing, one confirmed action moves the devices on older versions to the new
one.

### What the code does today

- **A device reads everything from its own snapshot.** Activation writes an immutable
  configuration that embeds the whole profile definition (`profile_canonical_json`)
  beside its SHA-256 `profile_hash`
  ([`DeviceConfigurationService::compile`](https://github.com/Elwids-tech/iot-os/blob/278feadefc6026052058094f2f9d3e0cb5a2e84b/apps/api/app/Domain/Devices/Services/DeviceConfigurationService.php)),
  and the runtime refuses a hash that does not match
  ([`profile.go`](../../services/runtime/internal/devices/profile.go)). The Control tab,
  dashboards and the Overrides page read labels and hints from that snapshot. So a
  device shows a profile change only after it is activated on the new version.
- **Moving a device to another version is an ordinary activation**
  ([devices](../../docs/features/devices.md#configuration-and-activation)). It is
  refused while the device has a pending deployment or an outstanding command, or is in
  a move between organizations. The runtime checks it against the source's birth: a
  device that announces its own births must be online; a device fed by an adapter is
  checked against its stored birth
  ([ADR-027](../../docs/adr/ADR-027-adapter-fed-activation-and-applied-generation.md)).
  A refused activation leaves the device on its previous configuration.
- **It breaks one thing today: automations.** An automation or geofence binding names
  the device's applied configuration and applied generation. A successful activation
  changes both, so the runtime suspends every automation and geofence bound to the
  device with `binding_changed`
  ([`rules.go`](../../services/runtime/internal/storage/rules.go),
  [automation](../../docs/features/automation.md#when-a-binding-no-longer-holds)),
  until someone picks the device again and activates. A migration that ignored this
  would stop a fleet's automations in one click.
- **Dashboards are not broken by it.** Panels name the device and the parameter's UUID,
  and a published parameter keeps its UUID, key, kind and data type across versions.
- **Bindings are already rewritten elsewhere.** Moving devices between organizations
  repoints each automation's bindings at the new configuration and generation
  ([`WorkflowRewrite`](https://github.com/Elwids-tech/iot-os/blob/278feadefc6026052058094f2f9d3e0cb5a2e84b/apps/api/app/Domain/Automation/Services/WorkflowRewrite.php),
  [spec 031](../031-move-devices-within-account/spec.md)).
- **There is a pattern for a bulk run**: bulk onboarding works through up to 500 items
  on the queue, with per-item results, a retry for failed ones and a shared rebirth
  throttle ([devices](../../docs/features/devices.md#bulk-onboarding)).
- **The Devices list filters by profile, not by version**: `?profile=<uuid>` in the
  portal, `profile_uuid` in the API
  ([`DeviceDirectory`](https://github.com/Elwids-tech/iot-os/blob/278feadefc6026052058094f2f9d3e0cb5a2e84b/apps/api/app/Domain/Devices/Services/DeviceDirectory.php)).

### Designs considered

| | A. Rewrite the published version in place | B. Migrate devices to the new version (chosen) | C. Keep display outside the version |
| --- | --- | --- | --- |
| Rules | Breaks the immutable hash in three stores | Changes none: every device gets a normal activation | Needs a new ADR: what a version looks like could change after publication |
| Model for people | Simple, unsafe | Simple: a version is a version | A second thing to understand beside versions |
| What it carries | Anything | Any published change | Labels and display hints only |
| Devices | Rewritten behind the runtime's back | Each is activated; unreachable ones fail and are retried | Not touched |
| Automations | Unknown | Suspended unless the migration carries them, which this spec requires | Not touched |

The owner chose B on 2026-12-09. No rule changes, so this spec proposes no ADR, unless
[question 2](#open-questions) is answered in a way that needs one.

## User Scenarios & Testing

### User Story 1 - Move a profile's devices to the new version in one step (Priority: P1)

After publishing a version, the person sees how many devices are still on older
versions and chooses **Move devices to version *N***. A confirmation states what
changes and how many devices are affected. On confirming, the platform activates each
of those devices on the new version with its existing source and mappings, and shows
progress and a result per device.

**Why this priority**: it is the request. Edit, publish, move: three steps for any
number of devices.

**Independent Test**: publish a profile, activate three devices on it. Add a display
range to a writable parameter and publish version 2. Move the devices; all three show
version 2 and a slider on the Control tab, each has a new entry in its configuration
history, and readings continued throughout.

**Acceptance Scenarios**:

1. **Given** a published profile with devices whose applied configuration is on an
   older version, **Then** the profile page says how many, and offers **Move devices
   to version *N*** to a person who may activate devices. The same offer follows a
   successful publication.
2. **Given** the person confirms, **Then** each ready device is activated on the new
   version using the source and mappings of its applied configuration, and becomes
   applied only when the runtime acknowledges it, exactly as a single activation does.
3. **Given** the run is in progress or finished, **Then** the profile page shows how
   many devices moved, were skipped or failed, each with its reason and a link to the
   device.
4. **Given** some devices failed (for example, offline), **Then** **Retry failed**
   tries those again, and devices that moved are not touched.
5. **Given** publishing alone, **Then** no device changes: publishing still never
   upgrades a device.

### User Story 2 - Know what will be affected before confirming (Priority: P1)

The confirmation states what differs between the versions, the number of devices that
will move, and the number that will be skipped with the reasons. The device count is a
link that opens the Devices list in a new browser tab, filtered to those devices.

**Why this priority**: the owner asked for the count and the list by name, and it is
what makes a one-click change to many devices safe.

**Independent Test**: with two devices on version 1, one on version 2 and one on
another profile, publishing version 3 offers to move 3 devices; the link opens a new
tab listing exactly those 3, with the profile and versions shown as active filters.

**Acceptance Scenarios**:

1. **Given** the confirmation, **Then** it shows the changes between each older version
   in use and the new one, the number of devices ready to move, and the number that
   will be skipped, grouped by reason.
2. **Given** the device count, **Then** it links to the Devices list in a new browser
   tab filtered to the same devices, and the list's total equals the count.
3. **Given** automations or geofences are bound to those devices, **Then** the
   confirmation states how many and what will happen to them (User Story 3).
4. **Given** devices on several older versions, **Then** the count is broken down by
   version, and the person can leave a version out.
5. **Given** a person who cannot view devices, **Then** the count shows without a link.

### User Story 3 - Automations and dashboards keep working (Priority: P1)

A device that moves keeps its dashboards, and its running automations and geofences
keep running.

**Why this priority**: without it the feature does break something, quietly and for
many devices at once.

**Independent Test**: bind a running automation and a geofence to a device, and put the
device on a dashboard. Move the device to a new version; the automation and geofence
are running afterwards without anyone opening them, and the panel still shows the
device's values.

**Acceptance Scenarios**:

1. **Given** a running automation bound to a device that moves, and the bound parameter
   exists in the new version with the same data type and unit, **Then** the automation
   is bound to the device's new configuration and keeps running, with no action by a
   person.
2. **Given** the bound parameter is missing or changed in the new version, **Then** the
   automation is listed in the confirmation as "will stop until edited", and stops with
   the reason it has today.
3. **Given** an automation that sends commands to the device, **Then** it continues
   with the command grants it had; no new grant is created
   ([question 2](#open-questions)).
4. **Given** a dashboard panel on a device that moves, **Then** it shows the same
   parameter with the new version's label and hints.
5. **Given** a device whose migration failed, **Then** its automations were not touched.

### Edge Cases

- **Offline device that announces its own births**: the runtime refuses the activation;
  the device stays on its old version and is listed as failed with that reason.
- **Pending deployment, outstanding command, review required, or a move between
  organizations in progress**: skipped with the reason; nothing is queued behind it.
- **A saved draft configuration that differs from what is applied**: the device is
  skipped, so nobody's unfinished edit is activated or overwritten.
- **The new version does not fit the device's mappings**: it adds a reported parameter
  the device has no mapping for (and the device is not adapter-fed), or removes or
  changes one that is mapped. The device is skipped as "needs review", with a link to
  its Configuration tab.
- **The new version changes a conversion or calculation**: the device moves, and future
  readings follow the new version, as with a single activation. The confirmation's
  change summary says so.
- **Deactivated and never-activated devices** are not migrated; they take a version
  when they are next activated.
- **A newer version is published while a run is in progress**: the run finishes to the
  version it was confirmed for.
- **The count moves between opening and confirming**: devices are decided when the run
  starts; the result reports what happened.
- **Archived profile**: no migration is offered.
- **Large fleets**: a run is paced so that it causes no rebirth storm and no backlog
  between the runtime and the API.
- **Going back**: each device keeps its configuration history and the existing rollback.
  A bulk way back is out of scope.

## Requirements

### Functional Requirements

**The migration**

- **FR-001**: A person MUST be able to move the devices of a profile that are on older
  versions to its latest published version in one confirmed action, offered after a
  publication and on the profile page while such devices exist.
- **FR-002**: Each device MUST be moved by the existing activation: a new immutable
  configuration built from the source and mappings of its applied configuration and the
  new version, validated and acknowledged by the runtime, with a new entry in the
  device's configuration history. Nothing about a published version or an existing
  configuration is rewritten.
- **FR-003**: Only active devices whose applied configuration is on the chosen older
  versions are candidates. A candidate MUST be skipped, with a reason a person can act
  on, when any condition under [Edge Cases](#edge-cases) applies.
- **FR-004**: The migration MUST run in the background as one run per profile at a
  time, show progress and a per-device result (moved, skipped, failed, with reason),
  and allow failed devices to be retried. Repeating a request MUST NOT activate a
  device twice.
- **FR-005**: A device that fails or is skipped MUST stay on its previous configuration
  with its automations untouched.
- **FR-006**: Publishing MUST still change no device. The migration is a separate,
  confirmed step.
- **FR-007**: The assistant MUST NOT start a migration (constitution, principle V).

**Automations, geofences and dashboards**

- **FR-008**: When a device moves, every running automation and geofence bound to it
  MUST continue on the device's new configuration without a person's action, provided
  each bound parameter exists in the new version with the same data type and unit.
- **FR-009**: An automation or geofence that cannot continue MUST be named in the
  confirmation before the run and in the result after it.
- **FR-010**: Dashboards MUST need no change after a migration.

**The confirmation**

- **FR-011**: The confirmation MUST show: the changes between each older version in use
  and the target version; the number of devices that will move, by version; the number
  that will be skipped, by reason; and the number of automations and geofences that
  will continue and that will stop.
- **FR-012**: The device count MUST link to the Devices list, opened in a new browser
  tab and filtered to the same devices, for people who can view devices. The count and
  the list's total MUST come from the same filter.
- **FR-013**: The Devices list MUST gain a filter by profile version: API
  `profile_revision` (repeatable, with `profile_uuid`), portal
  `?profile=<uuid>&revision=<n>`, shown as an active filter that can be cleared. The
  existing profile filter is unchanged.

**Permissions and the record**

- **FR-014**: Starting or retrying a migration MUST require `Device.activate`, the
  permission a single activation needs, and `DeviceProfile.view`. Publishing keeps
  needing `DeviceProfile.publish`.
- **FR-015**: The activity log MUST record `device_profile.migration.started`,
  `.retried` and `.finished` on the profile, with the actor, the versions moved from
  and to, and the numbers moved, skipped and failed. Each device keeps its usual
  activation entries, marked with the run. Each automation or geofence carried along
  is recorded on it, with the run.

### Key Entities

- **Profile migration run**: one confirmed request to move a profile's devices to a
  version: who, when, from which versions, to which version, state, and one item per
  device with its outcome and reason.
- **Device profile revision**, **device configuration**: unchanged.

### Contract changes (to be fixed in the plan)

All in `contracts/openapi`, with `packages/api-client` in the same pull request:

- On a profile: a preview (devices by version, skips by reason, automations affected,
  version changes), start a run, read a run, retry its failed devices.
- `profile_revision` on the devices list.
- The profile resource says how many devices are on older versions.
- No new permission, and no change to `device-profile.v2`, `device-configuration.v2`
  or the messages between the API and the runtime, unless carrying automations along
  needs one (plan).

All of it is built in `apps/api-go`, the only API since
[ADR-065](../../docs/adr/ADR-065-php-retired.md).

## Success Criteria

- **SC-001**: A profile fix reaches 50 online devices with one publication and one
  confirmed action, in under five minutes, with no device opened.
- **SC-002**: A migration suspends no automation or geofence whose bound parameters are
  unchanged in the new version.
- **SC-003**: An online device loses no reading while it moves.
- **SC-004**: The count in the confirmation equals the total of the list its link
  opens.
- **SC-005**: After a run, every candidate device is accounted for as moved, skipped or
  failed, with a reason for the last two.
- **SC-006**: No published version and no existing device configuration is changed by a
  migration.

## Assumptions

- The target is always the profile's latest published version.
- A migration carries whatever the new version holds, not only display changes; the
  confirmation's change summary is what tells the person which it is.
- At most 500 devices per run, as bulk onboarding; larger fleets take several runs.
- A device moved by a migration keeps its place in the billing account's device limit,
  as any re-activation of an active device does.

## Out of scope

- Changing a published version in place, and display settings held outside a version
  (designs A and C).
- Migrating automatically on publish, or on a schedule.
- A bulk rollback to the previous version.
- Mapping new parameters in bulk for devices the new version does not fit.
- Moving devices to a different profile.

## Open questions

Each has a recommendation; the plan follows it unless the owner says otherwise.

1. **Should a migration carry running automations and geofences along (FR-008)?**
   Recommended: yes. Without it, moving devices suspends every automation bound to
   them, which is what "it won't break anything" needs to stay true. The alternative is
   to leave them suspended and list them, which is less work to build and more work
   after every migration.
2. **May an automation that sends commands continue on its existing command grants
   after its device moves?** Recommended: yes, when the granted parameter and value are
   unchanged, with the carry-over logged. A person with `Device.command` approved
   exactly that command for that device. If the owner wants a fresh approval instead,
   such automations stop and are listed, and no ADR is needed; carrying grants over
   should be recorded as an amendment to how grants are approved.
3. **Which devices: all older versions, or only the one just replaced?** Recommended:
   all older versions in use, each shown with its count and a tick box.
4. **Skip a device with an unapplied draft configuration?** Recommended: yes, and say
   so. The alternative activates from the applied configuration and leaves the draft
   pointing at the old version.
5. **Is `Device.activate` the right gate (FR-014)?** Recommended: yes. A profile author
   without it publishes, and someone who may activate devices moves them.
6. **Wording.** Recommended: **Move devices to version *N***, with the confirmation
   titled "Move *n* devices to version *N*?".
