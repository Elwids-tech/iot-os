# ADR-056: Writing to a Building's Server

**Status:** Accepted (spec 040, pull requests 1–7); amended by [ADR-075](ADR-075-platform-settings-in-the-admin-app.md) (proposed)
**Date:** 2026-11-28
**Amends:** [ADR-052](ADR-052-server-connections-and-point-maps.md) ("Read only. Writes and method calls need their own decision.")
**Relates to:** [ADR-033](ADR-033-partner-applications-act-for-a-person.md), [ADR-028](ADR-028-activity-log.md), spec 038 (research R20), [spec 040](../../specs/040-commands-to-collected-devices/spec.md)

## Context

ADR-052 made a building's server a shared connection read through point maps, and
left writing out. A device collected that way has no controllable parameter, the
tenant's adapter handles no device command, and nothing in the connector writes.

The command path for Sparkplug devices is complete: a person with `Device.command`
prepares and confirms; the runtime checks the session, publishes the command and marks
it observed only when a later reading matches; an uncertain command is never resent;
the activity log names the person ([devices](../features/devices.md#commands-and-controls)).

A building is not a device on a desk. A setpoint nobody remembers, or equipment left
out of its automatic control, costs energy or comfort for weeks. A server accepts a
write from whoever signs in with the right to, and its own limits are often wider than
what an operator should be sending.

Three shapes were considered:

- **Write from the API straight to the server.** Rejected: Laravel owns intent and Go
  executes (constitution I), and the API has no session with the building.
- **A second kind of command for buildings.** Rejected: two sets of statuses, deadlines
  and audit for one act.
- **One more delivery for the existing command.** Chosen.

## Decision

- **A command point is declared, never inferred.** A point map revision marks a point
  as a command only where the server reports it writable. It carries limits, filled
  from the server and narrowable only, and names the state point whose reading shows
  what it is set to. Every other point stays read only.
- **A connection writes with its own sign-in.** The write sign-in is separate from the
  read one, stored the same way, and used for nothing else. An anonymous session never
  writes.
- **Writing is off three times.** Per deployment, per organization and per connection,
  each turned on separately and each change logged. Upgrading the platform turns
  nothing on.
- **The existing command is delivered to the adapter.** A command to a collected
  device goes through `DeviceCommandService` and the runtime unchanged in its rules.
  The runtime publishes it as the device command it already publishes; the tenant's
  adapter, which now accepts device commands for its own devices, resolves the point,
  writes it and reports the server's answer.
- **The server's answer is not completion.** A refusal fails the command with the
  server's status as a reason. An acceptance leaves it pending until the state point
  reports the value, as for any device.
- **The adapter writes only what it can name.** If the node cannot be confirmed as the
  point the map names (ADR-052 resolves a changed node id by its path of names), the
  command fails. A command is never queued for a connection that is down.
- **An override is known as one.** A command point may be marked as taking equipment
  out of automatic, with the value that means automatic. The platform lists what is
  overridden, by whom and until when, releases an override whose duration ended with a
  logged command of its own, and does not release what it did not override.
- **The building's safety stays in the building.** The platform sends a setpoint. It
  does not call methods, write schedules or bypass an interlock, and a refusal by the
  server is final.

## Consequences

- The point map contract gains command fields (`contracts/pointmaps/v1`), and
  `PointMaps` stops forcing `accepts_command` to false for points marked as commands.
- The adapter subscribes to device commands for the devices it publishes and gains an
  OPC UA write, with the server's status codes mapped to reasons.
- Commands are rate limited per connection.
- Modbus and BACnet inherit the same fields and the same three switches when they are
  built.
- An application can command a collected device only as ADR-033 decides: for a person,
  at access level `operate`. This ADR gives it something to command.
- An automation commands a collected device as it commands any other, by command grants
  a person with `Device.command` approves (owner, 2026-11-29). Methods stay out until
  decided.
- The acts are separate permissions a role holds or does not: giving a connection its
  write sign-in, sending a command, releasing somebody else's override. An organization
  administrator holds them by default and no other built-in role does.

## Acceptance notes

Built across spec 040, pull requests 1 to 7. Where the build is more specific than the
decision:

- **The state point.** A command point names the reading that shows what it is set to
  (`command.state_key`). On the simulated building and the servers seen so far that is
  the written point itself.
- **The device type follows the map.** Marking a reading as a command publishes the
  device type's next revision, with that parameter accepting commands and the limits as
  display hints. What may be sent is checked against the deployed map, not the device
  type.
- **Devices follow at deployment and at birth.** A deployment reconfigures each
  collected device for the revision's command points. A point added in the same save
  only reaches a device at the adapter's next birth, so devices are checked again at
  every birth from their adapter (pull request 7).
- **Senders.** The person in the portal, an automation through command grants (pull
  request 4), and a partner application acting for a person
  ([ADR-033](ADR-033-partner-applications-act-for-a-person.md), pull request 5) all
  reach the building through `DeviceCommandService`.
- **The simulated building** writes as the operator only, refuses everything else with
  the OPC UA status a real server would give, and can start with writing off. Its write
  contract is tested (`tooling/simulators/test_bms_server.py`).
