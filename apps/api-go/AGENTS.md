# The Go API

The Laravel Go build of the control-plane API: an experiment that can become the
switch ([spec 041](../../specs/041-laravel-go-api/spec.md),
[ADR-057](../../docs/adr/ADR-057-laravel-go-api-build.md)). The PHP application in
`apps/api` is the default and the source of truth for behaviour; this application
catches up with it one operation at a time. Read the root [AGENTS.md](../../AGENTS.md)
first.

## Layout

- `main.go` boots the application and makes the build check before anything runs
- `bootstrap/app.go` the application's options: routes, middleware, ticks, schedule
- `routes/` routes; `commands/` console commands and the schedule
- `support/build` one build at a time: the claim, the process guard, the schema check
- `support/conformance` the gate that answers what is not ported
- `conformance/ported.json` the gate list: what this build serves, each with its contract hash
- `database/migrations` housekeeping tables only (sessions, cache, queue), in schema `api_go`
- `internal/buildinfo` what the pre-build step embeds: the schema, the contract's operations and the routes outside it, with their hashes
- `tests/` the harness and the contract check, `tests/feature` in-process tests, `tests/process` tests of the built binary, `tests/template` and `tests/cmd/prepare-test-db` the template database
- `storage/conformance` what the tests recorded and the report (ignored by git)

## Commands

Run from `apps/api-go`. The module is outside the repository's `go.work`, so every
`go` command needs `GOWORK=off`.

```sh
export API_GO_TEST_DATABASE_URL='postgres://<superuser>@127.0.0.1:<port>/postgres?sslmode=disable'
../../tooling/api-go/prepare-test-db        # first, and after a new PHP migration or seeder
GOWORK=off go vet ./...
GOWORK=off go test -count=1 ./...
node ../../tooling/api-conformance.mjs --report
```

The tests need a throwaway PostgreSQL server with TimescaleDB and a superuser on it,
never the development stack's. `prepare-test-db` runs the pre-build step and builds
the template database `api_go_template` there: the PHP migrations, the permission
seeders, the runtime's migrations and this application's role (it needs PHP with
`apps/api`'s dependencies installed). Each test package copies the template, and each
test runs in a transaction that is rolled back. A template built from other
migrations than the checkout has stops the tests with the command to run.

Run it in the stack with `IOT_API_BUILD=go ./taskw devices:up`
([local setup](../../docs/dev/local-setup.md#choose-a-build-of-the-api)).

## Porting an operation

1. Write the handler and its tests. Name each test for the operation:
   `Test_v1_me_...` for `v1.me` (every run of other characters becomes `_`), so the
   tests of an operation that fell behind can be skipped by name.
2. Every response a test receives for an open operation is validated against
   `contracts/openapi/openapi.json` by the test client, and a violation fails the test.
   Nothing to call: `tests.New` wires it in.
3. Add the operation to `conformance/ported.json` with the hash that
   `node ../../tooling/api-conformance.mjs --hash <id>` prints and the pull request's
   number. A route outside the contract goes in by its id in
   `contracts/openapi/unlisted-routes.json`.
4. Run the tests, then `node ../../tooling/api-conformance.mjs --report`: the
   operation must be `correct`. `wrong` fails CI, and the report says why.

When the PHP application changes an operation's contract, its hash changes and the
next Go build closes it (`behind`) until someone ports the change and refreshes the
hash.

## Rules

- PHP owns the schema. This application never creates, alters or drops anything in
  `public` or `device_runtime`; its role cannot. Its own tables live in `api_go`.
- Name the schema in SQL that must hit a PHP table (`public.jobs`): both
  applications have `jobs`, `sessions` and `cache`, and the search path puts
  `api_go` first.
- An operation opens only through the gate list, with the tests that prove it
  matches the contract. Everything else answers `not_available_in_this_build`.
- Names shared with the PHP application (the refusal line, heartbeat names, claim
  outcomes) change in both or in neither: `apps/api/app/Support/Build`.
- A new module gets a row in [DEPENDENCIES.md](DEPENDENCIES.md) in the same pull
  request, pinned exactly.
- Never commit `internal/buildinfo/buildinfo.json`: a build that skipped the
  pre-build step must not compile.
