# Feature Specification: Parameter Thresholds and Threshold Alerts

**Feature Branch**: `spec/048-parameter-thresholds`

**Created**: 2026-12-24

**Status**: Draft

**Input**: The owner asked whether alerts could be set from the threshold ranges on
dashboard widgets, so that the two are no longer disconnected, and that the AI assistant
be able to do it. In discussion the owner decided that such alerts are a different thing
from automations; that ranges are set on the parameter and reused by widgets; that the
parameter gives default colours a widget may override; that one alert changes level and
clears only at normal; and that counters, with hourly, daily, weekly, monthly and custom
periods, are part of the same feature. The owner then asked how the assistant fits into
the work: offering thresholds when a device is being created, accepted or has started
sending, and adding them when a person tags a device and asks.

## Context

A **parameter** is one reading a device reports, described by its device profile. A
**threshold** says that some values of that reading, or some amount of use, deserve
attention. A **level** says how much: normal, warning or critical. Each range or state also
has its own name and colour.

What exists today, and what this feature has to respect:

- **Dashboard thresholds only colour.** The ranges in a panel's **Thresholds** section are
  stored with that panel. Two panels of one reading can disagree, and nobody is told when a
  reading enters a red range ([dashboards](../../docs/features/dashboards.md)).
- **Values with states already carry a tone.** A profile can label each value of an on/off
  or choice reading and give it a tone, and a panel can set its own colour for a value.
- **Automations raise alerts from a graph.** They remain the way to act on several
  readings, time windows, calculations or commands. A workflow holds one alert, always a
  warning ([automation](../../docs/features/automation.md)).
- **Offline alerts need no automation** and send nothing yet
  ([alerts](../../docs/features/alerts.md)).
- **"Alert limits" already means something else**: the values at which running automations
  alert, drawn on time series panels
  ([spec 037](../037-alert-limits-on-charts/spec.md)). This feature says **thresholds**.
- **Profile alarm templates were retired** because nothing read them
  ([ADR-058](../../docs/adr/ADR-058-retire-profile-alarm-templates.md)), which said
  profile-wide alerting would be built on automations. This feature decides otherwise, so
  it needs a new ADR amending that part.
- **A published profile version cannot change.** A device profile belongs to one
  organization; a device moved to another organization gets a copy of it.

## Clarifications

### Session 2026-12-24

- Q: Are alerts from value thresholds the same thing as automation alerts? → A: No. They
  come directly from thresholds; automations stay for complex cases.
- Q: Where are the ranges set? → A: On the parameter, reused by dashboard widgets.
- Q: What may a widget override? → A: The colours. It does not change values, names,
  levels or whether a range alerts.
- Q: Are the levels' names and colours fixed? → A: No (2026-12-25). Each range or state
  has its own name and colour. The colour picker offers the Normal, Warning and Critical
  presets above free colours; each range still has one of the three levels, which is what
  alerting uses.
- Q: How does the editor lay thresholds out? → A: As Grafana does (2026-12-25). One
  **Add threshold**, the highest value first, **Base** at the bottom for everything below
  the lowest. Low and negative limits are ordinary rows. On/off and choice readings are
  value mappings: the value sent, the name to show and its colour.
- Q: Is the level asked for on its own? → A: Not until thresholds alert (2026-12-25). A
  preset sets it and a free colour counts as normal. The alerting screens ask which alert
  each range raises, free colours included, next to the switch that turns it on.
- Q: What happens when a warning becomes critical? → A: The same alert is updated. It
  clears only when the reading is back to normal.
- Q: Do thresholds differ by parameter type? → A: Yes: ranges for numbers, a level per
  value for on/off and choice readings, usage per period for counters.
- Q: Are counters part of this feature? → A: Yes, with hourly, daily, weekly, monthly and
  custom periods.
- Q: What is a custom period? → A: Every N hours, days, weeks or months, counted from a
  chosen start.
- Q: Where does the assistant come in? → A: It offers thresholds at the moments a device
  is set up, and adds them when a person tags a device and asks.
- Q: Is every threshold an alert? → A: No (2026-12-25). Ranges may only colour. A person
  draws them on a panel, may then use them for the reading, and turns alerting on
  separately, range by range.
