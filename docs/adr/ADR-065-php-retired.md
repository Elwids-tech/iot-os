# ADR-065: The API Is the Laravel Go Application; the PHP Application Is Removed

**Status:** Accepted
**Date:** 2026-12-22
**Amends:** [ADR-002](ADR-002-laravel-control-plane.md) (what Laravel runs on),
[ADR-015](ADR-015-internal-contract-validation.md) (the control plane's validator),
[ADR-016](ADR-016-public-api-contract.md) (where the contract comes from),
[ADR-057](ADR-057-laravel-go-api-build.md) (which it completes) and the
[constitution](../../.specify/memory/constitution.md)'s stack line
**Supersedes:** [ADR-038](ADR-038-octane-on-frankenphp.md),
[ADR-059](ADR-059-go-build-trial-on-a-deployment.md) and
[ADR-060](ADR-060-new-work-in-the-go-build.md)

## Context

The API existed twice from 2026-12-02: a Laravel application in PHP, the default and the
only one released, and a port to Laravel Go
([spec 041](../../specs/041-laravel-go-api/spec.md)). By 2026-12-15 the port served every
operation, had passed the verification scripts, the end-to-end suites and the leak test,
and the switch and the way back had been rehearsed on a copy of a deployment's database.
One deployment has run it since 2026-12-16.

Keeping both cost more each week. New features were already built in Go only (ADR-060),
yet every change still passed two test suites, the schema and the contract could change
only through PHP, and each release built an application nobody meant to keep.

ADR-057 left the switch to the owner, after five conditions. Four were met. The fifth,
seven days on a deployment compared with its seven days before (SC-007), had run for six
days and **its comparison had not been made** when, on 2026-12-22, the owner decided to
remove PHP. The [switch record](../../specs/041-laravel-go-api/switch-record.md) says so.

## Decision

1. **`apps/api-go` is the API.** `apps/api` and everything that built, tested or released
   it is removed. The folder keeps its name for now.
2. **It owns the schema.** `apps/api-go/database/platform` holds the schema as the PHP
   migrations left it (`baseline.sql`) and the migrations made since. `platform:migrate`
   applies them as the role that owns the database, before the application starts. The
   application's own role still cannot change `public`. An existing database is
   recognised by the last PHP migration and keeps every row.
3. **The contract is written by hand.** `contracts/openapi/openapi.json` and the agent
   tool files are edited in the change that alters them, no longer exported from code.
   `tooling/contracts/check-openapi.mjs` holds the document to its rules, and to the base
   branch; the API's tests hold every answer to the document; and
   `tooling/api-conformance.mjs` fails unless each operation was seen to succeed and to
   refuse.
4. **The answers PHP gave stay as test data.** The Go suite replays recorded requests
   against them. Nothing can record them again: a deliberate change edits one through
   `apps/api-go/tests/template/changes`, and new behaviour gets an ordinary test.
5. **A release has one API image.** The release manifest is format 2. The tools refuse an
   older release and name the way to manage it: that release's own folder.
6. **A database PHP left is handed over once.** `api:claim` waits for PHP's processes to
   stop, refuses while they left unfinished work, and signs everyone out. On a
   development stack `./taskw` does it.
7. **The way back is an older release**, on the database as it is while no later
   migration has been applied, and otherwise with the backup taken before the upgrade.
   There is no build to switch to.

## Consequences

- One application, one test suite and one image; pull requests no longer wait for PHP.
- The control plane stays Laravel: the division of duties in ADR-002 and constitution
  principle I is unchanged. What changes is the language, and both sides are now Go. They
  share contracts, not code (principle IV).
- The API depends on a framework and modules that are pre-1.0. Versions are pinned, and
  each upgrade is its own pull request (spec 041 FR-023).
- Behaviour that only PHP's tests described was audited before the removal. Tests were
  written for what was missing, and the faults they found in the Go application were
  fixed in the same change.
- **Dropped with PHP, because nothing used it:** the in-process hierarchy batch
  operations, the 100,000-entity seeder, the SMS allowance's reservation rules (no SMS is
  sent yet, spec 011), and the scripts that compared or measured the two builds.
- **Known differences.** Dates written as words (`tomorrow`) or as a bare number are
  refused with 422 where PHP guessed. A password's hash is not renewed at sign-in when
  the cost setting changes.
- The soak's comparison can still be made from the deployment's logs. A regression it
  shows is fixed in Go, or by returning to the previous release.
- Code and tests still name PHP where they explain a stored value's form or a recorded
  answer. The names `iot_api_go` and `api_go` for the database role and schema stay:
  renaming them would touch every deployment for no gain.

## Alternatives considered

- **Wait for the soak's comparison.** Safer by a day or two, and the reason for the
  condition. The owner chose not to wait. The deployment stays on the release it runs
  until the owner ships the next one.
- **Keep PHP in the repository unbuilt.** It would drift at once and could not be
  released without its suite. The last commit that has it is
  [`278feade`](https://github.com/Elwids-tech/iot-os/tree/278feade).
- **Generate the contract from the Go routes.** The routes do not carry request and
  response shapes; the document, checked against real answers, says more.
