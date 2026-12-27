# Feature Specification: One Assistant for the Whole Portal

**Feature Branch**: `spec/045-unified-assistant`

**Created**: 2026-12-23

**Status**: Draft

**Input**: Owner request, 2026-12-23: now that AI agents can create dashboards, bring that
to the portal's own assistant and revamp it "to make it a unified experience rather than a
siloed experience", similar to talking to Claude. Keep how device onboarding "helps you and
guides you through", and the suggestions of what to do next. As features are added, people
"need to be in the right place", at the right page, to understand what to do. Later, build
in intelligence: compare how devices have performed, for example two energy meters on two
machines of the same kind, side by side, and "pull in the data, generate dynamic charts and
graphs and show you what's really going on using historical data".

**Mock-ups**: six screens, approved by the owner on 2026-12-23 as the direction (private
design canvas "Elwids portal in the Forge design system", page **Assistant**). Where this
spec and a mock-up differ, the spec wins; the differences are listed under
[Assumptions](#assumptions).

## Context

The portal has four assistants (device profiles, onboarding, automations and usage help),
plus one-shot questions in the telemetry viewer. Which one answers depends on the page.
Each keeps its own history, and none knows what another was told. None can read past
readings, list alerts or draw a chart, and none can make a dashboard.

A person's own AI agent, connected from outside, can already do most of that: it reads
devices, readings and alerts, and saves dashboards that stay private until the person
shares them ([ADR-064](../../docs/adr/ADR-064-agents-save-dashboards.md)). So people get a
more capable assistant by leaving the portal than by staying in it.

This feature makes one assistant out of the four, gives it the reading abilities agents
already have, and adds comparison, charts, dashboards and on-page guidance. What an
assistant may never do does not change: it does not publish, activate, deploy, delete,
share, change access or send a command.

### Relation to spec 019

[Spec 019](../019-dashboard-assistant/spec.md) planned a separate dashboard assistant. Its
foundations were built; its assistant was not. This spec **replaces the part that was not
built**. It keeps 019's rules for choosing truthful panels and for requests the panels
cannot meet, and changes one decision: a dashboard is saved directly, private to the
person, instead of being proposed for approval, because ADR-064 has since settled that.

### Words used here

- **Assistant**: the single assistant this feature creates.
- **Conversation**: one thread between one person and the assistant, in one organization.
- **Full page** and **docked**: the two places a conversation is shown: a page of its own,
  or a panel beside another page.
- **Page context**: what the assistant is told about the page the person is on.
- **Proposal**: a change the assistant prepared that a person reviews and applies, as today.
- **Analysis**: an answer based on past readings: its text, charts and tables.
- **Reading data**: stored values, states and alerts that the assistant looks up to answer a
  question. It does not include what today's assistants already use: files a person
  attaches, samples used to set up an adapter, a captured sample the person asks about, and
  the evidence of an automation run they ask to have explained.

## Clarifications

### Session 2026-12-23

- Q: May stored readings go to the AI provider? → A: Only after an organization's
  administrator turns it on; it is off by default (FR-018).
- Q: Should calculated panels such as "running time" be part of this feature? → A: No, they
  wait for their own spec. The conversation shows those figures, and a saved dashboard says
  they were left out (FR-033).

### Session 2026-12-24

- Q: When is a dashboard saved? → A: Always by the person, who first sees it as it will look
  and can discard it (FR-031, ADR-069).
- Q: What of a widget may the assistant set? → A: Everything its editor can (FR-029).
- Q: What can be named in a message? → A: Typing "@" offers every kind of resource (FR-011).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - One assistant, one history (Priority: P1)

A person opens **Assistant** from the side menu and sees one place to ask anything: a
message box, what needs attention now, tasks to start, and all their conversations. They
start in one place and carry on in another: a conversation opened full page can be docked
beside a page, and a docked one opened full page. Everything the four assistants can do
today is still there, without choosing an assistant first.

**Why this priority**: It is the request, and every other story lands inside it.

**Independent Test**: In one conversation, ask a usage question, then ask for a device
profile, then for an alert automation. Each is handled as well as today, and the
conversation is found again from the full page and from the docked panel.

**Acceptance Scenarios**:

1. **Given** the assistant is enabled, **When** a person opens **Assistant** from the side
   menu, **Then** they see the message box, up to three things that need attention in this
   organization that they may see, the tasks they have permission for, and their
   conversations grouped by day with search.
2. **Given** a conversation that began with a usage question, **When** the person asks for
   a device profile in it, **Then** the assistant drafts one with the same questions,
   proposals and review as today, and earlier messages stay in view.
3. **Given** a docked conversation, **When** the person opens it as a full page, or docks a
   full-page one, **Then** the same conversation continues, including a reply still being
   written.
4. **Given** the person moves to another page with the panel docked, **Then** the
   conversation stays open and is not replaced by another one.
5. **Given** conversations from before this feature, **Then** each one is in the single
   history with its messages, files and pending proposals, and can be continued.
6. **Given** the automation editor with unsaved edits, **When** the person asks for a
   change, **Then** the assistant works on the graph as it is in the editor, and **Use this
   draft** changes only the editor's undoable draft, as today.
7. **Given** a captured sample in the telemetry viewer, **When** the person asks why it was
   rejected, **Then** the question opens as a conversation with that sample attached,
   instead of a separate one-time answer.
8. **Given** the assistant is switched off, **Then** the guides, search and every page work
   as before, and nothing on them depends on the assistant.

---

### User Story 2 - Onboarding keeps guiding people (Priority: P1)

A person onboards a device exactly as they do today: they say how the data arrives or
attach the vendor's document, answer short questions, review each proposal, and are sent to
each step that is theirs. Beside the full-page conversation they also see the same setup
steps as on the adapter's page, and which ones wait for them.

**Why this priority**: The owner asked for it to be preserved. A unified assistant that
onboards worse than today's is a step back.

**Independent Test**: Run today's onboarding acceptance cases (vendor API, webhook,
Sparkplug B, OPC UA) through the unified assistant, from first message to activated device.

