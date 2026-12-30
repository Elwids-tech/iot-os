# Feature Specification: Product Analytics

**Feature Branch**: `spec/055-product-analytics`

**Created**: 2026-12-30

**Status**: Draft

**Input**: Owner request, 2026-12-30: monitor how people use the portal, so that future
improvements rest on what they do. The owner chose PostHog, asked for a plan by module, and
asked to start with dashboards and alerts and add the other modules one by one.

## Context

The platform cannot say how people use it. It knows what they finished: the
[activity log](../../docs/features/activity-log.md) records a dashboard created or shared,
an alert acknowledged or assigned, an automation muted. It does not know who looked, who
tried and gave up, or how somebody arrived.

This feature records that missing part in **PostHog**, a product analytics service, for two
modules: **dashboards** and **alerts**. It also builds what every later module needs: the
switches, the privacy rules and a fixed list of what may be recorded.

### What is true today, and matters here

- Platform features are switched in the admin app by super administrators
  ([spec 049](../049-admin-feature-switches/spec.md)). This is one more of them.
- One person can belong to several organizations.
- A super administrator can act as somebody else, to see the portal as they do.
- Some billing accounts show the portal under their own brand and address
  ([branding](../../docs/features/branding.md)). Their people may not know whose platform it is.
- The same software runs as several deployments, some of them on a customer's own server.
- Dashboards can be left open on a wall screen for days (*kiosk*).
- Alert links in email and in push notifications open the same address as any other link,
  so today nobody can tell how a person arrived.
- The repository holds no privacy notice for the platform.

### Words used here

- *Activity*: one recorded event, such as "opened a dashboard".
- *Included*: activity is recorded for this organization or person.
- *Own brand*: the organization's billing account has at some time set up its own brand or
  address for the portal, even if neither is in use now.

## Clarifications

### Session 2026-12-30

The plan put four recommendations to the owner, who then asked for the spec.

- Q: Which organizations are included at first? → A: All, with a notice and a switch to turn
  it off. Those of an account with its own brand start off, until they turn it on.
- Q: Are identifiers sent as they are, or scrambled? → A: As they are: the user's number and
  the organization's identifier. They mean nothing outside the platform's database.
- Q: May anything be stored in the person's browser for this? → A: No.
- Q: Which module comes third? → A: Onboarding and devices, in a spec of its own.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Turn product analytics on for a deployment (Priority: P1)

A super administrator opens **Platform features**, enters the PostHog project's key and
region, and turns product analytics on. Until somebody does, the portal has no contact with
PostHog.

**Why this priority**: Nothing can be recorded without it, and a deployment on a customer's
own server must never send anything unasked.

**Independent Test**: On an upgraded deployment, confirm that it is off. Try to turn it on
without a key, and see why not. Save what it needs, turn it on, and find the change in the
activity log.

**Acceptance Scenarios**:

1. **Given** a new or upgraded deployment, **When** nobody has turned analytics on, **Then**
   nothing is sent to PostHog.
2. **Given** no project key or no privacy notice's address is saved, **When** a super
   administrator views the switch, **Then** it cannot be turned on and says what is needed.
3. **Given** a key is saved, **When** it is turned on, **Then** a confirmation says what is
   recorded, where it is sent, and which organizations are included at first.
4. **Given** it is on, **When** it is turned off, **Then** pages loaded afterwards send
   nothing. Each organization's and person's own choice is kept.
5. **Given** any change, **When** somebody opens the activity log, **Then** it shows who
   changed what, and when.

---

### User Story 2 - Decide whether we are included (Priority: P1)

People are told that their use of the portal is recorded, what is and is not recorded, and
how to stop it. An organization administrator can turn it off for the whole organization. Any
person can turn it off for themselves.

**Why this priority**: Recording what customers do without telling them would cost more trust
than the insight is worth. It ships before any activity is recorded.

**Independent Test**: Sign in to an included organization and see the notice. Turn it off as a
person, use dashboards, and confirm that nothing is recorded. Repeat as an organization.

**Acceptance Scenarios**:

1. **Given** analytics is on and an included organization, **When** a person first opens the
   portal, **Then** a short notice says what is recorded and why, and links to the privacy
   notice and to their own switch. Nothing is recorded for them before it has been shown.
2. **Given** the notice was shown, **When** they come back, on any device, **Then** it is not
   shown again.
3. **Given** a person turns it off for themselves, **Then** nothing they do is recorded, in
   any organization.
4. **Given** an administrator turns it off for the organization, **Then** nothing anybody
   does there is recorded, whatever each person chose.
5. **Given** a person in two organizations, one included and one not, **When** they work in
   both, **Then** only what they do in the included one is recorded.
6. **Given** an organization with its own brand that has never chosen, **Then** nothing is
   recorded there and no notice is shown. Its administrators can turn it on.
7. **Given** an account sets up its own brand later, **Then** its organizations that never
   chose stop being recorded. **Given** it stops using the brand, **Then** recording does not
   start by itself.
8. **Given** a super administrator is acting as a person, **Then** nothing is recorded.
9. **Given** the deployment's switch is off, **Then** neither the organization's nor the
   person's switch is shown.

---

### User Story 3 - See how dashboards are built and used (Priority: P2)

The product owner opens PostHog and sees where people stop on the way from "New dashboard" to
a saved one, which panel editors they back out of, and whether they return.

**Why this priority**: Dashboards are what people use most and where most design work goes. It
is the first module that gives an answer.

**Independent Test**: Create a dashboard, add one panel, cancel another and save. All of it
appears in PostHog, in order, with the right panel types.

**Questions it must answer**:

1. What share of people who start a dashboard save one with a panel, and where do the others
   stop?
2. Which panel types are opened and then cancelled most?
3. Which ways of creating a dashboard are used?
4. Do people return each week, and is it to look or to edit?

**What is recorded**:

| Activity | With it |
| --- | --- |
| Opened a dashboard | Where from (library, home, a place, a link on a panel, other), ordinary or wall screen, number of panels, whether they may edit it |
| Started creating one | How: blank, template, device profile, import, copy, from a device |
| Created one | How, and number of panels |
| Started editing | By hand, or by taking the assistant's draft |
| Opened a panel's editor | Panel type, new or existing |
| Closed a panel's editor | Panel type, new or existing, applied or cancelled |
| Could not save | The kind of reason, and the panel type when a panel was the reason |
| Saved | Panels added, panels removed, number of panels |
| Threw the draft away | Panels added |
| Changed who can see it | The kind of access |
| Changed the period, comparison or refresh | Which of them |

**Acceptance Scenarios**:

1. **Given** a person opens a dashboard that refreshes itself, **When** it stays open for an
   hour, **Then** it counts as opened once.
2. **Given** a wall screen, **Then** its opening is marked as one, and it is left out of the
   answer about people returning.
3. **Given** a person applies a panel, **Then** it is recorded as applied and never also as
   cancelled.
4. **Given** a save is refused because somebody else changed the dashboard, **Then** the
   reason recorded is "changed elsewhere", not the message the person saw.
5. **Given** the assistant adds panels and the person saves them, **Then** the record shows
   that editing began with the assistant.

---

### User Story 4 - See how people reach and handle alerts (Priority: P3)

The product owner sees whether people reach alerts from the bell, email or push, what they do
next, and whether alerts look like noise.

**Why this priority**: As important as dashboards, but it also needs a change to the links in
email and push. It should ship before the first release of
[alert escalation](../053-alert-escalation/spec.md), to give a "before" to compare with.

**Independent Test**: Open one alert from an email, one from a push notification and one from
the bell, and acknowledge one of them. PostHog shows three openings with the right origins
and one acknowledgement.

**Questions it must answer**:

1. How do people reach an alert?
2. What do they do after opening one: acknowledge, assign, comment, or leave?
3. Are alerts handled one at a time or cleared in bulk?
4. Do people mute an automation soon after opening its alert?

**What is recorded**:

