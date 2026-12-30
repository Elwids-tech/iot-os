# IoT OS documentation

Start with the [architecture overview](architecture/overview.md) and the
[glossary](architecture/glossary.md), then [local setup](dev/local-setup.md).

The code is the source of truth. These docs describe current behaviour and link to
the code; when they disagree, fix the doc. Decisions change only through a new
[ADR](adr/README.md). Planned work lives in the [roadmap](roadmap.md) and, from now
on, in Spec Kit specs under `specs/` with the project constitution at
`.specify/memory/constitution.md`.

## Architecture

- [Overview](architecture/overview.md): the core rule, containers, key flows, what was not built
- [Glossary](architecture/glossary.md)
- [Architecture decision records](adr/README.md)

## Features

- [Devices](features/devices.md): sources, onboarding, configuration, measurements, commands, telemetry viewer, retention
- [Hierarchy](features/hierarchy.md): sites, areas, lines and other places; types and presets, placements and points, groups, history
- [Device profiles](features/device-profiles.md): parameters, revisions, units, conversions, calculations
- [Device adapters](features/adapters.md): vendor MQTT devices through per-tenant runtimes
- [Embedded SDK](features/embedded-sdk.md): the C library gateway and device firmware use to speak Sparkplug B
- [Dashboards](features/dashboards.md): panels, charts, access and sharing
- [Reports](features/reports.md): management reports, their figures, issuing and the PDF
- [Automation](features/automation.md): DAG automations, geofences, location
- [Alerts and notifications](features/alerts.md): episodes, email, event log
- [Integrations](features/integrations.md): applications, integration API, event feed, webhooks, SDK
- [Assistant and help](features/assistant.md)
- [AI agents](features/agents.md): connect Claude and other MCP clients, switches, connections
- [Platform features](features/platform-settings.md): what a super administrator turns on or off in the admin app
- [Sign-in apps](features/sign-in-apps.md): other applications sign people in with their account here (OpenID Connect)
- [Access](features/access.md): sign-in, organizations, roles, permission ceilings, platform administration
- [Portal on phones](features/portal-on-phones.md): pages that work at phone width, the filter sheet, what stays desktop-only, installing the portal as an app, offline behaviour, updates
- [Billing](features/billing.md): plans, allowances and usage, invoices, card payments and trials for billing accounts
- [Branding](features/branding.md): a billing account's product name, logo and icon, an organization's logo, image rules
- [Support tickets](features/support.md): bug reports, feature requests and improvements, the team's queue
- [Activity log](features/activity-log.md): the audit trail of who changed what, and the admin timeline

## Reference

- [API surface](reference/api.md)
- [Branding API](reference/branding-api.md): brands, portal addresses and what a host learns before the portal starts
- [Events and messaging](reference/events.md): JetStream, control messages, runtime events, committed telemetry, integration events
- [Sparkplug B](reference/sparkplug.md)
- Contracts: [`contracts/`](../contracts/README.md)

## Development

- [Local setup](dev/local-setup.md)
- [Testing](dev/testing.md)
- [Simulators and fixtures](dev/simulators-and-fixtures.md)
- [Runtime](dev/runtime.md): rules for new runtime code, measuring a restart and what one instance carries
- [Design system](dev/design-system.md)
- [Spec-driven development](dev/specs.md) (Spec Kit, the [constitution](../.specify/memory/constitution.md), `specs/`)
- [Docs site](dev/docs-site.md): the platform's landing page and developer docs, how they're generated and checked
- [Gotchas](dev/gotchas.md)

## Operations

- [Release](ops/release.md): single-node deployment, upgrades, backups and restore
- [Pilot environment](ops/pilot.md)
- [Monitoring](ops/monitoring.md)
- [Card payments](ops/billing-payments.md): Stripe keys, the webhook endpoint, test mode
- [MQTT broker](ops/broker.md)
- [Docs site](ops/docs-site.md): publishing to GitHub Pages, DNS, and updating the hosted commit
- [Incident runbook](ops/incident-runbook.md)

## Hardware

- [ESP32 starter bench](hardware/esp32-starter-bench.md): the ESP32 firmware starter
  with an AI coding agent, an RS-485 transceiver and a Modbus sensor
- [RT1050 gateway bench](hardware/rt1050-evkb.md): the NXP i.MX RT1050 starter as an
  Ethernet gateway polling Modbus RTU, with the Modbus simulator and the modem template
- [Waveshare RGB and audio alarm board](hardware/waveshare-audio-board.md)

## Planning and history

- [Roadmap](roadmap.md)
- [Archive (October 2026)](archive/2026-10/README.md): unmaintained plans and records from the first build

## Repository map

| Path | What it is |
| --- | --- |
| [`apps/api-go`](../apps/api-go/AGENTS.md) | Laravel Go control plane: public, integration and internal APIs, workers, assistant. Domain code in `domain/<name>`, routes in `routes/api.go`, the schema in `database/platform` |
| [`apps/portal`](../apps/portal) | Tenant React app (Vite) |
| [`apps/admin`](../apps/admin) | Platform administration React app |
| [`apps/storybook`](../apps/storybook) | Design-system gallery |
| [`apps/atlas`](../apps/atlas/README.md) | Interactive architecture map: zoomable diagrams with walkthroughs (prototype) |
| [`apps/vertical-demo`](../apps/vertical-demo/README.md) | Sample external app built only on the integration SDK |
| [`apps/docs`](../apps/docs) | The platform's public landing page and developer docs: Astro and Starlight, published to GitHub Pages ([docs site](dev/docs-site.md)) |
| [`services/runtime`](../services/runtime) | Go data plane (`cmd/runtime`), plus `cmd/broker-admin` and `cmd/committed-consumer` |
| [`services/adapters`](../services/adapters) | adapter-manager and the per-tenant Node-RED runtime image |
| [`packages/ui`](../packages/ui/README.md) | `@iot-os/ui` design-system kit |
| [`packages/charts`](../packages/charts) | `@iot-os/charts`, ECharts wrapper and option builders |
| [`packages/api-client`](../packages/api-client) | Hand-written TypeScript client for the API |
| [`packages/auth`](../packages/auth) | Shared account pages: password recovery, invitations, two-step sign-in, passkeys and identity confirmation |
| [`packages/workflow-editor`](../packages/workflow-editor) | React Flow automation editor |
| [`packages/integration-sdk`](../packages/integration-sdk/README.md) | Server-side SDK for the integration API |
| [`contracts`](../contracts/README.md) | JSON Schemas, golden fixtures and the pinned Sparkplug protobuf shared by the API, the runtime and TypeScript |
| [`deploy/compose`](../deploy/compose/README.md) | Development Compose files and overlays |
| [`deploy/release`](../deploy/release) | Release Compose files, Caddy, broker and monitoring config |
| [`deploy/docker`](../deploy/docker) | Dockerfiles per image |
| [`deploy/monitoring`](../deploy/monitoring) | Local monitoring configuration |
| [`deploy/ansible`](../deploy/ansible) | Release host provisioning |
| [`tooling`](../tooling/README.md) | Bootstrap, doctor, test harnesses, verification scripts, simulators, release and monitoring tools |
| [`firmware/sdk`](../firmware/sdk/README.md) | The embedded SDK: portable C Sparkplug B library, ports, desktop simulator (MIT) |
| [`firmware/waveshare-audio`](../firmware/waveshare-audio) | ESP-IDF firmware for the Waveshare board |
| `docs` | This documentation. In-product help lives in [`apps/api-go/resources/help`](../apps/api-go/resources/help) |
