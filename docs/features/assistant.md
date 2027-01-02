# Assistant and help

The portal has one assistant (spec 045). Its conversation is the same in two places:

- **Assistant**, the first row of the side menu, is a page of its own
  (`/organizations/{organization}/assistant/{conversation?}`): every conversation on the
  left with search, the open one in the middle and, while a data source is being set up,
  its steps on the right. A new conversation starts with the message box, what is going on
  in the organization (from the overview and the data sources' states, without AI) and tasks
  to start.
- **Ask**, in the workspace panel beside any page. The page header's **Assistant** opens it.
  The panel's other tabs are **This page** (the guide for the current screen) and **All
  guides**. It docks as a rail from 1280 px and opens as a sheet below that.

**Open full page** and **Dock** move the conversation between them with its draft, its files
and a reply still being written; one provider above both holds them
([`session.tsx`](../../apps/portal/src/assistant/session.tsx)). It also stays open from page
to page. A message written during a reply waits and is sent when the reply ends.

Nobody chooses an assistant. What the next message is about shows as chips in the message
box, and each can be left out: work the person started, the item open on the page, the
automation in the open editor (its unsaved draft goes along) or a recorded run or sample.
Before anything is asked, Ask offers work that fits the page and that the person may do
([`suggestions.ts`](../../apps/portal/src/assistant/suggestions.ts)), and the guide's
questions about the page. Pages start work with `useAssistantActions()`: `start` for a new
conversation, `continueHere` for the latest one about the page's own item.

### On a phone

The assistant is a tab of the bar at the bottom, and opens over other pages from **Ask why**
and **Ask the assistant**. Its header has **All conversations**, **New conversation** and, under
**More actions**, renaming and deleting. iOS lays the keyboard over the page instead of making
the page smaller, so the page and the panel follow the part that stays visible (`useVisiblePart`
in [`use-keyboard.ts`](../../packages/ui/src/hooks/use-keyboard.ts)), which keeps the message box
above the keyboard.

### What it sees of the page

Beside a page, the line above the message box says in words what goes with a message: the
item open on the page, what is ticked, the period and the filters. Opening it lists each part
with **Leave out**, and **Stop sharing this page**. Both last for the conversation: the server
keeps `share_page` with it and then ignores the page, whatever is sent.

### Naming things with @

Typing **@** in the message box, or its button, lists what the person can name: devices,
automations, dashboards, reports, places, device profiles, data sources and gateways, found by the
person's own directories ([`mentionable.ts`](../../apps/portal/src/assistant/mentionable.ts)).
The name goes into the text, and the item itself goes with the message, so two of the same
name are told apart. Up to 10 go with one message, also while the page is not shared.

A name has a tag, its text and outline in one colour, only while it stands for something that is really there
([`mentions.ts`](../../apps/portal/src/assistant/mentions.ts)). A name written out or pasted
becomes a tag once the directories know exactly one thing of that name; any other "@" stays
text, and so does a name that is changed. Backspace behind a tag takes all of it. In a sent
message the tag is a link to the item, and only what the server found for the person has one. The assistant gets kind, name and UUID and uses the item without
searching: it can report on it, compare several, put them on a dashboard, or open the
automation or data source to work on.

A page says what it shows with `usePageContext()`
([`pageContext.ts`](../../apps/portal/src/assistant/pageContext.ts)); a tab with a period of
its own adds to its page. The devices list, a device and its history, a gateway, alerts, a
dashboard, a data source and the telemetry viewer do so. Pass only what is on screen as names
and UUIDs, never what is typed into a form: the server looks each item up again with the
person's permissions, and drops what they may not see. While readings may not go to the AI
provider, the line leaves out alerts and filters, as the server does.

An answer that looked something up ends with **What this used**: the devices, the reading,
the period and how many values, never the values themselves.

### Questions about places

A person can ask about a plant, a line or a floor, and name it with "@". A tagged place goes to
the provider with its type, its path and how many devices are in it and below it
([`context.go`](../../apps/api-go/domain/assistant/context.go)). The assistant then works with
the same three tools as [agents](agents.md):

1. `find_readings` says what the devices there measure, also when two makes name energy
   differently. For what was used it takes a meter's plain energy or, where a meter tells the
   two directions apart, its import, all in one sum, and says so. It asks only when the question
   leaves open which reading is meant.
2. `group_figures` answers [finished figures for each group](devices.md#figures-for-groups),
   such as each line's use against the month before. The model adds up nothing itself.
3. `list_places` finds a place that is named in words, and the types that make a level.

For "why" it compares with the period before and asks again inside the place that changed the
most, at most three levels down. It says how many devices an answer covers, and names what is
not in it. While readings may not go to the AI provider, `list_places` and `find_readings` still
work, because they answer names only, and `group_figures` does not.

The call that carries the answer has a `title`, and its groups then stand below the text as bars,
a doughnut or a table ([`GroupsCard.tsx`](../../apps/portal/src/assistant/views/GroupsCard.tsx)).
They are kept as a view of the kind `groups`: what was asked, never a figure. The portal asks
again as the person who looks, with
[`POST measurements/groups`](devices.md#figures-for-groups), and once more with `opened` when they
open a group. When a place in it was archived, or the person may not see places or devices, only
the title is left. In the list that "@" opens, a place and a device show the path they are at, so
that two with one name can be told apart.

`tooling/verify-assistant-places.mjs` asks 20 questions about a plant whose figures are known
([testing](../dev/testing.md)). Each is a paid reply.

### Charts and comparisons

Asked to compare 2 to 4 devices or one device's periods, or for one reading's average, use or
running time over a period, the assistant calls `compare`: the
platform calculates every figure ([comparison](devices.md#comparing-readings)) and a reply
shows the chart and the table below its text, usually before the text is there. Asked what
several devices used together or which used the most, such as the energy of all meters, it
calls `total_usage`: the total of up to 30 counters and what each used, the largest first
([how](devices.md#what-many-counters-used)), with one stacked chart below the text.
`show_panel` shows one chart without giving the model its figures: up to 8 readings, or what
up to 30 counters used. Like `group_figures`, all three store a **view** (`assistant_views`): a dashboard panel or
a comparison, naming devices, readings and a period, never a reading. The portal reads again
as the person who looks ([`views`](../../apps/portal/src/assistant/views)), so a device they
may no longer open leaves only the title.

- A comparison's table sits under its chart and shares its period. The person can change the
  period, a counter's detail and the limit in place; that is not kept, and the card says what
  the answer above was about.
- A limit nobody wrote in the conversation is marked as the assistant's own.
- A total leaves out a main meter that has meters behind it in the list. Nothing stored says
  which meter that is, so the assistant goes by names and says which one it left out.
- The card's menu downloads the readings and the table as CSV, and opens the reading and
  period in the device's **Measurement history**
  (`/devices/{device}/history?parameter=…&from=…&to=…`).
- A difference reaches the model as a sentence that names both sides, never as a signed
  number: it turned percentages round ([why](../../specs/045-unified-assistant/research.md)).
  For the same reason the latest values and the stored points come with a line that says what
  they do not answer.
- **Figures are checked** ([`figures.go`](../../apps/api-go/domain/assistant/figures.go)). In
  a conversation that looked readings up, a number with a unit, a percentage, a duration or an
  age ("2 days old") must match one a tool returned or the person wrote, allowing for
  rounding. The model writes the answer again once when one does not. If it still does not
  match, the reply's `unconfirmed` names it and the portal says so below the text.

### Dashboards from the conversation

Asked for a dashboard, or for a change to one, the assistant **drafts** it. The person sees it
as it will look, with its readings, and saves or discards it, or asks for more
([ADR-069](../adr/ADR-069-assistant-drafts-dashboards.md)). The rules are the server's, in
[`dashboardtools.go`](../../apps/api-go/domain/assistant/dashboardtools.go) and
[`dashboardpanels.go`](../../apps/api-go/domain/assistant/dashboardpanels.go):

- It can set everything the panel editor can, on every kind of panel: readings and their
  names, decimals, scale, colours, colour ranges, state colours, texts, the item a panel is
  about, size and place, and the dashboard's name, period, refresh, folder and tags. A setting
  a kind of panel does not have is refused with the ones it has.
- The answer it gets names what really differs, panel by panel. It says only that, and the
  card lists the same.
- The card has **Preview**, **Save** and **Discard**, who can open the dashboard and what is
  **Not on the dashboard**. On the assistant's own page the draft stands beside the
  conversation from 1280 px, and changes there as the person asks for more. Between 1280 and
  1535 px the list of conversations then opens from its button. Controls on a draft send
  nothing.
- "Save it" in the chat saves a draft the person saw with an earlier answer. When others can
  open the dashboard only the button does, because it names them.
- The save makes the dashboards' own checks ([saving](dashboards.md)). If the dashboard, or
  who can open it, changed in the meantime, nothing is saved.
- Once saved, the card has **Open**, **Share** (the dashboard's own dialog) and, while the
  assistant's version is the latest, **Undo this change**, which restores the version before
  it. A new one is private, and opens on the period the conversation showed, or the last 6
  hours when it showed none.
- While the dashboard has unsaved edits on the person's screen, new, changed and removed
  panels join those (**Put into your draft**, with **Undo**), and the person saves them. Of a
  changed panel only what the assistant changed is taken.
- What no panel can do is counted without the person's words, and can become a feature
  request the person edits and sends.

### Reports from the conversation

Asked for a [report](reports.md), the assistant asks who it is for when the person did not say, and
drafts it with `draft_report`. It names readings and writes words; the platform calculates every
figure ([ADR-083](../adr/ADR-083-reports-are-pages-of-components.md)). The rules are in
[`reporttools.go`](../../apps/api-go/domain/assistant/reporttools.go) and
[`reports_prompt.txt`](../../apps/api-go/domain/assistant/reports_prompt.txt):

- The tools are offered only to a client that says `page_context.can_show: ["reports"]`, since a
  person has to see a draft to save it.
- Somebody who may only read reports gets `list_reports` and `get_report`: the assistant finds the
  ones shared with them and answers from an issued edition. With one shared to edit they can have
  changes drafted too.
- The card names the pages, or what a change really changes, with what is **Not in the report** and
  the sentences left out because nobody gave their number. The pages stand beside the conversation
  like a dashboard's draft, each with why its readers need it and what issuing will ask for.
- **Save report** makes the person's own draft, which only they and those who manage reports can
  open. If the report was saved in between, nothing is saved. Once saved, the card has **Open**,
  **Issue…** (the report's own dialog) and **Undo this change**. The assistant cannot issue, send,
  schedule or delete.
- A number in its text that is no figure of the pages and that the person did not write is refused
  once, then its sentence is cut. A cause is the person's to give: it asks, or leaves `[[a question]]`
  in the text, which stops issuing until it is answered.
- With reading data off it drafts the layout from names and units. The portal shows the figures; the
  model gets none.

`tooling/verify-assistant-reports.mjs` asks for 20 reports about a plant whose figures are known
([how to run it](../dev/testing.md)). Every request is a paid reply.

The platform works fully without AI. Guides and search always work; AI features
are off until configured.

Code: API [`domain/assistant`](../../apps/api-go/domain/assistant) (agents,
tools, runs) and [`domain/help`](../../apps/api-go/domain/help); portal
[`src/assistant`](../../apps/portal/src/assistant), [`src/help`](../../apps/portal/src/help);
guides [`resources/help`](../../apps/api-go/resources/help).

### Thresholds from the conversation

`read_thresholds` reads a profile's [thresholds](dashboards.md), and a device's own.
`propose_thresholds` proposes them for up to 20 readings of numbers, on/off and choice
kinds; counters' usage limits are not offered yet. Nothing is saved by the tool or by
saying yes: a card shows each range with its name and colour, what it is based on, what it
replaces and which devices it affects, and the person chooses **Save thresholds** or
**Discard**. Saving checks `Threshold.manage` and the revision that was read at that moment,
through the same rules as the editor; a set that changed meanwhile is refused and the
proposal withdrawn. For a tagged device whose profile has others, the person chooses the
device or the profile. A proposal keeps who is told and which ranges alert as they were.

The tools are offered in general, device profile and onboarding work
([`thresholdtools.go`](../../apps/api-go/domain/assistant/thresholdtools.go),
[`ThresholdsProposal.tsx`](../../apps/portal/src/assistant/content/ThresholdsProposal.tsx)).

### Shown on the page

A guide can hold tours: ordered steps, each with a page and a control on it. The assistant
offers one with `offer_tour`, by an id from a guide the person may read, and the guide itself
offers it too. **Show me** opens the page and marks each control in turn
([`tour.tsx`](../../apps/portal/src/help/tour.tsx),
[`guide-marker.tsx`](../../packages/ui/src/components/guide-marker.tsx)). The person does
every step: a tour never presses a control, fills a form or saves, and never pulls back
someone who leaves the page. A control that is not there leaves the written step with nothing
marked, and a step the person may not do names the permission.

A guide can also hold news. It waits under **New on this page** on the **This page** tab,
with its count, until the person opens or dismisses it, once per person
(`help_news_seen`), or until its last day. The rules both must meet are in the
[contract](../../specs/045-unified-assistant/contracts/guides.md); the portal's `lint` fails
when a tour names a control that no `data-guide` marks.

## Safety rules

These hold for every kind of work:

- **Authorization first.** Every endpoint checks the user, organization membership
  and the feature's permissions; tools re-check at execution time in the worker.
  Conversations are private to their creator and organization. A conversation holds
  subjects, and each subject's target is set once and never changes
  ([ADR-067](../adr/README.md)): a proposal belongs to a subject, so applying one cannot
  touch another. Losing access to one subject does not close the conversation.
- **Proposals, not writes.** The assistant prepares a proposal (with its base
  revision and content hash). A person reviews structured fields, a comparison,
  evidence, validation and read-only JSON, then applies it. Typing "yes" in the
  conversation does not approve anything. Stale or superseded proposals cannot be
  applied.
- **Never live actions.** No assistant tool publishes a profile, activates a
  device, deploys a workflow or adapter, changes broker settings or sends a device
  command.
- **Stored readings stay here until an administrator allows it**
  ([ADR-068](../adr/ADR-068-readings-to-the-ai-provider.md)). Looking up readings, states
  and alerts sends them to the AI provider, so each organization has a switch, off by
  default, for those who may update the organization (**Settings → AI apps → The portal's
  assistant**, which names the provider; `PUT readings`; audited as
  `assistant.readings_enabled` and `assistant.readings_disabled`). While it is off the tools
  answer `readings_off` before any query, `find_devices` leaves out presence and last seen,
  `get_device_health` gives only the names and units of the readings, so that a dashboard can
  still be drafted,
  and alerts and filters of the page stay out of the message. It is read at every call, so
  turning it off stops a reply under way. What a person hands over (files, samples, a run
  they ask about) is not covered.
- **Evidence is data.** Uploaded files, tool results and quoted text are treated
  as evidence, never instructions. Device credentials and secrets are never in the
  model context.

## Kinds of work

Each kind has its own prompt and tools:

| Kind | Needs | Tools |
| --- | --- | --- |
| `profile` | To view device profiles; each change its own permission | Read the profile schema and authorized profiles, sources and retained facts; ask structured questions; preview and validate a section; apply an approved section; offer a firmware starter card ([`profiletools.go`](../../apps/api-go/domain/assistant/profiletools.go)) |
| `automation` | `Workflow.manage` and automations enabled | Read the node registry, applied configurations, controllable settings and geofences; propose a compiler-validated graph ([`workflowtools.go`](../../apps/api-go/domain/assistant/workflowtools.go)) |
| `onboarding` | `Device.manage` and device adapters enabled | Ask how the device sends data and recommend the path; find adapters and profiles; propose reusing or creating an adapter; draft a missing profile with the profile tools; read samples; run Fetch now read-only; test decoder code; propose decoder, non-secret settings and fixtures; point to the next step; offer a firmware starter card ([`onboardingtools.go`](../../apps/api-go/domain/assistant/onboardingtools.go)) |
| `general` (`help` in stored conversations) | Nothing more | Search the approved guides the person may read; explain a captured sample ([`general.go`](../../apps/api-go/domain/assistant/general.go)); find devices and sites; and, where the organization allows it, read what needs attention, device health, alerts, past readings and ingestion diagnostics, compare readings, add up what counters used and show charts, with the same functions as the [agent tools](agents.md) ([`generaltools.go`](../../apps/api-go/domain/assistant/generaltools.go)) |

### One conversation over every kind of work

A conversation holds **subjects**: each profile, data source, automation or general
question it works on, with its own state and remembered messages. A message says where the
person is (`page_context`, with the page, its item and the rest above) and is answered this way:

- **The server chooses what it is about** ([`switching.go`](../../apps/api-go/domain/assistant/switching.go)):
  the work the person chose, the subject they answer, the automation in the open editor,
  what the conversation last worked on, the item open on the page, then a general question.
  A page's item is a hint: one the person may not open is ignored.
- **The model may change that once in a reply** with `switch_work`. The reply starts again
  with the other work's prompt and tools, within the same limits of cost and time.
- **Other work is told as text.** A subject gets the last six exchanges on the others,
  never their tool calls, and none of a subject the person may no longer use.
- **Evidence is read by the server**: an automation's execution, or a captured sample, with
  the person's permissions and without its raw bytes.

Each tool call of any assistant leaves a row in `assistant_activity`
([`activity.go`](../../apps/api-go/domain/assistant/activity.go)): the tool, up to 20 UUIDs
it named, how it ended and how long it took, never its arguments or its answer. Rows are
kept as long as those of people's own agents (`IOT_AGENTS_ACTIVITY_DAYS`).

Asked for firmware ("ESP32 firmware for the water meter") in profile or onboarding work,
it confirms only what it cannot infer (the profile, the target, and whether the
device connects directly or behind a gateway) and calls `offer_firmware`
([`domain/firmware/assistant.go`](../../apps/api-go/domain/firmware/assistant.go),
spec 027 US5). It checks `DeviceProfile.view`, a published revision and the target's
roles, stores `onboarding_state.firmware_offer` and returns names only. The card's
**Download starter** posts `firmware/starters` with the person's own session, and shows
only while the assistant is enabled. Connection settings and full kits are never
offered: the assistant sends the person to the device's or gateway's Firmware.

The telemetry viewer's **AI troubleshoot** starts a conversation about one captured sample
([devices](devices.md#telemetry-viewer)). It needs no guides, so it answers with
answers about the portal switched off too.

### Device onboarding

Onboarding works for any device
([`onboardingreply.go`](../../apps/api-go/domain/assistant/onboardingreply.go)). It starts
from **Ask the assistant** on Add device, or from the assistant's own page. On an adapter's
page the assistant opens on that adapter's latest conversation. A question about something
else in between leaves its questions, proposals and memory as they were. It asks how the device sends data, with choices, then recommends a path:

- **Direct** (the device speaks Sparkplug B) or **gateway**: it explains and opens
  **Add device** in that mode. It creates nothing.
- **Adapter**: it picks the source (devices publish to the tenant broker, vendor MQTT
  broker, webhook, or polling a vendor API), reuses an adapter that fits or proposes a
  new draft, and drafts the device profile in the same conversation when none fits.

On an adapter it reads captured samples and attached documents, may run **Fetch now**
itself (read-only, within the adapter's 6-a-minute limit), tests decoder code against
samples, and proposes one change at a time: decoder, non-secret source settings and
fixtures together. A proposal is a card in the chat; **Review** opens its code,
settings and samples beside the current draft. Applying a proposal saves one draft
revision, and applying a new adapter opens its workbench beside the panel. A change is
pinned to the draft revision it was made against: once the draft moves on (a save, or
another applied proposal), its card says so and Apply turns off. **Make it for the
current draft** on the card makes the same change again against today's draft and
retires the old card; the assistant does the same with its `repropose` action, since
it sees each pending card and whether it is outdated. **Dismiss** stays on, and
**Dismiss outdated proposals** clears several at once. Dismissing an outdated change
does not ask the assistant to reply (dismissing a current one does).

An adapter keeps at most 10 sample fixtures. The assistant sees every saved sample by
number (topic and the start of its payload). A change that would take the adapter past
10 is refused before it is shown; the assistant then proposes the same change with
`remove_fixtures`, swapping out saved samples the new ones make redundant, and the card
and **Review** list both what is added and what is removed. Applying the card is the
person's approval. Samples carried over from an inline test that would not fit are left
out instead. A decoder is proposed only after that exact code passed a test in the
conversation. Proposals have no admin action: the person decides each one. Credentials and
webhook secrets go in the form, never the chat; the assistant never sees them and
does not repeat text that looks like one. Running the gating test, deploying,
activating devices and resetting a cursor stay with the person; the assistant offers
a button to the step instead. Existing adapter conversations continue as onboarding
conversations (`scope=adapter` is accepted as an alias for one release).

For OPC UA servers (spec 038 US5, FR-044) it sees the organization's saved connections
(name, address and state, never secrets) and has three more actions, each re-checking
`Device.manage`: `opcua_browse` lists a folder of a connection's tree or searches below
it, `opcua_read` reads up to 50 current values with their quality, both held to the
connection's browse rate and trimmed to the context limit, and
`propose_point_map` proposes collecting points, as a change to the bound OPC UA data
source or as a new data source for a published device type. The map is checked like a
saved one (the contract, the device type's readings, the organization's point limit)
before the card is shown, and the card lists the equipment and readings with what
changes. Applying it saves a draft; the review check against the server, deploying
and activating stay with the person. It has no action to accept a certificate, see a
secret, deploy or activate.

### Device profiles

Describe the device, paste sample data or attach documentation. The assistant asks
required questions first (up to three at a time, with suggestions, free text, "I
don't know yet" and "Skip for now"), keeps extracted facts with their provenance,
and prepares one section at a time: identity, parameters, groups or calculations.
**Review section** opens the proposal; edited fields are revalidated into a new
proposal. **Save this section** applies the exact reviewed proposal to the draft,
atomically and idempotently. It is blocked while a form on the page has unsaved
changes. Publishing stays in the normal publication flow.

Files: PDF (including scans), PNG, JPEG, WebP, text, Markdown, JSON and CSV; 10 MiB
per file, five per message, 25 MiB combined, 100 PDF pages. Files are private,
served through authorized downloads, and kept until the creator deletes the
conversation.

### Automations

Requires `Workflow.manage` and the organization's DAG automation preview. Each
request includes the current graph, unsaved edits included. The result is a
**Review proposed workflow** card; **Use this draft** only changes the editor's
local, undoable graph. Away from the editor the card says **Open in the editor**, which
opens the automation with the proposal in its draft. If the editor changed meanwhile, the old proposal cannot
replace it. Command settings in a proposal need `Device.command`. Geofence geometry
is copied into the node, so later boundary edits do not update it. A draft can be as
large as a workflow (262,144 characters). The model sees each geometry as a reference
with its point count and bounds, which the server swaps back for the draft's
coordinates when it validates a proposal, and at most 30,000 characters of draft
(`maxDraftCharacters`). Other limits: six recent exchanges, no file uploads.

The editor keeps a binding to the configuration it was saved with, but a proposal must
use each device's current configuration. The assistant is told which draft bindings are
outdated, and a preview with one names the binding role, so the model refreshes it from
the device first. A draft whose device was deleted is refused with the binding's role;
rebind it in the editor.

Models copy values loosely, so the preview completes bindings the way the editor writes
them (`completedBindings` in [`workflowagent.go`](../../apps/api-go/domain/assistant/workflowagent.go)):
whole numbers sent as `"1"` or `1.0` become integers, UUIDs are lower-cased, a missing
configuration and generation become the device's applied ones (only when what is present
matches them), and a missing `fresh_seconds` takes 120 s. That is too short for a
device fed by a polling adapter ([automation](automation.md#semantics)). An outdated binding's
message shows what the draft had beside the current values, because the model sometimes
mistypes a character of a UUID. The runtime compiler names the binding field it rejects.
Refused tool calls are logged as "Automation assistant tool refused" with their messages.

"Email me when…" is the most common request. There is no email node: the assistant builds
one `action.alert.v1` whose condition clears (a hysteresis for "and again when it drops
below…"), and recipients are chosen in the automation's notification settings. The editor
links there as **Alert email** once a saved draft raises alerts, and so does the activation
review.

**Explain this execution** (inside an evaluation on the Execution tab) starts a conversation on one
recorded evaluation, or goes back to the one that explained it. Later questions stay about
it until its chip is taken out of the message box. The server fetches the evidence through the authorized
timeline API and stores a snapshot with the run; client-supplied facts are never
trusted. Citations open the exact step, action or evaluation. Evidence over 60,000
characters is refused rather than trimmed.

### Help

Guides are Markdown files with JSON front matter in
[`resources/help`](../../apps/api-go/resources/help) (`slug`, `title`,
`section`, `contexts`, `required_capabilities`, integer `revision`, suggested
questions) and fixed headings (Purpose, Before you start, Steps, Expected result,
Troubleshooting, Related guides). Page contexts map to guides in
[`contexts.json`](../../apps/api-go/resources/help/contexts.json) and the page header's
`helpContext`. When you change user-facing behaviour, update the guide in the same
change and bump its revision; the tests
([`help_test.go`](../../apps/api-go/tests/feature/help_test.go)) load the whole library, and
loading refuses a guide with missing metadata or headings.

**Write a tour** when a guide's steps are easier seen than read. In the guide's front matter:

1. Add it to `tours` with an `id`, a `title` and up to 8 `steps`. Each step names a `page`
   (a key of `contexts.json`), a `control`, the `text` a person reads, and what ends it:
   `done` is `click`, `visit` (the next step's page opens) or `manual` (they choose **Next**).
   Give a step `required_capabilities` when not everyone who reads the guide may do it.
2. Mark each control with `data-guide="…"` in the portal. Mark something small: the text
   stands beside it and should not cover what the person needs next.
3. Keep the written steps in the guide too. They are what stays when a control is missing.
4. A page a tour opens needs an address in `pageAddress`
   ([`context.ts`](../../apps/portal/src/help/context.ts)); its test fails without one.

**Write news** when a page gains something people should know: add it to `news` in the guide
that explains it, with an `id` that starts with the month, a `title`, a `text`, the `contexts`
where it shows, an `until` date, and a `tour` if there is one. Keep it to what a person can now
do. Bump the revision for either.

AI answers (**Answers about the portal** on the admin app's
[Platform features](platform-settings.md) page, plus the assistant settings below) come from the
general assistant. It searches the approved excerpts, filtered by the viewer's
capabilities, and writes the ones it used into its answer as marks the server takes out and
returns as citations. An answer that names only excerpts it was not given is not shown.
With that switch off, questions about the portal are not answered; other work is.

## Configuration and cost

The provider is OpenAI or Anthropic. Super administrators choose it in the admin app
(**AI assistant**, spec 010): the provider and model, an API key per provider, and the
daily and per-reply limits, with a **Test connection** button that sends one short
request without saving. Saved settings apply to the next reply, with no restart.
Keys are stored encrypted with the application key, are never returned (only their
last four characters), and are redacted from provider errors and logs. Every change
records an `assistant.settings.updated` or `assistant.provider_key.removed` audit
event without the key.

Until something is saved, the server environment applies. Configure it on the server
only (the root `.env` for Compose); never in a `VITE_`
variable:

```dotenv
IOT_ASSISTANT_ENABLED=true
IOT_ASSISTANT_PROVIDER=openai        # or anthropic
IOT_ASSISTANT_MODEL=                 # empty: the provider's default model
OPENAI_API_KEY=...
OPENAI_STORE=false
ANTHROPIC_API_KEY=
IOT_ASSISTANT_DAILY_BUDGET_USD=5.00
IOT_ASSISTANT_RUN_BUDGET_USD=0.25
IOT_HELP_AI_ENABLED=false
```

A super administrator turns the assistant, and its answers about the portal, on or off in
the admin app under [Platform features](platform-settings.md). `IOT_ASSISTANT_ENABLED` and
`IOT_HELP_AI_ENABLED` are the starting values, used until one is saved there. Saved keys
fall back to the environment key when removed, and the active provider's only key cannot be
removed.

- The selectable models and their prices per million tokens are listed in
  [`catalogue.go`](../../apps/api-go/domain/assistant/catalogue.go): OpenAI GPT-5.4 mini,
  and Anthropic Claude Opus 5.5 (the Anthropic default), Sonnet 5.5 and Haiku 5.5.
  Adding a model means adding it there with its prices. Each run is priced with the
  model that served it; a model set in `IOT_ASSISTANT_MODEL` that is not listed is
  priced at the provider's most expensive listed model.
- Requests to Anthropic mark the end of the instructions and of the conversation so far, so
  the provider keeps them for five minutes; what it kept is charged at its own price. The
  general assistant's instructions and tools are the same bytes for everybody: what changes
  (the time, the page, other work) goes in the last message. OpenAI's cached input is
  charged at the full price until that price is checked.
- A reply's cost is checked after each step. Past 70% of the per-reply limit, or of its
  time, the model is told to answer with what it has and say what it left out.
- Each agent sends only its provider's request options: OpenAI gets low reasoning
  effort, no parallel tool calls and `store=false`; Anthropic gets effort `low`,
  no parallel tool use and room for thinking tokens (`max_tokens` 8000).
- Runs go through the `assistant` queue and `assistant-worker`
  (one attempt, 120 s timeout; a reply stops after 105 s, keeps what it wrote and says that
  it ran out of time), with idempotency keys, cancellation and
  recovery of stuck reservations (`assistant:recover`, scheduled every
  minute).
- The general assistant's answer is what it writes after its last tool. Text before a tool
  is left out: a line the model wrote to itself ("same profile, so check the other"), or an
  answer it writes again afterwards. A step's first line, up to 300 characters, is therefore
  held until what follows it is known; a longer text is streamed at once, and stays on the
  screen until the last version replaces it. When nothing follows, or the reply breaks off,
  an answer written before a tool that is not a lookup, or already streamed, is kept
  (`settle` in `replies.go`).
- A step the provider was too busy for is sent once more after two seconds, unless the person
  has already read some of it (`streamStep`).
- The server reserves the per-reply limit before queueing and records reported usage
  afterwards. These are **application guards, not provider billing caps**; keep
  provider-side limits. A reply that fails or is cancelled is charged for the steps it had;
  unknown usage is charged at the reservation.
  The budget is one shared daily allowance, not per organization.
- `store=false` disables OpenAI Responses API storage; it does not imply zero provider
  retention. Selected content is sent to the provider, and the portal names it.

A person's own AI agent does not use these assistants: it connects at `/mcp`. It gets the
same tools, and what it proposes waits in a conversation here, marked as the agent's
([agents](agents.md#the-assistants-tools)). The assistant does not go on after a decision
on it.

## API

`/api/v1/organizations/{organization}/assistant`: `settings`
(`?scope=all` says which kinds of work the person may do, and `readings`: whether stored
readings may be looked up and whether they may change it); `readings` (`PUT {enabled}`); `conversations` (`?scope=all`
lists and searches every kind; create with `starts_with`, read, rename, delete); `conversations/{c}/messages`, `events`
(cursor-based stream), `sources` (upload and download), `proposals` and
`proposals/{p}/decision`, `runs/{r}/cancel`.
`/api/v1/organizations/{organization}/help`: `page?context=`, `articles?query=`,
`articles/{slug}`.
`settings` includes `provider` (`id`, `label`).

A message may say what the page shows in `page_context`: the open item, up to 20 selected
ones, the period, up to 10 filters and up to 10 things the person added (`mentions`). The
browser sends UUIDs; [`context.go`](../../apps/api-go/domain/assistant/context.go) looks each
up as the person, adds its name and drops what they may not open. While the conversation's
`share_page` is false, only the page's key and the mentions are used. A reply's `used` lists
what it looked up (devices, reading, period, how many values), never a value. A
conversation's `views` are its charts and tables; the event `view` says one is ready.
`/api/v1/admin/assistant-settings` (super administrators): `GET`, `PUT` (with
`revision`; 409 when stale), `DELETE keys/{provider}`, `POST test` (6 a minute).
