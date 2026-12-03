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
- `database/migrations` housekeeping tables only (sessions, cache, queue), in schema `api_go`
- `internal/buildinfo` what the pre-build step embeds; `conformance/ported.json` the gate list
- `tests/` the harness, `tests/feature` in-process tests, `tests/process` tests of the built binary

## Commands

Run from `apps/api-go`. The module is outside the repository's `go.work`, so every
`go` command needs `GOWORK=off`.

```sh
node ../../tooling/api-go/prebuild.mjs      # first, and after a new PHP migration or contract change
GOWORK=off go vet ./...
API_GO_TEST_DATABASE_URL='postgres://<superuser>@127.0.0.1:<port>/postgres?sslmode=disable' \
  GOWORK=off go test -count=1 ./...
```

The tests need a PostgreSQL server and a superuser on it: they create their own
databases and the application's role, and never touch a database they did not make.
Use a throwaway server, never the development stack's.

Run it in the stack with `IOT_API_BUILD=go ./taskw devices:up`
([local setup](../../docs/dev/local-setup.md#choose-a-build-of-the-api)).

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
