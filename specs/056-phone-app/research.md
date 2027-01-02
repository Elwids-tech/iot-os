# Research: The Phone App

Read in the code of `main` at e08554fa on 2027-01-01.

## R1: One list of destinations

**Decision**: move `navigationGroups`, `footerItems` and their permission rules from `App.tsx` to
`shell/navigation.ts`, and add one field, `tab`, to the five that are tabs. The side menu, tab bar, phone
menu and command palette read it. The menu shows everything visible that is not a tab; those laid out
for a computer carry `computer: true` and stand in a group of their own, which opens them like any other.

**Rationale**: the palette already derives its pages from that list. A second list would drift.

**Alternatives**: a list for phones (drifts); keeping the side menu as the fifth tab, "More" (what the
owner approved has the assistant there, and a drawer inside a tab is two kinds of navigation).

## R2: What a tab remembers

**Decision**: the address decides the tab, by the list's own `activeFor`. A destination of the menu lights
no tab. `tabMemory.ts` keeps the last address, with its query, and the scroll position for each tab in
memory. Tapping another tab navigates to its address; tapping the current one opens its main screen, and
on the main screen scrolls up. Scrolling back waits until the page is tall enough, at most 2 s, and gives
up as soon as the person scrolls.

**Back** (FR-006) uses the same file: it keeps which screen each entry of the browser's history held, and
whether a tab opened it. Back in the header goes as many entries back as it takes to leave the record, or
to reach the screen it names. After a tab, or with nothing before, it follows its link instead.

**Rationale**: addresses are what links, pushes and the back gesture use. Lists come from TanStack Query's
memory, so a page is drawn at once. Keeping it in memory means nothing to clear: signing out and switching
organization start it empty, and it cannot outlive the person (spec 033, FR-015).

**Consequence**: a device opened from an alert shows under Devices, and back returns to the alert. In a
native app it would stay under Alerts. Doing that needs the tab in the address, which FR-005 rules out.

**Alternatives**: keeping all five pages mounted (five pages polling, and one error boundary for all);
`sessionStorage` (survives a reload, but holds search words and has to be cleared).

## R3: The one-row header

**Decision**: the kit gets `PhoneBarContext`. Inside it, `PageHeader` draws at phone width: on a main
screen the title, the page's tools as icons, **More actions** and the menu button; on an inner screen
back, title, one action and **More actions**. `meta` moves to the first line of the content on inner
screens and is left out on main screens, which say it themselves. **More actions** ends with **Help**.
Home's title is the organization's name and opens the menu.

Without the context, as in the admin app, nothing changes.

**Rationale**: about forty of the portal's files draw a `PageHeader`, themselves or through a template. One context changes them all, and each page keeps
passing the same `actions`.

**Alternatives**: a second header component (every page chooses between two); changing the kit for
everyone (the admin app has no tab bar and would lose its menu).

## R4: Two bars never stack

**Decision**: hide the tab bar with `:has([data-sticky-bar])` on the shell. Every bar stuck to the bottom
already carries that attribute, by the design system's rule, including a list's bar while rows are
selected. The assistant's message box does not carry it, so the tab bar stays there. The tab bar itself carries `ref={keepToastsAbove}`, so toasts stand above whichever shows.

It is also hidden while the phone's keyboard is open: `visualViewport` is at least 150 px shorter than the
window while a field has the focus.

**Rationale**: a page cannot forget it. All browsers of spec 033 support `:has`, except Firefox
before 121, which is older than the two versions supported.

**Alternatives**: each page telling the shell (a page that forgets has two bars); raising the page's bar
above the tab bar (two bars take a fifth of the screen).

## R5: For you

**Decision**: `GET alerts?for=me` is every alert whose `assigned_to` is the person, or that a notification
of theirs in this organization names. `alert-notifications/summary`, which the bell asks every 15 s,
gains `waiting`: the active, unacknowledged ones. Only the value `me` is accepted.

```text
a.assigned_to = :me or a.uuid::text in (
  select n.data->>'alert_uuid' from notifications n
  where n.notifiable_type = :user and n.notifiable_id = :me and n.type = 'alert'
    and n.data->>'organization_uuid' = :organization)
```

**Rationale**: the bell is the record of who was told, whatever the channel, and
`notifications_alert_inbox` is the index for exactly this question. Escalation steps and offline alerts
will write to the bell too, so they arrive here without more work. The count costs no further request.

**Alternatives**: the recipients an automation names now (wrong for alerts raised before a change);
`automation_alert_deliveries` (holds email and push only, and not someone who turned both off).

## R6: Readings are asked for separately

**Decision**: two reads, `GET alert-readings` and `GET device-readings`, for up to 100 alerts or devices
by UUID. The portal asks for those on screen after the list arrived, and again every 15 s. Each answer
says whether readings could be read at all.

**Rationale**: the runtime may take up to 10 s to fail (`runtime.Timeout`). A list that waited for it
would miss SC-006 and FR-040 together. Alerts are asked for every 5 s, and finding what an alert watches
reads its automation's definition: once for each alert, not every 5 s. Computers ask for neither.

**Alternatives**: a field in both lists (holds the list up, and costs wide screens too); the portal asking
for each row, as the alert page does today (25 requests a page, and 50 for alerts).

## R7: The main reading

**Decision**: the API chooses, in `devicereadings.go`:

