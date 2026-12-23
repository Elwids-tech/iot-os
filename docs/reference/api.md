# API surface

The API ([`apps/api-go`](../../apps/api-go)) is the only public API
([ADR-002](../adr/ADR-002-laravel-control-plane.md)). Its routes are one table,
[`routes/api.go`](../../apps/api-go/routes/api.go) (all under `/api`). The
[contract](#contract) describes `/api/v1` and `/api/integration/v1` operation by
operation; the TypeScript client [`packages/api-client`](../../packages/api-client) is
still written by hand. Feature pages document endpoints in detail; this page maps the
groups.

## Contract

[`contracts/openapi/openapi.json`](../../contracts/openapi) is the OpenAPI 3.1
description of every operation under `/api/v1` and `/api/integration/v1`
([ADR-016](../adr/ADR-016-public-api-contract.md)). `/api/internal` and the routes
outside `/api` are not in it. Each operation states its parameters and path
constraints, request body, status codes, security scheme (`session` or
`applicationToken`), `x-audience`, integration abilities, organization scoping,
platform permission and rate limits
([extensions](../../specs/001-openapi-contract/contracts/openapi-extensions.md)).

- **Written by hand.** Change it in the same commit as the route, then run
  `node tooling/contracts/check-openapi.mjs --write`, which puts the file in its one
  order and checks it. Routes outside the contract are listed in
  `contracts/openapi/unlisted-routes.json`.
- **Pending bodies.** Operations marked `x-schema-status: pending` have open success
  bodies; everything else about them is described. None may be added: a new operation
  needs a described response.
- **Checked in CI.** `check-openapi.mjs --base origin/main` fails on a reference that
  does not resolve, a repeated `operationId`, an undescribed body or a newly pending
  operation.
- **Real responses are checked.** The Go tests hold every response they receive to the
  contract ([`conformance.go`](../../apps/api-go/tests/conformance.go)).
  `node tooling/api-conformance.mjs --report`, run after them, fails when an operation is
  not served or a documented success status was never received. Each served operation is
  listed with a hash of its contract in
  [`ported.json`](../../apps/api-go/conformance/ported.json) (`--hash <id>` prints it). More in
  [testing](../dev/testing.md).

## Route groups

| Prefix | Who calls it | Authentication | Details |
| --- | --- | --- | --- |
| `/api/v1/auth/*`, `/api/v1/me` | Portal, admin | Session | [access](../features/access.md#signing-in) |
| `/api/v1/invitations/{token}` | Invitees | None (token in path) | [access](../features/access.md#in-the-portal) |
| `/api/v1/portal/runtime-config.js`, `/api/v1/portal/manifest.webmanifest`, `/api/v1/portal/icons/{name}` | The portal's web server, for a host that is a billing account's portal address | None | [branding API](branding-api.md#what-a-host-learns-before-the-portal-starts) |
| `/api/v1/organizations/{organization}/…` | Portal | Session + organization membership ([`access.go`](../../apps/api-go/domain/access/access.go): 404 unknown, 403 non-member) + permission | Per domain, below |
| `/api/v1/admin/…` | Admin | Session + `PlatformAdministration.*` | [access](../features/access.md#platform-administration) |
| `/api/v1/admin/tickets/…` | Admin | Session + super administrator | [support tickets](../features/support.md#api) |
| `/api/v1/units`, `/api/v1/notifications/…` | Portal | Session | Unit catalogue; personal email preferences and event log |
| `/api/integration/v1/organizations/{organization}/…` | External applications | Application bearer token with the route's ability ([`token.go`](../../apps/api-go/domain/integrations/token.go)) | [integrations](../features/integrations.md#integration-api) |
| `/api/internal/devices/…` | The runtime | `DEVICE_RUNTIME_TOKEN` bearer | [events](events.md) |
| `/api/internal/notifications/…` | Alertmanager, watchdog | `NOTIFICATION_INGEST_TOKEN` bearer | [alerts](../features/alerts.md#monitoring-ingest) |
| `/api/internal/adapters/events` | Tenant adapter runtimes | `X-Adapter-Tenant` + per-tenant runtime token | [adapters](../features/adapters.md) |
| `/up` | Load balancers | None | Liveness |
| `/health/ready` | Monitoring | None (404 unless operations are enabled) | Database and runtime readiness |
| `/internal/ops/metrics` | Prometheus | `IOT_METRICS_TOKEN` bearer | Operations metrics; blocked at public ingress |

### Organization routes by domain

| Path segment | Package under `domain` | Feature |
| --- | --- | --- |
| `devices`, `device-onboardings`, `sites`, `settings/timezone`, `sparkplug-connections`, `gateways`, `discovery-candidates`, `telemetry-captures`, `runtime-status` | `devices`; `entities` for `sites` and `settings/timezone` | [devices](../features/devices.md#api) |
| `device-move-targets`, `device-moves` | `devicemoves` | [spec 031 contract](../../specs/031-move-devices-within-account/contracts/platform-api.md) |
| `device-profiles` | `profiles` | [device profiles](../features/device-profiles.md#api) |
| `device-adapters`, `device-adapter-profiles` | `adapters` | [adapters](../features/adapters.md#api-and-permissions) |
| `workflows`, `workflows/dag/…` | `devices` | [automation](../features/automation.md#api) |
| `alerts` | `devices` | [alerts](../features/alerts.md#api) |
| `location-bindings`, `location-map/query`, `geofences` | `geospatial` | [automation](../features/automation.md#geofences-and-location) |
| `dashboards`, `dashboard-share-targets` | `dashboards` | [dashboards](../features/dashboards.md#api) |
| `applications` | `integrations` | [integrations](../features/integrations.md#managing-applications) |
| `assistant`, `help` | `assistant`, `help` | [assistant](../features/assistant.md#api) |
| `members`, `roles`, `role-permissions`, `invitations`, `administration` | `administration` | [access](../features/access.md#api) |
| `tickets` | `tickets` | [support tickets](../features/support.md#api) |
| `context` | `administration` | Organization capabilities for the UI |
| `overview` | `devices` | Home page counts |

## Conventions

- **Identifiers.** Resources are addressed by UUID in paths and payloads; route
  constraints reject malformed UUIDs with 404. Users are the exception: integer
  ids ([ADR-013](../adr/ADR-013-integer-user-ids.md)).
- **Tenancy.** Every organization route resolves the organization from the path
  and checks membership before any permission. A resource from another
  organization returns 404.
- **Optimistic concurrency.** Editable documents carry `revision` or
  `draft_revision`; a stale write returns 409 and changes nothing.
- **Asynchronous operations.** Anything the runtime must apply (device lifecycle,
  workflow deployment, adapter deployment, geofence activation) returns 202 with an
  operation the client polls; a client-supplied operation or request UUID makes
  retries idempotent, and reusing it for a different request returns 409.
- **Errors.** 401 unauthenticated, 403 forbidden, 404 not found or not visible, 409
  conflict, 422 validation (field errors), 429 rate limited with `Retry-After`, 503
  runtime unavailable.
- **Pagination.** `page` and `per_page` (usually up to 100), returning
  `{data, meta: {current_page, last_page, total}}`; some feeds use opaque cursors.
- **Capabilities.** `GET /api/v1/me` and the organization context return
  capability flags the UI uses to show or hide features. They are hints; the API
  enforces permissions itself.
- **Rate limits.** Sign-in (5/min per account and address, 30/min per address),
  password recovery, invitations, onboarding, telemetry captures, assistant
  messages, adapter tests and deploys, application management (30/min) and the
  integration API (60/min per application, 240/min per IP) are throttled per route.
  The contract lists each operation's limits in `x-rate-limits`.

## Internal runtime API

The runtime serves its own internal HTTP API on `IOT_RUNTIME_HTTP_ADDRESS`
(default `:8081`) ([`internal/app/http.go`](../../services/runtime/internal/app/http.go)).
`/health/live` and `/health/ready` are open; everything under `/internal/` needs
the `DEVICE_RUNTIME_TOKEN` bearer: measurements (latest, latest batch, history,
records, state history, increase), the telemetry stream (`/internal/telemetry/stream`,
server-sent events relayed by the API), telemetry captures, configuration validation and command checks,
location resolve/read/map, rule and workflow compile, simulate and execution, DAG
registry, compile, simulate, execution, timeline and health, committed-telemetry
status, `/internal/status` and checkpoint rebaseline. Only the API
([`runtime.go`](../../apps/api-go/support/runtime/runtime.go))
calls it. Never expose it publicly.
