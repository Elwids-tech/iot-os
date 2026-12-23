# Testing

Run the checks for the code you touched, then rebuild the affected containers and
verify the change in the running app
([local container verification](../../.agents/skills/local-container-verification/SKILL.md)).
Passing tests and typechecks do not update what Docker serves.

## Everyday commands

| What | Command | Notes |
| --- | --- | --- |
| TypeScript + Go static checks | `./taskw lint` | `pnpm lint` (turbo: `tsc` everywhere, plus the design-system guardrails in portal and admin) and `go vet ./...` |
| TypeScript + Go tests | `./taskw test` | `pnpm test` (turbo: Vitest in portal, ui, charts; admin Playwright with a Vite dev server; integration-sdk and vertical-demo node tests) and `go test ./...` |
| Laravel tests | `cd apps/api && php artisan test --compact` | Not part of `./taskw test`. Use `--filter=DashboardTest` etc. for one area. Responses are checked against the API contract ([below](#api-contract-checks)) |
| API contract coverage | `cd apps/api && php artisan contract:coverage` | After a full `php artisan test`; reads the record the suite wrote |
| Go only | `./taskw runtime:test` | |
| Go build of the API | `tooling/api-go/prepare-test-db`, then `cd apps/api-go && GOWORK=off go test -count=1 ./...` | Needs `API_GO_TEST_DATABASE_URL`, a superuser on a throwaway PostgreSQL server with TimescaleDB. Not part of `./taskw test` ([below](#go-build-of-the-api)) |
| Progress of the Go build | `node tooling/api-conformance.mjs --report` | After the Go tests. `--stack http://127.0.0.1:8001` probes a running build of either kind |
| Speed and memory of the first slice | `node tooling/measure-api.mjs --targets php,octane`, switch to Go, `--targets go --write` | Builds and runs bench containers beside the dev stack; writes `specs/041-laravel-go-api/measurements.md` |
| Leak test of a running build | `node tooling/verify-api-isolation.mjs --requests 10000` | Either build; reads seeded people's data, writes nothing ([below](#go-build-of-the-api)) |
| Portal/admin only | `pnpm --filter @iot-os/portal lint`, `pnpm --filter @iot-os/portal test` | Same for `@iot-os/admin` |
| Help articles | `cd apps/api && php artisan help:validate` | Also runs in API image builds |
| Contracts | `.local/devices/python/bin/python tooling/verify-devices-contracts.py` | Schemas, fixtures, cases and catalogues ([contract checker](#contract-checker)) |
| Contract checker tests | `python3 -m unittest discover -s tooling/contracts -p 'test_*.py'` | Needs `jsonschema==4.26.0` |
| Release tooling | `python3 -m unittest discover -s tooling/release -p 'test_*.py'` | Needs PyYAML |
| Adapters | `npm test --prefix services/adapters` | Decoder sandbox, flow generation, and the OPC UA connector against the simulated building: set `IOT_BMS_SIMULATOR_PYTHON` to a Python with `tooling/simulators/requirements.txt` (the live OPC UA tests skip without one, and fail instead when `IOT_BMS_SIMULATOR_REQUIRED` is set, as in CI) |
| Documentation links | `python3 tooling/docs/check_links.py` | Relative links and #anchors resolve (GitHub slug rules) and every doc is reachable from `docs/README.md`; tests in `tooling/docs/` |

[CI](../../.github/workflows/ci.yml) runs on every pull request and on pushes to
`main`: the API job (Pint, help articles, the API contract gates and the PHP suite
on PostgreSQL with TimescaleDB), Go tests against TimescaleDB and NATS, the
TypeScript typechecks, lint, unit tests and builds, the portal specs that mock the
API, the adapter sandbox, and the Python tooling tests, contract checker and
documentation link check. The end-to-end specs run as three jobs side by side (the
portal's mocked specs in two halves, then the installable app with admin), and the
required check `Portal and admin end-to-end (mocked API)` is a job that passes when
all three did: main's ruleset names its checks, so a job it requires keeps its name
when the work behind it is split. A pull request runs only the jobs its changes can affect
([`changed_areas.py`](../../tooling/ci/changed_areas.py)). A push to `main` runs them
all but the PHP suite and the simulator tests: each is skipped when nothing it checks
has changed since the last commit where it passed on `main`; after a failed or cancelled
run the next push runs it again, whatever that push changes. The Go build of the API
([`api-go.yml`](../../.github/workflows/api-go.yml): gofmt, `go vet`, module drift,
`govulncheck`, its tests on a database the PHP migrations prepared, the progress
check and an image build) runs when a change touches the Go application, its tooling,
its image or the claim both applications share, on every push to `main`, and every
night. A pull request that changes the PHP application alone does not run it.
[`.github/workflows/release.yml`](../../.github/workflows/release.yml) runs on `v*`
tags and manual dispatch. It runs CI only for what `main`'s CI has not already passed
on the same commit
([`ci_reuse.py`](../../tooling/release/ci_reuse.py): nothing, the Go build's suite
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
`conversions.fixture.json`, `simulation.expected.json`) are checked by the Go and
PHP tests instead. For each schema it checks that:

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

The Go and PHP suites validate messages with the services' contract registries
([contracts/README.md](../../contracts/README.md#validators-in-the-services)),
always against the repository's `contracts/` directory. A contract is named by its
catalogue id (`device.applied.v1`), its schema path (`devices/v1/command.schema.json`)
or its `$id`.

| Need | Go (`internal/contracts/contractstest`) | PHP (`use Tests\Support\AssertsContracts;`) |
| --- | --- | --- |
| What a producer sends conforms to the closed schema | `contractstest.AssertProduced(t, id, value)` | `$this->assertProduced($id, $value)`, or `assertProducedJson($id, $body)` for a raw body |
| Every example with its expected verdict | `contractstest.Cases(t, id)`: the fixture, then each case; `c.Accepted(contracts.Strict)` / `contracts.Tolerant` | `self::contractCases($id)`, keyed by name for a data provider; `$case->accepted(ContractMode::Strict)` |
| Validate directly | `contractstest.Registry(t).Validate(id, value, mode)` | `(new ContractValidator)->validate($id, $value, $mode)` |

A failed producer assertion names the contract and each failing keyword and
location, for example `required at /payload (missing generation)`. PHP values are
judged by their JSON encoding, where an empty array is `[]`; assert a raw body when
an empty object matters. A reader-code case (envelope family) counts as accepted by
the schema: the envelope reader, not the schema, refuses it.
[`registry_test.go`](../../services/runtime/internal/contracts/registry_test.go) and
[`ContractValidatorTest`](../../apps/api/tests/Unit/Support/ContractValidatorTest.php)
check every fixture and case in both modes on each side.
Producer and consumer tests that use them live next to the code they exercise, for
example [`DriftedControlMessageTest`](../../apps/api/tests/Feature/Domain/Devices/Contracts/DriftedControlMessageTest.php)
(control messages Laravel writes) and
[`contracts_drift_test.go`](../../services/runtime/internal/app/contracts_drift_test.go)
(the runtime decoding every accepted example).

## Laravel

[`phpunit.xml`](../../apps/api/phpunit.xml) defaults to in-memory SQLite; the
process environment can select PostgreSQL instead, as CI does. `tests/TestCase.php`
refuses any database except SQLite `:memory:` or a PostgreSQL database whose name
ends in `_test`, so tests never touch the development database. CI runs the suite
on PostgreSQL with TimescaleDB and is authoritative: SQLite hides Postgres-only
failures such as invalid-UUID casts ([gotchas](gotchas.md#data-and-api-contracts)).
To run it the same way locally, start a throwaway database and point the suite at
it:

```sh
docker run -d --rm --name api-test-pg --tmpfs /var/lib/postgresql/data \
  -e POSTGRES_DB=iot_os_test -e POSTGRES_USER=iot_os_test -e POSTGRES_PASSWORD=iot_os_test \
  -p 127.0.0.1:55432:5432 timescale/timescaledb:2.29.2-pg17
cd apps/api && DB_CONNECTION=pgsql DB_HOST=127.0.0.1 DB_PORT=55432 DB_DATABASE=iot_os_test \
  DB_USERNAME=iot_os_test DB_PASSWORD=iot_os_test php artisan test --compact
docker rm -f api-test-pg
```

AI providers are faked; no test spends provider credit.

### API contract checks

Every response the suite receives from an `/api/v1` or `/api/integration/v1` route
is checked against [`contracts/openapi/openapi.json`](../reference/api.md#contract)
(gate G4 in the
[spec 001 CI gates](../../specs/001-openapi-contract/contracts/ci-gate.md)).
`tests/TestCase.php` listens for `RequestHandled` and finds the operation from the
route Laravel matched, so there is nothing to call in a test:

- the status must be one the operation documents;
- for an operation not on `contracts/openapi/pending-schemas.json`, documented
  required headers (such as `Retry-After` on 429) must be present, documented headers
  must match their schema (`Cache-Control` containing `no-store` on integration
  responses), and the body must match the documented content type and JSON schema
  (opis/json-schema, JSON Schema 2020-12; `../` references resolve into
  `contracts/`). Pending operations get the status check only.

A mismatch fails the test that made the request, naming the operation, status and
JSON pointer:

```text
contract G4: GET /v1/organizations/{organization}/things/{thing} 200: /data/created_by: expected integer, got string
  fix: correct the response in contracts/openapi/supplements/<domain>.yaml and run php artisan contract:export; ...
```

The platform's behaviour is the truth: fix the contract (a supplement, then
`php artisan contract:export`) and add a row to the
[drift log](../../specs/001-openapi-contract/drift-log.md); a platform bug is
recorded for a separate change. A test that produces an undocumented response on
purpose opts out with `#[WithoutContractCheck('reason')]`
(`Tests\Support\Contract\WithoutContractCheck`) on the test method. The checks read
the committed contract and never export it, so run `php artisan contract:export`
first when you change a route or supplement. `Event::fake()` with no event list
swallows `RequestHandled` and silently turns the checks off for that test; fake only
the events the test asserts on.

The suite also records each (operation, status) pair it checked, and each opt-out,
in `apps/api/storage/framework/testing/contract-coverage.json` (git-ignored, emptied
at the start of every run). `php artisan contract:coverage` then fails when a
required pair was never checked: a 2xx for every fully described `api/v1`
operation, and a 2xx, 401, 403 and 404 (plus 422 with input) for every integration
operation once `scramble.contract.require_integration_coverage` is on. It prints the
opt-outs with their reasons. Run it after the full suite; a filtered run records
only what it ran.

## Go build of the API

The Laravel Go application in `apps/api-go` ([spec 041](../../specs/041-laravel-go-api/spec.md))
is tested on the schema a stack has, and measured against the public contract.

```sh
export API_GO_TEST_DATABASE_URL='postgres://<superuser>@127.0.0.1:<port>/postgres?sslmode=disable'
tooling/api-go/prepare-test-db
(cd apps/api-go && GOWORK=off go test -count=1 ./...)
node --test tooling/api-go/operation-hash.test.mjs tooling/api-conformance.test.mjs
node tooling/api-conformance.mjs --report
```

- **The test database.** [`prepare-test-db`](../../tooling/api-go/prepare-test-db)
  builds the template `api_go_template` on a throwaway server in seconds: the frozen
  PHP answers with their schema and permissions (below), any PHP migration written
  since, the runtime's migrations and the Go application's role. It needs PHP only when
  a migration or a permission is newer than the frozen file, and does nothing when the
  template already matches the checkout. Each test package copies it with
  `CREATE DATABASE ... TEMPLATE`. Never point it at a stack's server.
- **The contract check.** Every response a test receives for an operation the build
  serves is validated against `contracts/openapi/openapi.json`; a wrong body or an
  undocumented status fails the test. Each response is also written to
  `apps/api-go/storage/conformance/` (ignored by git).
- **Frozen PHP answers.** A small cast of people and organizations, the requests sent
  to the PHP application as them and each answer are in
  `apps/api-go/tests/template/frozen.sql.gz`, a compressed `pg_dump`. A Go test replays
  one (`browser.Replay("login.owner")` in `apps/api-go/tests/examples.go`) and fails
  where the status, the headers a client acts on (cache, rate limit, cross-origin), the
  cookie names or the body differ. The application under test is told it is the moment
  they were recorded, so they do not age. A change to what PHP answers does not reach
  these tests any more. [`record-examples.php`](../../tooling/api-go/record-examples.php)
  is what asked PHP: `prepare-test-db --record` runs it again (about ten minutes, with
  PHP and `pg_dump`) and writes the file anew. A new operation is built in Go only, and
  its tests assert the answers themselves
  ([ADR-060](../adr/ADR-060-new-work-in-the-go-build.md)). The mails PHP rendered are in
  `apps/api-go/tests/feature/testdata/php`; `API_GO_RECORD_PHP=1` asks for them again.
- **The progress check.** [`tooling/api-conformance.mjs`](../../tooling/api-conformance.mjs)
  joins the contract, the routes outside it
  (`contracts/openapi/unlisted-routes.json`), the gate list
  (`apps/api-go/conformance/ported.json`) and that record
  ([contract](../../specs/041-laravel-go-api/contracts/conformance.md)). Each operation
  is `correct`, `wrong`, `behind` (its contract changed after it was ported, so it is
  closed) or `not_ported`. `--report` exits 1 on any `wrong`; `--against <ref>` also
  fails when an operation that was on the gate list at that commit is no longer
  correct. For a route of the contract it also compares who must be signed in and the
  rate limits, from the table the Go routes are registered from; an operation whose
  response the contract does not describe yet needs a test that matched a recorded PHP
  example; and one that still refuses a part (`not_yet` on the gate list) is reported
  as partly served.
- **A running build.** `node tooling/api-conformance.mjs --stack <url>` reads
  `/health/build` and requests every operation without credentials: a closed one must
  answer the not-available response, an open one anything else. Run it against both
  builds after a switch; on a PHP build nothing may be closed. Writes to an open
  operation are not sent.
- **The leak test.** `node tooling/verify-api-isolation.mjs --requests 10000` signs in
  two seeded people of different organizations, reads each one's devices and
  dashboards, and has each ask for the other's at least that many times, through the
  other's organization and through their own (SC-006). Any 2xx for the other's data,
  or any answer carrying one of the other's UUIDs it was not asked about, fails it. A
  Go build that does not list dashboards yet needs them from an earlier PHP run:
  `--save targets.json` there, `--targets targets.json` on the Go build.

## Go runtime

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
node tooling/test-devices.mjs --automation-only --switch-to-go   # automations on the Go build
```

`IOT_API_BUILD=go` serves the whole run from the Go build of the API (spec 041);
`--switch-to-go` onboards the devices on PHP and switches to Go before the
automation checks, the way a stack switches. Either needs `psql` on the `PATH`.
The run's mail and browser pushes land in its own SMTP server and push service
(`mail/` and `push/` in the printed directory), so the automation check follows its
alert to the bell, the mailbox and a subscribed browser on either build.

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
node tooling/test-profile-studio.mjs
```

Creates a disposable SQLite database with isolated accounts, invitations and a
500-parameter profile, starts an API on `127.0.0.1:8013` and a portal on
`127.0.0.1:4173`, and runs the Studio Playwright suite. It refuses occupied
ports and non-loopback hosts. Name `e2e/studio.spec.ts` to run only the suite that needs
the live API. On the Go build of the API, set `IOT_API_BUILD=go` and
`STUDIO_DATABASE_URL` to an empty database on a throwaway TimescaleDB server, with a
name that ends in `studio_test`.

## Verification scripts

`tooling/verify-*.mjs` and `verify-*.php` drive real flows against a running
stack. Each refuses non-local targets and cleans up its own fixtures.

| Script | Checks |
| --- | --- |
| `verify-devices.mjs`, `verify-devices-browser.mjs`, `verify-devices-recovery.mjs`, `verify-device-lifecycle.mjs`, `verify-telemetry.mjs`, `verify-automation.mjs` | Run by the disposable devices harness |
| `verify-rgb-controls.mjs` | Two-way RGB controls on the local stack |
| `verify-embedded-sdk.mjs` | A gateway full kit's desktop simulator with 500 devices: discovery, restart, bulk onboarding and its rebirth count, the gateway's own source, a command, offline ([embedded SDK](../features/embedded-sdk.md)). Needs `cc`, `cmake` and `unzip`; the devices harness runs it when they are present |
| `verify-integration-sdk.php` + `verify-integration-sdk.mjs`, `verify-telemetry-sdk.mjs`, `verify-vertical-demo.mjs`, `verify-workflow-dashboard.mjs`, `verify-integration-ui.mjs` | Application access, SDK and dashboard panels. The PHP script runs in the API container, writes a private fixture to `/tmp/iot-sdk-fixture.json`, waits, and cleans up when you `touch /tmp/iot-sdk-release` in the container. `IOT_VERIFY_TELEMETRY=1` and `IOT_VERIFY_DASHBOARD=1` add fixtures. The fixture includes a temporary organization administrator with a random password; the Node scripts sign in as that person by session (`tooling/lib/portal-session.mjs`), because the portal API takes no personal bearer tokens. Run them from the repository root, `verify-integration-sdk.mjs` first (the others acknowledge the fixture's alert). `verify-integration-ui.mjs` needs `compose.webhook-verification.yml` for its webhook steps, and `verify-vertical-demo.mjs` needs a locally built `iot-os-vertical-demo` image. On the Go build of the API, run the PHP script in a one-off container of the PHP migration image, which the switch keeps: `docker compose <stack> run -d --no-deps --entrypoint sleep api-migrate 900` |
| `verify-webhooks.mjs` | Webhook retries and signatures, with the `compose.webhook-verification.yml` sink. Uses the fixture of `verify-integration-sdk.php` |
| `verify-workflow-drafts.php`, `verify-workflow-execution.php` | Workflow drafts, simulation and tenant isolation; geofence workflow activation, alerts and email into Mailpit. They call the PHP application in their own process. `-e VERIFY_API_URL=http://api:8000` sends the requests over HTTP to the API that serves the stack instead, signed in as a temporary person, so use it to check the Go build (from the one-off container above) |
| `verify-http-adapters.mjs`, `verify-opcua.mjs` | Data sources: a webhook and a polled tracker service; the building simulator from browsing to readings, a batch of activations, its failures and recovery. On a stack seeded with other passwords set `SEED_PASSWORD` and `--email` |
| `verify-integration-event-order.php` | Alert-event journal ordering under real Postgres concurrency |
| `verify-workflow-components.mjs` | The data-injected workflow overview components render in a standalone host |

Ops checks: `tooling/monitoring/verify.py` ([monitoring](../ops/monitoring.md))
and `tooling/release/verify_local.py` / `verify_mosquitto.py`
([release](../ops/release.md)).
