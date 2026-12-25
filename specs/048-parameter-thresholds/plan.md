# Implementation Plan: Parameter Thresholds and Threshold Alerts (Spec 048)

**Branch**: `spec/048-parameter-thresholds` | **Date**: 2026-12-24 | **Spec**: [spec.md](spec.md)

**Input**: spec 048, with the owner's decisions of 2026-12-24.

## Summary

An organization sets **thresholds** on a profile's parameter, or on one device. The API keeps
them and sends each device what it should watch. The runtime judges readings and counter use
with one evaluator and reports changes of level; the API turns them into one alert per
device, reading and side in the inbox that exists. Dashboards follow the same thresholds. The
assistant proposes them and a person saves.

Decision record: [ADR-074](../../docs/adr/ADR-074-parameter-thresholds.md), amending ADR-058.
Choices and what else was considered: [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27 (`apps/api-go`, `services/runtime`), TypeScript / React 19
(portal)

**Primary Dependencies**: existing only

**Storage**: PostgreSQL: `threshold_sets`, `threshold_mutes`, `device_thresholds`,
`alert_history`, `threshold_offer_dismissals`, columns on `automation_alerts`; runtime
`device_thresholds`, `threshold_states` ([data-model.md](data-model.md))

**Testing**: Go tests on PostgreSQL for both services, the runtime's with NATS; shared
evaluator fixtures; Vitest and Playwright (mocked API, axe) for the portal; the
[quickstart](quickstart.md) on the rebuilt stack

**Target Platform**: the single-node Compose deployment

**Project Type**: web application, control plane and runtime

**Performance Goals**: a level alert within 30 s of its hold completing, a counter alert
within 5 minutes, saved thresholds in force within 1 minute (SC-003, SC-004)

**Constraints**: a device with no thresholds costs the evaluator no database work; a counter
check reads minutes of data, not a period; preview at most 50 devices and 20 s

**Scale/Scope**: designed for 10,000 devices with thresholds; 13 pull requests in 6 steps

## Constitution Check

| Principle | Status |
| --- | --- |
| I. The control plane owns intent | Pass. The API keeps thresholds and pushes documents; the runtime never asks about a reading. The preview runs in the runtime because the API must not evaluate. |
| II. Immutable versions, explicit activation | Pass, with a note. Thresholds are settings, not a published version: saving one is the person's activation. Desired and applied are stored apart and fenced by a revision. ADR-074 records it. |
| III. Tenant isolation | Pass. Every set, document and alert carries its organization; tests cover another organization and a member without the permission. |
| IV. Contracts first | Pass. Three new internal contracts, the state property and push v2, each with fixtures in the pull request that uses it; `openapi.json` with `packages/api-client`. |
| V. AI proposes, people approve | Pass. The assistant only proposes; offers call no model; everything works with it off. |
| VI. Show uncertainty | Pass. Silence pauses timers and clears nothing; counter use with gaps is a floor; "not yet in force" is shown. |
| VII. Durable, idempotent messaging | Pass. Event ids are derived; the projector applies each once. Period state is replaced each period; history goes with its alert. |
| VIII. One design system | Pass. One editor from `@iot-os/ui` parts, reused; new kit components get stories. |
| IX. Verified where it runs | Pass. The quickstart on the rebuilt stack for each step. |

Checked again after the design: unchanged. Nothing for Complexity Tracking.

## Design

Each step is released alone. Every pull request starts from `main`, updates help and feature
docs for what it changes (FR-048), and ticks its tasks.

### Step 1: thresholds and dashboards (stories 1, 6, 7)

- **PR 1, API.** Tables, `Threshold.manage`, save, read, effective read, delete, validation,
  activity log. No alerting yet.
- **PR 2, portal.** One thresholds editor, in a **Thresholds** tab of the profile page and on the
  device page (override);
  panels that follow, with level colours (Stat, Gauge, Table, time series, state history).
  No **Alert** switch yet.
- **PR 3, panel editor.** Thresholds as a table, edited in a dialog from a panel as well as
  on the profile page; **Use for this reading** turns a panel's own ranges into the
  reading's, asking for no level.

### Step 2: alerts on numbers and states (stories 2, 4)

- **PR 4, runtime.** Documents, the threshold reader, the evaluator with its fixtures, hold
  tick, transitions, acknowledgement, state snapshot.
- **PR 5, API.** Reconciler and sweep, in-force status, projector, alert kind in inbox,
  detail, history and device rows, allowance, deactivation, move and organization deletion.
- **PR 6, portal and preview.** **Alert** switch, hold and margin, in-force status, alert
  pages, and the 7 day preview on request (runtime call, API operation, editor).

PRs 4 and 5 are released together ([order](contracts/runtime.md#order-of-release)).

### Step 3: telling people (story 3)

- **PR 7, API.** Delivery split into core and kinds; recipients, bell, email, push v2 (with
  the portal's service worker), preference, mute, summaries.
- **PR 8, portal.** Recipients, mute and the preference.

### Step 4: counters (story 5)

- **PR 9, runtime.** Periods, totals, late readings, rollover, counter preview.
- **PR 10, API and portal.** Period limits in the editor, current use, alerts per period,
  limits on Consumption panels whose bars match the period.

### Step 5: the assistant (story 8)

- **PR 11.** Tools, proposal, card with scope and preview on request, prompts, help, a set
  of recorded requests.

### Step 6: offers (story 9)

- **PR 12, API and portal.** Offer and dismissal; setup completion, discovery run, device
  page.
- **PR 13, assistant.** The question while drafting a profile; the offer's **Suggest
  thresholds**. Then the walk through the whole quickstart, and the freeze.

## Risks

| Risk | What we do |
| --- | --- |
| Delivery is built around automations; splitting it could disturb their mail and push | PR 7 first moves code with the existing tests unchanged, then adds the new kind |
| A second reader of telemetry adds load | it skips devices without thresholds before touching the database; measured in PR 4 with the simulators |
| Recalculating a long period after late readings is heavy | at most once a minute per meter; measured in PR 9 |
| A save on a large profile writes a document per device | the reconciler works in batches and shows how many have it |

## Project Structure

### Documentation (this feature)

```text
specs/048-parameter-thresholds/
├── spec.md, plan.md, research.md, data-model.md, quickstart.md
├── contracts/        api.md, runtime.md, evaluation.md, assistant.md
├── checklists/
└── tasks.md          from /speckit-tasks
```

### Source Code

```text
apps/api-go/domain/thresholds/     sets, validation, reconciling, offers
apps/api-go/domain/devices/        projector, alert reads, delivery, moves
apps/api-go/domain/assistant/      thresholdtools.go, proposal section
apps/api-go/database/platform/     one new file per pull request that changes tables
services/runtime/internal/thresholds/   evaluator, periods, preview
services/runtime/internal/{app,storage}/  reader, tick, tables, events
contracts/internal/                new control and event schemas
apps/portal/src/thresholds/        editor, offer card
apps/portal/src/{dashboards,alerts,devices,profiles,assistant}/
packages/api-client/src/thresholds.ts
```

**Structure Decision**: a `thresholds` domain in the API and a package in the runtime, so the
feature reads in one place; alerts and delivery stay where alerts are.

## Complexity Tracking

None.
