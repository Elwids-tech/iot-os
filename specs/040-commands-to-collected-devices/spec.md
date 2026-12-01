# Feature Specification: Commands to Collected Devices

**Feature Branch**: `spec/040-commands-to-collected-devices`

**Created**: 2026-11-28

**Status**: Built and frozen (2026-12-01). Lasting behaviour: [adapters](../../docs/features/adapters.md) (command points, delivering a command), [devices](../../docs/features/devices.md) (commands, overrides), [automation](../../docs/features/automation.md) (commands to a building), [integrations](../../docs/features/integrations.md) (applications acting for a person), [ADR-056](../../docs/adr/ADR-056-writing-to-a-buildings-server.md), [ADR-033](../../docs/adr/ADR-033-partner-applications-act-for-a-person.md)

**Input**: Owner request, on seeing the simulated building in a digital twin: "Blinds
should be controllable, ACs should be controllable." Asked whether that should be a
shortcut for the demo (the twin writes straight to the simulator) or the real path
through the platform, the owner chose the real path.

## Context

A device the platform collects from a building's server cannot be commanded today, by
anyone:

- **The connector reads only.** [Spec 038](../038-opc-ua-connector/spec.md) and
  [ADR-052](../../docs/adr/ADR-052-server-connections-and-point-maps.md) say so, and
  leave writing to "a later spec with its own ADR (which points may be written, limits,
  audit, release of an override, and the path from a device command to an OPC UA
  write)". This is that spec.
