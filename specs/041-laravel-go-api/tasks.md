---

description: "Tasks for spec 041, a Laravel Go build of the API"
---

# Tasks: A Laravel Go Build of the API

**Input**: Design documents from `/specs/041-laravel-go-api/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md),
[ADR-057](../../docs/adr/ADR-057-laravel-go-api-build.md)

**Tests**: included, because the constitution and the spec require them:

- cross-organization tests for every ported domain, and the leak test on a Go build
  (III, SC-006);
- schemas, fixtures and cases for the build information and the not-available
  response, and every Go response validated against the public contract (IV);
- verification in the rebuilt stack, in the build the pull request touches (IX).

Tests run on PostgreSQL with TimescaleDB only. In a worktree, follow the worktree API
test recipe for the PHP side.

**Organization**: phases are the plan's phases. Each lands as one or more pull
requests based on `main`, opened after the one before merges, never stacked. Story
labels map tasks to the spec's user stories (US1 to US5).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can be done in parallel with its neighbours (different files, no
  dependency).
- **[Story]**: the user story the task serves.

## The domain recipe

Phases 5 to 13 port domains. "Port *X* by the recipe" means all of:

1. List the domain's operations, unlisted routes, jobs, notifications, console
   commands and scheduled tasks from the PHP application; put the list in the pull
   request.
2. Port models, policies, handlers and jobs into `apps/api-go/domain/<domain>/`.
3. Port the domain's PHP feature tests, including its permission and
   cross-organization cases, named for each `operationId` (FR-020).
4. Add a check for each row of [carried-over data](data-model.md#carried-over-data)
   the domain owns, in both directions (FR-012, FR-013).
5. Compare every email, notification and activity log entry the domain produces with
   the PHP application's (FR-011).
6. Add the operations to `conformance/ported.json`; the report shows them `correct`.
7. Record any new module in `DEPENDENCIES.md` under the review rule (FR-023, FR-024).
8. Rebuild the stack with `IOT_API_BUILD=go`, exercise the domain in the portal or
   admin app, and run the verification scripts that cover it.

## Phase 0: Documents (pull request 0)

- [x] T001 Write specs/041-laravel-go-api/spec.md with the owner's decisions of
  2026-12-02
- [x] T002 Write docs/adr/ADR-057-laravel-go-api-build.md (Proposed) and index it in
  docs/adr/README.md
- [x] T003 Write plan.md, research.md, data-model.md, contracts/ and quickstart.md
- [x] T004 Write this tasks.md

## Phase 1: Either build (pull request 1) — User Story 1 (P1)

After this phase a Go build starts and answers every operation with the
not-available response. Nothing is ported yet.

It lands as two pull requests, each from `main`: 1a is the PHP application's side of
the claim (T005, T006, T008 to T010), which changes nothing a default stack does; 1b
is the Go application and the choice of build (T007, T011 to T020).

- [x] T005 [US1] Add `api.build.v1` to contracts/internal/build/ (schema, fixture,
  cases) and register it in contracts/internal/catalogue.json; `api.not-available.v1`
  lands with the gate that sends it (T015)
- [x] T006 [US1] PHP migration in apps/api/database/migrations: the single-row
  `api_build` table (owner `php`) and the empty schema `api_go`
- [x] T007 [US1] A database role for the Go application with structure rights on
  `api_go` only: created in the development stack's database setup, with a documented
  step for a database that already exists (FR-014)
- [x] T008 [US1] `php artisan api:claim` in apps/api/app/Support/Build: status, refusal
  on a fresh heartbeat or unfinished queued work, `--clear`, deleting the other
  application's sessions; tests for each row of contracts/build.md (FR-005, FR-017)
- [x] T009 [US1] PHP process guard for the API, queue workers, the two long-running
  commands and the scheduler, and `GET /health/build`; tests against the contract
  cases (SC-010)
- [x] T010 [US1] A one-shot `api-migrate` service in deploy/compose/compose.app.yml
  that the API waits for, so both builds prepare a database the same way. The PHP
  image keeps migrating when its API starts (nothing is left to do after
  `api-migrate`), so `up --no-deps api` still applies a new migration
- [x] T011 [P] [US1] Create apps/api-go from the official skeleton without its front
  end, as its own module outside go.work: Go 1.27.3 and an exact framework version in
  go.mod, committed go.sum, DEPENDENCIES.md with the first rows, an AGENTS.md for the
  application, and tooling/api-go/prebuild.mjs writing internal/buildinfo/ (FR-023)
- [x] T012 [US1] Go connection with `search_path = api_go, public` and housekeeping
  migrations; tests that they land in `api_go`, that the role cannot create a table
  in `public`, and that `migrate:fresh` leaves `public` untouched (FR-014, FR-015)
- [x] T013 [US1] Schema check at boot against the migration name the pre-build step
  embedded; tests for a newer and an older database (FR-016)
- [x] T014 [US1] The Go `api:claim` command, the process guard and `GET /health/build`
  in apps/api-go/support/build, passing the same contract cases as T008 and T009
- [x] T015 [US1] Gate middleware that answers every known route with the
  not-available response and unknown paths with the ordinary 404; add
  `api.not-available.v1` to contracts/internal/build/ and the catalogue, and test
  against its cases (FR-004)
- [x] T016 [P] [US1] deploy/docker/api-go/Dockerfile: staged, module- and
  build-cached, pre-build step first, `GOWORK=off`, non-root, amd64 and arm64
- [x] T017 [US1] deploy/compose/compose.api-go.yml and
  compose.adapters.api-go.yml; Taskfile.yml reads `IOT_API_BUILD`, adds the
  overlays and runs the claim when the build changes; `./taskw doctor` names the
  build (FR-001, FR-002, FR-003)
- [x] T018 [US1] `api-go` job in .github/workflows/ci.yml, path-filtered and nightly:
  gofmt, go vet, `go mod tidy` drift, govulncheck, tests on TimescaleDB; confirm every
  other job's results, the runtime's among them, are unchanged (SC-001)
- [x] T019 [P] [US1] Docs: choosing a build and rebuilding one Go service in
  docs/dev/local-setup.md; the shared table names, the claim and `GOWORK=off` in
  docs/dev/gotchas.md; the repository map and commands in AGENTS.md
- [x] T020 [US1] Verify quickstart steps 1 to 4 from one commit: default build
  unchanged, Go build up, never both, back to PHP

As built in pull request 1b, where it differs from the lines above:

- T012: the search path is set on the role as well as on the connection, because the
  framework's test connection ignores the connection setting.
- T011: `go.mod` keeps `go 1.27.3` and adds `toolchain go1.27.4`; `govulncheck` reports
  GO-2026-6859 in `net/http` of 1.27.3. The runtime's pin is a separate change.
- T015: the gate knows the public contract's operations. A route outside the contract
  (`/sanctum/csrf-cookie`, `/api/internal/devices/*`, `/health/ready`) answers 404 on
  a Go build until T021 lists them.
- T014: `automation:work` and `integrations:webhooks-work` hold the claim and do
  nothing until their phases; `./taskw devices:up` skips `devices:reprovision-broker`
  on a Go build.
- T012: the tests build their database from a hand-kept copy of the few PHP tables
  Phase 1 reads (apps/api-go/tests/testdata/public.sql) until T024 exports the schema.
- T018: the job is its own workflow (.github/workflows/api-go.yml) so it can run
  nightly; ci.yml calls it when the change touches its paths. It also builds the image.
- T020: run on 2026-12-03 in the development stack. PHP to Go took about 35 seconds;
  PHP's claim was refused while the Go queue held a job and succeeded once cleared;
  a worker of either build started on the other's database exited with the refusal.

## Phase 2: The progress check (pull request 2) — User Story 2 (P1)

It lands as two pull requests, each from `main`: 2a is the check itself with nothing
ported behind it but the two probes (T021 to T025, T027, T028, and the first part of
T026); 2b is the first operations, which give the rest of T026 something to compare
(T026, T029 to T033).

- [x] T021 [US2] `php artisan contract:export` also writes
  contracts/openapi/unlisted-routes.json, with a schema in contracts/openapi/meta and
  the drift check extended in the `api` CI job; that check is also what keeps the
  contract generated from the PHP application and out of the Go application's hands
  (FR-010)
- [x] T022 [US2] Define the operation hash once (references resolved, keys sorted) and
  implement it in tooling/api-go/prebuild.mjs and tooling/api-conformance.mjs from
  one shared function, with a fixture it must reproduce
- [x] T023 [US2] The gate reads apps/api-go/conformance/ported.json: closed when
  absent or when the hash differs, with `reason` `not_ported` or `behind`; tests
- [x] T024 [US2] tooling/api-go/prepare-test-db and the test setup in
  apps/api-go/tests/tests.go; prove the framework loads a schema exported from
  TimescaleDB or build the template-copy harness, and record which in research.md R8
  (FR-019)
- [x] T025 [US2] Test client wrapper that validates every response against
  contracts/openapi/openapi.json, fails the test on a violation and records to
  storage/conformance/; a test with a deliberately wrong body proves it bites (FR-007)
- [x] T026 [US2] Static route check: the Go route list against the contract's
  method, path, authentication, abilities and rate limits
- [x] T027 [US2] tooling/api-conformance.mjs with `--report`, `--against`, `--stack`
  and `--skip-filter`, per contracts/conformance.md; tests with fixtures for each
  state (FR-018, SC-002)
- [x] T028 [US2] `api-go` CI job runs the report, fails on `wrong` or an unlisted
  regression, and uploads the report; the nightly run on `main` does the same
  (FR-019, SC-003)
- [x] T029 [P] [US2] Response layer in apps/api-go/support/api: timestamps, error
  bodies and rate-limit headers, each compared with a recorded PHP example (the
  paginator envelope moved to T035, the first operation that pages)
- [x] T030 [P] [US2] PHP class-name table in apps/api-go/support/php, with a test
  against the prepared database
- [x] T031 [US2] Sign-in, sign-out, the CSRF cookie route and the person's own account,
  with sessions in `api_go`; prove the portal's CSRF handshake (research R12); a
  person with two-step sign-in is refused with the not-available response; tests
  ported from the PHP ones; password check in both directions
- [x] T033 [US2] Add those operations to ported.json; rebuild the Go stack, sign in
  on the portal, run `--stack` against both builds; describe the check in
  docs/dev/testing.md

As built in pull request 2a, where it differs from the lines above:

- T021: the list records each route's parameter patterns too, because `storage/{path}`
  takes the rest of the path and the gate has to refuse it at any depth; and the
  middleware a route declares, not a controller's own, which depends on configuration.
- T022: the hash also takes in the contract files the document refers to
  (`../events/v1/...`), so the pre-build step reads all of `contracts/`.
- T023: routes outside the contract are behind the gate as well, by their id in the
  list; `GET /up` and `GET /health/build` are the first two entries of ported.json.
  The not-available contract's `operation` now allows an unnamed route's id.
- T024: the template-copy harness (research R8 has why). CI installs PHP for it.
- T025: the check is a middleware around the application in tests, so no client
  method goes round it. It covers operations on the committed gate list.
- T026, in part: the built application's route list is recorded and compared by
  method and path. Authentication, abilities and rate limits are not compared yet,
  and the report calls an operation that needs them `wrong` until they are: 2b ports
  the first such operation and finishes the comparison.
- T028: CI passes `--allow-behind`, and its path filter no longer includes PHP
  migrations or the contract: a change to the PHP application alone does not run the
  job (plan, "The gate and the progress check"), and the nightly run shows what moved.

As built in pull request 2b:

- T026: the Go routes of the contract are registered from one table
  (apps/api-go/routes/api.go) that says who must be signed in and which rate limit
  applies. The tests write that table to storage/conformance/guards.json; the check
  compares it with the contract's `security`, `x-abilities` and `x-rate-limits`, and
  requires the built application's route list to carry the middleware the table stands
  for. A route outside the contract is compared by whether it has a session. A token
  and abilities are still called `wrong`, until T032.
- The comparison found one difference in the PHP application: `GET /health/build` sat
  in the `web` group, so every probe started a session and set two cookies. It no
  longer does (apps/api/routes/web.php), which is the one PHP change here.
- T029: no paginator yet (T035). `X-Request-ID` is the framework's own (32 hex
  digits, where PHP sends a UUID), and the operations log line is not ported; both
  belong with the operations metrics (Phase 14). Cross-origin rules are part of the
  layer (apps/api-go/support/api/cors.go): the framework's default answered every
  origin with `*`, which the portal's browser refused, and only signing in on the
  rebuilt stack showed it. The recorded examples now carry those headers.
- T031: what the PHP application answers is recorded, not hand-copied.
  tooling/api-go/record-examples.php puts a small cast in the template database,
  sends the PHP application real requests and keeps each with its answer (56 so far);
  a Go test replays one and must get the same status, headers, cookie names and body.
  For an operation whose response the contract does not describe yet
  (`x-schema-status: pending`, all three here) that match is the evidence the report
  asks for. The template's fingerprint now takes in the PHP application's code.
- T031: parts of sign-in that are later phases answer the not-available response
  with the part named: two-step sign-in (so sign-in's `202` is not served; the gate
  list says so under `not_yet`, and the report lists the operation as partly served),
  a kept sign-in ("Keep me signed in"), a sign-up awaiting confirmation, and a request
  on an organization's own portal address. A browser that holds only a kept sign-in
  gets `401` from `GET /v1/me` on a Go build, where PHP would sign it in: kept
  sign-ins are Phase 4 (T046). Signing in or out on a Go build ends the browser's
  kept sign-in, as PHP does. (T046 has since ported kept sign-ins; each build resumes
  only its own.)
- T031, a PHP behaviour kept on purpose: a correct password sent from no page of the
  application's (no `Origin` or `Referer` it knows) answers `500` in PHP, because
  there is no session to sign in to. The Go build answers the same.
- T032 moved to Phase 11. Every operation that takes a token is an integration
  operation (25 of 524); a guard with no operation behind it cannot be shown correct.

## Phase 3: A first slice, measured (pull request 3) — User Story 3 (P2)

- [x] T034 [US3] Organization context and membership middleware; the permission
  constants with a test against the seeded `permissions` table; policy helpers that
  refuse what is not ported yet (staff access, impersonation); the review of the
  maintainers' permission port recorded in DEPENDENCIES.md (FR-009, FR-024)
- [x] T035 [US3] Device list by the recipe: filters, search, pagination (with the
  paginator envelope in apps/api-go/support/api, compared with a recorded PHP example;
  from T029), tests and cross-organization cases
- [x] T036 [US3] A device's latest measurement by the recipe, asking the device
  runtime's internal API as the PHP application does (it runs no query of its own)
- [x] T037 [US3] Dashboard show by the recipe, with its access rules
- [x] T038 [P] [US3] tooling/verify-api-isolation.mjs: two people in different
  organizations, at least 10,000 requests for the other's data, expects none answered;
  runs against either build (SC-006)
- [x] T039 [P] [US3] A bench-only Octane image in deploy/docker/api, used by no Compose
  file and leaving composer.json untouched (research R16)
- [x] T040 [US3] tooling/measure-api.mjs for the three targets under one CPU cap,
  writing a dated table to specs/041-laravel-go-api/measurements.md (FR-022)
- [x] T041 [US3] Rebuild the Go stack; walk the portal (sign in, device list, device,
  dashboard); run the isolation check and the measurement; write the SC-005 verdict
  into measurements.md (SC-004)
- [x] T042 [US3] **Stop.** Give measurements.md to the owner. Phase 4 starts only on
  their word. On a no: one pull request removes apps/api-go, its overlays, image, CI
  job and tooling, and marks ADR-057 rejected (SC-005)

The owner read measurements.md and said go on 2026-12-06: Phase 4 starts.

Phase 3 goes in several pull requests, each from main: 3a is T034 and T035; the
latest measurement, the dashboard, the isolation check and the measurement follow.

As built in pull request 3a:

- T034: `apps/api-go/domain/access` is the organization context: the organization the
  path names, membership (or a super administrator), and the permissions the person
  holds there, read once per request. A handler asks `access.Authorize`. The route
  table says which operations are inside an organization; those also refuse a person
  who owes a second step, as the PHP application's routes do. Staff access and
  impersonation need nothing refused yet: both start from sign-ins this build does not
  serve (a super administrator owes a second step, and two-step sign-in is Phase 4), so
  no request can arrive with either. **Still open in T034:** the maintainers'
  permission port has not been read. It is not adopted (DEPENDENCIES.md says so); the
  permission tables are read with our own queries, and the recorded examples are what
  check them.
- T035: `GET /v1/organizations/{organization}/devices` in
  `apps/api-go/domain/devices`. One query pages the devices; what a row refers to
  (alerts, operations, sources, gateways, data sources, installations, profiles,
  places, moves) is read a table at a time for the page, never per row. The list has
  its own envelope (`data` and `meta` with `current_page`, `last_page`, `total`,
  `sort`), so nothing went into `support/api` for it; `support/api/query.go` reads a
  query string the way PHP does (`name[]` lists, trimmed text, empty text as nothing).
- The cast grew to 18 devices in one organization and three elsewhere, covering each
  branch of the PHP view: a stale device, open alerts of each kind, a hosted device, a
  source in use in another organization, a moved device, guided setup, data sources
  running and paused. 54 recorded requests replay against the Go list, among them
  every filter, sort and status, both kinds of invalid input, and the refusals.
- Kept as PHP has it: the list reads a data source without its settings, so
  `candidate.adapter.source_name` is always null in the list (the device's own page
  names OPC UA equipment). `per_page=+5` is accepted and `page=01` is not. A path whose
  organization is no UUID is no route, so it starts no session; an unknown
  organization and a second step owed are refused before the no-store rule, so those
  two answers carry `no-cache, private` even for a signed-in person.
- On the rebuilt stack the same 13 list requests were sent to the Go build and then
  to the PHP build as one member of the demo organization (5,199 devices). Twelve
  were equal once `last_seen_at`, `presence` and `online` were set aside: those moved
  between the two runs, because no worker ingests runtime events while the Go build
  serves. The thirteenth sorts by last seen, so its rows differed with them.

As built in pull request 3b:

- T036: the task said the PHP application runs a TimescaleDB query here. It does not:
  `DeviceReadings::latest` asks the runtime's `GET /internal/measurements/latest` with
  the organization, the device and the configuration it runs (else the one it last
  ran), and passes the answer on. `apps/api-go/support/runtime` is that client, with
  PHP's answers for a runtime that is not configured, cannot be reached, refuses
  (422), times out (504) or fails (503). A hosted device's readings lose the pipe
  owner's `adapter_revision_uuid` at any depth (spec 031).
- PHP decodes the runtime's JSON into arrays and encodes it again, which changes it:
  `{}` becomes `[]`, an object keyed "0", "1", ... becomes a list, an integer past 64
  bits becomes a float. `apps/api-go/support/php/json.go` does the same, with unit
  tests against PHP 8.4's output. A runtime answer that is a bare number or text
  fails in PHP (its method returns an array), and here too.
- The recorder fakes the runtime: each request that asks it gets an answer of its own,
  and the example keeps what PHP asked (path, query, token) and what it was told. The
  Go tests replay against a fake runtime that fails the test when this build asks
  something else, asks when PHP did not, or does not ask. 32 recorded requests.
- The contract did not list the 422, 503 and 504 PHP answers here; the devices
  supplement now does (a row in the drift log), so the operation's hash moved.
- On the rebuilt stack 28 devices' latest readings (25 most recently seen, 3 archived)
  were read on the Go build, then on the PHP build, from the real runtime. 26 were the
  same in shape and in every field but the readings' values and times; in the other
  two the runtime's own `diagnostic` had changed between the runs. The portal's
  device page still answers "not available" on the Go build: it needs `device.show`,
  which no task in this phase ports, so the walk in T041 has to name a device page
  that is ported or say it is not.

As built in pull request 3c:

- T037: `GET .../dashboards/{dashboard}` in `apps/api-go/domain/dashboards`. The
  dashboard is bound with the organization, before membership, as the device is. Its
  rules are DashboardAccess's: Dashboard.view is the floor, Dashboard.manage opens all,
  the owner may edit, share and delete, a restricted dashboard opens only to the
  owner and the people and roles it is shared with (the stronger share wins), and an
  archived one cannot be edited or shared. Without the right to open it the answer is
  403 "You don't have access to this dashboard."; one of another organization is 404.
- The read upgrades legacy panels the way DashboardDefinition::normalize does
  (schema 2, a title, a description, full sources, legacy thresholds moved into the
  sources) without writing them, and names the panels' devices that moved to another
  organization (spec 031 FR-034).
- Opening a dashboard writes when the person last did. The recorder marks that field
  as a moment, and the replay checks it holds a time rather than the same time.
- 26 recorded dashboard requests (34 with the sign-ins): the cast gains ten
  dashboards across Acme Manufacturing, Harbour Shop and Beacon Labs, with user and
  role shares, archived and ownerless ones, and stored JSON that PHP's decoding changes (the plain-JSON `defaults`
  column keeps a key written twice).
- On the rebuilt stack the seeded member opened every dashboard on the Go build, then
  on the PHP build: 21 requests (each dashboard through both organizations, and one
  nobody has). The 7 dashboards were the same field for field apart from the moment;
  the 14 refusals had the same status, cache rule and message (the PHP stack adds its
  debug trace).
- The walk in T041 opens a dashboard page: the portal also asks for the dashboard list,
  which no task in this phase ports.

As built in pull request 3d:

- T038: `tooling/verify-api-isolation.mjs` signs in two seeded people of different
  organizations (by default the Acme and Northstar members), reads each one's devices
  (at most 250 per organization, spread over the list) and dashboards, and sends each
  other's requests in turn: the other's lists, devices' latest readings and dashboards
  through the other's organization, the same devices and dashboards through their own,
  UUIDs in upper case too, and their own device search for the other's UUID. A 2xx for
  the other's data, or an answer carrying an unasked UUID of the other's, is a leak.
  Against a fake API that leaks it reported 120 of 200.
- On the local stack (the seeded Acme member with 7 dashboards and 2,000 devices read;
  the Northstar member with 1 device and 1 dashboard, added for this run by the
  seeded Northstar admin): 0 of 10,000 answered on the PHP build (44 s) and 0 of
  10,000 on the Go build (4 s), with the Go build's 16 dashboard-list requests
  answered 501 as unported. Statuses otherwise matched: 1,944 × 200 (their own
  searches), 4,052 × 403, 4,004 × 404.
- Both builds tell a device or dashboard of another organization (404 with an empty
  message) from one nobody has (404 naming the model and the UUID). That is how PHP
  answers, so the Go build does the same; it shows whether a UUID exists somewhere,
  not what it holds. The owner decides whether to change it in both.

As built in pull request 3e:

- T039: `deploy/docker/api/Dockerfile.octane-bench`, FrankenPHP 1.13.5 on PHP 8.4.27
  with Octane 2.23 added inside the image and 8 workers, as ADR-038 benchmarked. No
  Compose file names it; composer.json and composer.lock are untouched. It installs
  its dependencies afresh: the build context carries a checkout's own `vendor/`.
- T040: `tooling/measure-api.mjs` builds each target and runs it beside the dev stack on
  a network of its own, joined to the stack's internal network, with the stack api
  container's environment (PHP as production, without debug) and a 4-CPU cap, and
  drives it from a load container on the same network (not through the host's port
  forwarding). A run measures the targets of the build that owns the database, so PHP
  and Octane run on a PHP stack and Go on a Go stack; rows collect in
  `.local/measurements/api.jsonl`, and `--write` turns today's into the table in
  `measurements.md` with the SC-005 verdict.
- T041: the stack was switched to Go, the portal walked, the leak test (3d) and the
  measurement run, and the stack switched back. The results, how far to trust them,
  the walk and the verdict are in [measurements.md](measurements.md).

## Phase 4: Authentication (pull request 4) — User Story 4 (P2)

- [x] T043 [US4] Codec for values PHP serialized before encrypting, in
  apps/api-go/support/php; two-step secrets and recovery codes read and written
  in PHP's form, checked in both directions
- [x] T044 [US4] Two-step sign-in: challenge, enrolment, recovery codes, reset; remove
  the Phase 2 refusal
- [x] T045 [US4] Passkeys, with a module chosen under the review rule: a passkey
  registered on PHP signs in on Go and the reverse
- [x] T046 [US4] Password reset and confirmation, kept sign-ins, ending other
  sign-ins, the security-changed notification
- [x] T047 [US4] Mail: an SMTP transport (research R14), ported templates, and a PHP
  command that exports each message's HTML and text as fixtures for comparison
- [x] T048 [P] [US4] Activity log writer in the shape the PHP application reads
- [x] T049 [US4] The `default` queue worker on a Go build: jobs, failures, and the
  heartbeat the operations metrics read
- [x] T050 [US4] Rebuild the Go stack; sign in with two-step and with a passkey set
  up on PHP; reset a password and read the mail in the development mailbox

Notes from building Phase 4:

- T043: PHP's `encrypt()` serializes before it encrypts, Laravel Go's `crypt.Encrypt`
  writes JSON, so the two-step secret and recovery codes go through
  `php.Serialize`/`php.Unserialize` and `crypt.EncryptString`. The feature tests run the
  PHP application's own encrypter with the test key in both directions, and a secret
  sealed with another key does not open.
- T048 before T044: the second step records a used recovery code in the activity log
  and mails the person, so the writer, mail (T047) and the queue worker (T049) come
  first. `audit.Record` writes the row `ActivityLog::record` writes; the test's rows
  were read from what PHP wrote for the same calls (an empty `properties` is `[]`, a
  user's `subject_name` is their name, a server event never carries
  `impersonated_by`).
- T047 so far: `support/smtp` is the PHP application's `smtp` mailer on the standard
  library, with its settings and defaults; the Go stack now mails the stack's mailbox.
  `support/mailmessage` renders a notification mail in Laravel's theme; its test asks
  `tooling/api-go/render-mail.php` for PHP's rendering of the same messages and compares
  byte for byte (escaping, libxml's link encoding, CommonMark's link encoding). Known
  differences: lines are not read as Markdown, and the button's text is escaped in the
  subcopy where Laravel leaves it raw. Branded mail waits for portal addresses.
  The fixtures are rendered on demand rather than exported: `render-mail.php` also
  renders the application's own SecurityChanged, and the Go mail for every event is
  compared with it. `authentication.RecordSecurityChange` is SecurityAudit: the
  activity entry, and the mail on the `alerts` queue the Go alerts worker serves.
  The password reset mail comes with T046.
- T049: the four Go workers already run the framework's `queue:work` on their queues
  in `api_go.jobs`, failures in `api_go.failed_jobs`. Added: the heartbeat
  (`support/operations`), a tick in every worker and long-running command under
  IOT_WORKER_NAME and a once-a-minute `scheduler` task, at most every 15 seconds, while
  IOT_OPS_ENABLED is on, in the row PHP writes. Part 15a ports the metrics endpoint
  (`/internal/ops/metrics`), which on a Go build reads the queue depth and failures of
  the `api_go` tables, and the readiness probe (`/health/ready`). It also ports the
  request log that fills the metrics' HTTP window, counted once per request in one
  upsert. The framework already sends an `X-Request-Id` on every response, which PHP
  sends only while operations are on; with operations on, a caller's ID is replaced as
  PHP replaces it. It ports the monitoring ingest as well: Alertmanager's alerts and the
  host watchdog's go into the event log, the alerts are emailed to the operator when
  their settings ask (`DeliverNotificationEmail` on the alerts queue), and the watchdog
  reads the operator's watchdog settings. Each default-queue job is ported with its
  domain.
- T044 so far: the challenge. A right password for a person with two-step on leaves a
  pending sign-in in the session (`two_step.pending`, five minutes, five attempts) and
  answers 202 with the methods; `v1.auth.two-step` takes an authenticator code
  (Fortify's window and replay cache, `codes.go`) or an unused recovery code, used up
  under the person's lock and recorded with the mail. The login limiter counts code
  attempts against the pending address, as PHP's does. The recorder sends every
  validation case, wrong codes, a used recovery code, the fifth attempt and an expired
  sign-in; the tests work out the right code themselves. Enrolment, new recovery
  codes, reset and `me/security` sit behind `password.confirm`, so they follow T046.
- T044 then enrolment: `v1.me.two-step.store`, `.confirm`, `.recovery-codes` and
  `.destroy`, behind `PasswordConfirmed` where PHP has `password.confirm` (the
  confirmation has its own 10 a minute instead). A setup writes a 16-letter base32
  secret and eight recovery codes as Fortify does and answers the authenticator
  address, its setup key and a QR code drawn with `rsc.io/qr` (the picture differs
  from BaconQrCode's; the address it holds does not). Each change records the
  security event, queues its mail and ends the person's sign-ins elsewhere
  (`endSignInsElsewhere`: other kept sign-ins as `two_step_changed`, their push
  devices, the PHP application's sessions and this build's other sessions). Someone
  required to keep two-step cannot turn it off (409). The recorder's `setup.*`
  examples hold random secrets and codes, so the tests check those answers' shape and
  compare the rest, and `setup.effects` compares what the changes left. The probe
  tests of the contract check moved to `v1.auth.confirm-passkey`, still unported.
  Then the rest: `v1.me.security` (two-step state, who requires it, passkeys and
  whether they can be used here) and `v1.admin.users.two-step.reset` (the authenticator,
  recovery codes and passkeys go, every sign-in of the person ends, this build's
  sessions included, and the reset is recorded with its reason and mailed). The
  "set up two-step first" guard now covers every signed-in operation but
  RequireTwoStep's allowed list, right after the sign-in check, as in PHP; `{user}` is
  no route unless it is a number. The gate tests' unported example is now
  `v1.billing-accounts.index`. T044 is done.
- T046 so far: password recovery. `v1.auth.forgot-password` and
  `v1.auth.reset-password` use the broker's own rows in `password_reset_tokens`
  (bcrypt of the token, an hour to use it, one link a minute), so a link either build
  mailed works on the other; the broker's 200 ms timebox is kept. A reset sets the
  password and a new remember token, revokes the person's agent connections and OAuth
  tokens, ends their live kept sign-ins, push devices and the PHP application's
  sessions; this build's own sessions end on the password fingerprint they hold. The
  recorder keeps what the reset changed as an example of its own (`reset.done.effects`,
  with the query that reads it), and the Go test compares its own result with it. The
  mail links to the platform's portal; a portal address's link and brand come with
  portal addresses. Then password confirmation: `v1.auth.confirm-password` keeps
  `auth.password_confirmed_at` in the session and `PasswordConfirmed` answers 423
  after 15 minutes, as `password.confirm` does (tested with the first route that uses
  it). A signed-in route now checks the person before its own limit counts, and a
  limiter's 429 keeps `no-cache, private`, as PHP renders it before the no-store rule.
  A password is checked on its first 72 bytes, as PHP's bcrypt reads it. Then kept
  sign-ins: "Keep me signed in" issues a `kept_sign_ins` row and the `iot_kept`
  cookie after the password alone or after the second step, `ResumeKept` (in the
  session stack) signs a browser with no session back in from a live one and ends a
  session whose kept sign-in has ended, and a sign-out ends the session's and the
  cookie's and drops the push devices of either. Sessions are not shared between the
  builds, and neither are kept sign-ins: a row this build issues carries
  `portal_address = 'build:go'`, which no PHP address has, so each build resumes only
  its own and tells the browser to drop the other's cookie. The recorder's
  `kept.*` examples are replayed with the cookie this build set. Ending other
  sign-ins came with two-step enrolment (T044); T046 is otherwise done but for the
  passkey confirmation, which comes with passkeys (T045).
- T050, first part (PR 4b): the api family rebuilt on the Go build, and the portal,
  unchanged, signed in with "Keep me signed in". On the security page it asked for the
  password, set two-step up from the QR code with a code from the authenticator, and
  showed eight recovery codes. After a sign-out, sign-in asked for the code and let
  the person in. "Forgot password?" mailed a link to the development mailbox,
  through the alerts worker. The new password signed in with a recovery code ("7 of 8
  left"), and two-step was turned off again. Each change of two-step mailed the
  person and wrote its activity row, as on PHP; a reset writes neither, as on PHP.
  Left for T050: a passkey set up on PHP, signing in on this build (needs T045).
- T045 (PR 4c): passkeys added, used to sign in (both steps at once) and to confirm
  the person, and removed, with go-webauthn's `protocol` package checking the
  ceremonies ([DEPENDENCIES.md](../../apps/api-go/DEPENDENCIES.md)). What is kept is
  the PHP library's: the options in the session under laravel/passkeys' keys, the
  credential in web-auth/webauthn-lib's JSON field for field, the user handle as the
  HMAC laravel/passkeys derives, and the checks after the signature (user handle,
  backup flags, counter) in its order and words. The recorder drives a software
  passkey (`tooling/api-go/passkey-authenticator.php`, its key from a phrase, so no key
  file is committed); the Go tests drive the same one, compare what this build stores
  with what PHP stored, and sign in here with the credential PHP stored. Two PHP
  answers are kept as they are: a registration made for other options is a `500`, and
  `throttle:passkeys` counts before the availability check (Laravel's middleware
  priority), so a `404` where passkeys cannot be used still carries the limit's
  headers. With the passkey confirmation, T046 is done.
- T050, passkey part (after PR 4c merged, main 86ad38a3): with the PHP build serving,
  a passkey was added to the seeded operator through the API, as the portal does it,
  with the software passkey. The api family was then switched to the Go build from
  main. There the same passkey signed in ("Keep me signed in" included), confirmed
  the person, and showed on the security page with its last use. A second passkey
  was added on the Go build, and the portal on the Go build listed both. Back on
  PHP, the passkey added on the Go build signed in and confirmed. The one added on
  PHP still signed in there after the Go build had moved its counter. Both were
  removed again. The services' environment was identical before and after, by hash.
  A real browser passkey was not used: the stack's portal has no authenticator to
  drive, so the software passkey stood in for it.

## Phase 5: Organizations — User Story 4 (P2)

- [x] T051 [US4] Port Administration by the recipe (organizations, members,
  invitations, the admin routes)

  Part 5a ported an organization's context (`v1.organizations.context`, with the
  account's main portal address when addresses are on), its administration overview
  and its name. Organization lists in both builds now order by name, then id: PHP's
  relation had no order, so a rename moved the renamed organization to the end.
  Part 5b ported the member list (paginated as Laravel writes a page, link window
  and all), the role list, what roles may grant, and changing and removing members:
  the no-escalation checks, the last administrator guard, and the end of the
  member's agent connections for the organization. In PHP a member's roles now come
  by name and each role's permissions by group and name; before, the rows came as
  they were stored. Role writes and invitations follow, then the platform admin
  routes.
  Part 5c ported creating, changing and deleting an organization's roles (the
  administrator baseline, and the default, held and invited role refusals) and the
  invitation list and revocation. In PHP open invitations now come newest first with
  the id breaking ties, and an invitation's roles in the order they were made.
  Sending and resending invitations (mail) and the public invitation pages follow.
  Part 5d ported sending and resending invitations with their mail and limits. Mail
  for an organization whose billing account has a brand in effect is refused by name
  (`branded mail`) until the branded template is ported; the recorder answers with the
  brand off. In PHP the roles an invitation offers are read in id order. It also
  ported the page an invitation link opens and accepting it (a new account, an
  account signed in, a super administrator invitation), with the welcome mail; the
  mail renderer now writes `**strong**` as Laravel does.
  Part 17b (#520) ported branded mail: an invitation or welcome about an organization
  whose billing account has a brand in effect goes out in the brand's template
  (`branding.MailBrand`, PHP's MailBrand::forOrganization), titled, headed and signed
  by the brand, with its logo (the organization's own first), its support link and its
  main portal address, and sent under the brand's name; the `branded mail` refusal is
  gone. tooling/api-go/record/branded-mail.php keeps every mail PHP sent and
  `Test_branded_mail` compares Go's with them (sender, subject, HTML, text).
  Part 5e ported the platform's invitations: the list of every invitation, an
  invitation into an organization for the platform, revoking any of them, and
  inviting a super administrator. In PHP the list now breaks ties by id, the routes
  answer 404 for an organization or invitation named by anything but a UUID (they
  answered 500 on PostgreSQL), and the contract lists 422 for revoking.
  Part 5f ported the platform's people: the directory of everyone, the platform team,
  making someone a platform administrator, and granting or removing super administrator
  access. In PHP both lists break ties by id, the team lists platform roles by name, and
  the directory's organization filter matches no one when it is no UUID (it answered
  500 on PostgreSQL). A recorded example whose path has a query string now counts for
  its operation in the progress check.
  Part 5g ported the platform's roles: every organization's roles, one role with its
  organization's available permissions, and changing what it grants. In PHP the list
  breaks ties by id, its organization filter matches nothing when it is no UUID, and
  `{role}` is constrained to numbers on those routes (a name answered 500).
  Part 5h ported the platform's organizations: the directory with members, devices and
  billing account, changing an organization's name and slug, its roles, and its
  permission ceiling. In PHP the lists break ties by id, those routes constrain
  `{organization}` to UUIDs, and the ceiling reads `restricted` as a boolean (a "1"
  answered 500 under strict types).
  Part 5i ported what the platform sees of an organization's adapters: its building
  writes switch (turning it on or off; a change that would redeploy connections with a
  write sign-in is refused by name, `building writes redeploy`), the private ranges its
  adapters may reach, and its open integration streams.
  Part 5j ported changing those private ranges. The first ranges create the
  organization's adapter tenant on the next free port, with sealed secrets. The
  check reads addresses as Linux `inet_pton` does: leading zeros and zones are not
  ranges. The PHP check refuses them itself, because macOS `inet_pton` accepts both.
  IPv4-mapped IPv6 addresses (`::ffff:0:0/96`) are never reachable in the API and the
  adapter service alike; the adapter used to read only the dotted spelling as IPv4.
  No free port for the tenant answers 503, which the contract now lists.
  Part 5k ported deleting an organization: what deletion means (blockers, counted as
  `OrganizationDeletion` does, crossings included, and what goes with it) and the
  deletion itself, confirmed by slug and checked again under the organization's lock.
  An organization with an assistant reply reserved for over five minutes is refused
  by name, `assistant recovery`: releasing those reservations is not ported. The
  assistant's files stay with the PHP build's storage, so this build has none to
  remove.
  Part 5l ported telemetry retention for the platform: the default and an
  organization's override (read and change, revision-checked, a shorter period
  confirmed, a billing change's grace ended by a confirmed shorter override) and the
  settings page's organization picker. On the PHP side the five routes are named (their
  contract ids were numbered and moved whenever a route was added), the organization
  ones take only UUIDs (a slug answered 500), numbers and confirmation sent as text no
  longer answer 500, and the contract lists the message-only 422 of an unconfirmed
  reduction. A change is queued in the outbox for the runtime; this build does not
  publish the outbox yet (T063), so the runtime hears of it once PHP's workers run.
- [x] T052 [US4] Port Authorization by the recipe (roles, grants, scopes)
- [x] T053 [P] [US4] Port Audit by the recipe
- [x] T054 [US4] Port Shared, staff access and impersonation by the recipe; remove the
  Phase 3 refusals

## Phase 6: Places and reference — User Story 4 (P2)

- [x] T055 [US4] Port Entities by the recipe
  Part 13b (#433) ported the hierarchy's types and presets: types listed (the Site type made
  on first use), made, changed and deleted with their rules and messages, and the
  built-in presets previewed and applied (a type name taken gets the preset's name in
  brackets). A type of another organization is not found before membership is
  checked; a preset key outside `[a-z_]+` is no route at all. Naming templates match
  as PCRE does, a final line break included.
  Part 13c (#444) reads the tree: a level (active, archived or both), a search by name or
  path (wildcards taken literally, `throttle:120,1` counted with the person's other
  limits), one entity with its breadcrumb, effective time zone and the rules it
  breaks, and a path name suggested from a display name. Another organization's
  entity is not found; `entities/search` beside `entities/{entity}` is refused as no
  route only when no route takes the path. It also changes the tree: entities made,
  changed (a new path name renames the branch's paths; a new type is checked against
  the parent, the children, the time zone and the location), archived (leaving
  applications' scopes and their groups), restored (under a new path name when the
  old one is taken), moved with their branch (closure, paths and depths rewritten,
  devices' sites re-derived; a move's impact on devices, time zones and applications'
  scopes told first) and deleted when they never held anything, each refused as
  EntityTree refuses it and logged as PHP logs it. `timezone:all` takes PHP's own
  list of identifiers, generated into the rules package.
  The sites API (the compatibility view of the active Site entities: list, make,
  change, delete, and the organization's own time zone) runs on the same tree code;
  the contract now lists the 422 a site change answers.
  Placements port where a device is in the tree: placed at an entity under leaf names
  (each must name one of the device's parameters, follow the path-name rules and be free
  there), moved (the old placement ends as `moved`), taken out, its history (the current
  placement first), and the devices at an entity or anywhere in its branch. Placing it
  where it already is, under the same names in the same order, changes nothing and
  logs nothing.
  One parameter is placed apart under a leaf name (its key by default), checked
  against the names at the entity without that parameter itself. The points at an
  entity, or in its coverage, are listed by path with the runtime's latest scalar
  readings, which are unknown when the runtime cannot answer. A device's
  `parameters/{parameter}` is a parameter UUID, so the profile-parameter binding now
  applies only under `device-profiles/`.
- [x] T056 [P] [US4] Port Geospatial by the recipe
  Part 13a (#430) ported the portal's geofences, location bindings and map: geofences
  listed, read, saved and turned on in one request, their activation and events read
  and a failed device retried; a device's location binding listed and saved; the map
  of chosen devices. A geofence or activation of another organization is not found
  before membership is checked, as route binding does in PHP. A saved geofence keeps
  its assignments' and policies' keys in the order they were sent, as `validated()`
  does for `array:` rules with keys. The contract lists store's 409 and 422, update's
  422, retry's 409 and a location binding's message-only 422. Events at the same
  moment list the later recorded first, in PHP too (it had no tie-break).
- [x] T057 [P] [US4] Port Overview, Help and Connectivity by the recipe
  Part 13h ports Help (3 operations: a section's page, the article list and search,
  an article). The pre-build step embeds `apps/api/resources/help`; the build checks
  the library as HelpCatalog does and renders it with goldmark, whose HTML matched
  League CommonMark's on every section. Left: Overview and Connectivity's own parts.

## Phase 7: Devices — User Story 4 (P2)

- [x] T058 [US4] Port Devices by the recipe (the rest of it, commands and overrides
  included)

  Part 8k opens device commands: the list, preparing, sending, confirming and
  cancelling, with a building's command points (writing on the connection, limits,
  states, a point the map does not mark) and the override a command opens or moves
  (its duration, a time of its own, the permission to release somebody else's). A
  runtime report of a command's outcome now settles its override on this build. The
  overrides API, the timed release of an override and an automation's command actions
  stay for the next part. Recording it found two statuses the contract missed (503 on
  preparing, 409 on cancelling), now in the supplements.

  Part 8l ports the overrides API: the organization's and a device's open and ended
  overrides with the building's current point values, releasing one by hand, the
  organization's default duration, and the timed release (`overrides:release`, every
  minute, waiting out the minute for the next due one as PHP's command does). An
  automation's command actions stay for the next part.

  Part 8m lets a collected device's birth through when the device already follows its
  data source's command points, which is every birth of a building in a steady state:
  PHP's `carryAfterBirth` then changes nothing. Its check is ported whole (a running
  device, a map with commands, the device type's artifact, the readings the birth names
  that the map commands, and the same device type revision); only a birth that would
  reconfigure the device is still refused. Before, every birth from the simulated
  tower stopped the runtime's queue on this build.

  Part D1 ports a device's page and its writes: the detail view (installations,
  building writes, override points, retention, reporting time zone, draft and
  configurations), registering a device with its site or place, updating and archiving
  it (placements, onboardings, the device limit, the activity log), and reading one of
  its operations. Recording it found a 500 in PHP: a site or entity that is not a UUID
  was looked up anyway; now refused by the uuid rule alone.

  Part D2 ports a device's configuration and lifecycle: saving its draft, the mappings
  its profile suggests, checking it with the runtime, activating it or rolling it
  back, deactivating it, and stopping or resuming it under an operation UUID the
  person chose (the device limit and its warnings, the outbox, the canonical
  configuration hash). Recording it found a 500 in PHP: a command metric the source
  never reported was read for its datatype; now the validation error it already
  earned. Next: discovery and onboarding (D3).
- [x] T059 [US4] Port DeviceProfiles by the recipe
  Part 12l-3a ports the studio's reads (`domain/profiles`): the profile list (every
  word of the search in the name, code, category or description; archived profiles
  only when asked for; with Device.view, how many unarchived devices use any of its
  revisions), one profile as the studio edits it (groups, parameters with their
  calculation, unit quantity and whether a published artifact holds them, alarm
  templates, the active artifact), the published artifacts, the transport bindings,
  and the unit catalogue, which the prebuild step now copies into the build. A deleted
  profile is not found (the path binding gained a scope).

  Part 12l-3b ports the profile's own writes and its parameter groups: create, edit,
  delete an unused draft, archive and restore, and a group's create, edit, delete and
  reorder. Every edit runs under the profile's lock, refuses a stale draft revision
  (409) and an archived profile, and turns a published profile back into a draft. The
  contract now lets edit, delete and the group operations answer 422 with a message
  only, and the group operations 409, as PHP does. PHP answers 500 to a delete whose
  draft revision is in the query string (its `snapshot(?int)` gets a string); the
  portal sends it in the body, so the recording does too.

  Part 12l-3c ports a profile's parameters: add, edit, delete and reorder. The rules
  include ProfileConfigurationValidator's settings (state labels by data type, enum
  values, display range, consumption only for counters), a published parameter keeping
  its key, kind, data type and unit (two spellings of one unit are the same unit), no
  parameter taking a key a published one had, and the incoming conversion the model's
  saving hook checks. A parameter that a calculation or transport
  binding refers to is not deleted (422 with the references). The Go validator gained
  `gt` with a number as its bound. Calculations move to 12l-3d with validation, as
  both need the calculation graph check. Alarm templates are not ported: ADR-058
  retired them (the three operations, the tables and the studio section are gone).

  Part 12l-3d ports calculations (adding a calculated output, saving and removing a
  derived parameter's calculation) and checking, compiling and publishing a draft. The
  restricted expression check (1,000 nodes, depth 32, one operator per node, the
  variables a calculation names), the JSON Logic validation check and the calculation
  graph (targets, cross-profile inputs, cycles) are ported from CalculationGraphValidator
  and DeviceProfileValidator. The compiler writes the definition PHP writes: parameters
  in sort order then key, calculations by target key with inputs by alias (numeric
  aliases compared as numbers), each section's keys sorted, and the hash is the sha256
  of the canonical JSON. A recorded publish answers with PHP's hash. ProfileArtifactCache
  is not ported: nothing reads the cache keys it writes.

  Part 12l-3e ports the transport binding writes: adding a binding, mapping a parameter
  to a place of the transport, and deleting a binding. A name the profile already uses
  and a parameter mapped twice in one direction answer on `code`, as every unique
  profile item does on PHP.

  Part 12l-3f ports trying a profile's settings on samples (preview): a sample checked
  against a parameter's type, format and rule, converted as it arrives, or a
  calculation worked out over samples. The bounded JSON Logic evaluator moved to
  support/logic, shared with the device domain, and now carries PHP's messages (the
  preview shows them) and carries on in floats past the 64-bit range as PHP does. Part
  12l-3g ports the gateway health profile, made and published once from the SDK's
  health metrics; publishing is one function both use.
  Part 12l-4 ports the profile assistant's proposals: one section of the draft
  proposed, checked by a trial write in a savepoint that is then rolled back, and
  superseding the section's earlier proposal; then a decision, either dismissed, or
  approved and saved under the draft lock (or the profile made from an identity),
  audited, and the assistant asked to continue. As on PHP, the assistant's write does
  not record its identity change in the profile's activity.
- [x] T060 [P] [US4] Port Firmware by the recipe
- [x] T061 [US4] Device moves and their continuing job, with history following the
  device as on PHP

  Part 13h ports the reads of device moves (3 operations): where a person may move an
  organization's devices (and whether they may make a new organization), the review
  of a move with its hash, and a move's status as each side sees it. The review is
  domain/devicemoves: blockers, free codes, places in the target, how each device
  reports, the profile versions copied, what ends, history, and the dashboards and
  automations that come along with each one's choices. It changes nothing. Shared
  pieces the confirmation will reuse sit with their domains: the dashboard rewrite
  (dashboards.Rewrite), profile copy codes (profiles.CopyCode), a move's pipes and
  history (devices.MoveSources, ReachesEarlier, ReturnsTo) and grants
  (integrations.GrantedDevices). The hash is the sha256 of PHP's CanonicalJson
  (php.EncodeCanonical). PHP reads the devices without an order; this build reads them
  by id, which only shows in the device names of a kept dashboard's outcome.
  Confirming a move, its cutover and ContinueDeviceMove are still open.

  Part 13h-2 ports confirming a move (1 operation) and everything after it. The
  confirmation rebuilds the review under both organizations' locks, checks the hash
  and the archives confirmed, and stops each running device with a deactivation that
  keeps its device-limit place. A repeated request answers 200 with the same move. The
  Go runtime-event handler takes the move on: a stop it asked for marks the device
  stopped (or failed), and a successor's activation lets a moved automation start.
  Both queue moves.ContinueDeviceMove (default queue, 3 tries, no backoff, on the
  device queue connection) after the commit. The job runs the cutover
  (domain/devicemoves: successors, links, places, alerts, geofences, the profile copy
  in profiles.CopyInto, and the dashboards and automations moved, copied, archived or
  turned on) or fails the move and resumes what it stopped. A device an adapter feeds
  moves to the same adapter source: its installation ends as moved, the successor's
  starts stamped with the adapter's running revision, and each adapter is redeployed
  once after the commit (adapters.RedeployOnce, a paused one as a pause). A device an
  OPC UA adapter feeds is not moved yet, as OPC UA deployments are not ported:
  confirming its move answers 501, and such an installation that appears before the
  cutover fails the move. The published-parameters cache PHP forgets has no Go counterpart. The recorded
  moves (tooling/api-go/record/device-move-cutover.php) cover a move that waits for its
  stop and completes from the job, a repeated and a reused confirmation, a move refused
  at cutover that resumes one device and records why it could not resume the other, a
  move of devices that never ran, and one whose successor arrives active and whose
  moved automation is left needing attention once the runtime reports the successor
  applied, a move of an adapter-fed device that redeploys its adapter, and one of an
  OPC UA-fed device, refused here. Activating a device no longer touches an approved source's updated_at, as
  Eloquent does not.

## Phase 8: Runtime — User Story 4 (P2)

- [x] T062 [US4] The internal API the runtime and adapter manager call, tested against
  every case in contracts/internal (FR-008)
- [x] T063 [US4] Outbox, inbox ledgers, the control claim and their pruning, with the
  idempotency tests ported
- [x] T064 [US4] On a Go build: `./taskw devices:test` and the device verification
  scripts pass unedited (FR-021)

  Part 8a opened what the runtime needs to collect its work from this build (T062 and
  T063 stay open for the rest): the snapshot (`internal.control-state.v1`), the outbox
  claim, both acknowledgements, and the daily pruning of the outbox and inbox on this
  build's scheduler. A change made on this build now reaches the runtime without the
  PHP application. The claim stamps its rows in one statement and the snapshot reads
  every organization's retention in one; the answers are PHP's. On the PHP side an
  outbox row is named by UUID only (anything else answered 500). Still refused here:
  what the runtime reports back (`events`, `events/batch`) and the automation command
  check, so on this build the runtime keeps its reports until they are ported.

  Part 8b takes the runtime's reports (T064 stays open for the rest): `events` and
  `events/batch`, with the inbox that drops a report sent twice, and the reports about
  devices themselves: heartbeat, connection, gateway, source and device presence,
  births, command status, the answer to a deployment (applied, failed, stopped) and a
  finished retention cleanup. A batch applies in one transaction with a savepoint per
  report, as in PHP. Refused as not available, which the runtime sends again and so
  loses nothing: usage counts, connectivity episodes, automation intents and workflow
  reports, and inside the ported types a command to an override point, a collected
  device following its data source's command points, a failed stop taking its place
  back, and the answer a device move waits for. The runtime delivers in order, so on
  this build its reports stop at the first refused one until those are ported. The
  runtime's routes are not held to the form field limit, which PHP applies to forms
  only: a full batch was answered 413 before.

  Part 8c adds usage counts (`usage.data_points.v1`) and connectivity episodes
  (`device.connectivity.v1`), the two reports that stopped the runtime's queue on this
  build within minutes. Usage is counted per organization and hour for the account the
  organization belonged to then, against the allowance of the month, with overage
  recorded against the plan assignment whose prices apply. An episode makes its alert,
  its line in the event log and its audit entry. Still refused, and so held by the
  runtime: usage that owes the account's owners a threshold email, overage past a
  trial's end, a hosted gateway's episode, and a time written in a form the runtime
  does not write. Automation intents and workflow reports remain for Phase 10.

  Part 8d adds what an organization's adapter runtime reports
  (`POST /api/internal/adapters/events`), ahead of the rest of Phase 9 because the
  adapter runtimes report all the time and a refused report is lost or sent again for
  ever: previews of new sources, health, poll runs, failed messages, outcome counts,
  and an OPC UA connection's state, refused points and changed server certificate. A
  report is applied in one transaction with its adapter's row held, so two reports
  about one adapter no longer overwrite each other's part of its health. A time is
  read as ISO 8601, which is what the adapter runtime writes; the PHP build reads
  anything `strtotime` does.

  Part 8e adds the webhook receiver's reports
  (`POST /api/internal/adapters/receiver-reports`): outcome counts, the secrets that
  were used, and a few rejections and samples for each webhook source. A report is
  applied whole or not at all, and sending it again changes nothing. A secret named by
  something that is no secret's name, or used at a time that cannot be read, is passed
  over; the PHP build fails there after keeping a part of the report.

  Part 8f takes the last reports the runtime was refused: an automation's intent to
  act, the answer to a workflow's deployment, a suspended execution, and a condition's
  transitions and a geofence's memberships. A transition opens or closes its episode's
  alert with its line in the event log, its event for applications, its audit entry
  and its count against the account's alert allowance; a geofence workflow's
  transitions become the geofence's events. The runtime's queue no longer stops at
  automation reports on this build. Still held, and so sent again by the runtime: a
  transition that owes people a notification, until the alerts worker is ported
  (T069). The intents are recorded for the automation worker, which with the command
  check it calls (`automation-command-check`) comes with T068. Laravel's validator is
  now shared (`support/rules`) by the adapters' reports and these.

  Part 8g runs the automation worker (`automation:work`) and answers the runtime's
  command check (`automation-command-check`). The worker takes an automation's alert
  and event actions as PHP's does: it cancels them once the automation stopped or was
  replaced, lets them expire after their deadline, fails them when the approving user
  is gone or may no longer run automations, and otherwise opens or closes the alert or
  journals the event. The command check allows a command only on its exact grant,
  before the grant expires, from an approver who may still run automations and
  command devices, to a device still on the configuration and generation the
  automation was deployed with. Actions that send a device command are left waiting
  until device commands are ported (T058), and an alert that owes people a
  notification stays held until the alerts worker (T069).

  Part 8h tells people of automation alerts. A transition writes, for each person the
  automation names, an email delivery and the bell's copy, and queues the email on the
  alerts queue; the alerts worker sends it after PHP's checks (still a verified member
  who may view devices, preferences allow the level, still named, execution neither
  stopped nor replaced, an activation not yet cleared), signed by the account's brand
  while it is in effect, with PHP's Message-ID, and tries again for a day. Unlike the
  PHP application, the email is queued once the transition commits, so a transition
  rolled back queues nothing. Part 8i runs the bell's nightly prune
  (`alerts:prune-notifications`, 03:45): notifications older than 90 days and the push
  summaries beside them.

  Part 8j pushes automation alerts to phones (spec 033). A transition also writes a
  push delivery for each person with push on and a device, and the alerts worker sends
  it after the same checks plus the push levels, organization mutes and a device that
  reaches the organization (not one at another account's address). Each device gets the
  `alert-push.v1` body padded to 2820 bytes and encrypted for it (aes128gcm, or the
  aesgcm draft), signed with the deployment's VAPID pair; a push service that answers
  404, 410 or a key-mismatch 403 deletes the device, other answers are kept on it, and
  a delivery no service took while one failed in passing is tried again for a day. From
  the fourth activation in a minute from one organization a person gets one summary
  when the minute ends. Web Push is written on the standard library's P-256, HKDF and
  AES-GCM (`support/webpush`), so no module is added; the tests decrypt PHP's recorded
  pushes and this build's with the devices' keys and read the same body. A push service
  that cannot be reached is described in Go's words, not Guzzle's. Left for T070: the
  Notifications API (preferences, subscribing a browser, the test push).

## Phase 9: Adapters — User Story 4 (P2)

- [x] T065 [US4] Port DeviceAdapters by the recipe, with its encrypted secrets checked
  in both directions
  Part 13a ports what a person reads of an organization's data sources: the adapter
  list, profiles, one adapter with its revision and checklist, credentials, proposals,
  poll runs, a webhook with its secrets and deliveries, and the connections with their
  client certificates as PEM or DER. Adapter and connection paths bind in the
  organization middleware (`access.Bind`) before the membership check, as PHP's route
  model binding does. Secrets PHP sealed open with the same application key
  (`encrypted` and `encrypted:array`); nothing is sealed yet. PHP's lists that ordered
  by `latest()` alone now break ties by id, so two rows made in the same second come in
  one order on both builds. Adapters are stored as before.
  Part 13b (#468) adds what an adapter discovered: its candidate sources, newest first, each
  with the device it is active on (or only the organization that uses it, spec 031) and
  its name from the point map, and the last report a source's activation would keep.
  The devices domain lends its list view (`devices.Shown`) and the last report
  (`devices.LastReport`, which the runtime's first-activation readings use too).
  Candidates seen in the same second come newest id first on both builds.
  It also ports the shared runtime's status (`devices.runtimeStatus`), kept ten seconds
  in this build's own cache; the contract now lists the 422 a runtime's rejection
  passes on.
  Part 13c (#468) writes a webhook source's signing secrets: one created (generated, or the
  vendor's) and one revoked, stored with Laravel's encrypter as PHP's `encrypted` cast
  stores them. The receiver is told each change through the adapter manager
  (`support/manager`, PHP's AdapterManager with its words for a refusal); when it cannot
  be told, a `SyncWebhookRoute` job on the `device-adapters` queue tells it later. The
  contract lists the 422 a receiver rejection passes on for revoke. The agent tool
  `get_ingestion_diagnostics` now takes the data source checks from the adapters domain
  as an argument (`devices.SourceDiagnostics`), so the devices domain does not import it.
  Part 13d (#474) ports telemetry captures (listed, started for a gateway or one device
  on it, shown, stopped, deleted, suspended and resumed through the runtime; diagnosing
  one waits for the assistant) and discovery's reads: the Sparkplug connections, the
  gateways (with their device count and the firmware choice a person may see) and the
  discovered sources, each a page of a directory, one source, and a source's review.
  The devices view lends its gateway and source builders (`devices/sources.go`) to the
  directory. Laravel's `accepted_if` rule joins `support/rules`.
  Part 13e (#476) reaches a data source through the adapter manager: a platform MQTT
  source's device credentials made, downloaded again as a connection kit (the settings,
  the broker's CA and a quick start, zipped with `archive/zip`; the zip's bytes differ
  from PHP's, its files do not), rotated and revoked; Fetch now on a polling source, six
  a minute per source, its outcome kept in the source's health; and the connection test.
  The contract lists the 503 each passes on when the manager cannot be reached. Reading
  an activation batch waits for activating sources (T066), which writes it.
  Part 13f (#483) saves OPC UA connections (each with a platform certificate of its own,
  self-signed RSA 2048 for five years with its application URI, made with `crypto/x509`),
  deletes, pauses and resumes them, and asks the adapter manager what a server offers,
  whether it can be reached (with what a write sign-in may do), and for its nodes, their
  values and a search. The `opcua-browse` limiter keeps PHP's default of sixty a minute.
  Accepting a server certificate, the write sign-in and the writing switch redeploy the
  data sources, so they wait for T066.
  Part 13g (#489) saves and deletes MQTT, webhook and polling data sources: the source
  settings checked as SourceSettings checks them, the draft revision edited in place until
  a deployment uses it (ADR-055), a repeated setup request answered with what it made, and
  a deletion that lets the runtime and broker-admin go first. Saving an OPC UA data source
  follows in Part 16b.
  Part 13h (#494) decides the device onboarding assistant's proposals: a data source
  reused, made or changed through the same save as the page, or the proposal rejected,
  then the assistant asked to go on (a decision still counts when it cannot be); and an
  outdated change made again against today's draft, keeping only the removals that draft
  still needs. A proposal for an OPC UA data source follows with its save (Part 16b).
  Part 13i (#498) tests a draft's decoder: the adapter manager runs it against the
  draft's samples and the result is kept on that revision, refused when the draft moved
  on, before or while the tests ran. A proposal is also decided from the data source's
  page, through the same decision as the assistant's, with no reply asked for. An OPC UA
  source is tested by its point map's check (Part 16a).
  Part 13j (#501) deploys a data source: the deploy, cursor reset and resume requests
  queue one operation per request uuid, and the `device-adapters` worker's
  DeployAdapter job gives the source its Edge Node and broker access, sends the
  revision to the tenant's runtime with its bindings and credentials, records it as
  applied, and tells the webhook receiver its route. An OPC UA source's deployment
  follows in Part 16e.
  The adapter parts after 13j are numbered 16 (13j is also a point map part).
  Part 16a (#503) tests an OPC UA draft by its point map's review check
  (PointMaps::check): the adapter manager finds and reads every point once, and the
  organization's point limit (`IOT_OPCUA_MAX_POINTS`) and a command on a connection
  with no write sign-in add their problems.
  Part 16b (#507) saves OPC UA data sources, and with them the proposals for one:
  the point map held to the contract, the device type and the organization's point
  limit (PointMaps::source), and a map with command points publishing a device type
  revision whose parameters accept commands, a state's choices labelled with the
  server's names (PointMaps::deviceTypeFor, through `profiles.PublishCommands`). A
  revision carries the connection's settings and, sealed, its secrets.
  Part 16c (#510) activates a data source's sources (adapter.activate, activateMany
  and activation): the source's device, the one named or a new one, installed on it and
  configured from the readings its birth named (`devices.SourceDevice` and
  `devices.ConfigureFromSource`, through the device configuration's own save and
  activation), then the data source redeployed. A batch of up to 200 is queued as the
  ActivateSources job, which redeploys once, and is kept in the cache the API and its
  workers share for a day. An OPC UA data source's batch is activated since Part 16e.
  Part 16d (#512) accepts a connection's server certificate and sets its write
  sign-in and writing switch (adapterConnection.acceptCertificate, setWriteSignIn,
  clearWriteSignIn and writing), on the connection's own columns, which the OPC UA
  deployments read. `adapters.AcceptedRedeploys` and `adapters.WriteRedeploys` name
  the data sources PHP redeploys (AdapterService::redeployOnce, BuildingWrites::redeploy);
  until OPC UA deployments a change that would redeploy one answers "not available in
  this build" before it changes anything, and the FollowWriteSwitches job is not ported.
  Part 16e deploys OPC UA data sources: the connection as the revision saved it, with
  the certificate trusted since for the same address and the organization's private
  ranges as they are now, and the write sign-in and write rate while every writing
  switch is on and the map has a command point (BuildingWrites::deployment). A paused
  connection and a new map over the point limit are refused when the deployment is
  asked for. After a deployment the devices already collected follow the revision's
  command points (PointMaps::carryCommands, through `devices.CarryConfiguration`, which
  saves and activates in two transactions as PHP does). The connection changes of Part
  16d now redeploy as PHP does, and a data source still being deployed is followed up
  by the FollowWriteSwitches job. Moving a device an OPC UA adapter feeds, and a birth
  reconfiguring a collected device (PointMaps::carryAfterBirth), are still refused.
- [x] T066 [US4] The `device-adapters` worker: deploy, activate sources, sync webhook
  routes, follow write switches
- [x] T067 [US4] On a Go build: the HTTP adapter, OPC UA and webhook verification
  scripts pass unedited

## Phase 10: Automation and alerts — User Story 4 (P2)

- [x] T068 [US4] Port Automation by the recipe, with the `automation:work` command
- [x] T069 [US4] The `alerts` worker and alert emails (push is T070's)
- [x] T070 [US4] Port Notifications by the recipe; web push with a module chosen under
  the review rule, against the push subscriptions PHP stored (alert pushes and
  summaries are sent, Part 8j, on the standard library; the API is left)

  Part 9a ports a person's email grid, the events list and push settings (on or off,
  levels, per organization). PHP compares the grid's platform rows and the revision
  with `===`, so key order and a revision written as text matter; the recorded
  examples are now kept as `json`, not `jsonb`, so a request is replayed with its keys
  in the order PHP read them. Registering, syncing, removing and testing a browser are
  left for Part 9b.

  Part 9b ports a person's browsers: registering one (the endpoint must be a URL as
  Laravel's `url:https` reads it, and the keys must decode to a P-256 point and a
  16-byte secret), again, past the limit of ten (the oldest reached goes) and one another
  person held (theirs is released); finding it again; a test push, six a minute; and
  removing one, which ends that browser's kept sign-in and session. The address a
  browser turned push on at is always the platform's on this build, which has no custom
  domains yet.

  Part 9c ports the bell: a person's alert notifications in one organization, a page of
  twenty with the unread count, what the bell polls, and marking them read by id, up to
  one shown, or by alert. Someone who is not a current member with Device.view (a super
  administrator browsing) sees nothing and marks nothing. The page links name the page
  alone, as PHP's paginator gives no query back; `distinct` compares rows as PHP's loose
  `in_array` does, so `"10"`, `"1e1"` and `"010"` are one value.

  Part 9d ports the alerts API: the inbox with each filter and grouped by source, one
  alert with the automation steps that raised it, acknowledging one or many (listed, or
  every open alert of a source), assigning, comments, and an alert's notifications with
  a retry that queues the delivery again at its next generation. An alert of another
  organization is not found before anything is refused. PHP reads the deliveries and
  comments with `DB::table`, so their times are PostgreSQL's own text
  (`2026-01-10 08:11:00+00`), not a model's cast. A device binding with no
  configuration makes PHP's trigger view answer 500, so the recorded bindings all have
  one.

  Part 10a starts the automations API that T071's verification script drives: the
  organization's settings (turning automations on, the stop switch, which cancels the
  actions still waiting), one automation as its editor reads it (a geofence workflow
  as WorkflowController shows it, with an empty node config as `{}`), its canvas
  layout, what its deployments asked for, one deployment, and the runtime's health.
  The settings routes are named now, as a `Route::match` gave them numbered contract
  ids. Revisions compare strictly, as PHP's `===` does: a revision sent as text is a
  conflict. A deployment keeps no model timestamps, so its times are PostgreSQL's
  text. Validating, saving, simulating and deploying are left for Parts 10b and 10c.

  Part 10b writes them: a draft checked by the runtime without keeping it
  (`dag/validate`), a new draft and the next revision of one (an automation when its
  graph is schema v2, a geofence workflow otherwise, each compiled by the runtime and
  kept with a revision snapshot and an audit event), and a simulation of the stored
  draft. A revision's snapshot is what PHP's `toArray()` writes: for an automation,
  every column in the table's order with the model's casts; for a geofence, its view.
  `distinct` on a field of each row (`nodes.*.id`) compares the same field across the
  rows. These routes lift the framework's JSON field and body limits to PHP's, and
  `DagController::store` now returns its payload so the contract documents 201 only.
  Deploying is left for Part 10c.

  Part 10c turns them on and off: a deployment request for an automation (checked
  against the stop switch, a device that moved away, the recompiled graph, the
  applied configuration of every binding, and one reviewed command grant per command
  node, each within the device's point map and override durations) and for a geofence
  workflow (compiled by the runtime against the applied configuration and generation).
  Each writes the deployment, moves the workflow's pointers, queues the outbox row the
  runtime reads and records an audit event; the same operation asked again answers the
  deployment it made. Database ids in an answer are masked as `numbered`, as the test
  role cannot move a sequence, and a deployment read back carries PostgreSQL's text
  time. `DagController::deploy` now returns its payload, like `store`.

  Part 10d lets the automation worker send the device commands automations ask for
  (DagActions::tick): within the grant the deployment was approved with, once the
  approver may still run automations and command the device, the device runs the
  configuration the deployment saw, no uncertain command waits on the point and the
  target's cooldown and rate allow it. The command is prepared and confirmed as a
  person's is, with the action's deadline and id, and named by the action. A refusal
  fails the action with its message; an approver who lost the permission, or a
  building's write switch, also holds the deployment's commands with the reason. A
  command already sent is followed to its outcome. The runtime's 5xx leaves the action
  for the next pass, as in PHP. `node tooling/test-devices.mjs --automation-only
  --switch-to-go` onboards the devices on PHP, lets the Go build claim the database and
  runs the automation verification script on it: the alert opens and the Go worker's
  command reaches the device.

  Part 10e ports who an automation's alerts reach (NotificationSettingsController):
  the settings shown and saved by someone who manages devices, refused over a stale
  revision, checked so every recipient is a verified member who may view devices, and
  the picker of such members, 50 a page by id, filtered after the page as PHP does.
  verify-automation then sends its alert to the person who made the automation and
  follows it to the bell, to the harness's own SMTP server and, decrypted, to a browser
  whose push endpoint points at the harness's own push service
  (`tooling/lib/delivery-sinks.mjs`). Both builds now mail through SMTP with push on,
  and the PHP run has an alerts queue worker too.

  Part 14a ports what a workflow's pages read: the workflow list (geofence workflows,
  or every automation with `kind=all`; the search is PostgreSQL's case-sensitive
  `like`, its `%` and `_` left as wildcards, as PHP sends them), the geofence node
  catalog, a workflow's transitions as reported, what runs (an automation's stopped
  reason described), the location overview with the retention in effect, and the
  alert overview.
  Archiving an automation that runs asks for a disable deployment first, through the
  same request Part 10c ports; one still being activated is refused, and restoring
  takes any workflow back to the lists. Neither touches when the draft last changed.
  Part 14b ports what an organization's automation pages read about running
  automations: the automation directory (where each stands, what starts it and its
  latest problem, 25 a page), the alert limits applied automations hold on a set of
  devices (the definition's limits worked out as `DeploymentGraph::alertLimits` does,
  checked against the shared fixture), and an automation's execution history: the
  series band with the deployed steps described, the timeline and one evaluation with
  its trace and the actions it asked for. A refusal from the runtime is a 503 on both
  builds. `min` and `max` now compare a number exactly, as Laravel's BigNumber does,
  so an id past the largest integer is refused for both reasons.
  Part 14c ports an automation's scenarios and reconciling an uncertain command:
  listing, saving (created or updated against the draft and scenario revisions, at
  most 50 to a workflow and 256 KiB to a scenario, each step checked as
  ScenarioSimulation checks it), deleting, running one through the runtime's simulate
  request and judging its expectations as `ScenarioSimulation::evaluate` does (the
  last 20 runs kept), and the run history. A command left uncertain or timed out is
  reconciled only when the runtime's command check reports the device already at the
  target; the note is kept, the target forgets the command and the activity log
  records it. A refusal from the runtime is a 503 on both builds.
- [x] T071 [US4] On a Go build: the automation verification script passes and an
  alert reaches the bell, the mailbox and a subscribed browser

## Phase 11: Dashboards and integrations — User Story 4 (P2)

  Part 11a ports the dashboards that need no dashboard document checked: the list with
  its archive filter and count, stars, archiving and restoring (no edit, so the
  dashboard keeps when it last changed), deleting, the versions kept and one version,
  who a dashboard is open to and saving that (never with anyone outside the
  organization, the owner and a repeat left out, the change in the activity log), and
  the Share dialog's roles and members. A version's number is at most nine digits, as
  the PHP route has it. PHP answered 500 to the Share dialog's list without a `search`;
  it now lists the first roles and members, in both builds. Left for 11b: creating,
  saving, duplicating and restoring a version (DashboardDefinition and SaveDashboard).

  Part 11b ports them. A dashboard document is checked as DashboardDefinition checks it:
  its rules, in the order Laravel reports wildcard rows (a list's plain values before
  the rows that hold arrays), then each panel against the devices, parameters, alerts,
  geofences and workflows of the organization, and the layouts against the panels. A
  save holds the dashboard while it checks the version read (409 when it is archived
  or another session saved it), keeps a version and prunes past fifty, and logs the
  names, folders and tags it changed and which other parts changed. A copy keeps who
  the original was open to. Restoring a version checks it again as a save, so a device
  that left the organization cannot come back. The validation engine learned
  `required_if` against a row's own field, `after` and `before` against another field,
  strict `distinct` and the state value of a state colour.
- [x] T072 [US4] Port the rest of Dashboards by the recipe

  Part 11c ports the application token guard and the reads that need nothing more: the
  devices, alerts, sites and entities an application's grant covers, by device list
  and by entity scope. A token is found as Sanctum finds it (`id|secret` by its id, a
  bare secret by its hash), must belong to an application of the organization that is
  not revoked, carry an expiry still ahead and hold the ability on both the
  application and the token; each application may ask sixty times a minute, whatever
  its address. The progress check reads `applicationToken` and `x-abilities` from the
  route table. PHP answered 500 to a token whose id is no number; it now answers 401,
  in both builds. Left for later parts: the partner (person's token) routes, the event
  feed, telemetry, locations and geofences, and the applications' own management.
  Part 11d ports what a partner application does for the person who connected it
  (ADR-033): send a command, read one, acknowledge an alert. The person's token is a
  Passport JWT checked as league/oauth2-server checks it (RS256 by the platform's
  public key, `PASSPORT_PUBLIC_KEY`; its time; its row not revoked; its client not
  revoked) before anything is counted, and from then on the route's 240 a minute
  counts the person, not the address. The connection must be `operate`, not revoked
  or idle, through its application, not revoked and still on the token's client;
  otherwise every token that client holds for the person is revoked. Then the
  organization's switch, the person's membership and 120 a minute and 2000 an hour
  for each connection; a use renews the idle window at most once a minute, and every
  event recorded names the application (`ActivityLog::within`). The recording signs
  its tokens with a key pair it makes and keeps the public half with the examples.
  Reading a device with a person's token is left for Part 11e, with the device read.

  Part 11e ports reading one device (`read.device`), the one read that takes either
  token: a bearer shaped like a JWT is a person's, checked as Part 11d checks it, and
  the read then runs with the application's grant and abilities; anything else is an
  application's token. The progress check spells that guard `integrations.Either`.
  The device comes with its profile, site and parameters; with `entities:read`, its
  anchor and its points (`EntityPoints::at`: names from the placement or the parameter
  placement, the earlier one keeping a name at an entity, points that clash or whose
  parameter is gone left out); with a person's token, the parameters that person could
  command now, closed while writing to the building is off and limited to what the
  deployed point map marks a command.

  Part 11f ports the event feed (`event.index`, `event.checkpoint`). A cursor is the
  position sealed with the application key as `Crypt::encryptString` seals it, so a
  cursor either build gave opens on the other; it names the application, its
  organization and its grant's revision, each compared as PHP compares them (an integer
  must be written as one). A page lists the journal's events after the cursor, up to the
  head, whose device the grant covers now, less the events of a workflow alert the grant
  may not see; the next cursor passes the ones left out. Each snapshot goes through PHP's
  decode and encode (`php.Decode`). The examples say where a sealed cursor is, and the
  tests open both and compare what they hold.

  Part 11g ports the latest telemetry reads (`telemetry.latest`, `telemetry.latestBatch`):
  the runtime's latest readings for a granted device, or up to 100 at once, passing on
  the fields the contract names in the order the runtime gave them, under the keys it
  used (`array_map` keeps them). The batch refuses the whole request when any device is
  outside the grant, and fails, as PHP does, for a UUID sent in capitals (found by the
  query, then missed as a key). The runtime's refusal (422) and timeout (504) were not
  in the contract; they are now (drift log).

  Part 11h ports stored readings and history (`telemetry.records`, `telemetry.history`),
  DeviceReadings with EarlierReadings: a moved device's pages continue into each earlier
  part it may read, newest first, under the parameter each profile copy mapped (the
  newest copy first; a key PHP holds as an integer is passed over), with the
  `earlier.<consumed>.<hops>.<cursor>` cursor; history asks every part at one bucket
  width and lists the earlier parts' series first. The window rule's pattern holds a
  pipe, so a `regex:/…/` rule now ends at its closing slash.
  Part 11i ports managing applications (`application.index`, `store`, `update`,
  `rotate`, `revoke`, `partnerClient`, `removePartnerClient`), thirty a minute for each
  person: grants of devices or a scope checked as ApplicationController does, fifty to
  an organization, each change under the application's lock and its revision (409 when
  stale or revoked), a new token or grant retiring the old tokens and the pending
  webhook deliveries, a partner client whose return addresses are https or http on
  localhost, and revoking or removing it disconnecting everybody who connected it. The
  contract now lists the 409 of `update` and `revoke` and the message-only 422 of
  `rotate`.
  Part 11j ports an application's webhook (show, configure, disable, deliveries,
  retry) and the `integrations:webhooks-work` worker: an operator-approved HTTPS host
  on 443 that resolves only to public IPv4 addresses, the connection kept to the
  address checked; each delivery and its body kept before the send, signed over the
  time, its identity and the body, retried after 10, 30, 120 and 600 seconds within
  a day. PHP fix: reconfiguring a webhook left it disabled (the model saved after the
  cancellation saw no change). The contract now lists configure's message-only 422
  and disable's 409.
  Part 11k ports the location reads: a page of the versions of a device's location
  binding the runtime applied (failed, pending and other organizations' left out),
  each with the binding's fields in the order it was stored, and one location event
  under a version, read from the runtime with the whole binding and the retention in
  effect. The recorded webhook effects now compare a delivery's due time with the
  wall clock, which a slow CI run had shown the Go test's transaction time hid.
  Part 11l ports the geofences an application keeps: saved and turned on in one
  request under the caller's operation UUID (the same request again answers what it
  made; another request under it is refused), a workflow per device compiled by the
  runtime and written with a revision snapshot, then each device's deployment asked
  for in a transaction of its own, a refused one failing only that device until it
  is retried; read back, with only the grant's devices. The Go deployment request
  takes an actor that may be nobody, as an application saves without a person.
  Part 11m ports the location map: each requested device's binding, the geofence
  assignment watching it (of the geofence named, if one is) and the workflow's applied
  deployment, sent to the runtime for the latest fix and trail, each entry told
  whether its geofence workflow has an alert open.
  Part 11n ports the live telemetry stream: the runtime's server-sent events relayed
  as they come (one `open`, a resumed position from `Last-Event-ID` or `after`), a
  `closed` frame naming why it ended, the grant, the credentials and a scope's device
  set checked again every 30 seconds, and the open streams counted per application,
  per organization and per platform. The recorder now keeps what a streamed answer
  wrote.
- [x] T032 [US4] API token guard over `personal_access_tokens`: abilities, expiry,
  last-used time; tests; a token issued by PHP is accepted; teach the progress check
  how the Go application spells a token and its abilities (moved from Phase 2: the 25
  operations that take a token are all here)
- [x] T073 [US4] Port Integrations by the recipe: applications, the integration API,
  the event stream and the `integrations:webhooks-work` command
- [x] T074 [US4] On a Go build: the integration and SDK verification scripts pass
  unedited, with a token issued by PHP
  (2026-12-09 on the local stack: `verify-integration-sdk.mjs` and
  `verify-telemetry-sdk.mjs` pass unedited on both builds. On the Go build the PHP
  fixture script runs in a one-off container of the PHP migration image, which stays
  on the machine. `verify-webhooks.mjs` still sent a bearer token the fixture stopped
  writing when people moved to session sign-in, so it failed on PHP too; it now signs
  in like the other two and passes on both builds. A token minted by PHP's own code
  read devices and latest telemetry from the Go build and streamed live telemetry
  from it: one `open`, then readings, resumed from `Last-Event-ID`, a device filter,
  404 for a device outside the grant, and the session closed as `client`.)

## Phase 12: Agents and assistant — User Story 4 (P2)

- [x] T075 [US4] The OAuth server by the recipe, with a module chosen under the review
  rule: clients, grants, access and refresh tokens issued by PHP keep working
  Part 12a ports the token endpoint, dynamic client registration and discovery, with
  no new module: the two formats a token is kept in are written with the standard
  library (`support/passport`). An access token is a JWT signed RS256 with Passport's
  private key, its claims in lcobucci's order and spelling; a code or refresh token is
  sealed as league seals it, Defuse's password format keyed by the application key.
  The grants Passport turns on (authorization code with PKCE, refresh token, client
  credentials) check what league checks, in league's order, with league's errors and
  hints; a used code and a refreshed token are revoked, as league revokes them. The
  recorder sends forms now, as an OAuth client does. Tests hold each token this build
  issues against PHP's for the same request (claims, payload, lifetimes), have PHP's
  own libraries open this build's, and redeem a refresh token PHP issued. Part 12b
  ports the authorize page and the portal's consent endpoints: the request is checked
  in league's order (a loopback return address matches on any port), a person who is
  not signed in is sent to the portal's /connect page with the address to come back
  to, as Laravel writes it (`fullUrl`), and one who owes a second step is sent to set
  it up first. The waiting request is kept in this build's own session, which the
  authorize route starts only once the deployment offers agents, as the PHP route's
  middleware order does. Approving replaces the person's connection with the client
  and revokes its tokens, records `partners.connected` for a partner application, and
  sends the browser back with a code sealed as league seals it; denying sends it back
  with access_denied. Redirects carry Symfony's page, and tests compare it as text.
  The recording replays 61 requests from four browsers, with the page's token rewritten
  to this build's; the codes this build seals hold what PHP's hold, and are redeemed.
  The organization's agent access settings and its connection lists come with T076.
- [x] T076 [US4] The MCP endpoint and contracts/agents/tools.json
  Part 12c ports the pages around it: an organization's agent access settings and its
  switches (`agentAccess.show`, `agentAccess.update`), its connections and what each did
  (`connection.index`, `connection.disconnect`, `connection.activity`), and a person's
  own (`connection.mine`, `connection.disconnectMine`). Disconnecting revokes the
  person's tokens for that client, as PHP does, even when the connection had already
  ended. The contract now lists the 422 a switch the platform does not offer answers
  and the 404 a person's list answers when both switches are off.
  Part 12d ports the endpoint itself (`POST /mcp`, and the 405 of `GET` and `DELETE`):
  laravel/mcp's JSON-RPC with both protocols (the 2025 `initialize` session and the 2026
  `_meta` requests whose headers mirror the body), the parse and request errors and
  their statuses, the paged lists, `server/discover` and the `subscriptions/listen`
  stream. Passport's token comes first, then the connection: an expired or missing one
  revokes the client's tokens; a partner's, a switched-off organization's or a former
  member's call is refused; each connection may call 120 times a minute and 2000 an
  hour; use extends it by 90 days. The tools are listed from a copy of
  contracts/agents/tools.json that a test keeps equal to it; calling one answers that it
  is not available in this build until Part 12e ports them with their activity log.
  Part 12e ports `list_sites`, `find_devices` and `list_alerts` in AgentTool's envelope
  (the text JSON-encoded as laravel/mcp does, byte for byte), with every call recorded in
  `agent_activity` and refusals as tool errors (`invalid_input` with Laravel's messages,
  `permission`, `too_large`). The device list gains the tools' `presence` filter and the
  alert list their `site` filter.
  Part 12f ports the portal's home (`overview.overview`) and `get_overview` over one
  summary, a device's offline-alert settings and tracker state
  (`deviceConnectivity.show`), and `get_device_health`, which asks the runtime for the
  readings and then the tracker's state, as the PHP application does. It also fixes a PHP
  ordering bug: alerts activated in the same instant, and automation states, now come in
  a stable order. `get_measurements` and `get_ingestion_diagnostics` still answer
  that they are not available.
  Part 12g ports a device's measurements over a range (`device.history`,
  `device.historyRecords`, `device.stateHistory`, `device.counterIncrease`) and
  `get_measurements` over the same reads: history at observed time joins a moved
  device's earlier parts by data type and unit, recombines buckets that meet and finds
  pauses again across them; state durations are summed over ranges shared out by the
  time each covers; a counter's buckets are summed where they meet, partial only at the
  joined range's ends, refused when its unit changed. A tool whose read the runtime
  refuses or cannot answer fails as AgentTool does (`unavailable` for 503 and 504).
  Part 12h ports the last tool, `get_ingestion_diagnostics`: a device's lifecycle,
  configuration state, source and what it is heard through, last reading, review and
  unmapped metrics against its applied mapping, and current reading quality, then the
  checks of the data source that feeds it; a data source's own status, connectivity
  (broker, webhook or polling) and decoder tests where data sources are on. A runtime
  that cannot answer leaves the reading quality unknown; one that finds the request
  invalid refuses the call. Every tool in `contracts/agents/tools.json` now runs in Go.
- [x] T077 [US4] Port Assistant by the recipe, with the `assistant` worker, provider
  keys and recovery; proposals still wait for a person's approval
  Part 12i ports the admin AI assistant page: the provider, model, spend limits and
  keys in effect (saved first, then the environment), saving them with the page's
  revision, removing a key, and testing a connection. The test sends the request
  Laravel AI sends (OpenAI's Responses API, Anthropic's Messages API) to a fake
  provider and reports what its exceptions report, keys redacted. Laravel Converse is
  not adopted: it is PHP only, and the assistant's own provider layer stays in Go
  (research R13).
  Part 12j ports the assistant's conversations: the panel's settings (the profile
  assistant's capabilities and authoring schema), listing, starting, opening,
  following, stopping a reply and deleting, for the profile, Help, automation and
  device onboarding assistants. Opening or following a conversation first fails a run
  the worker stopped answering, as PHP's recovery does, and a conversation is not
  deleted while a run is in progress. Sending messages, sources and the worker follow.
  Part 12k ports sending a message: the reply is queued for the worker with the day's
  allowance held, the same request gets the same reply, a message instead of an
  approval rejects the waiting tool call, Help checks its page, and an automation
  message keeps the editor's draft as it was sent. Until the Go worker writes replies
  (Part 12l), its `RunAssistant` fails a queued reply at once, as PHP's job does when
  its worker stops. A message citing an execution answers not ported until the
  automation timeline is.
  Part 12k-2 ports a profile conversation's sources: uploading one and downloading it
  again. A file's type is finfo's, as PHP 8.4's bundled libmagic reads it
  (`support/finfo`): JSON, CSV and whether content is text are ported from that copy,
  because other libmagic versions answer CSV differently; the rest comes from the
  `file` command, which the Go image now carries with poppler's pdfinfo. The recorder
  asks PHP's finfo about some 130 contents and the test checks this build gives each
  the same type. The Go API and worker mount the `assistant-private` volume PHP uses,
  given to the Go image's user first (`api-go-storage`).
  Part 12l-1 starts the Go assistant worker with Ask Help: `RunAssistant` takes a
  queued Help reply, gives the model the page's best guide excerpts (Help's retrieval,
  now usable outside a request), the earlier answers the person may still read and
  the organization's product name, and keeps a supported answer only with citations
  it was given. The provider request is Laravel AI's structured prompt, sent to OpenAI
  or Anthropic directly (`domain/assistant/generate.go`); failures, the per-reply
  limit, a cancelled reply and what each costs are settled as PHP's job settles them.
  The recorder runs PHP's job against a fake provider and keeps what it was asked, so
  the test checks this build asks the same. Profile, automation and onboarding replies
  (their agents and tools) still fail at once until later parts port them.
  Part 12l-2a ports the two automation editor reads the automation assistant's tools
  call: the runtime's node types (`dag.registry`, kept so they still answer, marked
  stale, while the runtime is unavailable) and the devices an automation may bind
  (`dag.resources`, 25 a page; asked for devices to control, only those whose applied
  mapping commands a point that reports its state, each with its override point's
  automatic value).
  Part 12l-2b writes automation editor replies in the Go worker: Laravel AI's streamed
  agent loop for OpenAI's Responses API and Anthropic's Messages API (eight steps, one
  tool call a step, each step resending the provider's own output and the tools'
  results), the reply's text written for the editor a quarter of a second at a time,
  and the automation tool's five actions (`discover`, `schema`, `find_devices`,
  `find_geofences`, `preview_workflow`). A preview restores the draft's boundaries,
  completes bindings as the editor writes them, refuses outdated ones, compiles the
  graph in the runtime and keeps it as the conversation's one pending proposal. The
  recorder runs PHP's worker against a fake provider that streams; the test replays
  each request in order, a proposal's new id in a tool's result included.
  Part 12l-5 writes the profile and device onboarding assistants' replies, the last
  scopes the Go worker refused: the remembered conversation (Laravel AI's tables,
  replayed to the same provider with its own output), the approval that pauses a reply
  and resumes it, `ProfileAssistantTools`, `ApplyProfileSection` and the sixteen
  onboarding actions, with access checked again before every call. What the PHP worker
  asked and left in the database for some fifty replies is kept in
  `tests/feature/testdata/kept_replies.json.gz`, so `Test_kept_replies` needs no PHP.

## Phase 13: Money and growth — User Story 4 (P2)

- [x] T078 [US4] Port Billing by the recipe: accounts, plans, allowances, the payment
  provider and its webhooks, in test mode
  Part 13a ports the platform's billing catalog: tax rates, the operator's billing
  settings and plans (14 operations, `domain/billing`). A plan's allowances are
  checked with PHP's attribute names for each kind (`rules.ValidateLabelled`); its
  history reads the activity log as PHP's `PlanHistory` does, price and allowance
  changes in the same words. A plan change that shortens an organization's retention
  still answers 409 until confirmed, and once confirmed keeps the old period for the
  grace days. Billing emails are not ported yet: a change that would owe one (a
  shortened retention on an account with owners, a device-limit threshold reached) is
  refused as not ported, whole, until the part that ports the emails. Part 13b ports
  them and lifts the holds: the notices ledger (`billing_notices`, once per account,
  kind and key) and `DeliverBillingEmail` on the alerts queue, which checks ownership
  and a verified address again before it sends. The retention reduction and usage
  threshold emails are written as PHP's plain-text views write them, and go out once
  the change commits, as `DB::afterCommit` sends them. Part 13c ports the platform's
  billing accounts (7 operations): the list and its filters, an account's page (its
  allowances by source, this month's usage with shares, prices with overrides and its
  history in PHP's words, ties ordered by rank), creating, editing, deleting and owners.
  Deleting ends the plan, records an ended trial and releases the portal addresses.
  `?plan=` with a value that is not a UUID answers 500 in PHP (PostgreSQL refuses the
  cast), so the recording asks with an unknown UUID instead.
  Part 13d (#470) ports what platform staff change on an account, its trials and usage (12
  operations): the plan (an archived plan refused, the same paid plan a no-op, an open
  trial ended and its owners emailed), allowance and price overrides (prices from next
  month, with `effective_from`), billing details (an archived tax rate only if the
  account already has it), starting, changing, ending and converting a trial (with a
  card the end is paid, without one `trial_unpaid`), and usage for staff in any month,
  for owners (SMS shown only when Twilio is configured, `TWILIO_ACCOUNT_SID` and
  `TWILIO_FROM`) and an organization's own share with its retention. A change that
  shortens retention answers 409 until confirmed. The admin routes check the platform
  permission (`can:` middleware) before the request's rules, so a person without it
  gets 403 even for a malformed body; these handlers, and creating and editing an
  account (13c), now do the same. `date_format` is ported for `Y-m` only.
  Part 13e (#480) ports the platform's activity feed and creating and moving an
  organization (3 operations). The feed is cursor-paginated as Laravel's
  `cursorPaginate` writes it (`support/api.CursorPaginate`: an id cursor, links that
  carry the rest of the query), names subjects by their current name, and words
  actions from ActivityCatalogue's list (`domain/audit/catalogue_list.go`, kept in
  step by hand). Creating an organization makes its billing account, plan or trial,
  default roles and audit events in one transaction; moving one refuses with 409 while
  devices cross organizations of its account or a move is stopping, guards a shorter
  retention, and releases the old account's portal addresses when it has no
  organization left.
  Part 13f (#486) ports what owners see of their billing accounts and the platform's
  invoice reads (11 operations): an owner's accounts (allowances without switches, and
  without SMS where none is sent; this month's usage, prices, latest issued invoice and
  saved card), a new organization under an owned account (the organization limit
  checked under a lock, a free slug made from the name when none is given, the owner
  its administrator), issued invoices and credit notes with their CSV, and for platform
  staff the invoice list and its filters, the accounts whose invoice waits for final
  usage, an invoice with its history, and its CSV. CSV is written as fputcsv writes it
  (a field with a space is quoted). A path such as `{invoice}.csv` shares the route of
  its bare wildcard (`routes.suffixed`), as http.ServeMux cannot match it. PDFs came
  with T079.
  Part 13g (#491) ports platform staff's invoice writes (5 operations): drafting a
  month before its usage is final, with a note (a month not begun, one without a plan
  and one already invoiced refused; a trial past its end ended first), recalculating a
  draft from the records while keeping its adjustments, adding and removing
  adjustments, and recording a payment made another way, which settles the invoice,
  brings the account's past-due flag up to date and mails its owners a receipt. Lines
  are computed as InvoiceDrafter computes them: each run of days charged to the
  assignment in force at 00:00, alert and data point overage per assignment, tax at
  the account's rate and the account's credit as a last line. The rules gained
  `not_in`. Issuing and credit notes attach the PDF, so they came with T079.
  Part 13k (#531) ports card payments through Stripe (6 operations): the Checkout page
  where an owner saves a card, forgetting it, the page that pays an issued invoice, the
  owner's return from it, Stripe's signed webhook, and staff checking pending payments
  with Stripe. `support/stripe` is the client, on the standard library: form-encoded
  requests in stripe-php's order with its pinned API version, its errors, and webhook
  signatures with their tolerance. `ChargeInvoice` is a job of the Go worker and
  `billing:payment-reminders` queues it. The replay gives both builds a fake Stripe and
  compares every request: method, path, parameters and idempotency key, then the rows,
  audit events, notices and emails. Deliberately different: a signature header with a
  part that has no `=` answers 403 (PHP fails with 500), and an event whose metadata
  names something that is not a UUID is ignored (PHP asks PostgreSQL and fails). Issuing
  an invoice queues attempt 1, with T079.
- [x] T079 [US4] Invoices as PDF (research R17); the owner approves the layout beside
  the PHP one. Invoices and credit notes as PDF for platform staff (drafts too) and for
  an account's owner (4 operations), typeset in Go (`support/pdf`), their text compared
  with PHP's. The owner approved the layout on 2026-12-14.
  Issuing and credit notes (2 operations) follow it: numbers without gaps, the account's
  credit taken off or added to, the PDF mailed to the billing contact and each owner, and
  card charge attempt 1 queued. The recording found that PHP's email gave the total in
  minor units with no currency; both builds now write it as money. With these, every
  operation of the contract is ported
- [x] T080 [P] [US4] Port SignUp by the recipe. Part 13a ports its eight operations: the
  form and its checks (a hidden field, a token sealed when the form was shown, three
  seconds to two hours), the limits per address, per email and per browser, the daily
  ceiling, the link mails, confirming a link (the person, a billing account they own,
  the organization with its default roles, and its audit events, as
  OwnerOrganizations writes them), the waiting page that signs its browser in once,
  sign-in with a waiting sign-up's password, and the platform's settings and list.
  Mails are queued on `alerts`, as PHP queues them, and tests render each against
  PHP's. The test replays the recorded requests browser by browser, the forms with
  tokens made at the time of the test, and compares what they left.
- [x] T081 [P] [US4] Port Support by the recipe
  Part 13s-1 ports a person's tickets (11 operations: list, file, summary, read, edit,
  attachments, replies, people, tag and untag, mark read). Attachments go to the
  `local` disk at `support/<ticket>/<uuid>.<ext>` and are served with PHP's headers;
  the build parses multipart itself (`Operation.Uploads`). Team emails are queued on
  `alerts` as `DeliverTicketEmail` and compared with PHP's mails in the replay test.
  Part 13s-2 ports the team's queue (12 `adminTicket.*` operations): super
  administrators only, path models bound before the 403; team replies and internal
  notes with a status change under the revision, team edits, deletion with its
  `support.ticket_deleted` audit entry, and the people's emails about team activity.
- [x] T082 [P] [US4] Port Branding by the recipe, with its address checks
  Part 13b ports an organization's settings (10 operations): its required two-step
  sign-in (only someone with their own second step set up may change it; a change is
  audited), its own logos for light and dark appearance, the public brand-image route,
  and entity memberships across the tree (one current membership per member and group
  type; joining another group of the type ends the first). Images are checked by
  content, decoded and stored again as PNG at `branding/<uuid>/<variant>.png` on the
  `local` disk, PHP's layout, with PHP's sizes (`golang.org/x/image` decodes WebP and
  resamples). The pictures' bytes differ between the builds, so a new logo's address is
  compared by its shape; a fixture image is served byte for byte.
  Part 13c (#475) ports a billing account's brand (8 operations): the branding page and the
  brand's name, short name, support link and images, for the account's owners (another
  account answers 404; a change needs the `branding` allowance) and for platform staff
  who manage organizations (any account, allowance or not). Texts are saved under the
  revision the editor read (a brand changed since answers 409); a first save makes the
  brand; every change is audited on the account.
  Part 13d (#477) ports portal addresses (11 operations): an account's name under the
  platform's domain and its custom domain, claimed, renamed (the old name leads to the
  new one), checked at most once a minute and given up by its owners or by staff, and
  the staff list, suspension and restore. A domain's CNAME record is looked up with the
  system resolver and the certificate read from the deployment's proxy, as PHP does;
  owners hear of a lapsed or unreachable domain through the billing notices ledger. The
  replay test runs with addresses on and the DNS check off, as in development.
  Part 13e (#478) finishes the area (5 operations): what a portal address is given before the
  app starts (`runtime-config.js`, the manifest under the brand's name, and the icons,
  else the platform's own file through the proxy's `X-Accel-Redirect`), and a super
  administrator acting as someone else and leaving. While she acts as a person, what
  they do is recorded with `impersonated_by`, `v1.me` shows it, and the person's
  required second step is not asked of her.
  Part 13f (#484) ports firmware starters (2 operations): the targets in
  `firmware/starters/targets.json` whose sources are present, and a starter for a direct
  device or a gateway built from published profiles, zipped with every entry dated a day
  back, with a gateway's selection saved. The Go image carries the SDK, the starter
  templates and the contracts as the PHP image does (IOT_FIRMWARE_PATH,
  IOT_CONTRACTS_PATH). The replay test compares each zip's files with PHP's; the zips'
  bytes differ.
  Part 13f-2 (#487) ports firmware kits and connection settings (4 operations): a
  direct device's settings with its connection kit, a gateway's after broker-admin gives
  it its access (BrokerProvisioner), and either one inside a starter. A gateway kit
  takes what the request leaves out from the gateway's saved selection, each profile at
  its newest revision. The MQTT endpoint and CA are DEVICE_MQTT_PUBLIC_URL and
  DEVICE_MQTT_CA_FILE; the replay test has broker-admin answered by the fake runtime.
  Part 13g (#490) ports device onboarding (5 operations): a setup for a direct device
  (its own Edge Node on the organization's connection for direct devices) or a source
  behind a gateway, kept by its request UUID; a direct connection's broker access,
  which leaves a diagnostic and answers 202 when broker-admin refuses; and its kit, as
  JSON and as the zip. Broker-admin calls moved to domain/broker. Store, provision and
  the zip declare the message-only 422 (Unprocessable) they answer; the replay compares
  a zip download by its entries (`zipped`).
  Part 13g-2 ports bulk onboarding (3 operations) and its job, OnboardDiscoveredSources:
  a run over a gateway's discovered sources, kept by its operation UUID; each source
  becomes a device with a name and code from the pattern, the mappings its birth
  suggests (MappingSuggestions::forSource), a setup and an activation request. A source
  that does not fit is skipped with the reason; one held at the device limit stays
  registered and fails, so a retry activates it. Saving a draft and activating moved
  out of their handlers (saveDraft, activate) for the job to share. Store declares the
  message-only 422 it answers.
  Part 13g-3 ports the proxy's question whether a host is in use
  (`api.internal.portal-addresses.ask`): 200 for an address that serves or a renamed
  name still sending its visitors on, 404 otherwise, 401 without the shared token
  (PORTAL_ADDRESSES_TOKEN, 32 bytes at least). Recorded with the portal bootstrap.
  Part 13g-4 ports the public site's access request form
  (`api.site.access-requests.store`): validated, mailed to ACCESS_REQUEST_EMAIL with a
  Reply-To of the person asking (not mailed when the hidden `website` field is filled),
  404 with no address, five an hour from one address; a browser posting the form goes
  back to ACCESS_REQUEST_RETURN_URL with `sent=1` or `error=1` (303). The Go API now reads
  urlencoded forms as PHP parses them.
  Part 13g-5 ports the last routes outside the contract: `GET /`, Laravel's welcome view
  (kept as PHP renders it, with the app's name, locale and the Laravel version prebuild
  reads from composer.lock), and the local disk's signed URLs (`storage.local`,
  `storage.local.upload`), checked as `hasValidRelativeSignature()` checks them, with
  Laravel's 403/404 error pages outside `api/`. The framework's own `/storage` mount of
  the public disk is off: the PHP application serves no such route.
  Part 13j starts on point maps: `pointMap.similar` (equipment like one mapped, asked of
  the adapter manager) and `pointMap.suggest` (the ticked points read once and each
  storable one suggested as a reading, keyed as Str::snake keys it, with what the
  server lets be written of it). The rules gained `required_unless`.
  `pointMap.commandPoints` follows: a point map held to its contract and its rules
  (PointMaps::validate) and the server asked what each reading's point allows. The
  contract check is `support/contracts`, which holds a value to a schema of contracts/ as
  opis/json-schema's CompliantValidator does (its keyword groups, its error limit, PHP's
  arrays), checked against PHP's answers for over ten thousand changed point maps; the
  rules keep to `point-map.v1.rules.json`.
  `pointMap.deviceType` ends point maps: a device type made from a map's readings, one
  parameter a reading (a command's limits and states as its display, the server's state
  names as its labels), published at once as PointMaps::deviceType publishes it.
  `deviceLink.history` stops the readings from before a move being shared with the
  organization the device moved to, once, recorded on both sides; the rules gained
  `declined`.
  `telemetryCapture.diagnose` asks the assistant about up to five of a capture's samples,
  their wire payloads left out, once, within the run's allowance, as
  TelemetryDiagnosis::answer does, the cost (or, on a failure, the reservation) charged
  to the day's budget.
  The discovery writes: `discovery.storeConnection` and `discovery.provisionConnection`
  register a host application's connection and give it its broker access, a failure kept
  as the connection's diagnostic and answered 202; `discovery.storeGateway` and
  `discovery.provisionGateway` register an Edge Node on a ready connection of the
  organization's own and give it its access, broker-admin's refusal a 503.
  Part 18 serves the portal at a billing account's address. Until it, a Go build
  answered every request that came to or from an address with the not-available
  response (`portal addresses`, T031), whatever the gate list said of the operation: on
  the first day of the T088 trial a custom domain showed "not available in this build"
  while the platform's own address worked. `branding.ApplyAddress` is
  ApplyPortalAddress: the address by the request's host or its page's, `421
  address_not_in_use` for a host that serves nothing, no admin or agent API on a custom
  domain, and for that one request whose pages are the application's own and where
  passkeys belong (`settings.For`). At an address only the account's people sign in
  (after the password and any second step), `v1.me` lists only its organizations, an
  organization of another account is not found, an invitation is accepted only into
  the account, nobody signs up, a push device keeps its address, and a reset or a
  security change is mailed with a link there in the address's brand. A session or a
  kept sign-in started on a custom domain works only there. The framework put
  `SESSION_DOMAIN` on every cookie that names no domain, which a browser refuses on a
  custom domain, so it is given no domain and `ApplyAddress` adds it everywhere else.
  The contract check takes an address's own answers (421, and the bare 404 of a page
  the address lacks) as no operation's. A release's smoke check asks the API as the
  page of an unclaimed name does from #541 on.
- [x] T083 [US4] The scheduler: every scheduled task and console command of the PHP
  application accounted for in a parity test, each running once and on time

  Part 17a: the inventory is [scheduler.md](scheduler.md). The parity test
  (`tests/feature/scheduler_test.go`) reads the PHP schedule and command list the
  recorder takes from the checkout and holds `commands.Tasks` to them: cadence, overlap
  lock, background. It runs the schedule minute by minute over a day (each task once,
  in its minutes only) and hangs each locked task's run to see it skipped until its
  lock lapses. Ported: `assistant:recover`, `agents:prune`, `adapters:prune`,
  `integrations:prune-stream-sessions`, `passport:purge`, `auth:prune-kept-sign-ins`,
  `sign-ups:prune`, the HTTP bucket prune, and `devices:prune-ledgers` as a command.
  Still listed as waiting: billing's and branding's tasks, the certificate check and
  the operator and deployment commands.

  Part 17b ports branding's: `branding:check-addresses` (the due custom domains checked,
  then the allowance sweep that gives up an address 30 days without its allowance and
  tells the owners), `branding:prune-assets` (with the folders no row names) and
  `branding:serving-name` for the release check.

  Part 17c ports billing's six: `billing:prune`, `billing:end-trials` (with the 7-day
  and 1-day reminders), `billing:device-peaks`, `billing:retention-warnings`,
  `billing:draft-invoices` and `billing:payment-reminders`, each with `--now`. Card
  charges waited for the Stripe port, which queues them now (T078, Part 13k).

  Part 17d ports `adapters:check-certificates`: the notices and the mail to the
  organization's people with Device.manage, in the organization's brand when one is in
  effect, as PHP sends it.

  Part 17e ports the operator commands: `auth:reset-two-step` (which also ends the
  person's sessions on this build), `devices:reprovision-broker`,
  `notifications:backfill`, `devices:recover-workflow-checkpoint`,
  `devices:export-gateway` and `adapters:timestamp-audit`. The replay fakes
  broker-admin and the runtime with PHP's recorded exchanges and keeps a failing run's
  exit status.

  Part 17f ports the deployment and fixture commands the release scripts call:
  `deployment:administrator`, `deployment:staging`, `deployment:activate-staging`,
  `deployment:quarantine-restore`, `devices:prepare-simulator` (with the GPS use-case
  fixture) and the two example profiles, each with artisan's options, lines and exit
  codes (`Test_deployment_commands_do_what_PHP_does` replays what PHP did with each).
  A Go release's `manage.py staging` and its serving-name check run them in the Go
  `api` container; the seeders, `devices:reprovision-broker` and the quarantine restore
  stay in the PHP `migrate` tool.

  Done: the parity test's waiting list is empty. Every task and command PHP defines has
  its Go counterpart, the schedule is held to PHP's cadence and overlap locks, and
  `billing:payment-reminders` charges saved cards since the Stripe port (T078, Part 13k;
  [scheduler.md](scheduler.md#card-charges)).
- [x] T084 [US4] Release image and release tooling for a Go build, refusing to
  assemble one while switch-record.md is incomplete (FR-006). `release.json` names
  `"api_build": "go"` and `API_GO_IMAGE`; `deploy/release/compose.api-go.yml` moves the
  whole API family; `tooling/release/api_build.py` defines a complete switch record
  (data-model) and refuses in the release workflow, in the manifest step and in
  `manage.py validate`/`deploy`. PHP releases compose, deploy and write their manifest
  as before

## Phase 14: Switch readiness — User Story 5 (P3)

- [x] T085 [US5] tooling/verify-api-carry-over.mjs: every row of the carried-over data
  table, checked after a claim in each direction (SC-008)
  On a stack it writes on one build and checks after the claim on the other: the
  password (through the reset mail), two-step sign-in (a code and a recovery code), a
  passkey, an application's token, an agent's access and refresh tokens, the person's
  roles, the log, and that the other build's session signs no one in; it names the
  encrypted columns and the billing tables as not checked there. `Test_carry_over`
  crosses every row both ways without a stack, the PHP side through its own models and
  packages (tooling/api-go/carry-over.php), and fails on a row of the table it has no
  check for or an encrypted column it does not list.
- [x] T086 [US5] The report shows every operation `correct`; every verification script,
  `./taskw devices:test`, both end-to-end suites and the isolation check pass on a
  Go build (FR-025)
  Run 2026-12-15 on main 410aad06 with the fixes below. The report: 554 correct, none
  wrong, behind or not ported. `--stack` on the development stack: 521 of 521 operations
  open. The isolation check: none of 10,000 requests answered across organizations.
  Invoices, their PDF and mail, and card payments with Stripe's test keys: a saved card,
  a charge, a declined one, a payment from the pay link, a replayed event.
  `verify-api-carry-over.mjs` from PHP to Go and back: passwords, two-step sign-in,
  passkeys, tokens, roles and the activity log all carry over.
  Two faults were found in this build and fixed, each with a test: the API and the
  adapter worker kept their cache under different keys, so a batch of activations never
  finished; and a write stopped when its sender left. The rest was in the checks, which
  had fallen behind the portal or never prepared what they need.
  `verify-integration-event-order.php` and `verify-entity-batch.php` run the PHP
  application in their own process, so they say nothing of this build; the recorded
  examples and `Test_` suites cover those rules here.
- [x] T087 [US5] Rehearse on a copy of the pilot's database: claim for Go, use it,
  claim back; evidence stays in the private operations folder and a summary goes in
  switch-record.md (SC-008, SC-009, FR-027)
  Run 2026-12-15; the summary is in [switch-record.md](switch-record.md). Two faults
  were found and fixed, each with a test: outside development this build refused every
  host but APP_URL's, the runtime's calls among them; and a release's PHP role could not
  read this build's queue, so the way back failed.
- [ ] T088 [US5] Seven days on a Go build with live devices, compared with the PHP
  build's seven days before (SC-007). The trial has run on a deployment since 2026-12-16;
  the comparison was not made before the owner's decision (T090).
- [x] T089 [US5] Write specs/041-laravel-go-api/switch-record.md and the operations
  guide for the switch and the way back
- [x] T090 [US5] Give the switch record to the owner. The switch itself is their
  decision and a pull request outside these tasks (FR-026, FR-028). Decided 2026-12-22:
  [ADR-065](../../docs/adr/ADR-065-php-retired.md) removes the PHP application.

## Dependencies

- Phases run in order. Phase 1 and Phase 2 are needed by everything.
- Phase 3 ends in a stop; nothing after it starts without the owner's decision.
- Phase 4 is needed by every later phase (mail, queue, activity log).
- Phases 5 to 13 each need the ones before for the models they share; within Phase 13
  the three [P] domains need only Phase 5.
- Phase 14 needs all of them.

## Parallel opportunities

Within a pull request, tasks marked [P] touch different files: the Go skeleton, the
image and the docs beside the PHP claim in Phase 1; the response layer and the
class-name table beside the tooling in Phase 2; the isolation check and the Octane
image beside the slice in Phase 3.

## Implementation strategy

Phases 1 and 2 are safe to merge and useful alone: the stack can be built either way
and everyone can see what the Go build serves. Phase 3 answers the question the
experiment asks. Stop after any pull request and `main` works: the default build is
untouched, and a Go build serves only what it has proved.
