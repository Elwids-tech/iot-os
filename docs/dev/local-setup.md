# Local setup

Everything runs in Docker Compose from source, with no bind mounts: rebuild a
service to see your change. Run commands from the repository root; this repo
prefixes shell commands with `rtk` (`rtk proxy …` for unfiltered output).

## Prerequisites

- **Required**: Docker with Compose, Git, `curl`, `tar`, a SHA-256 tool, OpenSSL,
  Node.js (for `devices:setup`), macOS or Linux.
- **For work outside containers**: the versions pinned in
  [`tooling/versions.env`](../../tooling/versions.env): Node 22.24 (package.json allows
  22.12–24, but the docs site needs 22.23.4 or later), pnpm 11.19, Go 1.27, plus
  Python 3 for simulators and tooling.

```sh
./tooling/bootstrap   # installs the pinned Task binary into .tools/bin, creates .env if missing, runs doctor
./taskw doctor        # checks tools, configuration and ports
```

`./taskw` always uses the repository's Task binary. `./taskw` with no arguments lists
every task ([`Taskfile.yml`](../../Taskfile.yml)). `.env` holds development-only
values; never reuse them anywhere else.

## Choose a stack

| Command | Starts | Use it for |
| --- | --- | --- |
| `./taskw deps:up` | Infrastructure only ([`compose.dev.yml`](../../deploy/compose/compose.dev.yml)): TimescaleDB, NATS, Mailpit | Running the API natively |
| `./taskw stack:up` | Infrastructure + API, workers, portal, admin ([`compose.app.yml`](../../deploy/compose/compose.app.yml)) | UI and API work without devices (no Go runtime) |
| `./taskw devices:setup` then `./taskw devices:up` | Everything above + Mosquitto over TLS, `broker-admin` and the Go runtime ([`compose.devices.yml`](../../deploy/compose/compose.devices.yml)) | **The full platform.** This is the normal development stack |

`devices:setup` writes private files under `.local/devices/` (ignored by Git) and
keeps existing secrets on reruns: `devices.env` (runtime token, `broker-admin` token,
Mosquitto admin password) and `certs/` (a local CA and a certificate for `mqtt` and
`localhost`, valid for 365 days). The overlay runs Mosquitto as in a release
([ADR-019](../adr/ADR-019-mosquitto-only-broker.md)): password-authenticated MQTT over
TLS on 8883, Dynamic Security managed only by `broker-admin`. It also removes NATS's
host ports and puts the runtime on private networks. `devices:up` re-provisions every
connection's credentials ([broker](../ops/broker.md)). `./taskw devices:config` validates the merged
configuration without starting anything.