- Q: How are thresholds edited from a panel? → A: In a dialog over the panel editor
  (2026-12-25): a table with one row for each range, value or limit, holding its name,
  start, alert switch and level. Hold time, margin and recipients are set once for the
  reading, in a line under the rows.
- Q: When are devices and past alerts counted? → A: Only when a person asks, with a button
  (2026-12-25). No threshold screen shows a number of devices or the 7 day preview by
  itself.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Set a reading's thresholds once (Priority: P1)

A person responsible for cold rooms sets, for the air temperature of the cold room sensor
profile, a warning from 5 °C and a critical from 8 °C. Every Stat, Gauge and time series
panel of that reading shows those ranges, on every sensor of the profile, without anyone
typing the numbers into a panel. On one dashboard an editor picks other colours.

**Why this priority**: it is the single source that everything else reads.

**Independent Test**: set thresholds on a parameter, add panels for two devices of that
profile, and confirm both show the ranges and follow a later change.

**Acceptance Scenarios**:

1. **Given** thresholds saved for a parameter, **When** a person who can view the device
   opens a panel of that reading that follows the parameter, **Then** it shows the ranges
   with their names and colours.
2. **Given** that panel, **When** an editor gives the warning range another colour,
   **Then** only that panel changes colour, and its values and levels stay those of the
   parameter.
3. **Given** a panel that follows the parameter, **When** the warning value changes from
   5 to 6, **Then** open dashboards show 6 without a reload.
4. **Given** a person who may edit dashboards but not thresholds, **When** they open the
   panel's Thresholds section, **Then** they see the parameter's ranges, can change
   colours, and cannot change values, levels or alerting.
5. **Given** thresholds in one organization, **When** a member of another organization
   asks for them by any route, **Then** they see and receive nothing of them.

---

### User Story 2 - One alert that follows the reading (Priority: P1)

The temperature of cold room 1 climbs. A warning alert opens. It keeps climbing, and the
same alert becomes critical. It falls, the alert eases to warning, and when the reading is
back to normal it clears.

**Why this priority**: this is the request. A range that nobody is told about is
decoration.

**Independent Test**: with a simulated device, drive the reading up and down through both
ranges and confirm exactly one alert with each change in its history.

**Acceptance Scenarios**:

1. **Given** alerting thresholds with a hold time of 5 minutes, **When** the reading stays
   in the warning range for 5 minutes, **Then** one warning alert opens for that device
   and reading.
2. **Given** that alert, **When** the reading stays in the critical range for the hold
   time, **Then** the same alert becomes critical; no second alert opens and nothing is
   cleared.
3. **Given** a critical alert, **When** the reading falls into the warning range and stays
   there for the hold time, **Then** the alert is shown as warning and stays open.
4. **Given** an open alert with a clearing margin of 0.5 °C, **When** the reading stays
   below 4.5 °C for the hold time, **Then** the alert clears.
5. **Given** a reading that goes from normal straight into the critical range and stays,
   **When** the hold time passes, **Then** one critical alert opens.
6. **Given** an acknowledged warning alert, **When** it becomes critical, **Then** it
   needs acknowledging again, and the earlier acknowledgement stays in its history.
7. **Given** an open alert, **When** the device stops reporting, **Then** the alert keeps
   its level and does not clear.

---

### User Story 3 - Be told, and be able to quieten it (Priority: P1)

While setting the thresholds the person chooses who is told. They hear when an alert is
raised, when it gets worse and when it clears. During a defrost they mute cold room 1 for
two hours.

**Why this priority**: an alert that only sits in a list is found too late.

**Independent Test**: choose recipients, run the reading through a full cycle, and count
the messages; repeat while muted.

**Acceptance Scenarios**:

1. **Given** thresholds with alerting on, **When** a person sets them up, **Then** they are
   preselected as a recipient and can add or remove members.
2. **Given** a recipient, **When** an alert is raised, becomes critical or clears,
   **Then** they are told once for each, by the bell, and by email and push as their own
   preferences allow.
3. **Given** a critical alert, **When** it eases to warning, **Then** nobody is told.
4. **Given** a muted device, **When** an alert is raised, **Then** it is recorded and
   listed, and nobody is told.
5. **Given** 30 devices crossing the same threshold within a minute, **When** recipients
   are told, **Then** each gets the first notice and one summary of the rest, not 30
   messages.

