# ADR-060: New Work Lands in the Go Build Only

**Status:** Superseded by [ADR-065](ADR-065-php-retired.md): there is one build
**Date:** 2026-12-18
**Amends:** [ADR-057](ADR-057-laravel-go-api-build.md) (where feature work lands while
both builds exist)

## Context

ADR-057 lets the API be built from a Laravel Go application, one build at a time. Its
consequences say that feature work lands in the PHP application and the Go application
catches up. By December the Go build serves every operation of the contract, and a
deployment has run it since 2026-12-16 under the trial of ADR-059.

Building each new feature twice, or in PHP and then porting it, means doing the work
twice for an application the owner means to replace. On 2026-12-11 the owner asked for
new work to be built in Go. On 2026-12-18, while planning dashboard drafting for agents
(spec 004, User Story 5), the owner decided that from now on work goes into Go only.

Two parts of the repository still assume that PHP leads:

- `php artisan contract:export` builds `contracts/openapi/openapi.json` from the PHP
  routes. A supplement may describe an existing route, but it cannot add an operation.
  The PHP gates also expect every operation to have a PHP route (G2) and a PHP test
  (G4).
- `php artisan agents:tools --export` builds `contracts/agents/tools.json`, the agent
  tool catalogue, from the PHP tool classes, and the Go build embeds that file.

## Decision

- **New features and new operations are built in `apps/api-go` only.** The PHP
  application takes only the fixes a deployment that runs it needs.
- **PHP still owns the schema.** The Go build's database role cannot change `public`
  (spec 041 FR-013), so a new table or column is still a PHP migration. It is added
  without PHP models or routes. Who owns the schema after the switch is decided then
  (spec 041 FR-028).
- **Operations only the Go build serves go in the contract whole.** A supplement lists
  them under `go_operations`, keyed like `operations`, each with its `operationId`,
  `tags`, parameters, request body, responses, `security` and `x-audience`.
  - The export adds them marked `x-build: go`.
  - A key the PHP application already serves fails the export.
  - The PHP gates leave these operations out: G2 asks no PHP route for them, and G4
    asks no PHP test.
  - The Go build opens them through `conformance/ported.json` like any other
    operation, and its tests prove them against the contract. There are no recorded PHP
    answers to replay.
- **Agent tools only the Go build runs go in `contracts/agents/go-tools.json`.** It is
  written by hand in the shape of `tools.json`, and the Go build lists both files. The
  PHP catalogue check is unchanged.
- **A deployment that runs PHP does not have these features.** Its portal meets the
  usual not-found answer for their routes. The switch record lists the Go-only features
  so that going back to PHP is a known loss.

## Consequences

- Each feature is built once, in the application that is meant to stay.
- The contract still comes from one export, and every operation in it, Go-only or not,
  is checked against what a build answers.
- Releases still build PHP by default until the switch (ADR-057, ADR-059). Until then,
  only a deployment that runs the Go build has the new features.
- Going back to PHP costs the Go-only features. The way back of ADR-057 stays open for
  everything else.
- The constitution's stack line still names PHP. It changes with the switch, as spec
  041 FR-026 says; principle I divides duties between Laravel and the runtime, not
  languages, so it holds for both builds.
- Follow-up: when the switch is accepted, the contract export and the tool catalogue
  move to the Go application, and `go_operations` and `go-tools.json` fold into the
  ordinary files.

## Alternatives considered

- **Both builds for every feature.** PHP defines the wire and Go replays it. This keeps
  the way back complete, but it builds everything twice for an application that is to
  be replaced.
- **PHP first, Go later.** This was the rule until now. It leaves new features
  unavailable on a deployment that runs Go until they are ported.
- **Generate the contract from the Go routes now.** That is the eventual home, but it
  is a large change to make before the switch is decided, and it would break the PHP
  build's gates while PHP is still the default.
