# ADR-062: Command Grants Carry Over When a Profile Migration Moves a Device

**Status:** Proposed
**Date:** 2026-12-19
**Amends:** [ADR-011](ADR-011-dag-automation-in-go.md) (who approves an automation's
command grants)

## Context

An automation that sends device commands deploys with exact-value command grants. A
person who holds `Device.command` approves each grant: this automation may send this
value to this parameter of this device (ADR-011). Deploying again requires the grants
again.

[Spec 042](../../specs/042-migrate-devices-to-profile-version/spec.md) moves a
profile's devices to a new revision in one confirmed action, and its running
automations must keep running (FR-008). A device move between organizations
(spec 031) redeploys automations with no grants, so any automation that sends commands
is refused there. Doing the same in a migration would stop every commanding
automation on every migrated device, which is what spec 042 exists to avoid.
[Spec 043](../../specs/043-correct-parameter-units/spec.md)'s unit correction runs the
same migration.

## Decision

- When a migration rebinds an automation to a device's new configuration, its new
  deployment **carries the command grants of its last deployment**, provided each
  granted parameter still exists in the new configuration, accepts commands, and the
  granted value still fits it.
- A grant that no longer fits is not carried: the automation is listed in the
  confirmation as "will stop until edited", and stops.
- The carry-over is audited on the automation with the run and the person who confirmed
  the migration. That person needs `Workflow.activate` for automations to arrive
  running, as for device moves; they do not need `Device.command`, because no new
  command is approved.

## Consequences

- Commanding automations keep running across a migration or a unit correction, with
  no person re-approving the same commands.
- A grant's approval now outlives the configuration it was approved on, but never its
  parameter, its value, or its device.
- Device moves between organizations are unchanged: a device in another organization
  may have different people with `Device.command`, so grants are not carried there.
