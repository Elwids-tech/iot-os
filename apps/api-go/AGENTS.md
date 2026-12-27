# The Go API

The platform's control-plane API and its workers, built on Laravel Go
([ADR-065](../../docs/adr/ADR-065-php-retired.md)). It was ported from a PHP application
in 2026-12 ([spec 041](../../specs/041-laravel-go-api/spec.md)), so comments often name the
PHP class a rule came from; that code is in the repository's history, up to `278feade`.
Read the root [AGENTS.md](../../AGENTS.md) first.

## Layout

- `main.go` boots the application and makes the build check before anything runs
- `bootstrap/app.go` the application's options: routes, middleware, ticks, schedule
- `routes/` routes: `api.go` is the table of the contract's operations with who must be signed in and which rate limit applies; `commands/` console commands and the schedule
- `domain/<name>` what the application does, one package for each domain: `devices`, `adapters`, `assistant`, `billing` and so on
- `support/api` the response layer: timestamps, error bodies, validation messages, cache headers, rate limits, cross-origin rules
- `support/stateful` a session only for requests from the application's own pages; `support/settings` the deployment's settings; `support/platformsettings` the platform's features in effect, saved in the admin app or else the server's, and the only reader of `settings.Server`; `support/php` PHP's forms of stored values (class names, JSON, serialized data)
- `support/outbox` queues a job in the caller's transaction, so a change cannot stand without it
- `support/input` a request's fields as Laravel's middleware leaves them, and a refusal carried out of a transaction
- `support/pdf` typesets invoices and credit notes; their text is compared with a recorded one (`tests.SamePDF`, `API_GO_KEEP_PDFS=<folder>` keeps both to look at)
- `support/build` the database's owner: the claim of one the PHP application left, the process guard, the schema check
- `support/conformance` the gate that answers an operation missing from the list below
- `conformance/ported.json` what the API serves, each with its contract hash
- `database/platform` the platform's schema, `public`: `baseline.sql` and the migrations since, run by `platform:migrate`
- `resources/help` the in-product help guides
- `database/migrations` housekeeping tables only (sessions, cache, queue), in schema `api_go`
- `internal/buildinfo` what the pre-build step embeds: the schema, the contract's operations and the routes outside it, with their hashes
- `tests/` the harness, the contract check and the recorded answers (`examples.go`), `tests/feature` in-process tests, `tests/process` tests of the built binary, `tests/template` and `tests/cmd/prepare-test-db` the template database
- `storage/conformance` what the tests recorded and the report (ignored by git)

## Commands

Run from `apps/api-go`. The module is outside the repository's `go.work`, so every
`go` command needs `GOWORK=off`.

```sh
export API_GO_TEST_DATABASE_URL='postgres://<superuser>@127.0.0.1:<port>/postgres?sslmode=disable'
../../tooling/api-go/prepare-test-db        # first, and after a new migration or changed answer
GOWORK=off go vet ./...
GOWORK=off go test -count=1 ./...
node ../../tooling/api-conformance.mjs --report
```

The tests need a throwaway PostgreSQL server with TimescaleDB and a superuser on it,
never the development stack's. `prepare-test-db` runs the pre-build step and builds
the template database `api_go_template` there in seconds: the
recorded answers with their schema and permissions, frozen in
`tests/template/frozen.sql.gz`, then the platform's migrations since, the changes to the
answers in [`tests/template/changes`](tests/template/changes/README.md), the runtime's
migrations and this application's role. Each test package copies the template, and each
test runs in a transaction that is rolled back; `tests.NewCommitted` gives a test a copy
of its own without that transaction, to see one request wait for another. A template
built from other sources than the checkout has stops the tests with the command to run.

The application's clock stands at the moment the answers were recorded
(`tests.RecordedAt`), so read the time with `date.Now(ctx)`, not `time.Now()`, wherever
it is stored or compared, and with `client.Now()` in a test.

`API_GO_TEST_PART=<name>` gives a run a database and a record of its own, so parts of the
feature tests (`-run`) can run at the same time; CI does so.

The development stack runs it ([local setup](../../docs/dev/local-setup.md)).

## Adding or changing an operation

1. Describe it whole in `contracts/openapi/openapi.json`, then run
   `node ../../tooling/contracts/check-openapi.mjs --write`
   ([the contract's rules](../../contracts/README.md#the-openapi-contract)).
2. Write the handler in its domain, add the route to the table in `routes/api.go`, and
   write tests that receive every status the contract documents. Name each for the
   operation: `Test_v1_me_...` for `v1.me` (every run of other characters becomes `_`).
   The test client validates every response against the contract; `tests.New` wires it in.
3. Add the operation to `conformance/ported.json` with the hash that
   `node ../../tooling/api-conformance.mjs --hash <id>` prints. A route outside the
   contract goes in by its id in `contracts/openapi/unlisted-routes.json`. A changed
   contract changes the hash: refresh it with the change to the code.
4. Where a test replays a recorded answer (`tests.NewBrowser(...).Replay(name)`) that is
   now meant to differ, change the answer in `tests/template/changes`.
5. Run the tests, then `node ../../tooling/api-conformance.mjs --report`: every operation
   must be `correct`, and the report says why one is not.

A new agent tool goes in `contracts/agents/tools.json` or `go-tools.json`, copied to
`domain/agents` and named in `toolOrder`. A tool of the portal's assistant (`toolsFor`)
reaches agents by itself: run `UPDATE_CONTRACTS=1 go test ./domain/assistant -run Contract`,
or give the reason it must not in `notOutside` (`domain/assistant/outsidetools.go`).

## Changing the schema

Add a migration to `All` in `database/platform/platform.go`, named with a timestamp later
than the last one. It runs as the owner role, before the application starts, on databases
that hold customers' data: never edit one that was released. This application's own role
cannot change `public` or `device_runtime`; the runtime owns `device_runtime`.
Housekeeping tables of the framework live in `api_go`, in `database/migrations`.

## Rules

- Name the schema in SQL that must hit a platform table (`public.jobs`): `api_go` has
  `jobs`, `sessions` and `cache` too, and the search path puts it first.
- A request from a page uses `tests.NewBrowser`, never the bare test client: the bare
  client passes the CSRF check as a same-origin page and sends no `Origin`.
- A new module gets a row in [DEPENDENCIES.md](DEPENDENCIES.md) in the same pull
  request, pinned exactly.
- Never commit `internal/buildinfo/buildinfo.json`: a build that skipped the
  pre-build step must not compile.
