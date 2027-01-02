# Testing

Run the checks for the code you touched, then rebuild the affected containers and
verify the change in the running app
([local container verification](../../.agents/skills/local-container-verification/SKILL.md)).
Passing tests and typechecks do not update what Docker serves.

## Everyday commands

| What | Command | Notes |
| --- | --- | --- |
| TypeScript + Go static checks | `./taskw lint` | `pnpm lint` (turbo: `tsc`, plus the design-system guardrails in portal and admin; CI also typechecks the SDK example), `go vet ./...` in the runtime and the API, and `gofmt` in the API |
| TypeScript + Go tests | `./taskw test` | `pnpm test` (turbo: Vitest in portal, ui, charts; admin Playwright with a Vite dev server; integration-sdk and vertical-demo node tests) and `go test ./...` |
| Runtime only | `./taskw runtime:test` | |
| API | `./taskw api:test` | `tooling/api-go/prepare-test-db`, then `GOWORK=off go test -count=1 ./...` in `apps/api-go`. Needs `API_GO_TEST_DATABASE_URL`, a superuser on a throwaway PostgreSQL server with TimescaleDB. Not part of `./taskw test` ([below](#the-api)) |
| API contract | `node tooling/contracts/check-openapi.mjs` | The document is written by hand; `--write` puts it in its written form ([below](#the-api)) |
| API conformance | `node tooling/api-conformance.mjs --report` | After the API's tests: every operation must be `correct`. `--stack http://127.0.0.1:8001` probes a running API |
| Leak test of a running API | `node tooling/verify-api-isolation.mjs --requests 10000` | Reads seeded people's data, writes nothing ([below](#the-api)) |
| Portal/admin only | `pnpm --filter @iot-os/portal lint`, `pnpm --filter @iot-os/portal test` | Same for `@iot-os/admin` |
| Contracts | `.local/devices/python/bin/python tooling/verify-devices-contracts.py` | Schemas, fixtures, cases and catalogues ([contract checker](#contract-checker)) |
| Contract checker tests | `python3 -m unittest discover -s tooling/contracts -p 'test_*.py'` | Needs `jsonschema==4.26.0` |
| Release tooling | `python3 -m unittest discover -s tooling/release -p 'test_*.py'` | Needs PyYAML |
| Alert rules | `python3 tooling/release/check_alert_rules.py` | Valid, and pass their unit tests, as they run locally and as a release renders them; needs Docker and PyYAML |
| Hardware tooling | `python3 -m unittest discover -s tooling/hardware -p 'test_*.py'` | The Waveshare board's wire codec and bridge; needs a C compiler and `tooling/hardware/requirements.txt` |
| Adapters | `npm test --prefix services/adapters` | Decoder sandbox, flow generation, the manager, and the OPC UA connector against the simulated building: set `IOT_BMS_SIMULATOR_PYTHON` to a Python with `tooling/simulators/requirements.txt` (the live OPC UA tests skip without one, and fail instead when `IOT_BMS_SIMULATOR_REQUIRED` is set, as in CI) |
| Documentation links | `python3 tooling/docs/check_links.py` | Relative links and #anchors resolve (GitHub slug rules) and every doc is reachable from `docs/README.md`; tests in `tooling/docs/` |

[CI](../../.github/workflows/ci.yml) runs on every pull request and on pushes to
`main`: the API's suite ([`api-go.yml`](../../.github/workflows/api-go.yml): `gofmt`,
`go vet`, module drift, `govulncheck`, the contract check, its tests on PostgreSQL with
TimescaleDB, conformance and an image build), the runtime's Go tests against TimescaleDB
and NATS and the Mosquitto acceptance check
([`verify_mosquitto.py`](../../tooling/release/verify_mosquitto.py)), the TypeScript
typechecks (the component gallery and the SDK example included), lint, unit tests and
builds, the portal and admin specs that mock the API, the adapter sandbox, and the Python
tooling tests, contract checker, alert rules, development Compose files, atlas check and
documentation link check. The API's suite also runs every night, and the NXP and
Waveshare firmware build in workflows of their own when they change.

The end-to-end specs run as three jobs side by side (the portal's mocked specs in two
halves, then the installable app with admin). `main`'s ruleset names the checks it
requires, so a required check keeps its name when the work behind it moves:
`Portal and admin end-to-end (mocked API)` passes when those three jobs did, and
`API (PostgreSQL)` when the API's suite did.

A pull request runs only the jobs its changes can affect
([`changed_areas.py`](../../tooling/ci/changed_areas.py)). A push to `main` runs them
all but the simulator tests, which are skipped when nothing they check has changed since
the last commit where they passed on `main`; after a failed or cancelled run the next
push runs them again, whatever that push changes.
[`.github/workflows/release.yml`](../../.github/workflows/release.yml) runs on `v*`
tags and manual dispatch. It runs CI only for what `main`'s CI has not already passed
on the same commit
([`ci_reuse.py`](../../tooling/release/ci_reuse.py): nothing, the API's suite
alone, or all of CI for a commit not on `main`, a red run, or any doubt). While
`main`'s CI on the commit is still running, it waits for that run, up to 40 minutes,
instead of running the same suites beside it. Then come the live adapter protocol test
and the Mosquitto acceptance check, then the release images. Run the relevant subset
locally before you push.

## Contract checker

[`tooling/verify-devices-contracts.py`](../../tooling/verify-devices-contracts.py)
checks [`contracts/`](../../contracts/README.md) and prints counts per directory.
It finds every `*.schema.json` under a `v<N>/` directory or `contracts/internal/`
and validates only files that have a schema beside them: `<stem>.fixture.json` and
`<stem>.cases.json`. Fixtures without a schema (`expressions.fixture.json`,
`conversions.fixture.json`, `simulation.expected.json`) are checked by the
API's and the runtime's tests instead. For each schema it checks that:

- the schema is Draft 2020-12, its `$id` is its path, and every `$ref` resolves;
- the fixture validates against the closed schema; a schema with only `$defs` needs
  none;
- each case validates as labelled. A valid case passes the closed schema. An
  invalid case fails only on the `keyword` and `instance_location` it names, and in
  tolerant mode as well; a `tolerant_valid` case fails closed and passes once
  unknown-field errors are dropped; a reader-code case (envelope family) is valid
  against the schema;
- `oneOf` branches are told apart by a required `const` or by disjoint types;
- values of properties marked `"$comment": "secret"` start with `placeholder-`.

Each catalogue entry (`contracts/internal/catalogue.json`,
`contracts/ingestion/v1/catalogue.json`) needs its schema, a fixture, a cases file
with at least one valid and one invalid case, and producer and consumer test files
that exist and mention its id. The repository-specific checks still run: the
committed-telemetry negative cases, the configuration profile hash, the command
expiry and the pinned Sparkplug proto hash. The formats are in
[contracts/README.md](../../contracts/README.md#cases-files); `--root` points the
checker at another checkout. Its unit tests are in
[`tooling/contracts`](../../tooling/contracts) and run in CI.

## Contract assertions

The API's and the runtime's tests validate messages with the services' contract
registries ([contracts/README.md](../../contracts/README.md#validators-in-the-services)),
always against the repository's `contracts/` directory. The runtime names a contract by
its catalogue id (`device.applied.v1`), its schema path
(`devices/v1/command.schema.json`) or its `$id`; the API by its schema path.

| Need | Runtime (`internal/contracts/contractstest`) | API (`app/tests`) |
| --- | --- | --- |
| What a producer sends conforms to the closed schema | `contractstest.AssertProduced(t, id, value)` | `tests.AssertConforms(t, tests.SharedSchema(t, path), body)` |
| Every example with its expected verdict | `contractstest.Cases(t, id)`: the fixture, then each case; `c.Accepted(contracts.Strict)` / `contracts.Tolerant` | `tests.AssertCases(t, schemaFile, casesFile)`, both under `contracts/internal` |
| Validate directly | `contractstest.Registry(t).Validate(id, value, mode)` | `contracts.Load(dir, path)`, then `schema.Validate(value)` (`app/support/contracts`) |

A failed producer assertion names the contract and each failing keyword and
location, for example `required at /payload (missing generation)`. A reader-code case
(envelope family) counts as accepted by the schema: the envelope reader, not the schema,
refuses it.
[`registry_test.go`](../../services/runtime/internal/contracts/registry_test.go) checks
every fixture and case in both modes. Producer and consumer tests live next to the code
they exercise, for example
[`shared_contracts_test.go`](../../apps/api-go/tests/feature/shared_contracts_test.go)
(messages the API writes) and
[`contracts_drift_test.go`](../../services/runtime/internal/app/contracts_drift_test.go)
(the runtime decoding every accepted example).

## The API

`apps/api-go` is tested on the schema a stack has, and held to the public contract.

```sh
export API_GO_TEST_DATABASE_URL='postgres://<superuser>@127.0.0.1:<port>/postgres?sslmode=disable'
tooling/api-go/prepare-test-db
(cd apps/api-go && GOWORK=off go test -count=1 ./...)
node tooling/contracts/check-openapi.mjs
node tooling/api-conformance.mjs --report
```

A throwaway server, removed with everything in it when you stop it:

```sh
docker run -d --rm --name api-test-pg --tmpfs /var/lib/postgresql/data \
  -e POSTGRES_PASSWORD=postgres -p 127.0.0.1:55432:5432 timescale/timescaledb:2.29.2-pg17
export API_GO_TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:55432/postgres?sslmode=disable'
```

- **The test database.** [`prepare-test-db`](../../tooling/api-go/prepare-test-db)
  builds the template `api_go_template` in seconds: the recorded answers with their
  schema (below), the platform's migrations, the runtime's schema and the API's role. It
  needs Go and Node, and does nothing when the template already matches the checkout;
  `--force` rebuilds it. Each test package copies it with
  `CREATE DATABASE ... TEMPLATE`. Never point it at a stack's server.
- **The contract check.** Every response a test receives is validated against
  `contracts/openapi/openapi.json`; a wrong body or an undocumented status fails the
  test. Each response is also written to `apps/api-go/storage/conformance/` (ignored by
  git).
- **The contract itself** is edited by hand, in the change that alters the API.
  [`check-openapi.mjs`](../../tooling/contracts/check-openapi.mjs) holds the document to
  its rules: one fixed order (`--write` applies it), every reference resolving, an
  `operationId`, audience and known security scheme on each operation, and every success
  body described to the last field unless the operation is marked
  `x-schema-status: pending`. `--base origin/main`, as CI runs it on a pull request, also
  refuses a new pending operation.
- **Recorded answers.** A small cast of people and organizations, requests sent as them
  and the answer to each are in `apps/api-go/tests/template/frozen.sql.gz`, a compressed
  `pg_dump`. They were recorded from the PHP application before it was removed
  ([ADR-065](../adr/ADR-065-php-retired.md)) and are what existing clients and stored
  data rely on. A test replays one (`browser.Replay("login.owner")`) and fails where the
  status, the headers a client acts on (cache, rate limit, cross-origin), the cookie
  names or the body differ. The application under test is told it is the moment they were
  recorded, so they do not age. Nothing records them again: when an answer is meant to
  change, add an SQL file under
  [`tests/template/changes`](../../apps/api-go/tests/template/changes/README.md). The
  mails in `apps/api-go/tests/feature/testdata/php` are edited by hand in the same way.
- **New behaviour** gets an ordinary test that says what it expects.
- **Conformance.** [`tooling/api-conformance.mjs`](../../tooling/api-conformance.mjs)
  joins the contract, the routes outside it (`contracts/openapi/unlisted-routes.json`),
  the list of served operations (`apps/api-go/conformance/ported.json`) and the
  responses the tests received
  ([rules](../../specs/041-laravel-go-api/contracts/conformance.md)). `--report` exits 1
  unless every operation is `correct`. One is `behind` when its contract changed after
  its entry in `ported.json` was written, and the API then answers it with `501`: update
  the code and its tests, then write the hash `--hash <operation>` prints into its entry.
  `--against <ref>` also fails when an operation that was served at that commit no longer
  is. For a route of the contract it also compares who must be signed in and the rate
  limits with the table the routes are registered from.
- **A running API.** `node tooling/api-conformance.mjs --stack <url>` reads
  `/health/build` and requests every operation without credentials: a closed one must
  answer the not-available response, an open one anything else. Writes to an open
  operation are not sent.
- **Organizations kept apart.**
  [`organization_isolation_test.go`](../../apps/api-go/tests/feature/organization_isolation_test.go)
  asks every operation whose path names an organization, from the table the router is
  built from, for another organization and for its records under one's own: as a person, an
  application and a partner application. Each must refuse with 403 or 404, show nothing and
  write nothing, and must answer for one's own records. A read of a whole organization must
  show one's own records and, on every page, none of the other's. A new operation is asked
  without being listed; one whose path names a new kind of record, or that shows none, fails
  until [`organization_records.sql`](../../apps/api-go/tests/feature/testdata/organization_records.sql)
  makes one and, for a path, the test says where it is named. Exceptions are listed there
  with a reason.
- **The leak test.** `node tooling/verify-api-isolation.mjs --requests 10000` signs in
  two seeded people of different organizations, reads each one's devices and
  dashboards, and has each ask for the other's at least that many times, through the
  other's organization and through their own. Any 2xx for the other's data, or any
  answer carrying one of the other's UUIDs it was not asked about, fails it.

AI providers are faked; no test spends provider credit.

## Runtime

`go test ./...` runs unit and contract tests. Database and broker integration
tests skip unless `DEVICE_TEST_DATABASE_URL` and `DEVICE_TEST_NATS_URL` point at
disposable services (the devices harness below sets them). Use `-race` for
concurrency-sensitive packages. Packages that use the database stop TimescaleDB's
background jobs in it first (`storagetest.StopBackgroundJobs` in `TestMain`), so the
compression policy never runs beside a test; they stay stopped until that PostgreSQL
restarts ([gotchas](gotchas.md#data-and-api-contracts)).

## Browser tests

Portal specs live in [`apps/portal/e2e`](../../apps/portal/e2e) and mock the API
with Playwright routes, except `studio.spec.ts`, which needs a live API (see
below). Run them against a built or served portal:

```sh
STUDIO_BASE_URL=http://localhost:5173 pnpm --filter @iot-os/portal exec playwright test e2e/dashboards.spec.ts
```

Install Chromium once with `pnpm --filter @iot-os/portal exec playwright install chromium`.
Accessibility checks use axe; wait for animations to finish before scanning.

## Disposable Devices environment

```sh
./taskw devices:test     # run everything, then tear down
./taskw devices:serve    # keep it running for manual review (Ctrl-C to stop)
node tooling/test-devices.mjs --automation-only   # DAG automation path only
```

It needs `psql` on the `PATH`. The run's mail and browser pushes land in its own SMTP
server and push service (`mail/` and `push/` in the printed directory), so the
automation check follows its alert to the bell, the mailbox and a subscribed browser.

[`tooling/test-devices.mjs`](../../tooling/test-devices.mjs) creates its own
Compose project and database, provisions TLS and broker ACLs, starts the Sparkplug
simulators and the runtime, and runs contract, storage, API, browser and
interruption checks (broker, NATS and database outages, uncertain dispatch,
upgrade and rollback). It never touches the normal development stack. Logs and
screenshots stay in the printed temporary directory. Its environment files
contain credentials: do not publish them.

| Surface | Address |
| --- | --- |
| Portal | http://127.0.0.1:4176 |
| Admin | http://127.0.0.1:4177 |
| API | http://127.0.0.1:8016 |
| MQTT over TLS | ssl://localhost:18885 |

Test accounts there are `shared.operator@example.test` and
`super-admin@example.test` with password `password`. It needs Docker, Go, Python
3, OpenSSL and Playwright Chromium.

## Profile Studio browser suite

```sh
STUDIO_DATABASE_URL='postgres://<superuser>@127.0.0.1:<port>/studio_test?sslmode=disable' \
  node tooling/test-profile-studio.mjs
```

`STUDIO_DATABASE_URL` is an empty database on a throwaway TimescaleDB server, as a
superuser, with a name that ends in `studio_test`. The script needs Go and `psql`. It
fills the database with isolated accounts, invitations and a 500-parameter profile
(`demo:seed --studio`), starts an API on `127.0.0.1:8013` and a portal on
`127.0.0.1:4173`, and runs the Studio Playwright suite. It refuses occupied
ports and non-loopback hosts. Name `e2e/studio.spec.ts` to run only the suite that needs
the live API.

## Verification scripts

`tooling/verify-*.mjs` drive real flows against a running
stack. Each refuses non-local targets and cleans up its own fixtures.

| Script | Checks |
| --- | --- |
| `verify-devices.mjs`, `verify-devices-browser.mjs`, `verify-devices-recovery.mjs`, `verify-device-lifecycle.mjs`, `verify-telemetry.mjs`, `verify-automation.mjs` | Run by the disposable devices harness. `verify-automation.mjs` takes an automation from its draft and simulation to activation, a device command, an alert and its delivery |
| `verify-rgb-controls.mjs` | Two-way RGB controls on the local stack |
| `verify-embedded-sdk.mjs` | A gateway full kit's desktop simulator with 500 devices: discovery, restart, bulk onboarding and its rebirth count, the gateway's own source, a command, offline ([embedded SDK](../features/embedded-sdk.md)). Needs `cc`, `cmake` and `unzip`; the devices harness runs it when they are present |
| `verify-integration-sdk.mjs`, `verify-telemetry-sdk.mjs`, `verify-vertical-demo.mjs`, `verify-workflow-dashboard.mjs`, `verify-integration-ui.mjs` | Application access, SDK and dashboard panels, on the records of the [SDK fixture](#the-sdk-fixture). Run them from the repository root, `verify-integration-sdk.mjs` first (the others acknowledge the fixture's alert). `verify-integration-ui.mjs` needs `compose.webhook-verification.yml` for its webhook steps, and `verify-vertical-demo.mjs` needs a locally built `iot-os-vertical-demo` image |
| `verify-webhooks.mjs` | Webhook retries and signatures, with the `compose.webhook-verification.yml` sink, on the SDK fixture |
| `verify-profile-migration.mjs` | Moving an organization's devices to a newer version of a profile: `SEED_PASSWORD=... node tooling/verify-profile-migration.mjs --organization <uuid> --profile <uuid>`; `--preview-only` changes nothing |
| `verify-api-isolation.mjs` | One organization's people cannot read another's data ([above](#the-api)) |
| `verify-places.mjs` | What agents and the assistant answer about places, against figures it works out itself: a plant of three levels with two makes of meter, a main meter, a moved device, another unit and a gap, asked through an agent's connection. `--measure` times 30, 50 and 100 meters over a month at a reading a minute, `--keep` leaves the plant there, `--clean` takes it away |
| `verify-reports.mjs` | The figures of management reports against figures it works out itself: ten meters, two cold stores and a compressor over two months and a week, in a zone that changes its clocks. `--prepare` writes their readings, `--measure` times reports over a reading a minute and a reading a second, `--schedule` and `--send` kill the scheduler and the worker and look for a period or an email that came twice, `--clean` takes everything away |
| `verify-http-adapters.mjs`, `verify-opcua.mjs` | Data sources: a webhook and a polled tracker service; the building simulator from browsing to readings, a batch of activations, its failures and recovery. On a stack seeded with other passwords set `SEED_PASSWORD` and `--email` |
| `verify-assistant-answers.mjs` | What the assistant answers about simulated machines whose figures are known: 44 questions, on the SDK fixture's `--machines`. **Every question is a paid reply** from the stack's AI provider, so ask whoever pays first. `--only a,b` asks some of them, `--repeat 3` asks each again, and `--out file` keeps the answers, which a person still has to read: a script finds a wrong figure, not a wrong conclusion. The stack's allowance per day and per reply (`IOT_ASSISTANT_DAILY_BUDGET_USD`, `IOT_ASSISTANT_RUN_BUDGET_USD`) has to cover the run |
| `verify-assistant-places.mjs` | What the assistant answers about places: 20 questions over the plant that `verify-places.mjs --keep` leaves. **Every question is a paid reply** too. `--list` prints the questions with what each needs and asks nothing; the other options are those above, with `--at-once 4`. On 2026-12-31, with Claude Sonnet 5.5: 20 of 20 right for $0.51, after 13 of 20 before the assistant was told which of a meter's readings is its use |
| `verify-assistant-reports.mjs` | Whether the assistant drafts the report that was asked for: 20 requests over the same plant, each corrected in words up to twice when something is missing. **One to four paid replies for each request.** `--list`, `--only`, `--at-once` and `--out` as above. It deletes the reports it saved. On 2026-12-31, with the same model: 20 of 20 requests in the end, 18 without a correction, for about $1.80 |
| `verify-workflow-components.mjs` | The data-injected workflow overview components render in a standalone host |

### The SDK fixture

```sh
cd apps/api-go
DATABASE_URL='postgres://iot_os:iot_os_dev_only@127.0.0.1:15432/iot_os?sslmode=disable' \
  GOWORK=off go run ./tests/cmd/sdk-fixture --dashboard
```

Makes a temporary organization with three devices, an automation with one active alert,
and an administrator with a random password, in the database `DATABASE_URL` names (above,
the development stack's with the defaults of `.env.example`; one on another machine is
refused). `--telemetry` adds readings; `--dashboard` adds readings and a stopped
automation whose stored state a panel can show. `--machines` makes 12 simulated machines
instead, with two weeks of readings that follow formulas, for `verify-assistant-answers.mjs`;
no source feeds them, so the runtime calls their latest values inactive. It writes the
private file `/tmp/iot-sdk-fixture.json`, waits up to three minutes (`--wait 1h` for longer)
for `touch /tmp/iot-sdk-release`, and deletes what it made. The scripts sign in as that administrator by session
(`tooling/lib/portal-session.mjs`), because the portal API takes no personal bearer
tokens.

## Ops checks

`tooling/monitoring/verify.py` ([monitoring](../ops/monitoring.md))
and `tooling/release/verify_local.py` / `verify_mosquitto.py`
([release](../ops/release.md)).
