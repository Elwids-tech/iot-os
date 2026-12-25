# Implementation Plan: Mute an Automation's Alert

**Spec**: [spec.md](spec.md) | **Date**: 2026-12-24

## Summary

A mute is a state of the automation in the control plane, beside its notification
settings and outside its immutable definition. The API's alert projector and its two
delivery jobs, the only code that notifies anybody of an automation's alert, read it.
The runtime is not told and does not change.

## Technical Context

Go API ([`apps/api-go`](../../apps/api-go)), PostgreSQL, the portal and
`packages/workflow-editor` (React). No new dependency, service or setting. One additive
migration, so the previous release still runs on the new schema.

## Constitution Check

| Principle | Result |
| --- | --- |
| I. Control plane owns intent | Pass: who is notified is the API's; the runtime goes on emitting transitions |
| II. Immutable versions | Pass: the definition, draft revision and deployments are untouched (FR-003) |
| III. Tenant isolation | Pass: an organization-scoped route on an automation of that organization |
| IV. Contracts first | Pass: the operation and the two views are described in OpenAPI before the handler |
| VI. Show uncertainty | Pass: the alert is still recorded and listed; the node and list say it is muted |
| VIII. One design system | Pass: the kit's `DropdownMenu`, `Button` and `Tooltip` |
| IX. Verified where it runs | Tests, then the running stack with a real alert |

## Design

**Data**: `automation_workflows` gets `alerts_muted_at`, `alerts_muted_until` (null:
until unmuted) and `alerts_muted_by` (set null when the person is deleted).
`automation_alerts` gets `muted`, whether the alert was raised while muted (FR-006). An
alert is muted while `alerts_muted_at` is set and `alerts_muted_until` is null or in the
future, so nothing has to run when a mute ends.

**API**: `PUT /v1/organizations/{organization}/workflows/{workflow}/alert-mute` with
`{"muted": true, "minutes": 60}`; `minutes` (1 to 43,200) is left out or null to mute
until unmuted, and is refused with `muted: false`. It answers the state,
`{"muted_at", "muted_until", "muted_by"}`, or null when not muted. The same value is
`alert_mute` in the automation's view and in the automations list. 422 for a geofence
workflow, 409 for an archived automation.

**Sending**: `projectAlert` marks an alert raised while muted and stops before
`notifyRecipients`; a clear stops there when the automation is muted or the alert was
raised muted. `checkRecipient`, which every email and push passes again just before it is
sent, cancels one whose automation is muted.

**Portal**: `WorkflowEditor` takes `renderNodeAction(node)`, drawn at the end of a node's
heading, so the package knows nothing of alerts or the API. The portal gives the alert
node a bell button with a menu; muted, the bell is crossed out and the node says until
when. Saving, not the draft, is untouched: the mutation only refreshes the live state.

**Alternatives turned down**: a `muted` setting in the node's `config` (needs a save, an
activation and the command grants again, and never ends by itself); switching the
notification settings off (loses the difference between "nobody asked for this" and
"quiet for an hour").

## Delivery

One pull request after this one: contract, migration, API, portal, docs and help.
