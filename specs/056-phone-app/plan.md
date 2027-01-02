# Implementation Plan: The Phone App

**Branch**: `spec/056-phone-app` | **Date**: 2027-01-01 | **Spec**: [spec.md](spec.md)

**Input**: spec 056, with the owner's decisions D1–D4 of 2027-01-01

## Summary

At phone width the portal gets a tab bar, one-row headers, and its alert, home, device and dashboard
screens arranged as in [the drawings](mockups/dark.webp). It stays one application: the same
addresses, permissions and components, with the phone arrangement chosen where the portal already
chooses it (`useIsMobile()`, `max-md:`).

Three things the screens say are not answered by the API today, so it gains them first: which alerts
are **for me**, what an alert's reading is now, and one main reading for each device. The runtime
already answers the latest readings of 100 devices in one request, so **it does not change**, and no
table or column is added.

Choices and what else was considered: [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27 (`apps/api-go`), TypeScript, React 19 (portal, kit)

**Primary Dependencies**: existing only: React Router, TanStack Query and Table, Radix, ECharts
through `packages/charts`. No gesture, navigation or mobile library is added

**Storage**: none added. Reads `automation_alerts`, `notifications`, `device_configurations` and the
runtime's latest readings ([data model](data-model.md))

**Testing**: Go tests on PostgreSQL with contract conformance; Vitest; mocked Playwright at 320, 360
and 390 px and at 200% text, with axe; the rebuilt stack; an iPhone and an Android phone

**Target Platform**: the browsers of spec 033, and the installed app on iOS 16.4+ and Android

**Project Type**: web application: the API, the portal and the kit

**Performance Goals**: Devices with its readings under 2 s on a mid-range phone on 4G with 5,000
devices, and at most 0.3 s slower than without (SC-006); a tab opens from what is already loaded

**Constraints**: nothing changes at 768 px and wider (FR-042); the admin app shares the kit and keeps
its phone header; nothing of an organization is stored on the phone (spec 033, FR-015)

**Scale/Scope**: 2 new read operations and 3 additions to existing ones; 4 kit components; 8 screens;
9 pull requests after this one

## Constitution Check

| Principle | Result |
| --- | --- |
| I. The control plane owns intent | Pass. The portal asks only the API, which asks the runtime for latest readings as it does today. |
| II. Immutable versions, explicit activation | Pass. Nothing is published or activated here. |
| III. Tenant isolation | Pass, with tests required: another organization's alerts and devices are absent from both new operations, and **For you** never holds another person's. |
| IV. Contracts first | Pass. OpenAPI and `api-client` in the pull request that adds each operation. |
| V. AI proposes, people approve | Pass. **Ask why** writes a question and sends nothing. Without the assistant its tab and button are absent and nothing else changes. |
| VI. Show uncertainty | Pass. A reading says its age and quality; "never reported" and "cannot be read now" are different answers; an acknowledgement shows only once it is confirmed. |
| VII. Durable, idempotent messaging | Not touched. |
| VIII. One design system | Pass. New parts are kit components with stories; lists stay `CollectionPage` with `DataTable`. The Phones section of the design system is rewritten with the shell. |
| IX. Verified where it runs | Pass. Each pull request on the rebuilt stack; real phones before the spec is frozen. |

**After design**: unchanged. Nothing for Complexity Tracking.

**No decision record is needed.** ADR-047 already says that the portal is the app and a store app
wraps it later. The bell giving way to **For you** on phones changes one requirement of spec 022
(FR-008), which spec 056 records in D2.

## Design in brief

- **One list of destinations.** The side menu's groups move out of `App.tsx` into
  `shell/navigation.ts`. The side menu, the tab bar, the phone menu and search read the same list,
  so a destination added later cannot be missing on phones ([R1](research.md#r1-one-list-of-destinations)).
- **The address decides the tab.** `/devices/...` is the Devices tab wherever it was opened from. Each
  tab remembers its last address and scroll position, in memory only ([R2](research.md#r2-what-a-tab-remembers)).
- **The header learns it is in an app.** `PageHeader` takes its phone form from a context that only the
  portal provides. The admin app gives none and keeps today's ([R3](research.md#r3-the-one-row-header)).
- **A page's own bottom bar wins.** Every such bar already carries `data-sticky-bar`; one style rule
  hides the tab bar while one is on the page ([R4](research.md#r4-two-bars-never-stack)).
- **Readings arrive beside the list.** Lists answer as today; `alert-readings` and `device-readings`
  fill in the values a moment later, so a slow runtime never holds up a list
  ([R6](research.md#r6-readings-are-asked-for-separately)).
- **One rule for the main reading**, in the API, used by the list and the device page
  ([R7](research.md#r7-the-main-reading)).
- **Same pages, another arrangement.** No page is copied for phones. Where the order differs, the page
  composes the same parts differently, as `DeviceOverview` does today.

## Project Structure

### Documentation (this feature)

```text
specs/056-phone-app/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/api.md, contracts/screens.md
├── mockups/dark.webp, mockups/light.webp
├── checklists/requirements.md
└── tasks.md
```

### Source Code (repository root)

```text
apps/api-go/
├── domain/devices/             # alerts.go (for me, severity order), bell.go (waiting),
│                               # alerttrigger.go (many at once), new alertreadings.go, devicereadings.go
├── routes/api.go, conformance/ported.json
├── tests/feature/              # alerts_for_me, alert_readings, device_readings
└── resources/help/             # phone-app.md, alerts.md, devices.md, dashboards.md
apps/portal/src/
├── shell/                      # new: navigation.ts, PhoneTabs.tsx, PhoneMenu.tsx, tabMemory.ts, appStart.ts
├── App.tsx                     # uses shell/; the side menu is not drawn at phone width
├── alerts/                     # views, sections, one-tap acknowledge, one alert's order
├── home/                       # PhoneHome.tsx beside HomePage.tsx, over the same data
├── devices/                    # rows with a reading; the Overview with controls
├── dashboards/                 # model.ts: two columns; the list starred first
└── assistant/                  # the tab, the message box above the keyboard
packages/ui/                    # tab-bar, phone header, phone rows in DataTable, reading tile; stories
packages/api-client/, contracts/openapi/
docs/dev/design-system.md, docs/features/{portal-on-phones,alerts,devices}.md
```

**Structure Decision**: the shell becomes a folder because three callers now share what `App.tsx` keeps
to itself. Screens stay in their domains. Nothing is called "mobile app": the store app will show this
portal, so it needs no folder here.

## Delivery

Each pull request starts from `main` once those it depends on have merged. None is stacked. Every one
can be released by itself.

| PR | Content | Needs | A person notices |
| --- | --- | --- | --- |
| 0 | These documents | | nothing |
| 1 | API: **for me**, severity order, the waiting count, alert readings | 0 | nothing yet |
| 2 | API: a device's main reading | 0 | nothing yet |
| 3 | The shell: tab bar, menu, one-row header, what a tab remembers. The bell stays in the header | 1 | getting around |
| 4 | Alerts and one alert; the bell becomes **For you** | 3 | dealing with alerts |
| 5 | Home | 4 | what needs me. **First release to the pilot** |
| 6 | Devices | 2, 3, and the list rows of 4 | readings in the list |
| 7 | One device, with its controls | 6 | changing a value beside its effect |
| 8 | Dashboards and the assistant | 3 | gauges two to a row. **Second release** |
| 9 | Nothing was lost, real phones, docs, freeze | all | |

PR 1 and 2 can be built at the same time, and so can 5, 6 and 8 once their own needs have merged.

**Drawings first.** PR 3 to 8 each start with the screens of their part that are not drawn yet, for the
owner to look at before the code. What they have to show is in [screens.md](contracts/screens.md).

### Working with other specs

- **Spec 053** (escalation), pull request 1, lets anyone told acknowledge an alert and answers
  `may_acknowledge`. The portal asks one function, `mayAcknowledge(alert)`. It reads
  `may_acknowledge` when the API sends it and the manage permission otherwise, so either can merge first.
- **Spec 048** (thresholds) will raise alerts that have no automation. `alert-readings` answers from the
  alert's trigger, so its pull request 5 adds its own way to find one and the screens need nothing.
- **Spec 018**, pull request 4, starts telling people about offline alerts. They then appear in
  **For you** by themselves, because it reads the bell.
- **Spec 055** (analytics), pull request 3, records opening alerts, devices and dashboards in the
  portal. Those calls sit in the pages, not in the side menu or the bell, so that they also count here.
  Whichever merges second checks it.

## Risks

| Risk | What is done |
| --- | --- |
| Something of today's phone pages goes missing | The inventory in [screens.md](contracts/screens.md) is a test in PR 9, and each pull request ticks its part |
| A page relies on the side menu or the bell being there (guide tours, browser tests) | PR 3 runs the whole portal suite and the tours at phone width, not only the phone tests |
| The keyboard covers the message box on iPhones, which browsers on a computer do not show | Checked on a real iPhone in PR 8, not left to PR 9 |
| The first reading of some profiles is a poor choice, such as a battery | Counted on the pilot in PR 9: how many devices show a reading nobody would pick. That decides whether choosing one is worth building |
