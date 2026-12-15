# Research: A Laravel Go Build of the API

Dated 2026-12-02. The framework and its ecosystem are days old; anything said about
them here is re-checked in the pull request that depends on it.

Sources: the documentation bundled with `go.laravel.com` v0.1.1, its source, two
spikes (throwaway Laravel Rust and Laravel Go applications run read-only against the
development database), and this repository.

## R1. Laravel Go, not Laravel Rust

- **Decision**: the port is written on Laravel Go (owner, 2026-12-02).
- **Rationale**: the two frameworks passed the same compatibility checks with the same
  results, so the choice rests on everything else:
  - the runtime is already Go 1.27 on pgx v5, which is what Laravel Go requires and
    uses, so the toolchain, CI steps and review habits exist; Rust would be a fourth
    language in the repository;
  - Laravel Go documents the `XSRF-TOKEN` cookie handshake the portal uses and a
    long-running scheduler command, both unanswered on Laravel Rust;
  - the permission, activity log and PDF packages have Go ports from their own
    maintainers, the permission one with team scopes (its Rust port is tested on
    SQLite only);
  - established Go libraries exist for the parts no port covers (R12), several
    published by the provider itself;
  - a cold build of the skeleton took 19 seconds against 1 minute 12 seconds.
- **Against**: Laravel says Laravel Rust is slightly faster at the top end. Neither
  was measured on this application. If the first slice misses the bar in SC-005, the
  measurement says so and the owner decides (Phase 3); the claim, the gate list and
  the progress check do not depend on the language.
- **Alternatives considered**: Laravel Rust (above); folding the API into the existing
  runtime service (it has no sessions, queue, mail or policies, and ADR-002 and
  ADR-003 keep the control plane and the data plane apart).

## R2. Where the application lives

- **Decision**: `apps/api-go`, created from the official application skeleton with the
  Inertia and React front end removed. Domains mirror `apps/api/app/Domain`. It keeps
  the skeleton's module name and is **not** added to the repository's `go.work`; every
  build, test and tool runs it with `GOWORK=off`.