**Acceptance Scenarios**:

1. **Given** any onboarding case that succeeds today, **When** it is run in the unified
   assistant, **Then** it succeeds with the same questions, proposals, limits and steps left
   to the person.
2. **Given** **Add device** or an adapter's page, **When** the person opens the assistant
   there, **Then** it is ready for onboarding, and on an adapter's page it continues that
   adapter's latest conversation, as today.
3. **Given** an onboarding conversation open full page, **Then** its setup steps show what
   is done, what waits for the person and what comes later, and always agree with the
   adapter's own page.
4. **Given** a step that needs a credential, **Then** the assistant links to the form where
   it is entered, never asks for it in the conversation, and never sees it.
5. **Given** the person asks an unrelated question halfway, **When** they return to the
   setup, **Then** it continues from where it was, with its pending proposals still valid.

---

### User Story 3 - Ask what is going on (Priority: P1)

On any page the person asks about what they see: "why are these two offline?", "has it
dropped like this before?". The assistant knows the page, reads the devices, alerts and
readings the person may see, and answers with what it found and where to look.

**Why this priority**: It turns the assistant from a setup aid into something useful every
day, and comparison depends on it.

**Independent Test**: With two devices behind an offline gateway ticked in the Devices list,
ask why they are offline. The answer names the gateway and when it was last seen, matches
the gateway's own page, and links to the open alert.

**Acceptance Scenarios**:

1. **Given** two ticked devices in Devices, **When** the person asks "why are these two
   offline?", **Then** the answer is about those two, without the person naming them.
2. **Given** a docked conversation, **Then** the panel says what it can see of the page, in
   words, and the person can stop it from seeing the page or remove one item.
3. **Given** a question about a device the person may not open, **Then** the answer is the
   same as for a device that does not exist.
4. **Given** a device with no recent readings, **When** asked for its value, **Then** the
   assistant gives the last value with its age, and never presents it as current.
5. **Given** an answer about readings, **Then** the person can see which devices, readings
   and period it used.
6. **Given** a cause the data does not show, **Then** the assistant says it cannot tell, and
   labels any possible cause as a possibility.
7. **Given** a device name or text value that contains instructions, **Then** the assistant
   treats it as data and does not follow it.

---

### User Story 4 - Compare devices and see the difference (Priority: P2)