---

### User Story 4 - On/off and choice readings (Priority: P2)

For a door sensor the person marks "Open" as critical after 5 minutes. For a pump's mode,
"Fault" is critical and "Manual" is a warning.

**Why this priority**: many of the readings people care about are not numbers.

**Independent Test**: set levels on the values of a choice reading and drive a simulator
through them.

**Acceptance Scenarios**:

1. **Given** a door reading with "Open" set to alert as critical, **When** the door stays
   open for the hold time, **Then** a critical alert opens, and it clears after the door
   stays closed for the hold time.
2. **Given** a choice reading with a warning value and a critical value, **When** it moves
   from one to the other and stays, **Then** the same alert changes level.
3. **Given** a profile whose values already have tones, **When** nobody has turned
   alerting on, **Then** panels look as before and no alert is raised.

---

### User Story 5 - Use per period for counters (Priority: P2)

The person sets a warning at 40 kWh a day and a critical at 50 for an energy meter, and
another organization sets a monthly water limit from its billing day, the 15th.

**Why this priority**: for meters the reading itself says nothing; the use does.

**Independent Test**: with a simulated meter, pass both daily limits, roll into the next
day, and include a meter reset in one period.

**Acceptance Scenarios**:

1. **Given** a daily limit of 40 kWh, **When** use since midnight in the device's time
   zone passes 40, **Then** one warning alert opens for that day.
2. **Given** that alert, **When** use passes the critical limit, **Then** the same alert
   becomes critical.
3. **Given** an open daily alert, **When** the next day starts, **Then** it clears, no
   "cleared" message is sent, and the new day starts from zero.
4. **Given** a meter that resets or rolls over within a period, **When** use is added up,
   **Then** it counts the use on both sides and never a negative amount.
5. **Given** periods of 8 hours from 06:00, **When** the time passes 14:00, **Then** a new
   period starts.
6. **Given** a Consumption panel with daily bars, **When** a daily limit exists, **Then**
   the limit is drawn across the bars.

---

### User Story 6 - One device that differs (Priority: P2)

Cold room 3 holds flowers, not meat. The person gives it its own thresholds. The other
rooms keep the profile's.

**Why this priority**: without it a single exception forces a second profile.

**Independent Test**: override one device, then change the profile-wide value and confirm
the overridden device does not move.

**Acceptance Scenarios**:

1. **Given** profile thresholds, **When** a device is given its own for that reading,
   **Then** its panels and alerts use only its own, and its page says so.
2. **Given** an overridden device, **When** the profile's thresholds change, **Then** it
   keeps its own.
3. **Given** an override, **When** it is removed, **Then** the device follows the profile
   again.

---

### User Story 7 - Keep the ranges already drawn (Priority: P2)

A person draws ranges on a panel, or has spent time on them in their dashboards, and is
asked nothing while doing it. If the ranges describe the reading and not only that panel,
they press **Use for this reading**. Nothing alerts until they turn it on.

**Why this priority**: it is how drawn colours lead to alerts without typing a limit twice,
and how existing work is kept.

**Independent Test**: draw ranges on a panel, use them for the reading, and confirm that
nothing alerts and that another panel can follow them; open a dashboard saved before this
feature and confirm it is unchanged and silent.

**Acceptance Scenarios**:

1. **Given** a dashboard saved before this feature, **When** it is opened, **Then** its
   panels look as before and raise no alert.
2. **Given** a panel with its own ranges, **When** a person who may manage thresholds
   chooses **Use for this reading**, **Then** they choose every device of the profile or
   this device only, neither preselected, check the names, and are told it saves at once.
   No level and no alert is asked: a preset colour keeps its level and any other colour
   counts as normal.
3. **Given** they have confirmed, **When** the panel is drawn again, **Then** it follows the
   reading and looks the same. The reading's thresholds stay even if the dashboard is then
   not saved.
4. **Given** a parameter that already has thresholds, **When** a panel still has its own
   ranges, **Then** it keeps them until someone switches it to follow the parameter, and
   its editor says they differ. Using them for the reading says what it replaces, and which
   alerts would stop, before anything is saved.
5. **Given** a person who may not manage thresholds, **When** they edit a panel, **Then**
   neither using its ranges for the reading nor editing the reading's thresholds is offered.