- **Rationale**: the repository already has one folder per application, and matching
  domain names lets a reviewer compare the two. A workspace resolves one version of
  each dependency for all its modules, so listing the API there would change the
  versions the runtime builds and tests with locally (the spike found pgx v5.12
  against the runtime's v5.10). The spike also showed the framework will not build
  inside the workspace unless it is listed or the workspace is turned off.
- **No shared Go code**: the API and the runtime keep meeting through `contracts/`
  only. Sharing types between them is a later decision, not part of this feature.
- **Alternatives considered**: a separate repository (loses the shared contracts and
  the one-commit rule for either build); `services/` (that folder is the data plane).

## R3. Pinning

- **Decision**: `go.mod` names Go 1.27.3 (the runtime's version, in
  `tooling/versions.env`) and requires `go.laravel.com` at one exact version;
  `go.sum` is committed. CI fails when `go mod tidy` or `go mod verify` would change
  anything. An upgrade is its own pull request.
- **Rationale**: FR-023. The framework's upgrade notes say a patch release never needs
  application changes and a minor release before 1.0 may.
- **Measured**: a cold build of the skeleton took 19 seconds on a developer laptop and
  produced a 48 MB unstripped binary.

## R4. Choosing the build

- **Decision**: an environment variable, `IOT_API_BUILD` (`php` by default), read by
  `./taskw`, which adds a Compose overlay for `go`. The overlay overrides `build`,
  `command` and environment on the existing service names.
- **Rationale**: every other part of the stack addresses the API by service name and
  port, so replacing the service in place satisfies FR-003 with no change elsewhere.
  It is the same mechanism the stack already uses for the devices and adapters
  overlays.
- **Alternatives considered**: a Compose profile (profiles add services, they cannot
  replace one); a second set of service names behind a proxy (that is the
  both-at-once design the owner ruled out).

## R5. One application per database

- **Decision**: a single-row table, `api_build`, names the owner. Each application has
  an `api:claim` command and checks the row in every process.
- **Rationale**: FR-005 and SC-010 need a check that holds across containers and
  hosts. A row is visible to both applications and to an operator, and survives
  restarts.
- **Alternatives considered**: PostgreSQL advisory locks (held per connection; the PHP
  API does not keep one connection for its lifetime); Compose-level exclusion alone
  (does not protect a database reached from two hosts or two checkouts, which this
  project's worktrees make likely).

## R6. Schema ownership

- **Decision**: the PHP migrations stay the only thing that changes `public`. A PHP
  migration also creates an empty schema, `api_go`, for the Go application's
  housekeeping. The Go connection sets `search_path` to `api_go, public` (the
  framework's documented connection `Init` statements), so its own migrations create
  its sessions, jobs, cache, workflow and migration tables there and its unqualified
  table names resolve to them first.
- **Rationale**: the framework's default names for those tables (`sessions`, `jobs`,
  `cache`, `migrations`) are tables the PHP application already has, with different
  contents; the spikes confirmed the session format differs. A separate schema
  satisfies FR-014 and FR-015 without renaming anything in either application.
- **Alternatives considered**: renamed tables in `public` through the framework's
  `SESSION_TABLE`, `DB_CACHE_TABLE` and `DB_QUEUE_TABLE` settings (its migration
  records table has no such setting, and the PHP migrations would have to create
  tables in a format they do not own); a second database (transactions that touch a
  job and a domain row together would no longer be atomic).
- **Note**: the framework's `migrate:fresh` drops every table, view, function, type
  and sequence in the schemas on the search path, which here includes `public`. The Go
  database role has no rights to drop anything in `public`, and Phase 1 proves that
  with a test that runs the command and finds `public` untouched.

## R7. Schema check

- **Decision**: a pre-build step writes the newest PHP migration's name into a file
  the application embeds; the application compares it with the newest row of
  `public.migrations` at boot and refuses to start on a difference.
- **Rationale**: FR-016. Both builds come from one commit, so the names match exactly
  when the database was prepared from that commit. Go can only embed files inside the
  application's own folder, so the step copies what the build needs (this name and the
  contract hashes of R10) into `apps/api-go/internal/buildinfo/`, ignored by git. A
  build that skipped the step does not compile.
- **Alternatives considered**: hashing the live schema (slow at boot and sensitive to
  harmless differences such as TimescaleDB chunk tables); linker flags (silently empty
  when someone runs `go build` by hand).

## R8. Test database

- **Decision**: `tooling/api-go/prepare-test-db` creates a template database with the
  PHP migrations, the runtime's migrations and the permission seed, and exports its
  schema as the application's schema file (ignored by git). The framework builds a
  numbered copy of the test database for each test package from that file, and runs
  each test in a transaction it never commits.
- **Rationale**: the framework builds test databases from the application's own
  migrations or schema file, and this application has no migrations for `public`.
  Generating the schema at test time keeps PHP-only pull requests from having to
  regenerate a committed file.
- **To prove in Phase 2**: that the framework loads a schema exported from a
  TimescaleDB database (extension, hypertables) into its copies. The spikes were
  read-only and did not try it. **Fallback**: a small harness of our own that copies
  the template with `CREATE DATABASE ... TEMPLATE`, one numbered copy per test
  package.
- **Outcome (Phase 2, 2026-12-03)**: the fallback was built, and the schema-file route
  was not tried. A dump of a TimescaleDB database restores only between the
  extension's own pre-restore and post-restore calls, which the framework's loader has
  no place for; a template copy is a file copy and needs none of that. It takes about
  0.3 seconds per test package, hypertables included. Two things it needs: the
  template's TimescaleDB workers stopped and its connections disallowed (a database
  with a connection cannot be copied), and the role's search path set again in each
  copy (it is stored per database). The template carries a fingerprint of the
  migrations and seeders it was built from, so a stale one stops the tests.

## R9. What "correct" means

- **Decision**: an operation is *correct* when it is on the gate list with the current
  contract hash, its route matches the contract statically (path, method,
  authentication, abilities, rate limit), and at least one test for each documented
  success status passed with its response validated against the contract. It is
  *wrong* when it is on the list and any of those fails. Otherwise it is *not ported*.
- **Rationale**: the PHP feature tests run inside the PHP process, so they cannot be
  replayed against another server. The contract is OpenAPI 3.1, whose schemas are
  JSON Schema, so a JSON Schema validator checks responses directly; the PHP tests
  already do the same (`tests/Support/AssertsContracts.php`).
- **Limits**: contract validation proves shape. Behaviour is proved by the ported
  tests, the 23 verification scripts and the two end-to-end suites, which is why the
  switch needs all of them (FR-025).
- **Alternatives considered**: recording PHP responses and replaying them (needs both
  applications to start from identical data for every case; most PHP tests build
  their data inside a transaction).

## R10. A moving PHP API

- **Decision**: the gate list stores, per operation, the hash of its contract when it
  was ported. A build closes any operation whose hash no longer matches. The `api-go`
  CI job is path-filtered and also runs nightly on `main`.
- **Rationale**: the owner confirmed feature work lands in PHP only. Closing a changed
  operation automatically keeps SC-003 (nothing wrong is ever served) without asking a
  PHP author to touch the port, and the nightly report shows the growing gap.
- **Consequence**: tests for an operation are named for its `operationId`
  (`TestOp_<operationId>...`), so a closed operation's tests are skipped by name.
