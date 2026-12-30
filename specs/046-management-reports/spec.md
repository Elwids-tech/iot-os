# Feature Specification: Management Reports

**Feature Branch**: `spec/046-management-reports`

**Created**: 2026-12-24

**Status**: Draft; the owner settled its open questions on 2026-12-24, and automatic sending,
the order of building and daily reports on 2026-12-29 and 30

**Input**: Owner request, 2026-12-24: operational engineers want to produce meaningful,
attractive reports for higher management. Today most people download the CSV or Excel
exports that are available and build the report by hand. The AI assistant should help them
make custom reports. Added the same day: where the assistant may not read, "at least they
should be able to do it with their own AI agent through the MCP"; and "perhaps help users
create presentations using the data from the platform".

## Context

The platform shows what is happening to people who work with it. It gives them nothing to
hand to people who do not. An engineer who owes management a monthly page exports readings,
works out the figures in a spreadsheet, copies charts, writes the text, and does it all
again next month. The figures are only as right as that spreadsheet, and nobody can trace
them back.

Most of what a report needs exists. The platform already calculates a reading's figures for
one period against another, and the assistant already drafts something a person looks at and
saves. What is missing is a document: one period, one page layout, fixed once it is handed
over.

A report is **not a printed dashboard**. A dashboard is live, its period moves, and it is
read by people who can ask it more. A report covers a closed period, never changes after it
is issued, and has to make sense to somebody who has never opened the portal.

### Decisions this feature keeps

- Readings reach the AI provider only where an organization turned that on; it is off by
  default. Figures are calculated by the platform, never by the model
  ([ADR-068](../../docs/adr/ADR-068-readings-to-the-ai-provider.md)).
- The assistant drafts and the person saves
  ([ADR-069](../../docs/adr/ADR-069-assistant-drafts-dashboards.md)).
- A person's own agent saves in their name, private until they share it
  ([ADR-064](../../docs/adr/ADR-064-agents-save-dashboards.md)). That covers dashboards; this
  spec asks for the same for report drafts.
- Everything but the assistant's own help works with AI switched off
  ([constitution](../../.specify/memory/constitution.md), principle V).
- Missing data is named, never shown as zero or as good (principle VI).

### Words used here

- **Report**: the saved description: title, sections, devices and readings, how long its
  period is, who may open it. It holds no figures.
- **Edition**: the report for one period, such as November 2026. It is a **draft** until a
  person **issues** it; an issued edition is fixed.
- **Section**: one part of a report: summary, key figures, chart, alerts or text.
- **Key figure**: one number for the period, beside the same number for the period before.
- **Commentary**: the text a person is responsible for, whoever drafted it.
- **Author**: who makes and issues a report. **Reader**: who receives it.
- **Assistant**: the portal's own, on the platform's AI provider. **Own agent**: an AI app a
  person connected to the platform through MCP, on that person's provider
  ([agents](../../docs/features/agents.md)).
