---
description: "Tasks for spec 044, agent connections across organizations"
---

# Tasks: Agent Connections Across Organizations (Spec 044)

**Input**: [plan.md](plan.md), [spec.md](spec.md), [data-model.md](data-model.md),
[contracts/api.md](contracts/api.md), [contracts/mcp.md](contracts/mcp.md),
[quickstart.md](quickstart.md)

**Tests**: included. The constitution requires isolation tests (III), contract updates
(IV) and verification in the rebuilt stack (IX). API tests run on PostgreSQL only.

| Label | Story |
| --- | --- |
| US1 | Work in any of my organizations through one connection (P1) |
| US2 | A super administrator's agent reaches what they can open (P1) |
| US3 | Each organization keeps control (P1) |
| US4 | Keep an agent in one organization (P2) |

## Phase 1: Documents (PR 1)

- [x] T001 Write spec 044, plan, data model, contracts, quickstart and checklist
- [x] T002 Write ADR-063, index it in docs/adr/README.md, and add the roadmap entry
- [x] T003 Run `python3 tooling/docs/check_links.py` and merge PR 1

## Phase 2: Server (PR 2)

### Schema and PHP

- [x] T004 Add apps/api/database/migrations/2026_12_21_000100_agent_connections_reach.php as data-model.md, with `down()`
- [x] T005 [P] Refuse wider connections in apps/api/app/Domain/Agents/Http/Middleware/AuthenticateAgent.php, and present `reach`, `stopped_in` and a null organization in ConnectionController.php, with PHP feature tests
- [x] T006 Export the contract (`php artisan contract:export`) and add `go_operations` for `consent.approveAll` and `connection.activityMine` in contracts/openapi/supplements/agents.yaml

### Tests first (Go)

- [x] T007 [P] [US1] apps/api-go/tests/feature/agent_reach_test.go: member reach lists A and B, names C as switched off; a call without an organization is refused with `organization_required`; a call naming A answers A's data and names A; a later membership appears without reconnecting
- [x] T008 [P] [US1] Isolation: a device, dashboard or review of A named with organization B answers `not_found`; activity rows carry the named organization; a review cannot be extended from another organization
- [x] T009 [P] [US2] Platform reach: a super administrator reaches an organization they are not a member of; the switch still binds them; losing super administrator narrows to membership; a member who becomes one keeps member reach
- [x] T010 [P] [US3] Administrators: the index lists a wider connection for a member or after a call here, with this organization's last use; disconnect records a stop and audit entry and leaves B working; activity shows only this organization's calls; removal from A takes A out of reach
- [x] T011 [P] [US4] One-organization connections: tool list, instructions and results are unchanged (replayed recordings pass untouched)

### Go implementation

- [x] T012 [US1] `organizations.Openable` in apps/api-go/domain/organizations/organizations.go
- [x] T013 [US1] apps/api-go/domain/agents/reach.go: `reachable`, `reachableList`
- [x] T014 [US1] McpAgent, `agentCall`, `runTool`, `listTools` and `instructions` in apps/api-go/domain/agents/mcp.go and tools.go; `recordActivity` with a nullable organization
- [x] T015 [US1] `list_organizations` in contracts/agents/go-tools.json and apps/api-go/domain/agents/go-tools.json, its run, and `toolOrder`
- [x] T016 [US2] Consent: `ConsentCurrent` with openable organizations, `ConsentApprove` for any of them, `ConsentApproveAll`, route and `conformance/ported.json`
- [x] T017 [US3] Connections: present reach and stops; index, disconnect (stop), activity for wider connections; `ConnectionActivityMine`; route and `conformance/ported.json`
- [x] T018 Update packages/api-client/src/agents.ts and index.ts (`AgentConnection.reach`, `stopped_in`, nullable `organization`, `approveAgentAuthorizationForAll`, `myAgentActivity`)
- [x] T019 Run gofmt, vet, the Go suite, conformance, the contract check, the PHP suite on PostgreSQL and api-client tests

## Phase 3: Portal (PR 3)

- [x] T020 [US1] [US2] Connect page: **All my organizations** or one, reachable list, the super administrator alert, in apps/portal/src/agents/ConnectPage.tsx
- [x] T021 [US3] Settings → AI apps: reach, stops, per-organization last use, stop wording, activity with organization, in apps/portal/src/agents/AiAppsSettings.tsx
- [x] T022 Review page for spec 004 User Story 5 (spec 004 T093): preview, apply one, apply all, discard, stale, at `/organizations/:org/agent-reviews/:group`
- [x] T023 [P] apps/portal/e2e/agents-reach.spec.ts and the review page e2e, mocked API, axe after animations settle
- [x] T024 Update docs/features/agents.md (reach, tools, oversight, review page)
- [x] T025 Rebuild the Go API family and `portal` and run quickstart.md; run portal lint and tests

## Phase 4: Release

- [ ] T026 Ship PRs 2 and 3 to the pilot (Go build during its trial) and run quickstart steps 1, 2 and 5 there
- [ ] T027 Set ADR-063 to Accepted if the owner says so, and freeze specs/044 after the last PR
