# Implementation Plan: A Laravel Go Build of the API

**Branch**: `spec/041-laravel-go-api` | **Date**: 2026-12-02 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/041-laravel-go-api/spec.md`

## Summary

A second application, `apps/api-go`, implements the API on Laravel Go. A stack is
built with one of the two; `IOT_API_BUILD=go` swaps the API, its six workers and the
scheduler for the Go ones, and nothing else in the stack changes. The PHP build stays
the default and the only one released
([ADR-057](../../docs/adr/ADR-057-laravel-go-api-build.md), Proposed).

The port is fenced by three mechanisms, built before any domain is ported:

1. **A claim.** One row says which application owns a database. Every API, worker and
   scheduler process of either kind checks it and refuses to run on a database it does
   not own. Changing the claim is the only way to change builds; it clears sessions
   and refuses while the other build still has unfinished work.
2. **A gate.** The Go application holds a list of the operations it has ported, each
   with a hash of the contract it was ported against. Anything not on the list, or
   whose contract has changed since, gets the one "not available in this build"
   response. The PHP API can keep moving without the Go build ever serving something
   stale.
3. **A progress check.** One tool classifies every contract operation and every other
   route as correct, wrong or not ported, from the gate list and from tests that
   validate each response against the contract. CI fails on "wrong".

Then the work goes in the order the spec's stories give: either build (US1), the
progress check (US2), a first slice with a measurement (US3) and a stop for the owner's
decision against SC-005, the remaining domains (US4), and the switch (US5).

This is a large port: about 71,000 lines of application code and 47,000 lines of tests
across 24 domains. The first three pull requests are a few weeks of work and produce
the evidence for the decision. The rest is months, and is not started before that
decision.

## Technical Context

**Language/Version**: Go 1.27.3 (the runtime's version, from `tooling/versions.env`)
for the new application; PHP 8.4 and Laravel 13 for the small additions to `apps/api`;
Node 22 for tooling

**Primary Dependencies**: `go.laravel.com` pinned exactly (v0.1.1 on 2026-12-02; Go's
`net/http` and pgx v5 underneath) and a JSON Schema validator for contract validation
in tests. Every other module is chosen in the pull request that needs it and recorded
under the review rule (research R12, R13)

**Storage**: the existing PostgreSQL 17 with TimescaleDB database. `public` and
`device_runtime` stay owned by the PHP and runtime migrations. A new schema, `api_go`,
holds the Go application's sessions, queue, cache, workflow state and migration
records

**Testing**: `go test` with the framework's test client against a database prepared by
the PHP and runtime migrations; every response validated against
`contracts/openapi/openapi.json`. The existing `tooling/verify-*` scripts, the portal
and admin Playwright suites and `./taskw devices:test`, unchanged, against either build

**Target Platform**: Linux containers (amd64 and arm64) under Docker Compose, as today

**Project Type**: web service beside an existing one, plus stack and CI tooling

**Performance Goals**: SC-005: on the four first-slice reads, at least twice the
requests per second of the PHP build under Octane, or the same load in under half the
memory, with no failed requests

**Constraints**: no client-observable difference from the PHP API; no schema change by
the Go application outside `api_go`; everything it writes readable by PHP; PHP-only
pull requests must not need changes to the port; nothing of the Go application in a
release before the switch; the runtime's module and its dependency versions untouched

**Scale/Scope**: 524 contract operations, 31 other routes, 24 domains, 37 console
commands, 18 queued jobs and notifications, about 20 scheduled tasks, 6 workers

## Constitution Check

*GATE: checked before research and again after design.*

| Principle | Verdict | Notes |
| --- | --- | --- |
| I. Laravel owns intent; Go executes | Pass | The principle divides duties, not languages. The Laravel Go application takes over the control plane's duties and no others: it ingests no telemetry and evaluates no rules. It is a separate module from the runtime and shares no code with it. |
| II. Immutable versions, explicit activation | Pass | Behaviour is ported, not changed; each domain's tests carry its version and activation rules over. |
| III. Tenant isolation everywhere | Pass, to be re-proved | Organization scoping is a middleware and a policy layer in the Go application. Every ported domain brings its cross-organization tests, and the leak test runs on a Go build (SC-006). |
| IV. Contracts first | Pass | The Go application conforms to the committed contract and cannot edit it. Two new cross-process shapes (build information, the not-available response) get schemas, fixtures and cases in `contracts/internal/build/`, registered in the catalogue. `packages/api-client` does not change. The API and the runtime still meet only through `contracts/`. |
| V. AI proposes, people approve | Pass | The assistant and agent domains are ported with their approval steps and tests. |
| VI. Show uncertainty; never invent state | Pass | An unported operation says so; it never returns an empty or guessed result (FR-004). |
| VII. Durable, idempotent messaging | Pass | Inbox ledgers, the outbox and the control claim are ported against `contracts/internal` cases; the claim guarantees one set of workers per database. |
| VIII. One design system | Not applicable | No interface changes. |
| IX. Done means verified where it runs | Pass | Each pull request rebuilds the stack in the build it touches and runs the checks there; tests run on PostgreSQL with TimescaleDB. |
| Engineering constraints: stack | Deviation, tracked | The stack line names Laravel 13 on PHP 8.4. A second, unreleased implementation exists while ADR-057 is Proposed. See Complexity Tracking. |
| Small, reviewable changes | Pass | Phases land as several pull requests, each based on `main` and never stacked. |

Re-checked after design: no new deviation.

## Design

Decisions and their reasons are in [research.md](research.md) (R1 to R17); shapes are
in [data-model.md](data-model.md) and [contracts/](contracts/).

### Choosing the build (`deploy/compose`, `Taskfile.yml`, `tooling/`)

- `IOT_API_BUILD` is `php` (default) or `go`. `./taskw` reads it and, for `go`, adds
  `deploy/compose/compose.api-go.yml` (and `compose.adapters.api-go.yml` when the
  adapters overlay is in use). The overlays replace only `build`, `command` and the
  environment names the Go application reads, on the existing service names: `api`,
  `automation-worker`, `webhooks-worker`, `default-worker`, `alerts-worker`,
  `assistant-worker`, `scheduler`, `adapter-worker`. Ports, networks, health checks
  and dependents are untouched (FR-003).
- A one-shot `api-migrate` service, from the PHP image, prepares the schema in both
  builds. In a PHP build the API container stops migrating on start, so the two builds
  prepare a database the same way (FR-014).
- `deploy/docker/api-go/Dockerfile` builds the Go image in stages with module and
  build caching, from the repository root so the pre-build step can read the contract
  and the PHP migrations.
- Release tooling (`deploy/release`, `tooling/release`) is not touched until Phase 13,
  and then behind a refusal: it will not assemble a Go release while the switch record
  is incomplete (FR-006, FR-025).

### The claim (`apps/api`, `apps/api-go`)

- A PHP migration creates the single-row table `api_build` and the empty schema
  `api_go` (data-model).
- `php artisan api:claim` and the Go application's `api:claim` set the row to their
  own application. A claim refuses while the other application has a process with a
  fresh heartbeat or unfinished queued work, unless `--clear` discards that work by
  name; on success it deletes the other application's sessions. `./taskw` runs the
  right claim when `IOT_API_BUILD` changes.
- Every process checks the row: the API at boot and on its readiness probe, workers on
  each loop, the scheduler on each tick. A process that does not own the database logs
  why and exits (FR-005, SC-010).
- `GET /health/build` on both applications reports the implementation, the schema it
  was built for and how many operations it serves
  ([contracts/build.md](contracts/build.md)).

### The Go application (`apps/api-go`)

- Created from the official skeleton with the Inertia front end removed. Domains
  mirror the PHP ones: `domain/<domain>/` holds that domain's handlers, models,
  policies, jobs and notifications; `support/` holds what several share.
- **Module**: its own Go module, outside the repository's `go.work`. `./taskw`, the
  image and CI run it with `GOWORK=off`, so the runtime keeps resolving its own
  dependency versions (research R2).
- **Pre-build step** (`tooling/api-go/prebuild.mjs`): writes the newest PHP
  migration's name and the hash of every contract operation into
  `apps/api-go/internal/buildinfo/`, ignored by git and embedded by the application.
  `./taskw`, the image and CI run it first; a build without it does not compile.
- **Schema**: the connection sets `search_path` to `api_go, public`. The
  application's own migrations create only its housekeeping tables, so they land in
  `api_go`; its database role cannot create or drop anything in `public`.
- **Schema check**: at boot the application compares the embedded migration name with
  the newest row in `public.migrations` and refuses to start on a difference, saying
  which side is newer (FR-016).
- **Response layer** (`support/api/`): one place for what must match PHP byte for
  byte: timestamps (UTC, six fractional digits), the paginator envelope, error bodies
  for 401, 403, 404, 419, 422 and 429, and rate-limit headers.
- **PHP forms** (`support/php/`): the class names PHP stores for polymorphic rows,
  and a codec for encrypted values PHP wrapped in its own serialization, read and
  written (FR-012, FR-013).

### The gate and the progress check (`apps/api-go`, `contracts/`, `tooling/`)

- `apps/api-go/conformance/ported.json` maps each ported `operationId` (or route
  name, for routes outside the contract) to the hash of its contract at the time of
  porting. The pre-build step recomputes the hashes from
  `contracts/openapi/openapi.json`; an operation that is absent or whose hash differs
  is closed.
- A middleware ahead of authentication answers closed operations with the
  not-available response ([contracts/not-available.md](contracts/not-available.md)).
- `php artisan contract:export` also writes `contracts/openapi/unlisted-routes.json`:
  every route the PHP API serves that the OpenAPI document does not describe. It is
  generated and drift-checked like the document itself, so the list of "everything"
  never depends on anyone remembering a route.
- The Go test client validates every response against the contract and records which
  operations were exercised and passed.
- `tooling/api-conformance.mjs` joins the contract, the unlisted routes, the gate
  list and the test record into the report
  ([contracts/conformance.md](contracts/conformance.md)). With `--stack <url>` it also
  asks a running build what it serves and probes closed operations for the
  not-available response.
- **CI**: a new `api-go` job runs when the Go application, its image, its tooling or
  the claim code changes, and nightly on `main`. It fails on any "wrong", on an
  operation leaving `ported.json` without being listed in the pull request's report,
  and on `gofmt`, `go vet`, `go mod tidy` drift or `govulncheck` findings, the same
  checks the runtime's job runs plus the last two. PHP-only pull requests do not run
  it and cannot break it: a contract change closes the affected operation in the next
  Go build instead.

### Tests (`apps/api-go/tests`, `tooling/api-go/`)

- `tooling/api-go/prepare-test-db` builds a template database with the PHP migrations,
  the runtime's migrations and the permission seed, then exports its schema for the
  framework's numbered test copies (research R8 has the fallback).
- An operation's tests are named for its `operationId`, so tests for a closed
  operation are skipped by name and reported as behind, not failed.
- Each domain's port carries tests equal to the PHP feature tests for it, including
  permission and cross-organization cases (FR-020). Mail and notification content is
  compared with fixtures exported from the PHP application.

### Order of the port

Read-only and self-contained domains first; the ones resting on young third-party
modules, or with no port at all, last. Each row is a phase in [tasks.md](tasks.md).

| Phase | Scope | Notes |
| --- | --- | --- |
| 1 | Either build | Claim, overlays, image, schema check, gate closed for everything |
| 2 | Progress check | Gate list, contract-validating tests, report, CI; sign-in, sign-out and own account as the first operations |
| 3 | First slice | Organization context, permissions, device list, latest measurement, dashboard; leak test; measurement. **Stop for the owner's decision (SC-005)** |
| 4 | Authentication | Two-step, passkeys, password reset, kept sign-ins, security mail; mail transport; activity log writer |
| 5 | Organizations | Administration, Authorization, Audit, Shared |
| 6 | Places and reference | Entities, Geospatial, Overview, Help, Connectivity |
| 7 | Devices | Devices, DeviceProfiles, Firmware, device moves |
| 8 | Runtime | The internal API, outbox and ledgers; `./taskw devices:test` on a Go build |
| 9 | Adapters | DeviceAdapters, adapter worker, webhook routes |
| 10 | Automation and alerts | Automation, Notifications, push, the automation and alerts workers |
| 11 | Dashboards and integrations | Dashboards, Integrations, the integration API and stream, webhooks worker |
| 12 | Agents and assistant | OAuth server, MCP, Assistant, assistant worker |
| 13 | Money and growth | Billing, SignUp, Support, Branding; scheduler complete; release image |
| 14 | Switch readiness | Soak, rehearsal, switch record; then the owner's decision |

### Delivery

- **Documents**: this plan, the spec, the tasks and ADR-057 merge first, in one pull
  request. Merging it accepts the plan up to the Phase 3 stop.
- **Pull requests**: one per phase at least; a phase with several domains lands one
  domain per pull request. Each is based on `main`, opened after the one before it
  merges, never stacked. Each leaves the default build's CI unchanged and the `api-go`
  job green.
- **Verification**: a pull request that changes the Go application rebuilds the stack
  with `IOT_API_BUILD=go` and exercises what it ported there; one that changes PHP
  code rebuilds the default stack as usual.
- **The stop after Phase 3** is real: `measurements.md` goes to the owner with the
  SC-005 verdict, and Phase 4 starts only on their word. If the verdict is no, the Go
  application and its tooling are removed in one pull request and ADR-057 is marked
  rejected.
- **The switch** is a pull request of its own, outside these tasks: it accepts
  ADR-057, amends the constitution's stack line, moves contract generation and schema
  ownership, and marks ADR-038 superseded.

## Project Structure

### Documentation (this feature)

```text
specs/041-laravel-go-api/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── build.md
│   ├── not-available.md
│   └── conformance.md
├── checklists/requirements.md
├── measurements.md          # written in Phase 3
├── switch-record.md         # written in Phase 14
└── tasks.md
```

### Source Code (repository root)

```text
apps/api/                              # PHP: small additions only
├── database/migrations/               # api_build table, api_go schema
├── app/Support/Build/                 # claim, process guard, build information
└── app/Support/Contract/              # unlisted-routes export

