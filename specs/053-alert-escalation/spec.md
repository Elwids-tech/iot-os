# Feature Specification: Alert Escalation

**Feature Branch**: `spec/053-alert-escalation`

**Created**: 2026-12-26

**Status**: Draft

**Input**: Owner request, 2026-12-26, choosing alert escalation from a list of features to
build next. It was described there as: "Alerts reach people only by the bell, email and
push, and nothing happens if nobody responds", with the example "not acknowledged in 10
minutes, text the next person".

## Context

When an automation raises an alert, everyone it names is told once, at the same moment, by
the bell, email and push ([alerts](../../docs/features/alerts.md)). After that the platform
does nothing. If those people are asleep, on leave or out of signal, the alert waits in a
list until somebody happens to look. For a cold room, that is the stock.

People work around it by naming everybody on every automation. Then a small problem wakes
the whole team, each person assumes another has it, and they start turning notifications
off.

What is missing is a second question after "who should know?": **who should know if nobody
answers?** The platform already records the answer it needs, because **acknowledging** an
alert means "I have seen this and I am dealing with it". Today that changes nothing about
who is told.

This feature adds an *escalation policy*: a short, ordered list of who to tell next and how
long to wait first. It stops when somebody acknowledges the alert or the problem goes away.

### What is true today, and matters here

- Automation alerts tell up to 20 recipients. Each person's own preferences decide whether
  email and push reach them; the bell always does.
- [Spec 048](../048-parameter-thresholds/spec.md) gives threshold alerts recipients of
  their own. That part is not built yet.
- Offline alerts tell nobody yet. Routes and personal subscriptions for them are specified
  in [spec 018](../018-device-offline-alerts/spec.md) and not built.
- SMS, Microsoft Teams and Slack are specified in
  [spec 011](../011-notification-channels/spec.md) and not built. This feature builds them from
  it.
- Acknowledging an alert needs permission to manage devices (`Device.manage`). Being told
  about an alert needs only permission to view them (`Device.view`).
- Every automation alert has the level *warning*. Threshold alerts will be *warning* or
  *critical*.

### Words used here

- *Source*: what raises an alert and says who is told first: an automation, or a set of
  thresholds.
- *First recipients*: the people the source names. They are told when the alert is raised,
  exactly as today.
- *Escalation policy* (or *policy*): an organization's named, ordered list of steps.
- *Step*: how long to wait, who to tell then, and on which channels.
- *Channel*: a way to tell somebody. A *personal* channel reaches one person: the bell, email,
  push, Telegram, WhatsApp or SMS. A *shared* channel reaches a place a team watches or a tool
  it uses, such as Slack, Teams, a Telegram group or PagerDuty.
- *Destination*: one such place or tool that an organization has connected, for example the
  Slack channel "#cold-rooms".
- *Escalation*: one policy running for one alert.
- *Reached*: a person is reached when at least one message that can find them away from the
  portal is allowed by their preferences and used by the step. The bell alone does not count,
  because it is seen only by someone already looking.

## Clarifications

### Session 2026-12-26

- Q: May someone an escalation tells acknowledge the alert when they can only view devices?
  → A: Yes. Anyone told about an alert may acknowledge that one alert. They gain nothing
  else.
