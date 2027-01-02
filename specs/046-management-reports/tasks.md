---
description: "Tasks for spec 046, management reports"
---

# Tasks: Management Reports (Spec 046)

**Input**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: included. The constitution requires isolation tests (III), contract updates (IV) and a
check on the rebuilt stack (IX), and SC-003, SC-005, SC-006, SC-009, SC-010 to SC-012, SC-014 and SC-015 are test
results. In each pull request the tests come first and must fail before the code is written.

| Label | Story |
| --- | --- |
| US1 | Make a review and present it (P1) |
| US2 | Ask the assistant for it (P1) |
| US3 | Make it with their own AI agent (P1) |
| US4 | Next month in minutes (P2) |
| US5 | Share it in the portal (P2) |
| US6 | Have it ready, and sent, on time (P3) |
| US7 | Take it into PowerPoint (P2) |
| US8 | Ask about a place (P1) |

The phases follow the owner's order of delivery (2026-12-30): US1, then US8, US3 and US2 with the
assistant, then US7, US4, US5 and US6. Task and pull request numbers keep the names they had.

**[P]**: can run beside the other [P] tasks of its group: other files, nothing unfinished
needed.

**For every pull request**: branch from an updated `main`, never from an open pull request. An API
operation follows
[the Go API's steps](../../apps/api-go/AGENTS.md#adding-or-changing-an-operation): the contract, the
handler and route, tests named `Test_v1_...`, and `apps/api-go/conformance/ported.json`. New user
actions are written to the activity log in the pull request that adds them (FR-038). Run the
touched suites before pushing.

## Phase 1: Setup (PR 0, documents)

- [x] T001 Write spec, plan, research, data model, contracts, quickstart and tasks in specs/046-management-reports/
- [x] T002 Write docs/adr/ADR-070-agents-save-report-drafts.md, docs/adr/ADR-071-issued-reports-outlive-readings.md and docs/adr/ADR-072-report-charts-drawn-in-the-api.md, index them in docs/adr/README.md, update principles V and VII in .specify/memory/constitution.md and docs/roadmap.md
- [x] T003 Run `python3 tooling/docs/check_links.py`; the owner reviews and merges PR 0

## Phase 2: Foundational (PR 1, API: reports and drafts)

**Goal**: a report and its first draft can be made, saved and deleted, without figures. Blocks
everything but PR 5.

- [x] T004 [P] Tests for the definition check: every component, figure and limit of data-model.md, one unit and kind in a measure, a device in two groups, a target for another period, a figure that cannot be combined, a doughnut of an average, pages that point to nothing, a reading the device lacks, a device of another organization, in apps/api-go/domain/reports/definition_internal_test.go
- [x] T005 [P] Tests `Test_v1_...` for list, create, show, save (409 on an old revision), delete and suggestions; another organization, a member without permission, a member who is not the author; in apps/api-go/tests/feature/reports_test.go
- [x] T006 [P] Tests that existing built-in roles get the permissions, that restricted organizations stay inside their ceiling, and that custom roles change nothing, in apps/api-go/tests/feature/report_permissions_test.go
- [x] T007 Migration for `reports`, `report_editions` with its trigger, `report_revisions` and the permissions of built-in roles in apps/api-go/database/platform/, listed in apps/api-go/database/platform/platform.go
- [x] T008 Permissions in apps/api-go/domain/authorization/authorization.go and permissions.go, the defaults in apps/api-go/domain/administration/defaultroles.go and apps/api-go/domain/signup/owned.go, labels in packages/ui/src/lib/permission-labels.ts, `capabilities.reports` in apps/api-go/domain/organizations/organizations.go
- [x] T009 Definition check and limits in apps/api-go/domain/reports/definition.go and limits.go
- [x] T010 Who may do what, in one place, in apps/api-go/domain/reports/access.go
- [x] T011 [P] Periods: weeks and months in a zone, days in a period, the period before, the zone rule of FR-012, with tests for clock changes and leap years, in apps/api-go/domain/reports/period.go
- [x] T012 [P] Starters `management`, `maintenance`, `limits` and `empty`, with measures found, a group for each place and `choices` for each make, in apps/api-go/domain/reports/starters.go
- [x] T013 Create, save (report, texts and actions under one revision, saves within ten minutes folded), delete, activity log, in apps/api-go/domain/reports/saving.go and reports.go
- [x] T014 Operations of step 1 without figures, PDF and issue in contracts/openapi/openapi.json, apps/api-go/routes/api.go and packages/api-client/src/reports.ts
- [x] T015 [P] Add the tables to apps/api-go/domain/administration/platformdeletion.go and its test
- [x] T016 Service `reports-worker` (queue `reports`, 256 MB) and a private `reports` folder shared with `api` and `scheduler` in deploy/compose/compose.app.yml, compose.devices.yml, compose.monitoring.yml, deploy/release/compose.yml, tooling/release/manage.py, verify_local.py, verify_external_database.py, tooling/monitoring/local.py and tooling/claim-api-database; docs/dev/local-setup.md
- [x] T017 Rebuild the API family, run the migration on a copy of a used database, make and delete a report through the API

**Checkpoint**: PR 1 merges. The portal shows only the new permissions under Roles.

## Phase 3: US1, figures (PR 2, API)

**Goal**: a draft has right figures, chart points, alerts and a plain summary.

- [x] T018 [P] [US1] Schema and the fixtures of contracts/report-content.md in contracts/reports/v1/, with a check in contracts' own tests
- [x] T019 [P] [US1] Tests for figures against hand-worked numbers: every key of the definition, `per_day` with an outage, `share`, unequal months, no readings, zero before, unit changed, coverage below 90% in either period, use after a gap across the end of a period, in apps/api-go/domain/reports/content_internal_test.go
- [x] T020 [P] [US1] Tests for the calculation: the same question asked once, unchanged blocks reused, two reads at a time, a failed read leaves the rest, a person who lost `Device.view`, a job run twice, another organization, in apps/api-go/tests/feature/report_calculation_test.go
- [x] T085 [P] [US1] Tests for several devices: each figure's rule for combining, groups that add up to the total, devices in no group, 30 devices, two makes, the order of the rows, one without readings or with low coverage, no verdict below 90% together, in apps/api-go/domain/devices/combined_internal_test.go (FR-008, FR-044, FR-045)
- [x] T113 [P] [US1] Tests for shares: percentages that add up to 100, a slice under 8%, "Others", a row without readings, all zero, in apps/api-go/domain/reports/shares_internal_test.go (FR-049)
- [x] T114 [P] [US1] Tests for targets and prices: met, missed, thin data, per day in a trend, another period unit, one price for both periods, in apps/api-go/domain/reports/targets_internal_test.go (FR-046)
- [x] T021 [P] [US1] Tests for alerts of a period: several devices, the edges of the period, still active at its end, muted ones, the order, in apps/api-go/tests/feature/report_alerts_test.go
- [x] T022 [US1] `ReadPeriod`, one reading over one period with a zone for the days, and points and states for charts, in apps/api-go/domain/devices/periodreading.go, with the comparison's figures; the comparison's own answers unchanged
- [x] T023 [US1] `AlertsRaised`, several devices and a time range in `alertFilter`, in apps/api-go/domain/devices/alerts.go, with the index in the migration of T024
- [x] T024 [US1] Migration for `report_calculations`, `calculation_id` and the alerts index in apps/api-go/database/platform/
- [x] T025 [US1] The job on the `reports` queue in apps/api-go/domain/reports/calculation.go, `reports:prune` in apps/api-go/commands/schedule.go and apps/api-go/tests/feature/scheduler_test.go
- [x] T026 [US1] The content document: texts of figures, marks, verdicts, problems, axes, chart descriptions, coverage and notes, in apps/api-go/domain/reports/content.go and axis.go
- [x] T115 [US1] Targets and prices in apps/api-go/domain/reports/targets.go
- [x] T086 [US1] Devices combined and compared in apps/api-go/domain/devices/combined.go, shares in apps/api-go/domain/reports/shares.go, and a job that goes on in the next one after 90 seconds
- [x] T027 [P] [US1] The platform's message for each component and the summary, with their tests, in apps/api-go/domain/reports/messages.go
- [x] T028 [US1] Calculation and message operations, and the draft with `calculation`, `blocks` and `warnings`, in contracts/openapi/openapi.json, apps/api-go/routes/api.go and packages/api-client/src/reports.ts
- [x] T029 [US1] tooling/verify-reports.mjs: devices with known readings, expected figures worked out on its own, comparison and times
- [x] T030 [US1] Rebuild; run T029 with one reading a minute for a month and one a second for a week, beside ingestion from the simulator; record times, the worker's memory and any ingestion delay in research.md R2 (SC-003, SC-007)
- [x] T087 [US1] Measure a report of 30 devices and 60 readings for a month with tooling/verify-reports.mjs, and record it in research.md R16

**Checkpoint**: PR 2 merges.

## Phase 4: US1, PDF and issuing (PR 3, API)

- [X] T031 [P] [US1] Tests for charts against the fixtures: places of points, bars, rows, slices and spans, a percentage printed for every slice, a gap stays open, limit and target lines, dashed and patterned forms, in apps/api-go/support/pdf/chart_test.go
- [X] T032 [P] [US1] Tests for the document: text by `tests.SamePDF`, one page for each page, rows that go on, page numbers, a two-line message, long names, logo and no logo, in apps/api-go/domain/reports/print_internal_test.go
- [X] T033 [P] [US1] Tests for issuing: each block and warning, old revision or calculation, two people at once, content unchanged after a rename, a late reading and deleted readings (SC-006), files removed when the transaction fails, the trigger, in apps/api-go/tests/feature/report_issuing_test.go
- [X] T034 [P] [US1] Tests for the PDF operation: draft and issued, a reader, another organization, the same SHA-256 every time, a missing file, in apps/api-go/tests/feature/report_pdf_test.go
- [X] T035 [US1] Line, bars over time, doughnut, pie and state charts in apps/api-go/support/pdf/chart.go
- [X] T112 [US1] The rows of a comparison with bars, compared period and target, going on to another page with the message repeated, in apps/api-go/support/pdf/ and domain/reports/print.go
- [X] T036 [US1] Images, wide pages, a footer with page numbers and `Missing` in apps/api-go/support/pdf/wide.go; invoices unchanged by their tests
- [X] T037 [US1] The document's layout in apps/api-go/domain/reports/print.go
- [X] T038 [US1] The logo by the branding rule, with a copy for the edition, from apps/api-go/domain/branding/
- [X] T039 [US1] Issue, delete an edition, files and activity in apps/api-go/domain/reports/issuing.go and files.go; folders without a row in `reports:prune`
- [X] T040 [US1] Operations in contracts/openapi/openapi.json, apps/api-go/routes/api.go and packages/api-client/src/reports.ts
- [ ] T041 [US1] Issue the three examples on the rebuilt stack, print one on A4 in black and white, and look at every page; run a backup and restore with an issued edition (docs/ops/release.md). Done 2026-12-30: `tooling/verify-reports.mjs` issues three reports and reads each PDF twice, and every page was looked at, in grey too; the release's backup archives `STATE_DIR/app` with `reports/`. Open: paper, and the restore drill of the first release that has it

**Checkpoint**: PR 3 merges.

## Phase 5: US1, portal (PR 4)

- [ ] T042 [US1] Try a fetched PDF inside a portal page in Chrome, Edge, Safari and Firefox on the rebuilt stack (research R7); record the outcome there. Chrome and Edge done, Safari and Firefox not yet
- [x] T043 [P] [US1] Vitest for the page against contracts/reports/v1/fixtures/ in apps/portal/src/reports/content.test.tsx
- [x] T044 [P] [US1] Playwright with a mocked API, with axe: make with groups and targets, edit, reorder, change bars to a doughnut, save by itself, conflict, preview, blocks and warnings, issue, download, read on a phone, by keyboard, in apps/portal/e2e/reports.spec.ts
- [x] T045 [US1] List and **New report** in apps/portal/src/reports/ReportsPage.tsx and NewReportDialog.tsx; route, navigation and command palette in apps/portal/src/App.tsx and apps/portal/src/components/PortalCommandPalette.tsx
- [x] T046 [US1] The pages of an edition, one component for editor, reader and full screen: message, the eight components, explanation, in apps/portal/src/reports/pages/; fixed values and a given axis in packages/charts
- [x] T116 [P] [US1] Playwright: full screen by keyboard and remote keys, a group opened, offline after it started, a draft marked, a phone, in apps/portal/e2e/reports-present.spec.ts (FR-048)
- [x] T117 [US1] **Present** in apps/portal/src/reports/PresentView.tsx
- [x] T118 [US1] Measures, groups, targets and prices in one place in apps/portal/src/reports/DevicesPanel.tsx, with the sentence about main meters
- [x] T047 [US1] Editor with the list of pages, **Add a component**, settings of a page, actions and decision, saving by itself and the conflict message in apps/portal/src/reports/ReportEditor.tsx
- [x] T048 [US1] What stands behind a figure (devices, reading, period, limit, target, coverage) in apps/portal/src/reports/FigureDetails.tsx
- [x] T049 [US1] Preview and the issue dialog in apps/portal/src/reports/IssueDialog.tsx and PdfPreview.tsx
- [x] T050 [P] [US1] Stories for each new kit component in apps/storybook/src/components/ (PR 4 added none: everything is built from components the kit has)
- [x] T051 [P] [US1] Guide in apps/api-go/resources/help/reports.md with contexts.json; docs/features/reports.md; retention wording that issued reports stay
- [x] T052 [US1] A designer's pass over screenshots of the pages and the PDF in light, dark and phone width, before the owner sees it
- [ ] T053 [US1] Quickstart 1 to 9, 32 to 34 and 36 on the rebuilt stack. Left: 7 on paper, the screen reader of 9, a real remote in 34
- [ ] T054 [US1] SC-001 with five engineers and SC-008 with three managers; record the results in this file

**Checkpoint**: step 1, the first release. Useful alone, without AI.

## Phase 6: US3, the notice (PR 5)

- [x] T055 [P] [US3] Playwright for both sentences in apps/portal/e2e/agents-reach.spec.ts
- [x] T056 [US3] Say that what an agent reads goes to the person's own AI provider, in apps/portal/src/agents/ConnectPage.tsx and AiAppsSettings.tsx, docs/features/agents.md and apps/api-go/resources/help/

## Phase 6a: US8, tools for places (PR 10)

- [x] T119 [P] [US8] Tests for grouping: the next level and a named one, a branch and its group members, a reading with a place of its own, a device in two places asked for, directly at the place, no place, 30 groups and the rest, by profile, tag, device and named, in apps/api-go/domain/devices/grouped_internal_test.go (FR-051, FR-053)
- [x] T120 [P] [US8] Tests for what is set apart and named: a main meter with its difference, `count_together`, two levels of meters, other units, no readings, no fitting reading, moved in the period, too many with the size of each place, in the same file (FR-053, FR-054)
- [x] T121 [P] [US8] Tests for the tools: another organization, no `Device.view`, no `Entity.view`, the organization's switch, reading data off, 60,000 characters, and a group's figures equal to a report's, in apps/api-go/tests/feature/agent_places_test.go
- [x] T122 [US8] Places, readings of a branch and groups in apps/api-go/domain/devices/grouped.go and places.go, on combined.go
- [x] T123 [US8] `list_places`, `find_readings`, `group_figures` and the place in `find_devices` in contracts/agents/go-tools.json and apps/api-go/domain/agents/
- [x] T124 [US8] The same tools in the assistant, type, path and number of devices of a tagged place, the instructions, and the check of figures, in apps/api-go/domain/assistant/generaltools.go, context.go, general_prompt.txt and figures.go; recorded answers in apps/api-go/tests/template/changes/
- [x] T125 [US8] A simulated plant of three levels with known readings, two makes, a main meter, a moved device, two units and a gap in tooling/verify-places.mjs; measure 30, 50 and 100 readings over a month and record it in research.md R20 (SC-015)
- [x] T126 [P] [US8] docs/features/agents.md, docs/features/assistant.md and docs/features/hierarchy.md

## Phase 6b: US8, in the conversation (PR 15, portal)

- [x] T127 [P] [US8] Playwright with a mocked API and axe: groups as bars, doughnut and table, a group opened, a person who may not see the devices, two places of one name in "@", in apps/portal/e2e/assistant-places.spec.ts
- [x] T128 [US8] The kind `groups` in `assistant_views`: migration, apps/api-go/domain/assistant/views.go, an operation that reads it again for the person, contract and client
- [x] T129 [US8] The groups below an answer in apps/portal/src/assistant/views/, with the drawing of a report's comparison where it exists
- [x] T130 [US8] Paths of places and places of devices in apps/portal/src/assistant/mentionable.ts and its list
- [ ] T131 [US8] tooling/verify-assistant-places.mjs with the 20 questions of SC-014; run it and record results and cost in this file
  - The script is written; `--list` shows what each question needs. The run waits for a yes from whoever pays for the replies.
- [ ] T132 [US8] Guide, and quickstart 37 to 41 on the rebuilt stack
  - Done: the guide; on the rebuilt stack the groups below an answer drawn from kept views, their devices opened, and two places of one name in the "@" list. The steps that need a real reply go with the run of T131.

**Checkpoint**: step 8 is released, if T131 passes.

## Phase 7: US3, tools for own agents (PR 6)

- [X] T057 [P] [US3] Tests for the tools: Read and Read and drafts, private, kept access, unknown field and value refused, wrong reading, outdated, issued edition, several drafts, a reader sees no draft, organization switch off, another organization, 60,000 characters, in apps/api-go/tests/feature/agent_reports_test.go
- [X] T058 [P] [US3] Test that no tool in the catalogue can issue, send, share, schedule or delete a report, in apps/api-go/domain/agents/tools_internal_test.go (SC-011)
- [X] T059 [P] [US3] Move the number matching with its tests from apps/api-go/domain/assistant/figures.go to apps/api-go/support/figures/; the assistant's answers unchanged
- [X] T060 [US3] `list_reports`, `get_report`, `save_report`, and the dates of `list_alerts` in contracts/agents/go-tools.json, apps/api-go/domain/agents/ and apps/api-go/domain/reports/tools.go
- [X] T061 [US3] Numbers, targets, actions and limits to confirm, `set_by` and `origin` in apps/api-go/domain/reports/texts.go
- [X] T062 [US3] Versions, restore and confirming a number: contract, routes, client, tests in apps/api-go/tests/feature/report_versions_test.go
- [X] T063 [US3] In the editor: who drafted a text, numbers and limits to confirm, open questions, versions with **Restore**, in apps/portal/src/reports/
- [X] T064 [P] [US3] docs/features/agents.md, docs/features/reports.md and the guide
- [ ] T065 [US3] Quickstart 10 to 13 with two AI apps (SC-010)

**Checkpoint**: step 2 is released. Every organization has an AI way that leaves the platform's
provider out.

## Phase 8: US2, the assistant drafts (PR 7, API)

- [X] T066 [P] [US2] Tests with recorded answers: a new draft, asking who it is for, three audiences that give different pages, cost left out for an outsider, a doughnut asked for in words, groups taken from places, a change that keeps the person's words, only real changes listed, a limit marked, what cannot be shown, refusal to issue or share, in apps/api-go/tests/feature/assistant_reports_test.go. The tests hold the platform to its part; whether a model chooses the pages for its readers is measured by T075
- [X] T067 [P] [US2] Test that with reading data off no reading, state, alert, figure or earlier edition's text is in any recorded provider request (SC-005), in the same file
- [X] T068 [P] [US2] Tests for the strict check: rewritten once, then the sentence is cut and named; a number from the person is allowed, in apps/api-go/tests/feature/assistant_reports_test.go
- [X] T069 [US2] `draft_report` and the reads it needs in apps/api-go/domain/assistant/reporttools.go, saving and discarding in proposals.go
- [X] T070 [US2] Instructions: audience, one message for each page, a reason for each, no cause, target, action or decision nobody gave, `[[question]]`, what is left out, in apps/api-go/domain/assistant/reports_prompt.txt
- [X] T071 [US2] `report-previews` operations: contract, routes, client and tests, only for the person who asked

## Phase 9: US2, in the conversation (PR 8, portal)

- [X] T072 [P] [US2] Playwright: the draft beside the conversation, change, save, discard, reading data off, in apps/portal/e2e/assistant-reports.spec.ts
- [X] T073 [US2] The draft's pages and card in apps/portal/src/assistant/, "@" for reports, and the assistant on the report's page
- [X] T074 [US2] The control it opens for issuing instead of doing it, in apps/portal/src/assistant/. The one for sharing comes with the dialog it opens (PR 11)
- [ ] T075 [US2] tooling/verify-assistant-reports.mjs with 20 requests; run it and record results and cost in this file (SC-004). The script is written and its known figures were compared with the API's; the run costs money and waits for a yes
- [X] T076 [P] [US2] docs/features/assistant.md, docs/features/reports.md and the guide
- [ ] T077 [US2] Quickstart 14 to 16, and step 1 again with the assistant off and out of allowance (FR-020). Done with a draft put in place of a model's: seen with its figures, saved, opened, stopped at Issue by its question. By hand with the assistant off: apps/portal/e2e/assistant-reports.spec.ts. 14 and 15 with a real model go with T075

**Checkpoint**: step 3, the second release, if T075 passes.

## Phase 10: US7, PowerPoint (PR 14)

- [X] T103 [US7] The two-day trial of research R14; record the outcome there, and a row in DEPENDENCIES.md if a library is chosen
- [X] T104 [P] [US7] Tests: one slide for each page, devices of a group in the notes, the source line, figures equal to the content, in apps/api-go/domain/reports/presentation_internal_test.go
- [X] T105 [US7] apps/api-go/domain/reports/presentation.go, the operation, client and the download in the portal
- [ ] T106 [US7] Open each example in PowerPoint and LibreOffice, edit a chart, apply another template; quickstart 26; guide and docs. The guide and docs are written, and the files pass the schemas (research R14); opening them in PowerPoint and LibreOffice is open

**Checkpoint**: step 7 is released.

## Phase 11: US4, the next period and corrections (PR 9)

- [X] T078 [P] [US4] Tests: next period with open actions and no other old text, also through `save_report` and the assistant, quarters, years, chosen dates, a year earlier, a removed or moved device named, a period that exists, two drafts open, in apps/api-go/tests/feature/report_periods_test.go
- [X] T079 [P] [US4] Tests for figures from an earlier edition: same reading, limit, period, zone and calculation; otherwise left out with the reason, in apps/api-go/domain/reports/earlier_internal_test.go
- [X] T080 [P] [US4] Tests for corrections: version 2 issued, version 1 unchanged and shown as replaced, in apps/api-go/tests/feature/report_corrections_test.go
- [X] T081 [US4] More periods in apps/api-go/domain/reports/period.go; earlier figures in earlier.go; prepare and correct in preparing.go
- [X] T082 [US4] Operations and client for the next period and corrections
- [X] T083 [US4] Portal: **Prepare November**, open actions, the last texts beside the fields, versions of an edition, period choices, in apps/portal/src/reports/ with Playwright
- [X] T084 [US4] Guide, docs/features/reports.md and quickstart 17 to 20; time SC-002 and record it here. On the local stack, 30 December 2026: a report of four meters went from an issued October to an issued November in 5.6 seconds of clicks by script, figures included, so the rest of the five minutes is for reading and writing; a person has not been timed. 17, 19 and 20 were done there. 18 is held by apps/api-go/tests/feature/report_periods_test.go and domain/reports/earlier_internal_test.go: the shared stack's readings were not deleted for it

**Checkpoint**: step 4 is released.

## Phase 12: US5, sharing (PR 11)

- [x] T088 [P] [US5] Tests for the table of rights in data-model.md for every row and column, in apps/api-go/tests/feature/report_sharing_test.go
- [x] T089 [US5] Move the rules for members and roles from apps/api-go/domain/dashboards/sharing.go to apps/api-go/domain/sharing/, dashboards' tests unchanged
- [x] T090 [US5] Migration for `reports.access` and `report_shares`; operations, client, activity; deletion in platformdeletion.go
- [x] T091 [US5] Share dialog with its sentence, **Reports** for readers, in apps/portal/src/reports/ with Playwright
- [x] T092 [US5] Guide, docs and quickstart 21 and 22

**Checkpoint**: step 5 is released.

## Phase 13: US6, schedule (PR 12)

- [x] T093 [P] [US6] Tests: local time in another zone, a clock change, first working day, working days before a meeting and never before the period ends, missed periods, two schedulers at once, the owner has left or lost a permission, reminder once, AI off, a daily report with a clock change, Monday to Friday, the same weekday before, paused at 12 open drafts, 800 editions, in apps/api-go/tests/feature/report_schedule_test.go
- [x] T094 [US6] Migration, `reports:prepare` with a lock shorter than its interval in apps/api-go/domain/reports/schedule.go and due.go, apps/api-go/commands/schedule.go and apps/api-go/tests/feature/scheduler_test.go
- [x] T111 [US6] `day` and `week_before` in definition.go and period.go, use per hour, the limits of R15, the choice under **New report** and in the editor, and a `day` fixture in contracts/reports/v1; time 50 reports due together and record it here. **Done 2026-12-30:** fifty monthly reports of ten meters, due in the same minute on the development stack: all drafts 27 s later, most of it waiting for the next minute, and all figures with one email each 24 s after that
- [x] T095 [US6] Notice and reminder through the notifications people have, brand and links by the existing rules
- [x] T096 [US6] Operations, client, and the control in apps/portal/src/reports/ with Playwright
- [x] T097 [US6] `--schedule` in tooling/verify-reports.mjs, with restarts (SC-009); quickstart 23, 24, 31 and 35. **Done 2026-12-30:** ten daily reports that missed five days each, while the scheduler and the worker were killed six times: each day has one draft with its figures. 23, 31 and 35 are in the tests with a clock that is moved (report_schedule_test.go, schedule_internal_test.go)

## Phase 14: US6, sending (PR 13)

- [X] T098 [P] [US6] Tests: once for each person and version, a retry, an uncertain email, stopped, an outside address with the setting off and on, brand, attachment, the signed link does one thing, in apps/api-go/tests/feature/report_sending_test.go
- [X] T099 [US6] Migration for recipients, deliveries and the organization's setting; apps/api-go/domain/reports/sending.go; mail text for members and for people outside
- [X] T100 [US6] Operations, client and activity; the setting beside the organization's other ones
- [X] T101 [US6] Recipients, sending when issuing, and results in apps/portal/src/reports/ with Playwright
- [X] T108 [P] [US6] Tests for automatic sending: sent once with the platform's messages and no text of a person, each reason to wait and its one notice, pages without content left out, refused before a person issued, an agent's change, several missed periods, a job that runs twice, no agent tool can set it, in apps/api-go/tests/feature/report_automatic_test.go (FR-043, SC-012)
- [X] T109 [US6] Columns, apps/api-go/domain/reports/automatic.go through the issuing function, `automatic` in the schedule's operation and client, the note in **Behind the figures** and its fixture in contracts/reports/v1
- [X] T110 [US6] **Review first** or **Send automatically** in the schedule's control, with when it waits, and the reason on a waiting draft and in the list, in apps/portal/src/reports/ with Playwright
- [X] T102 [US6] Guide, docs and quickstart 25, 29 and 30

**Checkpoint**: step 6 is released.

## Phase 15: Convergence

What a look at the code against the spec found before the close. One pull request, after PR 13.

- [X] T133 [US1] Targets on times above, below and in a state, on screen, in the PDF and on the slides; the devices of groups after a doughnut or a pie (FR-046, FR-029)
- [X] T134 [US1] The management starter compares groups by their targets and draws a line for each of two to four; the text of a times page says when the longest were (US1.1, FR-032)
- [X] T135 [US1] A figure opens the devices it is made of, of its own reading only (US1.3)
- [X] T136 [US1] The day a unit changed is named, with a period on either side of it; the list says who else may open a report; the alerts to choose from are those raised in the period (FR-001, FR-013)
- [X] T137 [US2] The assistant gives no number while figures are still read, and the person can confirm one of its numbers; Share and Send beside what was saved (FR-018, US2.11)
- [X] T138 [US3] An agent changes a report shared with its person to edit; numbers in its actions and decision wait for the person; none in titles, names and labels (FR-022, FR-027)
- [X] T139 [US6] The last change by an AI is remembered however many versions follow (FR-043)
- [X] T140 [US8] `cost`, `average_above` and `average_below` in `group_figures` (FR-051)

## Phase 16: Close

- [X] T107 Run `/speckit-converge`, move what lasts to docs/features/reports.md, update docs/roadmap.md, set ADR-070 to ADR-072, ADR-082, ADR-083 and ADR-084 to Accepted if the owner agrees, and freeze the folder

## Dependencies

```mermaid
flowchart LR
    P0["PR 0"] --> P1["PR 1"] --> P2["PR 2"] --> P3["PR 3"] --> P4["PR 4: step 1"]
    P0 --> P5["PR 5"]
    P4 --> P6["PR 6: step 2"]
    P5 --> P6
    P2 --> P10["PR 10"] --> P15["PR 15: step 8"]
    P5 --> P10
    P10 --> P7
    P6 --> P7["PR 7"] --> P8["PR 8: step 3"]
    P4 --> P14["PR 14: step 7"]
    P7 --> P9["PR 9: step 4"]
    P4 --> P11["PR 11: step 5"]
    P9 --> P12["PR 12"] --> P13["PR 13: step 6"]
    P11 --> P13
```

An arrow means "merged before". PR 5 can go first. Inside a pull request the [P] tests are
written together, then the code in the order listed.

**Smallest useful release**: PRs 1 to 4.
