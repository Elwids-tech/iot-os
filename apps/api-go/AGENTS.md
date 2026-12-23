# The Go API

The Laravel Go build of the control-plane API: an experiment that can become the
switch ([spec 041](../../specs/041-laravel-go-api/spec.md),
[ADR-057](../../docs/adr/ADR-057-laravel-go-api-build.md)). The PHP application in
`apps/api` is the default and the source of truth for the operations it serves; this
application caught up with it one operation at a time. New features are built here
only ([ADR-060](../../docs/adr/ADR-060-new-work-in-the-go-build.md)). Read the root
[AGENTS.md](../../AGENTS.md) first.

## Layout

- `main.go` boots the application and makes the build check before anything runs
- `bootstrap/app.go` the application's options: routes, middleware, ticks, schedule
- `routes/` routes: `api.go` is the table of the contract's operations with who must be signed in and which rate limit applies; `commands/` console commands and the schedule
- `domain/<name>` what the application does, by the PHP application's domains: `authentication`, `authorization`, `organizations`, `branding`
- `support/api` the response layer: timestamps, error bodies, validation messages, cache headers, rate limits, cross-origin rules
- `support/stateful` a session only for requests from the application's own pages; `support/settings` the deployment's settings; `support/php` the PHP class names the database stores
- `support/input` a request's fields as Laravel's middleware leaves them, and a refusal carried out of a transaction
- `support/pdf` typesets invoices and credit notes; their text is compared with PHP's (`tests.SamePDF`, `API_GO_KEEP_PDFS=<folder>` keeps both to look at)
- `support/build` one build at a time: the claim, the process guard, the schema check
- `support/conformance` the gate that answers what is not ported
- `conformance/ported.json` the gate list: what this build serves, each with its contract hash
- `database/migrations` housekeeping tables only (sessions, cache, queue), in schema `api_go`
- `internal/buildinfo` what the pre-build step embeds: the schema, the contract's operations and the routes outside it, with their hashes
- `tests/` the harness, the contract check and the recorded PHP examples (`examples.go`), `tests/feature` in-process tests, `tests/process` tests of the built binary, `tests/template` and `tests/cmd/prepare-test-db` the template database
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
the template database `api_go_template` there in seconds: what the PHP application
answered to a list of requests, frozen with its schema and permissions in
`tests/template/frozen.sql.gz`, then PHP migrations newer than that file (the only step
that needs PHP), the runtime's migrations and this application's role. Each test package
copies the template, and each test runs in a transaction that is rolled back. A template
built from other sources than the checkout has stops the tests with the command to run.

The application's clock stands at the moment the answers were recorded
(`tests.RecordedAt`), so read the time with `date.Now(ctx)`, not `time.Now()`, wherever
it is stored or compared, and with `client.Now()` in a test. Four tests still run PHP to
hand it what this application wrote, or the other way round (the carry-over, OAuth
tokens, secrets, passkeys): they need `apps/api`'s dependencies installed.

Run it in the stack with `IOT_API_BUILD=go ./taskw devices:up`
([local setup](../../docs/dev/local-setup.md#choose-a-build-of-the-api)).

## Porting an operation

1. Record what the PHP application answers: add the requests to
   `tooling/api-go/record-examples.php` (each case a client can meet: the success, each
   refusal, each validation message) and run `prepare-test-db --record`, which writes
   every answer anew (every operation is ported: this is for correcting one).
2. Write the handler in its domain, add the route to the table in `routes/api.go`, and
   write tests that replay the examples (`tests.NewBrowser(...).Replay(name)`); a
   replay fails where the status, headers, cookie names or body differ from PHP's.
   Name each test for the operation:
   `Test_v1_me_...` for `v1.me` (every run of other characters becomes `_`), so the
   tests of an operation that fell behind can be skipped by name.
3. Every response a test receives for an open operation is validated against
   `contracts/openapi/openapi.json` by the test client, and a violation fails the test.
   Nothing to call: `tests.New` wires it in.
4. Add the operation to `conformance/ported.json` with the hash that
   `node ../../tooling/api-conformance.mjs --hash <id>` prints and the pull request's
   number. A route outside the contract goes in by its id in
   `contracts/openapi/unlisted-routes.json`. A part a later phase ports is refused with
   `conformance.Refuse(part, conformance.NotPorted)`; when that leaves a success
   status unserved, name it under `not_yet` and test the refusal.
5. Run the tests, then `node ../../tooling/api-conformance.mjs --report`: the
   operation must be `correct`. `wrong` fails CI, and the report says why.

When the PHP application changes an operation's contract, its hash changes and the
next Go build closes it (`behind`) until someone ports the change and refreshes the
hash.

## Building a new operation (ADR-060)

New features are built here only. An operation the PHP application does not serve:

1. Describe it whole under `go_operations` in its domain's supplement in
   `contracts/openapi/supplements/`, and run `php artisan contract:export` in `apps/api`:
   the export marks it `x-build: go`, and the PHP gates leave it to this application.
2. Write the handler and its route, and tests that receive every status the contract
   documents. There is no PHP answer to replay, so the tests assert the bodies
   themselves; the test client still validates each response against the contract.
3. Add it to `conformance/ported.json` with its hash, as for a ported operation.
4. A new agent tool goes in `contracts/agents/go-tools.json`, in the shape of
   `tools.json`, copied to `domain/agents/go-tools.json` and named in `toolOrder`; this
   application lists both, its own after PHP's. The MCP replay adds them to the recorded
   tool lists (`withGoTools` in `tests/feature/mcp_test.go`, by `Browser.Amend`).
5. A new table or column is still a PHP migration (the rule below); add no PHP model or
   route for it.

## Rules

- PHP owns the schema. This application never creates, alters or drops anything in
  `public` or `device_runtime`; its role cannot. Its own tables live in `api_go`.
- Name the schema in SQL that must hit a PHP table (`public.jobs`): both
  applications have `jobs`, `sessions` and `cache`, and the search path puts
  `api_go` first.
- An operation opens only through the gate list, with the tests that prove it
  matches the contract. Everything else answers `not_available_in_this_build`.
- A request from a page uses `tests.NewBrowser`, never the bare test client: the bare
  client passes the CSRF check as a same-origin page and sends no `Origin`.
- A setting both builds read (`CORS_ALLOWED_ORIGINS`, `SANCTUM_STATEFUL_DOMAINS`, the
  feature switches) is read in `support/settings` with the PHP default, and changes in
  both applications or in neither.
- Names shared with the PHP application (the refusal line, heartbeat names, claim
  outcomes) change in both or in neither: `apps/api/app/Support/Build`.
- A new module gets a row in [DEPENDENCIES.md](DEPENDENCIES.md) in the same pull
  request, pinned exactly.
- Never commit `internal/buildinfo/buildinfo.json`: a build that skipped the
  pre-build step must not compile.