- Q: Which channels does it use? → A: Several, so that an organization's administrators can use
  the ones they prefer ([the matrix](#channels-an-organization-can-choose)). It includes
  Telegram, WhatsApp and SMS. Phone calls are left out and built if a customer asks
  ([what was worked out for them](phone-calls.md)).
- Q: Who pays for SMS and WhatsApp? → A: The organization. It connects its own Twilio account
  and pays Twilio. Messages through an account of the platform are left for later, when a plan
  includes them.
- Q: On which channels are first recipients told? (found while planning) → A: On the bell, email
  and push as today, and on Telegram once the person connects it, because it is free and their
  own choice. On WhatsApp and SMS only when the automation or set of thresholds says so,
  because the organization pays for each message.
- Q: When does an escalation end if nobody acknowledges? (found while planning) → A: After the
  last step it waits once more, as long as the first step's wait, so that the last person has
  time to answer. Then the alert is marked **No response**.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Somebody else is told when nobody answers (Priority: P1)

A manager makes a policy called "Cold rooms": after 10 minutes tell the shift supervisor,
after another 15 tell the site manager. They choose it on the automation that watches cold
room 1. At 02:10 the alert is raised and the technician sleeps through it. At 02:20 the
supervisor is told, opens the alert from the message and acknowledges it. The site manager
is never woken.

**Why this priority**: this is the feature. Everything else makes it easier to trust or
to manage.

**Independent Test**: make a policy with two steps of 1 minute each, choose it on an
automation, meet its condition and acknowledge nothing. The first recipient is told at
once, the second person after 1 minute and the third after 2. Repeat and acknowledge after
90 seconds: the third person is not told.

**Acceptance Scenarios**:

1. **Given** an automation with a policy, **When** its alert is raised, **Then** the first
   recipients are told at once, exactly as they would be without a policy.
2. **Given** an alert nobody has acknowledged, **When** a step's wait is over, **Then** each
   person in the step is told by the bell, and by email and push as their own preferences
   allow, and the message says that nobody has acknowledged the alert and for how long.
3. **Given** a running escalation, **When** anyone acknowledges the alert, from the portal
   or through an integration, **Then** no further step is taken and messages of the
   escalation still waiting to be sent are cancelled.
4. **Given** a running escalation, **When** the alert clears, **Then** no further step is
   taken, and everyone the escalation told hears that it cleared, if the source tells its
   recipients about clears.
5. **Given** a person named among the first recipients and again in a step, **When** the
   step is due, **Then** they are told again. That is how a policy sends a reminder.
6. **Given** an automation with no policy, **Then** nothing about its alerts changes.

---

### User Story 2 - See where an escalation stands (Priority: P1)

Someone opens an active alert and wants to know who has been told, whether anybody has it,
and who is next.

**Why this priority**: without it, a person who is woken cannot tell whether to act, and a
manager cannot find out afterwards why nobody came.

**Independent Test**: open the alert of User Story 1 during each stage. It names who was
told and when, the next step and its time, and at the end why the escalation stopped.

**Acceptance Scenarios**:

1. **Given** a running escalation, **When** a person opens the alert, **Then** they see the
   policy's name, the step it has reached, who was told and when, and who is told next and
   at what time unless somebody acknowledges.
2. **Given** an escalation that stopped, **Then** the alert says why: acknowledged and by
   whom, cleared, muted, the source was stopped, or nobody responded.
3. **Given** an escalation message on any channel, **Then** it says that acknowledging the
   alert stops the escalation, and its link opens the alert.
4. **Given** every step has been taken and nobody acknowledged, **Then** the alert is marked
   **No response** in the Alerts list, and the list can be filtered to those alerts.

---

### User Story 3 - One policy for many alerts (Priority: P2)

An organization with 200 automations keeps two policies, one for refrigeration and one for
everything else. When the site manager changes, someone edits one policy.

**Why this priority**: the first story works with one automation. A fleet needs this
before it can be kept correct.

**Independent Test**: use one policy on three automations, replace a person in it, and
raise all three alerts: the new person is told for each.

**Acceptance Scenarios**:

1. **Given** a policy, **When** a manager opens it, **Then** they see every source that uses
   it, and can add it to or remove it from several at once.
2. **Given** a policy in use, **When** a manager deletes it, **Then** the confirmation names
   what uses it. Afterwards those sources have no policy, and their running escalations stop
   with that reason.
3. **Given** a step in which nobody can be reached, because the people left, lost access or
   turned email and push off, **Then** the policy and every source using it show a warning
   that names the step and the reason.
4. **Given** a policy edited while an alert is escalating, **Then** that escalation keeps the
   steps and waits it began with, except that a person removed from the policy is not told.

---

### User Story 4 - Threshold alerts escalate too (Priority: P2)

A person who sets thresholds on a cold room's temperature chooses a policy beside the
recipients. A critical temperature escalates. A warning does not, unless they ask for it.

**Why this priority**: thresholds are the simplest way to be alerted and will raise most
alerts. It waits for spec 048 to tell people about them at all.

**Independent Test**: set warning and critical thresholds with a policy, run the reading to
warning and hold it there: nobody but the first recipients is told. Take it to critical:
the steps begin.

**Acceptance Scenarios**:

1. **Given** a set of thresholds, **When** a person chooses a policy, **Then** they choose
   whether it runs for critical alerts only (the default) or for warnings as well.
2. **Given** a warning somebody acknowledged, **When** it becomes critical, **Then** it needs
   acknowledging again (spec 048) and the escalation begins at the first step.
3. **Given** a critical alert that is escalating, **When** it eases to warning and the policy
   runs for critical only, **Then** the escalation stops with that reason.

---

### User Story 5 - Each organization uses the channels it prefers (Priority: P2)

One customer lives in Microsoft Teams, another in Slack, and a third already runs its on-call
rota in PagerDuty. Each administrator connects what their organization uses. In a policy they
tick, step by step, which of those channels to use: Teams first, then the supervisor by email
and push, then PagerDuty, which rings whoever is on call.

**Why this priority**: escalation is useful on the bell, email and push alone. More channels
make it fit how each customer already works, and each can be added without the others.

**Independent Test**: turn on Slack in one organization and Teams in another. Each policy
editor offers only that organization's channels. A step with email and Slack ticked sends both.

**Acceptance Scenarios**:

1. **Given** an administrator on the organization's channels page, **Then** they see every
   channel the deployment offers, whether it is on, what it needs and whether it costs
   anything, and can turn each on or off by itself.
2. **Given** a policy, **When** a manager edits it, **Then** its steps and the channels that are
   on form a grid, and each step has at least one channel ticked.
3. **Given** a step with several channels ticked, **When** it is due, **Then** all of them are
   used at once, and a failure of one does not hold back the others.
4. **Given** a channel that policies use, **When** an administrator turns it off, **Then** the
   confirmation names the steps that would reach nobody.
5. **Given** a connected Slack channel, **When** a manager adds it to an automation's first
   recipients, **Then** each of its alerts is posted there when raised, and when it clears if
   the automation tells its recipients about clears, with or without a policy.
6. **Given** an organization that never opens the channels page, **Then** its policies use the
   bell, email and push, with nothing to set up.

---

### User Story 6 - Get alerts in the apps on my phone (Priority: P2)

Sam works in the field and lives in WhatsApp. Under **My notifications** they choose **Connect
WhatsApp**. WhatsApp opens with a message ready to send; they send it and are connected. Priya
does the same with Telegram by pressing **Start**.

**Why this priority**: SMS, WhatsApp and Telegram reach nobody until people connect them, so it
ships with the first of them.

**Independent Test**: connect Telegram as one person and WhatsApp as another, tick both channels
in a step, and let it fall due: each gets one message in the app they connected.

**Acceptance Scenarios**:

1. **Given** Telegram is on, **When** a person chooses **Connect Telegram** and presses **Start**
   in the chat that opens, **Then** they are connected and get a test message there.
2. **Given** WhatsApp is on, **When** a person chooses **Connect WhatsApp** and sends the message
   that is ready for them, **Then** their number is connected without typing it or a code.
3. **Given** SMS is on, **When** a person enters their number and the code texted to it, **Then**
   it is connected.
4. **Given** a step with WhatsApp ticked and a person who has not connected it, **Then** that
   person is told on the step's other channels, the policy names them, and a manager can ask
   them to connect it.
5. **Given** a person who disconnects, blocks the bot or replies STOP, **Then** nothing more is
   sent to them there, and the policy shows that they are no longer connected.

---

### User Story 7 - Ask the assistant (Priority: P3)

A person asks "who gets told if cold room 1 alarms at night and nobody answers?" and gets
the answer. They ask for "tell Priya if Sam doesn't answer in 10 minutes" and get a
proposed policy to check and save.

**Why this priority**: every feature must be usable from the assistant, but nothing here
depends on it.

**Independent Test**: ask both questions. The first answer matches the policy; the second
shows a proposal, and nothing changes until the person saves it.

**Acceptance Scenarios**:

1. **Given** a person who can view a source, **When** they ask who is told and when, **Then**
   the assistant answers from the source's recipients and policy.
2. **Given** a person who may manage policies, **When** they describe one, **Then** the
   assistant proposes it with each person, wait and the sources it would apply to, and the
   person saves or discards it.

### Edge Cases

- **Nobody in a step can be reached.** The step is recorded as reaching nobody, and the next
  step is taken at once instead of after its wait. An alert never waits for a person who
  cannot hear it.
- **Many alerts at once.** A power cut raises 60 alerts that nobody acknowledges. People in a
  step get one message for the escalations that reach them within the same few minutes, not
  60. The bell lists each.
- **Acknowledged at the last moment.** A message already handed to the email or push service
  cannot be called back. One not yet handed over is cancelled.
- **The platform was down.** Steps that fell due meanwhile are not all sent on return. The
  earliest one still due is taken, late, and later waits count from then. The alert shows
  the time it was really sent.
- **An alert recorded late.** Waits count from when the platform told the first recipients,
  not from when the problem began. An alert that had already cleared when it was recorded
  never escalates.
- **A channel is broken.** A revoked webhook, a wrong key or a refused message counts as not
  reached on that channel. If nothing else in the step works, the next step is taken at once.
- **Someone answers in PagerDuty or Jira Service Management.** The platform does not hear of it,
  so the alert stays unanswered here until somebody acknowledges it in the portal. Such a tool
  therefore belongs in the last step.
- **Muted when raised.** Nobody is told, so nothing escalates, even if it is unmuted later.
- **Muted while escalating.** The escalation stops and does not resume.
- **The automation is turned off, archived or replaced while escalating.** The escalation
  stops with that reason, as waiting email does today. A new version raises its own alert if
  the problem is still there.
- **First recipients are empty.** A source with a policy and no first recipients is allowed.
  Its first step still waits its time.
- **Told, but may only view devices.** They can acknowledge this alert and nothing more. The
  same person sees no way to acknowledge an alert they were not told about.
- **Assigning is not answering.** Assigning an alert to someone does not stop the
  escalation, since that person may not have seen it.
- **A comment is not an answer.** Commenting does not stop the escalation either.
- **Someone loses access mid-escalation.** They are not told, and it counts as not reached.
- **Acknowledged and then forgotten.** The escalation does not start again while the alert
  stays acknowledged.
- **Daylight saving.** Waits are lengths of time, so a clock change neither shortens nor
  lengthens them.

## Requirements *(mandatory)*

### Functional Requirements

**Policies**

- **FR-001**: An organization MUST be able to keep up to 50 escalation policies, each with a
  unique name and 1 to 5 steps in order.
- **FR-002**: A step MUST have a wait of 1 minute to 24 hours, at least one channel, and up to
  10 people and 5 shared destinations, with at least one of either. The first step's wait
  counts from when the first recipients are told; each later one from the step before it.
- **FR-003**: Only verified members of the organization who can view devices MAY be in a step.
  A person MAY be in several steps.
- **FR-004**: A policy MUST be able to repeat its steps from the first, 0 to 3 times, if
  nobody has acknowledged. The default is 0.
- **FR-005**: Seeing and changing policies MUST need the same permission as changing who is
  told about automation alerts. Choosing a policy on a source MUST need the permission to
  change that source's recipients.
- **FR-006**: Creating, changing and deleting a policy, and choosing one on a source, MUST be
  in the activity log with who did it. A change based on an old copy MUST be refused.
- **FR-007**: A policy MUST show which of its steps reach nobody and why, before it is saved
  and whenever it is viewed. Saving is still allowed.
- **FR-008**: A policy MUST list the sources that use it and allow it to be applied to or
  removed from several of them at once.

**Sources**

- **FR-009**: An automation with an alert and a set of thresholds MUST each be able to have
  one policy, or none. None is the default. The release MUST NOT give any existing source a
  policy.
- **FR-010**: A set of thresholds MUST say which levels escalate: critical only, the default,
  or warning and critical. An automation's alerts have one level, so its policy applies to
  all of them.
- **FR-011**: Policies MUST be usable by the offline alert routes of spec 018 when those are
  built, without changing existing policies.

**Running**

- **FR-012**: An escalation MUST begin when an alert is raised by a source with a policy, at a
  level that escalates, and only if the alert is not muted.
- **FR-013**: There MUST be at most one running escalation per alert, and each person and
  shared destination MUST be told at most once per step on each channel, however often the
  platform restarts or repeats its work.
- **FR-014**: Before each step the platform MUST check again that the alert is active, not
  acknowledged and not muted, and that its source still runs. Before each message it MUST
  repeat the checks that alert messages make today, for the person and their preferences.
- **FR-015**: An escalation MUST stop when the alert is acknowledged, clears, is muted or
  leaves the levels that escalate, when its source stops, is replaced or loses the policy,
  or when every step and repeat has been taken and the first step's wait has passed once more.
  The reason MUST be kept with the alert.
- **FR-016**: An alert that needs acknowledging again because it got worse MUST begin its
  escalation again at the first step.
- **FR-017**: When a step reaches nobody, the next step MUST be taken at once.
- **FR-018**: A running escalation MUST keep the steps and waits it began with. A person since
  removed from the policy MUST NOT be told.
- **FR-019**: After an interruption, the platform MUST take only the earliest step still due
  and count later waits from then.

**Messages**

- **FR-020**: An escalation message MUST say that it is an escalation, what raised the alert,
  for which device, how long it has gone without an answer, who is told next and when, and
  that acknowledging stops it. It MUST link to the alert and hold no readings. In a shared
  channel it says when the next step is and names nobody, since outsiders may read it.
- **FR-021**: A step MUST use the channels ticked for it, all at once. The bell is always used
  for its people. On personal channels each person's own preferences MUST be respected; a
  policy MUST NOT override them.
- **FR-022**: Messages to one person for escalations that fall due within 5 minutes MUST be
  sent as the first and one summary of the rest, on each channel. The bell lists each. On
  Telegram, WhatsApp, SMS, Slack, Teams and Google Chat, a burst of first or cleared messages
  MUST be summarized too, as push does today: from the fourth within a minute, one summary at
  the minute's end.
- **FR-023**: When an alert clears, the people its escalation told MUST hear about it if the
  source tells its recipients about clears.
- **FR-024**: Adding a channel to the platform MUST NOT change existing policies. A step whose
  shared destination accepted the message counts as reaching somebody.
- **FR-025**: Escalations MUST NOT count against the alert allowance.

**Channels** (the matrix below)

- **FR-026**: People who manage the organization MUST be able to turn each channel the deployment
  offers on or off, and connect its accounts. Bell, email and push are on for everyone and
  cannot be turned off for the organization. Destinations and policies need less: the
  permission of FR-005.
- **FR-027**: A policy MUST offer only channels that are on, and a channel that needs an
  account or a destination only once it has one that passed a test message.
- **FR-028**: Destinations MUST follow spec 011's rules for them (its FR-011 to FR-019): who may
  manage them, accepted addresses, test messages, pacing, the **Failing** mark and the audit
  record. Google Chat joins Teams and Slack.
- **FR-029**: Webhook addresses, keys and account secrets MUST follow spec 011's rules for
  secrets: encrypted, never shown again, never in a log, message or audit entry.
- **FR-030**: A tool that keeps incidents (PagerDuty, Jira Service Management) MUST get one
  incident per alert, closed when the alert clears and marked acknowledged when the alert is.
- **FR-031**: A source MUST be able to name shared destinations among its first recipients, up to
  10, and to say whether its first recipients are told by WhatsApp and SMS, with or without a
  policy. Existing sources name none until somebody adds one. Telegram MUST reach first
  recipients who connected it, as push does.
- **FR-032**: Telegram MUST work through a bot: a person connects by opening a link that works
  once and for 10 minutes, and pressing **Start**; a manager connects a group by adding the bot
  to it from a link. An organization MAY use its own bot, so that messages carry its name.
- **FR-033**: A person MUST be able to connect WhatsApp by sending the prepared message from
  their own phone, which also records that they agreed to be written to. SMS MUST follow spec
  011's rules for numbers, codes, opting out and length.
- **FR-034**: SMS and WhatsApp MUST go through the Twilio account an organization connects and
  pays for. Without one, the two channels are not offered. The platform MUST accept a key that
  can be limited and revoked instead of the account's main secret.
- **FR-035**: An SMS or WhatsApp message MUST NOT count against any allowance of the platform's
  plans, and any country the organization's account can send to is accepted.
- **FR-036**: WhatsApp accepts only messages it has approved beforehand. The platform MUST
  prepare them, submit them in the account used, and show whether they are approved. WhatsApp
  cannot be ticked in a policy until they are.
- **FR-037**: Telegram, WhatsApp and SMS MUST be on for critical and warning alerts once a person
  connects them, and each person can change the levels or turn a channel off.
- **FR-038**: An alert's escalation MUST be available to integration applications as events, so
  a tool that is not in the matrix can be connected. An application MUST ask for them: today's
  applications refuse kinds of events they do not know.

**Answering**

- **FR-039**: Acknowledging MUST be the only action by a person on the alert itself that stops
  its escalation.
- **FR-040**: A person who was told about an alert, by its source or by an escalation, MUST be
  able to acknowledge that alert while they are a member who can view devices, even without
  permission to manage devices. It MUST NOT let them acknowledge any other alert, or assign,
  comment, retry a message, or change a device, source or policy.
- **FR-041**: The alert MUST show its escalation as User Story 2 describes, and its activity
  MUST list each step with its time, who was told, who was not reached and why.
- **FR-042**: Alerts whose escalation ended with nobody acknowledging MUST be marked **No
  response** until acknowledged, and the Alerts list MUST be able to show only those.

**Assistant, API and isolation**

- **FR-043**: The assistant and a person's own agent MUST be able to say who is told about a
  source and when, and to propose a policy. They MUST NOT save, apply or delete one, or
  acknowledge an alert.
- **FR-044**: Policies, the choice of policy on a source and an alert's escalation MUST be in
  the documented API.
- **FR-045**: One organization MUST NOT be able to see, use or change another's policies, or
  put its members in them.

### Channels an organization can choose

Every channel does the same job behind one shape, so a policy does not care which are used.
Providers' rules were checked on 2026-12-26.

| Channel | Reaches | Wakes someone asleep | Setting it up | Who pays | Order |
| --- | --- | --- | --- | --- | --- |
| **Bell** | A person in the portal | No | Nothing | Nobody | Built |
| **Email** | A person | No | Nothing | Nobody | Built |
| **Push** | A person's phone or computer | Not when silenced | Each person turns it on | Nobody | Built |
| **Telegram** | A person, or a team's group | Not when silenced | Each person presses Start; a manager adds the bot to a group | Nobody | 1 |
| **Slack** | A team's channel | No | An incoming webhook address | Nobody | 1 |
| **Microsoft Teams** | A team's channel | No | A webhook address from its Workflows app | Nobody | 1 |
| **Google Chat** | A team's space | No | A webhook address | Nobody | 1 |
| **The organization's own system** | Whatever it does with the event | Depends on it | An integration application with a webhook | Nobody | 1 |
| **WhatsApp** | A person | Not when silenced | A Twilio account with a WhatsApp sender; each person connects | The organization | 2 |
| **SMS** | A person | Not when silenced | A Twilio account and number; each person verifies theirs | The organization | 2 |
| **PagerDuty** | Whoever its rota says | Yes, by its own calls | An integration key | The organization's subscription | 3 |
| **Jira Service Management** | Whoever its rota says | Yes, by its own calls | An API key | The organization's subscription | 3 |

1. **Free channels first.** Slack, Teams and Google Chat share one mechanism, a secret web
   address. Telegram's bot messages are
   [free of charge](https://core.telegram.org/bots/faq) up to about 30 a second, and 20 a minute
   in one group, so bursts are paced and summarized.
2. **WhatsApp and SMS next**, on one Twilio connection. WhatsApp reaches people in most countries,
   for a price that [depends on the country](https://developers.facebook.com/documentation/business-messaging/whatsapp/pricing).
   Its sender needs [Meta's business verification](https://www.twilio.com/docs/whatsapp/self-sign-up),
   and a toll-free number for SMS needs [Twilio's](https://www.twilio.com/docs/messaging/compliance/toll-free/console-onboarding),
   so both should be started early.
3. **Incident tools last.** They bring the calls and on-call rotas this feature leaves out.
   Opsgenie is not offered: [Atlassian closes it on 5 April 2027](https://www.atlassian.com/software/opsgenie/migration)
   and moves its customers to Jira Service Management.

The grid a manager fills in, for example:

| Step | Wait | Who | Email | Push | Teams | Telegram | WhatsApp | SMS | PagerDuty |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| First recipients | None | Technicians | as today | as today | ✓ | | | | |
| 1 | 10 min | Shift supervisor | | ✓ | ✓ | ✓ | ✓ | | |
| 2 | 15 min | Site manager | ✓ | ✓ | | | ✓ | ✓ | |
| 3 | 15 min | On-call company | | | | | | | ✓ |

What this takes from spec 011: its Teams and Slack destinations, its SMS and its mobile numbers
(its User Stories 2, 3 and 5) are built here. Three things change: an organization uses its own
Twilio account instead of the platform's, so there is no allowance to keep; WhatsApp, Telegram,
Google Chat, PagerDuty and Jira Service Management are built instead of only allowed for; and a
person who connects a number hears about warnings as well as critical alerts, because every
automation alert is a warning today. A level per automation stays in spec 011.

### Key Entities

- **Escalation policy**: belongs to one organization. A name, its steps in order, how often it
  repeats, and a revision.
- **Step**: a wait, the channels to use, the people to tell and the shared destinations.
- **Organization channel**: a channel, whether the organization has it on, and the account or bot
  it uses when it has its own.
- **Personal connection**: a person's Telegram chat, WhatsApp number or mobile number, when it was
  connected, and the levels they want there.
- **Destination**: a connected place or tool. Its kind, name, secret, state and last test.
- **Policy choice**: a source's policy and, for thresholds, the levels that escalate.
- **Escalation**: one per alert that began one. The steps it began with, the step it has
  reached, when the next is due, and why and when it stopped.
- **Step record**: one per step taken. When it was due, when it was taken, who was told and
  who was not reached.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A manager makes a two-step policy and applies it to an automation in under 2
  minutes, without help.
- **SC-002**: While the platform is up, 99% of steps are taken within 15 seconds of falling
  due.
- **SC-003**: In tests that acknowledge, clear or mute at every stage, no step is taken
  afterwards.
- **SC-004**: In tests that stop and restart the platform at every stage, nobody is told
  twice for one step, and no escalation is lost. The one exception: a message whose sending is
  cut off by a power loss or a kill may arrive twice, because losing it would be worse.
- **SC-005**: With 60 alerts escalating to one person within 5 minutes, that person gets at
  most two messages on each channel, and 60 entries in the bell.
- **SC-006**: Someone who opens an escalated alert can say who was told, who is next and when
  within 10 seconds, on a phone and on a computer.
- **SC-007**: On the day of release, alerts of existing automations tell the same people at
  the same times as the day before.
- **SC-008**: Tests prove that members of another organization can neither see nor be placed
  in a policy.

## Dependencies

- **Automations** (User Stories 1 to 3) need nothing that is not built.
- **Thresholds** (User Story 4) need spec 048's alerts (its pull request 5) and its telling
  people (its pull request 7).
- **Channels** (User Stories 5 and 6) need nothing that is not built. Escalation is built first on
  bell, email and push, with the grid in place, and each later channel becomes one more column.
- **WhatsApp and SMS** also need an organization's own Twilio account, with a sender that Meta
  and Twilio have verified.
- **Offline alerts** (FR-011) need spec 018's routes. Until then a device that goes silent
  tells nobody, with or without this feature.

## Assumptions

- Acknowledging already means "I have this". No new state such as "in progress" is added.
- Respecting a person's preferences matters more than reaching them. A policy shows who it
  cannot reach, so a manager can ask them or choose someone else.
- Nothing the platform sends itself is sure to get past a silenced phone. An organization that
  must wake somebody uses PagerDuty or Jira Service Management, or asks for calls.
- An organization that uses the platform's Telegram bot sees the platform's name there. One with
  its own brand should use its own bot.
- Five steps, ten people a step and three repeats are more than small operations teams use.
  They bound how many messages one alert can cause.

## Out of Scope

- On-call rotas, holidays, and different policies by day and night. A policy names people.
  Rotas can later take a person's place in a step. An organization that needs them now can
  use PagerDuty or Jira Service Management once they are built.
- Quiet hours for a person.
- Reminders about alerts that were acknowledged and are still active.
- Phone calls ([set aside](phone-calls.md)), Opsgenie, SMS or WhatsApp through anyone but
  Twilio, and SMS or WhatsApp through an account of the platform, with an allowance in the
  plans ([its cost and design](../011-notification-channels/sms-allowance.md)).
- Acknowledging by a reply or a button in an email, a push or a chat without opening the portal,
  and taking an acknowledgement back from PagerDuty or Jira Service Management.
- A speaker in the room that wakes up and speaks the alert. It is a later idea of the owner's;
  it would be one more shared channel, so nothing here should rule it out.
- Offline alerts, until spec 018 can tell people about them.
- Service and watchdog alerts, which go to the platform's operator.