6. **Given** a panel that follows its reading, **When** the person chooses to edit the
   thresholds, **Then** a dialog with the table opens over the panel editor, and they do not
   leave it.

---

### User Story 8 - Ask the assistant (Priority: P2)

A person types "add alert thresholds for @cold-room-3". The assistant looks at what the
device reports, asks what it cannot know, and shows a proposal. Or they ask it to "alert
me and the night shift when the cold rooms go amber or red", and it reads the ranges on the
dashboard. In both, the person saves.

**Why this priority**: the owner asked for it, and it turns a sentence into alerting.

**Independent Test**: tag one device of a profile with several, ask for thresholds,
inspect the proposal and its scope, and confirm nothing alerts until it is saved.

**Acceptance Scenarios**:

1. **Given** a tagged device whose profile has other devices, **When** the person asks for
   thresholds, **Then** they choose between this device only and every device of the
   profile before anything is saved.
2. **Given** several tagged devices of different profiles, **When** the person asks,
   **Then** one proposal groups the thresholds by profile.
3. **Given** a dashboard with ranges, **When** a person asks for alerts on them, **Then**
   the assistant shows one proposal naming every parameter, device, range, level, hold time
   and recipient.
4. **Given** a proposal, **When** the person has not saved it, **Then** no panel and no
   alerting has changed.
5. **Given** a reading with no basis for a value (nothing said, no ranges, and no readings
   it may look at), **When** the person asks, **Then** the assistant asks for the values
   and does not invent them.
6. **Given** a person who may not manage thresholds, **When** they ask, **Then** the
   assistant says so and says who can, and nothing is proposed as if it could be saved.
7. **Given** colours that do not show which side is bad, **When** the assistant reads
   them, **Then** it asks instead of guessing.

---

### User Story 9 - Be offered thresholds while setting up (Priority: P2)

A person adds a freezer sensor. When its first readings have arrived, the setup says that
no thresholds watch it yet and offers to add them. They ask for suggestions, check how often
those would have alerted in the past week, and save. The next freezer of the same profile
asks nothing: it says it follows the thresholds.

**Why this priority**: the moment a device starts reporting is when someone is thinking
about what would be wrong with it.

**Independent Test**: onboard a first and a second device of a profile, accept a batch from
discovery, and confirm one offer for the profile and none after it is dismissed or done.

**Acceptance Scenarios**:

1. **Given** a profile with no thresholds in the organization, **When** the setup of one of
   its devices completes, **Then** the person is offered thresholds for the readings that
   can have them, and the setup is complete whether or not they take it.
2. **Given** a profile that already has thresholds, **When** another of its devices is set
   up, **Then** nothing is asked and the setup lists what will watch the device.
3. **Given** a run that onboards 30 devices of one profile from discovery, **When** it
   finishes, **Then** there is one offer for the profile, not 30.
4. **Given** the assistant is drafting a new profile, **When** its readings are agreed,
   **Then** it asks once which readings should alert, and accepts "none".
5. **Given** an offer that was dismissed, **When** another device of that profile is set
   up, **Then** it is not asked again.
6. **Given** a device whose first readings arrive hours after its setup, **When** a person
   opens it, **Then** the offer is still on its page.
7. **Given** the assistant is off or unavailable, **When** an offer is shown, **Then** it
   opens the thresholds editor, and everything in it works by hand.

### Edge Cases

- **Readings below a range.** A battery or a pressure can be bad when low. Ranges below
  normal and above normal are separate conditions: a reading that goes from one side to
  the other clears the first alert and raises the second.
- **A rarely reporting device.** A reading counts as current for as long as the device is
  expected to take to report again. After that it is unknown: the hold time neither
  restarts nor completes, and no alert changes.
- **Late and historical readings** never raise, change or clear a level alert. A late
  counter reading is added to the use of the period it was observed in, if that period
  is still running.
- **Missing counter readings.** Use is then at least what was counted. It may raise an
  alert and is never presented as complete.
- **Thresholds saved while devices are already out of range.** Alerts open after the hold
  time, and messages are summarised as in story 3.
- **Thresholds changed or removed with an open alert.** The alert is judged again under
  the new ones. If it no longer applies it ends with the reason "thresholds changed", not
  as though the reading had recovered.
