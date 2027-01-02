# Screens at phone width

What each screen has, and where everything of today's phone pages went. PR 9 turns the last table of
each part into a test (SC-005). "More" is **More actions**.

## Shell

| Part | Content |
| --- | --- |
| Tab bar | Home, Alerts (number waiting for me, 99+ at most), Devices, Dashboards, Assistant; names under icons; 56 px and the phone's own inset |
| Main header | title, the page's icons, More, menu. On Home: the organization's name opens the menu, then search |
| Inner header | back, title, one action, More |
| Menu | a full-height sheet: organization and switcher; search; Reports, Automations, Hierarchy, Gateways, Overrides, Discovery; **Made for a computer**: Device profiles, Device adapters, Integrations, Connections, Telemetry viewer, Settings; Support, Help; the account |

| Today | Then |
| --- | --- |
| Side menu button, all entries and their counts | the tab bar and the menu |
| Organization switcher, search | the menu; search also on Home |
| Bell | Alerts, **For you** (PR 4) |
| Assistant button | the tab; on inner screens **Ask**, or in More |
| Help button | More on every screen, and the menu |
| Account: appearance, my notifications, security, billing, administration, install, leave impersonation, sign out | the menu |
| Impersonation, runtime and offline notices | above the content, as today |

**To draw**: the menu with every entry, search, More, a header with a long title, text at 200%.

## Home

In order: how many need me, or that none do; the first alert with value, limit, chart, **Acknowledge** and
**Ask why**; up to four rows and "All alerts"; starred and recent dashboards; devices, automations and new
data sources as one strip; silent devices, uncertain commands and failed automations as rows, only when
there are any.

**To draw**: none for me but some in the organization; all quiet; a new organization with no devices; an
offline alert first; no permission to acknowledge.

## Alerts

Header: search, filters, More. Views **For you**, **All active**, **Cleared**, with counts. Sections **Not
acknowledged** and **Acknowledged, still active**. A row: severity, title, why, device and place, how long,
and the check.

| Today | Then |
| --- | --- |
| Tabs Alerts and Event log | More, **Event log** |
| Conditions Active, Cleared, All | the views; **All** is a choice in filters |
| Three figures over the list | the counts of views and sections |
| Filters: acknowledgement, kind, device, place, workflow, assigned to me, opened while muted, repeats | the same sheet |
| Sort, select, bulk acknowledge | More; the bar while rows are selected |
| Columns | removed (FR-019) |
| Active mutes list | a line under the views that opens it |
| Notification settings | More |
| Bell: list of 90 days, mark all read, sound, my notifications | More: **What I was told**, which has all four |

**To draw**: the filter sheet, More, **What I was told**, the event log, each empty state, selecting rows, a
row with repeats, an offline row.

## One alert

In order: severity, state and how long; title; value now with its age, chart and limit, or the offline
details; one sentence; device, assignee, automation, place, dashboards, repeats; activity with comments;
deliveries. Bottom bar: **Ask why** and **Acknowledge alert**, then who acknowledged it.

| Today | Then |
| --- | --- |
| Assignee, comments, deliveries with Retry, occurrences, **Acknowledge all cleared**, affected devices, links, thresholds of an offline alert, mute | the same parts in the order above |

**To draw**: offline, cleared, acknowledged by somebody else, a gateway with many devices, no permission.

## Devices

Header: filters, More, **Add device**. A search field. Views All, Online, Offline and Needs setup, with
counts. A row: state, name, place, reading and age ([words](../data-model.md#main-reading-of-a-device)).

| Today | Then |
| --- | --- |
| Status tabs, other statuses, place, lifecycle, profile | the views and the filter sheet |
| New data sources waiting, archived devices hidden | a line under the views, and the end of the list |
| Sort, select, bulk actions, export | More; the bar while rows are selected |
| A row's menu: edit, place and the rest | the device's page, in More |
| Code, profile, last seen, gateway in the card | the device's page |
| Columns | removed |

**To draw**: each state of a row, no devices yet, nothing found, selecting, adding a device.

## One device

Overview, in order: the open alert, if any; the main reading with chart and limit; other readings as tiles,
twelve at most, then "All 31 readings", which opens Data; **Controls**; activity; location; details. Tabs
Overview, Data, Configuration, Connectivity.

| Today | Then |
| --- | --- |
| Readings table with trend, threshold, add to dashboard | a tile; tapping it opens its chart, threshold and **Add to dashboard** |
| Trend range, chart of several readings | over the main chart; choosing readings to compare is in Data |
| Control tab: controls | the Overview |
| Control tab: send a command, history | **Commands and history**, under the controls |
| Header actions, mute, move, firmware, archive | More |
| Offline, moved, muted and diagnostic notices | over the Overview |

**To draw**: Data, Configuration, Connectivity, commands, a reading's sheet, offline, never reported, 31
readings, one reading.

## Dashboards and assistant

| Today | Then |
| --- | --- |
| The library: views, folders, search, filters, new, import | the tab's main screen, starred first |
| Title switcher, star, share, full screen, export, time range and its controls, refresh | header, the time row, and More |
| "Editing needs a larger screen" | More |
| Assistant: conversations, new, working on, its menu, files, @ | header icons; the message box as today |

**To draw**: the library, the time sheet, a dashboard with every kind of panel, the assistant's welcome, the
message box with the keyboard open.
