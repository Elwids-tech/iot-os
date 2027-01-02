# Design system

The portal and admin are built from one kit, `@iot-os/ui`
([`packages/ui`](../../packages/ui)): shadcn/ui on Radix and Tailwind v4, product
components, and page templates. Charts come from `@iot-os/charts`
([`packages/charts`](../../packages/charts), ECharts). The decision and its reasons
are in [ADR-012](../adr/ADR-012-design-system-and-charts.md).

Gallery: [`apps/storybook`](../../apps/storybook)
(`pnpm --filter @iot-os/storybook storybook`, http://localhost:6006), with toolbars
for theme, palette and skin and the accessibility addon. It is not shipped in the
portal or admin images.

## Rules for new UI

- **Compose a template.** Lists use `CollectionPage` with `DataTable`; never a bare
  `Table` on the canvas. Records use `EntityPage`, queues `InboxPage`, editors
  `WorkspacePage`, settings `SettingsPage`. Routes set no page widths, padding or
  gaps of their own.
- **Content sits in a `Panel`.** Only page headers, toolbars and section titles sit
  on the canvas. Dashboard widgets are the exception: they sit in a `WidgetCard`
  (`@iot-os/ui/components/widget-card`).
- **Status comes from the kit.** Use `statusOf(value, domain?)` from
  `@iot-os/ui/lib/status` and the `Status` component from
  `@iot-os/ui/components/status-mark`. Add new values to `lib/status.ts`, never to a
  local map. "pending" is always info.
- **Colour keys** are `ColorMark` (`@iot-os/ui/components/color-mark`): a small
  square with rounded corners, used for status marks, legends, state bands and
  unread markers. No round dots and no local swatch spans.
- **Times** use `RelativeTime` or `Freshness` (`@iot-os/ui/components/freshness`);
  never a local `Age`.
- **Allowances** use `AllowanceMeter`, and a billing account's usage by month
  `UsagePanel` (`@iot-os/ui/components/usage-overview`).
- **Money** is integers in minor units: show it with `formatMoney` and read typed
  amounts with `parseMoney` (`@iot-os/ui/lib/money`), never by dividing by 100. Tax
  rates use `formatBasisPoints`; invoice months and payment states come from
  `@iot-os/ui/lib/invoices`.
- **Type** uses the named scale: `text-display`, `text-title`, `text-heading`,
  `text-body`, `text-meta`, `text-code`, and `text-micro` for initials and count
  badges. No raw sizes.
- **Colour** uses semantic tokens (`bg-card`, `text-muted-foreground`,
  `text-warning`, …). No Tailwind palette colours, black or white.
- **Pick the right shadcn control.** Search inside a selector belongs in a
  searchable selector, not a separate search field next to a dropdown. Standalone
  search fields are for directory and table filters. Check the installed and
  official registries before writing a new primitive
  ([shadcn skill](../../.agents/skills/shadcn/SKILL.md)).
- **Tabs and segments have two looks, and nothing is underlined.**
  Boxed tabs sit on the canvas above what they change. Sections of a page, record,
  side panel or sheet use `TabsList variant="boxed"`, or `PageTabs` when each tab is its
  own URL; a list's saved views use the DataTable's `views`, which `ViewTabs` draws the
  same way with counts. Page templates place their `tabs` above the content, so pass the
  list alone, without a scrolling wrapper: it scrolls by itself on phones.
  A filled segment picks a value: a time range or an option in a form uses
  `SegmentedControl`. How long something lasts, out of a few
  named choices (an override), uses `DurationPicker`, which says when a fixed length
  ends. What a device can be set to uses a [device control](#device-controls), also in a form.
  A small switch inside one panel (Fields
  or JSON, Devices or Sites) keeps tab behaviour with the default `TabsList`, which is
  drawn exactly like `SegmentedControl`. Never restyle the selected state at a call
  site, and never use `ToggleGroup` directly in an app.
- **Server-paged lists sort on the server or not at all.**
- **Assistant chats** compose `MessageScroller`, `Message` and `Bubble`. Replies
  render through `Markdown` (never raw text with `whitespace-pre-wrap`), and a run
  that is sending, queued or working shows `Thinking` with a label that says which.
  Show the user's message as soon as they send it. The person's messages use the
  `tinted` bubble and replies the `ghost` one, with no speaker label on each message.
  A step that waits on the person (a proposal, the next step, devices to activate) is
  an `ActionCard` with its buttons inside the card.
- **Longer messages** (ticket replies, notes, descriptions) use `Composer`: it formats as
  you write (Tiptap), stores and sends GitHub-flavoured Markdown that `Markdown` renders,
  takes attachments, and can switch to editing the Markdown itself. In the text, ⌘K adds a
  link rather than opening the command palette.
- **Toasts** sit bottom-right. A sticky bottom action bar needs
  `ref={keepToastsAbove}` and a panel docked to the right edge needs
  `keepToastsLeftOf`, both from `@iot-os/ui/components/sonner`.
- **Drafts until Save.** Editors keep changes in a local draft, protect unsaved
  work on navigation, and keep the draft on revision conflicts.
- **Keep data meanings.** Missing data is unknown, never zero or healthy; device
  colours and chart series keep their own semantics.
- **Phones** follow the rules in [Phones](#phones): everything under 768 px, nothing
  changed from there up.
- **Add a story** for every new kit component and template.
- Portal and admin never keep their own shadcn copies or local versions of kit
  components.

## Guardrails

`pnpm --filter @iot-os/portal lint` and `pnpm --filter @iot-os/admin lint` run
`tsc` and then [`packages/ui/scripts/check-ui.mjs`](../../packages/ui/scripts/check-ui.mjs).
The release workflow runs the same lint.

| Rule | Level | Catches |
| --- | --- | --- |
| `palette-colour` | error | Tailwind palette colours and black/white utilities |
| `arbitrary-text-size` | error | `text-[12px]`-style sizes |
| `local-age` | error | A local `function Age(` |
| `local-selected-style` | error | A call site restyling the selected tab or segment (`data-[state=on]:bg-…`) |
| `bare-toggle-group` | error | An app importing `toggle-group` instead of `SegmentedControl` |
| `local-status-map` | warning | A local value → `StatusTone` map |
| `phone-target` | error | A kit `button`, `select` or `switch` that lost its 44 px phone target, or an `input` or `textarea` that lost its phone height ([Phones](#phones)) |

A reviewed exception carries `ui-check: allow <rule>` on the same or the previous
line. Test and spec files are skipped. `phone-target` reads the kit's own sources, so
it runs in every app's lint.

## Layers

| Layer | Contents | Where |
| --- | --- | --- |
| Tokens | Surfaces (`background` canvas, `card` panel, `popover` raised, `sunken` inside a panel), elevation (`shadow-panel`, `shadow-raised`, `shadow-overlay`), type scale, layout widths (`max-w-reading`, `max-w-form`), motion durations, skins and palettes | [`src/styles/globals.css`](../../packages/ui/src/styles/globals.css) |
| Primitives | shadcn/ui on Radix, style `radix-nova` | [`components.json`](../../packages/ui/components.json), `src/components` |
| Product components | `Panel` (+ header, title, actions, content, footer), `DataTable`, `TreeTable`, `ComparisonTable` (finished figures side by side), `PropertyList`, `Freshness`, `RelativeTime`, `RowLink`, `RefLink`, `Status`, `DraftBar`, `InlineName`, `EmptyState`, `ErrorState`, `ErrorBoundary`, `RouteError`, `Pager`, `ViewsRail`, `PageTabs`, `ViewTabs`, `SegmentedControl`, `DurationPicker`, `ShellSearch`, `ShellClock`, `ShellAccountButton` (the Forge top bar), `WidgetCard` (+ header, title, subtitle, body, footer, tile, value), `StatTile` (one reading of a Stat; sized with `statFit`), [device controls](#device-controls) (`SwitchControl`, `NumberControl`, `SliderControl`, `ChoiceControl`, `ListControl`, `TextControl`, `ColorControl`), `RecordSheet`, `SummaryTiles`, `PageHeader`, `TabBar` (a phone's main screens), `CommandPalette`, `FilterBar`, `FilterSheet`, form fields, `Stepper`, `ChoiceCard`, `PermissionMatrix`, `Markdown`, `Thinking`, `Thread`, `TicketThread`, `Composer` (with `useMarkdownEditor` and `MarkdownToolbar`), workflow overview components | `src/components` |
| Templates | `CollectionPage`, `EntityPage`, `InboxPage`, `WorkspacePage`, `SettingsPage`; `useUrlState` keeps search, filters, view and page in the URL | `src/templates`, `src/hooks` |

`DataTable` (TanStack Table) follows Filament's table structure in every skin. Pages
describe columns, and the component draws, from the top:

1. **View tabs** above the card (`views`), with counts. A view's `tone` colours its count
   when those rows need attention. Counts must match the rows the tab opens, so ask the
   list's own API for them.
2. **The toolbar**, inside the card. On the left, **Bulk actions** while rows are selected
   and **Group by** with its order; on the right, the page's own buttons, search,
   **Filters** and **Columns**.
3. **Active filters**, a chip for each with a cross, and **Clear all**.
4. **The selection**: "3 devices selected", **Select all N** and **Clear selection**.
5. **The rows**: sortable headers, a box and a ⋯ menu per row, groups that fold and select
   together (`note` on a group adds a remark such as "2 offline"), subtotal and total
   rows, run separators for logs, skeleton rows, and empty and filtered-empty states.
6. **The footer**: which rows show out of how many, the page's `note`, the polling
   interval, rows per page and the pages. Cursor APIs without a total get "Load more".

`gallery` draws the rows as cards side by side, for things people know by how they look (the
first pages of reports). It is a choice, not the default: put a `ToolbarButton` in the toolbar
that switches it, and remember the choice. Search, sorting, paging and the row's menu stay.

`bulkActions` returns menu items (`DropdownMenuItem`), as `rowActions` does; when a limit
turns one off, say so in a `DropdownMenuLabel` under it. When a selection has one
action only, pass it as `bulkAction`, a button in place of the menu (Alerts: Acknowledge
selected). `exportName` adds Export CSV, which writes every selected row, those of other
pages as they were last loaded. A server table groups only the
page it received, and the footer says so. A filter with too many choices to list passes
its own picker as `control` (Devices: Place). A status that has a tab is left out of the
filters, so the same choice never shows twice.

On phones each row is a card that keeps the selection box and ⋯ menu, with "Select all"
above them. The search takes a row of its own, a Sort menu replaces the sortable headers,
filters open in a sheet, and Bulk actions moves to the selection row; a `bulkAction`
sticks to the bottom of the screen instead.

A record that people read one after another, such as an alert, opens in a `RecordSheet`
over its list instead of on a page of its own. The list keeps its filters and scroll
behind it, `current` marks the open row, and the arrows (or J and K) step through the
rows in the order `onOrder` reports, which follows Group by. Give the record its own address, so a link opens the list with the sheet over it,
and on phones show the record as a page. The sheet stands to the left of the docked
assistant and Help. A record with tabs or an editor stays an `EntityPage`.

`SummaryTiles` puts up to three or four figures over a list, each a link to the rows it
counts. Use them for what needs attention, and `views` for the parts of the list.

`TreeTable` is for a tree too large to load at once, such as the entity hierarchy:
the page passes a `useLevel` hook that loads one level (top level, or a row's
children) a page at a time from the query cache, so invalidating it refreshes the
tree. It is a WAI-ARIA treegrid: arrow keys move between rows, Right opens a row or
enters it, Left closes it or goes to its parent, Home and End jump, Enter selects.
Columns other than the first can hide on phones (`phoneHidden`). Search results
belong in a `DataTable` beside it, not inside the tree.

Toolbar buttons show only their icon at every width, each named by a tooltip and
its accessible name ("Filters, 2 active", "Sort: Device, ascending"),
with the active filter count on the Filters button's corner. A page's own `toolbar` buttons
use `ToolbarButton` from the same module, so the row reads as one set of icons; a
count follows the icon as its child (Devices: sources waiting in Discovery). A filter
whose default leaves rows out names that default with `anyLabel` (Devices: Lifecycle
"Not archived", with "All" last), and `note` says in the footer what the default view
hides and how to show it.

**Errors.** Each app's root route has `RouteError` as its `errorElement`, and each
layout wraps its `<Outlet />` in `ErrorBoundary` keyed on the pathname, so a page
that fails to render shows `ErrorState` while the navigation keeps working, and
leaving the page clears it. `reloadOnStaleChunks()` (`lib/stale-chunks`), called in
each app's entry, reloads once when a chunk from an older build fails to load after
a deploy; a second failure within 10 seconds shows "A new version is available"
instead of looping.

## Device controls

A device control is a Stat one can press: the same sunken tile, quiet name and large
figure, with one thing to touch. The portal's `ParameterControl` picks the control for a
profile parameter, and every place that sets a device value uses it: Controls panels, the
device's Control tab, **Set device state** and the automation step. A mobile app would
draw the same tiles from these rules and the same tokens.

**Anatomy of the tile** (`ControlTile`), from the top:

1. **Name**, `text-meta` in muted ink. It wraps and is never cut.
2. **Value**, once: a figure at 1.5 rem in the mono face with its unit small beside it, or
   words at 1.375 rem. It is always what the device last reported. A bar that holds the
   value (choice, list, text, colour) has no figure above it.
3. **The thing to touch**: a switch or a − and + beside the value, or a bar 2.25 rem (36 px)
   tall across the tile. Under 10.5 rem the switch or stepper goes below the value.
4. **One line** (`ControlNote`), only when there is something to say.
5. **More**, under a hairline: an override, how long one lasts, a question.

The tile has 2.5 spacing units of padding, corners of 0.6 × `--widget-radius` and the
`sunken` surface; tiles stand 0.5 rem apart. Bars and segments use `rounded-box`.

| Control | For | How it looks | When it sends |
| --- | --- | --- | --- |
| `SwitchControl` | On or off | The state's name, and a 52 × 30 px switch | At once |
| `NumberControl` | A number | The figure is the field; − and + (36 px on a phone) move it one step; the range stands under it | **Set** or Enter |
| `SliderControl` | A number with two ends (`display.widget: "slider"`) | The figure is a field too; under it a bar with a tinted fill and a 4 px grip | On letting go; typed or moved by keys: **Set** or Enter |
| `ChoiceControl` | Up to seven choices | Segments across the tile; the tinted one is the value | At once |
| `ListControl` | More choices | A bar that opens a list with search | At once |
| `TextControl` | Words | A bar with a pencil | **Set** or Enter |
| `ColorControl` | A colour | One bar filled with the colour, its code written on it in black or white, whichever reads better | **Set** or Enter |

**The colour picker.** Pressing the bar opens the tile: a popover that starts on the
tile's own edges, so the bar stays where it was and becomes the field for the code. Under it
are an area of saturation and brightness, a strip of hues and ten colours for one tap. On a
phone it is a sheet at the bottom, and the keyboard stays away until the code is tapped.
`ColorPicker` is another thing: it gives a chart series or a threshold a colour from the
palette.

**States.** A control never shows a value the device has not reported.

| State | What changes |
| --- | --- |
| Choosing | The choice replaces the figure and is underlined; "Now 21.5 °C" keeps the reported one in sight; **Cancel** and **Set**. Leaving the field keeps the choice and sends nothing |
| Waiting (`waiting`) | The reported value stays. "Setting to 80 %…" turns under it, a dashed mark on the bar or an outlined segment shows where it is going, and nothing can be pressed. The focus stays |
| Not set | A red mark and plain words: "Not set to 23 °C.", why, and how long ago |
| Offline (`off`) | The last value in muted ink and the touch part at half strength; a colour stays true. The reason is said once, beside the device's name |
| No permission (`view`) | The value, and nothing to touch |
| No reading | A dash, a dashed or hatched outline, and "No reading yet" |

`live` puts a control in a form that saves on its own: every change is handed over at once,
and there is no Set.

**Colour.** What is set is a tint of the brand (`--control-fill`); a filled `primary` stays
for the switch and for **Set**. Waiting is `info`, a failure `destructive`, both as a
mark or a line and never as coloured text.

**Hands, keys and voices.** Targets are 44 px on phones, with the bars' own `tap-target`.
A bar follows a finger sideways and lets the page scroll up and down past it, which sets
nothing. Each bar, and each of the two directions of the colour area, is a native range
input behind the drawing, so arrows, Page Up, Home and End work and a screen reader hears
the value with its unit, or the colour's name. Escape gives a choice up.

## Phones

The portal works on phones ([spec 033](../../specs/033-pwa-web-push/spec.md),
[portal on phones](../features/portal-on-phones.md)). Phone width is under 768 CSS px,
the `md` breakpoint and `useIsMobile()`. Every phone rule is written under `max-md:`
or behind `useIsMobile()`, so tablets, landscape phones and computers (768 px and up)
keep their layouts: change nothing at `md` and up for a phone fix.

- **Controls are drawn 36 px tall, and their targets are 44 px.** `Button`, `Toggle`,
  `SelectTrigger`, `SearchableSelect` and boxed tabs are 36 px tall (the `xs` button sizes
  28 px, and a segment 32 px in its 36 px track). `tap-target` puts an invisible box
  around them (their `before` box) that brings the target to 44 px, so a control never
  looks taller than its text needs. Don't clip one with `overflow-hidden`, and leave 8 px
  between controls stacked on each other, or their targets overlap. `Checkbox`,
  `RadioGroupItem` and `Switch` do the same with their `after` box.
- **Fields are 36 px.** An `Input` or `InputGroup` cannot carry such a box. It matches the
  buttons beside it, and its width makes it easy to tap. The sidebar's rows stay 44 px.
  Link buttons inside a sentence and `CopyText` are text targets and keep the line's
  height. A new interactive control does the same; the `phone-target` guardrail checks
  the kit's.
- **Links that stand on their own are 44 px too.** A link in a fact, a list line or a
  section header ("Show all") takes `link-target`, which grows its `after` box to 44 px
  on phones without moving text; a link that truncates takes `block-link-target`
  instead (its own padding, with a matching negative margin), because `truncate` clips
  an `after` box. `RowLink` already covers its card, `RefLink` carries `link-target`,
  and `ViewsRail` rows have a 44 px target. Links inside a sentence need neither.
  `expectPhoneFit` (`apps/portal/e2e/support/phone-fit.ts`) measures them.
- **Inputs are 16 px.** `Input` and `Textarea` use `text-base` below `md` (`md:text-sm`
  above), because iOS zooms the page into any field with smaller text.
- **Tab bar and menu.** The portal's phone shell ([spec 056](../../specs/056-phone-app/spec.md))
  is a `TabBar` along the bottom with the main screens, and a full-screen menu with
  everything else. Both read `apps/portal/src/shell/navigation.ts`, as the side menu and the
  search do: give a new destination a `tab`, a place in the `menu`, or `computer` when it is
  laid out for a computer. A test refuses one that is in neither.
- **One-row header.** `PageHeader` takes one row inside `PhoneBarContext`. A page passes
  the same props at every width. Without `back` it is a main screen: the title, the app's
  tools, the primary action as an icon, **More actions** and the menu button; `meta` is left
  out, so say it in the page too. With `back` it is an inner screen: back, the title, one
  action, **More actions**, and `meta` under them. The action in view is the primary
  `Button` (default variant) when there is one, else the first on an inner screen; the
  others go behind **More actions**, which also names icon-only actions and ends with
  what the app adds (**Help**). Choosing an action closes the list, unless it opens its
  own dialog or menu (`aria-haspopup`), which then opens above the list. Back leads to
  the screen before, and to `back.to` when there was none.
- **Without the context**, as in the admin app, `PageHeader` stays an app bar with the
  sidebar's button, and meta and actions on a row of their own.
- **The main task under the thumb.** A page's one main action on a phone (Acknowledge
  on an alert, a table's `bulkAction` once rows are chosen) sits in a full-width bar stuck
  to the bottom of the screen, as the primary button. Show it only while it can act. Every bar stuck to the
  bottom carries `data-sticky-bar`: two bars never stack, so the tab bar hides while one
  is on the page, and while the keyboard is open.
- **Lists people act on.** `PhoneList` draws a list in rows of three lines, in sections that each
  have a heading and load more of their own. A row (`PhoneRow`) has a mark with words for screen
  readers, a title, why it is there, where and since when, and one thing to do at the right
  (`end`); a refused action says so on its row (`problem`). Its tools go in the page's header
  through `phoneTools`: the icon of `usePhoneSearch` and `<DataFilterSheet icon>`, which takes the
  same filter definitions as `DataTable`. Sorting and **Select** go behind **More actions**;
  while selecting, `PhoneSelectBar` takes the header's place and a tap ticks a row. Alerts is the
  example. Other lists keep `DataTable`'s cards.
- **Pull to refresh.** The shell has one `PullToRefresh` for every page of the installed app. What
  follows the finger itself (a map, a slider, a handle) needs `touch-action: none` or
  `data-no-pull`, and a box that scrolls down keeps its own scrolling.
- **Filter sheet.** Lists put their filters in a bottom `FilterSheet` behind one
  **Filters** button with the active count: `DataTable` does it for its own filters,
  `CollectionPage` for its `filters` slot (with `activeFilterCount` and
  `onResetFilters`), and a page with its own toolbar uses `FilterSheet`
  directly. The sheet holds every filter the wider layout has.
- **Lists are cards.** `DataTable` shows a card per row: the `mobile: "title"` column,
  the `"badge"` column under it on every card, then the other columns as "Header value"
  lines unless `"hidden"` or empty. Give every column a `mobile` role. The toolbar puts
  the search on its own row (sort and columns alone share it) and shows its icons without frames; phones get no Group menu
  (cards are never grouped). Property lists read as label and value rows.
- **Full width.** Side panels (Help and Assistant, the sidebar) and the bell's list open
  the full width of the screen. A grid that holds long text uses a
  `minmax(0,1fr)` track below `md` (`InboxPage` does), so a long title truncates
  instead of widening the page. Content that cannot narrow (a wide table or chart)
  scrolls inside its own box; the page never scrolls sideways.
- **Sticky bars and toasts.** A bar stuck to the bottom carries `ref={keepToastsAbove}`
  and `data-sticky-bar`. A `Panel` that holds one clips (`max-md:overflow-clip`) rather
  than hiding overflow, or the bar cannot stick.
- **Safe areas.** The installed app draws under the notch and home indicator. With
  `standalone` on `<html>`, `globals.css` pads the page header, the phone sidebar,
  bottom sheets and `[data-sticky-bar]` by `env(safe-area-inset-*)`.
- **Large text.** Phone pages stay usable with text at 200%: let rows wrap, give flex
  and grid children `min-w-0`, and let status marks wrap.
- **Check it.** [`apps/portal/e2e/phone.spec.ts`](../../apps/portal/e2e/phone.spec.ts)
  checks each phone page at 320, 360 and 390 px and with text at 200%: no sideways
  scroll and no control with a target under 44 × 44 px (`expectPhoneFit`). Storybook's viewport menu
  has Phone (375 px), Small phone (320 px) and Computer (1280 px); kit components with
  phone rules have a phone story.

## Look and feel

- **Skins**: Forge (IBM Plex Sans with JetBrains Mono, the default,
  [ADR-073](../adr/ADR-073-forge-is-the-default-look.md)), Console (Geist), Instrument
  (IBM Plex) and Flight Deck (B612), with locally bundled fonts. Skin tokens set typography, spacing, row height and radius.
- **Theme**: dark by default, respecting the saved light/dark/system choice. Dark has
  two palettes on a `data-palette` attribute in the older skins: **Dusk** (default, soft blue-grey
  surfaces) and **Ink** (pure black). Skin and palette are pre-painted from
  `localStorage` in each app's `index.html`. Flight Deck keeps its own dark colours.
- **Forge** ([ADR-066](../adr/ADR-066-forge-look-and-shell.md)) is the redesign and
  the default. Its palettes are Graphite, Slate and Black
  (`data-forge-dark`) and Mist and White (`data-forge-light`). `--brand` colours what is
  selected, focused and the primary action; use `primary`, never the variable, in pages.
  From 768 px the spacing unit is 3.5 px, so write sizes with spacing utilities (`h-8`)
  rather than rem values, and give a page `md:p-(--page-gutter)`. Panels and cards use
  `rounded-panel`. `PageHeader` is the top bar: an app passes search, status and the
  account menu through `ShellBarContext` (`shell-bar.tsx`), from 768 px; phones have
  the same [tab bar and one-row header](#phones) in every skin. Shape that tokens cannot say is in `styles/forge.css`, or the
  `forge:` variant. Check a shell change in Console and in Forge.
- **Corners** are named by role, never by size. In Forge they are:

  | Class | Used for | Forge |
  | --- | --- | --- |
  | `rounded-xs` | a mark: status square, legend key, timeline segment | 2 px |
  | `rounded-sm`, `rounded-md` | a control or a row: button, field, menu item, count | 4 px |
  | `rounded-box` | a box inside a panel, a menu, a popover, a switcher, a tab | 6 px |
  | `rounded-panel` | a card on the page, a dialog, a box of tabs | 10 px |
  | `rounded-widget` | a dashboard widget; boxes inside it take 0.6 of it | 10 px |
  | `rounded-full` | an avatar, a badge, a switch | round |

  The portal and admin lint refuses other sizes (`corner-size`).
- **Control grammar**: text entry (Input, Textarea, InputGroup) is an inset field
  with a 3:1 border; pickers (Select, SearchableSelect) share that field plus a
  divided chevron; buttons are never inset (outline is a transparent frame);
  read-only inputs are dashed with muted text; `disabled` means "not allowed now",
  never "reference value". Labels mark optional fields, not required ones.
- **Navigation**: grouped sidebar (Monitor, Fleet, Build, Connect), a search button
  that opens the ⌘K command palette, and Tools and Settings in the footer. Page
  titles, actions and filter rows go in `PageHeader`.
- **Dashboard widgets** take their colours, corners and glow from the `--widget-*`
  variables in `tokens.css` (`--widget-ok`, `--widget-limit`, `--widget-critical`,
  `--widget-series-1..6`, `--widget-radius`, `--widget-glow`...), so a later palette,
  brand colour or corner setting re-values them without touching widgets. A widget
  reports its state with `useWidgetSignal`; only a critical reading is drawn, as a red
  frame and wash. Widget words stay short: a stale reading says "Stale" once, and the
  reason sits behind a warning icon's tooltip.
- **Motion**: 100–200 ms, respects `prefers-reduced-motion`, never animates geometry
  that charts measure. Dashboard grid geometry stays instant.

## Charts

All charts render through `EChart` in `@iot-os/charts` with the SVG renderer and a
theme bridge that resolves design tokens for each skin and theme. Build options
with the shared builders (`timeSeriesOption`, `timelineOption`, `gaugeOption`)
so dashboards and device pages behave the same. Dashboard widgets pass
`look: "widget"` (a band ring with a thin tick at each limit on gauges, whose values the page writes outside the ring, glowing lines
and a gradient under the first series on time series). Charts animate only their first
render. Storybook shows each builder under Components/Charts. Recharts is not a
dependency anywhere.

## After a kit change

A change to `packages/ui` or `packages/charts` affects both apps: rebuild `portal`
and `admin` and check both in the browser
([local setup](local-setup.md#rebuild-one-service)).