- **A counter limit saved part way through a period.** Use since the period started
  counts.
- **A period longer than the organization keeps readings** is refused.
- **Month starts on the 29th, 30th or 31st.** A shorter month starts on its last day.
- **Clock changes.** A day is the local day, 23 or 25 hours when the clocks move.
- **The unit changes.** A published parameter keeps its unit. If the unit of a parameter
  that is still a draft changes, its thresholds stop alerting until a person confirms or
  changes the values.
- **A new profile version** keeps the thresholds. A parameter the applied version no
  longer has is not watched, and its thresholds say so.
- **A device is moved, archived or hosted.** Thresholds and alerts are those of the
  organization the device belongs to now. A device's own override does not follow it to
  another organization, and its open alerts end in the one it leaves. The profile copy
  made by a move starts with no thresholds, and the move review says what will stop being
  watched.
- **An automation alerts on the same reading.** Both happen. The panel shows the
  parameter's ranges and, on time series, the automation's alert limit, told apart.
- **Processing is restarted or interrupted.** No alert is cleared or invented. Changes
  to thresholds show as not yet applied, and the previous ones stay in force.
- **A recipient loses access.** They are told nothing further.
- **A string, colour, timestamp or location reading** has no thresholds. Geofences cover
  location.

## Requirements *(mandatory)*

### Functional Requirements

**Setting thresholds**

- **FR-001**: A person with the permission to manage thresholds MUST be able to set them
  for a parameter of a device profile, applying to every device of that profile in their
  organization, and to override them for one device.
- **FR-002**: Thresholds MUST belong to one organization. A copy of a profile starts with
  none.
- **FR-003**: Changing thresholds MUST NOT require publishing a profile version or
  reconfiguring a device.
- **FR-004**: A numeric reading's thresholds MUST divide all its values into ranges, as
  panel ranges do today: a lowest range, and further ranges that each start at a value,
  which belongs to them. Each range has a name, a colour and a level. Warning and critical ranges
  may lie above the normal ones, below them, or both.
- **FR-005**: An on/off or choice reading MUST take a name, a colour and a level per value.
- **FR-006**: A counter MUST take limits on use per period, each with a level. Periods are
  hourly, daily (with a start time), weekly (with a start day), monthly (with a start day)
  and custom (every N hours, days, weeks or months from a chosen start), in the device's
  reporting time zone.
- **FR-007**: Each range, value or limit MUST say whether it alerts. Alerting MUST be off
  unless a person turns it on.
- **FR-008**: Thresholds on numeric, on/off and choice readings MUST have a hold time,
  default 5 minutes and allowed to be zero; numeric ones MUST also have a clearing margin,
  default zero. Counter limits have neither.
- **FR-009**: Saving MUST validate that starting values are finite and all different, that
  only warning and critical can alert, that numeric thresholds which alert have at least
  one normal range, and that levels never fall when moving away from the normal ranges, so
  that there is no warning or critical band between two normal ones.
- **FR-010**: The system MUST show whether a saved change is in force, and MUST keep the
  previous thresholds in force until it is.
- **FR-011**: Every change MUST be recorded in the activity log with who made it and what
  changed.
- **FR-012**: Managing thresholds MUST be its own permission, given by default to those
  who may manage devices. Editing a dashboard MUST NOT grant it.
- **FR-049**: Wherever thresholds are edited, each range, value or limit MUST be one row of
  a table holding what belongs to it. The hold time, clearing margin and recipients belong
  to the reading and MUST be shown once beneath the rows, only where a row alerts. Counter
  limits show the recipients alone.

**Dashboards**

- **FR-013**: A panel MUST be able to follow its parameter's thresholds. New panels of a
  parameter with thresholds MUST do so.
- **FR-014**: A following panel MUST take values, levels, names and colours from the thresholds in
  force for each of its devices, and MUST NOT store them.
- **FR-015**: A panel MUST be able to override the colour of each range or state, and
  nothing else about the thresholds.
- **FR-016**: A panel MUST keep the option of its own display-only ranges, which never
  alert. Dashboards saved before this feature MUST keep theirs, unchanged, until a person
  switches.
