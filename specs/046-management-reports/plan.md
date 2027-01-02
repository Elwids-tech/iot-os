# Implementation Plan: Management Reports (Spec 046)

**Branch**: `spec/046-management-reports` | **Date**: 2026-12-24 | **Spec**: [spec.md](spec.md)

**Input**: spec 046, with the owner's decisions of 2026-12-24, 29 and 30.

## Summary

A **report** says what to show, an **edition** holds one period of it. The API calculates every
figure with the function that compares readings today, in a worker of its own, and writes one
document with the figures, chart points and texts of each page. The portal's pages, also full
screen, the PDF, agents and later the slides all read that document. When an edition is issued, the document and its PDF are
fixed and kept until a person deletes them.

A report is wide pages with one message and one of eight components each. It names its measures,
groups of devices and targets once, and every page uses them.

By hand, an own agent and the portal's assistant are three ways to fill the same draft. A
person issues it, or a schedule that a person set to send automatically.

Decision records: [ADR-070](../../docs/adr/ADR-070-agents-save-report-drafts.md) (agents and
the assistant draft reports), [ADR-071](../../docs/adr/ADR-071-issued-reports-outlive-readings.md)
(issued editions are kept),
[ADR-072](../../docs/adr/ADR-072-report-charts-drawn-in-the-api.md) (charts in the PDF) and
[ADR-083](../../docs/adr/ADR-083-reports-are-pages-of-components.md) (pages of components) and
[ADR-084](../../docs/adr/ADR-084-figures-grouped-by-place.md) (figures grouped by place). Choices
and what else was considered: [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27 (`apps/api-go`), TypeScript / React 19 (portal)

**Primary Dependencies**: existing only (`codeberg.org/go-pdf/fpdf` 0.12.0, ECharts through
`packages/charts`). Step 7 may add one, after its trial (research R14)

**Storage**: PostgreSQL: `reports`, `report_editions`, `report_revisions`,
`report_calculations`, later `report_shares`, `report_schedules`, `report_recipients`,
`report_deliveries` ([data-model.md](data-model.md)). PDFs on the private disk. No runtime table
changes

**Testing**: Go feature tests on PostgreSQL; shared fixtures for both drawings; Vitest and
Playwright (mocked API, axe) for the portal; `tooling/verify-reports.mjs` and
[quickstart.md](quickstart.md) on the rebuilt stack; a set of 20 requests with a real model, run
on request because it costs money

**Performance Goals**: six pages over 10 devices and a month within 10 seconds, the PDF within 10
more, in 9 of 10 tries (SC-007)

**Constraints**: at most two report reads at a time on the runtime, each stopped after 25
seconds; a calculation job starts nothing new after 90 seconds and a longer one goes on in the next; the new
worker has 256 MB; works offline and without AI; the limits of [R15](research.md#r15-limits-fr-042)

**Scale/Scope**: 15 pull requests in 8 steps, each step released alone, built in the order 1, 8,
2, 3, 7, 4, 5, 6

## Constitution Check

| Principle | Status |
| --- | --- |
| I. The control plane owns intent | Pass. The portal and agents talk to the API. The API asks the runtime for readings, as it does today. |
| II. Immutable versions | Pass. An issued edition cannot change, held by a database trigger. A correction is a new version. |
| III. Tenant isolation | Pass. Each operation, file and agent call resolves the organization first. Tests cover another organization, a member without access, and a member who lost the right to see devices. |
| IV. Contracts first | Pass. The content of an edition has a schema and fixtures in `contracts/reports/v1`, used by the API's and the portal's tests. Operations enter `openapi.json` with `packages/api-client` in their pull request. |
| V. AI proposes, people approve | Pass with an amendment. The one exception named dashboards only. ADR-070 adds a **draft** of a report. Issuing, sending, sharing, scheduling and deleting stay with people. Automatic sending (ADR-082) is a person's choice, holds no AI text, and no AI tool can set it. |
| VI. Show uncertainty | Pass. Coverage, gaps and use after an outage are part of the content and shown where the figure stands. No verdict below 90%. An email that may have gone out is "uncertain". |
| VII. Messaging | Pass with an amendment. Jobs can run twice without harm. "Data copies follow the tenant's retention" gains one exception, ADR-071: the figures of an issued edition. The table has a limit, so it does not grow forever. |
| VIII. One design system | Pass. `CollectionPage` with `DataTable` for the list, `Panel` for the editor's settings, charts from `packages/charts`. The pages are drawn by one component for editor, reader and full screen. New kit components get stories. |
| IX. Verified where it runs | Pass. The quickstart on the rebuilt stack for each step. |

The constitution moves to 2.2.0 in this pull request, and to 2.3.0 with ADR-082. Checked again
after the design: unchanged.

## Design

### Step 1: by hand (story 1)

**Report and draft (PR 1).** `domain/reports` follows `domain/dashboards`: `definition.go` checks
measures, groups, targets and pages, `saving.go` saves them with a draft's texts and actions under
one revision, `access.go` says what a person may do. `starters.go` turns a starter and devices into
a definition: it finds measures with `dashboards.Candidates`, asks once for each make that has
several fitting readings, and proposes a group for each place. The deployment gets its new worker
here, so that PR 2 only adds work for it.

**Figures (PR 2).** `calculation.go` turns a definition and a period into the questions it needs,
removes those asked twice, and runs them as a job. Each is two reads, the period and the one it is
compared with ([R2](research.md#r2-when-it-is-calculated-fr-006-fr-042-sc-007)). `combined.go`, in
`domain/devices` because questions about places use it too, adds
devices up, orders them and works out shares
([R16](research.md#r16-several-devices-in-one-report-fr-008-fr-044-fr-045),
[R19](research.md#r19-shares-as-a-doughnut-or-pie-fr-049)). `targets.go` measures against targets and
prices. `content.go` puts the answers into [the content document](contracts/report-content.md): texts
of figures, marks, verdicts, axes and descriptions. `messages.go` writes the platform's message for
each page and the summary. Alerts of a period come from `devices.AlertsRaised`
([R9](research.md#r9-alerts-of-a-period-fr-013)).

**PDF and issuing (PR 3).** `support/pdf` gains `chart.go` (line, bars over time, rows, shares,
states), images, pages of another size and page numbers. `reports/print.go` lays each page out:
message, component, explanation, footer. Rows that do not fit go on to another page. `issuing.go`
locks the draft, checks what blocks it, fixes the content, writes the files, then marks the edition.
If the transaction fails the files are removed.

**Portal (PR 4).** `apps/portal/src/reports`:

- **Reports**, under *Monitor*, for people who can create or manage reports. A `CollectionPage`
  with title, latest issued period, open draft, author and when it changed.
- **New report**: starter, devices in groups (searchable, or all of a place at once), period. Then
  straight to the pages.
- **Editor**: the pages listed on the left, one page in the middle as it will be shown, and its
  settings on the right in the panel dashboards use. **Add a component** offers the eight. Measures,
  groups and targets are edited in one place. It saves by itself and says when. The toolbar has the
  period, how complete the data is, **Preview PDF**, **Present** and **Issue**.
- **Present** ([R17](research.md#r17-pages-and-full-screen-fr-002-fr-006-fr-048)): the same pages full
  screen, with keyboard, remote and touch. A group opens to its devices.
- **A figure** opens its devices, reading, period, limit and coverage.
- **Issue** lists what blocks it, each with a link to the page, and what to know first.
- **An issued edition** is the same pages without controls, with **Present** and **Download PDF**.
- A guide in Help, and `docs/features/reports.md`.

### Step 2: a person's own agent (story 3)

**The notice (PR 5)** on the page to connect an agent and at the organization's switch. It is true
today, so it can go first.

**Tools (PR 6)**, by [their contract](contracts/agent-tools.md), through the same functions as
the portal. The draft shows which text
came from the agent, the numbers to confirm, and the versions with **Restore**. `support/figures`
takes the number matching out of the assistant's package.

### Step 3: the portal's assistant (story 2)

**Drafting (PR 7).** `draft_report` in the general subject. It takes the same definition as the
editor, asks who the report is for when nobody said, gives a reason for each page, and asks for
causes, targets and actions instead of making them up. With it come the instructions, the strict
check of numbers ([R8](research.md#r8-text-and-numbers-in-text-fr-014-fr-018-fr-019-fr-027)) and
what is held back while reading data is off. Nothing is shown to people yet: the tools are offered
to a portal that says it can show a report, which it does from PR 8.

**In the conversation (PR 8).** The draft's pages beside the conversation with **Save** and
**Discard**, "@" for reports, and the question set. This step is released only when the set
passes.

### Step 4: the next period (story 4)

**PR 9**: prepare the next period, also in `save_report` and `draft_report`, with open actions
carried over and the last texts beside empty fields, versions of an
edition, quarters, years and chosen dates, the same period a year earlier, and figures from an
earlier edition when readings are no longer kept.

### Step 5: sharing (story 5)

**PR 11.** The Share dialog of dashboards, with the sentence that readers see figures of devices
they cannot open. The rules for members and roles move from `domain/dashboards/sharing.go` to
`domain/sharing`, which both use. **Reports** appears for everyone with `Report.view`.

### Step 6: schedule and sending (story 6)

**PR 12**: the schedule, by a day after the period or a number of working days before a monthly
meeting, the notice when a draft is ready, one reminder, daily reports, and what
happens when its owner has left. **PR 13**: recipients, email in the organization's brand,
results, stopping, and the setting for people without an account. It also adds **Send
automatically** ([ADR-082](../../docs/adr/ADR-082-reports-may-send-themselves.md)): when the
figures of a scheduled draft are ready, `automatic.go` runs the checks of issuing and those of
FR-043, then issues and sends, or leaves the draft and tells the author why.

### Step 7: PowerPoint (story 7), built after step 3

**PR 14**, starting with the trial of [R14](research.md#r14-powerpoint-fr-033-fr-034).

### Step 8: questions about places (story 8), built after step 1

Works in every conversation and needs no report. The choices are in
[R20](research.md#r20-questions-about-places-fr-050-to-fr-056).

**The tools (PR 10).** `domain/devices/grouped.go` resolves places, devices, profiles and tags to
readings, each at its own place, sets apart what stands above others, and hands them to `combined.go`.
`list_places`, `find_readings` and `group_figures` join the agent tools, and the assistant gets them
through the same functions, as it does `find_devices`. A tagged place arrives with its type, path and
number of devices. The instructions gain how to work a data question out, and lose the sentence that
nothing but use can be ranked. The check of figures knows the new answers.

**In the conversation (PR 15).** The groups below the answer, as bars, doughnut or table, read again as
the person who looks; a group opens to its devices. The "@" list shows the path of a place and the
place of a device. The question set over a simulated plant. This step is released when the set passes.

## Delivery

Each pull request starts from an updated `main`, never from another open one. Their numbers are
names. **They are built in this order: 1, 2, 3, 4, then 5, 10, 15, 6, 7, 8, then 14, 9, 11, 12 and
13.** PRs 1 to 4 are the first release, without AI. The next six are the second, with the assistant.
PR 5 depends on nothing and PR 10 only on PR 2, so both may go earlier. PR 4 may be split in two, the editor and then presenting and
issuing, if it grows too large to review.

| PR | Contains | Needs |
| --- | --- | --- |
| **0** | This spec, the plan, the decision records | |
| **1** API: reports and drafts | Tables, permissions, check of measures, groups, targets and pages, starters, saving, limits, the worker in every stack | 0 |
| **2** API: figures | Calculation, combining, targets, shares, content contract and fixtures, alerts of a period, platform messages, known-figures script | 1 |
| **3** API: PDF and issuing | Charts, images, wide pages, page numbers, issuing, files | 2 |
| **4** Portal: reports | List, editor, full screen, preview, issue, reading, guide. **Releases step 1** | 3 |
| **5** Portal: the agent notice | FR-028 | 0 |
| **6** Agent tools | `list_reports`, `get_report`, `save_report`, dates in `list_alerts`, versions, numbers to confirm. **Releases step 2** | 4, 5 |
| **7** API: the assistant drafts | `draft_report`, audience, groups from places, strict numbers, reading data off | 6, 10 |
| **8** Portal: draft in the conversation | Draft card, "@", question set. **Releases step 3** | 7 |
| **9** Next period and corrections | Open actions, other periods, a year earlier, for agents and the assistant too. **Releases step 4** | 4, 6, 7 |
| **10** Agent tools: places | `list_places`, `find_readings`, `group_figures`, for the assistant too; place of a device; measurement | 2, 5 |
| **11** Sharing | **Releases step 5** | 4 |
| **12** Schedule | FR-040, before a meeting, daily reports of FR-003 | 9 |
| **13** Sending | FR-041, FR-043. **Releases step 6** | 11, 12 |
| **14** PowerPoint | Trial, then the file. **Releases step 7** | 4 |
| **15** Portal: answers by place | Groups below an answer, paths in "@", question set. **Releases step 8** | 10 |

PRs 1 to 3 show nothing in the portal but the three permissions under Roles.

| Requirement | Pull request |
| --- | --- |
| FR-001 | 4; for readers 11 |
| FR-002, FR-012, FR-035 | 1 |
| FR-003 | 1 (week, month), 9 (the rest), 12 (day) |
| FR-004, FR-029, FR-030, FR-031 | 3 |
| FR-005 | 3 (kept), 9 (corrections) |
| FR-006 | 3, 4 |
| FR-007, FR-009, FR-010, FR-011, FR-013, FR-014 | 2 |
| FR-008, FR-044 to FR-047, FR-049 | 1 (definition), 2 (figures), 3 and 4 (drawn) |
| FR-048 | 4 |
| FR-015, FR-016 | 7, 8 |
| FR-017, FR-018, FR-019 | 7 |
| FR-020 | 4, and tested again in 8 and 12 |
| FR-021 | 1, 6, 7 |
| FR-022 to FR-027 | 6; the next period 9 |
| FR-028 | 5 |
| FR-032 | 4 |
| FR-033, FR-034 | 14 |
| FR-036 | 1 (private), 11 |
| FR-037 | 1, 2, 3 |
| FR-038 | in the pull request that adds the action |
| FR-039 | 9 |
| FR-040 | 12 |
| FR-041, FR-043 | 13 |
| FR-042 | 1, 2 |
| FR-050, FR-051, FR-053, FR-054, FR-055 | 10 |
| FR-052 | 10, 15 |
| FR-056 | 15; as groups of a report 7 and 8 |

## Risks

| Risk | What limits it |
| --- | --- |
| A wrong report goes out by itself | A person issued it once; it waits on thin data, blocks and AI changes; the edition shows each sending |
| Heavy reports slow down live monitoring | One job at a time and two reads; at most 60 readings; measured in PR 2 beside running ingestion, with 30 devices |
| Readings every second for a month take too long | 25-second stop for each read, the rest of the report still shows, and the sentence says what to do. SC-007 is measured with one reading a minute and one a second, and the result is recorded |
| A review says too much | One message and one component on a page, 1,200 characters, and a designer's pass before release |
| A total counts a meter twice | A device is in one group; the editor warns about main meters. The author decides |
| An answer about a place counts twice or leaves something out | Main meters stand apart, each reading counts once, and the answer names what is not in it. The question set has such a plant |
| The assistant picks the wrong reading or place | It says which one it used and for how many devices; a tag leaves no doubt; two that fit are asked about |
| The page and the PDF differ | One content document with texts and axes, shared fixtures, the PDF's own preview |
| An old edition cannot be read by a later release | The content's version never changes meaning; a fixture of each version stays in the tests |
| A person issues figures that are wrong | Coverage at the figure, no verdict on thin data, refusal for figures that cannot be calculated |
| A device name or note steers an AI | As today: values are data. No AI tool can issue, send or share, whatever a text says |
| PDFs fill the disk | 260 editions for a report, 800 for a daily one (about 40 MB at the trial's size), a trial page is 48 KB; the storage alert of releases exists |
| The new worker on small servers | 256 MB limit, about 20 MB for drawing a page. Its real use is measured in PR 2 |
| An outside reader forwards the PDF | The setting is off by default and says so. A PDF is a document |

## Project Structure

```text
specs/046-management-reports/
├── spec.md  plan.md  research.md  data-model.md  quickstart.md  tasks.md
├── checklists/requirements.md
└── contracts/  api.md  report-content.md  agent-tools.md

contracts/reports/v1/             # schema and fixtures of the content (PR 2)
contracts/agents/go-tools.json    # report tools (PR 6)

apps/api-go/
├── database/platform/            # one migration in each PR that needs it
├── domain/reports/               # definition, saving, access, starters, calculation,
│                                 # targets, content, messages, document, issuing, tools, sharing, schedule, sending,
│                                 # automatic
├── domain/devices/               # ReadPeriod, AlertsRaised, combined; grouped and places (PR 10)
├── domain/assistant/             # draft_report (PR 7)
├── support/pdf/                  # chart, image, page size, page numbers (PR 3)
├── support/figures/              # number matching, from domain/assistant (PR 6)
└── commands/schedule.go          # reports:prune (PR 2), reports:prepare (PR 12)

apps/portal/src/reports/          # list, editor, pages, full screen, issue (PR 4 on)
packages/api-client/src/reports.ts
deploy/compose, deploy/release    # reports-worker (PR 1)
tooling/verify-reports.mjs        # known figures, times, schedule
docs/features/reports.md, apps/api-go/resources/help/reports.md
```

## Complexity Tracking

| Addition | Why it is needed | Simpler way, and why not |
| --- | --- | --- |
| A worker of its own | Reports must not hold up invoices, replies or live pages | An existing queue: one slow report would block it |
| Charts drawn twice (portal and PDF) | A PDF on one small server, offline and on a schedule | A headless browser: a large new service on every installation (ADR-072) |
| A calculation as a table | Drafts, unsaved assistant drafts and agents wait for the same thing, and only what changed is read again | Figures on the draft: no place for a report that is not saved |
| Amending principles V and VII | The owner decided both on 2026-12-24 | None: agents could not save a report, and issued editions would disappear with their readings |