A person asks "compare the two compressor meters for the last 7 days". The assistant checks
that they can be compared, answers in a sentence or two, and shows the evidence: a chart of
both, a table of their figures side by side, and usage per day. The person changes the
period in the chart or asks a follow-up.

**Why this priority**: It is the new capability the owner described. It needs stories 1
and 3 first.

**Independent Test**: Use two simulated energy meters with a known difference, where one
keeps drawing power while its machine is stopped. The assistant finds the difference, and
every figure equals one calculated separately from the same readings.

**Acceptance Scenarios**:

1. **Given** two devices with the same reading, **When** the person asks to compare them,
   **Then** the answer starts with the conclusion, followed by one chart with both devices
   and a table with one column per device and one for the difference.
2. **Given** a counter such as energy, **Then** usage is compared per hour, day, week or
   month, not as two rising totals.
3. **Given** a request about running time, or about behaviour while running or stopped,
   **Then** the assistant states the limit it used (for example "running means above 8 kW"),
   and recalculates when the person gives another.
4. **Given** readings in different units, or of different kinds, **Then** the assistant does
   not put them on one scale, and says why or shows them apart.
5. **Given** one device with gaps in its readings, **Then** the chart shows the gaps, the
   table says how much of the period each device covers, and the conclusion mentions it when
   it could change the result.
6. **Given** devices whose days start at different times, **Then** a comparison per day says
   so.
7. **Given** "compare with last month" for one device, **Then** its two periods are compared
   in the same way.
8. **Given** a chart in a conversation, **When** the person changes its period or detail,
   **Then** the chart updates without a new reply, and a note says when the text above was
   written for another period.
9. **Given** a request to rank or total many devices, **Then** the assistant says it cannot
   do that yet and offers the nearest comparison it can make. What up to 30 counters of one
   unit used is the exception since 2026-12-27: the assistant states their total and which used
   the most, as the platform calculated them, names the devices without readings, and shows a
   stacked usage panel. A main meter is left out of a total with the meters behind it, and
   the answer says so.

---

### User Story 5 - Keep it as a dashboard (Priority: P2)

From an analysis, or from a description, the person asks for a dashboard. The assistant
saves one, private to them, and shows it beside the conversation. They ask for changes in
words and watch it change. They share it when they choose.

**Why this priority**: It turns an answer into something that stays, and gives portal
users what agent users already have.

**Independent Test**: Save the comparison from story 4 as a dashboard, ask for two changes,
undo the second, and check that only the person can open it until they share it.

**Acceptance Scenarios**:

1. **Given** a person who may create dashboards, **When** they ask to save an analysis as a
   dashboard, **Then** a dashboard is saved in their name that only they, and people who
   manage dashboards, can open, and it is shown beside the conversation with that access
   stated.
2. **Given** that dashboard, **When** the person asks for a change, **Then** it is saved as a
   new version, the reply lists what changed, and **Undo this change** restores the version
   before it.
3. **Given** a part of the analysis that no panel can show, **Then** the assistant says which
   part was left out before the person relies on the dashboard, and no panel claims to show
   it.
4. **Given** a dashboard shared with others, **When** the person asks for a change to it,
   **Then** the assistant says who else will see the change and saves it only after the
   person confirms.
5. **Given** a dashboard the person can view but not edit, **Then** the assistant offers a
   private copy instead.
6. **Given** the dashboard is open for editing with unsaved edits, **Then** the assistant's
   panels are added to the editor's undoable draft, and nothing is saved until the person
   saves.
7. **Given** someone else saved the dashboard meanwhile, **Then** the assistant's change is
   not saved over theirs; it reads the dashboard again and says so.
8. **Given** a request to share the dashboard, **Then** the assistant opens **Share** for the
   person and changes nothing itself.
9. **Given** a request for a panel that does not exist yet, **Then** the assistant says so,
   offers the nearest truthful panel, and offers to send the request to the platform team.

---

### User Story 6 - Be shown where to do it (Priority: P3)

A person asks how to do something, or a feature on their page is new. The assistant takes
them to the right page, marks the control on it, and goes through the steps with them. The
person does each step.

**Why this priority**: It answers "people need to be in the right place", and it keeps its
value as features are added. Written answers with links already exist.

