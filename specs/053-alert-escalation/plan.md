# Implementation Plan: Alert Escalation

**Branch**: `spec/053-alert-escalation` | **Date**: 2026-12-26 | **Spec**: [spec.md](spec.md)

**Input**: spec 053, with the owner's decisions of 2026-12-26

## Summary

An organization writes an **escalation policy**: who to tell next, after how long, on which
channels. An automation, and later a set of thresholds, chooses one. When an alert is raised the
API starts an escalation, a row with the time its next step is due, and tells the next people until
somebody acknowledges or the alert clears. Anyone it told may acknowledge that alert.

It is built first on the bell, email and push. Slack, Teams, Google Chat and Telegram follow, then
SMS and WhatsApp on the organization's own Twilio account, then PagerDuty and Jira Service
Management. Each is one more column in a policy.

Decision records: [ADR-080](../../docs/adr/ADR-080-alerts-escalate-until-answered.md) and
[ADR-081](../../docs/adr/ADR-081-alert-channels-an-organization-chooses.md). Choices and what else
was considered: [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27 (`apps/api-go`), TypeScript, React 19 (portal)

**Primary Dependencies**: existing only. The providers are called with the HTTP client the API has;
no provider's library is added

**Storage**: PostgreSQL: `escalation_policies`, `alert_escalations`, `alert_escalation_steps`,
`alert_messages`, `notification_destinations`, `channel_accounts`, `person_channels`,
`channel_links`, and columns on deliveries and sources ([data model](data-model.md))

**Testing**: Go tests on PostgreSQL with the test clock; contract conformance; Vitest and mocked
Playwright with axe for the portal; providers replaced by a local server in tests, and real
accounts in the [quickstart](quickstart.md)

**Target Platform**: the single-node Compose deployment, also on premises without a public address

**Project Type**: web application: the API and the portal. The runtime is untouched

**Performance Goals**: 99% of steps taken within 15 s of falling due (SC-002)

**Constraints**: first messages by email and push do not change (SC-007); no secret in a log; no
new service or container; a slow provider must not hold up email

**Scale/Scope**: 50 policies and 50 destinations in an organization; 1,000 escalations running at
once; 12 pull requests in 5 steps, and one with spec 048

## Constitution Check

| Principle | Result |
| --- | --- |
| I. The control plane owns intent | Pass. An escalation judges whether a person answered, never a reading. The runtime is not involved. |
| II. Immutable versions, explicit activation | Pass. A policy is a setting, like recipients today; a running escalation keeps its own copy. ADR-080 records it. |
| III. Tenant isolation | Pass, with tests required: another organization cannot see, use or be put in a policy, destination or account. A person's number is never shown to an organization. |
| IV. Contracts first | Pass. OpenAPI with `api-client`, push v2 and two events with fixtures, in the pull request that uses each. |
| V. AI proposes, people approve | Pass. One tool reads, one proposes. None saves, connects, sends or acknowledges. |
| VI. Show uncertainty | Pass. A step says who was not reached and why; a late step shows when it was really taken; a message that failed afterwards is shown as failed. |
| VII. Durable, idempotent messaging | Pass. A step and each of its deliveries are unique rows; refusals for good are not retried; messages are pruned after 90 days. The one repeat left is stated in the spec ([R18](research.md#r18-a-send-that-is-cut-off)). |
| VIII. One design system | Pass. `CollectionPage`, `DataTable`, `Panel`, `statusOf`; the step grid is a kit component with a story. |
| IX. Verified where it runs | Pass. The quickstart on the rebuilt stack in each step, with real accounts for the channels. |

**After design**: unchanged. Nothing for Complexity Tracking.

## Design in brief

- **One loop.** `escalations:run --wait=55`, scheduled every minute like the release of overrides,
  takes what is due and looks again at least every 5 seconds.
- **One way to stop.** `stopEscalations(alert or source, reason)` is called in the same transaction
  as acknowledging, clearing, muting, stopping or replacing an execution, removing a policy and
  moving a device. The loop checks all of it again before a step, so a place that forgets to call it
  costs a late answer on the page and never a wrong message.
- **One sender.** A step writes a delivery for each person, destination and channel, and gathers
  them into messages. `DeliverAlertMessage` checks each delivery, sends, and judges the step.
- **Nothing queued is lost.** Jobs are queued with `support/outbox`, in the transaction that decides
  to send, as alert email and push are.
- **One table of channels.** A new channel is an entry with its checks, its pace and `Send`.
- **The alerts worker takes four jobs at once** (`--concurrency=4` in both Compose files), so a
  provider that answers slowly holds up one of them.

## Project Structure

### Documentation (this feature)

```text
specs/053-alert-escalation/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/api.md, contracts/messages.md
├── phone-calls.md              # set aside
├── checklists/requirements.md
└── tasks.md
```

### Source Code (repository root)

```text
apps/api-go/
├── domain/escalation/          # new: policies, checks, running, steps, stopping
├── domain/alertchannels/       # new: the channels, destinations, accounts, connections, sender
├── domain/devices/             # deliveries split from automations; who may acknowledge; views
├── domain/integrations/        # the two events
├── domain/assistant/           # read_alert_contacts, propose_escalation_policy
├── support/outbound/           # a sender for addresses that hold a secret
├── commands/                   # escalations:run, pruning
├── database/platform/          # one migration in each pull request that needs one
└── resources/help/             # escalation.md, alert-channels.md
apps/portal/src/
├── alerts/                     # the alert's escalation, No response, acknowledging when told
├── escalation/                 # new: policies, the step grid, choosing one
├── alert-channels/             # new: channels, destinations, my connections
└── sw.ts                       # push v2
packages/ui/                    # the step grid
contracts/                      # openapi, push/v2, agents
packages/api-client/, packages/integration-sdk/
docs/features/alerts.md, docs/reference/events.md, deploy/ (worker, Telegram bot token)
```

**Structure Decision**: both new packages import `domain/devices`, which holds alerts, so it cannot
import them. It names the few functions it calls (begin, stop, tell) as variables that they set at
start-up, as `devices.CarryAfterBirth` is set by `domain/adapters` today.

## Delivery

Each pull request starts from `main` once the one before it has merged. None is stacked. A step can
be released by itself.

| PR | Content | A person notices |
| --- | --- | --- |
| 0 | These documents and the two decision records | nothing |
| **Step 1: escalation** | | |
| 1 | Anyone told may acknowledge: the API, `may_acknowledge`, the portal's button; the portal's worker learns push v2 | viewers can take an alert they were told about |
| 2 | Policies in the API: table, checks, choosing one on automations, activity log | nothing yet |
| 3 | Running them: escalations, steps, messages on bell, email and push, stopping, **No response**, the two events | nothing until a policy is chosen |
| 4 | Portal: policies, the step grid, choosing one on one or many automations | the feature |
| 5 | Portal: where an escalation stands on the alert, its activity, the filter, the bell | who is next, on every alert. **First release** |
| 6 | The assistant reads and proposes; help and docs | asking for a policy |
| **Step 2: free channels** | | |
| 7 | Destinations, tests and pacing; Slack, Teams, Google Chat; channels page; first recipients | team channels |
| 8 | Telegram: connecting a person and a group, an organization's own bot | alerts in Telegram |
| **Step 3: the organization's Twilio** | | |
| 9 | Connecting the account; numbers, codes and SMS | texts |
| 10 | WhatsApp: templates and their approval, connecting, sending | WhatsApp |
| **Step 4: incident tools** | | |
| 11 | PagerDuty and Jira Service Management | incidents |
| **Step 5: finish** | | |
| 12 | Quickstart on the pilot's release, corrections, freeze | |
| **With spec 048** | | |
| T | Thresholds choose a policy (User Story 4), after 048's pull request 7 | thresholds escalate |

PR 3 is released only with 4 and 5, so nobody is woken by something the portal cannot explain. PR 4,
5 and 7 start with a mock-up for the owner to look at.

### Working with spec 048

Its pull requests 5 to 8 make threshold alerts and tell people about them, and are not built. Three
things meet:

- Its T050 splits `alertdelivery.go` into a shared core. Whichever of T050 and PR 3 comes first does
  it; the other uses it.
- Both need `alert-push.v2` and make it once, with both kinds.
- Its delivery type for a warning that became critical was `escalation:<sequence>`. These documents
  rename it to `worsened:<sequence>` there, since "escalation" now means a step.

### What the owner has to provide

None of these can be made for them, and the verifications take days to weeks:

- Before PR 7: a Slack workspace, a Teams team with the Workflows app, and a Google Workspace space.
- Before PR 8: a Telegram bot made with BotFather for each deployment, one for the pilot and another
  for development.
- Before PR 9: a Twilio account to test with, and a number that may send. **Before PR 10**: a
  WhatsApp sender on it, with Meta's business verification. A trial with one template comes first:
  if Meta refuses a link as a variable, PR 10 changes.
- Before PR 11: trial accounts of PagerDuty and Jira Service Management.

## Judgement calls for the owner

- **A second alert can wait up to 5 minutes for the same person.** The first message goes at once
  and later ones come as one summary, which is what keeps a bad night from being 60 texts. The bell
  shows each at once ([R6](research.md#r6-bursts)).
- **Telegram follows the person; WhatsApp and SMS follow the automation.** Connecting Telegram is
  enough to get alerts there. A manager ticks the other two, because the organization pays for each
  message ([R12](research.md#r12-telling-first-recipients)).
- **Twilio only through the customer's own account.** Sending through the platform's, with an
  allowance in the packages, is left out rather than built and switched off. Adding it later
  changes no policy.
- **The names of who is next stay out of shared channels**, where people outside the organization
  may read them.

## Complexity Tracking

No violations.
