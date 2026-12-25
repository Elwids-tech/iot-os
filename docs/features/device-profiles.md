# Device profiles

A device profile describes a device type: its parameters, groups, calculations
and display hints. Publishing it produces a revision with an immutable definition
that devices pin through their configuration ([devices](devices.md)).

Code: API [`domain/profiles`](../../apps/api-go/domain/profiles)
(compiler and publishing: [`publish.go`](../../apps/api-go/domain/profiles/publish.go));
runtime [`internal/devices/profile.go`](../../services/runtime/internal/devices/profile.go);
portal [`src/profiles`](../../apps/portal/src/profiles). Contract examples:
[`contracts/definitions/device-profiles`](../../contracts/definitions/device-profiles).

## Authoring

Open **Build → Device profiles** (visible to users who can edit profiles). Profile URLs include the organization:
`/organizations/:organizationUuid/device-profiles/:profileUuid/:section`.

1. Create a profile or open one. Edit Overview metadata with explicit Save/Cancel.
2. Add groups and parameters. The parameter sheet has Basics, Behavior, Validation
   and Advanced tabs: kind, data type, capabilities (`reports_state`,
   `accepts_command`), unit, precision, staleness hints, counter settings,
   validation rules and display hints. Removing a group moves its parameters to
   Ungrouped.
3. Add calculations for derived parameters and test them with sample values.
4. Validate the exact saved draft, review changes against the published revision,
   and publish. Publishing never activates or upgrades a device.

Advanced configuration uses a JSON editor that shares form values with the guided
controls. Unsupported expressions are preserved and need advanced editing or an
explicit replacement.

