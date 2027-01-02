# Feature Specification: The Phone App

**Feature Branch**: `spec/056-phone-app`

**Created**: 2027-01-01

**Status**: Built and frozen (2027-01-02), but for the check on real phones (T053, T057). Lasting behaviour: [portal on phones](../../docs/features/portal-on-phones.md)

**Input**: "Shall we look into developing nice mobile apps." Agreed direction: redesign what
the installed portal looks like on a phone first, as an app built around a few jobs, then wrap
it as a store app. The owner approved the drawn screens ("Yes, write the spec").

## Context

[Spec 033](../033-pwa-web-push/spec.md) made the portal work on phones: it installs to the
home screen, sends push alerts, and its alert, device and dashboard pages fit the screen. It is
still the computer's portal made narrow. Measured on a 390 × 844 screen on 2027-01-01:

- On **Alerts** the first alert starts about halfway down, under two rows of header, two sets
  of tabs, three figures, a search field and a toolbar.
- **Devices** shows four devices at a time, and none of them says what the device reads.
- Most page headers take two rows, and every move between sections goes through a side menu of
  more than fifteen entries.
- A device's controls are on a third tab, away from the readings they change.

On a phone people do a few things: see what needs them, deal with an alert, look at a device,
change something on it, check a dashboard, and ask a question. This feature arranges the phone
layout around those jobs. It adds no second app: it is the same portal, the same sign-in and the
same permissions, and every page keeps its address, so links in emails and pushes still work.

A store app (Apple App Store and Google Play) comes after this, in its own spec. It will show
these same screens, so nothing here is thrown away.