- **A collected device has nothing to command.** A parameter is controllable when it
  reports state, accepts commands and its mapping names an outbound command metric
  ([devices](../../docs/features/devices.md#commands-and-controls)). A point map makes
  every parameter read only and names no command metric.
- **The tenant's adapter takes no device commands.** It handles a rebirth request and
  nothing else.
- **An application cannot command at all.** The integration API has no command route
  or ability. [ADR-033](../../docs/adr/ADR-033-partner-applications-act-for-a-person.md)
  decided how one should (a person authorizes the application at an access level,
  `operate`) and is still Proposed and unbuilt.

The simulated building was built for this. Example Tower has local control loops and
531 command points, writable only by an operator sign-in and inside each point's
limits (spec 038, research R20). A blind group has a position setpoint and a mode, a
zone box a temperature setpoint and an occupancy override, an air handling unit a mode
and four setpoints, a room cooling unit an enable and two setpoints, a lighting zone a
level and a mode.

This spec makes a collected device controllable from the portal, and from an
application acting for a person. The command path that Sparkplug devices already use
(prepare, confirm, deadline, observed, audit) is kept whole: a building's server
becomes one more place a command can be delivered to.

### Decisions already taken

- **The real path, not a side channel** (owner, 2026-11-28). A twin or any other
  application changes a building only through the platform, with the platform's
  permissions and log. Nothing writes to a building's server around it.
- **One command path.** A command to a collected device is prepared, confirmed, timed
  and observed by the service and runtime that command a Sparkplug device today. This
  spec adds a delivery, not a second kind of command.
- **A command is a person's act.** ADR-033 stands: an application commands only for a
  person who authorized it, under that person's own permission, and the log names the
  person. An application token never commands.
- **Completion is a reading.** A command is done when the building reports the value,
  never when the server accepted the write.
- **Writing is off until someone turns it on.** A connection that could read
  yesterday cannot write today because the platform was upgraded.
- **Automations may command too** (owner, 2026-11-29). An automation commands a
  collected device as it commands any other: through the command grants a person with
  `Device.command` approves at activation, one exact value a grant.
- **An application sends in one step** (owner, 2026-11-29), as ADR-033 says. The
  application shows its own confirmation.
- **All five kinds of the simulated building** (owner, 2026-11-29): blind groups, zone
  boxes, air handling units, room cooling units and lighting, with the cold stores'
  setpoints and the grow lights since added to the simulator.
- **An override's duration is offered** (owner, 2026-11-29): one hour, four hours,
  until the next morning or until released, with an organization default of four hours.
- **Who may control is a matrix of roles** (owner, 2026-11-29). Organization
  administrators may by default; other roles may not until given it. See
  [Who may do what](#who-may-do-what).

### Terms

- **Command point**: a point of a building's server that the server allows to be
  written, and the platform is allowed to write.
- **State point**: the point whose reading shows what a command point is set to. For a
  setpoint it is usually the same point.
- **Override**: a command that takes a piece of equipment out of its own automatic
  control (a blind's mode set to Manual). **Release** puts it back.
- **Write sign-in**: the identity a connection uses to write, separate from the one it
  reads with.
- **Partner application**: an application a person authorizes to act for them
  (ADR-033).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Allow a connection to write, point by point (Priority: P1)

An administrator opens a building's connection, gives it a write sign-in and turns
writing on. In the point map they see which points the server marks writable, choose
the ones the platform may command, and for each see its limits and the reading that
reports its state. They deploy the revision.

**Why this priority**: nothing can be commanded until somebody has said, on purpose,
which points may be. This is the safety boundary of the whole feature.

**Independent Test**: against the simulator, add an operator sign-in to a connection,
mark a zone box's `temperature_setpoint` as a command in the point map, deploy, and
find that parameter controllable on the zone box devices and no other parameter
changed.

**Acceptance Scenarios**:

1. **Given** a connection with no write sign-in, **When** an administrator opens a
   point map, **Then** writable points are shown as such and none can be chosen as a
   command, with the reason.
2. **Given** a write sign-in and writing turned on, **When** a point the server marks
   writable is chosen as a command, **Then** its limits are filled from the server and
   may be narrowed, never widened, and its state point is proposed.
3. **Given** a point the server does not mark writable, **When** the map is saved with
   it as a command, **Then** the save is refused and names the point.
4. **Given** a deployed revision with command points, **When** a device of that type
   is opened, **Then** each command point's parameter accepts commands and reports
   state, and the Control tab shows a control of the right kind (a slider for a
   percentage, a number for a temperature, a switch for a true or false, choices for a
   state).
5. **Given** writing is turned off on the connection again, **When** a control is
   used, **Then** it cannot send and says why, and nothing was changed in the point
   map.

---

### User Story 2 - Command a device from the portal (Priority: P1)

An operator opens a zone box, sets its temperature setpoint to 23 °C, and sees the
command go from sent to observed when the building reports 23 °C. They open a blind
group, take it out of automatic, set it to 60 %, and later release it.

**Why this priority**: it is the feature, end to end, with no new credential involved.

**Independent Test**: with the simulator running, send a setpoint from the Control tab
and find the same value in the simulator's own state, the command observed, and the
activity log naming the operator.

**Acceptance Scenarios**:

1. **Given** a controllable setpoint, **When** an operator with `Device.command` sends
   a value inside its limits, **Then** the platform writes it to the building's server
   with the write sign-in, and the command is observed when the state point reports it
   within the deadline.
2. **Given** a value outside the point's limits, **When** it is sent, **Then** it is
   refused before anything reaches the building.
3. **Given** the building's server refuses the write (not allowed, out of range, wrong
   type), **When** the adapter reports it, **Then** the command fails with the server's
   reason in words a person can act on, and is not retried.
4. **Given** the connection is down, the device is offline or its readings are stale,
   **When** a control is used, **Then** it cannot send; a command is never queued for
   later.
5. **Given** a point that needs an override (a blind's position only follows its
   setpoint in Manual), **When** the operator sets the position, **Then** the control
   says the equipment must be taken out of automatic first and offers to do both; the
   override and the value are two commands in the log.
6. **Given** an overridden piece of equipment, **When** it is opened, **Then** it shows
   that it is overridden, by whom and since when, and has a Release control that puts
   it back to automatic.
7. **Given** a command was sent, **When** the activity log is read, **Then** it names
   the person, the device, the parameter, the value sent, the value before and the
   outcome.

---

### User Story 3 - An application commands for a person (Priority: P2)

An operator working in a digital twin selects a blind group and sets it to 60 %. The
twin, which this operator connected to their account, sends the command for them. The
platform checks that the operator may command that device and that the twin was
granted it, sends it, and tells the twin when the building reports the value. The log
reads "sent by A. Person through Twin Studio".

**Why this priority**: it is what the owner asked to see, and it depends on stories 1
and 2. It builds ADR-033 as decided.

**Independent Test**: connect a test partner application as a person at level
`operate`, call the SDK's `sendCommand()` for a granted zone box, and find the command
observed, the status event delivered to the application, and the log naming the person
and the application. Repeat for a device outside the grant and for a person without
`Device.command`, and find both refused.

**Acceptance Scenarios**:

1. **Given** a person connected a partner application at `operate`, **When** it sends
   a command for a device in its grant that the person may command, **Then** the
   command runs exactly as in story 2 and returns its identifier.
2. **Given** the device is outside the application's grant, or the person lacks
   `Device.command`, **When** the command is sent, **Then** it is refused, and the
   refusal does not say which of the two failed to an application that could not
   already see the device.
3. **Given** a command the application sent, **When** its status changes, **Then** a
   `command.status.v1` event reaches the application's feed and webhooks.
4. **Given** the person revokes the connection or loses the permission, **When** the
   application sends another command, **Then** it is refused at once.
5. **Given** an application token, with any abilities, **When** it calls a command
   route, **Then** it is refused: only a person's connection commands.
6. **Given** an agent connection (an AI assistant), **When** it asks for `operate`,
   **Then** it cannot be granted.

---

### User Story 4 - The building is not left overridden (Priority: P2)

A facilities lead opens the organization's list of overrides and sees every piece of
equipment the platform has taken out of automatic, who did it and when. An override
that was given a duration releases itself; one that could not be released says so
until somebody deals with it.

**Why this priority**: a setpoint nobody remembers and a blind stuck in Manual are the
ordinary way remote control goes wrong in a building.

**Independent Test**: override two blind groups, one with a ten-minute duration; find
both listed; after ten minutes find the first released in the simulator and the list;
stop the simulator before releasing the second and find it marked "could not be
released".

**Acceptance Scenarios**:

1. **Given** overrides exist, **When** the list is opened, **Then** each shows the
   equipment, the point, who, when and when it will release, if ever.
2. **Given** an override with a duration, **When** the duration ends, **Then** the
   platform sends the release as a command of its own, logged as released by the
   platform for that person.
3. **Given** a release cannot be delivered, **When** the deadline passes, **Then** the
   override stays listed as unreleased, an alert is raised to people who can command
   the device, and the platform tries again only when asked.
4. **Given** equipment changed in the building itself, not through the platform,
   **When** its mode reads Manual, **Then** it is shown as overridden at the building,
   with no person, and the platform does not release it on its own.

---

### User Story 5 - The simulated building proves it (Priority: P3)

A developer runs one script and has the simulated building controllable: the write
sign-in on the connection, command points for blinds, zone boxes, air handling units,
room cooling units and lighting, and a partner application for a twin to connect.

**Why this priority**: it keeps the demo honest and gives every other story a building
to be tested against.

**Independent Test**: run the script on a clean local stack, then set a blind group
from the portal and from the SDK, and see the simulator's own control page show it.

**Acceptance Scenarios**:

1. **Given** the local stack, **When** the twin demo's setup script is run, **Then**
   the simulator's command points for the five equipment kinds are collected and
   controllable, and a partner application exists for a twin.
2. **Given** the simulator was started with writing off, **When** a command is sent,
   **Then** it fails with the server's refusal and the building is unchanged.

---

### User Story 6 - An automation commands a collected device (Priority: P2)

A facilities lead builds an automation: when a zone on the west side is too warm in the
afternoon, lower that façade's blinds to 80 %. At activation the review lists the
command it will send, and they approve it. From then on the automation sends it, and
the log shows the automation and who approved it.

**Why this priority**: the owner asked for it, and it is how a building saves energy
without a person watching. It adds no new mechanism: command grants exist.

**Independent Test**: on the simulated building, activate an automation that sets a
blind group's position when a zone temperature passes a limit; raise the temperature
with a scenario; find the blind's setpoint written, the command observed, and the log
naming the automation and its approver.

**Acceptance Scenarios**:

1. **Given** an automation with a command to a collected device's command point,
   **When** it is activated, **Then** the review shows the device, the point and the
   exact value, and activation needs a command grant from a person with
   `Device.command`, as for any device.
2. **Given** a value outside the point's limits, **When** activation is asked for,
   **Then** it is refused at the review, before anything runs.
3. **Given** a granted automation, **When** its condition is met, **Then** the command
   is written through the same path as a person's, limited by the grant's cooldown and
   its maximum per minute, and by the connection's own rate limit.
4. **Given** the command needs an override (a blind's mode), **When** the automation is
   built, **Then** the override is a command of its own with its own grant, and the
   editor says so; an automation's override is listed as the automation's, with its
   approver.
5. **Given** the approver loses `Device.command`, or writing is turned off on the
   connection, **When** the condition is next met, **Then** nothing is sent and the
   automation says why.
6. **Given** an automation and a person command the same point, **When** both act,
   **Then** the one-outstanding rule holds for both, and each is in the log.

### Edge Cases

- A point's limits change on the server after the map was deployed: the platform's
  limits are the narrower of the two at the time of the command, and a refusal by the
  server is shown, not hidden.
- A node id changes and the point is found again by its path of names (ADR-052): a
  command waits for that, and fails rather than write to a node it cannot confirm is
  the same point.
- Two people command the same point: one outstanding command per parameter, as now;
  the second is refused and told who holds it.
- The same command arrives twice from an application: the idempotency key makes it one
  command.
- The write succeeded and the reading never comes (the adapter restarted): the command
  is uncertain, as now, and is never sent again on its own.
- A state point is not the command point (a blind's `position` against its
  `position_setpoint`, which moves at 1 % a second): the command is observed against
  the reading that says what was asked for, the setpoint, and the control shows the
  equipment still moving.
- The write sign-in's password or certificate expires: commands fail with a reason an
  administrator can act on, and reading goes on.
- A connection is served by an on-site agent (spec 038 PR 7): commands take the same
  road as readings, and a building that cannot be reached cannot be commanded.
- An organization is over its plan's limits: commands follow whatever rule device
  commands follow today.

## Requirements *(mandatory)*

### Functional Requirements

**Which points may be written**

- **FR-001**: A point map MUST be able to mark a point as a command, only where the
  building's server reports that point writable.
- **FR-002**: A command point MUST carry limits (a range for a number, a list for a
  state), filled from the server where it gives them, that an administrator may narrow
  and never widen.
- **FR-003**: A command point MUST name its state point, the reading that shows what
  it is set to; it defaults to the same point.
- **FR-004**: A command point MAY be marked as an override, with the value that means
  automatic, so the platform knows what releasing it means.
- **FR-005**: A device made from a map with command points MUST have, for each, a
  parameter that reports state and accepts commands, with a control of the kind its
  type implies. No other parameter becomes controllable.
- **FR-006**: The point map contract and its fixtures MUST describe command points
  before either side reads them (constitution IV).

**Allowing a connection to write**

- **FR-007**: A connection MUST have a separate write sign-in, stored and protected as
  its read sign-in is, and never used for reading.
- **FR-008**: Writing MUST be off by default for a deployment, for an organization and
  for a connection, and each MUST be turned on separately.
- **FR-009**: Turning writing on or off, and changing the write sign-in, MUST be
  logged with the person who did it.
- **FR-010**: Testing a connection MUST be able to check the write sign-in without
  writing a value.

**Sending a command**

- **FR-011**: A command to a collected device MUST use the existing command service,
  rules and statuses: permission, limits, one outstanding per parameter, a deadline,
  observed only by a matching reading, uncertain never resent.
- **FR-012**: The runtime MUST deliver the command to the tenant's adapter, and the
  adapter MUST write it to the right node of the right connection with the write
  sign-in.
- **FR-013**: The adapter MUST report the server's answer. A refusal MUST fail the
  command with the server's status mapped to a reason in plain words.
- **FR-014**: A command MUST NOT be written when the adapter cannot confirm the node
  is the point the map names.
- **FR-015**: A command MUST NOT be queued for a connection that is down.
- **FR-016**: The value before the command, where known, MUST be recorded with it.
- **FR-017**: Commands MUST be rate limited per connection, so one building's server
  is not flooded by a person, an application or a fault.

**Overrides**

- **FR-018**: The platform MUST show, for equipment and for an organization, what is
  overridden, by whom, since when and until when.
- **FR-019**: A person overriding MUST be offered a duration (one hour, four hours,
  until the next morning, until released), with the organization's default chosen
  for them (four hours unless the organization changes it). When a duration ends the
  platform MUST send the release as a logged command.
- **FR-020**: A release that fails MUST leave the override listed as unreleased and
  raise an alert; the platform MUST NOT keep retrying on its own.
- **FR-021**: An override the platform did not make MUST be shown as made at the
  building and MUST NOT be released by the platform on its own.

**Applications acting for a person** (ADR-033)

- **FR-022**: A person MUST be able to connect a partner application at access level
  `operate`, and revoke it, where agent connections are listed.
- **FR-023**: `operate` MUST permit exactly: send a command, read a command, and
  acknowledge an alert. It MUST NOT be grantable to an agent connection.
- **FR-024**: A command through a partner application MUST be accepted only when the
  device is in the application's grant and the person may command it, checked on every
  request.
- **FR-025**: An application token MUST NOT be able to command, whatever its
  abilities.
- **FR-026**: The activity log MUST name the person as the one who acted and carry the
  application.
- **FR-027**: `command.status.v1` MUST reach a partner application's event feed and
  webhooks for devices in its grant.
- **FR-028**: The integration SDK MUST offer sending a command, reading a command and
  acknowledging an alert with a person's token, and the OpenAPI description MUST cover
  them.
- **FR-029**: What an application reads about a device MUST say which parameters it
  could command for the connected person, so a twin shows a control only where one
  would work.

**The simulated building**

- **FR-030**: The twin demo's setup MUST collect and allow the command points of blind
  groups, zone boxes, air handling units, room cooling units and lighting zones, and
  make a partner application.
- **FR-031**: The simulator's contract for writing (who may, the refusals it gives)
  MUST be covered by a test that runs against it.

**Automations**

- **FR-032**: An automation MUST be able to command a collected device's command point
  through the existing command grants: one grant an exact value, approved by a person
  with `Device.command`, with its cooldown, maximum per minute and optional expiry.
- **FR-033**: A grant's value MUST be checked against the point's limits at activation
  and again at each send.
- **FR-034**: An override made by an automation MUST be listed with the automation and
  its approver, and released as any other.
- **FR-035**: An automation's commands MUST stop, with a reason shown on the automation,
  when writing is turned off on the connection or its approver loses the permission.

**Who may do what**

- **FR-036**: The acts of this feature MUST each be a permission a role can be given or
  denied separately, as the matrix below sets out, and custom roles MUST be able to hold
  any of them.
- **FR-037**: An organization administrator MUST hold all of them by default. No other
  built-in role holds any of them by default.
- **FR-038**: Each permission MUST be checked on every request, and for a command also
  at confirmation and at each automated send, as `Device.command` is today.
- **FR-039**: Who holds which permission MUST be visible on the role's page, and a
  change to it MUST be logged.

#### Who may do what

| Act | Permission | Organization admin | Moderator | Member | Custom role | Application, for a person | Automation |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Turn writing on for a deployment and an organization | platform staff only | no | no | no | no | no | no |
| Give a connection its write sign-in, and turn its writing on or off | `Adapter.write-access` (new) | yes | no | no | if given | no | no |
| Mark points as commands and set their limits | the permission that edits a point map today | yes | no | no | if given | no | no |
| Send a command | `Device.command` | yes | no | no | if given | as the person, if both the person and the application's grant allow | by an approved grant |
| Override, and release one's own override | `Device.command` | yes | no | no | if given | as the person | by an approved grant |
| Release an override somebody else made | `Device.release-override` (new) | yes | no | no | if given | no | no |
| Approve an automation's command grant | `Device.command` | yes | no | no | if given | no | no |
| Connect an application to act for oneself | `Device.command`, and the organization allows partner connections | yes | no | no | if given | — | — |
| See what is overridden, and the command log | `Device.view` | yes | yes | yes | if given | read through its own abilities | — |

A role may be given a permission for some devices only where device permissions can
already be scoped that way; this spec adds no new scoping.

### Key Entities

- **Command point**: on a point map revision; the point, its limits, its state point,
  whether it is an override and its automatic value.
- **Write sign-in**: on a connection; a credential and whether writing is on.
- **Command**: as today, with the value before and, for a collected device, the
  connection and point it was written to and the server's answer.
- **Override**: a command to an override point that has not been released; who, when,
  until when, and whether its release failed.
- **Partner connection**: a person, an organization, an application and the level
  `operate` (ADR-033).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: On the simulated building, a setpoint sent from the portal is observed
  within 10 seconds, 19 times in 20.
- **SC-002**: A blind group set to a position from an application reaches it in the
  simulator and is reported back, with the log naming the person and the application.
- **SC-003**: Every command to a collected device in a test week has exactly one
  outcome, and none is delivered twice.
- **SC-004**: No value outside a point's limits, and no write to a point not marked as
  a command, reaches the simulator in any test, including with a modified client.
- **SC-005**: With writing off at any of its three switches, no write reaches the
  building's server.
- **SC-006**: An override with a duration is released within one minute of it ending.
- **SC-007**: A person who has never used the feature can make one point controllable
  and command it, from the documentation alone, in under ten minutes.

## Assumptions

- The first protocol is OPC UA, because it is the one built. The point map's command
  fields are written so Modbus and BACnet can use them.
- A building's own safety and interlocks stay in the building. The platform writes a
  setpoint; it does not replace a controller, and a refusal by the server is final.
- Calling server methods is out of scope. So are schedules written into a building,
  and scenes that command many devices at once.
- Automations that command a collected device use the command grants an automation
  already needs. Nothing about grants changes.
- A digital twin's own side (its control, its permission, its decision to stop being
  read only) is that product's to decide and build. This spec gives it the SDK and the
  events.

## Open Questions

None. The owner answered the last one on 2026-11-29: **an override's duration is
offered.** Taking equipment out of its own automatic control (a blind's mode to Manual,
an air handling unit forced On) stops the building's controller running it until it is
put back. So when a person overrides, they choose how long: one hour, four hours, until
the next morning, or until they release it, with a default the organization sets (four
hours unless changed). An automation's override names its duration in its grant. FR-019
and User Story 4 already describe the release; the default and the choices are added to
them by this answer.