apps/api-go/                           # the Go application (its own module)
├── go.mod, go.sum, main.go
├── DEPENDENCIES.md                    # the review record (FR-024)
├── conformance/ported.json
├── bootstrap/, routes/, commands/
├── database/migrations/               # housekeeping tables only (api_go)
├── domain/<domain>/                   # one package per PHP domain
├── support/{api,php,build,conformance}/
├── internal/buildinfo/                # written by the pre-build step, ignored by git
└── tests/feature/

contracts/
├── internal/build/                    # build information, not-available response
└── openapi/unlisted-routes.json       # generated

deploy/
├── compose/compose.api-go.yml
├── compose/compose.adapters.api-go.yml
└── docker/api-go/Dockerfile

tooling/
├── api-conformance.mjs
├── measure-api.mjs
├── verify-api-isolation.mjs
└── api-go/{prebuild.mjs,prepare-test-db}

.github/workflows/ci.yml               # api-go job
docs/dev/                              # local-setup, testing, gotchas
```

**Structure Decision**: a new application beside `apps/api`, following the
repository's one-folder-per-application layout, with domains named as in the PHP
application so a reviewer can put the two side by side.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
| --- | --- | --- |
| A second implementation of the control plane, against the constitution's stack line | The owner's experiment: find out whether the API can run on Laravel Go, and switch if it can | Octane alone (ADR-038) is the simpler way to a faster API. It stays the fallback, and the Phase 3 measurement compares against it before the bulk of the work starts |
| The PHP application gains a table, a schema, a command and a process guard for a build that is not released | Without the claim two sets of workers could act on one database, and without the shared migration step the two builds would prepare a database differently | Keeping PHP untouched and guarding only in the Go application leaves the PHP workers free to start beside a Go build |
| Two test suites for one behaviour until the PHP application is retired | Contract validation proves shape, not behaviour; the permission and isolation cases must be proved in the Go code itself | Replaying PHP's tests against the Go API over HTTP: they run inside the PHP process with factories and transactions, so they cannot be pointed at another server |
| A second Go module outside the workspace | Listing it in `go.work` would change the dependency versions the runtime builds with locally | One workspace for both: simpler commands, but the runtime's tests would stop matching its own `go.mod` |