1. the reading watched by the device's active, unmuted automation alert that is most severe, then newest,
   if that alert watches a reading of this device. "Unmuted" is the automation's own mute (spec 047) as it
   is now. An alert whose execution has stopped is left out: nothing clears it any more, so it would
   choose the reading for good;
2. otherwise the first parameter, in the order of the applied profile, or of the last applied one, that
   the device reports, whose value is a number, a yes or no, or a word, and that has a stored reading.
   One that never had a valid value comes after those that have, unless its source calls it bad;
3. otherwise none, which means it never reported.

**Rationale**: the runtime answers readings ordered by their UUID, so "first" has to come from the
profile. Devices on a page share few profiles: each definition is decoded once. The device page asks
the same operation for its one device, so the two cannot disagree (FR-028).

**Alternatives**: the portal choosing (it has no profile in the list); a setting on the profile (the owner
chose not to ask anybody to set it up, D3).

## R8: What an alert's row may say about a value

**Decision**: a value and limit show only when `trigger.condition` is set and there is no `window`: one
reading, one comparison, nothing rescaled. `alertTrigger` already decides this. It is generalised from
one alert to many (`alertTriggers`), with one query for the steps and one for the names, and the single
form calls it. The value is the newest reading now, with its age; it is never called the value that
raised the alert, which nobody stored.

**Rationale**: the alert page follows the same rules, so a row and its page agree.

## R9: Acknowledging from a row

**Decision**: a row acknowledges by alert UUID. A row that stands for several asks for their UUIDs first,
with the same filters as the list (`subjectAlerts` does this today for offline alerts), then sends them.
The check turns while it waits; the row moves when the API has answered, and a refusal puts the reason on
the row.

**Rationale**: the form by automation and device would also acknowledge alerts outside **For you**, and
spec 053 keeps that form for people who manage devices.

**Alternatives**: moving the row at once and back on failure (SC-007 forbids showing what is not
confirmed; at 200 ms nobody gains from it).

## R10: Lists on phones

**Decision**: `DataTable` gains `phoneRow`, which draws a row's content, and `sections`, each with a title,
count, rows and its own **Show more**. Search, filters, sorting, selecting and bulk actions stay
`DataTable`'s. At phone width the search field opens from a header icon, and sorting and **Select** go
behind **More actions**. Without `phoneRow` cards are drawn as today.

**Rationale**: Alerts and Devices keep one table definition for both widths, and the portal's other lists do
not change.

**As built (PR 4)**: the rows and sections are `PhoneList`, beside `DataTable` and not inside it. Alerts asks for
two lists with pages of their own on a phone and for one on a computer, so one table could not hold both. They
share the filter definitions, which `DataFilterSheet` draws for a phone's header. Devices takes `PhoneList` too.

**Alternatives**: a separate phone list (loses filters, selection and states, or repeats them).

## R11: Dashboards in two columns

**Decision**: at phone width the grid has two columns. Gauges and single stats take one; everything else
takes both. An odd one left over takes both. Where half the width is under 8.5 rem, which is the case at
200% text, there is one column. Rows keep today's least heights.

**Rationale**: `responsiveLayouts` already derives the phone layout from the computer's order and never
saves it, so this changes one function. On a 320 px screen, less the page's margins and the gap, half is about 139 px, or
8.7 rem. The tests at 320 px decide whether a gauge can be read there; if not, the least width goes up.

**As built**: a gauge and a figure read well at half of 320 px, so 8.5 rem stays. Only panels with one
reading go two to a row; rows, a board and two figures take the full width. Panels also grow with the
phone's text, figures up to twice as tall, because at 200% text the last line of a gauge was cut off.

**Alternatives**: a saved phone layout (another thing to edit, on screens where editing is off).

## R12: Back, when a push opened the app

**Decision**: on a start of the installed app at phone width with an empty history and an inner address,
put the tab's main screen under it before the router starts (`replaceState`, then `pushState`).

**Rationale**: otherwise Android's back gesture closes the app, which is not what FR-006 asks. A push into
an open app already goes through the router.

**Alternatives**: catching the gesture (not possible on the web without leaving an extra history entry).

## R13: The assistant over a page

**Decision**: **Ask** and **Ask why** open the assistant panel over the page, which fills a phone's screen
today, and closing it returns there. **Ask why** uses `start({ text })`, which writes and does not send.
The Assistant tab opens the conversation on its own page. Both show the same conversation.

**Rationale**: what the assistant knows about a page lasts as long as the page is open. Moving to another
address would lose it.

## R14: Controls on the Overview

**Decision**: the Overview draws `DeviceControls` as it is, under the readings, and no heading when the
device has nothing to set. `/control` and `/controls` open the Overview at the controls;
`/commands`, which today opens the same tab further down, becomes an inner screen with the command form
and history, linked from the controls.

**Rationale**: two addresses for the two parts exist already. The tiles, their states and when they send
come from spec 040 and are not touched.

## R15: Pull to refresh

**Decision**: one `PullToRefresh` in the shell refetches the active queries. Only the installed app has it, on
every page except the assistant's, kiosk mode, and one with unsaved words.

**Rationale**: an installed app has no reload on an iPhone, and on Android the browser's own loads the whole app
again. A browser's tab has its own pull already, and two would fight. Forms may take a refetched record as their
new starting point, so a page with unsaved words is left alone.

**Alternatives**: loading the page again (slow, and loses what was typed); one per list (the same gesture would
work on some screens only).
