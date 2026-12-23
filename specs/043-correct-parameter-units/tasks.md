---

description: "Tasks for specs 042 and 043, profile migration and unit correction"
---

# Tasks: Profile Migration and Unit Correction (Specs 042 and 043)

**Input**: Design documents from `/specs/043-correct-parameter-units/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md),
[spec 042](../042-migrate-devices-to-profile-version/spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/api.md](contracts/api.md),
[contracts/messages.md](contracts/messages.md), [quickstart.md](quickstart.md)

**Tests**: included, because the constitution requires them:

- isolation tests for runs, items, corrections, overlay rows and preferred units (III);
- contract schema, fixture and cases for the control message, the integration event,
  the new operations and `display_unit` (IV);
- verification in the rebuilt stack with `tooling/verify-profile-migration.mjs` (IX).

API tests run on PostgreSQL only. Go API tests follow `apps/api-go/AGENTS.md`
("Commands"): `GOWORK=off go test -count=1 ./...` against the throwaway template
database; new schema means re-running `tooling/api-go/prepare-test-db`.

**Organization**: phases follow the nine pull requests in the plan's **Delivery**
section. Each pull request is based on `main`, opened after the ones it needs merge,
and never stacked. Story labels map tasks to the two specs' user stories:

| Label | Story |
| --- | --- |
| US1 | 042 US1: move a profile's devices to the new version in one step (P1) |
| US2 | 042 US2: know what will be affected before confirming (P1) |
| US3 | 042 US3: automations and dashboards keep working (P1) |
| US4 | 043 US1: fix a unit that was set wrongly (P1) |
| US5 | 043 US2: know what a correction touches before confirming (P1) |
| US6 | 043 US3: show readings in another unit (P2) |
| US7 | 043 US4: an organization's preferred units (P3) |

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: the user story above

---

## Phase 1: Documents (PR 1, #554)

- [x] T001 Write spec 043, the joint plan, research, data model, contracts and quickstart in specs/043-correct-parameter-units/
- [x] T002 Write ADR-061 and ADR-062 and index them in docs/adr/README.md
- [ ] T003 Run `python3 tooling/docs/check_links.py` and merge PR 1 when the owner accepts it; set ADR-061 and ADR-062 to Accepted in that PR if the owner says so

---

## Phase 2: Foundational, runtime overlay (PR 2)

**Purpose**: the runtime must understand `parameter.unit-corrected.v1` and apply the
overlay before any API change sends it (an unknown control message is a permanent
error, `services/runtime/internal/app/application.go:1034`). Blocks US4 and US5.

### Contract

- [ ] T004 [P] Add `contracts/internal/control/parameter.unit-corrected.v1.schema.json`, `.fixture.json` and `.cases.json` per contracts/messages.md: required `type`, `organization_uuid`, `correction_uuid`, `sequence` (integer ≥ 1), `parameter_uuid`, `unit` (non-empty string), `configuration_uuids` (1 to 500 uuids)
- [ ] T005 Register `parameter.unit-corrected.v1` in contracts/internal/catalogue.json (group `control`, producer `control_plane`, consumer `runtime`, producer and consumer test paths) and run `python3 tooling/verify-devices-contracts.py`

### Tests first

- [ ] T006 [P] Storage integration test in services/runtime/internal/storage/unit_corrections_integration_test.go: a parameter with readings before and after a correction (including a compressed chunk older than 2 days) reads as one series in `History`, one range in `CounterIncrease` (no `ErrCounterUnitChanged`), and the corrected unit in `HistoryRecords`, `StateHistory`, `Latest`, `LatestAcross` and `LatestBatch`; another organization's rows with the same parameter key are unchanged
- [ ] T007 [P] Storage integration test in services/runtime/internal/storage/dag_integration_test.go: a DAG whose binding unit is the corrected unit deploys and evaluates on a device whose applied configuration is covered, and is refused on one that is not covered
- [ ] T008 [P] Handler test in services/runtime/internal/app/unit_corrections_test.go: the message upserts one row per configuration; a lower `sequence` never replaces a higher one; replaying the message is a no-op
- [ ] T009 [P] Registry test case for the new message in services/runtime/internal/contracts/registry_test.go

### Implementation

- [ ] T010 Add `device_runtime.unit_corrections (parameter_uuid uuid, configuration_uuid uuid, unit text not null, correction_uuid uuid not null, sequence bigint not null, primary key (parameter_uuid, configuration_uuid))` to services/runtime/internal/storage/schema.sql
- [ ] T011 Add `Store.ApplyUnitCorrection` (upsert where excluded.sequence > current) in services/runtime/internal/storage/unit_corrections.go
- [ ] T012 Handle `parameter.unit-corrected.v1` in `handleControl` in services/runtime/internal/app/application.go, decoding into a type in services/runtime/internal/devices/types.go
- [ ] T013 Join the overlay with `COALESCE(c.unit, reading->>'unit')` in `History`, `HistoryRecords`, `StateHistory`, `CounterIncrease`, `Latest`, `LatestAcross` and `LatestBatch` in services/runtime/internal/storage/store.go; add `unit_corrected: true` to a reading whose unit came from the overlay
- [ ] T014 Apply the overlay in the committed event and stream projections in services/runtime/internal/devices/committed.go and services/runtime/internal/devices/stream.go, and to the carried latest reading in services/runtime/internal/app/http.go (lines around 342 and 602)
- [ ] T015 Compare binding units after the overlay in `checkDAGBindings` and the per-evaluation check in services/runtime/internal/storage/dag.go
- [ ] T016 Measure `History` over a year of readings with and without the join (benchmark in services/runtime/internal/storage/history_integration_test.go); keep the difference under 10% or add the index the plan's Complexity Tracking names
- [ ] T017 Rebuild the runtime container and run the runtime suites; record the build in the PR

**Checkpoint**: the runtime accepts corrections and reads them; nothing sends them yet.

---

## Phase 3: User Stories 1 and 2, migration runs API (PR 3) 🎯 MVP

**Goal**: one confirmed request moves a profile's active devices on older versions to
the latest, each by an ordinary activation, with a preview first.

**Independent test**: quickstart Scenario 1 steps 1 to 4 through the API (automations
are reported but not yet carried; they stop as today).

### Schema

- [x] T018 [US1] PHP migration apps/api/database/migrations/2026_12_20_000000_create_device_profile_migrations.php: `device_profile_migrations` per data-model.md, `kind` in (`migration`, `correction`), `status` in (`queued`, `running`, `succeeded`, `partial_failure`, `failed`), unique `operation_uuid`, partial unique index on `device_profile_id` where status in (`queued`, `running`), `parameter_unit_correction_id` nullable (foreign key added in T053) (built as 2026_12_20_000100; idempotent on `uuid`, the run's operation_uuid, plus `request_hash`)
- [x] T019 [US1] Same migration: `device_profile_migration_items` per data-model.md, `status` in (`pending`, `requested`, `applied`, `failed`, `skipped`), unique (`migration_id`, `device_id`), index on `operation_uuid`
- [x] T020 [US1] Re-run `tooling/api-go/prepare-test-db` and add the tables to the Go test template

### Tests first

- [x] T021 [P] [US2] Feature test apps/api-go/tests/feature/profile_migrations_preview_test.go: counts by version, skips by reason (offline, pending deployment, outstanding command, draft differs, needs review, archived), `devices_url`, version changes, 403 without `Device.activate`, 404 for another organization's profile, the preview changes nothing (built in profile_migrations_test.go: counts, versions, skips for needs review, draft differs and does not fit, 403, 404 across organizations, nothing written)
- [x] T022 [P] [US1] Feature test apps/api-go/tests/feature/profile_migrations_test.go: start enqueues `MigrateProfileDevices` in `api_go.jobs`; running it activates each ready device (outbox `device.activate.v1` with the target artifact, mappings unchanged); repeating the same `operation_uuid` returns the run with 200; a second run on the profile gives 409; a stale `preview_hash` gives 409 with a fresh preview; another organization's devices are never touched
- [x] T023 [P] [US1] Feature test in apps/api-go/tests/feature/profile_migrations_test.go: runtime events `device.applied.v1` / failure settle items to `applied` / `failed`; the run ends `succeeded` or `partial_failure`; at most 50 items are `requested` at once; retry requeues only failed items; activity log entries `device_profile.migration.started`, `.finished`, `.retried`; an agent token or assistant action cannot start or retry a run (042 FR-007), and no assistant or agent tool names these operations (agent tokens: the routes take a session only and no assistant or agent tool names them)
- [x] T024 [P] [US1] ~~Devices list `profile_revision` filter~~ dropped: the Devices list is a ported operation replayed against PHP's answers; the preview lists the devices instead (contracts/api.md)

### Implementation

- [x] T025 [US1] Exported helper `RetargetAndActivate(ctx, deviceID, artifactUUID, actorID) (*configuration, *string)` in apps/api-go/domain/devices/profilemigrations.go: under the device row lock, refuse when the saved draft differs from the applied configuration, rewrite the draft to the target artifact keeping `candidate_uuid`, `birth_revision` and `mappings`, then call `activate`, returning a refusal as a reason (as `ActivateForMove`, movewrites.go:31-49) (built unexported as `retargetAndActivate`; a device the target does not fit is skipped before its draft is written, `does_not_fit`)
- [x] T026 [US2] Preview in apps/api-go/domain/devices/profilemigrations.go: per-version counts and parameter diffs between each older revision and the target, ready and skipped by reason, automations and geofences that continue or stop (reported only in this PR), incoming conversions, `preview_hash` over the inputs
- [x] T027 [US1] Start, read, items (cursor page of 100) and retry in apps/api-go/domain/devices/profilemigrations.go, idempotent on `operation_uuid` plus request hash (as bulk.go:235-255); permission `Device.activate` and `DeviceProfile.view`
- [x] T028 [US1] Job `MigrateProfileDevices` in apps/api-go/domain/devices/profilemigrationjob.go (`Queue: "default", Tries: 1, Timeout: 60s`), 50 pending items per pass, re-dispatch with a delay while 50 are `requested`; register it in apps/api-go/bootstrap/app.go (built in profilemigrations.go; a continuation carries the run's start, so one left from before a retry stops)
- [x] T029 [US1] Settle hook in `deploymentAnswer` (apps/api-go/domain/devices/runtimeevents.go) like `moveAnswered`: match the item by `operation_uuid`, set `applied` / `failed` with the reason, finish the run when nothing is pending or requested
- [x] T030 [US1] ~~Profile resource fields~~ dropped for the same reason: the portal asks the preview for the counts
- [x] T031 [US1] ~~Devices list filter~~ dropped (T024)
- [x] T032 [US1] Routes in apps/api-go/routes/api.go (throttled like bulk onboarding); `go_operations` in contracts/openapi/supplements/device-profiles.yaml and devices.yaml; `php artisan contract:export`; hashes in apps/api-go/conformance/ported.json
- [x] T033 [US1] Activity catalogue codes in apps/api-go/domain/audit/catalogue_list.go and the PHP ActivityCatalogue
- [x] T034 [P] [US1] api-client types in packages/api-client/src/devices.ts and methods in packages/api-client/src/index.ts; `pnpm --filter @iot-os/api-client typecheck`
- [x] T035 [US1] Start tooling/verify-profile-migration.mjs with quickstart Setup and Scenario 1 (without automations); rebuild api-go containers and run it

**Checkpoint**: devices move in bulk through the API; automations on them stop as they
would after a manual activation.

---

## Phase 4: User Story 3, carrying automations and geofences (PR 4)

**Goal**: running automations and geofences keep running after their devices move.

**Independent test**: quickstart Scenario 1 step 3: both automations running on the
new configurations with no one opening them.

### Tests first

- [ ] T036 [P] [US3] Feature test apps/api-go/tests/feature/profile_migrations_automations_test.go: after every bound device applies, the automation gets a new revision with origin `migration`, bindings on the new configuration and generation, a deployment that carries its command grants; it keeps its uuid, history and alerts; a removed parameter or a changed data type stops it with a reason; without `Workflow.activate` it is listed and stops
- [ ] T037 [P] [US3] Feature test in the same file: a grant whose parameter no longer accepts commands, or whose value no longer fits, is not carried (ADR-062); the carry-over is audited with the run and the person
- [ ] T038 [P] [US3] Feature test apps/api-go/tests/feature/profile_migrations_geofences_test.go: location bindings move to the new configuration and generation and each assignment redeploys
- [ ] T039 [P] [US3] Regression run of apps/api-go/tests/feature/device_moves_test.go and device_move_cutover_test.go after the refactor

### Implementation

- [ ] T040 [US3] Lift the binding rewrite out of `rewriteWorkflow` (apps/api-go/domain/devicemoves/apply.go:471-510) into apps/api-go/domain/devices/bindingrewrite.go; device moves call it unchanged
- [ ] T041 [US3] `RebindInPlace` in apps/api-go/domain/devices/bindingrewrite.go: rewrite an existing workflow's bindings, store a new `automation_workflow_revisions` row with an origin, keep the workflow's identity
- [ ] T042 [US3] Extend `DeployForMove` (apps/api-go/domain/devices/movewrites.go:162-176) with carried grants: take the last deployment's `command_grants`, keep those that pass `grantFits` against the new configuration, audit the carry-over
- [ ] T043 [US3] Run step in the migration job: when no bound device is pending, rebind and redeploy each running automation (as `startItems`, devicemoves/apply.go:690-776); record `continues` / `stops` per automation on the run
- [ ] T044 [US3] Geofences: update `device_location_bindings` and redeploy assignments through `RequestGeofenceDeployment` (apps/api-go/domain/devices/workflowdeploy.go:778-803)
- [ ] T045 [US3] Make the preview's automation and geofence outcomes exact (T026 reported them only)
- [ ] T046 [US3] Extend tooling/verify-profile-migration.mjs with both automations and the geofence; rebuild and run

**Checkpoint**: spec 042's server side is complete.

---

## Phase 5: User Stories 1 to 3, migration portal (PR 5)

**Goal**: people move devices from the profile page.

**Independent test**: quickstart Scenario 1 in the portal.

- [ ] T047 [P] [US2] Playwright mocked-API spec apps/portal/e2e/profile-migration.spec.ts: offer with counts by version, confirmation with changes, counts, tick boxes per version, the devices link opening in a new tab, automations that continue or stop; progress; results; retry; axe checks
- [ ] T048 [US1] **Move devices to version *N*** on the profile page with counts by version, in apps/portal/src/profiles/ (a `Panel`, kit buttons)
- [ ] T049 [US2] Confirmation dialog "Move *n* devices to version *N*?" in apps/portal/src/profiles/MigrationConfirm.tsx using the kit dialog; sticky action bar uses `keepToastsAbove`
- [ ] T050 [US1] Run progress and per-device results with `CollectionPage` + `DataTable`, `Status`/`statusOf` for item states, `RelativeTime`, **Retry failed**, in apps/portal/src/profiles/MigrationRun.tsx
- [ ] T051 [P] [US2] The confirmation lists the preview's devices in a `DataTable` (version, name, skip reason) in place of a filtered Devices list
- [ ] T052 Run `pnpm --filter @iot-os/portal lint` and tests; rebuild the portal; check the flow in the browser pane against the stack; designer's screenshot pass

**Checkpoint**: spec 042 is usable end to end.

---

## Phase 6: User Stories 4 and 5, correction API (PR 6)

**Goal**: a confirmed correction relabels a unit everywhere without changing a number.

**Independent test**: quickstart Scenario 2 through the API.

### Schema

- [ ] T053 [US4] Migration `2026_12_21_000000_create_parameter_unit_corrections` (dated later than the last one) in apps/api-go/database/platform/platform.go: `parameter_unit_corrections` per data-model.md (unique `uuid`, index on (`device_profile_id`, `parameter_uuid`, `sequence`)); foreign key from `device_profile_migrations.parameter_unit_correction_id`; re-run `tooling/api-go/prepare-test-db`

### Tests first

- [ ] T054 [P] [US5] Feature test apps/api-go/tests/feature/unit_corrections_preview_test.go: example before/after, counts of devices, dashboards and panels, automations to review (conversion nodes), calculations, adapters with unit-writing decoders, `blocked_by` for a location binding, a run in progress and a different quantity; 403 without `DeviceProfile.publish` or `Device.activate`; nothing changes
- [ ] T055 [P] [US4] Feature test apps/api-go/tests/feature/unit_corrections_test.go: the new artifact differs from the active one only in the unit; a profile with unpublished draft changes keeps them unpublished and stays `draft` with a higher `draft_revision`; the correction row; outbox messages `parameter.unit-corrected.v1` naming every covered configuration in chunks of at most 500; a migration run of kind `correction`; idempotent on `operation_uuid`; audited `device_profile.unit_corrected` with old and new unit; an agent token or assistant action cannot preview-confirm a correction (043 FR-010)
- [ ] T056 [P] [US4] Feature test in the same file: each dashboard with a source on the parameter gets one revision with origin `correction` and the corrected `source.unit`, limits unchanged; automations get bindings in the corrected unit and conversion nodes fed by it get `from` rewritten; integration event `parameter.unit_corrected.v1` written; another organization untouched
- [ ] T057 [P] [US4] Feature test: an activation that compiles a configuration on a revision older than a correction sends one coverage message; the parameter update's 422 for a changed unit names both choices

### Implementation

- [ ] T058 [US4] Correction revision in apps/api-go/domain/profiles/corrections.go: copy the active artifact's canonical definition, change the unit, rehash (as publish.go:242), retire the active artifact, insert the new one, update the draft parameter's unit, keep the profile's `status`, bump `draft_revision`
- [ ] T059 [US5] Preview in apps/api-go/domain/profiles/corrections.go, reusing the migration preview (T026) for devices, automations and geofences
- [ ] T060 [US4] Start and list operations; coverage messages through the device outbox; then start a migration run of kind `correction`
- [ ] T061 [US4] Coverage on later activations in apps/api-go/domain/devices/configwrites.go
- [ ] T062 [US4] Dashboard revisions with origin `correction` through `UpdateFor` (apps/api-go/domain/dashboards/agents.go); `checkSource` (definition.go:455-520) applies corrections so mixed panels stay valid; widen the `origin` enum in contracts/openapi/openapi.json
- [ ] T063 [US4] Rebinding with a unit change: `RebindInPlace` (T041) sets binding units and the `from` of conversion nodes fed by the parameter
- [ ] T064 [US4] Integration event `parameter.unit_corrected.v1` in contracts/openapi/openapi.json (enum, `oneOf`, discriminator) and its writer in apps/api-go/domain/profiles/corrections.go
- [ ] T065 [US4] Parameter update 422 text in apps/api-go/domain/profiles/parameters.go names "Correct the label" and "Convert new readings"
- [ ] T066 [US4] Routes, operations in contracts/openapi/openapi.json (`check-openapi.mjs --write`), ported.json, activity catalogue codes, api-client methods and types
- [ ] T067 [US4] Extend tooling/verify-profile-migration.mjs with Scenario 2 (including the offline device and the refused latitude); rebuild runtime and api-go and run it

**Checkpoint**: corrections work through the API.

---

## Phase 7: User Stories 4 and 5, correction portal (PR 7)

**Independent test**: quickstart Scenario 2 steps 1 and 2 in the portal.

- [ ] T068 [P] [US5] Playwright mocked-API spec apps/portal/e2e/unit-correction.spec.ts: the two choices, the preview (example, counts, items to review, blockers), confirm, result; axe checks
- [ ] T069 [US4] Parameter editor offers **Correct the label** and **Convert new readings** when a published unit changes, in apps/portal/src/profiles/ (the parameter editor); "Convert new readings" keeps today's path (a new parameter or an ingress conversion)
- [ ] T070 [US5] Correction confirmation and result in apps/portal/src/profiles/UnitCorrectionConfirm.tsx, linking to the run (T050)
- [ ] T071 [US4] Replace the false "Charts can convert" hint with a link to display units
- [ ] T072 Lint, tests, rebuild the portal, check in the browser pane, designer's screenshot pass

---

## Phase 8: User Story 6, display units (PR 8)

**Goal**: a panel shows another unit of the same quantity without changing stored data.

**Independent test**: quickstart Scenario 3 steps 1 and 2.

- [ ] T073 [P] [US6] Vitest packages/ui/lib/units.test.ts: catalogue round trips (value × factor + offset), °C↔°F, kWh↔Wh, refusal across quantities
- [ ] T074 [P] [US6] Go tests that the runtime's `convert.v1` table (services/runtime/internal/dag/evaluator.go:542-580) and the API's alert-limit table (apps/api-go/domain/devices/alertlimits.go:48) agree with contracts/units/v1/units.json for every unit they know
- [ ] T075 [P] [US6] Feature test apps/api-go/tests/feature/dashboards_saving_test.go: `display_unit` accepted for the same quantity, 422 otherwise
- [ ] T076 [US6] `packages/ui/lib/units.ts` importing contracts/units/v1/units.json: `convert`, `sameQuantity`, `unitsOf(quantity)`; story in apps/storybook if a component is added
- [ ] T077 [US6] `display_unit` in the dashboard contract (contracts/openapi/openapi.json) and `checkSource` (apps/api-go/domain/dashboards/definition.go); api-client type
- [ ] T078 [US6] Panel editor display-unit selector (searchable selector of the quantity's units) and conversion of values, axes, tooltips, limits, bands and gauge ranges in apps/portal/src/dashboards/ (panelData.ts, TimeSeriesPanel, gauge, stat); CSV export states the displayed unit
- [ ] T079 [US6] Limits typed in a display unit are converted back before storing, in apps/portal/src/dashboards/alertLimits.ts
- [ ] T080 [US6] Vitest for panels in apps/portal/src/dashboards/panelData.test.ts and alertLimits.test.ts; Playwright mocked spec apps/portal/e2e/display-units.spec.ts
- [ ] T081 [US6] Extend tooling/verify-profile-migration.mjs with Scenario 3 steps 1 and 2; rebuild api-go and portal; browser check

---

## Phase 9: User Story 7, preferred units (PR 9)

**Independent test**: quickstart Scenario 3 step 3.

- [ ] T082 [US7] Migration `2026_12_22_000000_add_preferred_units_to_organizations` (dated later than the last one) in apps/api-go/database/platform/platform.go: `organizations.preferred_units` jsonb nullable ("quantity → unit symbol"; null means none)
- [ ] T083 [P] [US7] Feature test apps/api-go/tests/feature/preferred_units_test.go: read as a member, set with `Organization.update` (403 otherwise), validation against the catalogue's quantities and units, isolation between organizations
- [ ] T084 [US7] Read and set operations in apps/api-go/domain/organizations (or the domain holding organization settings), operations in contracts/openapi/openapi.json (`check-openapi.mjs --write`), ported.json, api-client
- [ ] T085 [US7] New panels and agent dashboard drafts start with preferred units (apps/portal/src/dashboards/ and apps/api-go/domain/dashboards/agents.go)
- [ ] T086 [US7] Preferred units in organization settings in apps/portal/src/settings/; lint, tests, rebuild, browser check

---

## Phase 10: Polish

- [ ] T087 [P] Help and developer docs: moving devices to a version, correcting a unit, display units (apps/docs and the in-app help)
- [ ] T088 [P] Add to docs/dev/gotchas.md: the runtime ships before the API sends a new control message
- [ ] T089 Full quickstart run on the stack with all nine PRs merged; mark specs 042 and 043 complete in docs/roadmap.md
- [ ] T090 Pilot: ship, then (with the owner's words) correct the pilot customer's temperature parameter and check its dashboards

---

## Dependencies and Execution Order

| PR | Phase | Needs |
| --- | --- | --- |
| 1 | Documents | none |
| 2 | Runtime overlay | 1 |
| 3 | Migration runs API (US1, US2) | 1 |
| 4 | Carrying automations (US3) | 3 |
| 5 | Migration portal | 3, 4 |
| 6 | Correction API (US4, US5) | 2, 4 |
| 7 | Correction portal | 6 |
| 8 | Display units (US6) | 1 |
| 9 | Preferred units (US7) | 8 |

- PRs 2, 3 and 8 can be built in parallel after PR 1, each from `main`.
- Within a phase, tests come first and must fail before the implementation.
- Schema tasks come before any Go task that reads the new tables.

## Parallel Examples

```text
After PR 1: PR 2 (T004–T017), PR 3 (T018–T035) and PR 8 (T073–T081) in three sessions.
PR 2: T004, T006, T007, T008, T009 together.
PR 3: T021, T022, T023, T024 together, then T034 beside T025–T033.
PR 4: T036, T037, T038 together.
PR 6: T054, T055, T056, T057 together.
```

## Implementation Strategy

- **MVP**: PRs 3, 4 and 5 (spec 042). Devices move to a new version with automations
  running; it is useful on its own and is the engine the correction needs.
- **Then**: PR 2 can land early (nothing sends its message yet), then PRs 6 and 7 fix
  the pilot customer's case.
- **Last**: display units (PR 8) and preferred units (PR 9), independent of the rest.
- Spec 042 was deferred until the Go API switch; the Go build has run on the pilot
  since 2026-12-19 (trial until 12-23), and these PRs are Go-only (ADR-060).
