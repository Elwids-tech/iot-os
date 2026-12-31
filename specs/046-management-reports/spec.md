# Feature Specification: Management Reports

**Feature Branch**: `spec/046-management-reports`

**Created**: 2026-12-24

**Status**: Draft; the owner settled its open questions on 2026-12-24, automatic sending and daily
reports on 2026-12-29 and 30, and reopened its shape on 2026-12-30: pages of components, for
operations managers who present to higher management
([ADR-083](../../docs/adr/ADR-083-reports-are-pages-of-components.md))

**Input**: Owner request, 2026-12-24: operational engineers want to produce meaningful,
attractive reports for higher management. Today most people download the CSV or Excel
exports that are available and build the report by hand. The AI assistant should help them
make custom reports. Added the same day: where the assistant may not read, "at least they
should be able to do it with their own AI agent through the MCP"; and "perhaps help users
create presentations using the data from the platform". On 2026-12-30: "I should be able to
compare/combine multiple devices and write a consolidated report"; "this is something the
operations managers present to the higher management"; reports can be very specific, are built from
components, and are made with the help of the assistant. Later that day: the assistant "should be able to
access the entity hierarchy and create grouped stats if necessary", "users should be able to tag
devices or entities in the chat", and it should solve "problems with regard to data intelligently".

## Context

The platform shows what is happening to people who work with it. It gives them nothing to
hand to people who do not. An engineer who owes management a monthly page exports readings,
works out the figures in a spreadsheet, copies charts, writes the text, and does it all
again next month. The figures are only as right as that spreadsheet, and nobody can trace
them back.

Most of what a report needs exists. The platform already calculates a reading's figures for
one period against another, and the assistant already drafts something a person looks at and
saves. What is missing is something to present: one period, a few pages that say what happened,
fixed once it is handed over.

A report is **not a printed dashboard**. A dashboard is live, its period moves, and it is
read by people who can ask it more. A report covers a closed period, never changes after it
is issued, and has to make sense to somebody who has never opened the portal. It says what the
figures mean, what is being done, and what is asked of the people in the room.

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

- **Report**: the saved description: title, measures, groups, targets, pages, how long its
  period is, who may open it. It holds no figures.
- **Edition**: the report for one period, such as November 2026. It is a **draft** until a
  person **issues** it; an issued edition is fixed.
- **Page**: one part of a report, wide like a screen. It has one **message**, which is its heading,
  one component, and an explanation where one is needed.