**The drawings**: [dark](mockups/dark.webp) and [light](mockups/light.webp). They settle the
arrangement and the look. Where a drawing and this text differ, this text wins; the known
differences are listed under [Where the drawings differ](#where-the-drawings-differ).

**Terms**:

- *Phone width*: narrower than 768 CSS pixels, as in spec 033. Everything here applies at phone
  width, in the browser and in the installed app. Wider screens do not change.
- *Tab bar*: the row of five destinations at the bottom of the screen.
- *Main screen*: the first screen of a tab. *Inner screen*: one opened from it, such as one alert.
- *Told*: the person received this alert in their bell, as [spec 022](../022-alert-bell/spec.md)
  defines it.
- *For you*: alerts the person was told about, and alerts assigned to them.
- *May acknowledge*: today, people who may manage devices. When
  [spec 053](../053-alert-escalation/spec.md) lands, also anyone told about that alert.

## Decisions

Approved by the owner on 2027-01-01.

- **D1. Who gets the new layout?** **Everyone at phone width**, in the browser and in the
  installed app. Two phone layouts would have to be built and tested twice.
- **D2. What happens to the bell on phones?** It becomes **For you**, the first view of Alerts.
  One place for alerts replaces two. The bell stays on wider screens.
- **D3. Which reading does a device show in the list?** **The reading its active alert is
  about, otherwise the first reading of its profile.** Nobody has to set anything up. Letting
  a profile's author choose the main reading can come later.
- **D4. Is the store app part of this spec?** **No, it gets its own.** It needs developer
  accounts, store review, native push and a decision about customers' own brands, and none of
  that should hold up better screens.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Move around with one thumb (Priority: P1)

An operator opens the app on a phone. Home, Alerts, Devices, Dashboards and Assistant are always
at the bottom. They look at a device, switch to Alerts, and come back to the same device where
they left it. Everything else is one tap away in the menu, behind the organization's name.

**Why this priority**: every other story sits inside this frame.

**Independent Test**: at phone width, reach every destination of today's side menu, move between
tabs and back, and open a link from an alert email.

**Acceptance Scenarios**:

1. **Given** a main screen at phone width, **When** it opens, **Then** the tab bar shows the
   destinations this person may use, the current one is marked, and there is no side menu button.
2. **Given** a device opened from Devices, **When** the person goes to Alerts and returns to
   Devices, **Then** the same device is there, scrolled where it was.
3. **Given** they are already on the Devices tab inside a device, **When** they tap Devices,
   **Then** the device list opens.
4. **Given** the menu, **When** it opens, **Then** it offers every destination today's side menu
   gives this person that is not a tab, and the organization switcher.
5. **Given** a link from an email or a push, **When** it opens an alert, **Then** the alert shows,
   and back leads to Alerts.
6. **Given** the assistant is off or this person cannot view dashboards, **When** the tab bar
   shows, **Then** that tab is absent and the rest share the width.
7. **Given** unsaved changes on a screen, **When** the person taps another tab, **Then** they are
   warned as they are today.

---

### User Story 2 - See what needs me and deal with it (Priority: P1)

Cold room 2 gets too warm and the operator is told. Home says one thing needs them, with the
value, the limit and the last two hours drawn. They acknowledge it there. Later they open Alerts:
**For you** lists what still waits, each row saying why, and one tap acknowledges a row.

**Why this priority**: alerts are the reason people open the platform on a phone.

**Independent Test**: trigger an alert that tells a person, then acknowledge it from Home, from
the list and from the alert, as three separate runs.

**Acceptance Scenarios**:

1. **Given** alerts for this person that are active and not acknowledged, **When** Home opens,
   **Then** it says how many, shows the most severe, newest first, in full, and lists the others.
2. **Given** none for this person but some in the organization, **When** Home opens, **Then** it
   says nothing waits for them and how many alerts the organization has.
3. **Given** no active alerts at all and devices that report, **When** Home opens, **Then** it
   says so plainly and shows no empty boxes.
4. **Given** the featured alert watches one reading against one limit, **When** it shows, **Then**
   it has the newest value with its age, the limit and a small chart. Otherwise it says in words
   what happened and draws nothing.
5. **Given** a row in Alerts, **When** a person who may acknowledge taps its check, **Then** that
   alert is acknowledged, moves under the acknowledged ones, and the count on the tab drops.
6. **Given** a person who may not acknowledge, **When** the list shows, **Then** rows have no check.
7. **Given** acknowledging fails, **When** the answer arrives, **Then** the row returns to where it
   was and says why. It never stays shown as acknowledged.
8. **Given** the person has nothing in **For you**, **When** they open Alerts, **Then** it starts on
   **All active**.

---

### User Story 3 - Understand one alert (Priority: P1)

From a push, the operator opens the alert. What happened comes first: the value, the chart across
the limit, one sentence. Then the device, who has it, and the activity. **Acknowledge alert** and
**Ask why** stay at the bottom.

**Why this priority**: it is where a push lands.

**Independent Test**: open an automation alert, an offline alert and a cleared alert at phone width
and compare each with the same alert on a computer: nothing is missing.

**Acceptance Scenarios**:

1. **Given** an alert, **When** it opens, **Then** what happened fits the first screen with its
   state, severity and how long it has been active.
2. **Given** everything today's alert page offers, **When** the person looks for it, **Then** it is
   there: assignee, automation, place, dashboards, repeats and **Acknowledge all cleared**, offline
   details, affected devices, activity, comments, and deliveries with **Retry**.
3. **Given** an alert already acknowledged, **When** it opens, **Then** the bottom bar says who
   acknowledged it, and **Ask why** remains.
4. **Given** **Ask why**, **When** it is tapped, **Then** the assistant opens with this alert named
   and the question written but not sent, because answering costs money.
5. **Given** the assistant is not available to this person, **Then** **Ask why** is absent.

---

### User Story 4 - Find a device and see how it is doing (Priority: P2)

The operator opens Devices and sees nine or so, each with its state, place, latest reading and how
old that is. They type three letters, open the device and see its readings with trends first.

**Why this priority**: it is the second most common job, and it needs a new figure in the list.

**Independent Test**: in an organization with 300 devices, find one by name and by place, and
compare each row's figure with the device's own page.

**Acceptance Scenarios**:

1. **Given** a device with readings, **When** the list shows, **Then** its row has state, name,
   place, one reading with its unit, and the reading's age.
2. **Given** a reading older than its profile expects it to be, **When** the row shows,
   **Then** the value is quiet and its age stands out. An offline device says **Offline** and since
   when, in place of a value.
3. **Given** a device that never reported, **Then** the row says so and shows no zero or dash that
   could be read as a value.
4. **Given** a device with an active alert on a reading, **Then** the row shows that reading in the
   alert's color.
5. **Given** a device page, **When** it opens, **Then** the most important reading leads with a
   chart, the others follow as tiles, and an active alert is one tap away.
6. **Given** more readings than fit, **Then** the page says how many more there are and opens them.

---

### User Story 5 - Change something on a device (Priority: P2)

On the device's first screen, under the readings, the operator lowers the target temperature by
one step and taps **Set**. The tile says it is being set, then shows what the device reports.

**Why this priority**: seeing the effect next to the cause is the point of controls on a phone, but
fewer people may send commands.

**Independent Test**: with a simulated device, change a switch, a number and a choice from the
Overview, and cut the connection during one of them.

**Acceptance Scenarios**:

1. **Given** a device with values this person may set, **When** its Overview opens, **Then** the
   controls are under the readings. Without any, no Controls heading shows.
2. **Given** any control, **When** it is used, **Then** it sends, waits, fails and reports exactly
   as the same control does on a computer today.
3. **Given** a person who may not send commands, **Then** they see the values and nothing to touch.
4. **Given** a command whose outcome is uncertain, **Then** the tile says so and nothing is sent again.
5. **Given** a link to the old Control tab, **When** it opens at phone width, **Then** it lands on
   the controls.

---

### User Story 6 - Check a dashboard (Priority: P2)

The Dashboards tab opens the list, starred ones first. In a dashboard, small figures and gauges
stand two to a row and charts take the full width.

**Why this priority**: today's phone dashboards work; this makes them quicker to read.

**Independent Test**: open a dashboard with every panel type at 320, 360 and 390 pixels.

**Acceptance Scenarios**:

1. **Given** no dashboard was opened in this visit, **When** the Dashboards tab is tapped, **Then**
   the list opens. Afterwards the tab returns to where the person was, as every tab does.
2. **Given** a dashboard with four gauges and a chart, **When** it opens, **Then** the gauges stand
   two by two and the chart is full width, in the order they read on a computer.
3. **Given** a panel that cannot be read at half width, **Then** it takes the full width.
4. **Given** the time range, **When** it is opened, **Then** every time control of today is there.

---

### User Story 7 - Ask the assistant (Priority: P3)

The Assistant tab opens the person's conversation, or the welcome with suggestions when there is
none. Answers show charts that fit, and the message box stays above the tab bar or the keyboard.

**Why this priority**: the assistant already works on phones; this gives it a place.

**Independent Test**: ask about a device from its page, follow a link in the answer, and return to
the conversation.

**Acceptance Scenarios**:

1. **Given** a conversation, **When** the person leaves the tab and returns, **Then** it is there,
   including an answer that finished meanwhile.
2. **Given** an answer being written, **When** the keyboard is open, **Then** the message box stays
   visible and the tab bar gives up its place.
3. **Given** the assistant opened from a device or an alert, **Then** it knows which one, as today.

### Edge Cases

- **Very long names.** Devices, places and alerts wrap to two lines, then are cut; the full name is
  on the inner screen. Values and units are never cut.
- **Large text.** With the phone's text at 200%, tab names stay readable and no control disappears.
- **Landscape phones.** Under 768 pixels wide the same layout applies; on a low screen the tab bar
  must not cover content or a page's own bottom bar.
- **Hundreds of alerts.** Home shows at most five; the tab count stops at 99+.
- **One cause, many alerts.** A gateway going offline is one alert that says how many devices went
  quiet with it, as today. This feature groups nothing new.
- **An alert clears while it is open or listed.** It says so within the next refresh. An alert being
  acknowledged at that moment still records the acknowledgement.
- **Someone else acknowledges first.** The row shows who did.
- **Two organizations.** Counts and **For you** are about the organization on screen. Switching
  organization keeps the section, as today, and forgets the tabs' places.
- **Offline.** The offline screen and indicator of spec 033 stay. Nothing is acknowledged, set or
  sent later.
- **A muted offline alert** stays out of Home, **For you** and the counts, as it stays out of today's
  list.
- **Branded portal addresses** keep their own name, icon and color, including the tab bar's.
- **A page that is only laid out for a computer** opens from the menu as it does today, with the tab
  bar and a way back.

## Requirements *(mandatory)*

### Functional Requirements

**The frame**

- **FR-001**: At phone width, main screens and inner screens MUST show a tab bar with Home, Alerts,
  Devices, Dashboards and Assistant, in that order, with a name under each icon. It MUST be absent
  from sign-in, full-screen views (a wall display, a report being presented) and where the page has
  its own bottom bar.
- **FR-002**: A tab MUST show only when the person may use its destination, by the rules the side
  menu uses today. When fewer than two would show, the tab bar MUST be absent and the menu used.
- **FR-003**: Each tab MUST remember its screen and scroll position for the visit. Tapping the
  current tab MUST return to its main screen, and on the main screen scroll to the top.
- **FR-004**: The side menu MUST NOT show at phone width. Its destinations that are not tabs, the
  organization switcher, search, personal settings, help and sign-out MUST be in a **Menu** opened
  from Home and from every main screen. None of today's entries may be lost.
- **FR-005**: Every address MUST keep working and keep its meaning on every width. Links in emails,
  pushes, reports and bookmarks MUST NOT change.
- **FR-006**: Back MUST lead to the previous screen, and to the tab's main screen when the app was
  opened by a link. The phone's own back gesture MUST do the same.
- **FR-007**: A main screen's header MUST take one row. Actions that do not fit MUST be behind one
  named **More actions** control.

**Home**

- **FR-008**: Home MUST say first how many active, unacknowledged alerts are **For you**, and show
  the first of them in full and at most four more. The order MUST be severity, then newest.
- **FR-009**: When none are **For you**, Home MUST say so and give the organization's number of
  active alerts with a way to see them.
- **FR-010**: The first alert MUST show the newest value, its age, the limit and a chart when the
  alert watches one reading against one limit, by the rules of the alert page. Otherwise it MUST say
  what happened in words. The value MUST be labelled as the newest reading, not the value that
  raised the alert.
- **FR-011**: Home MUST keep everything it has today: devices, automations, new data sources, silent
  devices, uncertain commands, failed automations, and recent or starred dashboards, below the alerts.

**Alerts**

- **FR-012**: Alerts MUST have three views: **For you**, **All active** and **Cleared**. It MUST open
  on **For you** when that has an active alert, otherwise on **All active**. An address that names a
  view or a filter MUST win: with a filter and no view it means **All active**, as it does today.
- **FR-013**: The platform MUST answer which alerts are **For you** for the signed-in person only. It
  MUST leave out alerts the person can no longer view.
- **FR-014**: Active views MUST separate what is not acknowledged from what is, each with its number.
  A section MUST load more on request, and never stop short without saying so.
- **FR-015**: A row MUST say what the alert is, why in one line, where, and for how long. For one
  reading against one limit, "why" is the newest value and the limit; for an offline alert, when it
  was last heard; otherwise the kind.
- **FR-016**: A row MUST offer acknowledging in one tap to a person who may acknowledge that alert,
  and only to them. Repeats that share a row MUST be acknowledged together, and the row MUST say how
  many.
- **FR-017**: The Alerts tab MUST show the number of active, unacknowledged alerts **For you**.
- **FR-018**: The bell MUST NOT show at phone width. Opening an alert MUST mark its notifications as
  read, as today. The sound switch and **Mark all read** MUST move to Alerts' **More actions**, and
  what the person was told in the last 90 days, including clears, MUST stay reachable there.
- **FR-019**: Search, every filter of today, sort, selecting several, the event log, muted alerts and
  notification settings MUST stay reachable from Alerts. Choosing columns MUST be absent, since the
  list has none.

**One alert**

- **FR-020**: An alert MUST show what happened before any other fact, and MUST keep every fact and
  action today's alert page has.
- **FR-021**: The bottom bar MUST offer **Acknowledge alert** to a person who may, and **Ask why** when
  the assistant is available. After acknowledging it MUST say who did.
- **FR-022**: **Ask why** MUST open the assistant over the alert, with the alert attached and a question
  ready to send. It MUST NOT send it. Closing it MUST return to the alert.

**Devices**

- **FR-023**: A device row MUST show state, name, place, one reading with its unit, and its age. At
  390 × 844 at least eight devices with one-line names MUST be visible.
- **FR-024**: The reading MUST be the one the device's most severe active alert watches; otherwise the
  first reading in the applied profile's order. It MUST be shown as the
  device page shows it: the same unit, decimals and words.
- **FR-025**: A reading that is stale, uncertain, or missing MUST be shown as such, by the rules of the
  device page. An offline device MUST show that it is offline and since when.
- **FR-026**: The list MUST NOT be slower to open with readings than without by an amount a person
  notices (SC-006), also for an organization with 5,000 devices.
- **FR-027**: Search by name and code, every filter and view of today, sort, selecting several
  with their actions, the row's actions, **Add device** and new data sources MUST stay reachable.
  A device's code MUST be on its page, with copy.

**One device**

- **FR-028**: The Overview MUST lead with the reading FR-024 chooses, with its chart and limits, then
  the other readings as tiles with their trend where one is drawn today, then the controls, then
  activity and the facts today's Overview has. It MUST say when it does not show every reading.
- **FR-029**: Controls MUST behave as the platform's controls do everywhere else: what sends at once,
  what waits for **Set**, one command at a time, and no value shown that the device has not reported.
- **FR-030**: At phone width the Control tab MUST be absent. What else it holds today (sending a command,
  command history and overrides) MUST be reachable from the controls.
- **FR-031**: Data, Configuration and Connectivity MUST stay as tabs, and **Add to dashboard** and the
  device's other actions MUST stay reachable.

**Dashboards**

- **FR-032**: The main screen of Dashboards MUST be the list, with starred dashboards first and today's views,
  folders, search and filters reachable.
- **FR-033**: A dashboard MUST place panels that stay readable at half width two to a row and give the
  others the full width, in reading order. An odd one left over MUST take the full width. The saved
  layout MUST NOT change.
- **FR-034**: Every time control, star, share and full-screen MUST stay reachable. Editing stays on
  larger screens, and the page says so, as today.

**Assistant**

- **FR-035**: The Assistant tab MUST open the last conversation of this visit, otherwise the welcome.
  Conversation history and a new conversation MUST be one tap away.
- **FR-036**: The message box MUST stay visible above the keyboard, and the tab bar MUST make way for it.

**Across all screens**

- **FR-037**: Permissions, organization separation, plan limits and feature switches MUST be exactly
  those of the portal. Hiding something on a phone MUST never be the only protection.
- **FR-038**: The screens MUST work in every look and palette the portal offers, in light and dark, and
  under a customer's brand.
- **FR-039**: Spec 033's phone rules MUST hold on every screen named here: no sideways scrolling from 320
  pixels, targets of at least 44 by 44 pixels, and text at 200%.
- **FR-040**: Every state MUST be drawn: loading, nothing yet, nothing found, not allowed, failed and
  offline. A failed part MUST NOT take down the rest of a screen.
- **FR-041**: Screen readers MUST be told the current tab, the number on Alerts, and the result of
  acknowledging or setting something. Color MUST NOT be the only sign of a state.
- **FR-042**: Layouts at 768 pixels and wider MUST NOT change.
- **FR-043**: The help guides for alerts, devices and the phone app, and the feature docs, MUST describe
  the phone layout, and the assistant MUST answer from them.
- **FR-044**: Where product analytics is on, it MUST record the events it has today from these screens
  with the same meaning. This feature adds no new event.
- **FR-045**: In the installed app, pulling a page down from its top MUST ask again for what it shows,
  and say so when a part could not be refreshed. It MUST NOT lose unsaved words, and MUST NOT be the
  only way to get new data. *(Asked for by the owner, 2027-01-01.)*

### Where the drawings differ

- The drawing calls an automation's alert **Critical**. Today automation alerts are always a
  **warning**, and only offline alerts carry another severity. Screens show the severity an alert
  has; giving automations a severity is not part of this.
- The titles in the drawings ("Cold room 2 is too warm") are written by hand. Real titles are the
  automation's name or the offline kind, with the device beside it.
- The drawing's device tab **Setup** is today's **Configuration** and keeps that name.
- One device is drawn without the tab bar. It keeps it, since the page has no bottom bar of its own
  (FR-001); one alert has one, and does not.
- The device list is drawn with the views **Attention** and **Setup**. It keeps today's: All, Online,
  Offline and Needs setup. Devices with an active alert are found under Alerts.
- The Dashboards tab is drawn on one dashboard; its main screen is the list (FR-032).
- The menu is drawn with **Places** and **New data sources**. It uses today's names, Hierarchy and
  Discovery.
- Alerts are drawn without the organization's name; the menu is reachable there too (FR-004).
- Not drawn yet: search, filters, **More actions**, the event log, the dashboard list, a device's other
  tabs, the assistant's welcome, and the states of FR-040. They are drawn and approved before the
  pull request that builds them.

### Key Entities

- **For you**: not stored. It is read from the alerts a person was told about and those assigned to
  them, in one organization, now.
- **Main reading of a device**: not stored as a choice. It is which reading, its newest value, unit, age
  and quality, and the alert that made it the main one, if any.
- **Tab state**: each tab's last screen and scroll position, for one visit in one browser. It holds
  addresses only, no readings or alerts, and is cleared on sign-out and on switching organization.

## Success Criteria *(mandatory)*

### Measurable Outcomes

On a 390 × 844 screen unless said otherwise:

- **SC-001**: From opening the app, already signed in, a person acknowledges the alert they were told
  about in **one tap** on Home, and in **two** through Alerts.
- **SC-002**: The first alert in Alerts starts within the top **quarter** of the screen, against about
  half today.
- **SC-003**: At least **eight** devices are visible in Devices without scrolling, against four today,
  each with a reading or the reason there is none.
- **SC-004**: Any tab is **one tap** from any main or inner screen without its own bottom bar, and every
  entry of today's side menu is at most **three**.
- **SC-005**: An automated check finds **every** destination and action of today's phone layout in the
  new one, except choosing columns.
- **SC-006**: Devices opens with its readings in under **2 seconds** on a mid-range phone on a 4G
  connection for an organization of 5,000 devices, and at most **0.3 seconds** slower than without them.
- **SC-007**: In **no** test does a screen show an alert as acknowledged, or a value as set, that the
  platform has not confirmed.
- **SC-008**: Every screen passes the automated accessibility check in light and dark with no serious
  finding, and fits at 320, 360 and 390 pixels and with text at 200%.
- **SC-009**: The existing tests at 768 pixels and wider pass **unchanged**.
- **SC-010**: Five people who use the platform on a phone each find a device, explain why an alert was
  raised and acknowledge it, without help. At least four manage all three.

## Assumptions

- The Forge look and its rules for phones apply; no new look is introduced.
- Home's alerts refresh as often as the bell does today. Faster delivery is a separate roadmap item.
- People who were told about an alert but may not acknowledge it see it without the button until spec
  053's first part lands. Either can be built first.
- Offline alerts tell nobody until [spec 018](../018-device-offline-alerts/spec.md)'s next part lands,
  so until then they appear in **For you** only when assigned.
- Alerts from thresholds ([spec 048](../048-parameter-thresholds/spec.md)) appear like any other alert
  once they exist.
- The order of readings in a profile already puts the useful ones early often enough. If the pilot shows
  otherwise, choosing a main reading becomes its own small change.
- Alerts older than 90 days that a person was told about leave **For you** unless they are assigned,
  because the record of who was told is kept that long.
- Real phones are part of the check: an iPhone and an Android phone on the pilot, together with the
  phone checks spec 033 still has open.

### Out of scope

- **The store app**: the Capacitor shell, native push, face and fingerprint unlock, scanning codes,
  Bluetooth setup, alerts through Do Not Disturb, and store listings for customers' brands. Its own
  spec follows, with a change to [ADR-047](../../docs/adr/ADR-047-progressive-web-app-before-native-apps.md).
- Tablets and landscape phones 768 pixels and wider.
- Setting up devices, adapters, profiles, automations and dashboards on a phone. They stay as they are.
- The admin app.
- Using the app without a connection.
- A number on the app's own icon, gestures such as swiping a row, and notification buttons.
- A severity for automations, and choosing a device's main reading.
