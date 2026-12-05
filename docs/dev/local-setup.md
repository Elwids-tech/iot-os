# Local setup

Everything runs in Docker Compose from source, with no bind mounts: rebuild a
service to see your change. Run commands from the repository root; this repo
prefixes shell commands with `rtk` (`rtk proxy …` for unfiltered output).

## Prerequisites

- **Required**: Docker with Compose, Git, `curl`, `tar`, a SHA-256 tool, OpenSSL,
  Node.js (for `devices:setup`), macOS or Linux.
- **For work outside containers**: the versions pinned in
  [`tooling/versions.env`](../../tooling/versions.env): Node 24 (package.json allows
  22.12–24), pnpm 11.19, PHP 8.4 with Composer 2.10, Go 1.27, plus Python 3 for
  simulators and tooling.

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

The API runs pending migrations on start but never seeds. On a **new, empty
database** only, create the demo accounts once:

```sh
devices_compose() {
  docker compose --env-file .env --env-file .local/devices/devices.env \
    -f deploy/compose/compose.dev.yml -f deploy/compose/compose.app.yml \
    -f deploy/compose/compose.devices.yml "$@"
}
devices_compose exec -T api php artisan db:seed --force
```

On an existing database, run the additive seeders instead
(`--class=PermissionSeeder`, `DevicePermissionSeeder`,
`DeviceProfilePermissionSeeder`). `DatabaseSeeder` updates its demo accounts and is
not an upgrade tool. Demo accounts and example devices:
[simulators and fixtures](simulators-and-fixtures.md).

## Choose a build of the API

The stack runs one build of the API: the PHP application (`apps/api`, the default) or
the Laravel Go application (`apps/api-go`, an experiment under
[spec 041](../../specs/041-laravel-go-api/spec.md) and
[ADR-057](../adr/ADR-057-laravel-go-api-build.md)). Never both. The Go build serves
sign-in, sign-out and the person's own account and nothing else: every other operation
of the contract answers `501` with `not_available_in_this_build`, so the portal signs
in on it and then shows errors. An account with two-step sign-in, or "Keep me signed
in", is refused the same way until that is ported.

```sh
IOT_API_BUILD=go ./taskw devices:up     # or stack:up
./taskw devices:up                      # back to PHP
```

`IOT_API_BUILD` (in the shell or in `.env`) adds
[`compose.api-go.yml`](../../deploy/compose/compose.api-go.yml), which builds the same
service names (`api`, the workers, `scheduler`) from
[`deploy/docker/api-go/Dockerfile`](../../deploy/docker/api-go/Dockerfile). Pass the
same value to every task of that stack (`devices:ps`, `devices:logs`, `devices:down`).
`./taskw doctor` names the build.

Before `up`, [`tooling/api-build`](../../tooling/api-build) reads the owner of the
database from the table `api_build`. When the build is changing it stops the other
build's API, workers and scheduler, runs the PHP migrations (`api-migrate`), creates
the Go application's database role (`api-go-role`, when going to Go), and runs the new
build's `api:claim`. The claim:

- waits up to a minute for the stopped processes' heartbeats to go stale;
- refuses while the other build has unfinished queued work, and names the queues. Let
  the work finish under the old build, or discard it with `IOT_API_CLAIM_CLEAR=1`;
- signs everyone out. Sessions are not shared between the builds.

`curl http://127.0.0.1:8001/health/build` shows the build that answers, the owner, and
how many operations it serves. Every response from a Go build carries
`X-Api-Build: go`.

The Go application connects as the role `iot_api_go`, which can read and write the
PHP tables and create tables only in the schema `api_go`. Its development password is
`IOT_API_GO_DB_PASSWORD` (`iot_api_go_dev_only` unless `.env` sets it; letters, digits,
`-` and `_` only, since it is part of a URL). For a database outside the stack, create
the role once as the database's owner, after the PHP migrations:

```sh
DATABASE_URL=postgres://owner@db.example.test/iot_os API_GO_DB_PASSWORD=... \
  tooling/api-go/ensure-db-role
```

With the adapter overlay, add
[`compose.adapters.api-go.yml`](../../deploy/compose/compose.adapters.api-go.yml) after
`compose.adapters.yml` by hand, so `adapter-worker` runs the Go build too.

Tests and the application's own rules: [`apps/api-go/AGENTS.md`](../../apps/api-go/AGENTS.md).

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

After a change, rebuild only what it affects and keep the stack's existing env
files, overlays and volumes:

```sh
rtk proxy docker compose --env-file .env --env-file .local/devices/devices.env \
  -f deploy/compose/compose.dev.yml -f deploy/compose/compose.app.yml \
  -f deploy/compose/compose.devices.yml \
  up -d --build --no-deps portal admin
```

| You changed | Rebuild |
| --- | --- |
| `apps/portal` | `portal` |
| `apps/admin` | `admin` |
| `packages/ui`, `packages/charts`, `packages/api-client`, `packages/auth`, `packages/workflow-editor` | `portal admin` |
| `apps/api` | `api` and every service built from the API image in `compose.app.yml` (`automation-worker`, `default-worker`, `alerts-worker`, `webhooks-worker`, `assistant-worker`, `scheduler`), plus `adapter-worker` with the adapter overlay |
| `apps/api-go`, or (on a Go build) a PHP migration or `contracts/openapi/openapi.json` | The same services as `apps/api`, with `-f deploy/compose/compose.api-go.yml` after the stack's other files. The image embeds the newest PHP migration's name and refuses to start on a database that has run a different one |
| `services/runtime` | `runtime` (it also builds `broker-admin` in release) |
| `services/adapters` | `adapter-manager` and `adapter-runtime-image` (adapter overlay) |

A full `up` also runs `api-migrate`, a one-shot service that applies the PHP
migrations and exits; it shows as `Exited (0)` in `docker compose ps -a`, which is
its healthy state.

Before rebuilding, check how the running stack was started (the env files and
overlays may differ from the above) and preserve them
([gotchas](gotchas.md#local-stack)). Then verify the change in the running app
([container verification skill](../../.agents/skills/local-container-verification/SKILL.md)).
Never run `docker compose down -v`, `migrate:fresh` or demo seeders to "fix" a
stack.

## Working outside containers

- **Frontend hot reload**: `pnpm install --frozen-lockfile`, stop the matching
  container, then `pnpm --filter @iot-os/portal dev` (or `@iot-os/admin`). Both use
  strict ports. The portal reads `VITE_API_URL`; admin also reads `VITE_PORTAL_URL`.
  Changing a `VITE_` value in Docker needs an image rebuild.
- **Storybook**: `pnpm --filter @iot-os/storybook storybook` (port 6006).
- **API**: configure `apps/api/.env` from `apps/api/.env.example`, including the
  `DEVICE_*` settings; the API and runtime must share `DEVICE_RUNTIME_TOKEN`.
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