| Activity | With it |
| --- | --- |
| Looked at the list of alerts | Grouped or individual, and which filters are in use, never their values |
| Opened the bell | How many unread, as a range |
| Opened an alert | How they arrived (bell, email, push, list, dashboard, other), kind, active or cleared, acknowledged or not, its age as a range |
| Acknowledged | Where (detail, list, earlier occurrences, dashboard), and how many |
| Assigned | To themselves, somebody else or nobody |
| Commented | Nothing beyond which alert |
| Retried a delivery | Email or push |
| Muted or unmuted an automation's alert | For how long |
| Saved who an automation tells | How many people |
| Saved their own notification preferences | Whether email and push are on |

**Acceptance Scenarios**:

1. **Given** an alert email, **When** the person follows its link and signs in if asked,
   **Then** the opening is recorded as from email, and the page's address no longer shows it.
2. **Given** a person copies that address to a colleague, **When** the colleague opens it,
   **Then** it is not recorded as from email.
3. **Given** a list that refreshes itself, **Then** looking at it counts once for each visit.
4. **Given** twelve alerts are acknowledged together, **Then** one activity records twelve.
5. **Given** a link in an email sent before this feature, **Then** it still opens the alert,
   and the origin is recorded as "other".

### Edge Cases

- **PostHog, or the platform's own way of taking activity in, is unreachable**: nothing the
  person sees changes. What could not be sent is lost.
- **Offline**: activity is dropped, not kept for later.
- **A switch changes while pages are open**: the page where it was changed follows at once,
  others when they are next loaded.
- **A person leaves an organization**: nothing more is recorded for them there. What was
  recorded stays until its time ends.
- **A page that belongs to no organization** (account security, billing): not recorded.
- **Different people on one shared computer**: each is recorded as themselves, and signing
  out leaves nothing behind.
- **An activity or detail that is not on the list**: it is not sent, even if the software
  tries to.
- **A mail scanner opens an alert's link**: it is not signed in, so nothing is recorded.
- **The free allowance is used up**: recording may stop. The portal is unaffected.

## Requirements *(mandatory)*

### Functional Requirements

**Switches**

- **FR-001**: Product analytics MUST be a platform feature that super administrators turn on
  and off with the others, off unless turned on, on new and upgraded deployments alike.
- **FR-002**: It MUST NOT be possible to turn it on without a project key, a region and the
  address of a privacy notice. The key is not a secret. The region starts as EU.
- **FR-003**: Organization administrators MUST be able to include or exclude their
  organization, and every person themselves.
- **FR-004**: Activity MUST be recorded only when the deployment, the organization and the
  person all allow it. The platform decides this; the page only follows it.
- **FR-005**: An organization that never chose MUST count as included, unless its account has
  its own brand. No longer using the brand MUST NOT start recording by itself.
- **FR-006**: Changes to the deployment's and the organization's switches MUST be written to
  the activity log. A person's own choice MUST NOT be shown to anybody else.
- **FR-007**: No AI assistant or agent MUST be able to change any of these switches.

**Notice**

- **FR-008**: Before anything is recorded for a person, they MUST have been shown a notice of
  what is recorded, why, where it is sent, and how to stop it. It is shown once per person.
- **FR-009**: The notice MUST NOT block work or need an answer.
- **FR-010**: Each switch MUST say in plain words what is and is not recorded.

**What may be recorded**

- **FR-011**: Only activity on a published list MUST be recorded, with only the details
  listed for it. Automatic recording of clicks, pages, screens or typing MUST be off.
- **FR-012**: Activity MUST NOT contain names of people, organizations, devices, dashboards,
  places, automations or alerts; email addresses; readings; search text; comments; page
  addresses; or anything a person typed.
- **FR-013**: Activity MUST identify only by the user's number and by the identifiers of the
  organization, the dashboard, the alert and the automation. Other details MUST be counts,
  ranges or words from a fixed list.
- **FR-014**: Every activity MUST carry the organization, the module, whether the person may
  manage that module, phone or desktop, whether the portal is installed as an app, and the
  portal's version.
- **FR-015**: Nothing MUST be stored in the person's browser for this feature.
- **FR-016**: The person's network address MUST NOT be kept with their activity.
- **FR-017**: Nothing MUST be recorded for super administrators, including while one acts as
  somebody else.

**Dashboards and alerts**