- **Reading data**: as in [spec 045](../045-unified-assistant/spec.md#words-used-here).

### Who writes one and who reads it

| | Who | What they need |
| --- | --- | --- |
| Author | An operations, maintenance or energy engineer. Knows the plant and the portal, not design | The usual report in minutes, right figures, and the last word on every sentence |
| Reader | A plant manager, operations director, finance or a customer's management. Often has no account | One or two pages that say what happened, whether it is better or worse, and what to do |

### What a management report holds

In this order. An author can leave out, repeat and reorder sections.

1. **Heading**: logo, title, the period in words, the place or devices it covers.
2. **Summary**: two to five sentences, the conclusion first.
3. **Key figures**: each with the period before and the difference.
4. **Charts**: few, each answering one question, each with a caption.
5. **Notable alerts**: how many, and the ones worth a manager's time.
6. **Commentary**: causes, decisions and next steps, which only people know.
7. **About the data**: how complete the readings are, the time zone, and what is missing.

### Three ways to make one, one report

| | Who chooses the content and drafts the text | Where the readings go | Needs |
| --- | --- | --- | --- |
| By hand | The author; the platform writes a plain summary | Nowhere | Nothing |
| Own agent | The person's AI app | **To that person's own AI provider** | The organization's agent access |
| Assistant | The portal's assistant | To the platform's AI provider | The assistant; the reading data setting for more than the layout |

All three make the same report, with the same figures, pages, brand and rules. The platform
calculates and draws; no AI supplies a number for a figure or a chart. The two AI settings are
separate, both are off by default, and each works without the other.

### Three examples

| | Energy at a plant, monthly | Cold storage, monthly | Compressors, weekly |
| --- | --- | --- | --- |
| Asked for by | Operations director, finance | Quality manager | Maintenance manager |
| Key figures | Energy per main meter; use per day; highest day | Average and highest temperature; time above the limit; times it was crossed | Running time; share of the week running; energy; average power while running |
| Charts | Use per day, this month and last | Temperature with its limit | Running and stopped over the week; energy per day |
| Alerts | Meters that went offline | Every time above the limit, and how long | Trips and offline periods |
| Commentary | "Line 3 was down for four days" | "Door seal replaced on the 12th" | "Service the second compressor before March" |

Every figure in the table can be calculated today for a device that reports the reading. A
total for the whole plant from many meters cannot; that comes later
([clarifications](#clarifications)).

## Clarifications

### Session 2026-12-24

The owner accepted all six recommendations.

- Q: In which order: by hand, own agent, assistant? → A: That order, each a step of its own.
  Own agents come right after the first slice, so that every organization has an AI way that
  does not touch the platform's provider. *The order changed on 2026-12-29, below.*
- Q: How long is an issued edition kept, when its readings have a retention period? → A: Until
  a person deletes it, within a stated number (FR-005). It holds calculated figures and chart
  values, not raw readings. Principle VII of the constitution says that copies of data follow
  retention, so the plan brings a decision record and a wording change.
- Q: May a scheduled report go out without a person looking at it? → A: Not at first: the
  schedule prepares it and a person issues it (FR-040). If customers ask, a later choice per
  report may send the platform's own summary without review, never text drafted by AI.
  *Changed on 2026-12-29, below.*
- Q: May reports be emailed to people without an account? → A: Yes, in the step for schedule
  and email, as an attached PDF, only where an administrator turned it on (FR-041). No public
  links.
- Q: Are totals over several meters part of this feature? → A: Not in the first slice. Later,
  only over meters the author names one by one, listed in the report, because a main meter and
  its sub-meters would be counted twice (FR-008). Rankings and totals by place wait for the
  server-side queries on the roadmap.
- Q: Should the platform make presentations? → A: Yes, last, as an editable second output of a
  report ([comparison](#slides-three-ways)). Before that, own agents can build slides from a
  report's structured content, which shows how much is needed.

### Session 2026-12-29

- Q: May a report be made and emailed to chosen people without anyone reviewing it? → A: Yes, as
  a choice on each report. Review stays the default. What an automatic report may hold, and when
  it waits for a person, is FR-043 and
  [ADR-082](../../docs/adr/ADR-082-reports-may-send-themselves.md).
- Q: Are the schedule and email built before the parts that use AI? → A: Yes. This replaces the
  order of 2026-12-24 ([delivery](#delivery)).

### Session 2026-12-30

- Q: Are daily reports part of this feature? → A: Yes, built with the schedule. A daily report
  keeps more editions than the others, because 260 is less than a year of days.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Make a report and hand it over (Priority: P1)

An engineer opens **Reports**, chooses **New report**, and starts from a starter such as
*Energy*, *Temperature and limits* or *Running time*, or from an empty page. They choose the
devices and readings and a period, and see the finished pages with real figures at once.
They write the commentary, issue the edition and download a PDF with their organization's
logo. No AI is involved.

**Why this priority**: It replaces the spreadsheet by itself, for every organization,
including those that keep readings from the AI provider. The assistant, reuse and sending all
need it to exist.

**Independent Test**: With the assistant switched off, make last month's report for a
simulated meter and a simulated cold store with known readings. Every figure equals one
calculated separately, and the PDF opens on a computer without an account.

**Acceptance Scenarios**:

1. **Given** a person who may create reports, **When** they choose the *Energy* starter, a
   meter and last month, **Then** they see the pages with key figures against the month
   before, use per day, alerts and a summary the platform wrote from the figures.
2. **Given** a draft, **When** the author adds, removes, reorders or renames a section, or
   changes a reading, limit or period, **Then** the pages show it, and nothing is lost if they
   leave and come back.
3. **Given** a figure in the draft, **When** the author opens it, **Then** they see the
   device, reading, period, limit and how much of the period has readings.
4. **Given** a finished draft, **When** the author issues it, **Then** its figures, charts,
   text and logo are fixed, and the PDF shows the same content as the pages on screen.
5. **Given** an issued edition, **When** readings arrive late, a device is renamed or removed,
   or the readings pass their retention, **Then** the edition and its PDF do not change.
6. **Given** a period in which a device sent nothing for two days, **Then** its charts show
   the gap, **About the data** says so, and no figure treats the gap as zero.
7. **Given** a period that has not ended, **When** the author issues it, **Then** they are
   told first, and the report says up to when it counts.

---

### User Story 2 - Ask the assistant for it (Priority: P1)

The engineer writes: "Make a monthly report for management about cold stores 1 and 2, with
the time above −18 °C and the energy they used". The assistant drafts the report, shows
the pages beside the conversation, and says what it left out. They ask for changes in words
("shorter summary", "put the alerts first", "compare with last year"), change a sentence by
hand, and save it.

**Why this priority**: It is what the owner asked for: a custom report from a description,
without knowing which section or figure to choose.

**Independent Test**: Ask for each of the three examples above. Each gives a draft that needs
no more than two corrections, holds no figure that the platform did not calculate, and is
saved only when the person says so.

**Acceptance Scenarios**:

1. **Given** a request that names devices or a place and a purpose, **When** the assistant
   answers, **Then** a draft with the right period and the period before it stands beside the
   conversation, with its figures, and nothing has been saved.
2. **Given** a draft, **When** the person asks for a change, **Then** the draft changes, and
   the reply lists only what really changed.
3. **Given** reading data is allowed, **Then** the assistant drafts the summary and captions
   from the calculated figures, and every number in them is one the platform calculated or
   the person wrote.
4. **Given** reading data is **not** allowed, **Then** the assistant still drafts the title,
   sections, readings and limits from names and units. The figures appear in the portal, the
   summary is the platform's own, and the assistant says why it did not write it.
5. **Given** the assistant does not know why something happened, **Then** it states no cause
   and leaves a marked place for the person to give it. An edition with such a place left
   open cannot be issued.
6. **Given** a limit that the person did not give, such as when a compressor counts as
   running, **Then** the draft marks it as the assistant's choice until the person confirms
   or changes it.
7. **Given** something the report cannot show, **Then** the assistant says so before the
   person saves and offers the nearest thing it can.
8. **Given** a request to issue, send or share, **Then** the assistant opens the control for
   the person and does not do it itself.
9. **Given** the person changed text by hand, **When** they ask for another change, **Then**
   their own words stay unless they ask for those to change.

---

### User Story 3 - Make it with their own AI agent (Priority: P1)

An engineer whose organization keeps the assistant away from readings uses their own AI app,
connected to the platform. They ask it for last month's cold storage report. The agent finds
the devices, saves a draft in their name and answers with the calculated figures and a link.
They open the link, see the finished pages, ask the agent for two changes, correct a sentence
themselves and issue the edition in the portal.

**Why this priority**: The owner named it as the least such an organization should have. Agents
already read, compare and save dashboards, so it adds little to story 1.

**Independent Test**: With the assistant switched off for the deployment, connect an agent and
ask for each of the three examples. Each draft opens in the portal with the same figures as one
made by hand, and only the person can open it.

**Acceptance Scenarios**:

1. **Given** a **Read and drafts** connection of a person who may create reports, **When** the
   agent saves a report, **Then** a draft exists in the person's name, private to them, and the
   agent gets the figures, what to know before trusting them, and the portal link.
2. **Given** a report the agent describes wrongly, such as a reading the device does not have,
   **Then** nothing is saved and the answer says what to correct.
3. **Given** the agent sends its own value for a figure or a chart, **Then** it is refused:
   figures come from the readings named.
4. **Given** the agent's text holds a number with a unit that the platform did not calculate,
   **Then** the draft marks it, and the person confirms or corrects it before issuing.
5. **Given** a draft that changed since the agent read it, **Then** the agent's change is not
   saved over it, and it is told to read it again.
6. **Given** a **Read** connection, **Then** the agent can read reports the person may open, and
   can save none.
7. **Given** any connection, **Then** the agent cannot issue, send, share, schedule or delete.
   It hands the person the link.
8. **Given** the organization's agent access is off, **Then** nothing about its reports reaches
   an agent, whatever the assistant's setting is.
9. **Given** a person connecting an agent, or an administrator switching agent access on, **Then**
   they are told that readings and reports go to that person's own AI provider, which the
   platform neither chose nor controls.

---

### User Story 4 - Next month in minutes (Priority: P2)

On 1 December the engineer opens the report and chooses **Prepare November**. The pages have
the new figures. Last month's commentary stands beside the empty new one, to compare with, not
to be sent by accident. They write what is new and issue it.

**Why this priority**: A management report is a habit. Reuse is where the time is saved, and
where a copied spreadsheet goes wrong.

**Independent Test**: From an issued October edition, prepare and issue November in under five
minutes, changing nothing but the commentary.

**Acceptance Scenarios**:

1. **Given** an issued edition, **When** the author prepares the next period, **Then** a draft
   has the same sections and limits, new figures, a new platform summary and no commentary
   carried over.
2. **Given** months of different length, **Then** totals also show the use per day, and the
   summary says that one is longer.
3. **Given** readings of the period before are no longer kept, **When** an issued edition of
   this report covers it with the same reading, limit and calculation, **Then** its figure is
   used and marked as coming from that edition. Otherwise the comparison is left out, with
   the reason.
4. **Given** a device in the report was removed, moved away or replaced, **Then** the draft
   names it and asks what to use, and does not leave the figure out silently.
5. **Given** the report itself was changed, **Then** earlier editions stay as they were.
6. **Given** a mistake in an issued edition, **When** the author corrects it, **Then** a new
   version is issued with its own number and date, and the earlier one stays, marked as
   replaced.

---

### User Story 5 - Share it in the portal (Priority: P2)

The author shares the report with the operations team and one manager. They find it under
**Reports**, read any issued edition on a computer or a phone, and download its PDF.

**Why this priority**: It gives issued reports one place, instead of attachments in mailboxes.

**Independent Test**: Share a report with one member. That member opens every issued edition
and no draft; another member without access finds nothing.

**Acceptance Scenarios**:

1. **Given** a new report, **Then** only its author, and people who manage reports, can open
   it until it is shared.
2. **Given** a report shared to be viewed, **Then** the reader sees issued editions only,
   never a draft.
3. **Given** a report shared to be edited, **Then** that person can change drafts and issue
   editions, and each edition names who issued it.
4. **Given** an author who shares a report, **Then** they are told that readers will see the
   figures in it, including those of devices they could not open themselves.
5. **Given** a person in another organization, **Then** the report does not exist for them.

---

### User Story 6 - Have it ready, and sent, on time (Priority: P3)

The author sets the report to be prepared on the first working day of each month. On that
morning they get a notice that November is ready to review. They read it, add a sentence and
issue it, and the people on its list get it by email. For a report that needs no comment, they
switch it to be sent automatically, and hear from it only when something is wrong.

**Why this priority**: It makes the report arrive without anyone remembering it. It depends on
every story before it.

**Independent Test**: Set a weekly report for a place in another time zone. The draft is ready
at the chosen local time, the notice arrives once, and issuing sends one email per person.

**Acceptance Scenarios**:

1. **Given** a schedule, **When** the period ends and the chosen time comes in the report's
   time zone, **Then** a draft is prepared and its author is told once.
2. **Given** a report that is reviewed first, **When** nobody has issued its draft, **Then**
   nothing is sent, and the author is reminded once.
3. **Given** an issued edition with a list of people, **Then** each gets one email in the
   organization's brand, and the edition shows who was sent it, when, and any that failed.
4. **Given** the platform was down at the chosen time, **Then** the draft is prepared
   afterwards, once, for the same period.
5. **Given** the author has left the organization or may no longer see a device, **Then**
   nothing is prepared or sent in their name, and those who manage reports are told.
6. **Given** AI is off or its allowance is used up, **Then** the draft is prepared anyway,
   with the platform's own summary.
7. **Given** a report set to be sent automatically, **When** the chosen time comes and its data
   is complete, **Then** the edition is issued and each person on its list gets one email, with
   nobody opening it. Its pages say that it was issued automatically.
8. **Given** the same report, **When** a reading covers less than 90% of the period, a figure
   cannot be calculated or a device is gone, **Then** nothing is sent, the draft waits, and the
   author is told once what is wrong.
9. **Given** a report no person has issued yet, **Then** automatic sending cannot be switched on,
   and the control says why.
10. **Given** an agent or the assistant changed the report since a person last issued it, **Then**
    the next edition waits for a person.
11. **Given** the platform was down over several periods, **Then** only the latest is sent
    automatically, and the earlier ones wait as drafts.
12. **Given** a daily report for Monday to Friday, **When** a day in it ends, **Then** its edition
    is prepared the next morning, and none for Saturday or Sunday.
13. **Given** a daily report that nobody reviews, **When** as many drafts wait as may be open,
    **Then** the schedule pauses and the author is told, and no draft is deleted.

---

### User Story 7 - Take it to a meeting as slides (Priority: P4)

The engineer presents the month to the board. From an issued edition they download a
presentation: a title slide, then one slide for each message, with its key figures or its
chart. They open it in PowerPoint, put it on the company's template and add their own slides.

**Why this priority**: The owner raised it as a possibility. It is a second output of a report
that must exist first, and an own agent can cover part of it before
([clarifications](#clarifications)).

**Independent Test**: Download the presentation of an example edition. It opens without a repair
message in PowerPoint and one other program, its figures equal the PDF's, and a chart's values
can be edited.

**Acceptance Scenarios**:

1. **Given** an issued edition, **When** a person who may open it downloads the presentation,
   **Then** each slide holds one section: its headline, and its key figures or one chart.
2. **Given** a section with too much for a slide, **Then** it is split over slides or the rest
   is moved to the notes, never shrunk until it cannot be read.
3. **Given** the file, **Then** text and charts are ordinary PowerPoint objects that can be
   edited and take the look of another template.
4. **Given** any slide with figures, **Then** a small line names the report, edition, period and
   any gap in the data, so that a slide copied elsewhere can be traced.
5. **Given** a file edited afterwards, **Then** the issued edition stays the record.

### Edge Cases

- **A meter was offline.** A counter's total still includes what was used meanwhile, but not
  which day it was used on: all of it counts on the day the meter reports again. The chart
  and **About the data** say so.
- **An outage across the end of the period.** That use counts in the next period. Both
  editions say so, and the platform's summary does not call either month better or worse.
- **A reading's unit changed in the period.** The figure cannot be calculated across the
  change, as today. The draft says so and offers the period on either side of it.
- **A quiet day.** A day without alerts, or a machine that did not run, is a result. The report is
  prepared and says so.
- **Few readings.** Below 90% of either period, the figure carries a mark that points to
  **About the data**, and the platform's summary does not call it better or worse.
- **No readings at all.** The figure says "No readings", and the percentage is left out.
- **The period before was zero.** The difference is shown, without a percentage.
- **Up is not always good.** The platform does not colour a change as good or bad unless the
  author said which way is better for that figure.
- **Devices in different time zones.** The report has one time zone, shown on it. **About the
  data** names every device whose days start at another moment.
- **A daylight saving change.** The day has 23 or 25 hours and the figures count them.
- **A value changed after the text was written.** Text drafted by the assistant or the platform
  is marked as outdated and can be written again. The author's own words are never replaced.
- **A name or note in another script.** What the PDF cannot print correctly is named before
  issuing, never printed as empty boxes.
- **Long names, many sections, no logo.** Pages break between sections, a chart is never cut in
  two, and the organization's name takes the logo's place.
- **Two people edit one draft.** The second save does not overwrite the first; it says so.
- **A device name that contains instructions.** The assistant treats it as data.
- **An organization is deleted.** Its reports, editions and files go with it.

## Requirements *(mandatory)*

### Functional Requirements

**The report and its editions**

- **FR-001**: The portal MUST have **Reports**, a list with the report, its latest issued
  period, its author and who can open it.
- **FR-002**: A report MUST be made of sections of these kinds: summary, key figures, chart,
  alerts, text and about the data. Each section MUST be able to hold a headline that says its
  one message, its figures or chart, and its own commentary, so that a page, a slide and an
  agent can each use a section by itself. A heading and **About the data** MUST always be present.
- **FR-003**: A period MUST be a calendar day, week, month, quarter or year, or two chosen
  dates. The comparison MUST be with the period before, the same period a year earlier, or none.
  A day MUST also be comparable with the same weekday a week earlier, which is the default for it.
- **FR-004**: An edition MUST be a draft until a person issues it, or its schedule does under
  FR-043. An issued edition MUST keep
  its own figures, chart values, text, names and logo, and MUST NOT change afterwards.
- **FR-005**: A correction MUST be a new version of the edition. The versions before it MUST
  stay readable and say that they were replaced. Issued editions MUST be kept until a person
  deletes them, whatever the retention of readings.
- **FR-006**: The author MUST see the pages as the PDF will show them before issuing.

**Figures**

- **FR-007**: The platform MUST calculate every figure from stored readings, the same way
  as everywhere else in the platform: one reading, limit and period give one answer.
- **FR-008**: Key figures MUST offer what a comparison offers today: average, lowest and
  highest; total and use per day for counters; time in each state; time above or below a
  limit, how often it was crossed, and the average on each side. A total over several counters
  MUST only be over those the author named, of one unit, and the report MUST list them.
- **FR-009**: Each key figure MUST show the figure of the compared period and the difference.
  Where the two periods differ in length, totals MUST also be given per day.
- **FR-010**: Charts MUST follow the rules of dashboard panels: one unit on a scale, gaps stay
  gaps, counters as use. The first kinds MUST be a line over time with its limit, use per
  hour, day, week or month beside the compared period, and time in each state.
- **FR-011**: How complete the readings are MUST be stated for each reading and period. A gap
  that could change a conclusion MUST be marked where the figure stands.
- **FR-012**: A report MUST have one time zone: that of its place, else of its devices when they
  share one, else the organization's. The author MUST be able to change it.
- **FR-013**: The alerts section MUST count the alerts raised in the period for the report's
  devices, show the compared count, and list the most severe and then the longest. The author
  MUST be able to choose which are listed. The list MUST say when it is not all of them.
- **FR-014**: The platform MUST be able to write a plain summary from the figures without AI.

**Assistant**

- **FR-015**: The assistant MUST be able to draft a new report, and changes to one the person may
  edit, with every setting the editor has, from the single conversation of spec 045.
- **FR-016**: The person MUST see the draft before it is saved, and save or discard it. The
  assistant MUST NOT issue, send, share, schedule or delete a report.
- **FR-017**: No reading, state, alert or calculated figure may go to the AI provider while
  the organization's reading data setting is off. The text of earlier editions counts as
  reading data. Drafting a report's structure MUST still work.
- **FR-018**: A number in assistant text MUST match a calculated figure or one the person
  wrote. In a report a sentence that does not MUST be written again or left out; it MUST NOT
  reach a draft with a warning.
- **FR-019**: The assistant MUST NOT state a cause the data does not show, and MUST ask the
  person for it instead.
- **FR-020**: Making, issuing, scheduling and sending a report MUST work with the assistant
  switched off, unavailable or out of allowance.
- **FR-021**: The edition's history MUST record which text the assistant or an agent drafted, and
  who issued it, or that it was issued automatically and in whose name.

**Own agents**

- **FR-022**: An own agent MUST be able, as the person and with their permissions, to list and
  read the reports they may open, save a new report, change a draft and prepare the next
  period. Saving MUST need a **Read and drafts** connection.
- **FR-023**: A report made by hand, by the assistant or by an own agent MUST be the same kind of
  report, checked by the same rules, and give the same figures and pages.
- **FR-024**: A report an agent creates MUST be a draft in the person's name, private until they
  share it. A change MUST keep the report's access. Every save MUST be a version that names the
  agent as its origin and can be undone.
- **FR-025**: An agent MUST NOT issue, send, share, schedule or delete a report, and MUST NOT
  supply a value for a figure or a chart.
- **FR-026**: Reading a report MUST give the agent its content in a structured form: sections,
  headlines, figures with the compared ones, chart values, commentary, and what is missing in
  the data; and links for the person to open the pages and the PDF. The links MUST NOT work
  without signing in.
- **FR-027**: Text from an agent MUST be shown as such in the draft. A number with a unit in it
  that matches no calculated figure MUST be confirmed or corrected by a person before issuing.
- **FR-028**: Own agents MUST be governed by the organization's agent access, not by the reading
  data setting. Where agent access is switched on and where an agent is connected, the portal
  MUST say that readings and reports go to that person's own AI provider.

**PDF and brand**

- **FR-029**: An issued edition MUST be available as a PDF with selectable text, charts that
  stay sharp when enlarged, page numbers and A4 or Letter pages.
- **FR-030**: The PDF MUST carry the organization's logo, else its account's brand while in
  effect, else the organization's name, by the
  [existing rule](../../docs/features/branding.md#who-shows-what).
- **FR-031**: Charts MUST be readable when printed in black and white: a difference MUST NOT
  depend on colour alone.
- **FR-032**: The same content MUST be readable in the portal by keyboard and screen reader, each
  chart with a text summary, and on a phone.

**Presentation**

- **FR-033**: An issued edition SHOULD be available as an editable presentation with the same
  figures, charts and commentary as its PDF. It MUST NOT need a report of its own.
- **FR-034**: Its text and charts MUST be editable objects, and each slide with figures MUST name
  the report, edition and period.

**Access**

- **FR-035**: Reports MUST have permissions of their own to view, to create and to manage, given
  to the built-in roles as those for dashboards are.
- **FR-036**: A report MUST start private to its author and be shared like a dashboard: with
  members, roles or the whole organization, to view or to edit.
- **FR-037**: An author MUST only be able to use devices and alerts they may see. The figures of
  a draft MUST be checked against the permissions of the person who opens it. An issued
  edition is a document: its readers see what was issued.
- **FR-038**: Creating, issuing, sharing, sending, scheduling and deleting MUST be in the
  activity log. No other organization may read or change a report, and tests MUST prove it.

**Next period, schedule and sending**

- **FR-039**: Preparing the next period MUST copy the sections and settings, calculate new
  figures and carry no commentary over. The last commentary MUST be shown for reference.
- **FR-040**: A schedule MUST prepare a draft at a chosen local time after the period ends, once
  for each period, also after an interruption. It MUST act only within what its owner may see
  at that moment. It MUST NOT issue or send the draft, unless the report is set to be sent
  automatically (FR-043).
- **FR-041**: Sending MUST reach each person once per version, record the result, and follow the
  organization's brand and links. A member MUST be able to stop getting them. Members MUST get a
  link. People without an account MUST only get the PDF by email where an administrator turned
  that on for the organization, with each address and sending recorded.
- **FR-042**: Limits on sections, devices, editions kept and schedules MUST exist and be
  stated when reached, so that reports cannot slow down live monitoring.

- **FR-043**: A person who may schedule a report MUST be able to choose, for that report, that its
  editions are issued and sent without review. Review MUST be the default. The choice MUST need
  an edition that a person issued, and MUST NOT be open to an agent or the assistant. An automatic
  edition MUST hold only what the platform calculated and wrote, and MUST say that it was issued
  automatically. It MUST wait as a draft, with the author told why, when a reading covers less than
  90% of the period, when anything would stop a person from issuing it, when a limit is still an
  AI's choice, when an agent or the assistant changed the report since a person last issued it, or
  when a draft for the period already exists.

### Key Entities

- **Report**: title, sections, settings, period length, time zone, author, access. Versioned.
- **Edition**: a report for one period: draft or issued, version, who issued it and when, its
  own figures, chart values and text, and its PDF.
- **Section**: kind, order, title, and what it shows (devices, readings, limit, detail).
- **Starter**: a report layout that comes with the platform, without devices.
- **Schedule**: when the next edition is prepared, for whom, and whether it is reviewed first or
  sent automatically.
- **Delivery**: one edition sent to one person, with its result.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An engineer who has never used reports makes and downloads last month's report for
  one device in under 10 minutes, without AI and without help, in 4 of 5 tries.
- **SC-002**: The next month's edition of an existing report takes under 5 minutes.
- **SC-003**: On a fixed set of simulated devices with known readings, every figure in the three
  example reports matches a separate calculation, including a month with a gap, a clock
  change and months of different length.
- **SC-004**: Of 20 varied requests to the assistant, at least 17 give a draft that needs no more
  than two corrections. None holds a wrong figure or an invented cause.
- **SC-005**: With reading data off, tests find no reading, state, alert or calculated figure in
  anything sent to the AI provider while a report is made.
- **SC-006**: An issued edition is the same after its readings have been deleted by retention.
- **SC-007**: A draft of 12 key figures and 6 charts over a month shows within 10 seconds and
  its PDF within 10 more, in 9 of 10 tries, with no measurable delay to storing readings.
- **SC-008**: Three managers who do not use the portal each read an example PDF and say within a
  minute whether the month was better or worse, and why.
- **SC-009**: No scheduled period is missed or sent twice in a test that restarts the platform at
  the chosen time.
- **SC-010**: With the assistant switched off, two different AI apps each make the three example
  reports through MCP, and every figure equals that of the same report made by hand.
- **SC-011**: No test finds a report issued, sent, shared or deleted through an agent connection.
- **SC-012**: Over the example reports with each fault of FR-043 in turn, no automatic edition is
  sent, and each author is told the right reason once.

The times in SC-001, SC-002 and SC-007 are targets, not measurements. The plan checks them.

## Delivery

Each step is one or more pull requests from `main`, not stacked, and is useful alone. The numbers
are names used throughout this folder. **The order of building is 1, 4, 5, 6, then 2, 3 and 7**
([2026-12-29](#session-2026-12-29)).

1. **First slice: story 1, for up to 4 devices.** The three starters; calendar
   months and weeks, compared with the period before; the three chart kinds; the platform's
   summary; the author's text; issue; PDF with logo. Private to the author, who sends the PDF
   on as they do today. **Left out:** every use of AI, sharing, prepare next period, schedule
   and email, year-earlier comparison, corrections as versions (the author makes a new
   report), totals over devices, and presentations.
2. Story 3: own agents read and save reports. They also prepare the next period.
3. Story 2: the portal's assistant drafts reports.
4. Story 4: next period and corrections.
5. Story 5: sharing.
6. Story 6: schedule and email, automatic sending and daily reports.
7. Story 7: presentations.

Totals over meters the author names come after the first slice; the plan places them.

## Assumptions

- Reports belong to one organization. A report across a billing account's organizations is not
  part of this feature.
- The interface and the platform's own sentences are in English, as the portal is. An author may
  write in another language, within the scripts the PDF can print.
- Brand colours do not exist yet; reports use the design system's chart colours. The PDF does
  not name the platform.
- Every plan includes reports. Charging for them would be a separate decision.
- Text drafted by the assistant or an agent is not labelled in the PDF: the author reviewed
  it and issues it under their own name. The history keeps the difference (FR-021).
- Reports use the assistant's existing daily allowance and limits.
- The spec does not depend on how the assistant talks to its provider, so the later move to the
  Laravel AI SDK can happen before, after or during this work.

## Out of Scope

- Word and Excel files. The existing CSV downloads stay.
- Presenting in the browser, uploading a company's slide template, and reading an edited
  presentation back.
- A free page designer: positions, fonts and colours are the platform's.
- Forecasts, targets and budgets, costs or carbon worked out from tariffs or factors. An author
  can write them as text.
- Comparing whole plants with each other, benchmarks and rankings.
- Reports for the platform's staff, billing reports, and certified compliance records with
  electronic signatures.
- Making reports through the integration API.
- Agents outside the platform that work without a person, on a schedule of the platform.
- Turning an existing dashboard into a report. It is a likely follow-up.

## Survey: what can be reused

Read on `main` at `180b27b0`. This informs the plan and is not part of the requirements.

| Piece | Reuse | What is missing |
| --- | --- | --- |
| Calculated figures ([`comparison.go`](../../apps/api-go/domain/devices/comparison.go)) | All of FR-008, with the difference, percentage, coverage and notes. It compares one reading over up to four periods, so one key figure is one comparison | It takes at most 4 series and 30 requests a minute for each person, so a report must calculate on the server rather than call it once per figure. Use per day exists only for counters |
| Dashboard panels ([dashboards](../../docs/features/dashboards.md)) | The way a panel names devices, readings, unit and look; the rules for choosing one; library, sharing and version patterns | Panels are live, and the browser reads their data. Nothing holds fixed values |
| [`packages/charts`](../../packages/charts) (ECharts, SVG) | The charts on the pages in the portal | Runs in a browser only |
| Assistant ([assistant](../../docs/features/assistant.md)) | Conversation, draft card with save and discard, reading data switch, figure check, names with "@" | A report as something it can draft. The figure check warns today; FR-018 is stricter |
| Own agents ([agents](../../docs/features/agents.md)) | Connections, access levels, the organization's switch, activity, and the pattern of `save_dashboard`: checked as a portal save, private, refused when outdated | The report tools below |
| PDF ([`support/pdf`](../../apps/api-go/support/pdf)) | Paragraphs, two columns, tables, page breaks; the same input gives the same file | Charts, images, page numbers, Letter pages. Its font covers Latin, Greek and Cyrillic, but not Sinhala, Tamil, Devanagari, Thai or Chinese, and it does not join Arabic letters |
| Brand ([branding](../../docs/features/branding.md)) | Logo rule, sender name, links | Brand colours do not exist |
| Mail and schedule | Branded mail; invoices already go out as PDF attachments; scheduled tasks with locks | Schedules made by people, in their own time zone |
| Alerts | Severity, duration, acknowledgement | The alert list cannot be asked for a period |

### What agents have and what is missing

Agents can already find devices and places, read health and history, compare readings with
finished figures, list alerts, and list, read, save and copy dashboards. So an agent can write
a report today, but only as its own document: nothing is fixed, branded, shared or found again
in the portal, and nothing checks the numbers it writes. Missing tools (the names are the
plan's to choose):

| Tool | Connection | What it does |
| --- | --- | --- |
| `list_reports` | Read | Reports the person may open, with their editions |
| `get_report` | Read | The report's sections and one edition's content as in FR-026, its version, the portal link and the PDF link |
| `save_report` | Read and drafts | A new report, a change to a draft, or the next period's draft. Answers with the figures, notes, marked numbers and links |
| `list_alerts`, extended | Read | Alerts of a period. Today it has active or cleared, newest first, and no dates |

- **Presentations** need no tool of their own here: `get_report` gives an agent what it needs to
  build slides with its own tools.
- **The notice of FR-028 is missing today.** The page where an agent is connected and the
  organization's agent switch do not say that readings go to that person's AI provider. This
  is true for the existing tools too, so it can be added before reports.
- **Preview** is the portal link: the person sees the pages, and the agent gets the content. A
  picture of a page for the agent can come later.
- **The PDF link opens after signing in.** An agent's token works for tools only, so the agent
  cannot fetch the file.
- **A result holds at most 60,000 characters**, so chart values need a limit or parts.
- **The number check cannot see the agent's conversation**, so it cannot know what the person
  told the agent. That is why FR-027 marks numbers instead of refusing them, while FR-018 can be
  strict with the portal's assistant.

### Charts in the PDF: four ways

| | How | For | Against |
| --- | --- | --- | --- |
| **A. Draw them in the API** | Add line, bar and state charts to `support/pdf`, with the library already used | No new service or dependency; sharp and small files; works on a schedule, on one server and offline; easy to test | A second drawing of three chart kinds, which can drift from the portal's; few scripts |
| B. A headless browser | A service with Chromium prints the portal's page | Looks exactly like the portal; every script and every future chart | A new service to run, patch and secure on every installation. Third-party figures put it at 0.5 to 1 GB of memory and an image of about 0.5 GB, on servers that have 8 GB; not measured here |
| C. ECharts on the server | A JavaScript process draws SVG without a browser | The portal's chart code | A new JavaScript runtime beside the API, and the PDF library reads only simple SVG paths, so text and axes need a converter as well |
| D. The person's own browser | Print the page, or send its chart images | Almost nothing to build | Differs by browser; cannot run on a schedule |

**Recommended: A.** A report needs three chart kinds, not the portal's whole range, and must run
on a schedule on a single small server. A one-page trial with the current library (line with
limit and gap, bars for two periods, key figures, table) made a 48 KB file with sharp charts.
To limit drift, the preview before issuing shows the PDF's own pages, and one set of
fixtures gives both drawings the same values, gaps and axis limits.

**Change to B** if customers need scripts the font cannot print, or reports need many more chart
kinds. Reports and editions do not depend on the choice, so only the drawing would be
replaced.

### Slides: three ways

| | For | Against |
| --- | --- | --- |
| **PowerPoint file with real charts** | People add slides, use their company's template and edit; opens in other programs too | A file format to write and test in several programs. An editable chart carries its own small spreadsheet. Several free Go libraries say they write native charts; none has been tried or its licence read |
| PowerPoint file with chart pictures | Much simpler; the PDF's drawing can be used | Charts cannot be edited or recoloured to the template, and look foreign in it |
| PDF slides | Nearly free once the PDF exists; looks the same everywhere | Cannot be edited or joined with a person's own slides, which is why they would ask for it |

**Recommended: the first**, limited to the report's three chart kinds. If drawing states as an
editable chart proves too hard, that kind alone falls back to a picture. Presenting in the
browser adds nothing that opening the PDF full screen does not.

### For the plan to settle

Settled on 2026-12-24 in the [plan](plan.md): ADR-070 to ADR-072, and
[research](research.md) R4 (files are stored) and R12 (the existing provider code).

- Decision records: own agents saving report drafts directly, which extends ADR-064 and the one
  exception in principle V beyond dashboards; issued editions and retention;
  and how charts reach the PDF.
- The assistant's draft of a report can use the existing provider code or the Laravel AI SDK
  (`go.laravel.com/ai`, from v0.5.0). Neither is required here.
- Where editions' PDFs are kept: stored, or made again from the edition's values. Stored files
  cannot change with a later release.