- **Alternatives considered**: running the job on every pull request (PHP changes
  would fail it); requiring both applications to change together (doubles the cost of
  every feature during an experiment).

## R11. Matching responses exactly

- **Decision**: one response layer owns timestamps, pagination, errors and rate-limit
  headers, written to match the PHP API's output.
- **Findings**: the framework's validation error body and wording match Laravel PHP's
  (`message` plus `errors` keyed by field, "The title field is required."), its
  paginator's JSON form has Laravel PHP's keys, and it sends `X-RateLimit-Limit`,
  `X-RateLimit-Remaining` and `Retry-After`. Its timestamps serialize as RFC 3339
  without the six fractional digits PHP emits, and in the spike a raw query returned
  times in the machine's zone, so the layer converts to UTC and formats them.
- **Rationale**: the spec treats any client-observable difference as a defect.
- **As built (pull request 2b)**: matching is by recorded example, not by reading the
  PHP code. `tooling/api-go/record-examples.php` sends the PHP application real
  requests on the template test database and keeps each answer; a Go test replays the
  request and compares status, headers, cookie names and body. The layer counts
  tries in PHP's fixed window, on the cache, so the rate-limit headers and the wait
  match to the second. A difference only the running portal showed: the framework answers `/api` to every origin
  with `*` where PHP names the allowed origin and allows cookies (the layer has its
  own rules, read from `CORS_ALLOWED_ORIGINS`).
- **Validation (checked 2026-12-07, after Part 10e)**: the port judges input with its
  own `support/rules`, the PHP rule strings and PHP's messages, not with the
  framework's `validation` package. Seven typical inputs sent through both PHP's
  validator and the framework's: the framework matched on missing fields, lengths,
  `in` and duplicate list items, and differed on four.
  - It binds `"true"` into a `bool`, where PHP's `boolean` refuses it.
  - It says "must be a list." where PHP says "must be an array.".
  - It stops at the field's type, so `123` against `string|uuid` gets one message
    where PHP gives two.
  - It has no `required_without_all`, `required_if` or `prohibits`; `rule.When`
    gives the generic "is required." message.

  Message overrides could fix the wording; the lenient binding and the stop after a
  type check cannot be overridden. The framework also binds into structs, which
  loses the key order and number forms of the free-form JSON the port stores as PHP
  does (automation graphs, mappings, adapter reports). So `support/rules` stays while
  the wire is PHP's, and moving to the framework's validation belongs after the
  switch, when answers may change.

## R12. Signing in, tokens and permissions

- **Sessions**: the framework's session sign-in, with sessions in `api_go`. The cookie
  encryption is the same scheme as PHP's (verified), so the cookie name can stay; an
  old cookie simply finds no session.
- **CSRF**: the framework sets an `XSRF-TOKEN` cookie on its `web` routes and accepts
  it back in `X-XSRF-TOKEN`, which is what the portal sends after
  `/sanctum/csrf-cookie`; the application serves that path. Proved with the portal in
  Phase 2: sign-in, a reload and sign-out on a Go build of the development stack.
- **A session only for our own pages**: as Sanctum does, a request to `/api` gets the
  session stack only when its `Referer` or `Origin` names a host in
  `SANCTUM_STATEFUL_DOMAINS` (`apps/api-go/support/stateful`). The framework's CSRF
  check passes a request the browser marks `Sec-Fetch-Site: same-origin` without a
  token; the portal is on another origin, so its requests carry the token.
- **Two-step from the first day**: until Phase 4 ports two-step sign-in, a person who
  has it enabled is refused on a Go build with the not-available response. A Go build
  never lets someone in on a password alone when PHP would ask for more.
- **API tokens**: a request guard over `personal_access_tokens` (the framework's
  documented pattern): `id|secret`, SHA-256, abilities, expiry, last-used time.
  Verified in the spike that the hash matches.
- **Permissions**: the permission and role tables are read with plain queries, scoped
  by `organization_id`, with the PHP class name in `model_type` (verified; the
  framework lets a model declare the name it is stored under). The permission names
  are Go constants; a test compares them with the seeded `permissions` table. The
  maintainers' Go port of the permission package has team scopes and reads grants
  from the database on each check; it is one day old and is reviewed under R13 in
  Phase 3 before anything depends on it.
- **Two-step secrets and recovery codes** are encrypted after PHP serialization; the
  PHP-forms codec reads and writes that form.
- **Passkeys, the OAuth server, MCP**: decided in their phases under R13. Each must
  accept what PHP already issued (credentials, clients, access and refresh tokens).

## R13. Third-party modules

