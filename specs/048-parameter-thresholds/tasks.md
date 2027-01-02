---
description: "Tasks for spec 048, parameter thresholds and threshold alerts"
---

# Tasks: Parameter Thresholds and Threshold Alerts (Spec 048)

**Input**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: included. The constitution requires isolation tests (III), contract updates (IV)
and a check on the rebuilt stack (IX), and SC-002 to SC-008 are test results. In each pull
request the tests come first and must fail before the code is written.

| Label | Story |
| --- | --- |
| US1 | Set a reading's thresholds once (P1) |
| US2 | One alert that follows the reading (P1) |
| US3 | Be told, and be able to quieten it (P1) |
| US4 | On/off and choice readings (P2) |
| US5 | Use per period for counters (P2) |
| US6 | One device that differs (P2) |
| US7 | Keep the ranges already drawn (P2) |
| US8 | Ask the assistant (P2) |
| US9 | Be offered thresholds while setting up (P2) |

The phases follow the plan's pull requests, so a story that needs the runtime, the API and
the portal appears in several.

**[P]**: can run beside the other [P] tasks of its group: other files, nothing unfinished
needed.

**For every pull request**: branch from an updated `main`, never from an open pull request.
An API operation follows
[the Go API's steps](../../apps/api-go/AGENTS.md#adding-or-changing-an-operation): the
contract, the handler and route, tests named `Test_v1_...`, and
`apps/api-go/conformance/ported.json`. A help change needs its SQL file in
`apps/api-go/tests/template/changes/`. User changes are written to the activity log in the
pull request that adds them (FR-011). Run the touched suites before pushing, rebuild the
affected containers and check the running app.

## Phase 1: Setup (PR 0, documents)

- [x] T001 Write spec, plan, research, data model, contracts, quickstart and tasks in specs/048-parameter-thresholds/
- [x] T002 Write docs/adr/ADR-074-parameter-thresholds.md and index it in docs/adr/README.md
- [x] T003 Run `python3 tooling/docs/check_links.py`; the owner reviews and merges PR 0

## Phase 2: Foundational (PR 1, API: sets and permission)

**Goal**: thresholds can be saved, read and removed. Blocks every later phase.

- [x] T004 [P] Tests for the rules of data-model.md: exactly one range with `from: null`, others ascending and different, a normal range when any alerts, normal ranges next to each other, levels never falling away from them, only warning and critical alerting, at most 10 ranges, 50 values and 10 limits, `hold_seconds` 0 to 86,400, `margin` 0 or more, `period.every` 1 to 366, a period longer than retention, in apps/api-go/domain/thresholds/definition_internal_test.go
- [x] T005 [P] Tests `Test_v1_...` for list, save (409 on a stale `revision`), override, delete and effective read of up to 100 devices; another organization answers 404, a member without `Threshold.manage` cannot write, without `Device.view` cannot read, in apps/api-go/tests/feature/thresholds_test.go
- [x] T006 [P] Test that every role and person with `Device.manage` gets `Threshold.manage`, within an organization's ceiling, in apps/api-go/tests/feature/threshold_permissions_test.go
- [x] T007 Migration for `threshold_sets` (unique per organization and parameter without a device, and per organization, parameter and device) and the grant of `Threshold.manage`, a new file in apps/api-go/database/platform/ listed in apps/api-go/database/platform/platform.go
- [x] T008 [P] `Threshold.manage` in apps/api-go/domain/authorization/authorization.go and permissions.go, apps/api-go/domain/administration/defaultroles.go (unchanged: the administrator takes the whole ceiling) and packages/ui/src/lib/permission-labels.ts
- [x] T009 Definitions of the three kinds, the kind from the parameter's data type and counter kind, and the rules, in apps/api-go/domain/thresholds/definition.go
- [x] T010 Save, read, delete and the effective read (device override, else profile), with the unit check and activity log entries, in apps/api-go/domain/thresholds/sets.go and effective.go, and apps/api-go/domain/audit/catalogue_list.go
- [x] T011 Operations in contracts/openapi/openapi.json, apps/api-go/routes/api.go and packages/api-client/src/thresholds.ts
- [x] T012 [P] Add the tables to apps/api-go/domain/administration/platformdeletion.go and apps/api-go/tests/feature/platform_deletion_test.go (`platformdeletion.go` unchanged: a set belongs to a profile, which blocks the deletion, and goes with it)

**Checkpoint**: sets round-trip through the API; nothing else changes.

## Phase 3: US1 and US6 (PR 2, portal: editor and panels) 🎯 MVP

**Goal**: set a reading's ranges once, or for one device; every panel that follows shows them.

**Independent Test**: [quickstart](quickstart.md) 1.

- [x] T013 [P] [US1] Tests that a following source resolves thresholds into `base` and `thresholds` with level and override colours, per device, and that a source without the flag is unchanged, in apps/portal/src/dashboards/thresholds.test.ts
- [x] T014 [P] [US1] Server tests that `follow_thresholds` and `level_colors` (`normal`, `warning`, `critical`, six digit colours) are kept, and dropped by types without colours, in apps/api-go/domain/dashboards/definition_internal_test.go
- [x] T015 [US1] Both keys in apps/api-go/domain/dashboards/definition.go, apps/portal/src/dashboards/importExport.ts and packages/api-client/src/dashboards.ts (FR-019)
- [x] T016 [US1] Batched effective read, asked again every 45 s and on Refresh, and the one resolving function, in apps/portal/src/dashboards/thresholds.ts
- [x] T017 [US1] Use it for every panel at once, in `PanelBody` of apps/portal/src/dashboards/registry.tsx
- [x] T018 [US1] The thresholds editor (Grafana's list for numbers and value mappings for states: name and colour, with Normal, Warning and Critical presets in the kit's colour picker), reusable, in apps/portal/src/thresholds/ThresholdEditor.tsx, with a story for any new kit part in apps/storybook
- [x] T019 [US1] A **Thresholds** tab of the profile page, with the readings on the left and the editor beside them, in apps/portal/src/thresholds/ProfileThresholds.tsx and apps/portal/src/profiles/ProfileWorkspace.tsx
- [x] T020 [US6] Device page: a **Thresholds** column in Latest measurements, with the editor and **Follow the profile** opened from the reading's row (a separate card until 2026-12-31), in apps/portal/src/thresholds/DeviceThresholds.tsx and apps/portal/src/devices/DeviceOverview.tsx
- [x] T021 [US1] Panel editor: follow the parameter or own colours, the level colour overrides, and the ranges read only without `Threshold.manage`, in apps/portal/src/dashboards/PanelEditor.tsx; new panels of a parameter with thresholds follow by default (FR-013)
- [x] T022 [US1] Browser test with axe in apps/portal/e2e/thresholds.spec.ts; an older dashboard renders as before (SC-005)
- [x] T023 [US1] Document thresholds in docs/features/dashboards.md, docs/features/devices.md and apps/api-go/resources/help/dashboards.md

**Checkpoint**: usable with no alerting.

## Phase 4: US7 (PR 3, portal: the panel editor writes thresholds)

**Goal**: edit the parameter's thresholds from a panel, and turn a panel's own ranges into them.

**Independent Test**: quickstart 1, an older dashboard.

- [x] T024 [P] [US7] Tests that a panel's own ranges become a definition keeping names, colours and starting values, a preset colour keeping its level and any other counting as normal, with alerting off, in apps/portal/src/thresholds/convert.test.ts
- [x] T025 [US7] **Use for this reading** under a panel's own ranges: every device of the profile or this one, neither preselected; names; no level or alert asked; says it saves at once, what it replaces and which alerts would stop; only with `Threshold.manage`; in apps/portal/src/thresholds/PanelThresholds.tsx and convert.ts
- [x] T026 [US7] Say when a panel's own ranges differ from the parameter's; browser test in apps/portal/e2e/thresholds.spec.ts
- [x] T081 [US7] Lay the editor out as a table, one row per range or value (FR-049), and open it from a panel in a wide dialog instead of a new tab, in apps/portal/src/thresholds/ThresholdEditor.tsx, ProfileThresholds.tsx and PanelThresholds.tsx; browser test
- [x] T082 [US8] Take the number of devices off the assistant's proposal card, in apps/portal/src/assistant/content/ThresholdsProposal.tsx and apps/portal/e2e/assistant.spec.ts

## Phase 5: US2 and US4 (PR 4, runtime: documents and evaluator)

**Goal**: the runtime takes a device's thresholds and reports changes of level.

**Independent Test**: the fixtures, and a simulator against a hand-sent document.

- [x] T027 [P] [US2] Schemas, fixtures and cases for `device.thresholds.v1`, `device.thresholds.applied.v1` and `threshold.transition.v1`, and `thresholds` in the state snapshot, in contracts/internal/ and catalogue.json
- [x] T028 [P] [US2] Shared cases of evaluation.md (SC-002's cycle, straight to critical, margin, below and above, a gap inside a hold, historical and out of order readings, a changed definition) in contracts/thresholds/v1/
- [x] T029 [US2] [US4] The evaluator, pure, with timers, margin, pause on silence and re-judging, in services/runtime/internal/thresholds/evaluator.go and evaluator_test.go
- [x] T030 [US2] Tables `device_thresholds` and `threshold_states` in services/runtime/internal/storage/schema.sql and thresholds.go
- [x] T031 [US2] Reader `threshold-evaluator-v1`, skipping devices without thresholds before the database, and the hold tick that runs only without backlog, in services/runtime/internal/app/thresholds.go
- [x] T032 [US2] Take the control message and the snapshot, acknowledge, and write transitions to the outbox, in services/runtime/internal/app/application.go
- [x] T033 [US2] Integration tests: restart keeps timers and level, redelivery changes nothing, an older revision is ignored, in services/runtime/internal/storage/thresholds_integration_test.go
- [x] T034 [US2] Measure the second reader with the simulators and record the figures in specs/048-parameter-thresholds/research.md

## Phase 6: US2 and US4 (PR 5, API: documents and alerts)

**Goal**: saving a set reaches devices, and transitions become alerts in the inbox. Released
with PR 4 ([order](contracts/runtime.md#order-of-release)).

- [ ] T035 [P] [US2] Tests: documents after save, override, delete, configuration and time zone change; revision only rises; resend after two minutes; in apps/api-go/tests/feature/threshold_documents_test.go
- [ ] T036 [P] [US2] Tests: one alert per cycle, severity follows, acknowledgement removed and kept in history on `worsened`, allowance counted once, duplicate and late events ignored, deactivation and move end alerts, another organization sees nothing, in apps/api-go/tests/feature/threshold_alerts_test.go
- [ ] T037 [US2] Migration for `device_thresholds`, `alert_history` and `threshold_set_id`, `parameter_uuid`, `condition` on `automation_alerts` in apps/api-go/database/platform/
- [ ] T038 [US2] Reconciler, five minute sweep and in-force counts in apps/api-go/domain/thresholds/reconcile.go; call it from configuration applied, deactivation and moves
- [ ] T039 [US2] Accept the two events and project transitions in apps/api-go/domain/devices/runtimeevents.go and runtimethresholds.go
- [ ] T040 [US2] Kind `threshold` in alerts list, detail, history, grouping by parameter and side, in apps/api-go/domain/devices/alerts.go and alerttrigger.go
- [ ] T041 [US2] Device rows, health and source views name threshold alerts in apps/api-go/domain/devices/index.go, view.go and health.go
- [ ] T042 [US2] The move review lists what stops being watched, in apps/api-go/domain/devicemoves/review.go and cutover.go
- [ ] T043 [US2] Kind in contracts/agents/tools.json and its copy in apps/api-go/domain/agents/, in contracts/openapi/openapi.json and packages/api-client/src/alerts.ts

## Phase 7: US2 and US4 (PR 6, portal and preview: alerting on)

**Goal**: a person turns alerting on and reads the alert.

**Independent Test**: quickstart 2 and the on/off part of 4.

- [ ] T044 [P] [US2] Preview tests: counts equal the evaluator's on stored readings, at most 50 devices, `truncated` and `history_from`, in services/runtime/internal/thresholds/preview_test.go and apps/api-go/tests/feature/thresholds_preview_test.go
- [ ] T045 [US2] `POST /internal/thresholds/preview` in services/runtime/internal/thresholds/preview.go and app/http.go, and `POST thresholds/preview` in apps/api-go/domain/thresholds/preview.go with its contract
- [ ] T046 [US2] [US4] **Alert** switch and level on each row (the level is not asked before this, so free colours are stored as normal); hold time, clearing margin and in-force status once in a line under the rows, shown where a row alerts; the preview on a button, in apps/portal/src/thresholds/ThresholdEditor.tsx
- [ ] T047 [US2] Threshold alerts in apps/portal/src/alerts/Alerts.tsx, AlertDetail.tsx and model.ts: level, the boundary crossed, history, the reading around it; no longer treated as a connectivity alert
- [ ] T048 [US2] Browser test in apps/portal/e2e/thresholds.spec.ts and alerts.spec.ts
- [ ] T049 [US2] Document in docs/features/alerts.md, apps/api-go/resources/help/alerts.md and a new help guide `thresholds.md` with apps/api-go/resources/help/contexts.json

**Checkpoint**: alerts appear; nobody is told yet.

## Phase 8: US3 (PR 7, API: telling people)

**Goal**: recipients hear of raised, worse and cleared, and can be muted.

- [ ] T050 [US3] Split apps/api-go/domain/devices/alertdelivery.go into the shared core and the automation part with the existing tests unchanged
- [ ] T051 [P] [US3] Tests: three messages for SC-002's cycle and none on easing, a second escalation is not swallowed, 30 devices give two messages each (SC-006), preferences, lost access, mute by set, device and both, in apps/api-go/tests/feature/threshold_delivery_test.go
- [ ] T052 [US3] Migration for `threshold_mutes` in apps/api-go/database/platform/
- [ ] T053 [US3] Recipients (at most 20 members who can view devices), `notify_on_clear`, types `activation`, `worsened:<sequence>`, `clear`, and five minute summaries per set, recipient and channel in apps/api-go/domain/devices/thresholddelivery.go
- [ ] T054 [US3] `PUT thresholds/mute` in apps/api-go/domain/thresholds/mute.go and the `thresholds` email preference in apps/api-go/domain/devices/notifications.go, with contract and api-client
- [ ] T055 [P] [US3] contracts/push/v2/ for `alert-push` with fixtures and cases; apps/portal/src/sw.ts accepts v1 and v2 (ships before the first v2 is sent); apps/api-go/domain/devices/alertpush.go sends it

## Phase 9: US3 (PR 8, portal: recipients and mute)

**Independent Test**: quickstart 3.

- [ ] T056 [US3] Recipients (the person preselected) and the recovery switch in the line under the rows, and mute, in apps/portal/src/thresholds/ThresholdEditor.tsx and DeviceThresholds.tsx
- [ ] T057 [US3] Mute on the alert page and the `thresholds` choice in apps/portal/src/alerts/AlertDetail.tsx and EmailPreferences.tsx; threshold entries in apps/portal/src/alerts/bell/AlertBell.tsx
- [ ] T058 [US3] Browser tests in apps/portal/e2e/thresholds.spec.ts and alert-bell.spec.ts; docs/features/alerts.md and apps/api-go/resources/help/alert-notifications.md

## Phase 10: US5 (PR 9, runtime: counters)

- [ ] T059 [P] [US5] Cases: limit passed, warning to critical, period end, reset, rollover, late reading, custom periods from 06:00, 23 and 25 hour days, a month without the anchor day, in contracts/thresholds/v1/ and services/runtime/internal/thresholds/periods_test.go
- [ ] T060 [US5] Period boundaries from `{unit, every, anchor}` in a time zone in services/runtime/internal/thresholds/periods.go
- [ ] T061 [US5] Settled total plus tail from stored observations each minute, late readings marking the period, rollover, in services/runtime/internal/thresholds/counter.go and storage/thresholds.go
- [ ] T062 [US5] Preview by periods over in services/runtime/internal/thresholds/preview.go; measure a month recalculation and record it in research.md

## Phase 11: US5 (PR 10, API and portal: counter limits)

**Independent Test**: quickstart 4.

- [ ] T063 [P] [US5] Tests: one alert per period and per kind of period, `period_ended` sends nothing, current use in the effective read, in apps/api-go/tests/feature/threshold_counter_test.go
- [ ] T064 [US5] Send counter sets, project period alerts and report current use in apps/api-go/domain/thresholds/reconcile.go, effective.go and apps/api-go/domain/devices/runtimethresholds.go
- [ ] T065 [US5] Period limits (hourly, daily, weekly, monthly, custom) as rows of the same table, with current use on a button, in apps/portal/src/thresholds/CounterLimits.tsx
- [ ] T066 [US5] Draw a limit whose period is the bar's with its usual start, and list the others, in apps/portal/src/dashboards/ConsumptionPanel.tsx (FR-018)
- [ ] T067 [US5] Browser test and docs: apps/portal/e2e/thresholds.spec.ts, apps/api-go/resources/help/thresholds.md

## Phase 12: US8 (PR 11, the assistant)

**Independent Test**: quickstart 5, the assistant part.

- [ ] T068 [P] [US8] Tests: tools in general, onboarding and profile subjects; a proposal saves nothing; apply needs `Threshold.manage` and a current revision; scope `profile` or `device`; no stored reading while readings are off; in apps/api-go/tests/feature/assistant_thresholds_test.go and assistant_general_replies_test.go (Done except a test that readings stay unread while they are off: the measurement tools already hold that.)
- [x] T069 [US8] `read_thresholds` and `propose_thresholds` in apps/api-go/domain/assistant/thresholdtools.go, registered in replies.go, activity labels in activity.go
- [x] T070 [US8] Proposal section `thresholds`, decided before the subject scope checks, with scope, in apps/api-go/domain/assistant/proposals.go
- [ ] T071 [US8] Instructions in general_prompt.txt, onboarding_prompt.txt, profile_prompt.txt and switching.go; supplied values count as allowed figures in figures.go (Done as one paragraph appended in replies.go where the tools are offered, so the other prompts and their recorded requests are unchanged; proposed figures reach the check through the tool results.)
- [ ] T072 [US8] The card with ranges, recipients, scope and the preview the portal fetches when asked, in apps/portal/src/assistant/content/ThresholdsProposal.tsx; keep it out of ProfileSections.tsx (Card done. Recipients and the preview wait for alerting (PRs 4 to 8).)
- [ ] T073 [US8] Browser test in apps/portal/e2e/assistant.spec.ts; docs/features/assistant.md, apps/api-go/resources/help/assistant.md; a set of recorded requests (Browser test and docs done. The recorded requests against a live model are left.)

## Phase 13: US9 (PR 12, offers)

**Independent Test**: quickstart 5, onboarding.

- [ ] T074 [P] [US9] Tests: offered once per profile, not where a set exists or after dismissal, only with `Threshold.manage`, in apps/api-go/tests/feature/threshold_offers_test.go
- [ ] T075 [US9] Table `threshold_offer_dismissals`, `GET thresholds/offers` and dismiss in apps/api-go/database/platform/, apps/api-go/domain/thresholds/offers.go, contract and api-client
- [ ] T076 [US9] The offer card in apps/portal/src/thresholds/ThresholdOffer.tsx on apps/portal/src/devices/DeviceOnboarding.tsx (complete), BulkOnboardingRun.tsx and DeviceOverview.tsx
- [ ] T077 [US9] Browser test in apps/portal/e2e/onboarding.spec.ts and bulk-onboarding.spec.ts: one offer for 100 devices (SC-010)

## Phase 14: US9 and finish (PR 13)

- [ ] T078 [US9] Ask once which readings should alert while drafting a profile, and **Suggest thresholds** on the offer, in apps/api-go/domain/assistant/onboarding_prompt.txt, profile_prompt.txt and apps/portal/src/thresholds/ThresholdOffer.tsx
- [ ] T079 Walk through the whole quickstart on the rebuilt stack and record what is not met
- [ ] T080 Move lasting behaviour to docs/features, update docs/roadmap.md and docs/adr/ADR-074-parameter-thresholds.md to Accepted, and freeze specs/048-parameter-thresholds/

## Dependencies

- Phase 2 blocks everything. Phase 3 before 4.
- Phase 5 (runtime) and 6 (API) can be written side by side once T027 is in; they ship
  together. Phase 7 needs both.
- Phases 8 and 9 need 7. Phases 10 and 11 need 7, and are independent of 8 and 9.
- Phase 12 needs 7 (and 8 for recipients in proposals). Phase 13 needs 3; 14 needs 12 and 13.

## Parallel work

Within a pull request, the [P] test and contract tasks can be written together. Across pull
requests, only one should be open against the same files; never stack them.

## Implementation strategy

MVP is phases 2 and 3: thresholds set once and shown on every dashboard. Alerting (5 to 7)
is the next release, then telling people, counters, the assistant and offers, each released
alone.
