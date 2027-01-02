# Dashboards

Organizations build dashboards of panels over device data, location and alerts,
with their own permissions and per-dashboard sharing.

Code: API [`domain/dashboards`](../../apps/api-go/domain/dashboards)
(validation: [`definition.go`](../../apps/api-go/domain/dashboards/definition.go),
access: `abilities` in [`show.go`](../../apps/api-go/domain/dashboards/show.go));
portal [`src/dashboards`](../../apps/portal/src/dashboards) (panel registry:
[`registry.tsx`](../../apps/portal/src/dashboards/registry.tsx), suggestions:
[`suggest.ts`](../../apps/portal/src/dashboards/suggest.ts)); charts
[`packages/charts`](../../packages/charts). Help:
[`resources/help/dashboards.md`](../../apps/api-go/resources/help/dashboards.md).

## Library

**Monitor → Dashboards** lists dashboards with views (All, Starred, Recently
viewed, Created by me), folder, tag and device filters, sorting and an Access
column; filters live in the URL. **New dashboard** is the primary action; the "…"
menu creates one from a template, from a device profile, or by importing JSON.
Bulk actions export JSON, archive, restore and delete. Stars and "last viewed" are
per user and never change a dashboard's revision.

### On a place in the hierarchy

A dashboard can be shown on the pages of places in the hierarchy, under **Places in the
hierarchy** in its "…" menu or on the place itself
([hierarchy](hierarchy.md#dashboards-on-a-place)). This changes neither the dashboard nor
who can open it.

### Links to other dashboards

Any panel can lead to up to 10 other dashboards: their names stand at the right of its
footer, two of them and the rest under "*n* more". They are chosen with **Link
dashboards…** in the panel's "…" menu or under **Links** in the panel editor, searched by
name, folder, tag or place in the hierarchy (`GET dashboard-places`). The panel keeps only
UUIDs (`config.dashboard_links`), so a renamed dashboard keeps its links, and each person
sees only those they can open. A link to a dashboard that was deleted goes at the next
save. A dashboard that moves or is copied to another organization loses its links. In
kiosk, a link stays in kiosk.

### Archiving

**Archive** (row menu, bulk action, or the dashboard's "…" menu) hides a dashboard
from the library, the dashboard switcher, Home and search, and makes it read-only:
saving, restoring a version and changing access get 409 until it is restored. It
still opens from a link, with a banner and **Restore**, and keeps its panels,
versions, shares and everyone's stars. The library says "*n* archived dashboards
hidden · Show"; the **Archived** filter lists them alone or with the others. The
owner and `Dashboard.manage` archive and restore, as they delete. Archiving is
reversible, so the library offers **Undo** instead of asking first. Libraries that
never archive look as before (spec 031 FR-037).

### Moved devices

When devices move to another organization of the billing account, the mover chooses
for each dashboard that uses them
([moving devices](devices.md#dashboards-and-automations-in-a-move)):

- **Move** (it uses only moving devices): the dashboard leaves this organization with
  its panels, layout and versions, pointing at the new devices. Its owner and shares
  with members of the target stay; role shares and other people's shares are dropped,
  and so are their stars. A move can also archive it here instead.
- **Copy** (it uses other devices too): the target gets a new dashboard with only the
  moving devices' panels and sources, owned by the mover and shared with no one; this
  one stays as it was.
- **Keep** / **Don't copy**: nothing changes. Panels of a moved device keep showing its
  history up to the move and say **Moved to *target***, and the dashboard saves as
  before.

`GET dashboards/{dashboard}` carries `moved_devices` (`device_uuid`, `name`,
`organization_name`, `cutover_at`) for the devices of its panels that moved away.

**Dashboards** in the sidebar always opens the library, from a dashboard too; the
header's back link does the same.

## Editing

Enter **Edit dashboard** and choose **Add panel**. Adding starts from data: search
devices, tick parameters (each shows kind, unit and current value), and up to
three live suggestions appear. **Add panel** places one as is; **Customize** opens
the editor (`?edit-panel=<id>`), which groups Panel, Data, Display and Thresholds
beside a live preview. The **Visualization** picker lists every other type and
disables those that cannot show the selected data, with the reason. Panels that
need no parameters (device health, GPS map, alerts, text) open the editor directly.
From a device page, **Add to dashboard** opens the same suggestions for that device.
Typing a new name in its Dashboard selector offers **New dashboard “name”** to people
who may create dashboards; the dashboard is created together with its first panel, so
cancelling creates nothing. The dialog stays open after each panel, marks parameters
the chosen dashboard already shows, and closes with **Done**.

Suggestions are deterministic and follow the profile: a parameter's
`display.visualization` hint wins; writable parameters lead with Controls; boolean
and enum parameters suggest Status then State history; colours suggest Colour
history; a numeric parameter with a range suggests a gauge (display range, else
validation limits, else 0–100 for `%`; never for counters); several same-unit
numbers suggest one Time series. A chart never mixes units. The rules
are pinned by
[`panel-suggestions.fixture.json`](../../contracts/dashboards/v1/panel-suggestions.fixture.json).

Edits stay in a local draft. **Apply to dashboard** changes the draft; only **Save
dashboard** persists panels, layout, name and viewing defaults. Panels stick to
the top or to the panel above them, as in Grafana; layouts are compacted on load
and save. Grid rows are 24 px including half the panel gap, so panels resize in
half steps of the original 48 px row; a new panel is half the columns wide and 12
rows high. Layouts saved before the change were doubled (`y`, `h`) by a migration,
and import doubles files exported without `row_height: 24`. Leaving with unsaved
changes offers save, discard or stay; a revision conflict keeps the draft. Panels
can be duplicated, removed or shown fullscreen.

A source's own thresholds are numeric lower bounds with an explicit base band;
lower bounds are inclusive. They are display rules, not alarms. The value an
automation really alerts at is drawn separately, as an [alert limit](#alert-limits).
A source can instead [follow the reading's thresholds](#thresholds-of-a-reading).

State history panels can set their own colour per value (`state_colors`, up to 50
per source: booleans as `true`/`false`, enum values as text). Values without one use
the profile's tone; the profile's labels still apply.

## Panel types

The server accepts 12 types (`schema_version: 2`); each accepts only its own config
keys.

| Type | Shows | Config |
| --- | --- | --- |
| `status` | [Stat](#stat-panels): latest values with their trend, a line about the time range and one freshness line | parameter `sources`, thresholds, `align`, `value_size`, `unit_style`, `detail`, `color_mode`, `value_layout`, `trend`, `layout`, `rows`, `preset`, `compare_limit`; `shorten` and `row` per source |
| `gauge` | Up to four values on a radial scale with bands | `min` < `max`, 1–4 numeric sources |
| `table` | Latest values of any type in rows | 1–100 sources |
| `controls` | Writable parameters that follow reported state ([devices](devices.md#commands-and-controls)) | sources, `columns` |
| `device_health` | Presence and last seen | `devices` (1–50), no sources |
| `timeseries` | Numeric history, several same-unit series, [alert limits](#alert-limits) | sources, `alert_limits` |
| `consumption` | Counter usage as bars, side by side or [added up](#latest-values-versus-history) | 1–30 counter sources of one unit, `bucket`, `period`, `stacked` |
| `state_history` | Time in boolean or enum states, or a [board or wall](#state-board-and-wall) of them | sources, `layout`, `order`, `text_size`, `period`; `state_colors`, `running_values`, `state_labels` per source |
| `color_history` | Reported colours as a timeline | sources |
| `location` | GPS map: devices with location bindings (the editor sets up missing ones), trails, optional geofence | `location_device_uuids`, `geofence_uuid`, `show_trails`, `show_labels`, `trail_window` (legacy: `workflow_uuid`) |
| `alerts` | Active conditions and the latest ten episodes of a workflow | `workflow_uuid` |
| `text` | Plain text (rendered as text, not HTML) | `text` up to 4000 characters |

Panels read the applied profile's display hints when they render, so profile label,
tone and range changes apply to existing panels. Parameter choices come from
applied (or last applied) configurations, not from the latest measurements.

### Stat panels

A `status` panel draws one tile per reading
([`StatusPanel.tsx`](../../apps/portal/src/dashboards/StatusPanel.tsx), the kit's
`StatTile`). Its display settings sit under **Look** in the panel editor:

| Setting | Choices (default first) |
| --- | --- |
| `align` | `left`, `center`, `right`; side by side ignores it |
| `value_size` | `auto`, `sm` 20 px, `md` 28 px, `lg` 36 px, `xl` 56 px |
| `unit_style` | `small`, `full`, `raised`, `name` (beside the reading's name), `hidden`; a currency symbol goes before the number |
| `detail` | `range` (low and high), `change`, `average`, `none`, over the dashboard's time range |
| `color_mode` | `value` (a warning or critical value takes its colour), `background`, `none` |
| `value_layout` | `stacked`, `side` |
| `trend` | shown; `false` hides it |
| `shorten` (per source) | in full; `true` writes 12,480 Wh as 12.5 kWh |

| `layout` | tiles; `rows` is [readings in rows](#readings-in-rows) |
| `preset` | none; `energy_meter` is the [energy meter card](#ready-made-cards) |

- **The default is the absent key.** The API and the importer drop it, so dashboards
  saved earlier are not rewritten.
- **One size per panel.** `statFit` ([`stat.ts`](../../packages/ui/src/lib/stat.ts))
  picks it from the tile's measured size and the widest value. A small tile drops the
  trend first, then the line; the name and value always stay. The editor says when a
  chosen size does not fit, and which value is too long.
- **History only where it shows.** The panel asks for history when it has room for the
  trend or the line, and shares the chart panels' cache.

### Readings in rows

`layout: "rows"` works for any readings of any devices: up to 8 rows of 8, with the `row` of
each source. `rows` lists what is said of each row, the first row first: a `label` at its
start and `bar: true` for a bar under each value, measured against the largest of its row.
Bars need numbers of one unit; a row that mixes units shows none. The kit's
[`RowsCard`](../../packages/ui/src/components/rows-card.tsx) draws it, and the ready-made
cards too.

### Ready-made cards

A `preset` fills the rows for one kind of device
([spec 050](../../specs/050-energy-meter-card/spec.md),
[ADR-076](../adr/ADR-076-profiles-mark-totals-and-groups.md)). It is data:
[`presets.ts`](../../apps/portal/src/dashboards/presets.ts) says which quantities it shows,
its words, limits and size, and
[`presets.go`](../../apps/api-go/domain/dashboards/presets.go) which readings the API and
the assistant pick. A new preset is an entry in both, its name in the API client's type,
and a case in the suggestion fixture.

- **Readings come from the profile's marks** (`display_config.group` and `role`, see
  [device profiles](device-profiles.md#units-and-display-hints)) and their units, read from
  the applied profile when the card is drawn, never from names. Groups are the columns, in
  the profile's order and by their own names; a device without groups has one column. When
  the first row is not marked, a group is left out of it, or two readings have the same
  mark, the card says so. The saved sources only name the device, labels and decimals.
- **Use** is the [counter increase](#latest-values-versus-history) from midnight in the
  site's time zone. It is a dash, never 0, when the device has not reported.
- **The comparison** ([`compare.ts`](../../apps/portal/src/dashboards/compare.ts)) is over
  the first row: the largest distance of a group from the average, as a part of that
  average. It is named from `compare_limit` percent (absent is the preset's own, `0` is off)
  once it has lasted as long as the preset says. A group with nothing while all the others
  carry load is said at once and is not switched off by the limit. How long comes from the
  stored readings of the last 24 hours, asked for only when the sentence needs it.
- **Sizes**: a panel lower than about 200 px of content keeps the headline, the first row and
  what is wrong. Every text size is in
  [`ROWS_TEXT`](../../packages/ui/src/lib/rows-card.ts).
- The panel picker offers a card first for a device whose profile marks its first row and
  another of its readings. The assistant can make one: it fills in the marked readings, or
  says that they are not marked.

**`energy_meter`** shows use today, the current (with bars) and voltage of each phase,
apparent power, use this month and the meter's total. Its limit is 10% for 10 minutes; under
2 A on average nothing is compared, zero is under 0.1 A and load is 1 A or more. Apparent
power is the profile's own reading or calculation marked `total`, else the sum of volts ×
amps ÷ 1000, in kVA, never kW. A meter without voltages has neither row nor apparent power,
and a single-phase meter has one column and no comparison.

### State board and wall

A State history panel can show many readings at once ([spec 051](../../specs/051-state-board/spec.md),
[ADR-077](../adr/ADR-077-states-on-a-board.md)). Without a `layout` it draws timelines, as before.

| Layout | Shows |
| --- | --- |
| `board` | "5 of 8 running", then a row for each reading: name, state, for how long, a strip of the period and the share of it. Not running first (the longest at the top), then running, then silent ones; `order: "fixed"` keeps the panel's order. In a narrow panel the strip stands under the name |
| `wall` | A large tile for each reading in fixed places: name, state and for how long. It takes the size of its panel, and of the whole screen when it is the only panel of a [kiosk](#viewing). It shows what is so now and has no period |

- Both take 1 to 30 boolean or enum readings, of any devices, and ask one question for all of
  them: `POST measurements/states` ([devices](devices.md#states-of-many-readings)).
- A row or tile has the `label` a person gave the reading: one that differs from the
  parameter's label in the profile. Otherwise it has the device's name, or the reading's where
  a device has several. A label that would make two names alike is not used. The device is in
  the name's tooltip and is read out.
- `running_values` per source says which values count as running. Without it, on does, or the
  states the profile gives the tone `good`. An enum without either is refused.
- `state_labels` per source names states the profile does not. It works on a Stat panel too,
  which otherwise writes `true` and `false`. An on/off reading that nobody named says Running
  or Idle on a board.
- Running is green and full height, anything else amber and half height, no data hatched grey.
  Only the panel's own `state_colors` change the colours.
- `period` of a board is the dashboard's time range (absent), `today`, `7d` or `month`, cut in
  the time zone of the first device's site. A shift schedule would be another value.
- `text_size: "large"` makes the text larger. Every size is in
  [`state-board.ts`](../../packages/ui/src/lib/state-board.ts); nine tiles on a 1920 × 1080
  kiosk have no text under 36 px.
- The times count on between answers. When the answers stop they stand still, and the panel
  says "Not updating".
- Several readings with a known running state are offered the board first when a panel is added.

### Latest values versus history

- **Status-like panels** show the latest value regardless of the time range; only a
  Stat's trend and the line under its value follow the range. Each
  Status panel has one freshness line (Live, or Stale / "N of M stale"); stale or
  inactive readings never get healthy threshold colours.
- **Charts** use the device history API, which the portal always calls in observed
  time with configuration revisions of the same type and unit merged. Values are
  bucket averages; gaps stay gaps. A line breaks where a series pauses for more
  than three times its usual spacing (and more than a bucket), so a sensor that
  reports every few minutes draws one line at any range. A time series with no
  data in range offers **Show last reading**.
- **Consumption** uses the counter increase endpoint, so resets and rollovers are
  handled. Period is the dashboard range or a calendar period (Today, Last 7 days,
  This month, Last 12 months); days, weeks (from Monday) and months start in the
  device's reporting time zone. Partial buckets are hatched; buckets without
  readings stay empty. Side by side, totals are never summed across counters.
  With `stacked` (absent when off) the counters add up: a bar is what they used
  together, the total of the period stands above the chart, and the legend lists the
  largest first. The panel shows no total until every counter has answered, and says
  how many it leaves out because they have no readings. A new panel of more than four
  counters, each of its own device, starts stacked (`Stacks` in the API, `stacksUsage`
  in the portal). Two counters of one device, such as energy in and out, stay side by
  side, as nothing says that they add up. A main meter stacked with the meters behind
  it counts their use twice: the platform cannot tell, so the assistant is told to
  leave it out. The browser asks for each counter by itself,
  so the runtime sees one request per counter and refresh.
- **Location and alerts** read live state independently of the time range. A
  missing, stale, invalid or historical fix never implies a safe location; unknown
  accuracy stays unknown. Acknowledging an alert does not clear its condition.

### Thresholds of a reading

The ranges of a reading can be set once, on its device profile (**Device profiles →
Thresholds**), with another set for one device where it differs (the device's
Overview). The editor follows Grafana's: a number's thresholds are one
table with **Add threshold** above it, the highest value first and **Base** at the bottom,
which covers everything below the lowest. A low limit is a row near the bottom, and may be
negative. Each row has a name and a colour; the colour picker offers the Normal, Warning
and Critical presets above free colours. On/off and choice readings list each value the
device sends with the name and colour to show. A preset also sets the level that alerting
will use; a free colour counts as normal.
A panel the assistant adds follows a reading's thresholds as one a person adds does. It
reads what such a panel draws, can give it ranges of its own, and can make it follow
again.

Setting them needs
`Threshold.manage`; they take effect when saved, without publishing the profile
([spec 048](../../specs/048-parameter-thresholds/spec.md),
[ADR-074](../adr/ADR-074-parameter-thresholds.md)). Limits on a counter's use and
alerting from thresholds are not available yet.

A panel source with `follow_thresholds` shows those ranges and changes when they do,
read again every 45 seconds and on **Refresh**. It stores no ranges of its own, only
`range_colors` where this panel draws a range or state in another colour than its own.
Stat, gauge, table, time series and state history panels can follow; a new panel of a
reading that has thresholds does so from the start. In the panel editor **Own colours
only** turns following off and starts from what the panel was showing. Saved
dashboards without the key render as before. If the reading's unit changes, followed
ranges are not applied until the thresholds are saved again.

A person with `Threshold.manage` can work on the reading's thresholds from the panel
editor:

- **Edit thresholds** opens the same table in a dialog: the device's own values where it
  has them, else the profile's.
- **Use for this reading**, under a panel's own ranges or state colours, saves them as
  the reading's, for every device of the profile or for this one; neither is chosen
  beforehand. Names, colours and starting values are kept, a preset colour keeps its
  level and any other counts as normal, and nothing alerts. It saves at once, not with
  the dashboard, and the panel then follows. Where the reading already has thresholds
  the button reads **Replace the reading's thresholds**, and the dialog says what is
  replaced.

### Charts

Every chart uses Apache ECharts through `packages/charts`: one `EChart` wrapper
(SVG renderer), a theme bridge from design tokens, and shared option builders
(`timeSeriesOption`, `timelineOption`, `gaugeOption`; consumption has its own).
Time series shade threshold bands, alert episodes and command marks; Compare draws
the previous period. Time charts on one dashboard share a crosshair by time, and
dragging selects a range. Off-screen charts defer updates.

### Alert limits

A time series panel draws the **alert limits** of the readings it shows: each value at
which a running automation raises or clears an alert on that device parameter
([spec 037](../../specs/037-alert-limits-on-charts/spec.md)). They come from
`GET workflows/alert-limits` ([automation](automation.md#alert-limits)), never from the
panel, so they cannot drift from the rule: an open dashboard asks again every 45
seconds and on **Refresh**, and a changed automation moves its line without a reload.

- **One request per dashboard.** Panels ask per device through a small batcher
  (`createLimitBatcher`), so the devices of every panel go out in one request of at
  most 100. A person without `Device.view` is not asked for at all and sees nothing.
- **The line.** Foreground colour (so it stays legible on a shaded alert period),
  heavier than a panel threshold and with its own dash pattern; a hysteresis's clearing value is dotted. Its label sits at the start of the
  line (a threshold's sits at the end) and reads like "Pump safety > 25 °C · 10 s
  average · for 5 min · with other conditions". On a panel of several devices a line
  that belongs to one device names it; devices that share a limit share one line.
- **The value axis is never stretched.** A limit outside the readings is not drawn and
  is listed as above or below the chart.
- **The list.** Under the series, **Alert limits · current rules** lists every limit
  with its automation, the devices it covers, the comparison and how the reading is
  treated. The automation's name is a link for people with `Workflow.view`. At most 8
  lines are drawn, those nearest the drawn values; the rest are listed only.
- **Not drawn, but listed.** A suspended automation ("suspended, not checking") and a
  limit in another unit than the panel shows.
- **Not listed at all.** Conditions that cannot be placed exactly on the reading's own
  axis; the [automation page](automation.md#alert-limits) lists them.
- **Unavailable.** After a request and its one retry fail, no limit line is shown as
  current and the panel says "Alert limits are unavailable"; readings, thresholds and
  alert periods are unaffected.
- **The setting.** `config.alert_limits: false` on a time series panel hides them
  (**Show alert limits** in the panel editor's Display section). Shown is the absent
  key: `true` is never stored, so dashboards saved earlier are not rewritten, and the
  limits themselves are never part of a dashboard.
- The line always shows the rule running now, across the whole time range; an alert
  period from before the rule changed may start away from it.

### Viewing

The time picker is one **Time range** button in the dashboard's title row, beside the
page's actions, so it stays in view while the page scrolls. It names the current range
and opens every control: relative presets, absolute bounds, browser time or UTC,
previous/next, zoom, compare and manual refresh. Viewing state lives in the URL (`range` or
`from`/`to`, `timezone`, `refresh`). New dashboards default to the last six hours,
browser time zone and a five-second refresh; absolute ranges are limited to 400
days. **Kiosk** (`?kiosk=1`) hides the shell and enlarges values, and keeps **Time range**
beside **Exit kiosk**; it is client-only.

On a phone the layout is derived from the computer's each time it is drawn and never saved
(`responsiveLayouts` in [`model.ts`](../../apps/portal/src/dashboards/model.ts)): two columns
where half the width keeps 8.5 rem, else one. Gauges and **Stat** panels with one reading take
a column when two follow each other. The time controls open in a sheet, and the header keeps
the star while the other actions wait under **More actions**
([portal on phones](portal-on-phones.md#pages-that-work-on-a-phone)).

The context rail (active alerts, recent commands, device presence) polls every 30
seconds; **Acknowledge** shows for [the people who may](alerts.md#episodes). **Download CSV** exports
loaded data with formula-like cells neutralized; line breaks are not exported.

## Access and sharing

Dashboards have their own permissions:

| Permission | Allows | Built-in roles |
| --- | --- | --- |
| `Dashboard.view` | Open dashboards open to the organization or shared with you | Admin, Moderator, Member |
| `Dashboard.create` | Create dashboards; you own them and can edit, share and delete them | Admin, Moderator |
| `Dashboard.manage` | Open, edit, share and delete every dashboard | Admin |

Each dashboard is open to the **organization** (everyone with `Dashboard.view`) or
**restricted** (its owner, dashboard managers, and the members and roles it is
shared with). New dashboards are open to the organization. A share grants **Can
view** or **Can edit**; only the owner and managers change access or delete.
Duplicating needs `Dashboard.create` and keeps the original's access and shares.
The API filters the library, returns each dashboard's `access` and the viewer's
`abilities` (`edit`, `share`, `delete`; an archived dashboard has no `edit` or
`share`), and answers 403 for a dashboard you cannot open. The organization context includes `capabilities.dashboards`.

## API

Under `/api/v1/organizations/{organization}`:

| Method and path | Needs |
| --- | --- |
| `GET dashboards` | `Dashboard.view` (filtered to what you can open); `archived=only\|include` lists archived dashboards, `meta.archived_count` counts those you can open |
| `POST dashboards` | `Dashboard.create` |
| `GET dashboards/{d}` | view ability (records `last_viewed_at`) |
| `PUT dashboards/{d}` | edit ability; current `revision` or 409 |
| `DELETE dashboards/{d}` | delete ability |
| `POST dashboards/{d}/archive`, `POST dashboards/{d}/restore` | delete ability (owner or `Dashboard.manage`); returns `uuid`, `archived_at`, `archived_by` |
| `PUT dashboards/{d}/star` | view ability |
| `POST dashboards/{d}/duplicate` | view ability and `Dashboard.create` |
| `GET dashboards/{d}/revisions`, `revisions/{n}` | view ability (latest 50 snapshots kept) |
| `POST dashboards/{d}/revisions/{n}/restore` | edit ability; restores as a new revision |
| `GET/PUT dashboards/{d}/access` | share ability; `PUT` replaces access and all shares (max 100, integer user ids) |
| `GET dashboard-share-targets?search=` | `Dashboard.create` or `Dashboard.manage` |

Updates send the full editable document with the current `revision`. Tags (up to
10) and folder are optional. Sources and workflow references must belong to the
organization. Every save ([`saving.go`](../../apps/api-go/domain/dashboards/saving.go)) goes through
`checkDocument`, which also checks documents that are not
saved yet. Each version records its `origin`: null for a person's save, `assistant`
for a save by the portal's assistant (**Version history** shows "Saved by the
assistant"; [from the conversation](assistant.md#dashboards-from-the-conversation)), and `agent` for a save by a person's AI agent ([agents](agents.md#dashboards)).

Public links and server-resolved kiosk displays are not built
([roadmap](../roadmap.md#next)).
