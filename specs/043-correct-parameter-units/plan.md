# Implementation Plan: Profile Migration and Unit Correction (Specs 042 and 043)

> Written while the API had two builds. Since [ADR-065](../../docs/adr/ADR-065-php-retired.md)
> there is one, in Go: migrations go in `apps/api-go/database/platform`, and operations in
> `contracts/openapi/openapi.json`.

**Branch**: `spec/unit-correction` | **Date**: 2026-12-19 | **Spec**:
[spec 043](spec.md), with [spec 042](../042-migrate-devices-to-profile-version/spec.md)

**Input**: specs 042 and 043, planned together (owner, 2026-12-19). Spec 042's open
questions follow its recommendations; spec 043's follow its stated defaults.

## Summary

Two features that share one engine:

- **Move a profile's devices to a version (spec 042).** One confirmed action moves the
  active devices on older versions to the latest one. Each device gets an ordinary
  activation; running automations and geofences are rebound and keep running.
- **Correct a unit (spec 043).** A correction publishes a revision that differs from the
  active one only in one parameter's unit, then runs the same migration. A correction
  record tells the runtime which configurations carry the wrong label, so every read of
  history, latest values, counters and the stream shows the corrected unit, and the
  runtime's binding checks accept it. Dashboards get a new revision with the corrected
  unit; automations' bindings and conversion nodes move to it. No stored number
  changes.
- **Display units (spec 043, P2 and P3).** A panel source may show another unit of the
  same quantity, converted with the shared units catalogue; an organization may set
  preferred units for new panels.

Decisions are in [research.md](research.md) (R1 to R14), records in
[data-model.md](data-model.md), interfaces in [contracts/](contracts/), and the checks
to run in [quickstart.md](quickstart.md).

## Technical Context

**Language/Version**: Go 1.27 (`apps/api-go`, Laravel Go; `services/runtime`), PHP 8.4 /
Laravel 13 (schema migrations only, ADR-060), TypeScript / React 19 (portal)

**Primary Dependencies**: existing only: Laravel Go queue and database, the runtime's
storage (PostgreSQL 17 + TimescaleDB), TanStack Query and Table, `@iot-os/ui`

**Storage**: new tables `device_profile_migrations`, `device_profile_migration_items`,
`parameter_unit_corrections` (public, PHP migrations); new column
`organizations.preferred_units`; new runtime table `device_runtime.unit_corrections`
(runtime schema). Dashboard sources gain `display_unit` inside the existing JSON.

**Testing**: Go feature tests on PostgreSQL for the API (`apps/api-go/tests/feature`,
fake runtime, jobs run from `api_go.jobs`); runtime storage integration tests for the
overlay (`history`, `increase`, `latest`, DAG binding checks); contract registry tests
for the new control message; Vitest for conversion and panels; Playwright (mocked API)
for the profile page, confirmation, run progress, the editor's two choices and display
units; a new `tooling/verify-profile-migration.mjs` that drives the quickstart against
the simulator stack

**Target Platform**: the Compose dev stack with the Go API overlay; the single-node
release (Go build)

**Project Type**: web application plus services

**Performance Goals**: a 100-device migration or correction finishes in under
2 minutes with every device online (SC-001 of 043); history reads with the overlay stay
within 10% of today's time on a parameter with a year of readings

**Constraints**: at most 50 activations awaiting the runtime at once (R3); 500 devices
per run (spec 042); no rewrite of stored readings, published artifacts or
configurations; the runtime ships before the API sends the new message (unknown
control messages are permanent errors, `application.go:1034`)

**Scale/Scope**: 9 pull requests; 4 PHP migrations; 1 runtime table; about 12 API
operations; 1 control message, 1 integration event; about 8 portal components; 2 ADRs
(061 proposed with the spec, 062 with this plan)

## Constitution Check

*Checked before research and again after the design below.*

