# Tasks: The Phone App

**Input**: [spec.md](spec.md), [plan.md](plan.md), [research.md](research.md),
[data-model.md](data-model.md), [the API](contracts/api.md), [the screens](contracts/screens.md),
[quickstart.md](quickstart.md)

**Tests**: included. The constitution requires proof of tenant isolation (III) and tests for every
contract operation (IV).

**Format**: `[ID] [P?] [Story?] description with path`. `[P]`: a different file and no dependency on an
unfinished task. Each pull request starts from `main` after those it needs have merged, runs the pr-gate,
rebuilds the affected containers, is looked at on the running application at 390 px in dark and light,
and ticks its tasks. API tasks follow
[the API's rules](../../apps/api-go/AGENTS.md#adding-or-changing-an-operation). A changed help guide also
needs an SQL file in `apps/api-go/tests/template/changes`. New kit components get a story.

## Phase 1: Setup (PR 0, documents)

- [x] T001 Write the spec, drawings, plan, research, data model, contracts, quickstart and tasks
- [X] T002 Run `python3 tooling/docs/check_links.py`; the owner reviews and merges the documents pull request

## Phase 2: Foundational

### PR 1: alerts in the API

- [x] T003 [P] [US2] Write `apps/api-go/tests/feature/alerts_for_me_test.go`: `for=me` with an alert told only, assigned only, both (once), told to somebody else, muted, assigned with its notification pruned; combined with `condition`, `acknowledged` and `group=source`; any other value 422; `sort=-severity` and its 422 with `group`; `waiting` for the same cases and 0 for someone who is not a member; another organization's alerts absent
- [x] T004 [P] [US2] Write `apps/api-go/tests/feature/alert_readings_test.go`: every case of [the contract](contracts/api.md#get-alert-readingsalerts-pr-1): a comparison, a hysteresis, a window, several readings, an offline alert, a definition without its alert step; 0 and 101 UUIDs; another organization's left out; no `Device.view`; a runtime that fails
- [x] T005 [US2] Describe the additions and `v1.alert-readings` in `contracts/openapi/openapi.json`; add them to `packages/api-client/src/alerts.ts` and `index.ts`
- [x] T006 [US2] Add `forMe` to `alertFilter` and the severity order in `apps/api-go/domain/devices/alerts.go`, and `waiting` in `bell.go` from the same condition
- [x] T007 [US2] Generalise `alertTrigger` to `alertWatches` for many alerts in `apps/api-go/domain/devices/alerttrigger.go`, with one query for the steps and one for the names. The alert page's answers do not change
- [x] T008 [US2] Write `apps/api-go/domain/devices/alertreadings.go` and its route in `routes/api.go`, one runtime request for all devices; add the changed and new operations to `conformance/ported.json`
- [x] T009 [US2] Look at the query plan of `for=me` with 10,000 notifications and 50,000 alerts on a throwaway database; record it in the pull request

### PR 2: a device's main reading in the API

- [x] T010 [P] [US4] Write `apps/api-go/tests/feature/device_readings_test.go`: the alert's reading wins, the more severe alert wins, a muted alert does not; otherwise the profile's first reported one, not the runtime's first; a location or a list passed over; stale, uncertain, bad at the source; never reported; deactivated; hosted, without anything of the pipe's owner; another organization's left out; no `Device.view`; a runtime that fails
- [x] T011 [US4] Describe `v1.device-readings` in `contracts/openapi/openapi.json` and add it to `packages/api-client/src/devices.ts` and `index.ts`
- [x] T012 [US4] Write `apps/api-go/domain/devices/devicereadings.go` by [R7](research.md#r7-the-main-reading), its route and its entry in `conformance/ported.json`. It uses the reading of many alerts' steps (`alerttrigger.go`) and of the newest values (`readingsnow.go`) from PR 1, and brings the same files until that has merged

**Checkpoint**: both operations answer on the rebuilt stack. No page has changed.

## Phase 3: User Story 1, moving around (P1, PR 3)

**Goal**: five tabs, one menu, one-row headers. **Independent test**: quickstart 1, 2, 14 and 15.

- [x] T013 [US1] Draw the menu, search, **More actions**, a long title and 200% text ([to draw](contracts/screens.md#shell)); the owner looks at them
- [x] T014 [US1] Move the destinations, their permission rules and `activeFor` from `apps/portal/src/App.tsx` to `apps/portal/src/shell/navigation.ts` with `tab` and `computer`, and test in `navigation.test.ts` that every destination is a tab or in the menu, for each permission
- [x] T015 [P] [US1] Add `packages/ui/src/components/tab-bar.tsx` with its story: 44 px targets, the current tab, a count read out with its name, the phone's inset, `keepToastsAbove`, hidden by `[data-sticky-bar]` and by an open keyboard
- [x] T016 [P] [US1] Add `PhoneBarContext` and the one-row header to `packages/ui/src/components/page-header.tsx` by [R3](research.md#r3-the-one-row-header), with stories for a main and an inner screen. Without the context it draws as today: the admin app's tests pass unchanged
- [x] T017 [US1] Write `apps/portal/src/shell/tabMemory.ts` and its test: addresses and scroll by tab, the current tab's tap, empty after sign-out and another organization, giving up when the person scrolls
- [x] T018 [US1] Write `apps/portal/src/shell/PhoneTabs.tsx` and `PhoneMenu.tsx`: fewer than two tabs leave the menu alone; the number from `waiting`; account items shared with `AccountMenu`; switching organization keeps the section
- [x] T019 [US1] Use them in `App.tsx` at phone width; do not draw the side menu there; no tab bar in a kiosk, a presented report, or before an organization is open
- [x] T020 [US1] Write `apps/portal/src/shell/appStart.ts` ([R12](research.md#r12-back-when-a-push-opened-the-app)) with its test, called in `main.tsx` before the router
- [x] T021 [US1] Replace `expectShellReachable` in `apps/portal/e2e/phone.spec.ts`; add `apps/portal/e2e/phone-shell.spec.ts`: each tab, memory, back, the menu for a manager and a viewer, the assistant off, unsaved changes, axe in dark and light
- [x] T022 [US1] Run the whole portal suite, where the tests at 768 px and wider pass unchanged (SC-009), and make the guide tours and the other phone-width tests reach pages through the new shell
- [x] T023 [US1] Rewrite the Phones section of `docs/dev/design-system.md` (app bar, tab bar, bottom bars)

**Checkpoint**: everything of today is reachable at phone width, and nothing differs at 768 px.

## Phase 4: User Stories 2 and 3, alerts (P1)

### PR 4: Alerts and one alert

**Independent test**: quickstart 3 to 6 from the list and the alert, 9 and 13.

- [x] T024 [US2] Draw what [Alerts](contracts/screens.md#alerts) and [One alert](contracts/screens.md#one-alert) have to draw; the owner looks at them
- [x] T025 [US2] Add rows and sections for phones in `packages/ui/src/components/phone-list.tsx` by [R10](research.md#r10-lists-on-phones), with stories for selecting, empty and failed sections. Lists without them draw as today
- [x] T026 [US2] Add `mayAcknowledge`, the views and their addresses to `apps/portal/src/alerts/model.ts` with tests: **For you** opens first only when it has an active alert, and an address that names a view or a filter wins
- [x] T027 [US2] Write the phone row in `apps/portal/src/alerts/AlertRow.tsx`: why in one line by kind, the value with its age from `alert-readings`, the check by [R9](research.md#r9-acknowledging-from-a-row), a refusal on the row
- [x] T028 [US2] Give `apps/portal/src/alerts/Alerts.tsx` the views, sections and header tools at phone width; keep the filters, sort, selection, mutes and event log reachable
- [x] T029 [US2] Add **What I was told** in `apps/portal/src/alerts/ToldList.tsx` from the bell's list, with mark all read, sound and my notifications; leave the bell out of the phone header. Opening an alert marks it read, as today
- [x] T030 [US3] Reorder `apps/portal/src/alerts/AlertDetail.tsx` at phone width, keep the bottom bar after acknowledging with who did it, and add **Ask why** with `start({ text })`, absent without the assistant
- [x] T031 [US3] Extend `apps/portal/e2e/phone.spec.ts` and add `phone-alerts.spec.ts`: acknowledging from a row and the alert, nothing shown as acknowledged while the answer is held back or refused (SC-007), a viewer, repeats, an unavailable runtime, first alert within the top quarter at 390 × 844 (SC-002), every part of the alert present for an automation, offline and cleared alert
- [x] T032 [US2] Say how alerts look on a phone in `docs/features/alerts.md`, `apps/api-go/resources/help/alerts.md` and `alert-notifications.md`
- [x] T060 Add pull to refresh to the installed app: `packages/ui/src/components/pull-to-refresh.tsx` and `apps/portal/src/pwa/refreshPage.ts` by [R15](research.md#r15-pull-to-refresh), with browser tests for a pull that is long enough, one that is not, a sheet, unsaved words and a browser's tab

### PR 5: Home

**Independent test**: quickstart 3 and 4 from Home.

- [x] T033 [US2] Draw Home's [other states](contracts/screens.md#home); the owner looks at them
- [x] T034 [US2] Write `apps/portal/src/home/PhoneHome.tsx` over the overview and `alerts?for=me&sort=-severity&per_page=5`: the headline, the first alert with the chart of `TriggerSummary`, up to four rows from `AlertRow`, then what Home has today. Alerts are asked for again every 15 s, as the bell is. A part that fails says so alone
- [x] T035 [US2] Use it in `apps/portal/src/home/HomePage.tsx` at phone width; the page at 768 px does not change
- [x] T036 [US2] Add `apps/portal/e2e/phone-home.spec.ts`: one, several, none for me, none at all, offline first, a viewer, a failed part, one tap to acknowledge (SC-001)

**Checkpoint**: first release to the pilot.

## Phase 5: User Stories 4 and 5, devices (P2)

### PR 6: Devices

**Independent test**: quickstart 8 and 9.

- [x] T037 [US4] Draw what [Devices](contracts/screens.md#devices) has to draw; the owner looks at them
- [x] T038 [US4] Write `apps/portal/src/devices/reading.ts` with its test: the row's words in the order of [the data model](data-model.md#main-reading-of-a-device)
- [x] T039 [US4] Give `apps/portal/src/devices/DeviceDirectory.tsx` a phone row with readings from `device-readings`, asked for after the list and every 15 s, and a place kept free so that nothing jumps; header tools; **Add device**
- [x] T040 [US4] Add `apps/portal/e2e/phone-devices.spec.ts`: each state of a row, eight devices in sight at 390 × 844 (SC-003), an unavailable runtime, filters, selecting
- [x] T041 [US4] Measure SC-006 as the quickstart says and record it in the pull request

### PR 7: one device

**Independent test**: quickstart 10 and 11.

- [x] T042 [US4] Draw what [One device](contracts/screens.md#one-device) has to draw; the owner looks at them
- [x] T043 [P] [US4] Add `packages/ui/src/components/reading-tile.tsx` with its story: name, value, age, trend, quality
- [x] T044 [US4] Arrange `apps/portal/src/devices/DeviceOverview.tsx` at phone width: the open alert, the main reading, twelve tiles at most and how many more, a reading's sheet with chart, threshold and **Add to dashboard**
- [x] T045 [US5] Put `DeviceControls` under the readings at phone width, with no heading when there are none; drop the Control tab there, open `/control` at the controls, and make `/commands` an inner screen in `apps/portal/src/devices/DeviceWorkspace.tsx` ([R14](research.md#r14-controls-on-the-overview))
- [x] T046 [US5] Add `apps/portal/e2e/phone-device.spec.ts`: order, tiles and the rest, a switch, a number and a choice, nothing shown as set before the device reports it (SC-007), uncertain, no permission, old addresses; run `building-controls.spec.ts` and `device-control-tiles.spec.ts`
- [x] T047 [US4] Say how devices look on a phone in `docs/features/devices.md`, `apps/api-go/resources/help/devices.md` and `device-controls.md`

## Phase 6: User Stories 6 and 7 (P2, P3, PR 8)

**Independent test**: quickstart 12 and 17.

- [x] T048 [US6] Draw what [Dashboards and assistant](contracts/screens.md#dashboards-and-assistant) has to draw; the owner looks at them
- [x] T049 [US6] Derive two columns in `responsiveLayouts` in `apps/portal/src/dashboards/model.ts` by [R11](research.md#r11-dashboards-in-two-columns), with tests for reading order, an odd one, the least width, and a saved layout left as it was; use it in `DashboardGrid.tsx`
- [x] T050 [US6] List starred dashboards first at phone width in `apps/portal/src/dashboards/LibraryPage.tsx`, and put the dashboard's tools in the one-row header in `DashboardWorkspace.tsx`
- [x] T051 [US7] Give `apps/portal/src/assistant/AssistantPage.tsx` the one-row header with conversations and new, keep the message box above the keyboard, and **Ask** on inner screens opening the panel over the page
- [x] T052 [US6] Change the one-column test in `apps/portal/e2e/phone.spec.ts`; add `phone-dashboards.spec.ts` with every kind of panel, and `phone-assistant.spec.ts` with leaving and returning during an answer
- [ ] T053 [US7] Check the message box with the keyboard open on a real iPhone and a real Android phone

**Checkpoint**: second release to the pilot.

## Phase 7: Finish (PR 9)

- [X] T054 Turn the "Today, then" tables of [screens.md](contracts/screens.md) into `apps/portal/e2e/phone-inventory.spec.ts` (SC-004, SC-005)
- [X] T055 Check every palette of Forge, the older looks, and a customer's brand at phone width with axe (FR-038, SC-008)
- [X] T056 Check that the events of spec 055 are recorded from the new screens, if its portal part has merged. Not merged when this spec was frozen: spec 055 records them from these screens with its own portal part
- [ ] T057 Run the whole quickstart on the pilot's release with an iPhone and an Android phone, together with spec 033's T102 and T116; record SC-010 with five people and the count of poor main readings
- [X] T058 Rewrite `docs/features/portal-on-phones.md` and `apps/api-go/resources/help/phone-app.md`; update `docs/roadmap.md` with the store app as the next spec; add what surprised us to `docs/dev/gotchas.md`
- [X] T059 Freeze the spec

## Dependencies and order

```text
PR 0 ─┬─ PR 1 ── PR 3 ─┬─ PR 4 ── PR 5
      │                ├─ PR 6 ── PR 7
      └─ PR 2 ─────────┘
                       └─ PR 8            all ── PR 9
```

- PR 6 needs both PR 2 and PR 3, and takes `PhoneList` (T025) from PR 4. If PR 6 is built first, it brings
  T025 with it.
- Drawings (T013, T024, T033, T037, T042, T048) can be made ahead, all at once if the owner likes.

## Parallel work

PR 1 with PR 2. After PR 4: PR 5, PR 6 and PR 8, each in its own worktree. Within a pull request the tasks
marked `[P]`.

## Requirements and where they are built

| Requirements | Tasks |
| --- | --- |
| FR-001–FR-007 | T014–T022 |
| FR-008–FR-011 | T034–T036 |
| FR-012–FR-019 | T003, T006, T025–T029, T031 |
| FR-020–FR-022 | T030, T031 |
| FR-023–FR-027 | T010–T012, T037–T041 |
| FR-028–FR-031 | T042–T046 |
| FR-032–FR-034 | T049, T050, T052 |
| FR-035, FR-036 | T051–T053 |
| FR-037 | T003, T004, T010, and the viewer in every browser test |
| FR-038 | T055 |
| FR-039–FR-041 | the phone tests of each pull request: T021, T031, T036, T040, T046, T052 |
| FR-042 | T016, T022, T035, and the existing suites unchanged |
| FR-043 | T023, T032, T047, T058 |
| FR-044 | T056 |
| FR-045 | T060 |

## Implementation strategy

PR 1, 3, 4 and 5 are the first useful whole: open the app, see what needs you, deal with it. Devices and
dashboards work meanwhile as they do today, inside the new shell. Stop there if the pilot says the
direction is wrong; nothing after it is needed for what came before.
