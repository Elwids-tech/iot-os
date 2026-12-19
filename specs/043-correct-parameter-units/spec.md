# Feature Specification: Correct a Parameter's Unit, and Show Readings in Another Unit

**Feature Branch**: `spec/unit-correction`

**Created**: 2026-12-19

**Status**: Draft

**Input**: Owner request, 2026-12-19, after a customer on the pilot tried to change a
temperature parameter from °C to °F and was refused with "Published parameters keep
their unit. Use an incoming conversion to change what the device sends, or add a new
parameter.": "Just in case the device is submitting in Fahrenheit and the onboarding
person doesn't know or makes a mistake, it should be easily fixed even later on. I
don't see a problem of just changing the unit and updating the existing profile rather
than creating a profile. … this should be adopted in a way that it can also change the
dashboards that are connected to this parameter."

Decision record: [ADR-061](../../docs/adr/ADR-061-correct-a-published-unit.md).

## Context

Two different needs reach the same refusal today:

1. **The unit was wrong.** A device always sent °F, but the person who set up the
   profile chose °C. Every stored number is right; only its label is wrong. The fix is
   to **relabel**: the numbers must not change.
2. **The unit is right, but people want another one.** The data really is in °C, and a
   customer in the United States wants to see °F. Relabelling would make every number
   wrong. The fix is to **convert for display**, leaving stored data alone.

The platform offers neither. The refusal suggests an incoming conversion, which only
changes readings that arrive after a device is activated on a new profile version; it
cannot fix the readings already stored, and it is the wrong tool for need 2.

### What the code does today

- **A published parameter keeps its key, kind, data type and unit**; a unit may only
  change to another spelling of the same unit
  ([device profiles](../../docs/features/device-profiles.md),
  `PublishedParameters` in the PHP API, `profiles/parameters.go` in the Go API).
  No ADR records this rule; it follows from principle II of the
  [constitution](../../.specify/memory/constitution.md) (immutable versions).
