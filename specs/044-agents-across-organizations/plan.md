# Implementation Plan: Agent Connections Across Organizations (Spec 044)

> Written while the API had two builds. Since [ADR-065](../../docs/adr/ADR-065-php-retired.md)
> there is one, in Go: migrations go in `apps/api-go/database/platform`, and operations in
> `contracts/openapi/openapi.json`.

**Branch**: `feat/044-agents-across-organizations` | **Date**: 2026-12-21 | **Spec**: [spec.md](spec.md)

**Input**: spec 044. The owner settled the one open question on 2026-12-21: a super
administrator's agent reaches every organization they can open.

## Summary

A connection gains a **reach**: one organization (`organization`, today's behaviour), the
person's organizations (`member`), or every organization for a super administrator
(`platform`). On a wider connection every tool takes `organization_uuid`, and each call
resolves and checks that organization before the tool runs. Administrators see wider
connections that concern their organization, and their disconnect becomes a stop for
that organization only. Go build only (ADR-060); PHP gets a schema migration and a guard.
Decision record: [ADR-063](../../docs/adr/ADR-063-agent-connections-across-organizations.md).

## Technical Context

**Language/Version**: Go 1.27 (`apps/api-go`, Laravel Go), PHP 8.4 / Laravel 13 (schema
migration and the guard only), TypeScript / React 19 (portal)

**Primary Dependencies**: existing only

**Storage**: `agent_connections.reach`, nullable `organization_id`; new
`agent_connection_stops`; nullable `agent_activity.organization_id`
([data-model.md](data-model.md))

**Testing**: Go feature tests on PostgreSQL (`apps/api-go/tests/feature`), PHP feature
tests for the guard and listing, Vitest and Playwright (mocked API, axe) for the portal,
then [quickstart.md](quickstart.md) on the rebuilt stack

**Constraints**: connections made before the release answer byte for byte as before
(SC-004); one more indexed lookup per call (SC-005)

**Scale/Scope**: 3 pull requests; 1 PHP migration; 2 new operations; 1 new tool;
about 4 portal components

## Constitution Check

| Principle | Status |
| --- | --- |
| I. Laravel owns intent | Pass. The control plane decides every call; nothing reaches the runtime. |
| II. Immutable versions | Not affected. |
| III. Tenant isolation | Pass, and the centre of the design. The organization still comes from the credential: the connection's reach decides which organizations it may name, and membership (or super administrator status) is checked on every call before permission. A tool's argument only chooses among organizations the credential already reaches, as a portal URL chooses among a session's. Tests prove a call never reads, prepares or records outside the organization it named, for members and super administrators. Recorded as an amendment of spec 004 FR-016 in ADR-063. |
| IV. Contracts first | Pass. New operations under `go_operations`; changed connection rows through the PHP export and the supplement; `packages/api-client` in the same PR; the new tool in `contracts/agents/go-tools.json`. |
| V. AI proposes, people approve | Pass. No new write; a proposal stays in one organization. |
| VI. Show uncertainty | Pass. Lists say which organizations are switched off; results name their organization. |
| VII. Messaging | Not affected. |
| VIII. One design system | Pass. The connect page uses the kit's `ChoiceCard`, `SearchableSelect` and `Alert`; lists stay `DataTable`; states use `Status`. |
| IX. Verified where it runs | Pass. Quickstart on the rebuilt Go stack, then on the pilot during its Go trial. |

## Design

### Schema (PHP migration `2026_12_21_000100_agent_connections_reach.php`)

As [data-model.md](data-model.md). No PHP model. The Go role may read and write the new
table as it does the others in `public`.

### PHP build (guard only, ADR-060 "fixes a deployment that runs it needs")

- `AuthenticateAgent`: a connection whose reach is not `organization` gets the JSON-RPC
  refusal "This connection covers several organizations, which this version of the
  platform does not serve. Connect again and choose one organization."
- `ConnectionController::present`: `reach`, `stopped_in: []`, a null `organization`.
  `index` is unchanged (it lists only rows with this organization).
- `ConnectionRevoker`, `OrganizationDeletion`: unchanged; they match on
  `organization_id`, which wider rows do not carry.

### Go build

- `domain/agents/reach.go` (new): `reachable(ctx, call, organization)` and
  `reachableList(ctx, call)` as the data model's rule, one query each.
- `McpAgent`: loads the connection with a left join; for `organization` reach it keeps
  today's checks and messages; for wider reach it checks the deployment, the expiry and
  the rate limit, and leaves the organization to each call.
- `agentCall`: the connection's reach; `organizationID`, `organizationUUID`,
  `organizationName` and `timezone` are set per tool call on a wider connection.
- `runTool`: on a wider connection, take `organization_uuid` out of the arguments,
  resolve it (or the single reachable one), refuse with `organization_required` or
  `not_found`, then run as today. The result adds `organization`. Activity rows carry the
  resolved organization, or none.
- `listTools`: adds `organization_uuid` to each listed schema and lists
  `list_organizations` on wider connections only. `instructions` has a wider variant
  ([contracts/mcp.md](contracts/mcp.md)).
- Consent: `ConsentCurrent` lists the organizations the person can open
  (`organizations.Openable`: every one for a super administrator). `ConsentApprove`
  accepts any of them. New `ConsentApproveAll`.
- Connections: `ConnectionMine` presents reach and stops; `ConnectionIndex`,
  `ConnectionDisconnect` and `ConnectionActivity` find wider connections that concern the
  organization; disconnect inserts a stop and audits `agents.connection_revoked` with
  `stopped_here_only: true`; new
  `ConnectionActivityMine`.

### Portal

- `/connect`: a choice between **All my organizations** (preselected when more than one
  is available) and **One organization** with the existing searchable select. Under
  **All**, the reachable organizations are listed; for a super administrator, an alert
  says it means every organization on the platform with agent access on, now or later.
- Settings → AI apps: **Your connections** shows the reach ("All your organizations",
  "Every organization" or the name) and where it was stopped; activity shows the
  organization of each call. **Connections to this organization** shows wider
  connections with this organization's last use; disconnect wording says it stops the
  agent here only.
- The review page of spec 004 User Story 5 (T093, T080) ships in the same pull request,
  because applying what an agent prepares needs it and the owner wants that end to end.

## Delivery

1. **Documents**: this spec, plan, data model, contracts, quickstart, ADR-063, roadmap.
2. **Server**: the migration, the PHP guard and listing, the Go build's reach, tools,
   consent and connections, contract and `packages/api-client`, with tests.
3. **Portal**: the connect page, Settings → AI apps, the review page (spec 004 T093 and
   T080), e2e with axe, `docs/features/agents.md`.

PR 3 needs PR 2's contract. Each merges when its checks pass and its quickstart steps run
on the rebuilt stack. The pilot gets PRs 2 and 3 together in one ship.

## Project Structure

```text
specs/044-agents-across-organizations/
├── spec.md, plan.md, data-model.md, quickstart.md, tasks.md
├── contracts/api.md, contracts/mcp.md
└── checklists/requirements.md
apps/api/database/migrations/2026_12_21_000100_agent_connections_reach.php
apps/api/app/Domain/Agents/Http/Middleware/AuthenticateAgent.php
apps/api/app/Domain/Agents/Http/Controllers/ConnectionController.php
apps/api-go/domain/agents/{reach.go,mcp.go,tools.go,consent.go,access.go,go-tools.json}
apps/api-go/domain/organizations/organizations.go
apps/api-go/routes/{api.go,agents.go}
apps/api-go/tests/feature/agent_reach_test.go
contracts/agents/go-tools.json, contracts/openapi/supplements/agents.yaml
packages/api-client/src/agents.ts
apps/portal/src/agents/{ConnectPage.tsx,AiAppsSettings.tsx,ReviewPage.tsx}
apps/portal/e2e/agents-reach.spec.ts
docs/features/agents.md
```

## Complexity Tracking

No principle is broken. Accepted on purpose: a tool argument now chooses the organization
on wider connections. The credential still bounds it, and the same rule as the portal
decides it.
