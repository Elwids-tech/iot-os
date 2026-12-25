# Feature Specification: Mute an Automation's Alert

**Feature Branch**: `spec/047-mute-automation-alerts`

**Created**: 2026-12-24

**Status**: Built and frozen (2026-12-24). Lasting behaviour: [alerts](../../docs/features/alerts.md#muting)

**Input**: Owner request, 2026-12-24: "I think there should be a way to mute alerts on
the automation as well. Just in case there are other things going on in an automation
and the alert is a side effect that the user wants and wants to mute it should be
doable. Perhaps we should be able to do it on the node itself, on the GUI."

## Context

An automation can do several things when its condition is met: send device commands,
record an event and raise one alert. While somebody works on a machine, or once a
problem is known, the alert's email, push and bell notifications are noise, but the
commands must go on.

Today the choices are all too big or too slow:

- **Turn the automation off**: its commands stop too.
- **Remove the alert node**: a draft change that needs saving, activating and approving
  its command grants again, then the same to put it back.
- **Settings → Notifications**: switches this automation's email, push and bell off at
  once, but it is another page, needs `Device.manage`, and never comes back by itself.

An automation has **at most one alert node** (the runtime's compiler refuses a second),
so muting the node and muting the automation's alert are the same thing.

## User Scenarios & Testing

### User Story 1 - Mute the alert from its node (Priority: P1)

A person looking at an automation silences its alert on the alert node, for a while or
until they say otherwise, and the rest of the automation keeps running.

**Independent Test**: with an active automation that raises an alert and commands a
device, mute the alert on its node, meet the condition, and see the command sent, the
alert listed on the Alerts page, and no email, push or bell notification.

**Acceptance Scenarios**:

1. **Given** a saved automation with an alert node, **When** a person allowed to run
   automations opens the node's bell and chooses 1 hour, 8 hours, 1 day or "Until I
   unmute", **Then** it is muted at once, without saving or activating anything, and
   unsaved edits on the canvas are kept.
2. **Given** a muted alert, **When** the condition is met, **Then** the alert is recorded
   and shown as usual, commands and events happen as usual, and nobody is notified.
3. **Given** a muted alert, **When** anyone opens the automation, **Then** the node shows
   that it is muted and until when; the automations list shows it too.
4. **Given** an email or push still waiting to be sent, **When** the alert is muted,
   **Then** it is not sent.

### User Story 2 - Hear about it again (Priority: P1)

**Acceptance Scenarios**:

1. **Given** an alert muted for 1 hour, **When** the hour has passed, **Then** the next
   alert notifies people again without anybody doing anything.
2. **Given** a muted alert, **When** a person unmutes it on the node, **Then** the next
   alert notifies people.
3. **Given** an alert raised while muted and still active, **When** it is unmuted,
   **Then** nobody is told of that alert afterwards, nor that it cleared: a recovery
   notice for an alert nobody heard of is only confusing.

### Edge Cases

- An automation that is off can be muted; it stays muted when it is turned on.
- Muting again replaces the time. Muting a muted alert the same way, or unmuting one that
  is not muted, changes nothing and is not an error.
- A new automation that was never saved has nothing to mute, so its node has no bell.
- An archived automation cannot be muted or unmuted.
- An automation carried to another organization by a device move starts unmuted there.
- A geofence workflow has no nodes on a canvas and is out of scope.

## Requirements

- **FR-001**: A person with `Workflow.manage` and `Workflow.activate` (the two that
  archiving needs, because it changes what a running automation does) MUST be able to
  mute and unmute an automation's alert from its alert node.
- **FR-002**: A mute MUST last a chosen time, or until it is taken off. The server MUST
  work out when it ends from its own clock.
- **FR-003**: A mute MUST take effect at once and MUST NOT change the automation's draft,
  revision, deployment or notification settings.
- **FR-004**: While muted, the platform MUST NOT send an email or push, nor add a bell
  notification, for the automation's alert, neither when it is raised nor when it clears.
- **FR-005**: While muted, the platform MUST still record the alert, list it, count it
  towards the billing account's alerts, and pass it to integrations; actions other than
  the alert MUST be unaffected.
- **FR-006**: An alert raised while muted MUST NOT send a recovery notice later.
- **FR-007**: The node, and the automations list, MUST show that the alert is muted and
  until when, to everybody who can see them.
- **FR-008**: Muting and unmuting MUST be recorded in the activity log with who did it.
- **FR-009**: The control MUST work with a keyboard and a screen reader, in both themes.

## Success Criteria

- **SC-001**: A person mutes an alert in two clicks from the open automation.
- **SC-002**: No notification for a muted alert is sent, whenever it was queued.
- **SC-003**: Muting never interrupts a running automation or loses an unsaved edit.

## Out of scope

Muting a device, a site or a person's own notifications; choosing an exact end time;
geofence workflows; offline alerts, which notify nobody yet
([spec 018](../018-device-offline-alerts/spec.md)).