- **FR-018**: The activities listed under User Story 3 MUST be recorded for dashboards.
- **FR-019**: The activities listed under User Story 4 MUST be recorded for alerts.
- **FR-020**: Opening MUST count once for each visit, never for each refresh.
- **FR-021**: Something finished MUST be recorded only once the platform has accepted it.
- **FR-022**: Alert links in email and push MUST say which of the two they came from. Links
  already sent MUST keep working, and the mark MUST leave the page's address once read.

**Safety and upkeep**

- **FR-023**: A failure of analytics MUST NOT show an error, delay a page or stop an action.
- **FR-024**: An operator MUST be able to delete what was recorded about one person, by a
  written procedure, within 30 days of being asked.
- **FR-025**: The published list MUST be part of the feature's documentation. Adding a module
  or an activity MUST change the list in the same change.

### Key Entities

- **Activity**: what happened, when, who (a number), in which organization, and its few
  listed details. Kept by PostHog, not by the platform.
- **List of activities**: every activity that may be recorded and its details, by module.
- **Deployment setting**: on or off, project key, region, address of the privacy notice.
- **Organization's choice**: included, excluded or never chosen.
- **Person's choice**: included or excluded, and whether the notice was shown.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: With the deployment, the organization or the person switched off, the portal
  sends nothing to PostHog.
- **SC-002**: For every activity on the list, an automated check finds no name, email address,
  reading, page address or typed text in what is sent.
- **SC-003**: After four weeks of use, the product owner can answer all eight questions in User
  Stories 3 and 4 from saved charts, without asking anybody to query a database.
- **SC-004**: Finished work recorded for people who are included matches the platform's own
  records to within 10%. A larger gap means the charts are not trusted until it is explained.
- **SC-005**: With PostHog blocked, every dashboard and alert task still works, and no page
  becomes usable later than with analytics off.
- **SC-006**: A person can find the switch and turn it off in under 30 seconds.
- **SC-007**: Within eight weeks of use, at least one change to dashboards or alerts is
  decided because of what was learned. If none is, no further module is built.

## Out of Scope

- Later modules: onboarding and devices, automations, assistant, data sources, reports,
  members, settings and billing. Each gets a spec of its own, starting from a question.
- Recordings of people's screens, surveys and PostHog's feature flags. Recordings would show
  customers' data and need a separate decision.
- PostHog's paid reports by organization. Activity can already be filtered by organization.
- The admin app, the public website and developer docs, and applications built on the platform.
- Showing any of this to customers.
- Figures the platform can already work out, such as how long an alert waits for an
  acknowledgement.

## Assumptions

- **EU hosting.** The owner opens the PostHog project in the EU region, which cannot be
  changed afterwards, signs its data processing agreement, and switches off keeping network
  addresses there.
- **A privacy notice is published first.** It names PostHog, what is recorded and how long it
  is kept. None exists in this repository, and analytics is not turned on for customers until
  one does.
- **Legal review.** Storing nothing in the browser weakens the case for a consent banner. A
  lawyer confirms this for Europe before it is turned on there. If consent proves to be
  needed, the notice becomes a question and nothing is recorded without a yes.
- **It fits the free allowance**: 1 million activities a month, kept for one year. 500 people
  making 30 a day over 20 working days make 300,000.
- **Small numbers.** With few people, a chart shows counts to talk about, not percentages to
  trust. Watching people work and talking to them remain necessary.
- **Some activity is lost.** Pages close and networks fail. Where PostHog and the platform's records disagree, the
  platform is right.
- **A deleted organization.** What its people did there keeps an identifier that no longer
  leads anywhere, until its year ends. People can still be deleted one by one (FR-024).
- **A decision of its own.** The page gives activity to the platform, which checks it and
  passes it on. The browser never contacts PostHog
  ([ADR-085](../../docs/adr/ADR-085-product-analytics-through-the-api.md)).

## Dependencies

- [Spec 049](../049-admin-feature-switches/spec.md), platform features: built.
- [Spec 053](../053-alert-escalation/spec.md), alert escalation: in progress. It adds
  channels, which become new origins on the list. Its link changes and this feature's touch
  the same messages.