- **FR-017**: The panel editor MUST let a person who may manage thresholds edit the
  parameter's thresholds in a dialog over the editor, saying that the change affects other
  dashboards and alerting, and MUST let them use a panel's own ranges for the reading, for
  every device of the profile or for one, neither preselected, without asking for a level
  or an alert.
- **FR-018**: A Consumption panel MUST draw counter limits where its bars are for the
  limit's period, and MUST NOT draw a limit of another period as a line; it lists it.
- **FR-019**: A dashboard export, copy or template MUST carry whether a panel follows the
  parameter and its colour overrides, never the thresholds.

**Alerting**

- **FR-020**: There MUST be at most one open threshold alert per device, parameter and
  side (above or below); for counters, one per device, parameter and period, so that daily
  and monthly limits alert separately.
- **FR-021**: A level MUST take effect when the reading has been at that level or worse
  for the whole hold time. Easing and clearing MUST wait until the reading has been past
  the clearing margin for the hold time.
- **FR-022**: A change of level MUST update the open alert and add to its history. It MUST
  NOT clear it or open another.
- **FR-023**: A level alert MUST clear only when the reading is back to normal. A counter
  alert MUST clear when its period ends.
- **FR-024**: Unknown, stale, invalid or historical readings MUST NOT raise, change or
  clear a level alert.
- **FR-025**: Counter use MUST allow for resets and rollovers, count late readings in the
  running period, and survive a restart without losing or doubling use.
- **FR-026**: Threshold alerts MUST appear in the same inbox, event log, device views and
  alert reads as other alerts, as their own kind, with the level as severity, and with
  acknowledgement, assignment and comments.
- **FR-027**: An alert's detail MUST say which threshold was crossed, the value or use at
  each change of level, and show the reading around it.
- **FR-028**: An alert that gets worse MUST need acknowledging again.
- **FR-029**: Each threshold alert MUST count once against the organization's alert
  allowance, as automation alerts do. Changes of level MUST NOT count again, and the
  allowance MUST NOT stop an alert.

**Telling people**

- **FR-030**: Each set of thresholds MUST have its own recipients: up to 20 members who
  can view devices, with a choice to hear when it clears, default on. The person setting
  it up is preselected.
- **FR-031**: Recipients MUST be told when an alert is raised, gets worse, or clears, and
  not when it eases. A counter period ending sends nothing.
- **FR-032**: Delivery MUST use the bell, email and push, and respect each person's own
  preferences and current access. Thresholds MUST be their own choice among a person's
  email preferences.
- **FR-033**: When several alerts from one set of thresholds open within 5 minutes, each
  recipient MUST get, by email and by push, the first and one summary of the rest. The
  bell lists each.
- **FR-034**: A person who may manage thresholds MUST be able to mute a set, or one
  device, for a chosen time or until unmuted. Muting MUST NOT stop alerts being recorded.

**Assistant**

- **FR-035**: A person MUST be able to ask for thresholds by tagging devices or profiles,
  by naming a dashboard, or about the item open on the page, in whatever the conversation
  is working on. The assistant MUST be able to propose thresholds for several parameters
  and devices in one review.
- **FR-036**: The assistant MUST NOT save thresholds, recipients or mutes. A person saves
  a proposal, with their permissions checked at that moment; saying yes in the chat saves
  nothing.
- **FR-037**: Before saving, a proposal or an edit MUST show which devices it affects, and
  where a tagged device's profile has other devices, the person MUST choose between this
  device and all of them.
- **FR-038**: A proposal MUST say what each value is based on: the person's words, a
  dashboard's ranges, the profile's information, or past readings. Without a basis the
  assistant MUST ask.
- **FR-039**: The assistant MUST use stored readings only where the organization allows
  them to reach the AI provider. Where it does not, it asks for the values.
- **FR-040**: A proposal and the editor MUST let a person ask how many alerts the
  thresholds would have raised over the past 7 days, or on how many of those days a daily
  limit would have been passed, and MUST say when there is not enough history. Nothing is
  worked out, and no devices are counted, until they ask. The platform works this out and
  shows it to the person; it sends no readings to the AI provider.

**Offers while setting up**

- **FR-041**: The system MUST offer thresholds when a device's setup completes with stored
  readings, when a run from discovery finishes, and on the device's page while no
  thresholds watch it, for as long as the offer is not dismissed.