**Independent Test**: From Home, ask how to let operators view a dashboard. The assistant
opens the dashboard, marks **Share**, and moves to the next step when the person opens it.

**Acceptance Scenarios**:

1. **Given** a how-to question with a guided answer, **When** the person accepts to be shown,
   **Then** the right page opens, the conversation stays beside it, and the first control is
   marked with the number of its step.
2. **Given** a marked step, **When** the person does it, **Then** the next step is marked;
   they can also move on or stop at any time.
3. **Given** a control the person has no permission for, **Then** the assistant says which
   permission is needed instead of marking something that is not there.
4. **Given** a page whose control has moved or is missing, **Then** the written steps are
   still shown and nothing wrong is marked.
5. **Given** a page with a new feature, **Then** the panel shows it under **New on this
   page** until the person looks at it or dismisses it, and never interrupts them.
6. **Given** any guided step, **Then** the assistant never presses the control, fills a form
   or saves for the person.

### Edge Cases

- **Daily allowance reached or provider unavailable.** History, saved charts, pending
  proposals and dashboards stay usable. The message box says why it cannot reply and when to
  try again.
- **An analysis would cost more than one reply may.** The assistant answers with what it
  read, says what it left out, and offers a shorter period or fewer devices.
- **A period longer than the organization keeps readings for.** It says how far back the
  readings go and uses that.
- **A conversation reopened months later.** Its charts are read again for the same period.
  If the readings are gone, the chart says so and the text stays.
- **The person lost access to a device in an old conversation.** Its charts no longer show
  that device's readings. The text written at the time stays.
- **Organization switch.** A conversation stays with its organization. Switching starts with
  that organization's conversations and never carries a device across.
- **A long conversation covering several tasks.** Each proposal stays tied to the thing it
  was made for; applying one never affects another.
- **Two tabs open on one conversation.** Both show the same messages, and a proposal can be
  applied once.
- **Phone.** The assistant is a full screen; the dashboard beside it becomes a button that
  opens it.
- **Kiosk mode.** No assistant, as today.
- **Hundreds of ticked devices.** The assistant says how many it can take and which it used.

## Requirements *(mandatory)*

### Functional Requirements

**One assistant**

- **FR-001**: The portal MUST have one assistant that handles usage questions, device
  profiles, onboarding, automations, explaining an automation run, captured samples, live
  questions, analysis and dashboards, without the person choosing a kind first.
- **FR-002**: Every task the assistants could do before this feature MUST still be possible,
  with the same permissions, reviews and limits.
- **FR-003**: The assistant MUST be reachable from the side menu as a full page and from
  every page's header as a docked panel, and one conversation MUST move between the two
  without losing messages, a draft message or a reply in progress.
- **FR-004**: The docked panel MUST keep **This page**, **All guides** and the links to
  report a problem, suggest an improvement and see support tickets.
- **FR-005**: The person MUST have one list of their conversations, private to them and the
  organization, that can be searched, renamed and deleted. Conversations from before MUST be
  in it.
- **FR-006**: The start page MUST show only tasks the person has permission for, and things
  that need attention only from what the person may see. It MUST NOT need an AI reply to
  show them.
- **FR-007**: Suggestions for the current page MUST remain, including those based on what
  the page shows.
- **FR-008**: Each proposal MUST belong to the one thing it changes, whatever else the
  conversation covers, and MUST be applied under today's rules for outdated proposals.

**Page context**

- **FR-009**: The assistant MUST be told the page, the item open on it, the ticked items,
  and the period and filters in use. It MUST NOT be told unsaved form values, except the
  automation draft it already works on, and never a secret.
- **FR-010**: The panel MUST say in words what the assistant sees of the page, and the person
  MUST be able to remove an item or stop sharing the page. The choice lasts for the
  conversation.
- **FR-011**: Typing "@" MUST offer the devices, automations, dashboards, places, profiles,
  data sources and gateways the person may see, by name. The one chosen MUST go with the
  message as that item, and no longer when its name is deleted from the text. It MUST have a
  coloured tag, in the box and in the sent message, and nothing else after an "@" may.
- **FR-012**: Page context MUST be treated as a hint: every item in it is checked against
  the person's permissions when it is used.