| Principle | Status |
| --- | --- |
| I. Laravel owns intent; Go executes | Pass. The API (Go build, the Laravel-style control plane) owns runs, corrections and rewrites; the runtime only stores the overlay it is sent and applies it in reads and checks. The API still never reads `device_runtime` tables. |
| II. Immutable versions, explicit activation | Pass, and the reason for the design. No published artifact or configuration is rewritten: a correction is a new revision, every device moves by an activation the runtime acknowledges, generations fence every change. The overlay labels readings; it changes no definition. |
| III. Tenant isolation | Pass with tests. Runs, items, corrections and preferred units are organization-scoped; a correction covers only configurations of that organization's devices (and the account's moved successors, spec 031). Tests prove another organization's history is untouched. |
| IV. Contracts first | Pass. New operations go under the supplements' `go_operations` (ADR-060) with `packages/api-client` in the same PR; the control message joins `contracts/internal/catalogue.json` with schema, fixture and cases; the integration event joins the envelope; dashboards' `display_unit` joins the dashboard contract. |
| V. AI proposes, people approve | Pass. Neither the assistant nor agents can start a migration or a correction; agent dashboard drafts may use preferred units. |
| VI. Show uncertainty | Pass. Items show requested until the runtime answers; skipped and failed items keep reasons; a corrected reading says it was corrected in exports and the integration API. |
| VII. Durable, idempotent messaging | Pass. Runs start once per operation uuid; the control message is idempotent (upsert by parameter and configuration, ordered by sequence); the settle hook matches operations by generation. |
| VIII. One design system | Pass. Run results use `CollectionPage`/`DataTable`; `Status`/`statusOf` for item states; confirmations use the kit's dialog; display units sit in the existing panel editor. |
| IX. Verified where it runs | Pass. Each PR rebuilds its containers and runs its quickstart scenario against the simulator stack. |

Two ADRs: **ADR-061** (correct a published unit; display units) is in the spec PR.
**ADR-062** (carry command grants across a profile migration) comes with this plan.

## Design

### Runtime (`services/runtime`)

- `device_runtime.unit_corrections` in `storage/schema.sql`; a handler for
  `parameter.unit-corrected.v1` in `handleControl` that upserts rows (higher sequence
  wins).
- Reads apply `COALESCE(c.unit, reading->>'unit')`: `History`, `HistoryRecords`,
  `StateHistory`, `CounterIncrease`, `Latest`, `LatestAcross`, `LatestBatch`
  (`storage/store.go`), the committed event and stream projections, and the carried
  latest reading (`app/http.go`).
- `checkDAGBindings` and the per-evaluation binding check compare units after the
  overlay (R8).
- Tests: a parameter with readings before and after a correction reads as one series,
  one counter range, one latest; a binding in the corrected unit deploys on an unmoved
  device; conversion tables agree with the catalogue (R10).

### API (`apps/api-go`)

- **Migration runs** (`domain/devices/profilemigrations.go`): preview (devices by
  version, skips by reason, automations and geofences that continue or stop, version
  changes, incoming conversions), start, read, retry; job `MigrateProfileDevices`;
  retarget-and-activate helper (R2); settle hook in `deploymentAnswer` (R3); activity
  log `device_profile.migration.*`. Devices list filter `profile_revision`.
- **Carrying automations and geofences** (R4, R6): shared binding rewrite lifted from
  `devicemoves/apply.go`; workflow revision `origin` `migration` or `correction`;
  `DeployForMove` with carried grants; geofence rebinding through
  `RequestGeofenceDeployment`.
- **Corrections** (`domain/profiles/corrections.go`): preview (everything the
  migration preview shows, plus dashboards and panels, conversion nodes to review,
  calculations, adapters with unit-writing decoders, location rules that block it),
  start (R5 revision, `parameter_unit_corrections` row, control message for covered
  configurations, then a migration run of kind `correction`), read; dashboard revisions
  with origin `correction` (R9); activation path sends coverage for configurations
  compiled on older revisions (R7); integration event (R14); activity log
  `device_profile.unit_corrected`.
- **Display and preferred units**: dashboard `checkSource` accepts `display_unit`
  (same quantity); `checkSource` applies corrections (R9); organization
  `preferred_units` read and update.

