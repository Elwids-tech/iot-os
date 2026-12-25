# ADR-076: Profiles Mark Totals and Groups, and Presets Are Data

**Status:** Proposed
**Date:** 2026-12-25
**Spec:** [050](../../specs/050-energy-meter-card/spec.md)

## Context

Some devices send readings that only make sense together: the current of each phase of an
energy meter, the temperature of each zone of an oven, the flow of each pump. A card for one
has to know which reading belongs to which phase and which is the figure of the whole device.
Parameter names do not say it reliably: they come from registers, vendors and languages, and
a wrong guess would show one phase's current under another phase's name. The kind and unit
narrow it to "a current", never to which phase.

## Decision

- A profile's parameter can say what it is of its device, in its display hints:
  `display_config.group`, a short name such as `L1`, `Zone 4` or `Pump 2`, makes it one of a
  group; `display_config.role: "total"` makes it the figure of the whole device. It is never
  both. Neither is about energy, and any parameter can have them.
- What a reading measures comes from its unit's quantity and its kind, as elsewhere, so the
  marks do not repeat it: a current in group `L1` is the current of L1, and a counter in kWh
  marked `total` is the energy total.
- The marks are part of the published version like every display hint, so a card reads them
  from the profile applied to the device. Nothing infers one from a name, the assistant
  included. When two readings of one quantity have one mark, or a group is left out, a card
  says that the marks are wrong instead of choosing.
- A ready-made card is a `preset` of the Stat panel: a definition (data) of which readings it
  shows, in what words, and with which limits. The rows layout draws it and knows no kind of
  device. The first is `energy_meter`.

## Consequences

- One card works for every meter whose profile is marked, with one phase or several, whatever
  its readings are called. A steam, water or compressor preset is a new definition in
  `apps/portal/src/dashboards/presets.ts` and `apps/api-go/domain/dashboards/presets.go`,
  and needs no new marks and no change to the panel. A figure those definitions cannot
  describe yet would extend what a definition can say.
- An existing profile needs its marks, a new published version, and that version activated on
  each device before the card can be used. Activation suspends automations bound to the
  device. Moving many devices at once is planned as [spec 042](../../specs/042-migrate-devices-to-profile-version/spec.md).
- Two readings with one mark do not stop a profile from being published: a motor current and a
  heater current of one pump are both rightly in its group. Only a card that cannot tell them
  apart says so.
- Voltages marked must be phase to neutral. The platform cannot tell from a unit, so the
  form and help say it.