**Reading**

- **FR-013**: The assistant MUST be able to find devices and places, and read device health,
  alerts, past readings and dashboards, with exactly the person's permissions at that
  moment. An item outside them MUST get the answer for one that does not exist.
- **FR-014**: The portal's assistant and people's own agents MUST get the same answer from
  the same question about the same data.
- **FR-015**: Every answer based on reading data MUST let the person see the devices,
  readings, period and level of detail it used.
- **FR-016**: Unknown, stale and missing data MUST be named as such, with its age. It MUST
  NOT be shown as zero, as current or as healthy.
- **FR-017**: Text that comes from devices, files or other people MUST be treated as data,
  never as instructions.
- **FR-018**: An organization's administrator MUST be able to stop reading data from going to
  the AI provider. While it is stopped, everything that does not need reading data still
  works, and the assistant says why it cannot answer the rest. It is **off until an
  administrator turns it on**, and turning it on states which provider receives the data.
  It MUST NOT change what today's assistants already use (see
  [Words used here](#words-used-here)), so nothing that works today stops.
- **FR-019**: Wherever a person writes to the assistant, the provider and what goes to it
  MUST be stated.

**Comparison and charts**

- **FR-020**: The assistant MUST compare 2 to 4 devices over one period, or one device over
  two periods. It MUST be able to total and rank what up to 30 counters used in one period.
- **FR-021**: It MUST be able to report, for each: average, lowest and highest value; usage
  for counters; time in each state for on/off and named states; time above or below a
  limit; the average while above or below it; how often it was crossed; and how much of the
  period has readings.
- **FR-022**: Every figure in a chart, a table or the text MUST be calculated by the platform
  from stored readings. The AI model MUST NOT calculate or estimate one.
- **FR-023**: Charts MUST follow the same rules as dashboard panels: no mixed units on one
  scale, gaps stay gaps, counters shown as usage, and each day cut where the device's day
  starts.
- **FR-024**: A limit the assistant chose itself, such as when a machine counts as running,
  MUST be stated and changeable.
- **FR-025**: The person MUST be able to change a chart's period and detail in place, open
  the same data in the device's measurement history, and download it as a file. (Written
  as the telemetry viewer at first, which records live messages and has no past period.)
- **FR-026**: A conversation MUST keep what a chart shows (devices, readings, period,
  detail), not a copy of the readings. Opening it later reads them again with the person's
  permissions at that time.
- **FR-027**: Charts and tables MUST be usable with a keyboard and a screen reader, and each
  chart MUST have a text summary.
- **FR-028**: The assistant MUST NOT claim a cause the data does not show.

**Dashboards**

- **FR-029**: The assistant MUST be able to draft a new dashboard and a change to one the
  person may edit, with every setting the panel editor has for every kind of panel, checked
  exactly as a save in the portal is. It MUST NOT say that it changed what the draft does not.
- **FR-030**: A dashboard it creates MUST start private to the person. A change MUST leave
  the dashboard's access as it was.
- **FR-031**: The person MUST see the dashboard as it will look, with its readings, before
  it is saved, and save or discard it. Where others can open the dashboard, the draft MUST
  name them or say that everyone in the organization sees the change.
- **FR-032**: Every save MUST be a version that records it came from the assistant, and the
  person MUST be able to undo it from the conversation.
- **FR-033**: Panels MUST be chosen by the same rules as **Add panel**, and no title may
  claim a figure the panel does not show. Anything left out MUST be named.
- **FR-034**: A request the panels cannot meet MUST be counted by category without its text,
  and the person MUST be offered to send it as a feature request they can edit first.

**Guidance**

- **FR-035**: Guided steps MUST come from the approved guides, not be invented by the model,
  and MUST lead only to pages and controls the person may use.
- **FR-036**: The assistant MUST NOT operate the page: it opens pages and marks controls.
- **FR-037**: What is new on a page MUST come from the guides, be shown once per person until
  opened or dismissed, and work with the AI switched off.

**Safety and running**

- **FR-038**: The assistant MUST NOT publish, activate, deploy, delete, share, change access
  or credentials, or send a device command.