### Portal (`apps/portal`, `packages/ui`)

- Profile page: **Move devices to version *N*** with counts by version, the
  confirmation (changes, counts, links to the filtered Devices list in a new tab,
  automations that continue or stop), run progress and per-device results with retry.
- Parameter editor: changing a published unit offers **Correct the label** and
  **Convert new readings**; the correction confirmation (example reading before and
  after, counts by kind, items to review); the result.
- Devices list: profile version filter.
- Panels: display unit per source; `packages/ui/lib/units.ts` converts values, axes,
  tooltips, limits, bands and gauge ranges; limits typed in a display unit are stored
  in the parameter's unit.
- Organization settings: preferred units.

### Delivery

Pull requests, in order. Each merges only when its checks pass and its quickstart
scenario runs against the stack.

1. **Documents**: specs 042 and 043, this plan, research, data model, contracts,
   quickstart, ADR-061 and ADR-062 (this PR, #554).
2. **Runtime overlay**: `unit_corrections`, the control message and its contract, reads
   and binding checks. Ships before any API change sends the message.
3. **Migration runs API** (042 US1, US2): tables, preview, start, read, retry, job,
   settle hook, devices filter, activity log, api-client.
4. **Carrying automations and geofences** (042 US3): binding rewrite, carried grants
   (ADR-062), geofence rebinding.
5. **Migration portal** (042): offer, confirmation, progress, results, devices filter.
6. **Correction API** (043 US1, US2): revision from the active artifact, correction
   record, coverage messages, dashboard revisions, conversion-node rewrite, integration
   event.
7. **Correction portal** (043 US1, US2): the editor's two choices, confirmation,
   result; the refusal text names both choices.
8. **Display units** (043 US3): shared conversion, `display_unit` in the dashboard
   contract and check, panels, conversion-table agreement tests.
9. **Preferred units** (043 US4): organization setting, new panels and agent drafts.

PRs 2, 3 and 8 do not depend on each other and can be built in parallel; 4 needs 3; 5
needs 3 and 4; 6 needs 2 and 4; 7 needs 6; 9 needs 8.

## Project Structure

### Documentation (this feature)

```text
specs/043-correct-parameter-units/
├── spec.md
├── plan.md              # this file (also plans spec 042)
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── api.md           # operations (Go-only, ADR-060)
│   └── messages.md      # control message, integration event, dashboard source
└── checklists/requirements.md
```

### Source Code (repository root)

```text
services/runtime/internal/
├── storage/schema.sql, store.go, dag.go      # overlay table, reads, binding checks
├── app/application.go, http.go               # control handler, carried latest
└── devices/committed.go, stream.go           # stream projections
apps/api-go/
├── domain/devices/profilemigrations.go       # runs, job, settle hook (new)
├── domain/devices/configwrites.go, movewrites.go, workflowdeploy.go
├── domain/profiles/corrections.go            # corrections (new)
├── domain/dashboards/definition.go, agents.go
├── domain/devicemoves/apply.go               # binding rewrite lifted out
├── routes/api.go
└── tests/feature/*_test.go
apps/api/database/migrations/                 # 4 schema migrations
contracts/
├── openapi/supplements/devices.yaml, device-profiles.yaml, dashboards.yaml, account.yaml
├── openapi/supplements/integration-events.yaml
└── internal/catalogue.json, internal/control/parameter-unit-corrected.v1.*
packages/api-client/src/                      # client methods and types
packages/ui/lib/units.ts                      # shared conversion (new)
apps/portal/src/profiles/, devices/, dashboards/, settings/
tooling/verify-profile-migration.mjs          # quickstart driver (new)
```

**Structure Decision**: existing domains only. Server work in `apps/api-go` and
`services/runtime`; schema in PHP migrations while PHP owns it (ADR-060).

## Complexity Tracking

No principle is broken. One cost is accepted on purpose: every reading read path in the
runtime joins the correction overlay. It is a small, indexed table keyed by parameter
and configuration, and PR 2 measures history reads with and without it.
