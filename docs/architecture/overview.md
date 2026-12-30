# Architecture overview

IoT OS is a multi-tenant industrial IoT platform. Organizations register
devices, describe them with versioned device profiles, receive their telemetry
over Sparkplug B, store and chart it, control devices with confirmed commands,
automate on live data, raise alerts, and expose data to external applications.

This page describes the system as built. Terms are defined in the
[glossary](glossary.md); decisions are in the [ADRs](../adr/README.md).

## The core rule

> The API owns intent: definitions, authorization, AI orchestration and the
> public contract. The runtime executes activated definitions in the data plane.

Both are Go programs: the API is [`apps/api-go`](../../apps/api-go), the runtime
[`services/runtime`](../../services/runtime).

Principles that follow from it and hold in the code today:

1. **Immutable versions, explicit activation.** Profiles publish immutable
   artifacts; devices run immutable configuration snapshots; workflows run
   immutable deployment snapshots; adapters deploy immutable revisions. Editing
   creates a new draft. Nothing becomes live until someone activates it and the
   runtime acknowledges it.
2. **Desired and applied state are separate.** The API records what should run;
   the runtime reports what does run. Both sides fence work by generation
   ([ADR-014](../adr/ADR-014-control-plane-data-plane-http-integration.md)).
3. **The runtime never asks the API how to process a message.** Definitions are pushed
   to the runtime; telemetry keeps flowing while the API is briefly down.
4. **Clients only talk to the API.** The portal, admin, SDK and assistant never
   reach the database, NATS, the broker or the runtime directly.
5. **Tenant identity comes from the authenticated connection, never the payload.**
   Broker credentials are scoped to an organization's Sparkplug group; adapter
   ingress brokers are per tenant ([ADR-010](../adr/ADR-010-per-tenant-adapter-runtimes.md)).
6. **Protocol details stay at the edge.** Sparkplug groups and edge nodes are
   source addresses, not the domain model; a device is a platform record bound to
   a source by its configuration.
7. **AI is optional and never bypasses authorization.** Assistant tools call the
   same domain services as the UI under the user's permissions; writes become
   proposals that a person reviews; deployment, publication and device commands
   are never assistant actions ([assistant](../features/assistant.md)).
8. **Uncertainty is shown, not hidden.** Missing data is unknown, not zero;
   stale values are labelled; a command that may have been sent is "uncertain"
   and is never resent automatically.

## System context

```mermaid
flowchart LR
    users["Tenant users<br/>(browser)"]
    admins["Platform administrators<br/>(browser)"]
    devices["Sparkplug B devices<br/>and gateways"]
    vendor["Vendor MQTT devices<br/>(native payloads)"]
    apps["External applications<br/>(integration API, webhooks)"]
    iot["IoT OS"]
    smtp["SMTP provider"]
    ai["AI provider<br/>(OpenAI or Anthropic, optional)"]

    users -->|HTTPS| iot
    admins -->|HTTPS| iot
    devices -->|MQTT over TLS| iot
    vendor -->|MQTT over TLS| iot
    apps -->|HTTPS, bearer token| iot
    iot -->|signed webhooks| apps
    iot -->|alert, invitation and reset email| smtp
    iot -->|assistant requests| ai
```

## Containers

```mermaid
flowchart TB
    subgraph clients["Browsers"]
        portal["Portal SPA<br/>apps/portal"]
        admin["Admin SPA<br/>apps/admin"]
    end

    subgraph control["Control plane (apps/api-go)"]
        api["API<br/>/api/v1, /api/integration/v1"]
        workers["Workers<br/>automation, alerts, webhooks,<br/>assistant, reports, device-adapters, scheduler"]
    end

    subgraph data["Data plane (services/runtime)"]
        runtime["Runtime<br/>Sparkplug, storage, rules, DAGs,<br/>commands, queries"]
        nats[("NATS JetStream<br/>used only by the runtime")]
    end

    db[("PostgreSQL + TimescaleDB<br/>public and api_go schemas: API<br/>device_runtime schema: runtime")]
    broker["MQTT broker<br/>Mosquitto"]
    brokeradmin["broker-admin"]

    subgraph adapters["Device adapters (optional)"]
        manager["adapter-manager"]
        tenant["Per tenant:<br/>Mosquitto ingress + Node-RED"]
    end

    portal & admin -->|session cookie| api
    api --- workers
    api & workers --> db
    api -->|internal HTTP, bearer| runtime
    runtime -->|claim outbox, post events| api
    runtime <--> nats
    runtime --> db
    runtime <-->|Sparkplug B| broker
    api -->|credentials and ACLs| brokeradmin --> broker
    workers -->|deploy| manager --> tenant
    tenant -->|Sparkplug B| broker
```