The [assistant](assistant.md#device-profiles) can draft sections
from documentation and samples; every change is reviewed and saved explicitly.

## Rules that protect published data

- **A revision's definition is immutable.** Each publication compiles a canonical
  `device-profile.v2` definition with a SHA-256 hash; neither changes afterwards. Only
  the revision's `status` moves: the next publication turns the `active` revision
  `retired`. Earlier revisions stay readable and usable. Editing after publication creates pending changes.
- **Published parameters are fixed in key, kind and data type**, because devices,
  dashboards and history bind to them. A unit can change only to another spelling
  of the same unit. Labels, descriptions, groups and display settings stay
  editable.
- **Retired keys are never reused.** A published parameter can be deleted when
  nothing references it, but its key cannot be used again in that profile.
- **Dependencies block deletion.** A parameter referenced by a calculation or a
  mapping cannot be deleted; the error names the dependants. Only
  unused, never-published draft profiles can be deleted.
- **Archiving retires a profile nothing uses.** **Archive** (the list's row menu or
  the profile page, `DeviceProfile.publish`) is refused while a device that is not
  archived is configured on, or has a draft on, one of its versions, while a device
  adapter uses one, while a bulk onboarding with one is unfinished, or while it has
  unpublished changes; the message names what still uses it. An archived profile
  keeps its versions, cannot be edited or published, and leaves every profile picker:
  the list omits archived profiles unless `status=archived` is asked for (the
  **Archived** view), the adapter profile list leaves them out, and new devices,
  onboardings, bulk onboardings and adapters refuse its versions. **Restore** makes
  it live again, or a draft when it was never published. Both are recorded in the
  activity log (`device_profile.archived`, `device_profile.restored`).
- **Optimistic concurrency.** Every draft mutation sends `draft_revision`; a
  conflict returns 409 and keeps the local form until you choose what to reapply.
- **Validation is server-side.** Expressions are evaluated by a bounded,
  restricted evaluator; unknown aliases, type errors, missing references and
  cycles block validation and publication. The API's and the runtime's evaluators share parity
  fixtures ([`contracts/devices/v1/expressions.fixture.json`](../../contracts/devices/v1/expressions.fixture.json)).

## Units and display hints

Stored units come from the shared catalogue
[`contracts/units/v1/units.json`](../../contracts/units/v1/units.json), served at
`GET /api/v1/units`. Each unit has a quantity and a conversion to that quantity's
base unit. Spellings normalize on save (`kwh` → `kWh`, `m3/h` → `m³/h`); case
alone never picks between units such as `mW` and `MW`. Custom units are allowed
but have no quantity and are never converted. Changing a unit label never
converts stored values.

**Behavior → Dashboards** sets hints that dashboards read when they render: a
display range (`display_config.min`/`max`, separate from validation), a preferred
aggregation (`avg`, `min`, `max`, `last`, `sum`, or `increase` for counters), a
suggested visualization, and labels with tones (`good`, `info`, `warning`,
`critical`, `muted`) for enum, boolean and numbered-state values
(`display_config.states`: `[{value, label, tone?}]`). A whole-number parameter
whose choices are listed in `display_config.options` (a building's mode, `0` and
`1`) may label each choice (`Auto`, `Manual`); controls, automation steps and the
Overrides page then show the label and still send the number. Marking a state
reading of a building's server as a command fills these labels from the server's
own state names, keeping any label a person already gave. `display.widget` picks
a control for writable parameters (for example `color` with
`format: "hex_color"`). Hints never change stored values.

`display_config.group` and `display_config.role` (**Behavior → Stands for**) say what a number
is of its device: one of a group with a short name, such as `L1`, `Zone 4` or `Pump 2`, or
with `role: "total"` the figure of the whole device, never both
([ADR-076](../adr/ADR-076-profiles-mark-totals-and-groups.md)). What it measures comes from its
unit and kind. [Ready-made cards](dashboards.md#ready-made-cards) find their readings by these
marks. For an energy meter, the energy counter is the total, and each phase's current and
voltage (phase to neutral) have that phase's group. Marks reach a device with the published
version that is activated on it.

## Incoming conversions and calculations

An **incoming conversion** normalizes one received measurement before storage. A
**calculation** creates an additional derived parameter from stored values.
Neither runs until a published revision is activated on a device.

- Only reported, read-only numeric measurements and counters can have a
  conversion: `{"source_unit": "W", "multiplier": 0.001, "offset": 0}` stores
  watts as kilowatts. Multipliers must be finite and non-zero; monotonic counters
  need a positive multiplier. Fractional results for integer outputs and
  non-finite results are invalid, never rounded.
- A device mapping chooses `profile` (use this default), `custom` (override) or
  `none` (pass through) ([devices](devices.md#configuration-and-activation)).
- Calculations consume values after conversion: doubling a power that arrived as
  1000 W and was stored as 1 kW gives 2 kW.
- **Calculations → Add calculation** can create the output parameter and the
  formula in one transaction (`POST device-profiles/{profile}/calculations`).
- Failed input quality or conversion marks readings invalid and propagates to
  dependent calculations. An unconverted value is never substituted.
- Conversion changes apply to future readings only. Shared numeric fixtures:
  [`contracts/devices/v2/conversions.fixture.json`](../../contracts/devices/v2/conversions.fixture.json).

The runtime still accepts `device-profile.v1` and `device-configuration.v1`
artifacts for existing devices; v1 cannot carry conversions.

## Firmware

A published profile's **Firmware** tab downloads a
[firmware starter](embedded-sdk.md#firmware-starters): pick a target (built ones first;
AI-assisted ones are marked "no tested example") and whether the device connects directly
or sits behind a gateway, then **Download starter**. Behind a gateway, the profile is a
device type and the node is the organization's published `gateway-health` profile, or the
SDK's default health table when there is none. Warnings, such as a birth that may exceed
the SDK's transmit buffer, show in the tab after the download. Starters hold no
credentials, need only `DeviceProfile.view`, and are not recorded in the activity log.
Profiles with drafts only show "Publish to download firmware".

## API

Under `/api/v1/organizations/{organization}/device-profiles`
([routes](../../apps/api-go/routes/api.go)):

| Path | Purpose |
| --- | --- |
| `/`, `/{profile}` | List (`search`, `status`, `category`, paging; archived profiles only with `status=archived`), create, read, update, delete draft |
| `/gateway-health` | Create and publish the organization's gateway health profile once, or return it ([the gateway itself](devices.md#the-gateway-itself)) |
| `/{profile}/parameters`, `parameter-order`, `parameter-groups`, `group-order` | Parameters and groups |
| `/{profile}/calculations`, `parameters/{p}/calculation` | Calculations |
| `/{profile}/preview` | Non-saving validation, calculation or conversion preview for a draft revision |
| `/{profile}/validate`, `compile`, `publish` | Validation, compilation, publication |
| `/{profile}/archive`, `restore` | Archive a profile nothing uses, or restore it |
| `/{profile}/artifacts`, `artifacts/active`, `artifacts/{revision}` | Published revisions |
| `/{profile}/transport-bindings` | Stored binding records; not used by the runtime |

The organization context includes `capabilities.device_profiles`.

## Permissions

`DeviceProfile.view-any`, `view`, `create`, `update`, `delete-draft`,
`validate`, `publish`, and `TransportBinding.manage`. Organization Admin has all;
Moderators can view and validate; Members can view.