- **Decision**: a module is adopted in the pull request that needs it, pinned exactly,
  with a row in `apps/api-go/DEPENDENCIES.md`: maintainer, what it stores or signs,
  who reviewed it and the outcome. `govulncheck` runs in CI. A module touching
  sign-in, tokens, authorization, encryption or payments needs its source read for the
  paths we use.
- **State on 2026-12-02**: ports from the packages' own maintainers exist for
  permissions, the activity log, PDF generation and webhooks (all v0.1.0, one day
  old). No Laravel Go port was found for API tokens, the OAuth server, two-step
  sign-in, billing, AI, MCP or web push.
- **Default**: prefer an established Go library plus our own thin layer over a
  days-old port, until the port has a release history. Candidates to review in their
  phases: the payment provider's own Go library for billing; the AI providers' own Go
  libraries for the assistant; the MCP project's Go library; and the widely used Go
  libraries for one-time codes, WebAuthn, signed tokens and web push.
- **AI providers, reviewed in Part 12i**: the admin page's connection test sends its
  one request with net/http, because it must send what Laravel AI sends, byte for
  byte, for the recorded examples to check it. The assistant's streamed runs (tools,
  approvals, attachments) are where the providers' own libraries could earn their
  place; that is decided with them. Laravel Converse (a first-party package that puts
  a Laravel AI agent in Slack, Teams, Telegram and a web chat) is PHP only and is not
  adopted; a chat-platform bot for the Go build would start from the framework's Slack
  package.

## R14. Mail

- **Finding**: the framework ships Resend, SES, log and failover mailers and no SMTP
  mailer; it documents writing a transport. The development stack sends through SMTP
  to Mailpit.
- **Decision**: Phase 4 adds an SMTP transport against that interface, on Go's
  standard library. Templates are ported and compared with HTML and text fixtures
  exported from the PHP application.

## R15. Workers and the scheduler

- **Decision**: the same eight services, each running the Go equivalent: four queue
  workers (`default`, `alerts`, `assistant`, `device-adapters`), the two long-running
  commands (`automation:work`, `integrations:webhooks-work`), the scheduler and the
  API. The scheduler service runs the framework's `schedule:work`, as the PHP one
  runs `php artisan schedule:work` today.
- **To check in Phase 13**: the framework describes `schedule:work` for development
  and a once-a-minute `schedule:run` for servers; the phase confirms `schedule:work`
  is sound as a service or wraps `schedule:run` in a loop. The once-a-minute override
  release that waits inside its minute is ported as written.

## R16. Measurement

- **Decision**: `tooling/measure-api.mjs` runs the four first-slice reads with 16
  clients against three targets on one machine with the same CPU cap and database:
  the PHP release image (php-fpm), a bench-only Octane image, and the Go release
  image. It records requests per second, median and 99th-percentile times, memory and
  failures into `measurements.md`.
- **Rationale**: SC-005 is stated against Octane, and ADR-038's bench setup was never
  committed. The Octane image is built for the measurement only and changes nothing
  in `composer.json`.
- **Context**: the vendor says Laravel Go is about ten times faster than Laravel PHP
  and slightly behind Laravel Rust, without giving a method. ADR-038 measured this
  application at about 175 requests a second on php-fpm and 630 on Octane for the
  latest-measurement read.

## R17. Invoices as PDF

- **Finding**: the PHP application renders invoices with dompdf from HTML. The
  maintainers of a PDF package published a Go port on 2026-12-02 that renders HTML
  through Chrome, WeasyPrint or a rendering service; its dompdf driver still needs
  PHP.
- **Requirement**: the same content and a layout the owner approves, not identical
  bytes.
- **Decision** (T079, 2026-12-14): typeset in Go with `codeberg.org/go-pdf/fpdf`, a
  pure Go PDF writer, behind a small package of our own (`apps/api-go/support/pdf`)
  that knows paragraphs, two columns and tables. It embeds DejaVu Sans, the fonts
  dompdf uses, and measures as dompdf does (line height, cell padding, column widths by
  content), so the page looks the same.
- **Rationale**: one template with two tables does not need an HTML engine. Nothing is
  added to the image (Chrome, or Python and Pango for WeasyPrint), there is
  no process to start or sandbox, and a document takes about 10 ms. The cost is that
  the layout lives in Go code: a change to PHP's `billing/invoice` view is made in
  `domain/billing/invoicepdf.go` by hand.
- **Alternatives**: the HTML port with Chrome, WeasyPrint or a service (above);
  `signintech/gopdf`, also pure Go, which would have done as well.
- **Proof**: the recorder keeps PHP's PDFs of seven documents (every part shown, nearly
  empty, a draft, several pages, escaped and non-Latin text, two credit notes), and the
  tests compare the text poppler reads from both. One difference on purpose: a table's
  heading stays with its first row, where dompdf can leave it alone at a page's end.