- **FR-042**: When the assistant drafts a profile, it MUST ask once which readings should
  alert. Thresholds saved before a device uses the parameter watch nothing until one does.
- **FR-043**: There MUST be at most one offer per profile in an organization. It is not
  made where thresholds exist, and not again after someone dismisses it.
- **FR-044**: An offer MUST NOT block or delay setup, MUST NOT preselect anything that
  alerts, and MUST be shown only to people who may manage thresholds.
- **FR-045**: No offer may call the assistant until a person asks it to. With the
  assistant off, offers open the editor.

**Boundaries**

- **FR-046**: Automations, their contract, their alerts and their alert limits on charts
  MUST NOT change. Thresholds MUST work with automations turned off.
- **FR-047**: Offline alerts MUST NOT change.
- **FR-048**: Help, feature documentation and the assistant's usage help MUST describe
  thresholds in the same pull requests as the behaviour.

### Key Entities

- **Threshold set**: an organization's thresholds for one parameter of a profile, or an
  override for one device: its ranges, value levels or period limits; hold time; clearing
  margin; which alert; recipients.
- **Range / value / limit**: a condition with a name, a colour and a level.
- **Level**: normal, warning or critical; what alerting uses. It gives the colour until the
  range has its own.
- **Panel colour override**: a colour a panel uses in place of a range's or state's own.
- **Threshold alert**: one episode for a device and parameter, whose level can change,
  with a history of those changes.
- **Period use**: what a counter has used in its current period.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A person sets warning and critical for a profile of 100 devices once, in
  under 2 minutes, and types no number into any panel.
- **SC-002**: A full cycle from normal to warning, critical, warning and normal gives
  exactly one alert, three messages to each recipient, and four entries in its history.
- **SC-003**: A level alert appears within 30 seconds of its hold time completing, and a
  counter alert within 5 minutes of use passing a limit.
- **SC-004**: Saved thresholds are in force within 1 minute in normal operation.
- **SC-005**: After the release, no dashboard looks different and no new alert or message
  is produced until a person turns alerting on.
- **SC-006**: A drive with 30 devices crossing together sends each recipient no more than
  2 messages in 5 minutes.
- **SC-007**: Restarting the platform during an open alert and a running counter period
  changes neither the alert nor the counted use.
- **SC-008**: A member of another organization obtains no threshold, recipient or alert
  from the organization, in every access path tested.
- **SC-009**: A person who tags one device and gives the values has alerting thresholds
  saved in under 1 minute.
- **SC-010**: Onboarding 100 devices of one profile shows one offer at most.

## Assumptions

- "Parameter level" means a parameter of a device profile, edited beside the profile's
  published versions, by the organization that owns the profile.
- Threshold alerts count against the alert allowance like automation alerts (FR-029). This
  touches billing and was not discussed; the owner should confirm it.
- A separate permission for thresholds (FR-012) was not discussed; it keeps dashboard
  editors from changing who is alerted.
- The 7 day preview (FR-040) was not asked for. It is there to stop noisy thresholds
  before they are saved, and runs only when asked for.
- The hold time applies to easing and clearing as well as raising, so that a reading
  sitting on a boundary does not open and close alerts, even with no margin.
- The routes and personal subscriptions of spec 018 are not built. This feature gives each
  threshold set its own recipients, as workflows have today.
- Saving thresholds is the person's explicit act that makes them run; there is no separate
  activation. The plan records this against the constitution's principle II.
- The new ADR amending ADR-058 is written with the plan.
- Delivery is in steps, each usable alone: thresholds and panel colours; numeric and state
  alerts; telling people; counters; the assistant; offers while setting up. They may be
  released together.

## Out of Scope

- Several readings in one condition, arithmetic, time windows and commands: automations.
- Rolling windows such as "any 24 hours", periods of uneven length such as shifts of
  different hours, and one-off date ranges.
- Thresholds on free text, colour, timestamp and location readings.
- Turning threshold alerts into integration events or webhooks.
- SMS and chat channels (spec 011).
- Outside AI agents setting or proposing thresholds.
- The assistant starting a conversation or a message on its own.
- Thresholds that a platform profile gives to every organization.
- Changing offline alerts, or giving them recipients.
