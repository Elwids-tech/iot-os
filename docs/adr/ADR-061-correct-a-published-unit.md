# ADR-061: A Published Parameter's Unit Can Be Corrected, and Shown in Another Unit

**Status:** Proposed
**Date:** 2026-12-19
**Amends:** the rule in [device profiles](../features/device-profiles.md) that a
published parameter keeps its unit (no earlier ADR recorded it)

## Context

A published device-profile parameter keeps its key, kind, data type and unit. A unit
may only change to another spelling of the same unit. The rule protects history:
devices, dashboards, automations and stored readings all depend on the unit, and each
of them keeps its own copy of it.

- A published revision's definition is immutable and hashed. Each device's
  configuration embeds that definition and its hash, and the runtime refuses a
  definition whose hash does not match (constitution, principle II).
- The runtime writes the unit into every stored reading and into the latest value.
- Dashboard panels keep a copy of each source's unit beside limits and bands that are
  plain numbers in that unit.
- Automation bindings carry the unit. Conversion nodes name a source and target unit,
  and comparison values are numbers in the bound unit. The runtime checks these units
  when an automation is saved and deployed.

On the pilot, a customer tried to change a temperature from °C to °F and was refused.
The owner decided on 2026-12-19 that a wrong unit must be fixable later, on the
existing profile, with the dashboards that show the parameter following. Two needs
reach that refusal:

1. **The label was wrong.** The device always sent °F; the profile said °C. The stored
   numbers are right. Nothing can fix their label today.
2. **The data is right, but people want another unit.** Relabelling would make every
   number wrong. Today the only answer is a new parameter with a calculation.

## Decision

- **A correction relabels and never converts.** A person who may edit device profiles
  may correct a published numeric parameter's unit to another unit of the same
  quantity, or between custom units, when the device always sent the new unit. No
  stored number, limit, band, range, threshold or comparison value changes.
- **A correction keeps versions immutable.** It publishes a new revision whose only
  difference is the unit, and moves the profile's active devices to it by ordinary
  activation, as [spec 042](../../specs/042-migrate-devices-to-profile-version/spec.md)
  does. No published definition or configuration is rewritten. To the person it is one
  edit and one confirmation on the existing profile.
- **History shows the corrected unit at read time.** A correction is stored as its own
  audited record: the parameter, the old and new unit, the configurations it covers,
  who confirmed it and when. Every read of a covered reading (device pages, history,
  dashboards, exports, alerts, the integration API, agent tools) returns the corrected
  unit. Stored rows are not rewritten.
- **Dependents follow without new numbers.**
  - Dashboard panels show the corrected unit and keep their numbers.
  - Automation and geofence bindings move to the corrected unit and keep running.
  - A conversion node fed by the parameter gets the corrected unit as its source and is
    listed for review. Its result may now differ: before, it converted numbers that
    were never in the old unit.
- **A real change of unit keeps today's path.** If a device will start sending a new
  unit, the person adds an incoming conversion in a new revision, or adds a new
  parameter. History is not relabelled.
- **Display units convert for display only.** A dashboard panel source may show a
  catalogue unit of the same quantity as its parameter. Limits entered in a display
  unit are stored in the parameter's unit. An organization may set preferred units for
  new panels and dashboard drafts. Conversions use the shared catalogue
  (`contracts/units/v1/units.json`) in the runtime, the API and the portal; the two
  hard-coded eight-unit tables used today (`convert.v1` and alert limits) must agree
  with it or give way to it. Custom units are never converted.
- **People start corrections.** The assistant and agents may explain a correction or
  draft one, never start it (principle V).

## Consequences

- A wrong unit is fixable at any time, with no new parameter and no lost history.
  Dashboards and most automations need no edit.
- Reading a stored reading's unit now means checking corrections as well as the row.
  Every read path must do it, and a test must cover each path.
- A stored row and what the platform shows for it can differ. A system that reads
  stored rows directly, without the API, sees the old unit. Rewriting rows later
  remains possible; the correction record tells which rows.
- The correction depends on spec 042's migration run, so the two are best planned
  together. Devices that cannot move during a correction (offline, pending deployment,
  a draft) still show corrected readings, and move when next activated.
- Automations with a conversion of the corrected parameter need a person's review;
  the confirmation lists them before anything changes.
- The work is built in the Go API only ([ADR-060](ADR-060-new-work-in-the-go-build.md)).
  The correction table is a PHP migration while PHP owns the schema.
- Specified in [spec 043](../../specs/043-correct-parameter-units/spec.md).