- **The unit is copied, not looked up.** A published revision's definition is
  immutable and hashed. Activation writes each device an immutable configuration that
  embeds the whole profile definition and its hash, and the runtime refuses a
  definition whose hash does not match ([spec 042](../042-migrate-devices-to-profile-version/spec.md#what-the-code-does-today)).
  From there the unit is copied again:
  - into **every stored reading** (the runtime writes `unit` into each observation and
    into the latest value);
  - into **dashboard panels**, which keep a copy of each source's unit beside limits
    and bands that are plain numbers in that unit;
  - into **automation bindings** (`unit`), with conversion nodes (`from`, `to`) and
    comparison values in that unit, checked by the runtime when an automation is saved
    and deployed.
- **Reads trust the row.** History and records group readings by the unit stored on
  each row, so a unit change splits a chart into two series; a time-series panel keeps
  only the series whose unit equals its source's and leaves the rest out; counter
  increases across a unit change are refused; latest readings carried across a new
  configuration are dropped when the unit differs. Integration reads, the telemetry
  stream and agent tools pass the row's unit on.
- **Dashboards refresh their copy only when saved**, and a chart draws an automation's
  alert limit only when the limit's unit equals the panel source's.
- **Other copies**: adapter decoders refuse a reading whose `unit` is not the
  profile's; location and geofence rules need exactly `deg` and `m`; firmware kits and
  their metric history carry the unit; parameter edits are audited without old and new
  values.
- **Nothing converts between units for display yet.** Every catalogue unit has a
  quantity, a factor and an offset to that quantity's base unit
  ([`units.json`](../../contracts/units/v1/units.json)); custom units have no quantity.
  But no code in the API or the portal uses the factors: the only converters are two
  hard-coded tables of eight units (the runtime's `convert.v1` and the API's alert
  limits), and the profile editor's hint "Charts can convert" is not yet true.
- **Moving devices to a new profile version in one step** is specified in
  [spec 042](../042-migrate-devices-to-profile-version/spec.md) (deferred until the Go
  build is the default), including carrying running automations across.

### Designs considered for a correction

| | A. Rewrite the published revision in place | B. Correct through a new revision plus a correction record (chosen) |
| --- | --- | --- |
| Immutable versions | Broken: three stores hold the hash, and the runtime refuses a changed definition | Kept: every device gets an ordinary activation |
| What a person does | One edit | One edit and one confirmation; the new revision and the moves happen for them |
| Stored readings | Still carry the old label | Shown with the corrected unit through the correction record; rows are not rewritten |
| Going back | Nothing to go back to | Each device keeps its configuration history; the correction is audited |

The owner asked for the change to feel like editing the existing profile. Design B
gives that experience: no separate publish step, no per-device work, one confirmation
that says what will change. Underneath, it keeps every version rule.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Fix a unit that was set wrongly (Priority: P1)

A person who may edit device profiles opens a published parameter, changes its stored
unit to a different unit of the same quantity (°C to °F), and is asked whether the
device has **always sent this unit** (the label was wrong) or **will start sending it**
(a real change). Choosing "always sent" and confirming corrects the label everywhere:
the profile, every device on it, history, dashboards and automations, without changing
any number.

**Why this priority**: it is the request, and it is the case nothing else can fix.

**Independent Test**: a profile publishes Temperature in °C; two devices run it and
report values around 20. A dashboard panel has an amber limit at 25, and an automation
compares Temperature > 30. Correct the unit to °F as "always sent". Afterwards both
devices, their history, the panel and the automation show °F; every stored value is
still around 20; the panel limit is still 25 and the automation still compares > 30
and keeps running.

**Acceptance Scenarios**:

1. **Given** a published numeric parameter with a catalogue unit, **When** a person
   picks a different unit of the same quantity, **Then** the editor explains the two
   meanings and offers **Correct the label** (always sent) and **Convert new readings**
   (the device will start sending the new unit).
2. **Given** the person chooses Correct the label, **Then** a confirmation lists what
   will change before anything does: the number of devices on the profile (with a link
   to that list), dashboards and panels that show the parameter, automations, geofences
   and calculations that use it, and anything that cannot be carried over automatically.
3. **Given** the person confirms, **Then** the profile gets a new published revision
   whose only difference is the unit, and every active device on the profile moves to
   it with the same source and mappings, as in spec 042.
4. **Given** the correction finishes, **Then** stored readings of that parameter, the
   latest value, charts, exports and the integration API show the corrected unit, and
   no stored number changed.
5. **Given** dashboard panels that show the parameter, **Then** their unit shows the
   corrected one and their limits, bands and ranges keep their numbers.
6. **Given** running automations bound to the parameter, **Then** their bindings carry
   the corrected unit, their comparison values keep their numbers, and they keep
   running without a person's action.
7. **Given** a person without permission to edit profiles, or the assistant, **Then**
   no correction can be started (constitution, principle V).

---

### User Story 2 - Know what a correction touches before confirming (Priority: P1)

The confirmation names everything the correction touches and says plainly that numbers
do not change.

**Why this priority**: one confirmation changes many devices, dashboards and
automations; people must see that before it happens.

**Independent Test**: a parameter used by 3 devices, 2 dashboards (4 panels), 1
automation with a conversion node and 1 calculation. The confirmation shows exactly
those counts, links to the devices, names the automation whose conversion will be
reviewed, and the calculation that depends on the unit.

**Acceptance Scenarios**:

1. **Given** the confirmation, **Then** it shows the old and new unit, an example
   reading as it shows now and after ("21.5 °C" becomes "21.5 °F"), and the counts by
   kind.
2. **Given** an automation that converts this parameter from the old unit, **Then** it
   is listed as **needs review**: its conversion source moves to the corrected unit so
   it still deploys, and the person is told its result may now differ.
3. **Given** a calculation that uses the parameter and produces a unit, **Then** it is
   listed with the effect on its output.
4. **Given** devices that cannot move now (offline, pending deployment, a draft, a move
   in progress), **Then** they are counted with reasons, and the correction still
   applies to them when they next move or activate (see Edge Cases).

---

### User Story 3 - Show readings in another unit without changing them (Priority: P2)

A person who edits a dashboard sets a panel's **display unit** to another unit of the
same quantity (°F for a temperature stored in °C). The panel converts values, limits
and axes for display; nothing stored changes.

**Why this priority**: it is the right answer when the data is right but the audience
wants another unit, which is the pilot customer's demo today.

**Independent Test**: a panel shows a cabinet temperature of −20 °C with an amber
limit at −18 °C. Set its display unit to °F; it shows −4 °F with the limit at −0.4 °F.
The device page and other panels still show °C.

**Acceptance Scenarios**:

1. **Given** a panel source with a catalogue unit, **Then** its settings offer the
   units of the same quantity as display units; custom units offer none.
2. **Given** a display unit, **Then** the value, chart axis, tooltip, limits, bands and
   the panel's range show in it, rounded by the panel's precision.
3. **Given** a person edits a limit while a display unit is set, **Then** they type it
   in the display unit and the panel stores what it means, so it stays right if the
   display unit is changed again.
4. **Given** a panel with sources of different quantities, **Then** each source has its
   own display unit.

---

### User Story 4 - An organization's preferred units (Priority: P3)

An organization owner chooses preferred units per quantity (temperature in °F,
pressure in psi). New panels start in those units; existing panels keep theirs.

**Why this priority**: saves setting each panel; not needed for the first use.

**Independent Test**: set temperature to °F for an organization; a new panel on a °C
parameter starts with display unit °F; an existing panel is unchanged.

**Acceptance Scenarios**:

1. **Given** preferred units, **Then** new panels and the assistant's dashboard drafts
   use them.
2. **Given** no preference, **Then** panels show the stored unit, as today.

---

### Edge Cases

- **A real change, not a mislabel**: choosing **Convert new readings** keeps today's
  path: the new revision gets an incoming conversion from the new unit to the stored
  one, or the person adds a new parameter. History is not relabelled.
- **Devices that cannot move during the correction** (offline device that announces
  its own births, pending deployment, unsaved draft configuration, move between
  organizations): they stay on their configuration, and their readings, past and new,
  already show the corrected unit through the correction record. They move when next
  activated, or by retrying.
- **Several corrections of one parameter** (°C to °F, later °F to K): each is recorded;
  a reading shows the latest correction that covers it.
- **Readings from before and after a real change**: a correction covers the
  configurations it names, so readings stored under a later real change are not
  relabelled.
- **Custom units** (no quantity): a correction may relabel to another custom unit or a
  catalogue unit only as "always sent"; display units are not offered.
- **Different quantities** (°C to kPa): refused; that is a different parameter.
- **Counters and consumption** (kWh to Wh): relabelled the same way; totals and
  consumption panels keep their numbers and show the corrected unit.
- **Exports and the integration API**: return the corrected unit for every reading;
  the response says the unit was corrected, so a client that cached the old unit can
  tell. Events already delivered cannot be changed; a correction emits its own
  integration event naming the parameter and both units.
- **An incoming conversion on the parameter** (profile default or a device's custom
  mapping) was chosen to produce the old unit. The confirmation lists every device whose
  conversion is not "none", because a relabel may leave it converting twice.
- **Adapter decoders that emit the old unit**: their adapters are listed and redeployed
  with the corrected profile, or listed for review when the decoder writes the unit
  itself.
- **Location parameters** used by location bindings or geofences (`deg`, `m`): a
  correction is refused while such a rule uses the parameter.
- **Firmware kits and metric history**: the corrected unit appears as a change of the
  metric, labelled as a correction.
- **Archived profiles and moved devices**: a correction applies to every organization
  where devices on that profile store readings, within the account (spec 031).
- **The assistant and agents** may explain a correction and prepare a draft, never
  start one.

## Requirements *(mandatory)*

### Functional Requirements

**Correcting a unit**

- **FR-001**: A person who may edit device profiles MUST be able to correct the unit
  of a published numeric parameter to another unit of the same quantity, or between
  custom units, as "the device always sent this unit".
- **FR-002**: A correction MUST NOT change any stored number, limit, band, range,
  threshold or comparison value. It changes labels only.
- **FR-003**: A correction MUST produce a new published revision whose only difference
  from the current one is that unit, and move every active device on the profile to it
  through the ordinary activation, carrying source and mappings, as spec 042 does.
- **FR-004**: A correction MUST be stored as its own record: parameter, old unit, new
  unit, the configurations it covers, who confirmed it and when. Readings stored under
  a covered configuration MUST be shown with the corrected unit, without rewriting the
  stored rows.
- **FR-005**: Everywhere a reading's unit is shown or returned (device pages, latest
  values, history, records, counters and consumption, dashboards, exports, alerts and
  alert limits, the integration API and stream, agent tools) MUST show the corrected
  unit. A correction MUST NOT split a parameter's history into two series, drop
  readings from a chart, or stop a counter increase across it.
- **FR-006**: Dashboard panels that show the parameter MUST show the corrected unit
  with their numbers unchanged, with no edit by a person.
- **FR-007**: Automations and geofences bound to the parameter MUST keep running with
  bindings in the corrected unit. A conversion node fed by the parameter MUST have its
  source unit moved to the corrected unit and be listed for review.
- **FR-008**: The confirmation MUST list what will change, as in User Story 2, before
  anything changes, and the result MUST list what changed, what was skipped and why.
- **FR-009**: A correction MUST be idempotent and audited with the old and new unit,
  and MUST be refused while another correction or migration runs on the same profile.
- **FR-010**: The assistant and agents MUST NOT start a correction.
- **FR-011**: Choosing "the device will start sending this unit" MUST keep today's
  behaviour (incoming conversion or a new parameter), and the refusal message MUST
  name both choices.

**Display units**

- **FR-012**: A dashboard panel source with a catalogue unit MUST allow a display unit
  of the same quantity, converting values, limits, bands, ranges and axes for display
  only.
- **FR-013**: Limits entered while a display unit is set MUST be stored in the
  parameter's unit.
- **FR-014**: An organization MAY set preferred units per quantity, used by new panels
  and dashboard drafts (User Story 4).
- **FR-015**: Conversions MUST use the shared units catalogue, the same in the runtime,
  the API and the portal; the hard-coded conversion tables MUST give the same results
  or be replaced by it.

**Building it**

- **FR-016**: New server work MUST be built in the Go API only
  ([ADR-060](../../docs/adr/ADR-060-new-work-in-the-go-build.md)).

### Key Entities

- **Unit correction**: parameter, profile, old unit, new unit, the revision it
  produced, the configurations it covers, confirmed by and at, and its run result.
- **Correction run**: the device moves and rebindings a correction performs, with a
  result per device, automation and panel.
- **Display unit**: per dashboard panel source, a unit of the same quantity as the
  parameter.
- **Preferred units**: per organization, one unit per quantity.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A person corrects a wrong unit on a profile used by 100 devices, with
  dashboards and automations, in one edit and one confirmation, in under 2 minutes, and
  no device, panel or automation needs further work by a person (apart from those the
  confirmation listed for review).
- **SC-002**: After a correction, 100% of the parameter's stored readings show the
  corrected unit and 0 stored numbers differ from before.
- **SC-003**: After a correction, every running automation bound to the parameter is
  still running. Those without a conversion of the parameter evaluate the same readings
  to the same outcome as before; those with one are all listed for review.
- **SC-004**: A panel set to a display unit shows values that match the catalogue's
  conversion to the panel's precision, and limits that fire at the same readings as
  before.
- **SC-005**: Nothing in the correction or display path is available to the assistant
  or agents as an action.

## Assumptions

- Spec 042's migration run (moving a profile's devices to a new revision, carrying
  automations) is built first or as part of this spec; the correction reuses it.
- The Go build of the API is the default when this is built
  ([spec 041](../041-laravel-go-api/spec.md)); nothing new is built in PHP.
- Showing the corrected unit for old readings is done at read time through the
  correction record; stored readings are not rewritten (compressed history makes
  rewriting costly, and keeping rows untouched keeps them honest).
- Who may correct a unit: the same people who may publish device profiles and activate
  devices in the organization.

## Open Questions

1. ~~Should spec 042 and this spec be planned together?~~ **Yes** (owner,
   2026-12-19): one plan covers both, in [plan.md](plan.md).
2. Should old readings also be rewritten later (for example, for exports to systems
   that read stored rows directly), or is the read-time correction enough? The plan
   assumes read-time only.
3. Should preferred units (User Story 4) belong to the organization or to each person?
   The plan assumes the organization.
