# ADR-080: Alerts Escalate Until Somebody Answers, and Anyone Told May Answer

**Status:** Proposed
**Date:** 2026-12-26
**Relates to:** [spec 053](../../specs/053-alert-escalation/spec.md),
[ADR-074](ADR-074-parameter-thresholds.md)

## Context

An alert tells everyone its source names once, at the same moment. If none of them sees it, nothing
more happens. Acknowledging an alert already means "I have this", but changes nothing about who is
told, and needs `Device.manage`, while being told needs only `Device.view`. So the platform can wake
a person who cannot say that they are dealing with it.

## Decision

1. **An organization's escalation policy** is an ordered list of steps: how long to wait, whom to
   tell, on which channels. Automations and threshold sets may choose one. None has one until
   somebody chooses it.
2. **The API runs escalations**, not the runtime: they depend on people and answers, not readings. A
   running escalation is a row with the time its next step is due.
3. **A running escalation keeps the steps it began with.** Changes to the policy apply to later
   alerts, except that a person taken out of it is not told.
4. **Acknowledging stops it**, as do clearing, muting and stopping the source. Assigning and
   commenting do not.
5. **A person who was told about an alert may acknowledge that alert** while they can view devices.
   They gain nothing else. `Device.manage` still allows every alert.
6. **People's own preferences are respected.** A policy shows whom it cannot reach; it cannot
   override them.
7. A step that reaches nobody is followed by the next at once.

## Alternatives

- **Steps inside each automation**, as nodes. Rejected: 200 automations would hold 200 copies, and
  thresholds have no graph.
- **Leave it to PagerDuty and the like.** Offered as a channel, but an organization without such a
  tool would have nothing, and only that tool would know who answered.
- **Give people in a policy `Device.manage`.** Rejected: being on call should not grant control of
  devices.

## Consequences

- Acknowledging is no longer a permission alone: clients ask the alert (`may_acknowledge`).
- The scheduler has to run for steps to be taken. Its heartbeat is already watched.
- An alert can be marked as one nobody answered, which people will ask to report on.
- On-call rotas can later take a person's place in a step without changing the rest.
