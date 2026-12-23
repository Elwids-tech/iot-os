# ADR-057: The API May Be Built From a Laravel Go Application, One Build at a Time

**Status:** Accepted on 2026-12-22 and completed by [ADR-065](ADR-065-php-retired.md): PHP is removed
**Date:** 2026-12-02
**Relates to:** [ADR-002](ADR-002-laravel-control-plane.md),
[ADR-003](ADR-003-go-data-plane.md),
[ADR-016](ADR-016-public-api-contract.md),
[ADR-038](ADR-038-octane-on-frankenphp.md). Accepting this ADR amends ADR-002 and
ADR-016 and supersedes ADR-038; while it is Proposed they stand unchanged. ADR-003 is
not changed by it.

## Context

ADR-002 made a Laravel application the control plane, for its ecosystem and speed of
development, and the constitution's stack line names it: Laravel 13 on PHP 8.4. On
2026-12-01 Laravel published the first beta of Laravel Rust and on 2026-12-02 the
first beta of Laravel Go: frameworks with Laravel's shape in each language. Ports of
the packages this application depends on began to appear the same week. All of it is
at 0.1; both frameworks' documentation allows breaking changes before 1.0.

The owner wants to port the API to one of them as an experiment and, if it holds up,
switch to it completely ([spec 041](../../specs/041-laravel-go-api/spec.md)). Spikes
on 2026-12-02 showed that an application on either framework can use the PHP
application's database and key: encrypted columns and password hashes read both ways,
organization-scoped roles, token hashes and telemetry queries work. Session contents
do not carry over, and each framework's default table names for sessions, jobs, cache
and migration records collide with the PHP application's.

ADR-038 (Proposed) answers part of the same question from the other side: serving the
PHP application from Octane on FrankenPHP raised the most-polled reads from about 175
to about 630 requests a second in a local benchmark, for a small change. The port is
a far larger piece of work and has to beat that, not php-fpm.

## Decision

1. **A second application may implement the API, on Laravel Go.** It lives in the
   repository beside the PHP application and implements the same public contract,
   integration API and internal contracts. It is a separate module from the runtime
   and shares no code with it.
2. **A stack runs one of them.** A stack is built with the PHP API or the Go API, with
   all of that API's workers and its scheduler. Requests are never divided between the
   two, and neither runs beside the other. The stack refuses to start the second kind
   against a database the first is using.
3. **PHP is the default and the only one released** until this ADR is accepted.
4. **The contract and the schema keep one owner.** Until acceptance the public
   contract is generated from the PHP application (ADR-016) and the schema is changed
   only by its migrations. The Go application conforms to both and changes neither.
5. **One database, one key, separate housekeeping.** The Go application reads and
   writes the PHP application's tables in forms the PHP application can read. It keeps
   its sessions, queued work, cache and migration records in tables of its own.
   Sessions are not shared: changing the build signs people out.
6. **Dependencies are pinned and reviewed.** The framework and each module are pinned
   to an exact version. Anything that handles sign-in, tokens, authorization,
   encryption or payments is reviewed before use; where no acceptable port exists the
   application carries that part itself.
7. **The switch is acceptance of this ADR.** It waits for the conditions in spec 041
   (every operation correct, verification and end-to-end suites passing on a Go
   build, the leak test, a rehearsed switch and return, a soak) and is the owner's
   decision. The accepting pull request amends the constitution's stack line, moves
   contract generation and schema ownership to the Go application or says where they
   go, and marks ADR-038 superseded.

## Consequences

- Nothing changes for a default build or a release while this ADR is Proposed.
- Two implementations of one contract exist for the length of the experiment. Feature
  work lands in the PHP application; the Go application catches up, and a progress
  check shows how far behind it is.
- Constitution principle I divides duties, not languages, and is unaffected: a Laravel
  application still owns intent and the runtime still executes. Principle IV carries
  the weight twice: the contract and its fixtures, not shared code, keep the two API
  applications the same, and keep the API and the runtime apart although both are now
  Go.
- Constitution principle III has to be proved again in the Go application; the
  cross-organization leak test from ADR-038 is the check.
- The repository gains no new language. It does take on a pre-1.0 framework and
  modules at 0.1 that are days old. Pinning and review limit the risk; they do not
  remove it.
- The way back stays open until the PHP application is retired, at the cost of the Go
  application writing some values in the PHP application's form.
- If the first measured slice does not beat ADR-038's figures by the margin spec 041
  sets, the experiment stops there and ADR-038 remains the way to make the API faster.

## Alternatives considered

- **Laravel Rust.** Where the request began, and it passed the same spike with the
  same results. Laravel says it is slightly faster at the top end; neither was
  measured on this application. Go was chosen because the runtime already uses the
  same Go version and PostgreSQL driver, Laravel Go documents the portal's sign-in
  handshake and a long-running scheduler, the permission, activity log and PDF
  packages have Go ports from their own maintainers, and Rust would be a fourth
  language to build and operate.
- **Octane on FrankenPHP only (ADR-038).** Most of the gain on the most-polled reads
  for a fraction of the work. It stays the fallback, and the comparison the port is
  measured against.
- **Both APIs serving at once, moved over route by route.** Lower risk per step, but
  it needs shared sessions and a router that knows which operations have moved. The
  owner chose a complete switch instead.
- **Moving hot reads into the runtime.** Rejected by constitution principle I: the
  runtime does not serve end users or applications.
