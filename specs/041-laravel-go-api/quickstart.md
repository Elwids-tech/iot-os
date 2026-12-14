# Quickstart: Checking the Go Build

How to prove each part of the feature works. Shapes are in
[contracts/](contracts/) and [data-model.md](data-model.md); this guide only says what
to run and what to expect. Commands follow the repository's habit of prefixing with
`rtk`.

## Prerequisites

- The development stack set up as in `docs/dev/local-setup.md`.
- Go 1.27.3, the version the runtime already needs, for running the Go tests outside
  Docker.
- Hold the stack rebuild lock before any rebuild.

## 1. The default build is unchanged (US1, SC-001)

```bash
rtk ./taskw devices:up
```

Expect the PHP API, as today. `GET /health/build` answers `"implementation": "php"`,
and `./taskw lint`, `./taskw test` and `./taskw devices:test` pass as before.

## 2. The Go build (US1)

```bash
IOT_API_BUILD=go rtk ./taskw devices:up
```

Expect:

- `api:claim` runs and reports the previous owner as `php`.
- `GET /health/build` answers `"implementation": "go"`, `"owner": "go"`.
- No container is running `php artisan` except the one-shot `api-migrate`, which has
  exited.
- An unported operation answers 501 with `"code": "not_available_in_this_build"`.
- The portal shows its sign-in page; after Phase 2 a person can sign in and see their
  own account.

## 3. Never both (SC-010)

With the Go build running, start a PHP worker against the same database by hand.
Expect it to exit with the "claimed by go" line. Repeat the other way round.

## 4. Back to PHP (US1, FR-017)

```bash
rtk ./taskw devices:up
```

Expect the claim to refuse while the Go build has queued work, and to succeed once
it is drained or cleared. People sign in again; data is unchanged.

## 5. The progress check (US2)

```bash
rtk node tooling/api-conformance.mjs --report
rtk node tooling/api-conformance.mjs --stack http://127.0.0.1:8001
```

Expect every operation in exactly one state, no `wrong`, and the stack's answer to
agree with the report. On a PHP build the second command reports everything open.

## 6. The Go tests

```bash
rtk tooling/api-go/prepare-test-db
cd apps/api-go && GOWORK=off rtk go test ./...
```

Expect the tests to run against a schema built by the PHP and runtime migrations, and
`storage/conformance/` to hold one record per response.

## 7. The first slice and its measurement (US3, SC-005, SC-006)

On a Go build: sign in to the portal, open the device list, a device and a
dashboard for an organization with data. Then:

```bash
rtk node tooling/measure-api.mjs --targets php,octane,go
rtk node tooling/verify-api-isolation.mjs --requests 10000
```

Expect `measurements.md` to gain a dated table with a line stating whether SC-005 is
met, and the isolation check to report 0 answered of at least 10,000. Until the Go
build lists dashboards, run the isolation check on the PHP build first with
`--save targets.json` and pass `--targets targets.json` on the Go build.

## 8. The whole product (US4)

On a Go build of a copy of a database with history, run every
`tooling/verify-*` script, `./taskw devices:test`, and the portal and admin end-to-end
suites. Expect all to pass unedited.

## 9. The rehearsal (US5, SC-008, SC-009)

On a copy of the pilot's database: claim for Go, run the carried-over data checks
(`node tooling/verify-api-carry-over.mjs` before and after each claim, `--finish` on
the last run), use the product, claim back for PHP, run the checks again. Expect every check to pass
both times and the only thing lost to be sessions.