- **Component**: what a page shows. There are [eight](#eight-components), each for one question.
- **Measure**: one reading of several devices under one name, such as "Energy" for 24 meters. The
  device makes may differ; the unit may not.
- **Group**: devices the author puts together under a name, such as "Production line 1".
- **Target**: the value a figure should reach or stay under, typed in by the author.
- **Key figure**: one number for the period, for one device, a group or all, beside the same number
  for the period before and its target.
- **Action**: what is being done, by whom and by when. Only people write one.
- **Author**: who makes and issues a report. **Reader**: who receives it.
- **Assistant**: the portal's own, on the platform's AI provider. **Own agent**: an AI app a
  person connected to the platform through MCP, on that person's provider
  ([agents](../../docs/features/agents.md)).
- **Reading data**: as in [spec 045](../045-unified-assistant/spec.md#words-used-here).

### Who makes one, who presents it and who listens

| | Who | What they need |
| --- | --- | --- |
| Author | An operations manager, or an engineer who prepares it for them. Knows the plant, not design | The usual review in minutes, right figures, and the last word on every sentence |
| Presenter | Mostly the author | Pages to talk through, one message at a time, and the devices behind a number when somebody asks |
| Audience | Higher management. Also a maintenance team, or a customer's quality manager. Often has no account | Whether it went well, what stands out, why, what is being done, and what they must decide |

### Eight components

A specific report is a choice of components, their devices and their order. Every component works
with any device and reading it fits.

| Component | Question | Shows | Filled by |
| --- | --- | --- | --- |
| **Key figures** | How did we do? | Up to 4 figures, each for a device, a group or all of them, with the target, the period before, and the cost where a price was given | Platform |
| **Comparison** | Which one stands out? | Groups or devices side by side, sorted, with their targets and a total. A group opens to its devices. Drawn as bars, or as a doughnut or pie with each one's percentage of the whole | Platform |
| **Trend** | When did it change? | A total, or up to 4 readings, over the period, with the target or limit and an optional marked day | Platform |
| **Time at a limit or state** | How long was it wrong? | Hours above or below a limit, or running, stopped or open, for each device | Platform |
| **Alerts** | What went wrong? | How many, against the period before, and the longest or most severe | Platform |
| **Explanation** | Why did it happen? | A short text, beside another component or on a page of its own | A person; the assistant asks for it |
| **Actions and decision** | What happens next? | What is being done, by whom, by when, and the decision asked for | A person |
| **Behind the figures** | Can we trust it? | Devices used, how complete their readings are, what is missing, the time zone. Always last | Platform |

### Three ways to make one, one report

| | Who chooses the content and drafts the text | Where the readings go | Needs |
| --- | --- | --- | --- |
| By hand | The author; the platform writes a plain message for each page and a summary | Nowhere | Nothing |
| Own agent | The person's AI app | **To that person's own AI provider** | The organization's agent access |
| Assistant | The portal's assistant | To the platform's AI provider | The assistant; the reading data setting for more than the layout |

All three make the same report, with the same figures, pages, brand and rules. The platform
calculates and draws; no AI supplies a number for a figure or a chart. The two AI settings are
separate, both are off by default, and each works without the other.

### Three examples

| | Operations review, monthly | Maintenance review, weekly | Cold chain, monthly |
| --- | --- | --- | --- |
| For | Higher management | The maintenance team | A customer's quality manager |
| Pages | Key figures, comparison, trend, actions and decision | Alerts, trend, time at a limit, actions | Time at a limit, alerts |
| Key figures | Energy of the plant against its target; its cost; share of the time the lines ran; time the cold stores were above their limit | | |
| Compares | Five areas, from 24 meters | Compressors, and cold stores | Five cold stores |
| Explains | "Two air leaks on line 1" | "Compressor 2 no longer stops at night" | "Door seal replaced on the 12th" |
| Leaves out | | Cost | Energy and cost: the reader is outside the organization |

**Behind the figures** ends each of them. Every figure can be calculated today for a device that
reports the reading; combining, comparing and measuring against a target is what this feature adds.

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
  server-side queries on the roadmap. *Named devices moved into the first slice on 2026-12-30,
  below.*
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
- Q: May one report compare several devices and combine them? → A: Yes, from the first slice,
  for up to 20 devices. One key figure or use chart may cover several devices (FR-008), and a
  section sets devices side by side (FR-044). The author still names each device. Choosing
  everything at a place, or ranking all devices, still waits for the server-side queries.
  *Now 30 devices, in groups, below.*

Later the same day the owner reopened the shape of a report, before any code existed. A plan page
with a clickable mock-up went before these answers.

- Q: Who is it for? → A: Operations managers present it to higher management. Devices are therefore
  combined and compared first, against targets, and the detail stands one step behind (FR-044 to
  FR-047).
- Q: What is a report made of? → A: Components. What each one shows is
  [the table above](#eight-components). A page has one of them and one message
  ([ADR-083](../../docs/adr/ADR-083-reports-are-pages-of-components.md)).
- Q: Where does the assistant come in? → A: It helps to make the report, from the same components,
  right after the first release. This replaces the order of 2026-12-29: schedule and email follow.
- Q: What do managers show in the meeting? → A: The pages full screen from the portal, and a PDF, in
  the first release (FR-048). An editable PowerPoint file comes after the assistant.
- Q: May shares be shown as a doughnut or pie? → A: Yes, with the percentages visible, for example the
  part of each stenter in the production of all of them (FR-049).

- Q: Should the assistant know the hierarchy and group figures by it? → A: Yes, in every conversation
  and not only for a report (story 8, FR-050 to FR-056,
  [ADR-084](../../docs/adr/ADR-084-figures-grouped-by-place.md)). Tagging devices and places with "@"
  exists since spec 045. What a tag of a place can be used for is what is missing. This replaces "wait
  for the server-side queries" of 2026-12-24 for what is asked in a conversation. A report still
  names its devices.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Make a review and present it (Priority: P1)

An operations manager opens **Reports**, chooses **New report**, and starts from *Management
review*, *Maintenance review*, *Time within limits* or an empty report. They choose the devices,
put them into groups such as the lines of the plant, choose a month, and see the finished pages with
real figures at once. They type a target or two, write why something happened, what is being done and
what they need from management, and issue the edition. In the meeting they show it full screen, and
open an area when somebody asks which machine it was. Afterwards they send the PDF. No AI is
involved.

**Why this priority**: It replaces the spreadsheet and the slides by itself, for every
organization, including those that keep readings from the AI provider. The assistant, reuse and
sending all choose from its components.

**Independent Test**: With the assistant switched off, make last month's management review for 10
simulated meters in three groups and two simulated cold stores with known readings. Every figure
equals one calculated separately, it can be presented from start to end with the keyboard, and the
PDF opens on a computer without an account.

**Acceptance Scenarios**:

1. **Given** a person who may create reports, **When** they choose *Management review*, 10 meters in
   three groups and last month, **Then** they see key figures for all of them against the month
   before, the groups compared with the largest difference to its target first, a trend with a line for
   each group when there are two to four, an empty page for actions, and **Behind the figures**.
2. **Given** a draft, **When** the author adds, removes or reorders a page, or changes its component,
   devices, limit, target or the period, **Then** the pages show it, and nothing is lost if they
   leave and come back.
3. **Given** a figure in the draft, **When** the author opens it, **Then** they see the
   devices, reading, period, limit and how much of the period has readings.
4. **Given** a group in a comparison, **When** it is opened, on a draft or while presenting, **Then**
   its devices stand below it with the same figures, and they add up to the group.
5. **Given** a target, **Then** the figure says by how much it was missed or met, in words, and a
   total is not measured against it when much of its data is missing.
6. **Given** a page whose message nobody wrote, **Then** it has a plain one the platform wrote from
   the figures, and the author can replace it.
7. **Given** a finished draft, **When** the author issues it, **Then** its figures, charts,
   text and logo are fixed, and the PDF has the same pages as the screen.
8. **Given** an edition, **When** the author presents it, **Then** the pages fill the screen, the
   arrow keys and a presenter's remote move between them, and nothing of the portal is seen.
9. **Given** an issued edition, **When** readings arrive late, a device is renamed or removed,
   or the readings pass their retention, **Then** the edition and its PDF do not change.
10. **Given** a period in which a device sent nothing for two days, **Then** its trend shows
    the gap, **Behind the figures** says so, and no figure treats the gap as zero.
11. **Given** a period that has not ended, **When** the author issues it, **Then** they are
    told first, and the report says up to when it counts.
12. **Given** the production of six stenters, **When** the author draws the comparison as a doughnut,
    **Then** each slice shows its percentage, the total stands in the middle, and the machines are
    listed beside it with percentage and amount.
13. **Given** three cold stores of two makes, **When** the author puts them in one measure, **Then**
    they choose the reading once for each make, and each store is a row.

---

### User Story 2 - Ask the assistant for it (Priority: P1)

The manager writes: "Make a report about how the plant did in November". The assistant finds the
meters, cold stores and lines, asks who it is for, and drafts the pages for that audience beside the
conversation, with a reason for each. It says that compressed air rose on 12 November and asks
whether they know why. They answer, ask for changes in words ("compare with last year", "add the
alerts"), change a sentence by hand, and save it.

**Why this priority**: It is what the owner asked for: a report that is meaningful and specific,
without knowing which component or figure to choose.

**Independent Test**: Ask for each of the three examples above. Each gives a draft that needs
no more than two corrections, holds no figure that the platform did not calculate, and is
saved only when the person says so.

**Acceptance Scenarios**:

1. **Given** a request that names devices, a place or only a purpose, **When** the assistant
   answers, **Then** a draft with the right period and the period before it stands beside the
   conversation, with its figures and a reason for each page, and nothing has been saved.
2. **Given** a request that does not say who the report is for, **Then** the assistant asks, with
   answers to choose from, and the pages it drafts differ with the answer.
3. **Given** a report for somebody outside the organization, **Then** the draft leaves out cost, and
   figures they did not ask for, and says so.
4. **Given** a draft, **When** the person asks for a change, **Then** the draft changes, and
   the reply lists only what really changed.
5. **Given** reading data is allowed, **Then** the assistant drafts the messages and the summary
   from the calculated figures, and every number in them is one the platform calculated or
   the person wrote.
6. **Given** reading data is **not** allowed, **Then** the assistant still drafts the pages,
   measures, groups and limits from names and units. The figures appear in the portal, the
   messages are the platform's own, and the assistant says why it did not write them.
7. **Given** the assistant does not know why something happened, **Then** it states no cause and
   asks. Until somebody answers, the page has a marked place, and an edition with such a place left
   open cannot be issued.
8. **Given** the person tells it what is being done, **Then** it writes that down as an action. It
   never makes up an action, a name, a date or a decision.
9. **Given** a limit or a target that the person did not give, such as when a compressor counts as
   running, **Then** the draft marks a limit as the assistant's choice until the person confirms
   or changes it, and leaves a target empty and asks for it.
10. **Given** something the report cannot show, **Then** the assistant says so before the
    person saves and offers the nearest thing it can.
11. **Given** a request to issue, send or share, **Then** the assistant opens the control for
    the person and does not do it itself.
12. **Given** the person changed text by hand, **When** they ask for another change, **Then**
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

On 1 December the manager opens the report and chooses **Prepare November**. The pages have
the new figures. October's open actions are there, to be closed or moved. Last month's texts stand
beside the empty new ones, to compare with, not to be shown by accident. They write what is new and
issue it.

**Why this priority**: A management report is a habit. Reuse is where the time is saved, and
where a copied spreadsheet goes wrong.

**Independent Test**: From an issued October edition, prepare and issue November in under five
minutes, changing nothing but the texts and actions.

**Acceptance Scenarios**:

1. **Given** an issued edition, **When** the author prepares the next period, **Then** a draft
   has the same pages, groups, limits and targets, new figures and new platform messages. Actions
   that are not done are carried over with their person and date; no other text is.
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

The author sets the report to be prepared three working days before the monthly meeting. On that
morning they get a notice that November is ready. They read it, write the causes and actions and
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
13. **Given** a report prepared some days before its meeting, **When** that day falls before the
    period has ended, **Then** it is prepared on the first day after the period, and the control
    says so.
14. **Given** a daily report that nobody reviews, **When** as many drafts wait as may be open,
    **Then** the schedule pauses and the author is told, and no draft is deleted.

---

### User Story 7 - Take it into PowerPoint (Priority: P2)

The manager's pages go into a longer board meeting. From an issued edition they download a
presentation with the same pages. They open it in PowerPoint, put it on the company's template and
add their own slides.

**Why this priority**: The review can already be presented full screen or from the PDF. This is for
those who must put it into another deck. The owner placed it after the assistant (2026-12-30).

**Independent Test**: Download the presentation of an example edition. It opens without a repair
message in PowerPoint and one other program, its figures equal the PDF's, and a chart's values
can be edited.

**Acceptance Scenarios**:

1. **Given** an issued edition, **When** a person who may open it downloads the presentation,
   **Then** each page is a slide: its message as the title, its component and its explanation.
2. **Given** the devices of a group, **Then** they are in the notes of the slide that compares it.
3. **Given** the file, **Then** text and charts are ordinary PowerPoint objects that can be
   edited and take the look of another template.
4. **Given** any slide with figures, **Then** a small line names the report, edition, period and
   any gap in the data, so that a slide copied elsewhere can be traced.
5. **Given** a file edited afterwards, **Then** the issued edition stays the record.

### User Story 8 - Ask about a place (Priority: P1)

Before the meeting the manager writes: "Why did @Riverside Plant use more energy in November?" The
assistant sees that the plant has three lines, a cold store and offices, finds which devices measure
energy, and answers: the plant used 6% more, and most of that is Line 2. It looks one level deeper by
itself and names the compressor behind it. Below the answer stand the places with their use, share and
change. It says that one meter had no readings for four days, and that it left the plant's main meter
out of the sum. "Make that a page of my report" puts the same groups on a page.

**Why this priority**: Management asks about lines and plants. It also makes the assistant's reports
good, because it can find which area is worth a page.

**Independent Test**: In an organization with a plant of three levels and known readings, ask the 20
questions of SC-014. The figures equal a separate calculation, and nothing is counted twice.

**Acceptance Scenarios**:

1. **Given** a place tagged with "@", **When** the person asks what it used, **Then** the answer covers
   the devices in the place and everything below it, and says how many.
2. **Given** a question that names a level, such as "by line" or "each floor", **Then** each place of
   that kind is a group. **Given** no level, **Then** the groups are the places directly below.
3. **Given** two tagged places, or a place and a device, **Then** they are compared with each other.
4. **Given** two places called "Line 1", **When** the person types "@", **Then** the list shows where
   each one is, and the assistant asks which one is meant when a name was typed without a tag.
5. **Given** devices of different makes that name the reading differently, **Then** the assistant uses
   the fitting reading of each and says which. When two of one device fit, it asks once.
6. **Given** a meter at the plant and meters on its lines, **Then** the plant's meter is not added to
   them. The answer gives both, and the difference as what no other meter measured.
7. **Given** the question "why", **Then** the assistant compares with the period before, goes into the
   place that changed the most, and names what the readings show. It does not name a cause that they
   do not show.
8. **Given** a device that moved to another place during the period, **Then** it counts where it is
   now, and the answer names it.
9. **Given** devices with another unit, without readings or without a place, **Then** they are named
   and never counted as zero.
10. **Given** more devices than one answer can cover, **Then** the assistant says so and offers the
    places below, with their size. It does not answer for a part of them as if it were all.
11. **Given** an answer by place, **When** the person asks for a report page, **Then** its groups are
    those places with the devices they have now.
12. **Given** reading data is not allowed, **Then** the assistant can still say what is where, and
    says why it gives no figures.

### Edge Cases

- **A meter was offline.** A counter's total still includes what was used meanwhile, but not
  which day it was used on: all of it counts on the day the meter reports again. The chart
  and **Behind the figures** say so.
- **An outage across the end of the period.** That use counts in the next period. Both
  editions say so, and the platform's summary does not call either month better or worse.
- **A reading's unit changed in the period.** The figure cannot be calculated across the
  change, as today. The draft says so and offers the period on either side of it.
- **A quiet day.** A day without alerts, or a machine that did not run, is a result. The report is
  prepared and says so.
- **Few readings.** Below 90% of either period, the figure carries a mark that points to
  **Behind the figures**, and the platform's summary does not call it better or worse.
- **No readings at all.** The figure says "No readings", and the percentage is left out.
- **The period before was zero.** The difference is shown, without a percentage.
- **Up is not always good.** The platform does not colour a change as good or bad unless the
  author said which way is better for that figure. A target says it.
- **One device of a group has gaps.** The group's figure carries the mark and names the device. When
  the devices together have less than 90% of their readings, it is not called better or worse, nor
  met or missed.
- **A main meter and the meters behind it.** The platform cannot know that one contains the others.
  The editor says so where devices are chosen, and a device can be in one group only.
- **A target for another length of period.** A target for a total belongs to a week or a month. When
  the length changes, it is asked for again and never converted.
- **More rows than a page holds.** The page continues on another, with the same message and headings.
- **Presenting on a small or offline screen.** The pages are loaded when presenting starts, so a lost
  connection does not stop the meeting. On a phone they are stacked.
- **Devices in different time zones.** The report has one time zone, shown on it. **Behind
  the figures** names every device whose days start at another moment.
- **A daylight saving change.** The day has 23 or 25 hours and the figures count them.
- **A value changed after the text was written.** Text drafted by the assistant or the platform
  is marked as outdated and can be written again. The author's own words are never replaced.
- **A name or note in another script.** What the PDF cannot print correctly is named before
  issuing, never printed as empty boxes.
- **Long names, no logo.** A long message takes two lines and never pushes a chart off the page, and the organization's name takes the logo's place.
- **Two people edit one draft.** The second save does not overwrite the first; it says so.
- **A device name that contains instructions.** The assistant treats it as data.
- **An organization is deleted.** Its reports, editions and files go with it.

## Requirements *(mandatory)*

### Functional Requirements

**The report and its editions**

- **FR-001**: The portal MUST have **Reports**, a list with the report, its latest issued
  period, its author and who can open it.
- **FR-002**: A report MUST be made of pages, each with one message, one component of the eight in
  [the table](#eight-components), and an optional explanation, so that a page, a slide and an
  agent can each use a page by itself. The author MUST be able to add, remove and reorder pages.
  **Behind the figures** MUST always be the last page.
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
- **FR-044**: A report MUST name its **measures** once: one reading of 1 to 30 devices, of one unit
  and kind. Devices MAY be of different makes: the author chooses the reading once for each make.
- **FR-045**: The author MUST be able to put devices into up to 10 named **groups**, by hand or from
  a place, each device in one group. What is saved is the devices, not the place.
- **FR-046**: The author MUST be able to type a **target** for a figure of all devices or of a group,
  and a **price** for each unit of a counter. The page MUST say by how much a target was met or
  missed. The cost of both periods MUST use the same price, stated beside it.
- **FR-047**: A page MUST be able to hold up to 10 **actions**, each with what, who and until when,
  open or done, and one **decision** asked for. No AI may make up any of these.
- **FR-048**: A person who may open an edition MUST be able to show it full screen from the portal,
  page by page, by keyboard, presenter's remote or touch, and open a group to its devices there. A
  draft MUST be marked as one on every page.

**Figures**

- **FR-049**: A comparison of a figure that adds up MUST also be available as a doughnut or a pie. The
  percentage of every part MUST be readable without pointing at it, on screen, full screen and in the
  PDF, and the percentages MUST add up to 100. A device without readings MUST be named and MUST NOT
  be drawn as zero.
- **FR-007**: The platform MUST calculate every figure from stored readings, the same way
  as everywhere else in the platform: one reading, limit and period give one answer.
- **FR-008**: Figures MUST offer what a comparison offers today: average, lowest and
  highest; total and use per day for counters; time in each state; time above or below a
  limit, how often it was crossed, and the average on each side; and the cost of a total. A figure
  MUST be for one device, a group or all devices of its measure, combined by one rule for each
  figure: totals, times, counts and costs are added, the lowest and highest are taken over all, and
  an average is the average of the devices, each counting the same. A combined figure MUST be marked
  when one of its devices has low coverage.
- **FR-009**: Each key figure MUST show the figure of the compared period and the difference.
  Where the two periods differ in length, totals MUST also be given per day.
- **FR-010**: Charts MUST follow the rules of dashboard panels: one unit on a scale, gaps stay
  gaps, counters as use. A comparison MUST show groups or devices as rows with 1 to 4 figures, the
  target and the compared period, ordered by a figure the author chooses, with a last row for all. A
  device without readings MUST keep its row and MUST NOT count as zero. A trend MUST show a line
  with its limit, or use per hour, day or week beside the compared period. Time at a limit or state
  MUST show hours for each row and, for up to 4 rows, when it was.
- **FR-011**: How complete the readings are MUST be stated for each reading and period. A gap
  that could change a conclusion MUST be marked where the figure stands.
- **FR-012**: A report MUST have one time zone: that of its place, else of its devices when they
  share one, else the organization's. The author MUST be able to change it.
- **FR-013**: The alerts component MUST count the alerts raised in the period for the report's
  devices, show the compared count, and list the most severe and then the longest. The author
  MUST be able to choose which are listed. The list MUST say when it is not all of them.
- **FR-014**: The platform MUST be able to write, without AI, a plain message for each page it fills
  and a summary of two to five sentences for the first one.

**Assistant**

- **FR-015**: The assistant MUST be able to draft a new report, and changes to one the person may
  edit, with every component and setting the editor has, from the single conversation of spec 045.
  It MUST know who the report is for, or ask, and MUST say why it chose each page.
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
  read the reports they may open, save a new report, change a draft and, once FR-039 is built,
  prepare the next period. Saving MUST need a **Read and drafts** connection.
- **FR-023**: A report made by hand, by the assistant or by an own agent MUST be the same kind of
  report, checked by the same rules, and give the same figures and pages.
- **FR-024**: A report an agent creates MUST be a draft in the person's name, private until they
  share it. A change MUST keep the report's access. Every save MUST be a version that names the
  agent as its origin and can be undone.
- **FR-025**: An agent MUST NOT issue, send, share, schedule or delete a report, and MUST NOT
  supply a value for a figure or a chart.
- **FR-026**: Reading a report MUST give the agent its content in a structured form: pages,
  messages, figures with the compared ones and targets, chart values, explanations, actions, and what is missing in
  the data; and links for the person to open the pages and the PDF. The links MUST NOT work
  without signing in.
- **FR-027**: Text from an agent MUST be shown as such in the draft. A number with a unit in it
  that matches no calculated figure MUST be confirmed or corrected by a person before issuing.
- **FR-028**: Own agents MUST be governed by the organization's agent access, not by the reading
  data setting. Where agent access is switched on and where an agent is connected, the portal
  MUST say that readings and reports go to that person's own AI provider.

**PDF and brand**

- **FR-029**: An issued edition MUST be available as a PDF with selectable text, charts that
  stay sharp when enlarged, page numbers, and wide pages that print on A4 or Letter. The PDF MUST
  print the devices of each group after the page that compares the groups, if the author wants it.
- **FR-030**: The PDF MUST carry the organization's logo, else its account's brand while in
  effect, else the organization's name, by the
  [existing rule](../../docs/features/branding.md#who-shows-what).
- **FR-031**: Charts MUST be readable when printed in black and white: a difference MUST NOT
  depend on colour alone.
- **FR-032**: The same content MUST be readable in the portal by keyboard and screen reader, each
  chart with a text summary, and on a phone.

**Presentation**

- **FR-033**: An issued edition SHOULD be available as an editable presentation with the same
  pages as its PDF. It MUST NOT need a report of its own.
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

**Places and grouped figures** (in every conversation of the assistant, and for own agents)

- **FR-050**: The assistant and own agents MUST be able to look through the hierarchy: the places at a
  level and below, their type, path and number of devices, and which readings the devices there have.
  They see what the person may see.
- **FR-051**: They MUST be able to get finished figures for groups of devices: by place at a level, by
  profile, by tag or by device. Every figure of FR-008 MUST be possible, and also the latest values,
  how many devices are online or offline, and alerts. The platform MUST calculate, order and compare
  the groups with the function reports use (FR-007).
- **FR-052**: A tagged place MUST mean everything in it and below it. Several tags MUST be usable
  together. The "@" list MUST show where a device or place is, so that two of one name can be told
  apart.
- **FR-053**: Nothing MUST be counted twice without saying so. A device in two groups MUST be named, and
  no total over them given. A counter placed above others of the same kind that
  measured at least about what they did MUST stand apart from their sum, with the difference, until
  the person says that they belong together. One that measured less contains none of them: it is in
  the sum, and the answer says so.
- **FR-054**: An answer MUST say how many devices it covers and name what is not in it and why: no
  readings, another unit, no fitting reading, no place, moved during the period, low coverage. When
  the question covers more than the limit, it MUST be refused with the places below and their size.
- **FR-055**: The assistant MUST work a data question out by itself where the platform's data settles
  it: which places, which reading, which level, and where a change comes from. It MUST ask, once and
  with choices, only where the data allows more than one answer. It MUST say what it chose.
- **FR-056**: The groups MUST stand below the answer as bars, as a doughnut where FR-049 allows it, and
  as a table, and be read again with the permissions of the person who looks. They MUST be usable as
  the groups of a report.

**Next period, schedule and sending**

- **FR-039**: Preparing the next period MUST copy the pages and settings, calculate new figures and
  carry over the actions that are not done. No other text may be carried over. The last texts MUST be
  shown for reference.
- **FR-040**: A schedule MUST prepare a draft at a chosen local time after the period ends, on a
  chosen day or a number of working days before a monthly meeting, once
  for each period, also after an interruption. It MUST act only within what its owner may see
  at that moment. It MUST NOT issue or send the draft, unless the report is set to be sent
  automatically (FR-043).
- **FR-041**: Sending MUST reach each person once per version, record the result, and follow the
  organization's brand and links. A member MUST be able to stop getting them. Members MUST get a
  link. People without an account MUST only get the PDF by email where an administrator turned
  that on for the organization, with each address and sending recorded.
- **FR-042**: Limits on pages, devices, editions kept and schedules MUST exist and be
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

- **Report**: title, measures, groups, targets, pages, settings, period length, time zone, author, access. Versioned.
- **Edition**: a report for one period: draft or issued, version, who issued it and when, its
  own figures, chart values, texts and actions, and its PDF.
- **Page**: order, component, and what it shows of the measures and groups.
- **Starter**: a choice of pages that comes with the platform, without devices.
- **Schedule**: when the next edition is prepared, for whom, and whether it is reviewed first or
  sent automatically.
- **Delivery**: one edition sent to one person, with its result.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A person who has never used reports makes last month's management review for 10
  devices in three groups and starts presenting it in under 15 minutes, without AI and without help, in 4 of 5 tries.
- **SC-002**: The next month's edition of an existing report takes under 5 minutes.
- **SC-003**: On a fixed set of simulated devices with known readings, every figure in the three
  example reports matches a separate calculation, including a month with a gap, a clock
  change and months of different length.
- **SC-004**: Of 20 varied requests to the assistant, at least 17 give a draft that needs no more
  than two corrections. None holds a wrong figure or an invented cause.
- **SC-005**: With reading data off, tests find no reading, state, alert or calculated figure in
  anything sent to the AI provider while a report is made.
- **SC-006**: An issued edition is the same after its readings have been deleted by retention.
- **SC-007**: A review of six pages over 10 devices and a month shows within 10 seconds and
  its PDF within 10 more, in 9 of 10 tries, with no measurable delay to storing readings.
- **SC-008**: Three managers who do not use the portal are each shown an example review and say
  within two minutes whether the month was better or worse, why, and what they are asked to decide.
- **SC-009**: No scheduled period is missed or sent twice in a test that restarts the platform at
  the chosen time.
- **SC-010**: With the assistant switched off, two different AI apps each make the three example
  reports through MCP, and every figure equals that of the same report made by hand.
- **SC-011**: No test finds a report issued, sent, shared or deleted through an agent connection.
- **SC-012**: Over the example reports with each fault of FR-043 in turn, no automatic edition is
  sent, and each author is told the right reason once.
- **SC-013**: The three example reports, made by the assistant for their three audiences, choose
  different pages, and none shows a figure its audience should not see.
- **SC-014**: Of 20 varied questions about places, asked of a real model over a simulated plant of three
  levels with known readings, at least 18 are answered with the right places, reading and period. None
  holds a wrong figure or counts something twice.
- **SC-015**: A question over 30 devices and a month is answered with its figures within 20 seconds in 9
  of 10 tries.

The times in SC-001, SC-002, SC-007 and SC-015 are targets, not measurements. The plan checks them.

## Delivery

Each step is one or more pull requests from `main`, not stacked, and is useful alone. The numbers
are names used throughout this folder. **The order of building is 1, 8, 2, 3, 7, 4, 5, 6**
([2026-12-30](#session-2026-12-30)).

1. **First release: story 1, for up to 30 devices.** The eight components, measures, groups, targets
   and prices; the starters; calendar months and weeks, compared with the period before; the
   platform's messages and summary; the author's texts, actions and decision; full screen; issue;
   PDF with logo. Private to the author, who presents it and sends the PDF on as they do today.
   **Left out:** every use of AI, sharing, prepare next period, schedule and email, year-earlier
   comparison, corrections as versions (the author makes a new report), and PowerPoint.
2. Story 3: own agents read and save reports. Its tools are what the assistant uses too.
3. Story 2: the portal's assistant drafts reports. **The second release**, together with steps 8
   and 2.
4. Story 4: next period, with its open actions, and corrections.
5. Story 5: sharing.
6. Story 6: schedule and email, automatic sending and daily reports.
7. Story 7: PowerPoint.
8. Story 8: questions about places. Built right after the first release, because the assistant needs it
   to choose what a report is about. Useful in every conversation, also without reports.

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
- Speaker notes and a second screen for the presenter, uploading a company's slide template, and
  reading an edited presentation back.
- A free page designer: positions, fonts and colours are the platform's. A page has one component.
- Forecasts, a budget module, tariffs that change with the hour or season, and carbon factors. A
  target and one price for each unit are typed in.
- Following up actions between reports: reminders to the person named, or a list of tasks.
- In a report: a group that follows a place by itself, and rankings of devices the author did not name.
  The assistant can rank them in a conversation (story 8), and the author puts what matters in the
  report.
- Benchmarks against other companies, and figures for each square metre or product, unless a device
  measures them.
- Converting units, and totals for places that are stored ahead of time.
- Counting a device in its earlier place for the days before it moved.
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

Agents can already find devices, also by place, read health and history, compare readings with
finished figures, list alerts, and list, read, save and copy dashboards. So an agent can write
a report today, but only as its own document: nothing is fixed, branded, shared or found again
in the portal, and nothing checks the numbers it writes. Missing tools (the names are the
plan's to choose):

| Tool | Connection | What it does |
| --- | --- | --- |
| `list_reports` | Read | Reports the person may open, with their editions |
| `get_report` | Read | The report's pages and one edition's content as in FR-026, its version, the portal link and the PDF link |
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

**Recommended: A.** A report needs five chart kinds, not the portal's whole range, and must run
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

**Recommended: the first**, limited to the report's chart kinds. If drawing states as an
editable chart proves too hard, that kind alone falls back to a picture. *Decided on 2026-12-30:*
most reports are shown full screen from the portal, where a group can be opened, or from the PDF,
which has the same wide pages. The PowerPoint file comes after the assistant.

### For the plan to settle

Settled on 2026-12-24 in the [plan](plan.md): ADR-070 to ADR-072 (ADR-083 followed), and
[research](research.md) R4 (files are stored) and R12 (the existing provider code).

- Decision records: own agents saving report drafts directly, which extends ADR-064 and the one
  exception in principle V beyond dashboards; issued editions and retention;
  and how charts reach the PDF.
- The assistant's draft of a report can use the existing provider code or the Laravel AI SDK
  (`go.laravel.com/ai`, from v0.5.0). Neither is required here.
- Where editions' PDFs are kept: stored, or made again from the edition's values. Stored files
  cannot change with a later release.
