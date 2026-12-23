# Feature Specification: A Laravel Go Build of the API

**Feature Branch**: `spec/041-laravel-go-api`

**Created**: 2026-12-02

**Status**: Complete, 2026-12-22. The switch was made and the PHP application removed
([ADR-065](../../docs/adr/ADR-065-php-retired.md)), so what this spec says of two builds is
history. SC-007's comparison was not made ([switch record](switch-record.md)).

**Input**: Owner request: "I would like to port the Laravel app to Rust as an
experiment. The new official Laravel Rust system is already available." Then, after a
compatibility spike: "The idea is to use the Rust app in the future, and if we are using
it we won't be using the PHP on the side. It will be a complete switch. So sharing
sessions should be ignored. We should build the project either with the Rust app or the
PHP app while testing." Then, the day Laravel Go was published and after the same spike
passed on it: "Switch to Go."

## Context

The control plane is one Laravel application on PHP
([ADR-002](../../docs/adr/ADR-002-laravel-control-plane.md)): the public API, the
integration API, the internal API the Go runtime calls, six background workers and a
scheduler. On 2026-12-02 it is 24 domains, about 71,000 lines of application code, 555
routes (524 operations in the [public contract](../../contracts/openapi/openapi.json)),
134 migrations and 232 feature test files.

On 2026-12-01 Laravel published the first beta of Laravel Rust, and on 2026-12-02 the
first beta of Laravel Go: frameworks with Laravel's shape (routing, models, queues,
scheduling, mail, notifications, policies) in each language. Both are 0.1 releases
whose documentation allows breaking changes before 1.0 and gives no date for 1.0.

The owner wants to find out whether the API can run on one of them, and to switch to
it completely if it can. This spec covers that experiment and the conditions for the
switch. It changes nothing about what the API does.

### Why Laravel Go

The request began with Laravel Rust. The same compatibility spike was then run on
Laravel Go, with the same result (below), and the owner chose Go on 2026-12-02:

- The repository's data plane is already Go, on the Go version and PostgreSQL driver
  Laravel Go uses. Rust would be a fourth language to build, test and operate.
- Laravel Go documents the portal's sign-in handshake and a long-running scheduler,
  both of which were open questions on Laravel Rust.
- The maintainers of the permission, activity log and PDF packages this application
  uses published Go ports the same day, at 0.1. Go ports of the API token, OAuth
  server, two-step sign-in, billing, AI, MCP and web push packages were not found;
  established Go libraries exist for each.
- Laravel says its Rust framework is slightly faster at the top end. Neither has been
  measured on this application; the first slice measures the one chosen
  (User Story 3).

In this spec "the Go API" and "a Go build" mean the Laravel Go application. "The
runtime" is the existing Go data plane, which this feature does not change.

### What the spike showed (2026-12-02)

A throwaway Laravel Go 0.1.1 application was pointed, read-only, at the development
database with the PHP application's key. A Laravel Rust 0.1.4 application had been
through the same checks the same day, with the same results.

| Check | Result |
| --- | --- |
| Encrypted columns, in both directions | Readable |
| Password hashes, in both directions | Verify; neither side asks for a rehash |
| Role assignments scoped to an organization, stored against the PHP class name | Readable |
| API token hashes | Match |
| Telemetry queries (time buckets, UUID, time zone and JSON columns) | Work |
| Session contents | Do not carry over: the two store them in different formats |
| Values the PHP application wrapped in PHP serialization before encrypting | Decrypt, but arrive PHP-serialized |

The framework's default names for its sessions, jobs, cache and migrations tables are
the names the PHP application already uses, with different contents.

### Decisions already taken

- **An experiment that may become a complete switch** (owner, 2026-12-02). The PHP API
  stays what is released and what a default build runs until the conditions in this
  spec are met and the owner decides.
- **One or the other, never both** (owner, 2026-12-02). A stack is built with the PHP
  API or with the Go API. Requests are never divided between them, and neither runs
  beside the other as a helper.
- **Sessions are not shared** (owner, 2026-12-02). Changing which API a stack runs
  signs everyone out; they sign in again. Nothing else a person has is lost.
- **Same behaviour.** The Go API serves the same contract to the same portal, admin
  app, applications, agents and runtime, from the same database with the same key. A
  difference a client can observe is a defect in the port, not a design choice.