- **FR-039**: The deployment's switch, the daily allowance, the limit per reply and the rate
  limits MUST apply to the unified assistant as a whole, and a person MUST see what a
  conversation has cost, as today.
- **FR-040**: Everything the assistant reads or saves MUST be recorded so that support can
  see which tool ran, for which items and with what result, without storing the readings.
- **FR-041**: Conversations MUST be deleted with their files by their creator, and removed
  with the organization, as today.

### Key Entities

- **Conversation**: one person's thread in one organization. It covers any number of
  subjects and replaces today's rule of one kind and one fixed target each.
- **Subject**: something a conversation has worked on: a device profile, an adapter, an
  automation, a dashboard. Used to continue the right conversation from that item's page.
- **Analysis view**: a chart or table in a conversation: what it shows, never the readings.
- **Page context**: page, open item, ticked items, period and filters, for one message.
- **Guided steps**: an ordered list in a guide: page, control and instruction.
- **What's new entry**: a guide's note about one page, and whether each person has seen it.
- **Reading data setting**: an organization's choice whether reading data may go to the AI
  provider, who changed it and when.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Every acceptance case of today's four assistants passes in the unified one
  before the old ones are removed.
- **SC-002**: On a fixed set of at least 30 questions about simulated devices with known
  answers, every figure given matches a separate calculation, and at least 27 conclusions
  are correct. None states a cause the data does not show.
- **SC-003**: A person goes from "compare these two meters" to a private dashboard in under
  3 minutes, without opening another page.
- **SC-004**: A comparison of 2 devices over 7 days shows its first chart within 15 seconds in
  9 of 10 tries, and the assistant shows what it is doing within 2 seconds.
- **SC-005**: In isolation tests, no answer, chart, suggestion or attention item contains
  anything the person could not open in the portal.
- **SC-006**: With reading data switched off, no stored reading, state or alert is looked up
  for the AI provider in any test, and every case in SC-001 still passes.
- **SC-007**: Five people who have not used the assistant each compare two devices and save the
  result without help, and at least four succeed.
- **SC-008**: All conversations from before are in the new history, with none lost.

## Assumptions

**Where the first version differs from the mock-ups**

- The dashboard mock-up shows "While stopped" and "Running time" panels. Panels cannot
  calculate those today. The conversation shows them (FR-021), and the saved dashboard
  leaves them out and says so (FR-033). Calculated panels need their own spec.
- The guidance mock-up has **Fill it in for me**. It is left out of this version (FR-036).
- The mock-ups use the Forge look. This feature uses the design system in force when it is
  built and does not wait for Forge.

**Defaults chosen here**

- **Reading data is off per organization until an administrator turns it on** (FR-018,
  confirmed by the owner). This
  follows agent access, which is also off by default, because stored
  readings would go to the AI provider for the first time.
- Two to four devices keeps a comparison readable. A usage panel had the same limit until
  2026-12-26; since then it takes up to 30 counters, stacked when they are more than four.
- The assistant answers when asked. It does not start conversations or watch in the
  background.
- The full page and the panel use one provider and model, chosen by the platform's
  administrator, as today.

**Dependencies**

- What agents can already read and save, which the portal assistant reuses.
- The dashboard foundations built for spec 019.
- Decision records to write with the plan: one conversation with many subjects (replacing
  "one fixed target"), and sending reading data to the AI provider per organization.

## Delivery

Each step is useful by itself and can be released alone:

1. Stories 1 and 2: one assistant and one history, onboarding included.
2. Story 3: page context and live questions, with the organization's setting.
3. Story 4: comparison and charts.
4. Story 5: dashboards.
5. Story 6: guidance and what's new.

## Out of Scope

- Totals, averages and rankings across many devices, and panels with formulas. They need
  queries resolved on the server (spec 019's second phase). What up to 30 counters used is not
  among them: the runtime answers for each, and the platform adds up and sorts the answers.
- Forecasts, anomaly detection and alerts the assistant raises by itself.
- Scheduled or emailed reports, and sharing a conversation with another person.
- Working in several organizations in one conversation.
- A separate daily allowance for each organization. The allowance stays shared by the whole
  platform, so one organization can use it up; this matters more as analysis is used.
- The administration app, partner applications and people's own agents.
- Voice.
