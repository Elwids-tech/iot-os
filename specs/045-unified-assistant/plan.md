# Implementation Plan: One Assistant for the Whole Portal (Spec 045)

**Branch**: `spec/045-unified-assistant` | **Date**: 2026-12-23 | **Spec**: [spec.md](spec.md)

**Input**: spec 045. On 2026-12-23 the owner confirmed its two open defaults: stored
readings go to the AI provider only after an organization's administrator turns it on, and
calculated panels wait for their own spec.

## Summary

A conversation stops having one kind and one target. It holds **subjects**, and each reply
works on one of them with the prompt, tools and proposals that exist today, so onboarding,
profiles and automations keep working as they do. A new general subject answers usage and
live questions, compares devices and saves dashboards, with the reads a person's own agent
already uses. A chart in a conversation is a dashboard panel that is not on a dashboard, so
it follows the same rules and can be saved as one. The runtime gains one read, a summary of
a numeric reading, because nothing today can tell how long a value stayed above a limit.

Decision records: [ADR-067](../../docs/adr/ADR-067-one-assistant-many-subjects.md) and
[ADR-068](../../docs/adr/ADR-068-readings-to-the-ai-provider.md). Choices and what else was
considered: [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27 (`apps/api-go`, `services/runtime`), TypeScript / React 19
(portal)

**Primary Dependencies**: existing only

**Storage**: PostgreSQL: new `assistant_subjects`, `assistant_activity`, `assistant_views`,
`assistant_unmet_requests`, `help_news_seen`; new columns on conversations, replies,
proposals and organizations ([data-model.md](data-model.md)). No telemetry table changes

**Testing**: Go feature tests on PostgreSQL with recorded provider answers; runtime
integration tests on TimescaleDB; Vitest and Playwright (mocked API, axe) for the portal;
[quickstart.md](quickstart.md) on the rebuilt stack; a fixed question set with a real model,
run on request because it costs money

**Performance Goals**: first chart within 15 seconds in 9 of 10 tries for 2 devices over
7 days; what the assistant is doing shown within 2 seconds

**Constraints**: $0.25 a reply and $5 a day by default, shared by the platform; range reads
stop after 25 seconds; a reply's job stops after 120 seconds, a switch of subject included

**Scale/Scope**: 13 pull requests in 5 steps, each step released alone

## Constitution Check

| Principle | Status |
| --- | --- |
| I. The control plane owns intent | Pass. The portal and the assistant talk to the API. The API asks the runtime for the summary, as it does for history. |
| II. Immutable versions | Pass. Dashboards keep a version per save. Nothing is activated. |
| III. Tenant isolation | Pass. A conversation belongs to one person and organization, and every tool, chart and context item is checked for that person when it is used. Tests cover another organization, a member who lost access, and page context naming things of another organization. |
| IV. Contracts first | Pass. Each operation enters `openapi.json` with `packages/api-client` in the pull request that builds it. The agent tool `compare_measurements` goes in `contracts/agents`. |
| V. AI proposes, people approve | Pass with a wording change. ADR-064's exception names "an agent". ADR-068 says it covers the portal's assistant, and the constitution moves to 2.1.1. A dashboard others can open is stricter than ADR-064: the person confirms first. No tool can publish, activate, deploy, delete, share or command. |
| VI. Show uncertainty | Pass. Coverage, gaps, last reading and shortened ranges are part of the comparison. Figures come from stored readings, and one in the text that matches none is marked. |
| VII. Messaging | Not affected. |
| VIII. One design system | Pass. The kit's message, composer, bubble and action card components; charts are the dashboard panels; the comparison table and the guide marker get stories. |
| IX. Verified where it runs | Pass. Quickstart on the rebuilt stack for each step, and the question set before step 3 is released. |

Checked again after the design: unchanged.

## Design

### Step 1: one conversation (stories 1 and 2)

**API.** `assistant_subjects` takes over kind, target, state and memory from the
conversation row. The Go `conversation` value is loaded *through* a subject, so the code of
the specialists reads the fields it reads today. The checks in `allowed()` split in two:
the conversation (its creator, its organization) and the subject (today's scope rules).
`subject.go` chooses the subject of a reply in the order of
[R1](research.md#r1-one-conversation-over-four-assistants-fr-001-fr-002-fr-008).

`general.go` is the new agent: a fixed prompt, `switch_work` and `search_guides`. It replaces
the help agent, and `IOT_HELP_AI_ENABLED` goes on switching it. Its answers keep citations to
approved excerpts, and a usage question the guides do not cover still gets "not in the
guides". The loop in `rememberedloop.go` gains the
switch, the cost check after each step and cache marks. `catalogue.go` gains cached prices.

**Portal.** `src/assistant/Conversation.tsx` draws any conversation, with a renderer for each
kind of content (questions, profile proposal, adapter proposal, automation proposal,
citations). These are taken out of `AssistantPanel`, `OnboardingAssistant`,
`WorkflowAssistant` and `HelpPanel`, then those bodies are removed.

- Full page: `organizations/:org/assistant/:conversation?`, first in the side menu, with the
  list, search and start page.
- Docked: the Ask tab. **Open full page** and **Dock** keep the conversation, the draft and
  the stream, because one provider in the shell holds them.
- The automation editor registers its draft and a way to apply one, instead of a place to
  draw the conversation.
- The setup steps beside a full-page onboarding conversation are the adapter page's own
  component and data.
- What needs attention comes from the overview, alerts and adapter reads the portal has.
- The message box names the provider and what is sent to it, in both places.

### Step 2: the page and live questions (story 3)

Pages publish their context through `usePageContext`: Devices (ticked rows, filters), a
device, alerts, dashboards (period), adapters and the telemetry viewer. The panel says what
it sees, with a remove button for each item and **Stop sharing this page**. Mentions use
`SearchableSelect`. The reading tools call the agents' functions. The organization's switch
sits in Settings → AI apps, off, naming the provider before it is turned on. Each answer has
**What this used**, listing devices, readings, period and detail, taken from the tool calls.

### Step 3: comparison (story 4)

The runtime's summary, the API's comparison, then the `compare` tool. It stores the chart and
table as soon as it has them, so they appear while the text is still being written. The
portal draws views with `PanelBody` and a time control; changing the period reads again and
notes when the text above was written for another one. The table names its limit and lets
the person change it; one the assistant chose is marked as its assumption. Every chart has a
text summary and a table behind it. The table's data downloads as CSV, and
**Open in measurement history** carries the device, reading and period. The figure check of
[R5](research.md#r5-making-sure-figures-come-from-the-platform-fr-022-sc-002) runs before a
reply completes.

### Step 4: dashboards (story 5)

Get and save move from `domain/agents` to `domain/dashboards`, with the agent tools' answers
unchanged. The panel rules are ported to Go against the shared fixture. The dashboard opens
beside a full-page conversation through `DashboardGrid`, with its access stated, what was
left out, and **Undo this change**.

### Step 5: guidance (story 6)

Tours and news in the guides, `data-guide` marks on controls, a marker component in the kit,
and a lint check that every named control exists.

## Delivery

| PR | Contents | Needs |
| --- | --- | --- |
| 1 | These documents, ADR-067 and ADR-068, the constitution's wording, roadmap | |
| 2 | API: subjects, the migration, one list with search and rename; same behaviour | 1 |
| 3 | API: the general agent, switching, caching and prices, evidence, activity | 2 |
| 4 | Portal: one conversation, full page and docked; old bodies removed | 3 |
| 5 | Removal: old request fields, the separate telemetry answer | 4 released |
| 6 | API: the readings switch, page context, reading tools | 3 |
| 7 | Portal: page context, mentions, the switch, attention, what an answer used | 4, 6 |
| 8 | Runtime summary, API comparison, the agent tool `compare_measurements` | 1 |
| 9 | `compare`, `show_panel`, views, the figure check, and the portal's side | 7, 8 |
| 10 | API: dashboards from a conversation, panel rules, unmet requests | 9 |
| 11 | Portal: the dashboard beside the conversation, confirm, undo | 10 |
| 12 | Guides: tours and news, the marker, the lint check | 4 |
| 13 | The first tours: share a dashboard, add an alert, connect a device | 12 |

No pull request is stacked on an open one. PR 4 is not released until every acceptance case
of the four assistants passes (SC-001). A release with PR 8 updates the runtime before the
API. PR 5 waits until portals left open have reloaded.

Where each requirement is met:

| Requirements | PR |
| --- | --- |
| FR-001 to FR-005, FR-008, FR-019, FR-038 to FR-041; SC-001, SC-008 | 2 to 5 |
| FR-006, FR-007, FR-009 to FR-018; SC-005, SC-006 | 4, 6, 7 |
| FR-020 to FR-028; SC-002, SC-004 | 8, 9 |
| FR-029 to FR-034; SC-003, SC-007 | 10, 11 |
| FR-035 to FR-037 | 12, 13 |

The owner is needed for two checks no test replaces: five people trying it (SC-007), and a yes
to the cost of each run of the question set.

## Risks

- **Onboarding gets worse.** Its prompt, tools and memory do not change, and quickstart 2
  runs its four cases before PR 4 is released.
- **The wrong subject is chosen.** The model can switch once, and the reply shows what it
  works on. The first two weeks' switches are read from `assistant_activity`.
- **A reply takes too long.** Its job stops after 120 seconds, while onboarding's own limit is
  150, so a slow onboarding reply can already be cut off today. PR 3 makes every kind's limit,
  and a switch, fit inside the job's.
- **The shared daily allowance runs out.** Analysis uses it faster, and one organization can
  use it all. The spec leaves separate allowances out; raise the limit or plan them before
  readings are turned on widely.
- **Long ranges are slow.** The summary scans every reading. It is measured in PR 8, and a
  range that takes too long is refused with a shorter one offered.

## Project Structure

```text
specs/045-unified-assistant/
├── spec.md, plan.md, research.md, data-model.md, quickstart.md, tasks.md
├── contracts/{api,assistant-tools,runtime-summary,guides}.md
└── checklists/{requirements,parity}.md
apps/api-go/database/platform/          migrations, one per step
apps/api-go/domain/assistant/           subject.go, general.go, general_prompt.txt, context.go,
                                        views.go, figures.go, activity.go (new); conversations.go,
                                        messages.go, replies.go, rememberedloop.go, catalogue.go
apps/api-go/domain/devices/comparison.go
apps/api-go/domain/dashboards/          tools.go, suggestions.go
apps/api-go/domain/help/                tours and news
apps/api-go/resources/help/*.md
services/runtime/internal/storage/summary.go, internal/app/http.go
contracts/openapi/openapi.json, contracts/agents/go-tools.json
packages/api-client/src/{assistant,help,telemetry}.ts
packages/ui/src/components/             comparison-table.tsx, guide-marker.tsx, with stories
apps/portal/src/assistant/              Conversation.tsx, AssistantPage.tsx, content/, views/
apps/portal/src/panel/context.tsx, src/help/HelpPanel.tsx, src/automation/WorkflowAssistant.tsx
apps/portal/e2e/assistant*.spec.ts
tooling/verify-assistant-answers.mjs
docs/features/{assistant,dashboards,agents}.md
```

## Complexity Tracking

No principle is broken. Accepted on purpose: subjects add a level between a conversation and
its replies. Without it, either four prompts merge into one that must be tuned again, or a
person's history stays in pieces.