Optional overlays: local monitoring (`python3 tooling/monitoring/local.py up`,
[monitoring](../ops/monitoring.md#local-monitoring)) and device adapters
(`compose.adapters.yml`, [adapters](../features/adapters.md#running-locally)).

A full `up` applies the platform's migrations (the one-shot service `api-migrate`),
which also write the built-in roles' permissions. Nothing seeds. On a **new, empty
database**, create the demo accounts once:

```sh
devices_compose() {
  docker compose --env-file .env --env-file .local/devices/devices.env \
    -f deploy/compose/compose.dev.yml -f deploy/compose/compose.app.yml \
    -f deploy/compose/compose.devices.yml "$@"
}
devices_compose exec -T api /app/api demo:seed
```

Running it again puts the demo people's names, passwords and roles back, so it is not
an upgrade tool; an existing database needs only the migrations. Demo accounts and
example devices: [simulators and fixtures](simulators-and-fixtures.md#seeders).

## The API's database role

The API ([`apps/api-go`](../../apps/api-go)) connects as the role `iot_api_go`, not as
the database's owner. It reads and writes rows in `public` and `device_runtime`, and
creates tables only in the schema `api_go`, which holds its sessions, cache and queue.
Three one-shot services run before it on every full `up`:

| Service | Does |
| --- | --- |
| `api-migrate` | Applies the platform's migrations to `public`, as the owner, and writes the permissions |
| `api-role` | Creates `iot_api_go` and its rights ([`role.sql`](../../tooling/api-go/role.sql)) |
| `api-storage` | Gives the API's user the files in its volumes |

They show as `Exited (0)` in `docker compose ps -a`, which is their healthy state. The
API refuses to start on a database whose newest migration is not the one it was built
with, and says to run `api-migrate`.

The role's development password is `IOT_API_GO_DB_PASSWORD` (`iot_api_go_dev_only`
unless `.env` sets it; letters, digits, `-` and `_` only, since it is part of a URL).
For a database outside the stack, create the role once as the database's owner, after
`/app/api platform:migrate`:

```sh
DATABASE_URL=postgres://owner@db.example.test/iot_os API_GO_DB_PASSWORD=... \
  tooling/api-go/ensure-db-role
```

### A database the PHP application left

A development database last used by the PHP application, which this repository had
until [ADR-065](../adr/ADR-065-php-retired.md), is taken over by the next
`./taskw stack:up` or `devices:up`: both run
[`tooling/claim-api-database`](../../tooling/claim-api-database) first, which does
nothing on any other database. It waits up to a minute for the old processes'
heartbeats to go stale and signs everyone out. If that application left unfinished
queued work, it names the queues and stops; `IOT_API_CLAIM_CLEAR=1 ./taskw devices:up`
discards that work. A plain `docker compose up` does not run it.

## Addresses

| Service | Address |
| --- | --- |
| Portal | http://localhost:5173 |
| Admin | http://localhost:5174 |
| API | http://localhost:8001 |
| Mailpit (captured email) | http://localhost:8025 (`IOT_MAILPIT_UI_PORT`) |
| MQTT over TLS (Devices overlay) | ssl://localhost:8883 |
| NATS monitoring | http://127.0.0.1:8222 (not published with the Devices overlay) |
| Storybook (when running) | http://localhost:6006 |

Infrastructure ports (Postgres, NATS) bind to `${IOT_DEV_BIND_ADDRESS:-127.0.0.1}`; set it to
`0.0.0.0` only when you mean to expose them. Postgres defaults to host port 15432
so it does not collide with a native Postgres, and
`./taskw doctor` fails when a configured port is held by a non-Docker process. The
device-facing MQTTS port and the portal, admin and API ports listen on all
interfaces so LAN hardware and demos work. Use one hostname (`localhost` or
`127.0.0.1`) consistently so session cookies are shared.

### Portal addresses

Billing accounts' branded addresses ([branding](../features/branding.md#portal-addresses))
are off in the dev stack. To try them:

1. Put `PORTAL_ADDRESSES=on` in the root `.env` and rebuild the API family and
   `portal`.
2. In the admin app turn **Branding** on for a billing account, give the brand a
   product name, and claim a name in **Billing accounts → Addresses**.
3. Open `http://<name>.localhost:5173`. Browsers resolve `*.localhost` to this machine
   without a hosts file.

Names are claimed under `localhost`. A real deployment's name calls the platform's API
host and shares its session cookie; browsers do not treat `acme.localhost` and
`localhost` as one site, so here the portal's nginx serves the API on the name's own
host instead (`PORTAL_ADDRESSES_SAME_ORIGIN`, set by the compose file). A sign-in at
`acme.localhost` is therefore separate from one at `localhost`. The cross-origin path
is covered by the API's tests and by a test deployment with real DNS.

To try a [custom domain](../features/branding.md#custom-domains), also put
`PORTAL_ADDRESSES_DNS_CHECK=off` in the root `.env`, turn **Custom domain** on for the
account, and add a name two levels under `localhost`, such as `portal.acme.localhost`,
in **Use your own domain**. With the DNS check off such a name is allowed to stand in
for a customer's domain and its record always counts as found, so **Check now** turns
it active. Open `http://portal.acme.localhost:5173`: the portal's nginx treats every
host but `localhost` and `127.0.0.1` as an address. The record lookup itself and
certificates need a test deployment with real DNS.

## Rebuild one service

After a change, rebuild only what it affects, from the checkout that has the change:

```sh
python3 tooling/dev/rebuild_stack.py --plan portal admin   # what it would do
python3 tooling/dev/rebuild_stack.py portal admin
```

[The command](../../tooling/dev/rebuild_stack.py) reads the overlays and env files from the
running containers, runs pending migrations with an API rebuild, keeps the replaced images
as `<image>:previous`, and waits until the new containers run. It refuses, and changes
nothing, when another session is rebuilding, when a setting would change, when the running
build holds work this checkout lacks, or when the database is ahead of this checkout.

Settings that are in none of the stack's env files go in `.local/stack.env` of the main
checkout, which it reads last. What each service was last built from is in
`.local/stack-builds.jsonl` there, with a snapshot of the checkout, uncommitted files
included, under the local ref `refs/stack-builds/<service>`.

| You changed | Rebuild |
| --- | --- |
| `apps/portal` | `portal` |
| `apps/admin` | `admin` |
| `packages/ui`, `packages/charts`, `packages/api-client`, `packages/auth`, `packages/workflow-editor` | `portal admin` |
| `apps/api-go` | `api`, which stands for every service with the API's image in `compose.app.yml`: `automation-worker`, `default-worker`, `alerts-worker`, `webhooks-worker`, `assistant-worker`, `reports-worker`, `scheduler`, plus `adapter-worker` with the adapter overlay |
| A migration in `apps/api-go/database/platform` | `api`: the command runs `api-migrate` and `api-role` with it |
| `contracts/openapi/openapi.json` | The services above: the image embeds the contract's hashes |
| `services/runtime` | `runtime` (it also builds `broker-admin` in release) |
| `services/adapters` | `adapter-manager` and `adapter-runtime-image` (adapter overlay) |

Then verify the change in the running app
([container verification skill](../../.agents/skills/local-container-verification/SKILL.md)).
Never run `docker compose down -v` or `demo:seed` to "fix" a stack.

## Working outside containers

- **Frontend hot reload**: `pnpm install --frozen-lockfile`, stop the matching
  container, then `pnpm --filter @iot-os/portal dev` (or `@iot-os/admin`). Both use
  strict ports. The portal reads `VITE_API_URL`; admin also reads `VITE_PORTAL_URL`.
  Changing a `VITE_` value in Docker needs an image rebuild.
- **Storybook**: `pnpm --filter @iot-os/storybook storybook` (port 6006).
- **API**: `node tooling/api-go/prebuild.mjs` (again after a change to the contract),
  then in `apps/api-go` `GOWORK=off go run . serve`; workers are
  `GOWORK=off go run . queue:work --queue=<name>`. It reads its settings from the
  environment: `DATABASE_URL`, `APP_KEY` and the others `compose.app.yml` and
  `compose.devices.yml` give the `api` service. The API and the runtime must share
  `DEVICE_RUNTIME_TOKEN`. Its rules and tests:
  [`apps/api-go/AGENTS.md`](../../apps/api-go/AGENTS.md).
- **Runtime**: `./taskw runtime:dev` runs `go run ./cmd/runtime` on `:8081`. It
  also needs `DEVICE_CONTROL_URL`, `DEVICE_DATABASE_URL`, `DEVICE_MQTT_CA_FILE` and
  `NATS_URL`.

Internal endpoints (runtime HTTP, NATS, broker management) belong on private
interfaces only.

## Stopping

`./taskw stack:down` and `./taskw deps:down` stop the services in their own Compose
files and keep volumes. For the Devices stack, run `docker compose … down` with the
same `--env-file` and `-f` options you started it with, so the runtime is included.
There is no reset task by design; never add `-v`.
