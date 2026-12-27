# Implementation Plan: Platform Features Managed in the Admin App

**Branch**: `spec/049-admin-feature-switches` | **Date**: 2026-12-25 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/049-admin-feature-switches/spec.md`

## Summary

Ten server settings become platform settings that a super administrator changes in the
admin app. A new `public.platform_settings` table holds saved values; a new API package
answers the effective value, saved over server, and is the only reader of the server
value, so every existing read has to go through it ([research R2](research.md#r2-move-the-server-values-out-of-the-way-of-the-call-sites)).
The admin app gets a **Platform features** page, and the portal and admin apps ask the
API for the platform's name and map style before they first draw. The decision is
[ADR-075](../../docs/adr/ADR-075-platform-settings-in-the-admin-app.md).

## Technical Context

**Language/Version**: Go 1.27 (Laravel Go), TypeScript with React 19

**Primary Dependencies**: Laravel Go web, database and queue; TanStack Query; `@iot-os/ui`

**Storage**: PostgreSQL, one new table in `public` ([data model](data-model.md))

**Testing**: Go feature tests on a throwaway TimescaleDB with contract checking; Vitest
and Playwright for the web apps; release tooling tests in `tooling/release`

**Target Platform**: the single-node release and the local Compose stack

**Project Type**: web application with API, admin and portal

**Performance Goals**: a change is in effect within 10 seconds (FR-009); reading the
settings adds about one small query in each process every 5 seconds, plus one for each
command to a building

**Constraints**: an upgrade changes no behaviour (FR-008); no restart

**Scale/Scope**: ten settings, a handful of super administrators

## Constitution Check

| Principle | Assessment |
| --- | --- |
| I. Control plane owns intent | Pass. Only the API reads or writes; the runtime is untouched. |
| II. Immutable versions | Pass. Writing to buildings redeploys applied revisions, as the organization switch does. |
| III. Tenant isolation | Pass. The table holds no tenant data and no tenant route changes. Tests show that organization and platform administrators are refused, and that organization switches still apply. |
| IV. Contracts first | Pass. OpenAPI, `packages/api-client` and the ported hashes change with each operation. |
| V. AI proposes, people approve | Pass. The routes take a browser session only; no agent or assistant tool is added. The assistant stays off by default and everything works without it. |
| VI. Show uncertainty | Pass. A setting that is on but cannot work says so. An unreadable setting is off, never guessed on. |
| VII. Durable messaging | Pass. No new messages; the follow-up of a mid-deployment source is the existing job. |
| VIII. One design system | Pass. The page uses `Panel`, the kit's switch and confirm dialog; the guardrails run. |
| IX. Done means verified | Pass. Each pull request is verified in the rebuilt stack ([quickstart](quickstart.md)). |

Re-checked after design: unchanged. No violation to justify.

**ADRs**: ADR-075 (Proposed) amends ADR-018, ADR-033 and ADR-056, and reverses spec 010's
choice to keep the assistant's switch on the server. It becomes Accepted with the last
pull request.

## Project Structure

### Documentation

```text
specs/049-admin-feature-switches/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── contracts/platform-settings.md
├── quickstart.md
└── tasks.md
```

### Source Code

```text
apps/api-go/
├── database/platform/                 # the table's migration
├── support/settings/settings.go       # server values move to Settings.Server
├── support/platformsettings/          # new: saved values, effective values, cache
├── domain/platformsettings/           # new: the operations, prerequisites, audit
├── domain/branding/                   # public platform answer; address runtime-config
├── domain/adapters/, domain/devices/  # fresh read for writing to buildings
├── domain/agents/, domain/signin/, domain/assistant/, domain/organizations/, domain/integrations/
├── commands/release.go                # effective values in release checks
└── tests/feature/platform_settings_test.go
apps/admin/src/pages/PlatformFeaturesPage.tsx
apps/portal/src/main.tsx, apps/admin/src/main.tsx
packages/api-client/src/
contracts/openapi/openapi.json
tooling/release/manage.py
```

**Structure Decision**: two new API packages. `support/platformsettings` reads, so both
`support/` and `domain/` may use it; `domain/platformsettings` changes, and may import
the domains a change touches.

## Delivery

Documents first (this spec, plan and tasks with ADR-075). Then five pull requests, each
from `main` after the one before has merged; none is stacked.

| PR | Delivers | Behaviour change |
| --- | --- | --- |
| 1 | Table, `support/platformsettings`, server values moved, every read converted, release checks | None |
| 2 | Operations, admin page, agents, partner connections and sign-in apps, keys at deploy (US1) | First visible |
| 3 | Assistant and answers about the portal (US2) | |
| 4 | Writing to buildings (US3) | |
| 5 | Name, website, map style, return addresses; web apps ask the API (US4); docs close-out, ADR accepted | |

PR 2 is the smallest release worth shipping: it removes the pain that started this.

## Risks

- **A read that skips the saved value.** Moving the fields makes the compiler find them;
  PR 1 changes nothing else.
- **Control of equipment moves to super administrators.** Guarded by two-step sign-in, a
  confirmation, the activity log and the two inner switches (ADR-075).
- **A stale cached "on".** Bounded at 5 seconds, and not used for writing to buildings.
- **Releases.** `manage.py` reads the same environment file for its own checks; PR 2 and
  PR 4 change the checks that assume the file is the truth.

## Complexity Tracking

No violations.