- **The decision is an ADR.** Running this experiment needs a proposed ADR; switching
  needs it accepted, and the constitution's stack line amended in the same pull
  request.

### Clarifications

#### Session 2026-12-02

- Q: Does the switch mean the API alone or the API with its workers and scheduler?
  → A: The whole API family switches together (owner).
- Q: Must feature work land in both applications while the port is under way? → A: No.
  The PHP API keeps taking features and the port catches up before the switch (owner).
- Q: Laravel Rust or Laravel Go? → A: Go, after the same compatibility spike passed
  on both (owner).
- Q: What result from the first slice justifies continuing? → A: At least twice the
  requests per second of the PHP build under Octane, or the same load in less than
  half the memory (owner).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Build the stack with either API (Priority: P1)

A developer chooses which API a stack is built with. Without choosing, they get the PHP
API, exactly as today. Choosing the Go API gives a stack where the portal, the admin
app and the runtime talk to the Go API at the usual address and cannot tell the
difference for anything already ported. Anything not ported yet says so.

**Why this priority**: every later step is tested this way, and it must be safe to
merge long before the port is complete.

**Independent Test**: build the development stack both ways from one commit. The
default build passes today's checks unchanged. The Go build starts, answers its
health check, lets a person sign in and load their own account, and answers one
unported operation with the "not available in this build" response.

**Acceptance Scenarios**:

1. **Given** no choice is made, **When** the stack is built, **Then** it runs the PHP
   API, workers and scheduler as it does today, and no check behaves differently.
2. **Given** the Go build is chosen, **When** the stack starts, **Then** the Go API
   answers at the address the PHP API would have used, and no PHP API, worker or
   scheduler is running.
3. **Given** a Go build, **When** a client calls an operation that is not ported,
   **Then** it receives one documented "not available in this build" response, and
   never a partial, empty or invented result.
4. **Given** a database last used by the PHP build, **When** the stack is rebuilt with
   the Go API, **Then** people sign in again with their existing passwords and find
   their data unchanged.
5. **Given** a release is assembled, **When** the switch has not been decided,
   **Then** the release contains the PHP API only.

---

### User Story 2 - See how much of the API the Go build serves correctly (Priority: P1)