| Container | Code | Notes |
| --- | --- | --- |
| Portal | [`apps/portal`](../../apps/portal) | Tenant app: devices, profiles, dashboards, automations, alerts, integrations, settings |
| Admin | [`apps/admin`](../../apps/admin) | Platform administration: organizations, users, roles, permission ceilings, billing accounts, plans and invoices, portal addresses, the activity log, retention, the assistant and support tickets |
| API | [`apps/api-go`](../../apps/api-go) | Go, on the Laravel framework for Go (`go.laravel.com`). Code is organized by domain under `domain`; routes are in `routes/api.go` |
| Workers | The API's image, running its [commands](../../apps/api-go/commands) | `automation:work`, `integrations:webhooks-work`, `queue:work` for `alerts`, `assistant`, `reports`, `device-adapters`, `default`; `schedule:work` in release ([`compose.app.yml`](../../deploy/compose/compose.app.yml), [`deploy/release/compose.yml`](../../deploy/release/compose.yml)) |
| Runtime | [`services/runtime`](../../services/runtime) | One process (`cmd/runtime`); only one is active (Postgres advisory lock), and a second started as a standby waits for the lock |
| broker-admin | [`services/runtime/cmd/broker-admin`](../../services/runtime/cmd/broker-admin) | Applies credentials and ACLs to Mosquitto Dynamic Security ([ADR-019](../adr/ADR-019-mosquitto-only-broker.md)) |
| Adapters | [`services/adapters`](../../services/adapters) | adapter-manager plus per-tenant runtimes ([adapters](../features/adapters.md)) |
| Database | TimescaleDB 2.29 on PostgreSQL 17 | The API owns `public` (the platform's records, [migrated](../../apps/api-go/database/platform/platform.go) by `platform:migrate`) and `api_go` (its sessions, cache and queue, migrated by `migrate`); the runtime owns `device_runtime` (telemetry, latest state, outboxes, rule and DAG state) |
| NATS | JetStream | Four streams, created and consumed only by the runtime ([events](../reference/events.md#nats-jetstream)) |

## Key flows

### Telemetry: device to chart

```mermaid
sequenceDiagram
    participant D as Device / gateway
    participant B as MQTT broker
    participant R as Runtime
    participant J as JetStream
    participant DB as TimescaleDB
    participant A as API
    participant P as Portal

    D->>B: NBIRTH / DBIRTH, then NDATA / DDATA (spBv1.0/<group>/...)
    B->>R: subscription per broker connection
    R->>R: session, alias and sequence checks; map metrics to parameters;<br/>conversions, validation, calculations
    R->>J: IOT_DEVICE_TELEMETRY
    J->>R: devices-storage consumer
    R->>DB: observations, latest values, diagnostics + committed-telemetry outbox (one transaction)
    R->>J: IOT_COMMITTED_TELEMETRY (relay)
    P->>A: poll latest / history
    A->>R: GET /internal/measurements/...
    R->>DB: query
```

Only good-quality readings become observations; invalid readings are stored as
diagnostics and keep the last valid value visible but marked
([devices](../features/devices.md#measurements-and-history)).

### Activation: intent to running configuration

1. A user activates a device (or a workflow). The API writes an immutable
   snapshot, bumps the generation, sets the desired pointer and writes a
   `device_outbox` row in one transaction.
2. The runtime claims the row over internal HTTP, applies it, then acknowledges
   the claim ([ADR-043](../adr/ADR-043-runtime-applies-control-messages-from-the-claim.md)).
3. The runtime reports `device.applied.v1` (or `device.failed.v1`) through its
   own outbox and `POST /api/internal/devices/events/batch`.
4. The API moves the applied pointer only for the matching generation and
   operation. The UI shows "pending" until then.

Commands, workflow deployments and broker-connection changes use the same path
([ADR-014](../adr/ADR-014-control-plane-data-plane-http-integration.md)).

### Automation: telemetry to action

1. The runtime's `workflow-evaluator-v1` consumer reads committed telemetry and
   evaluates geofence rules (v1) and DAGs (v2) in one transaction with their
   state, timers and checkpoint ([automation](../features/automation.md)).
2. Geofence rules emit transitions; DAGs emit action intents. Both reach the API
   as runtime events.
3. The API projects transitions into alert episodes. `automation-worker`
   re-authorizes each DAG intent (deployment, grants, stop switch, rate limits)
   and then raises an alert, journals an integration event or sends a command
   through the normal command pipeline.
4. Alert episodes queue email on the `alerts` worker and append to the
   integration event journal, which `webhooks-worker` delivers
   ([alerts](../features/alerts.md), [integrations](../features/integrations.md)).

### Vendor device through an adapter

A vendor device publishes its own JSON to its tenant's ingress broker; the
tenant's Node-RED runtime runs the decoder in QuickJS and republishes the result
as Sparkplug B to the platform broker; from there it is an ordinary Sparkplug
source ([adapters](../features/adapters.md)).

## Deployment shapes

| Shape | What runs | Docs |
| --- | --- | --- |
| Local development | Compose: `compose.dev.yml` (infrastructure) + `compose.app.yml` (API, workers, portal, admin) + `compose.devices.yml` (TLS broker and the runtime) | [local setup](../dev/local-setup.md) |
| Single-node release | Compose with Caddy, digest-pinned images and `tooling/release/manage.py` | [release](../ops/release.md) |
| Two-server pilot | Release profile with the database on a second host over WireGuard | [pilot](../ops/pilot.md) |

## What was not built

The August 2026 plan ([archived](../archive/2026-10/plan/architecture/target-architecture.md))
described more than exists. Not built:

- **Canonical JSON ingestion.** There is no native MQTT JSON or HTTP JSON ingestion
  path and no `iot.telemetry.v1` envelope. The runtime ingests **only Sparkplug
  B**; adapters translate vendor payloads into Sparkplug.
- **Node-RED protocol adapters** for CoAP. Adapters read MQTT, webhooks, polled HTTP
  APIs ([spec 020](../../specs/020-http-adapter-sources/spec.md)) and OPC UA servers
  ([spec 038](../../specs/038-opc-ua-connector/spec.md)).
- **Definition-activation events.** No `definition.activated.v1` envelope and no
  artifact store; definitions travel inline
  ([ADR-014](../adr/ADR-014-control-plane-data-plane-http-integration.md)).
- **A `packages/contracts` package** or generated cross-language types. Contracts
  are JSON Schemas and fixtures under [`contracts/`](../../contracts/README.md).
- **Generated API clients.** The OpenAPI description
  ([`contracts/openapi`](../../contracts/openapi)) is written by hand and checked in
  CI against the API's responses; `packages/api-client` and the SDK types are still hand-written
  ([API reference](../reference/api.md#contract)).
- **Realtime push.** No WebSockets; the portal polls.
- **`packages/agent-ui`** (AI agents reach the platform through `/mcp`; see
  [agents](../features/agents.md)), the `platformctl` installer (release
  uses `manage.py`), Helm/Kubernetes, ClickHouse, Airflow, Neo4j, an edge
  runtime, high availability or more than one runtime instance.
- Redis and object storage. Sessions, cache and queues use the database or files.

Future options are in the [roadmap](../roadmap.md).
