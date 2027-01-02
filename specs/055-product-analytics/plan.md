# Implementation Plan: Product Analytics

**Branch**: `spec/055-product-analytics` | **Date**: 2026-12-30 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/055-product-analytics/spec.md`

## Summary

The portal records a fixed list of activities on dashboards and alerts. It gives them to the
platform's API, which checks who allowed it and what is in them, and sends them to PostHog.
The browser never contacts PostHog. A super administrator turns it on for a deployment, an
administrator for an organization, and each person for themselves. The decision is
[ADR-085](../../docs/adr/ADR-085-product-analytics-through-the-api.md); the reasons are in the
[research](research.md).

## Technical Context

**Language/Version**: Go 1.27 (Laravel Go v0.5), TypeScript with React 19

**Primary Dependencies**: none new. Laravel Go's HTTP client and background work; TanStack
Query; `@iot-os/ui`

**Storage**: PostgreSQL, four columns and four platform settings ([data model](data-model.md)).
Activity is not stored

**Testing**: Go feature tests on a throwaway TimescaleDB with contract checking and the
framework's fake HTTP client; Vitest and Playwright for the web apps

**Target Platform**: the single-node release and the local Compose stack

**Project Type**: web application with API, admin and portal

**Performance Goals**: a batch is answered in under 50 ms at the 95th percentile, without
waiting for PostHog; no page becomes usable later (SC-005)

**Constraints**: off after an upgrade (FR-001); nothing in the browser's storage (FR-015); no
free text can be sent (FR-012)

**Scale/Scope**: 21 activities in two modules; up to 1 million a month

## Constitution Check

| Principle | Assessment |
| --- | --- |
| I. Control plane owns intent | Pass. The portal talks only to the API. The runtime is untouched. |
| II. Immutable versions | Not concerned. |
| III. Tenant isolation | Pass. The route checks membership first and the API writes the organization itself. Tests prove that a member of one organization cannot record in, read or change the choice of another. |
| IV. Contracts first | Pass. The list is a contract with one source, checked on both sides. OpenAPI, `packages/api-client` and the ported hashes change with each operation. |
| V. AI proposes, people approve | Pass. The routes take a browser session only; no agent or assistant tool is added. |
| VI. Show uncertainty | Pass. A switch that is on without its key says "on, but not working". `accepted` is documented as checked, not stored. |
| VII. Durable messaging | Justified below: activity is lost when it cannot be sent. |
| VIII. One design system | Pass. `Panel`, the kit's switch and `Alert`; the guardrails run. |
| IX. Done means verified | Pass. Each pull request is checked in the rebuilt stack ([quickstart](quickstart.md)). |

Re-checked after design: unchanged.

**ADRs**: ADR-085 (Proposed) becomes Accepted with the last pull request. It relates to
ADR-075, whose "environment value is the default" does not apply to these four settings.

## Project Structure

### Documentation

```text
specs/055-product-analytics/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── contracts/api.md          # the platform's API
├── contracts/activities.md   # the list of what may be recorded
├── contracts/posthog.md      # what is sent
├── quickstart.md
└── tasks.md
```

### Source Code

```text
contracts/analytics/v1/activities.json   # new: the list
apps/api-go/
├── database/platform/                   # four columns
├── support/platformsettings/            # four keys
├── domain/platformsettings/             # key, region and address rules; prerequisite
├── domain/analytics/                    # new: the list, the rule, choices, receiving, sending
├── domain/administration/, domain/brands/   # organization's choice; branded_at
├── domain/authentication/account.go     # /me
├── domain/devices/alertdelivery.go, alertpush.go   # ?via=
└── tests/feature/product_analytics_test.go
apps/admin/src/pages/PlatformFeaturesPage.tsx, components/PreferenceDialog.tsx
apps/portal/src/analytics/               # new: typed list, sender, notice, switches
apps/portal/src/dashboards/, src/alerts/, src/automation/AlertMute.tsx, src/devices/DeviceActions.tsx
packages/api-client/src/
tooling/analytics/receiver.py            # new: prints what the local stack sends
docs/features/product-analytics.md, docs/ops/product-analytics.md
```

**Structure Decision**: one new domain package holds the rule and the list, so nothing else
decides whether to record. In the portal, one module holds the sender. Screens call
`track(name, details)` and know nothing about switches.

## Delivery

Documents first (this folder with ADR-085). Then five pull requests, each from `main` after
the one before has merged; none is stacked.

| PR | Delivers | What people see |
| --- | --- | --- |
| 1 | The four settings and their admin page (US1) | A switch for super administrators; nothing records yet |
| 2 | The list, the choices, `/me`, receiving and sending in the API (US2) | Nothing |
| 3 | The portal's sender, notice and switches, with no activity (US2) | The notice and switches, where it is on |
| 4 | Dashboards (US3) | Nothing more |
| 5 | Alerts, with `via` on email and push links; documents closed, ADR accepted (US4) | Nothing more |

**Not turned on for customers before PR 4** and the conditions in the spec's assumptions: the
EU project and its agreement, the published privacy notice, and the legal check for Europe.
The switch's text says what is recorded, so PRs 4 and 5 update it.

PR 5 should be released before the first release of
[spec 053](../053-alert-escalation/spec.md), whose work also changes the alert email and push.
Whichever merges second takes the other's change along.

After four weeks, the owner answers the eight questions from the saved charts; after eight,
SC-007 decides whether onboarding follows.

## Risks

- **Something personal is sent.** No kind of detail can hold free text, the API refuses what
  is not on the list, and a test sends every activity and searches what leaves.
- **People are recorded who said no.** One function holds the rule, every batch goes through
  it, and a table of tests covers each combination.
- **The portal looks broken because analytics is.** The sender has its own request method; a
  browser test runs dashboards and alerts with it failing.
- **A wrong key looks right.** PostHog answers `200`. The admin page says to check PostHog's
  live view; the operations page has the step.
- **Charts mislead.** Activity is lost and numbers are small. The operations page compares
  finished work with the platform's own records (SC-004).
- **Two features change the same alert messages.** See above.

## Complexity Tracking

| Departure | Why it is needed | Simpler alternative rejected because |
| --- | --- | --- |
| VII: activity is sent once and may be lost | It describes use and changes nothing. Durable delivery would store people's activity in the platform's database and put PostHog's outages into its queue | Queued jobs write a row for each batch and compete with billing and device moves for the `default` queue |