Anyone can run one check against a running stack and get, for every operation in the
contract and every other route the API serves (the runtime's among them), one of three
answers: served and correct,
served but wrong, or not ported. The same check runs against the PHP build, where
everything is served and correct.

**Why this priority**: it is the only honest measure of progress, and it is what the
switch waits for.

**Independent Test**: run the check against a PHP build (every operation correct) and
against a Go build with a handful of operations ported (those correct, the rest not
ported, none wrong).

**Acceptance Scenarios**:

1. **Given** a running stack of either kind, **When** the check runs, **Then** every
   operation in the contract and every runtime route appears exactly once with its
   state.
2. **Given** an operation whose response does not match the contract, **When** the
   check runs, **Then** it is reported as wrong, with the operation and the difference.
3. **Given** an operation was added to or changed in the PHP API after its domain was
   ported, **When** the check runs against the Go build, **Then** the gap is
   reported; it is never silently counted as correct.
4. **Given** a pull request changes the Go API, **When** CI runs, **Then** an
   operation that was correct and is now wrong fails the build.

---

### User Story 3 - A first slice people can use, measured against PHP (Priority: P2)

On a Go build a person signs in and uses the reads the portal polls most: their own
account, the device list, a device's latest measurement and a dashboard. The same reads
are measured on both builds, on the same machine with the same limits, and the result
is written down.

**Why this priority**: it is the cheapest evidence for whether the remaining nine
tenths of the work is worth doing.

**Independent Test**: on a Go build, sign in to the portal, open the device list and
a dashboard for an organization with real data; then run the published measurement
against both builds.

**Acceptance Scenarios**:

1. **Given** a Go build, **When** a member of one organization requests another
   organization's devices or dashboard, **Then** they are refused exactly as on the PHP
   build.
2. **Given** both builds on one machine, **When** the measurement runs, **Then**
   requests per second, median and slowest-percentile times, memory in use and the
   count of failed requests are recorded for each.
3. **Given** the measurement is recorded, **When** the owner reads it, **Then** it
   states plainly whether the Go build met the bar in the success criteria.

---

### User Story 4 - The whole product on the Go build (Priority: P2)

Every domain is ported, with the workers, the scheduler and the routes the runtime
calls. An existing organization's people, devices, adapters, automations, bills,
applications and agents all work on a Go build of a database the PHP build created.

**Why this priority**: the switch needs all of it, but it is the bulk of the work and
depends on the first three stories.

**Independent Test**: take a copy of a database with real history, build the stack
with the Go API, and run every verification script and both end-to-end suites
against it.

**Acceptance Scenarios**:

1. **Given** a person with two-step sign-in and a passkey set up on the PHP build,
   **When** they sign in on the Go build, **Then** both work without being set up
   again.
2. **Given** an application's API token and an agent's authorization issued by the PHP
   build, **When** they call the Go build, **Then** they are accepted with the same
   abilities.
3. **Given** adapter, webhook, connection and push secrets stored by the PHP build,
   **When** the Go build uses them, **Then** every one is readable.
4. **Given** a Go build, **When** the runtime reports events and asks for state,
   **Then** devices, alerts, commands and deployments behave as on the PHP build.
5. **Given** a Go build, **When** scheduled work falls due (trial ends, invoices,
   override releases, pruning), **Then** it runs once, on time.
6. **Given** an action that is recorded in the activity log or sends a notification,
   email or push on the PHP build, **When** it is done on the Go build, **Then** the
   same record is written and the same message is sent.

---

### User Story 5 - Switch, and switch back (Priority: P3)

When every condition is met the owner decides, a release is made with the Go API,
and the pilot runs it. If it misbehaves, the previous kind of release is put back and
reads everything written meanwhile.

**Why this priority**: it is the goal, and the last step.

**Independent Test**: rehearse on a copy of the pilot's database: release the Go
build, use it, release the PHP build again, and check nothing written in between is
lost or unreadable.

**Acceptance Scenarios**:

1. **Given** any condition for the switch is unmet, **When** a release is assembled,
   **Then** it cannot contain the Go API.
2. **Given** the switch release, **When** it is deployed, **Then** background work that
   the PHP build had not finished is completed or cleared before the Go build starts
   its own, and nothing runs twice.
3. **Given** the Go build has been serving and writing, **When** the PHP build is
   put back, **Then** people sign in again and everything written meanwhile is
   readable, including secrets and sign-in settings.

### Edge Cases

- A Go build meets a database whose schema is newer or older than it was built for:
  it refuses to start and says which.
- Someone starts both kinds of API, worker or scheduler against one database: the
  second refuses to start.
- Work queued by one build is still waiting when the other starts: the other never
  runs it; the switch procedure drains or clears it first.
- A value the PHP build encrypted after wrapping it in PHP serialization (two-step
  secrets and recovery codes among them): the Go build reads it, and writes it back
  in the form the PHP build can read.
- The framework or a ported package publishes a breaking release: nothing changes
  until someone upgrades the pinned version in a pull request of its own.
- A ported package is abandoned, or turns out to differ from the PHP package it
  replaces in what it stores: the port carries that part itself.
- The PHP API gains a feature while the port is under way: the progress check shows
  the gap, and the switch waits for it.
- A response the contract still marks as pending (its body is not yet described): the
  port matches the PHP response by a recorded example until the contract describes it.

## Requirements *(mandatory)*

### Functional Requirements

**Choosing the build**

- **FR-001**: A stack MUST be buildable with either the PHP API or the Go API from
  the same commit, by one documented choice; with no choice it MUST build the PHP API.
- **FR-002**: The choice MUST cover the API and all of its background work together
  (workers and scheduler). A stack MUST NOT mix the two; the one exception is
  preparing the schema, which stays with the PHP migrations until the switch (FR-014).
- **FR-003**: The Go API MUST serve at the address, paths and ports the PHP API
  uses, so the portal, admin app, runtime, adapter manager, monitoring and
  verification scripts need no change to use it.
- **FR-004**: A Go build MUST answer an operation it does not serve yet with one
  documented response that names the operation as not available in this build.
- **FR-005**: The stack MUST refuse to start a second API, worker or scheduler of the
  other kind against a database another kind is using.
- **FR-006**: Releases MUST contain the PHP API only until the switch is decided
  (FR-026), except on a deployment that runs the owner's approved trial for SC-007
  ([ADR-059](../../docs/adr/ADR-059-go-build-trial-on-a-deployment.md)).

**Same behaviour**

- **FR-007**: For every operation it serves, the Go API MUST conform to the public
  contract: paths, methods, parameters, status codes, response bodies,
  authentication, abilities and rate limits.
- **FR-008**: The Go API MUST serve the routes the runtime and adapter manager call
  under the same internal contracts and fixtures in `contracts/`.
- **FR-009**: Permissions MUST give the same answer on both builds for every
  operation, including organization scoping, grants, billing account limits, staff
  access and impersonation.
- **FR-010**: The public contract MUST remain generated from the PHP API until the
  switch. The Go API conforms to it and MUST NOT change it.
- **FR-011**: Every action that writes to the activity log, sends an email,
  notification or push, calls a payment or AI provider, or publishes to the runtime on
  the PHP build MUST do the same on the Go build, once.

**The same data**

- **FR-012**: The Go build MUST use a database the PHP build created without any
  conversion, and MUST read every value the PHP build stored, including encrypted
  secrets, password hashes, two-step secrets, recovery codes, passkeys, API tokens and
  agent and application authorizations.
- **FR-013**: Until the PHP application is retired, everything the Go build writes
  MUST be readable by the PHP build.
- **FR-014**: The database schema MUST have one owner at a time. Until the switch it
  is the PHP application's migrations; a Go build MUST NOT create, alter or drop
  anything in it.
- **FR-015**: The Go build MUST keep its own sessions, queued work, cache and
  migration records apart from the PHP build's, so neither reads or overwrites the
  other's.
- **FR-016**: A Go build MUST check the schema it finds against the schema it was
  built for and refuse to start on a mismatch.
- **FR-017**: Changing which build a stack runs MUST sign everyone out and lose
  nothing else.

**Measuring the port**

- **FR-018**: One check MUST report, for a running stack of either kind, the state of
  every contract operation and every other route the API serves (runtime, sign-in,
  authorization, payment and health routes among them): correct, wrong or not ported.
- **FR-019**: CI MUST run the Go build's own tests on PostgreSQL with TimescaleDB and
  MUST fail when an operation that was correct becomes wrong.
- **FR-020**: Each ported domain MUST bring tests equal in coverage to the PHP feature
  tests for that domain, including its permission and cross-organization cases.
- **FR-021**: The existing verification scripts and the portal and admin end-to-end
  suites MUST run against either build without edits.
- **FR-022**: The measurement in User Story 3 MUST be repeatable from the repository
  and MUST compare the Go build with the PHP build as released and with the PHP
  build as proposed in
  [ADR-038](../../docs/adr/ADR-038-octane-on-frankenphp.md).

**Dependencies**

- **FR-023**: The framework and every ported package MUST be pinned to an exact
  version; an upgrade is a pull request of its own.
- **FR-024**: A dependency that handles sign-in, tokens, authorization, encryption or
  payments MUST be reviewed before use, and the review recorded. Where no acceptable
  port exists, the port MUST carry that part itself.

**The switch**

- **FR-025**: The switch MUST wait for all of: every operation correct (FR-018); the
  verification scripts and both end-to-end suites passing on a Go build; the
  cross-organization leak test passing; a rehearsal of the switch and the way back on
  a copy of the pilot's database; and the soak in SC-007.
- **FR-026**: The switch MUST be the owner's decision, recorded by accepting the ADR
  and amending the constitution's stack line in the same pull request.
- **FR-027**: The switch procedure MUST complete or clear the PHP build's unfinished
  background work before the Go build starts its own, and MUST document the way
  back.
- **FR-028**: After the switch the schema's owner, the source the contract is
  generated from and the fate of the PHP application MUST each be decided explicitly.
  Until then the PHP application stays in the repository and buildable.

### Key Entities

- **API build**: which of the two applications a stack runs. A property of the stack,
  chosen when it is built, recorded where the stack can check it.
- **Operation state**: one row per contract operation or runtime route with its state
  on a given build: correct, wrong, not ported.
- **Carried-over data**: the list of stored values whose form matters across the two
  builds (encrypted columns, hashes, tokens, authorizations, sign-in settings), each
  with the check that proves it reads and writes both ways.
- **Dependency review**: for each pinned framework or package version, who maintains
  it, what it stores, and the outcome of its review.
- **Switch record**: the conditions in FR-025 with their evidence, and the decision.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: With no choice made, the stack and every existing check behave exactly as
  before this feature: zero changed results in CI.
- **SC-002**: The progress check accounts for 100% of contract operations (524 on
  2026-12-02) and 100% of the API's other routes on either build, with none
  unclassified.
- **SC-003**: On a Go build, no operation ever returns a result for something it has
  not ported: 0 operations reported as wrong at every merge to main.
- **SC-004**: The first slice is usable by a person in the portal on a Go build, and
  its measurement is published within the first three implementation pull requests.
- **SC-005**: The port continues past the first slice only if, on those reads, the
  Go build serves at least twice the requests per second of the PHP build as
  proposed in ADR-038, or the same load in less than half the memory, with no failed
  requests.
- **SC-006**: In the leak test, 0 of at least 10,000 requests for another
  organization's data are answered, on a Go build.
- **SC-007**: Before the switch, a Go build runs a stack with live devices for 7
  days with no more failed requests, missed scheduled runs or undelivered alerts than
  the PHP build over the 7 days before.
- **SC-008**: In the rehearsal, 100% of stored secrets, password hashes, two-step
  settings, passkeys, tokens and authorizations work after switching to the Go
  build, and 100% of those written on the Go build work after switching back.
- **SC-009**: Switching a stack either way takes no data conversion and no more than
  one sign-in per person.
- **SC-010**: Starting the other kind of API or worker against a database in use is
  refused every time it is tried.

## Assumptions

- **The whole API family switches together.** "The Go API" means the API, its six
  workers and its scheduler. A Go build that is not finished simply lacks what is
  not ported; no PHP worker fills the gap. Confirmed by the owner on 2026-12-02.
- **The PHP API keeps moving.** Feature work continues on the PHP API while the port
  is under way and is not required to land in both. The port catches up before the
  switch, and the progress check shows how far behind it is. Confirmed by the owner on
  2026-12-02.
- **The bar in SC-005 is the owner's** (confirmed 2026-12-02): twice the throughput
  of the Octane build, or half the memory.
- **Kept sign-ins end with sessions.** A browser that was remembered by one build is
  asked to sign in on the other.
- **The Go API owns nothing in the schema before the switch.** A Go build is given a
  database the PHP migrations prepared. Who owns migrations afterwards is decided at
  the switch (FR-028).
- **Community ports are candidates, not commitments.** Whether to use a ported
  package, wait for an official one or write the part in the port is settled per
  package in the plan, under FR-024.
- **The framework may not reach 1.0 before the port is ready.** The switch does not
  wait for 1.0 by itself; it waits for the conditions in FR-025 on a pinned version
  the review accepted.
- **Out of scope**: any change to what the API does; the portal and admin apps; the Go
  runtime and adapter runtimes; hosting on Laravel Cloud; dividing requests between
  the two APIs; sharing sessions; removing the PHP application.

## After the switch *(not part of this spec)*

Raised by the owner on 2026-12-03, once the API was planned in Go: bring the
ingestion services into the same codebase. It is recorded here so that it is not
lost; it is decided, if at all, by its own specification and ADR after the switch.

- **The idea**: one Go codebase and one image for the API, its workers, its scheduler
  and the runtime, each still started as its own process. The aims are code shared
  between them (the shapes in `contracts/` written once) and fewer images and
  containers to build and run.
- **Why not before the switch**: while the PHP API is the default, the runtime must
  stay a service either API can run against over the same internal contract.
  Folding it in earlier would break the way back to PHP and would change two things at
  once in the measurement of SC-005.
- **Separate processes either way**: ingestion must not share a restart or a crash
  with request handling. The division of duties in constitution principle I stays;
  only the packaging would change.
- **Not covered**: the per-tenant adapter runtimes, which are isolated per tenant on
  purpose.
- **Open question, hosting**: whether a managed Laravel host could run any of this.
  It depends on that host running Laravel Go applications and on what the runtime
  needs beside it (TimescaleDB, NATS JetStream, an MQTT broker reachable by devices
  over TLS, and the adapter containers). Nothing is assumed here.
