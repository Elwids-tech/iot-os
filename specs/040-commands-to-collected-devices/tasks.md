---

description: "Tasks for spec 040, commands to collected devices"
---

# Tasks: Commands to Collected Devices

**Input**: Design documents from `/specs/040-commands-to-collected-devices/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md),
[ADR-056](../../docs/adr/ADR-056-writing-to-a-buildings-server.md),
[ADR-033](../../docs/adr/ADR-033-partner-applications-act-for-a-person.md)

**Tests**: included, because the constitution requires them:

- isolation tests for write sign-ins, overrides and partner connections (III);
- contract fixtures and cases for the point map's command fields and the adapter's
  command result, and the OpenAPI drift check (IV);
- verification in the rebuilt stack against the simulator (IX).

API tests run on PostgreSQL only. In a worktree, follow the worktree API test recipe.

**Organization**: phases follow the pull requests in the plan's **Delivery** section.
Each pull request is based on `main`, opened after the one before it merges, and never
stacked. Story labels map tasks to the spec's user stories (US1 to US6).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can be done in parallel with its neighbours (different files, no
  dependency).
- **[Story]**: the user story the task serves.

## Phase 1: Documents (pull request 0)

- [x] T001 Write specs/040-commands-to-collected-devices/spec.md with the owner's
  answers of 2026-11-29
- [x] T002 Write docs/adr/ADR-056-writing-to-a-buildings-server.md and index it in
  docs/adr/README.md
- [x] T003 Write plan.md and this tasks.md

## Phase 2: What may be written, and by whom (pull request 1) — User Story 1 (P1)

Nothing reaches a building in this pull request.

- [x] T004 [US1] Add the `command` object to contracts/pointmaps/v1 (schema, rules,
  fixture) with cases: a number with limits, a state, a true or false, an override, a
  point the server does not mark writable (refused), limits wider than the server's
  (refused)
- [x] T005 [US1] Make `PointMaps` build a command point's parameter with
  `reports_state`, `accepts_command` and a mapping `command_metric`; every other
  parameter as before. Feature test both
- [x] T006 [P] [US1] Migration: `write_enabled` and the encrypted write sign-in on
  `adapter_connections`; `building_writes_enabled` on organizations; config
  `IOT_BUILDING_WRITES_ENABLED`
- [x] T007 [P] [US1] Permissions `Adapter.write-access` and `Device.release-override`,
  added to the organization administrator role by migration; a "Control" group on the
  role page. Test that no other built-in role holds them or `Device.command`
- [x] T008 [US1] Connection API: set and clear the write sign-in, turn writing on and
  off, each logged (FR-009); isolation tests
- [x] T009 [US1] Extend the connection test with a write check that writes nothing
  (FR-010), in the manager API and its contract
- [x] T010 [US1] Point map suggest and review: offer writable points, fill limits from
  the server, refuse command points without a write sign-in
- [x] T011 [US1] `DeviceCommandService`: refuse to prepare for a collected device
  unless all three switches are on, with a reason a control can show (FR-008)
- [x] T012 [P] [US1] Portal: Command column and panel in the point map editor
- [x] T013 [P] [US1] Portal: write sign-in, writing switch and its three-level state on
  the connection page
- [x] T014 [P] [US1] Admin: the organization's writing switch
- [x] T015 [US1] Rebuild the API and portal; on the simulator, mark a zone box's
  `temperature_setpoint` as a command and find a control on the device that says it
  cannot be delivered yet

## Phase 3: Delivering a command (pull request 2) — User Story 2 (P1)

- [x] T016 [US2] Add `command.result.v1` to contracts/adapters/v1 with fixtures and
  cases for accepted and for each refusal
- [x] T017 [US2] services/adapters/lib/opcua/write.cjs: resolve and confirm the node,
  coerce the value, write as the write identity, return the status; unit tests against
  a stub server
- [x] T018 [US2] nodes/adapter.js: subscribe to device commands for its own devices,
  call the write, publish the result; answer a repeated command id from its record
- [x] T019 [P] [US2] A token bucket per connection; `rate_limited` refusals (FR-017)
- [x] T020 [US2] Runtime: map a refused result to `failed` with a reason from the fixed
  table; accepted leaves the command pending. Go tests
- [x] T021 [US2] Record the value before the command where the state reading is known
  (FR-016)
- [x] T022 [P] [US2] Portal: show a failed command's reason in plain words on the
  control and in the command list
- [x] T023 [US2] Integration test against the simulator: accepted and observed;
  out of range refused before the building; refused by the server; connection down
  refused and not queued; the node cannot be confirmed
- [x] T024 [US2] Rebuild adapter-manager, the adapter runtime image, the runtime, API
  and portal; send a setpoint from the Control tab and find it in the simulator's own
  state, observed, with the log naming the operator (SC-001, SC-004, SC-005)

## Phase 4: Overrides (pull request 3) — User Story 4 (P2)

- [x] T025 [US4] Migration and model: `overrides`; the organization's default duration
- [x] T026 [US4] Open an override when a command to an override point is observed off
  its automatic value; close it when one is observed on it
- [x] T027 [US4] The release job: send the release for overrides past `release_at`,
  once; mark a failure and raise an alert (FR-019, FR-020)
- [x] T028 [US4] List an override the platform did not make as made at the building,
  from the state reading (FR-021)
- [x] T029 [US4] API: list overrides for a device and an organization; release, with
  `Device.release-override` for somebody else's. Isolation tests
- [x] T030 [P] [US4] packages/ui: a duration picker, with a story
- [x] T031 [P] [US4] Portal: the duration on an override control, the overridden state
  on a device, a Release control
- [x] T032 [P] [US4] Portal: the Overrides page
- [x] T033 [US4] Rebuild; override a blind group for ten minutes on the simulator and
  find it back in Auto and off the list (SC-006); stop the simulator before another's
  release and find it marked unreleased with an alert

## Phase 5: Automations (pull request 4) — User Story 6 (P2)

- [x] T034 [US6] Check a grant's value against the command point's limits at
  activation and at each send (FR-033)
- [x] T035 [US6] A duration in the grant of a command to an override point; the
  override listed with the automation and its approver (FR-034)
- [x] T036 [US6] Stop sending, with a reason on the automation, when writing is off or
  the approver lost the permission (FR-035)
- [x] T037 [P] [US6] Editor: say when a command needs an override, and offer it
- [x] T038 [US6] Rebuild; activate an automation that lowers a blind when a zone warms,
  trip it with a simulator scenario, and find the command observed and logged

## Phase 6: Applications acting for a person (pull request 5) — User Story 3 (P2)

Accepts ADR-033.

- [x] T039 [US3] The `operate` level, refused for an agent client by the enum and a
  test (FR-023)
- [x] T040 [US3] The `auth:partner` guard; the deployment and organization switches for
  partner connections
- [x] T041 [US3] Integration routes: send a command, read a command, acknowledge an
  alert; device in the grant and the person's permission, checked on every request
  (FR-024). Refusals that reveal nothing
- [x] T042 [US3] Refuse every command route for an application token (FR-025)
- [x] T043 [US3] Log the person as the one who acted, with the application (FR-026)
- [x] T044 [US3] `command.status.v1` in the integration feed and webhooks for granted
  devices (FR-027)
- [x] T045 [US3] `commandable_parameters` on a device read for a partner token (FR-029)
- [x] T046 [US3] OpenAPI: the routes, the `partnerToken` scheme, the event; the drift
  check
- [x] T047 [P] [US3] Portal: partner connections on the connect page, with revoke
- [x] T048 [US3] Rebuild; connect a test client as a person, send a command for a
  granted device, and find it observed, the event delivered and the log naming both;
  repeat outside the grant and without the permission

## Phase 7: The SDK (pull request 6) — User Story 3

- [x] T049 [US3] `@iot-os/integration-sdk` 0.8: bearer mode, `sendCommand()`,
  `command()`, `acknowledgeAlert()`, the status event's type; tests
- [x] T050 [P] [US3] apps/docs: a guide for a partner application
- [x] T051 [US3] Run the SDK's tests against the local stack

## Phase 8: The simulated building, and close out (pull request 7) — User Story 5 (P3)

- [x] T052 [US5] tooling/setup-twin-demo.mjs `--commands`: the write sign-in, command
  points for the seven kinds, a partner application
- [x] T053 [US5] A test of the simulator's write contract: who may write, and each
  refusal (FR-031)
- [x] T054 [US5] Run the script on the local stack; set a blind group from the portal
  and from the SDK and see it on the simulator's control page (SC-002)
- [x] T055 A person who has not used the feature follows the docs to make one point
  controllable and command it (SC-007); fix what stopped them
- [x] T056 Move lasting behaviour into docs/features/devices.md,
  docs/features/integrations.md and docs/features/automation.md; accept ADR-056; add
  what surprised us to docs/dev/gotchas.md
- [x] T057 Run `speckit-converge`; freeze the spec folder when it reports no gaps

## Dependencies

Pull requests in order, each from `main` after the last merges. Pull request 4
(automations) and pull request 5 (partner applications) both need pull request 3 and
not each other; they are still opened one after the other, never stacked.

## Parallel opportunities

Within a pull request, the tasks marked [P] touch different files: the portal, admin
and kit tasks beside the API ones in pull requests 1 and 3; the rate limit beside the
write in pull request 2; the docs guide beside the SDK in pull request 6.

## Implementation strategy

Pull requests 1 and 2 are the feature: after them an operator can set a setpoint in a
building from the portal. Pull request 3 makes that safe to leave on. Everything after
widens who can do it. Stop after any pull request and what is on `main` works.

## Phase 9: Convergence

- [x] T058 Control tab: on a point that only takes effect out of automatic, say the equipment must be taken out of automatic first and offer to do both, the override and the value as two logged commands, per US2/AC5 (missing)
- [x] T059 Rebuild the stack with pull request 7, run `setup-twin-demo.mjs --commands`, set a blind group from the portal and from the SDK and see it on the simulator's control page, per Constitution IX and SC-002 (missing)
- [x] T060 `setup-twin-demo.mjs --commands`: the remaining command points of the five kinds (air handling units' duct pressure and minimum outdoor air, room cooling units' humidity setpoint, zone boxes' minimum airflow), per FR-030 (partial)
- [x] T061 Script header and docs: the platform's two writing switches and `--partner-file` as prerequisites of `--commands`, per US5/AC1 (partial)
- [x] T062 A command refused because another is outstanding names who holds it (a person, an automation or an application), per Edge case "two people command the same point" (partial)
- [x] T063 After a setpoint is observed, the control shows the equipment still moving while its reading differs from the setpoint, per Edge case "a state point is not the command point" (partial)
