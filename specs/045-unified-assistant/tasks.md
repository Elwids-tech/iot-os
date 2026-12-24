---
description: "Tasks for spec 045, one assistant for the whole portal"
---

# Tasks: One Assistant for the Whole Portal (Spec 045)

**Input**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: included. The constitution requires isolation tests (III), contract updates (IV)
and a check on the rebuilt stack (IX), and SC-001, SC-002 and SC-008 are test results. In each
pull request the tests come first and must fail before the code is written.

| Label | Story |
| --- | --- |
| US1 | One assistant, one history (P1) |
| US2 | Onboarding keeps guiding people (P1) |
| US3 | Ask what is going on (P1) |
| US4 | Compare devices and see the difference (P2) |
| US5 | Keep it as a dashboard (P2) |
| US6 | Be shown where to do it (P3) |

**[P]**: can run beside the other [P] tasks of its group: other files, nothing unfinished
needed.

**For every pull request**: branch from an updated `main`, never from an open pull request.
An API operation follows
[the Go API's steps](../../apps/api-go/AGENTS.md#adding-or-changing-an-operation): the contract,
the handler and route, tests named `Test_v1_...`, and `apps/api-go/conformance/ported.json`.
Run the touched suites before pushing.

## Phase 1: Setup (PR 1, documents)

- [x] T001 Write spec, plan, research, data model, contracts, quickstart and tasks in specs/045-unified-assistant/
- [x] T002 Write docs/adr/ADR-067-one-assistant-many-subjects.md and docs/adr/ADR-068-readings-to-the-ai-provider.md, index them in docs/adr/README.md, update principle V in .specify/memory/constitution.md, docs/roadmap.md and the status of specs/019-dashboard-assistant/spec.md
- [x] T003 Run `python3 tooling/docs/check_links.py`, open PR 1 with specs/045-unified-assistant/ and merge it

## Phase 2: Foundational (PR 2, API: subjects, same behaviour)

**Goal**: conversations hold subjects, and the portal of today notices nothing. Blocks every
story except PR 8.

### Tests first

- [x] T004 [P] Migration test in apps/api-go/tests/feature/assistant_subjects_test.go: from a database with conversations of all four scopes, replies, files and pending profile and adapter proposals, the counts are equal before and after, each reply and proposal has the subject of its conversation, and `help` became `general` (SC-008)
- [x] T005 Rules test in apps/api-go/tests/feature/assistant_subjects_test.go: one `general` subject per conversation, one subject per target, a target set once and never changed, a deleted target shown as removed, and a proposal of one subject refused when sent with another
- [x] T006 Isolation test in apps/api-go/tests/feature/assistant_subjects_test.go: another person, another organization and a member who lost the subject's permission; the last keeps the text, gets `state: null`, and cannot decide its proposals
- [x] T007 [P] List tests in apps/api-go/tests/feature/assistant_conversations_test.go: one list of every kind, `query` over titles and messages, `subject_kind` with `subject_uuid`, `cursor` with 50 a page, rename with `title` "1 to 120 characters", and `scope` answering as today

### Implementation

- [x] T008 Add the step 1 migration to apps/api-go/database/platform/platform.go as [data-model.md](data-model.md#step-1-conversations-and-subjects): `assistant_subjects` with its unique indexes, `share_page` default true, `titled_by_person` default false, nullable `subject_id`, `page_context` and `evidence`, `assistant_activity`, and the backfill. Rerun tooling/api-go/prepare-test-db
- [x] T009 Create apps/api-go/domain/assistant/subject.go: load, make, find by target, set the target once, `last_used_at`, and today's `allowed()` rules per kind (depends on T008)
- [x] T010 Load `conversation` through a subject in apps/api-go/domain/assistant/conversations.go, so its `Scope`, target, state and memory fields come from the subject and new subjects are written there. A conversation made with the old fields still writes the old columns (depends on T009)
- [x] T011 Move every scope check to the subject of the reply or proposal in apps/api-go/domain/assistant/{adapterproposals,messages,onboardingtools,proposals,sources,worker,workflowtools}.go, and lock the subject with the conversation where a proposal is applied (depends on T010)
- [x] T012 `Index` with search, subject filter and cursor, `Show` with `subjects` and `share_page`, and a new `Update` for `PATCH conversations/{c}` in apps/api-go/domain/assistant/conversations.go, with the route in apps/api-go/routes/api.go (depends on T011)
- [x] T013 `Destroy` for every kind, automation included, with its files, and 409 while a reply runs, in apps/api-go/domain/assistant/conversations.go; add the new tables to apps/api-go/domain/administration/platformdeletion.go and its test (depends on T012)
- [x] T014 [P] Describe the changes of [contracts/api.md](contracts/api.md#conversations-step-1) in contracts/openapi/openapi.json and refresh apps/api-go/conformance/ported.json
- [x] T015 [P] Subject types and `renameConversation` in packages/api-client/src/assistant.ts and index.ts
- [x] T016 Run the whole Go suite and conformance report, with apps/api-go/tests/feature/kept_assistant_test.go and kept_replies_test.go unchanged, then rebuild the API family with `api-migrate api-role` and check quickstart 4 on the stack

**Checkpoint**: today's portal works on subjects. Nothing looks different.

## Phase 3: User Story 1, one assistant and one history (P1), MVP

**Goal**: ask anything in one place, as a full page or beside the current page, and find it
again in one history.

**Independent test**: quickstart 1, 3, 4 and 5.

### PR 3, API: the general agent

- [x] T017 [P] [US1] Choice test in apps/api-go/tests/feature/assistant_switching_test.go: the order of [research R1](research.md#r1-one-conversation-over-four-assistants-fr-001-fr-002-fr-008), one `switch_work` per reply and a second refused, no switch to a kind the person may not use, and text but no tool calls of the other subjects in what the model receives
- [x] T018 [P] [US1] Cost test in apps/api-go/tests/feature/assistant_costs_test.go: Anthropic requests carry the cache marks, two replies start with byte-identical tools and instructions, cached reads and writes are priced, and past 70% of the limit the model is told to finish
- [x] T019 [P] [US1] General agent test in apps/api-go/tests/feature/assistant_general_replies_test.go: citations only to excerpts the person may read, "not in the guides" when nothing covers the question, and no reply from it when `IOT_HELP_AI_ENABLED` is off while the other kinds answer; the exact tool list of every kind, so none that publishes, activates, deploys, deletes, shares, changes access or sends a command can be added unnoticed (FR-038); and one `assistant_activity` row per call with no argument or result in it (FR-040)
- [x] T020 [P] [US1] Evidence test in apps/api-go/tests/feature/assistant_messages_test.go: `evidence` of an execution or a capture is fetched by the server with the person's permissions, text sent with it is ignored, and another organization's is refused as one that is not kept
- [x] T021 [US1] Cached read and write prices in apps/api-go/domain/assistant/catalogue.go, used by `costOf`, with OpenAI's cached input left at full price
- [x] T022 [US1] Cache marks at the end of the fixed instructions and of the conversation so far, in apps/api-go/domain/assistant/stream.go and generate.go (depends on T021)
- [x] T023 [US1] In apps/api-go/domain/assistant/rememberedloop.go let a tool replace the instructions and tools for the remaining steps, and check the cost after each step (depends on T022)
- [x] T024 [US1] Choose the subject and hand over the last six exchanges as text in apps/api-go/domain/assistant/subject.go; `switch_work` for every kind in apps/api-go/domain/assistant/switching.go (depends on T023)
- [x] T025 [US1] The general agent in apps/api-go/domain/assistant/general.go and general_prompt.txt with `switch_work` and `search_guides`; page and date go in the last user message; remove helpagent.go and the help branch of worker.go (depends on T024)
- [x] T026 [US1] `work`, `subject_id`, `draft`, `evidence` and `page_context.page` in apps/api-go/domain/assistant/messages.go beside today's fields; the `subject` and `tool` events in conversations.go (depends on T025)
- [x] T027 [US1] Record each tool call without arguments or results in apps/api-go/domain/assistant/activity.go: "at most 20" targets, outcome `answered`, `refused` or `failed`; prune it in apps/api-go/domain/agents/prune.go after `AgentActivityDays`
- [x] T028 [US1] Make every kind's time limit, a switch included, end inside the job's 120 seconds, with a reply that says it ran out of time, in apps/api-go/domain/assistant/replies.go and messages.go. Onboarding allows 150 today
- [x] T029 [P] [US1] contracts/openapi/openapi.json, apps/api-go/conformance/ported.json, packages/api-client/src/assistant.ts and help.ts for the fields and events of T026
- [x] T030 [US1] Rebuild the API family, ask three questions of different kinds in one conversation with a real key, and record the cached tokens and cost in [research.md](research.md) R2

### PR 4, portal: one conversation

- [x] T031 [P] [US1] apps/portal/e2e/assistant.spec.ts, mocked API, axe after animations settle: three kinds in one conversation, search, rename, delete, full page to docked and back with a draft and a running reply kept, tasks hidden without permission, assistant switched off, and phone width
- [x] T032 [US1] One provider for the open conversation, draft and stream in apps/portal/src/assistant/session.tsx, used by apps/portal/src/panel/context.tsx in place of `askMode` and the slot
- [x] T033 [P] [US1] Take the content renderers out of apps/portal/src/assistant/AssistantPanel.tsx, src/help/HelpPanel.tsx and src/automation/WorkflowAssistant.tsx into apps/portal/src/assistant/content/: Questions, ProfileProposal, AutomationProposal, Citations, FirmwareOffer
- [x] T034 [US1] apps/portal/src/assistant/Conversation.tsx: messages, content, what it is working on, cost, stop, attachments, and a message box that names the provider and what is sent to it (depends on T032, T033)
- [x] T035 [US1] apps/portal/src/assistant/AssistantPage.tsx with the list, search and start page; route `organizations/:organizationUuid/assistant/:conversation?` and the first side menu row in apps/portal/src/App.tsx (depends on T034)
- [x] T036 [US1] The Ask tab with **Open full page** and **Dock** in apps/portal/src/help/HelpPanel.tsx, keeping **This page**, **All guides** and the support links (depends on T034)
- [x] T037 [US1] The automation editor registers its draft and how to apply one, in apps/portal/src/automation/Automation.tsx; "Explain this run" and the telemetry viewer's question send `evidence`, in apps/portal/src/telemetry/TelemetryViewer.tsx (depends on T034)
- [x] T038 [US1] Remove AssistantPanel.tsx and WorkflowAssistant.tsx from apps/portal/src, and point src/profiles/ParameterEditor.tsx and the suggestions of src/assistant/suggestions.ts at `work` (depends on T036, T037)
- [x] T039 [US1] Update docs/features/assistant.md: one assistant, subjects, history, limits, and the target rule of ADR-067

PR 4 also holds T040 to T045. It is released when Phase 4 passes.

## Phase 4: User Story 2, onboarding keeps guiding people (P1)

**Goal**: onboarding works as it does today, inside the one conversation.

**Independent test**: quickstart 2: a vendor API, a webhook, Sparkplug B and OPC UA each reach
an activated device, with an unrelated question in the middle of one.

- [x] T040 [P] [US2] Write today's acceptance cases of the four assistants as a table in specs/045-unified-assistant/checklists/parity.md, each with the test or quickstart step that proves it (SC-001)
- [x] T041 [P] [US2] In apps/api-go/tests/feature/assistant_switching_test.go: a usage question between two onboarding messages leaves state, questions, memory and the pending proposal as they were, and the proposal then applies
- [x] T042 [US2] Move the checklist mapping, questions, adapter proposal and resume from apps/portal/src/adapters/OnboardingAssistant.tsx to apps/portal/src/assistant/content/, and remove the old file (depends on T034)
- [x] T043 [US2] Show the adapter page's own setup steps beside a full-page onboarding conversation in apps/portal/src/assistant/AssistantPage.tsx, and as a collapsed line when docked (depends on T042)
- [x] T044 [US2] Start and continue onboarding through `work` in apps/portal/src/adapters/Routes.tsx and src/devices/DeviceOnboarding.tsx; adapt apps/portal/e2e/onboarding.spec.ts, assistant-firmware.spec.ts and onboarding-firmware.spec.ts without dropping a check (depends on T042)
- [x] T045 [US2] Rebuild `portal` and the API family, run quickstart 1 to 5, look at each screen in light, dark and phone width, and complete checklists/parity.md. Anything that fails blocks the release

**Checkpoint, MVP**: one assistant replaces four. Release PR 2, 3 and 4 together.

### PR 5, removal, after PR 4 is released

- [ ] T046 [US1] Migration in apps/api-go/database/platform/platform.go: backfill rows an older release wrote, then make `subject_id` not null; remove the old request fields and `telemetry-captures/{capture}/diagnose` with its handler, route, contract, tests and client function. The old columns are dropped in a later release

## Phase 5: User Story 3, ask what is going on (P1)

**Goal**: ask about what is on the screen and get an answer from the organization's data.

**Independent test**: quickstart 6 to 8.

### PR 6, API

- [x] T047 [P] [US3] Switch test in apps/api-go/tests/feature/assistant_readings_test.go: off by default; every reading tool answers `readings_off` before a query; `find_devices` has no presence or last seen; the recorded provider request holds no reading, state or alert; onboarding samples, files, captures and executions still work; switching off stops the next call of a running reply (SC-006)
- [x] T048 [P] [US3] Context test in apps/api-go/tests/feature/assistant_page_context_test.go: "selected at most 20", "filters at most 10, values at most 120 characters", "mentions at most 10", 422 over a limit, items of another organization dropped, only `page` and `mentions` used when `share_page` is false, and names sent as data
- [x] T049 [US3] Same-answer test in apps/api-go/tests/feature/assistant_readings_test.go: each shared tool gives the assistant and an agent equal `data` for equal arguments (FR-014)
- [x] T050 [US3] Migration for `organizations.assistant_readings_enabled` (default false) and `assistant_readings_changed_at` in apps/api-go/database/platform/platform.go
- [x] T051 [US3] `PUT assistant/readings`, audited as `assistant.readings_enabled` or `assistant.readings_disabled`, and `readings: {enabled, may_change}` in the settings answer, in apps/api-go/domain/assistant/readings.go, settings.go and routes/api.go, after `setSwitch` in domain/agents/access.go (depends on T050)
- [x] T052 [US3] Resolve and store page context in apps/api-go/domain/assistant/context.go and put it in the last user message from messages.go and general.go
- [x] T053 [US3] The step 2 tools of [contracts/assistant-tools.md](contracts/assistant-tools.md) in apps/api-go/domain/assistant/generaltools.go, calling the functions of domain/devices/agenttools.go and measurements.go, with the untrusted-data sentence, "at most 60,000 characters", and what each call used (depends on T051, T052)
- [x] T054 [P] [US3] contracts/openapi/openapi.json, apps/api-go/conformance/ported.json and packages/api-client/src/assistant.ts for settings, `page_context` and what an answer used

### PR 7, portal

- [x] T055 [P] [US3] apps/portal/e2e/assistant-context.spec.ts: what it sees in words, removing an item, stopping, mentions, the switch with the provider named, the answer when it is off, and an old device with its age
- [x] T056 [US3] `usePageContext` in apps/portal/src/assistant/pageContext.ts, published by devices/DeviceDirectory.tsx, devices/DeviceWorkspace.tsx, alerts/Alerts.tsx, dashboards/DashboardPage.tsx, adapters/Routes.tsx and telemetry/TelemetryViewer.tsx, and never form values
- [x] T057 [US3] The line that says what is seen, with remove and **Stop sharing this page**, and mentions with `SearchableSelect`, in apps/portal/src/assistant/PageContextBar.tsx (depends on T056)
- [x] T058 [P] [US3] The organization's switch in apps/portal/src/agents/AiAppsSettings.tsx, naming the provider before it is turned on
- [x] T059 [P] [US3] **What this used** in apps/portal/src/assistant/content/Used.tsx, and what needs attention on the start page from the overview, alerts and adapter reads in AssistantPage.tsx
- [ ] T060 [US3] Update docs/features/assistant.md and access.md, rebuild, and run quickstart 6 to 8 with a simulated gateway taken offline. Partly run: [research R12](research.md)

**Checkpoint**: the assistant answers live questions where an administrator allows it.

## Phase 6: User Story 4, compare devices and see the difference (P2)

**Goal**: a question about two to four devices becomes a chart, a table and an answer whose
figures the platform calculated.

**Independent test**: quickstart 9 to 12.

### PR 8, runtime and API. Needs only PR 1

- [x] T061 [P] [US4] services/runtime/internal/storage/summary_integration_test.go with hand-calculated series: a gap, irregular spacing, a value equal to the limit, crossings, no readings, one reading, bad quality, a changed unit, and the last reading held no longer than the period or the pause limit
- [x] T062 [P] [US4] apps/api-go/tests/feature/comparison_test.go: numbers, counters and states; "2 to 4 series"; one device over two periods; mixed units 422; another organization 404; a moved device joined; buckets at the device's day start; a first value of zero; every note code of [the contract](contracts/runtime-summary.md)
- [x] T063 [US4] The summary in services/runtime/internal/storage/summary.go inside `beginRangeRead`, sharing the pause rule of history, and `GET /internal/measurements/summary` in services/runtime/internal/app/http.go (depends on T061)
- [x] T064 [US4] apps/api-go/domain/devices/comparison.go: read the parts, join sums, calculate figures and notes; `POST measurements/comparison` in routes/api.go, 30 a minute on a counter of its own (depends on T062, T063)
- [x] T065 [US4] The agent tool `compare_measurements` in contracts/agents/go-tools.json, its copy in apps/api-go/domain/agents, `toolOrder` and tools.go, with a case in tests/feature/comparison_test.go (depends on T064)
- [x] T066 [P] [US4] contracts/openapi/openapi.json, apps/api-go/conformance/ported.json and packages/api-client/src/devices.ts for the comparison
- [x] T067 [US4] Measure a month of one-second readings with services/runtime/internal/storage/summary_bench_integration_test.go (tooling/measure-history-latency.py measures ingestion), write the result in [research.md](research.md) R3, and update docs/features/agents.md and devices.md

### PR 9, the assistant's charts

- [x] T068 [P] [US4] apps/api-go/tests/feature/assistant_views_test.go: "At most 6 per reply", a definition with no reading in it, views of a deleted conversation removed, access lost after the reply, and nothing stored when readings are off
- [x] T069 [P] [US4] apps/api-go/domain/assistant/figures_internal_test.go: matching with rounding, units and percent, a number the person wrote, dates and counts left alone, one correction, then the note
- [x] T070 [P] [US4] apps/portal/e2e/assistant-comparison.spec.ts: chart before text, a changed period, a changed limit, a gap, kW with °C kept apart, keyboard and screen reader names, CSV, and an old conversation without access
- [x] T071 [US4] Migration for `assistant_views` in apps/api-go/database/platform/platform.go, with it in domain/administration/platformdeletion.go
- [x] T072 [US4] `compare` and `show_panel` in apps/api-go/domain/assistant/views.go and generaltools.go: check the panel with `dashboards.Check`, store the view, send the `view` event, and give the model finished figures (depends on T071)
- [x] T073 [US4] The figure check in apps/api-go/domain/assistant/figures.go before a reply completes, and the prompt's rules on limits, two averages, coverage and causes in general_prompt.txt (depends on T072)
- [x] T074 [P] [US4] packages/ui/src/components/comparison-table.tsx with a story in apps/storybook/src/components/ComparisonTable.stories.tsx
- [x] T075 [US4] Draw views in apps/portal/src/assistant/views/: `PanelBody` with a time control and text summary, the table with its limit, CSV, **Open in measurement history** and the note for a changed period (depends on T072, T074)
- [x] T076 [US4] `views` and the `view` event in contracts/openapi/openapi.json, apps/api-go/conformance/ported.json and packages/api-client/src/assistant.ts
- [x] T077 [US4] tooling/verify-assistant-answers.mjs with at least 30 questions on simulated devices with known answers: figures, conclusions, claimed causes, cost and time to the first chart. **Ask the owner before each run: it costs money**. Results: [research R13](research.md)
- [ ] T078 [US4] Rebuild `runtime`, the API family and `portal`, run quickstart 9 to 12, record SC-002 and SC-004 in research.md, and update docs/features/assistant.md. Partly run: [research R12 and R13](research.md)

**Checkpoint**: comparison is useful without saving anything. Do not release it below SC-002.

## Phase 7: User Story 5, keep it as a dashboard (P2)

**Goal**: save what the conversation shows, then change it by asking.

**Independent test**: quickstart 13 to 16.

### PR 10, API

- [x] T079 [P] [US5] apps/api-go/tests/feature/assistant_dashboards_test.go: a new one private to the person, a private one changed, a shared one waiting with its `audience`, a dashboard that moved on answering 409 and `superseded`, no edit permission, access unchanged by a save, `left_out` required, and origin `assistant`
- [x] T080 [P] [US5] apps/api-go/domain/dashboards/suggestions_internal_test.go against contracts/dashboards/v1/panel-suggestions.fixture.json, every case
- [x] T081 [US5] Move the bodies of get and save from apps/api-go/domain/agents/drafts.go to apps/api-go/domain/dashboards/tools.go, taking the person, document and origin. tests/feature/agent_dashboards_test.go stays unchanged
- [x] T082 [US5] The panel rules in apps/api-go/domain/dashboards/suggestions.go, and a document built from devices, readings, type and title (depends on T080)
- [x] T083 [US5] `list_dashboards`, `get_dashboard` and `save_dashboard` in apps/api-go/domain/assistant/dashboardtools.go, with the `dashboard` subject and event, and the proposals `dashboard_change` and `dashboard_panels` in proposals.go (depends on T081, T082)
- [x] T084 [US5] Migration for `assistant_unmet_requests`, unique on day and category, pruned after 400 days, and `record_unmet` in apps/api-go/domain/assistant/unmet.go
- [x] T085 [P] [US5] contracts/openapi/openapi.json, apps/api-go/conformance/ported.json and packages/api-client/src/assistant.ts for the two sections, `audience` and the `dashboard` event

### PR 11, portal

- [x] T086 [P] [US5] apps/portal/e2e/assistant-dashboards.spec.ts: save, open beside the conversation, change, undo, confirm a shared one, a conflict, the editor's draft, what was left out, and phone width
- [x] T087 [US5] The dashboard beside a full-page conversation in apps/portal/src/assistant/DashboardBeside.tsx with `DashboardGrid`, its access and **Undo this change**, offered only while the assistant's version is the latest
- [x] T088 [US5] The saved card with what was left out, the confirmation with who sees it, and the feature request filled in, in apps/portal/src/assistant/content/ (depends on T087)
- [x] T089 [US5] Accept panels into the undoable draft in apps/portal/src/dashboards/DashboardWorkspace.tsx, and publish `editing`
- [ ] T090 [US5] Update docs/features/dashboards.md and assistant.md, rebuild, and run quickstart 13 to 15. Ask the owner to arrange the five people of quickstart 16 (SC-003, SC-007). Partly run: [research R12](research.md)

### Drafts, every setting, and @ (2026-12-24, ADR-069)

- [x] T105 [US5] `draft_dashboard` with every panel setting, `decide_draft` and `find_items` in apps/api-go/domain/assistant/dashboardtools.go and dashboardpanels.go, replacing `save_dashboard`
- [x] T106 [US5] The draft with its readings beside the conversation and in a full-size preview, in apps/portal/src/assistant/content/DashboardDraft.tsx and DraftBeside.tsx; changed and removed panels in the editor's draft
- [x] T107 [US2] Naming anything with "@" in apps/portal/src/assistant/MessageBox.tsx, with `MentionMenu` in packages/ui
- [x] T108 [US5] Everyday requests with a real provider: [research R14](research.md)
- [x] T109 [US2] A coloured tag for what is really named, in the box and in the sent message, in apps/portal/src/assistant/mentions.ts and things.tsx, with `Mention` and `MentionTextarea` in packages/ui
- [x] T110 [US5] Dashboards while readings are off: the names of a device's readings from `get_device_health`

**Checkpoint**: from a question to a private dashboard in one conversation.

## Phase 8: User Story 6, be shown where to do it (P3)

**Goal**: guided steps on the page, and what is new, from the approved guides. Needs only PR 4.

**Independent test**: quickstart 17, and the news with the assistant switched off.

### PR 12, tours and news

- [x] T091 [P] [US6] apps/api-go/tests/feature/help_guidance_test.go and domain/help/tours_internal_test.go: each rule of [contracts/guides.md](contracts/guides.md) refused when broken ("At most 8 steps", unknown page, capability or tour, a repeated id), news once per person, after `until`, without permission, and with AI off
- [x] T092 [P] [US6] apps/portal/e2e/guide-tours.spec.ts: steps over two pages, a control that is missing, no permission, leaving a tour, keyboard, and reduced motion
- [x] T093 [US6] Parse and check `tours` and `news` in apps/api-go/domain/help/catalog.go, add `dashboards.share` to the capabilities in help.go, and return both from `Page` and `Show` (depends on T091)
- [x] T094 [US6] Migration for `help_news_seen` and `POST help/news/{id}/seen` in apps/api-go/domain/help/tours.go and routes/api.go, with contracts/openapi/openapi.json, conformance/ported.json and packages/api-client/src/help.ts (depends on T093)
- [x] T095 [US6] `offer_tour`, by an id from the guides the person may read, in apps/api-go/domain/assistant/tours.go (depends on T093)
- [x] T096 [P] [US6] packages/ui/src/components/guide-marker.tsx with a story in apps/storybook/src/components/GuideMarker.stories.tsx
- [x] T097 [US6] Run a tour across pages in apps/portal/src/help/tour.tsx, and show news on **This page** in HelpPanel.tsx (depends on T094, T096)
- [x] T098 [P] [US6] apps/portal/scripts/check-guides.mjs, in the `lint` script of apps/portal/package.json: every control a guide names is marked by a `data-guide` in apps/portal/src

### PR 13, the first tours

- [x] T099 [US6] Write three tours, share a dashboard, add an alert and connect a device, in apps/api-go/resources/help/*.md, mark their controls with `data-guide`, and add the news for the assistant itself. Sharing a dashboard and the news came with PR 12
- [ ] T100 [US6] Describe tours and news for writers in docs/features/assistant.md, rebuild, and run quickstart 17. Partly run: [research R12](research.md)

## Phase 9: Polish and release

- [ ] T101 [P] After two weeks on the pilot, count switches per reply and refusals in `assistant_activity`, and write what to change in specs/045-unified-assistant/research.md R1
- [x] T102 [P] Security review of what reaches the model and what a tool can do: apps/api-go/domain/assistant/{context,generaltools,dashboardtools,switching}.go, with device names and guide text that carry instructions. Findings: [research R11](research.md)
- [ ] T103 Ship each step to the pilot when the owner asks, the runtime before the API for PR 8, and run that step's quickstart there. Before readings are turned on widely, ask the owner about the shared daily allowance (docs/ops/pilot.md)
- [ ] T104 Set ADR-067 and ADR-068 in docs/adr/ to Accepted when the owner says so, drop the old conversation columns in apps/api-go/database/platform/platform.go one release after PR 5, and freeze specs/045-unified-assistant/

## Dependencies

```text
PR 1 ─┬─ PR 2 ── PR 3 ─┬─ PR 4 (US1 + US2, MVP) ─┬─ PR 5, once released
      │                │                         ├─ PR 12 ── PR 13 (US6)
      │                └─ PR 6 ── PR 7 (US3), also needs PR 4
      └─ PR 8 ──────────── PR 9 (US4), also needs PR 7 ── PR 10 ── PR 11 (US5)
```

- US2 shares PR 4 with US1, because the old onboarding goes only when the new one works.
- US4 needs US3's switch and reading tools. US5 needs US4's views. US6 needs only US1.
- Within a pull request: tests, migration, API, contract and client, portal, documents, stack.

## Parallel work

| When | At the same time |
| --- | --- |
| After PR 1 | PR 2 and PR 8: other domains, no shared file but the contract and ported.json |
| After PR 3 | PR 4 (portal) and PR 6 (API) |
| After PR 4 | PR 7 and PR 12 |
| Inside PR 2 | T004 with T007; T014 with T015 |
| Inside PR 3 | T017 to T020 |
| Inside PR 9 | T068, T069, T070 and T074 |

PR 2, 6, 9, 10 and 12 each add a migration: the later one to merge takes a later timestamp.

## Implementation strategy

1. **MVP**: PR 1 to 4. Four assistants become one and nothing else changes. Stop and use it.
2. **PR 6 and 7**: live questions, tried in one organization with the switch on.
3. **PR 8 and 9**: comparison, released only when the question set passes.
4. **PR 10 and 11**, then **PR 12 and 13**. Each is released alone.
