# Research: Management Reports (Spec 046)

Read on `main` at `180b27b0`. The spec's
[survey](spec.md#survey-what-can-be-reused) lists what exists; this file records the choices.

## R1. Where a figure is calculated (FR-007 to FR-011)

**Finding.** [`comparison.go`](../../apps/api-go/domain/devices/comparison.go) already gives
every figure of FR-008 for one reading over two periods: the values, the difference, the
percentage, coverage and notes. Its HTTP operation allows 30 requests a minute for each
person, but the function behind it has no such limit, and the agent tool calls it directly.
The increase of a counter can be asked for in any time zone
([`measurements.go`](../../apps/api-go/domain/devices/measurements.go), `timezone`). The
comparison does not pass one, so each device's days start at its own midnight.

**Decision.** `domain/reports` asks one question at a time: `devices.ReadPeriod` answers one reading
over one period, with a time zone for the days, by the code a comparison reads with. A comparison's
own function would have joined two periods, and then an answer could not be used again when October
is first compared with and then the report's own month. The figures themselves come from one function,
`valueOf`, for the comparison, reports and answers about places. Items of a report that name the same
device, reading and limit share one read. Nothing about a figure is worked out again in
`domain/reports`, with three exceptions that the comparison does not have:

- `per_day` is the total divided by the days of the period. On an outage the comparison's
  average per bucket leaves days without a bucket out, and would then be too high.
- `share` is a time divided by the time the readings cover, never by the whole period.
- `cost` is the total multiplied by the price typed in, for both periods.

**Consequence.** The days of a report start at midnight in the report's zone, and those of a
device's own page in the device's zone. The two differ only when the zones do. **About the
data** then names the device, as the spec's edge case asks.

**Alternatives considered.**
- *Call the HTTP operation for each figure.* A report of 12 figures and 6 charts would use most
  of a minute's allowance.
- *Store daily totals as they arrive.* Faster, but a second source of figures that could
  disagree with the first, and it would not have a limit chosen later.

## R2. When it is calculated (FR-006, FR-042, SC-007)

**Finding.** A summary of 2.6 million readings took 8.5 seconds
([spec 045, R3](../045-unified-assistant/research.md#r3-where-a-comparison-is-calculated-fr-020-to-fr-024)),
and range reads stop after 25 seconds. A report may need a dozen. Queue workers are
containers of the API image, one for each queue.

**Decision.** A calculation is a row and a job. `report_calculations` holds what was asked and
the blocks that came back; the job runs on a new `reports` queue with its own
`reports-worker` (256 MB, one job at a time, two reads side by side). The portal asks for the
row until it is ready and shows each page as it arrives. A block whose question has not
changed is taken from the calculation before it, so moving a page or changing a limit reads
only what is new.

One worker is also the brake that FR-042 asks for: however many reports are open, the runtime
sees at most two report reads at once.

**Alternatives considered.**
- *Calculate in the request.* Long requests hold an API process, and two people opening large
  reports would compete with live pages.
- *Use `default-worker` or `assistant-worker`.* A slow report would hold up invoices or replies.
  The price of the separate worker is one more small container.

**Measured (PR 2, 2026-12-30)** with `tooling/verify-reports.mjs --measure` on a development computer,
from asking for the report to its last figure. Each has a total, a time above a limit, a comparison
and two trends, over the period and the one before.

| Report | Questions | Time | First answer after |
| --- | --- | --- | --- |
| A month of one device, a reading a minute | 5 | 1.4 s | 1.1 s |
| A month of ten devices, a reading every five minutes | 41 | 2.5 s | 1.1 s |
| A month of thirty devices, a reading every five minutes | 121 | 5.5 s | 1.1 s |
| A week of one device, a reading a second (nothing in the week before) | 5 | 6.0 s | 0.8 s |

The worker held at most 36 MB. With 29 messages a second arriving from the simulator, 95% of them
waited 4.7 ms to be stored while the reports ran and 7.2 ms without; the slowest one waited 0.3 s. A month of
a reading a second was not measured: 2.6 million readings took a summary 8.5 seconds (above), so
such a report takes several times as long, and goes on in a second job after 90 seconds.

## R3. What is issued is what was looked at (FR-004, FR-006)

**Finding.** Readings can arrive late. If issuing calculated again, the edition could hold
figures its author never saw.

**Decision.** Issuing calculates nothing. It takes the calculation the author looked at, named
in the request, and refuses when the draft has changed since. When the figures are more than
24 hours old, the dialog says so and offers to refresh them first.

## R4. What an edition keeps (FR-004, FR-005)

**Decision.** Two things, both fixed when it is issued:

1. **Its content**: one JSON document with every heading, text, figure, compared figure, chart
   point, axis, alert and note, by
   [the content contract](contracts/report-content.md). The portal's page, the agent tools and
   the presentation read this and nothing else.
2. **Its PDF**, as a file on the private disk beside a copy of the logo, with its SHA-256 on
   the row. A later release draws differently; an issued file must not change with it.

The private disk is part of a release's state, so its backup covers the files. If a file is
missing, the PDF is drawn again from the content, and the log says so.

**Alternatives considered.**
- *Draw the PDF from the content each time.* Smaller, but the document a manager received in
  November could look different in March.
- *The PDF in the database.* Would grow every database backup and copy.
- *Only the PDF.* Nothing for the portal's page, a phone, a screen reader or an agent.

## R5. Report, draft and versions (FR-002, FR-021, FR-024, FR-039)

**Decision.** The report holds what lasts: title, measures, groups, targets, pages. The draft holds
what belongs to a period: messages, texts, actions and chosen alerts. Both are saved together under one
revision number, so two people or a person and an agent cannot overwrite each other (409, as
dashboards do), and one step back undoes one save.

- A draft always follows its report; an issued edition has its own copy of everything.
- The editor saves by itself. Saves by one person within ten minutes become one version,
  otherwise typing would push out the 50 versions kept. A save by an agent or the assistant is
  always a version of its own.
- Several drafts may be open, one for each period, because a schedule must not wait for a
  person to finish the month before.

## R6. How charts reach the PDF (FR-029 to FR-031)

**Finding.** The spec compares four ways. A one-page trial with the library already used
(fpdf 0.12.0) held a line with a limit and a gap, bars for two periods, key figures and a
table. The file was 48 KB. Making it took about 10 ms and 17 MB of memory on an Apple M2 Max.

**Decision.** Draw them in the API
([ADR-072](../../docs/adr/ADR-072-report-charts-drawn-in-the-api.md)): `support/pdf` gains
line, bar, row and state charts, images, wide pages and page numbers. Drawing is fast enough to
happen in the request, so the preview is the real PDF.

Two drawings of one chart can drift. Three things hold them together: the content carries the
axis (lowest, highest, steps) and the gaps, so neither drawing works them out; one set of
fixtures feeds both; and the author looks at the PDF's own pages before issuing.

**Printing.** The compared period is drawn lighter and with a dashed outline, a limit is a
dashed line with its value beside it, and states have a pattern as well as a colour.

**Scripts.** The font has no Sinhala, Tamil, Devanagari, Thai or Chinese, and does not join
Arabic letters. `pdf.Missing` lists what cannot be printed, and issuing is refused with the
words named.

## R7. Showing the PDF before issuing (FR-006, FR-032)

**Decision.** The editor and the reader show the content as a page of the portal, with the
kit's components and the portal's charts, at the PDF's proportions. That is what a keyboard, a screen reader and a phone
use. **Preview PDF** opens the PDF's own pages in the browser's viewer, from a file the page
fetched with the person's session. Where a browser shows no PDF inside a page, as on most
phones, the button opens the file.

The portal forbids being framed (`frame-ancestors 'none'`). That should not stop it showing a
fetched file, but it is the first thing to try in PR 4. If it does, the preview opens in its
own tab.

**Outcome (PR 4, 2026-12-30, on the rebuilt stack).** Chrome 159 and Edge 159 show the fetched
file inside the page, in their own viewers. A browser that says it has no viewer
(`navigator.pdfViewerEnabled` is false) gets a sentence and **Open in its own tab**, which every
browser also has below the viewer. Safari and Firefox have not been tried yet.

**Alternative considered.** *pdf.js.* The same look in every browser, for a large new
dependency. Worth it only if the browsers' viewers disappoint.

## R8. Text, and numbers in text (FR-014, FR-018, FR-019, FR-027)

**Finding.** The assistant's check ([`figures.go`](../../apps/api-go/domain/assistant/figures.go))
finds numbers with a unit, allows for rounding and ways of writing them, and compares them with
what the tools returned. It lives in the assistant's package.

**Decision.** The matching moves to `support/figures` with its tests, unchanged, and three
callers use it:

| Text from | A number that matches nothing |
| --- | --- |
| The portal's assistant | Goes back to the model once. What still does not match is cut as a whole sentence, and the reply says so |
| An own agent | Is kept and marked. A person confirms or corrects it, or the edition cannot be issued |
| A person | Is theirs. No check |

- Every text keeps who wrote it. Once a person changes it, it is theirs.
- Text by the platform, the assistant or an agent remembers the calculation it was written
  from, so it is marked as outdated when a figure changes.
- **A cause nobody gave** is written as `[[Why did use rise on 12 November?]]`. The editor
  shows it as a question, and issuing is refused while one is left. It works the same for an
  agent, whose text has no other structure.

**The platform's summary** is built from fixed sentences in `summary.go`: what the report
covers, the biggest changes, time beyond limits, alerts, and what is missing. It says "more" or
"less", and "better" or "worse" only where the author said which way is better. With coverage
below 90% in either period, or an outage across an end of the period, it does neither.

## R9. Alerts of a period (FR-013)

**Finding.** The alert query filters by one device and by state, not by time or by several
devices. Alerts muted when they opened stay out of the inbox unless asked for.

**Decision.** `alertFilter` gains several devices and a range of `activated_at`, with an index
on `(organization_id, activated_at)`. A report counts what the inbox shows, without muted
alerts, and **Behind the figures** says how many were muted. Duration is counted up to the end of
the period for an alert that was still active. The agent tool `list_alerts` gains the same
range.

## R10. Permissions (FR-035 to FR-037)

**Decision.** `Report.view`, `Report.create` and `Report.manage`, with the meaning the
dashboard ones have, given to the built-in roles in the same way: Organization Admin all,
Moderator view and create, Member view. Custom roles get nothing until somebody chooses. The
migration stays inside the ceiling of restricted organizations.

Seeing devices is one permission for the whole organization today (`Device.view`), so
that is what a draft is checked against: without it a person sees the draft's text and no
figures. A calculation runs as a person and stops if they may no longer see devices. If access
to single devices comes one day, the check is in one function.

Until sharing exists (step 5), a report is open to its author and to people with
`Report.manage`.

## R11. Own agents (FR-022 to FR-028)

**Decision.** Three tools and one extended one
([contract](contracts/agent-tools.md)), under
[ADR-070](../../docs/adr/ADR-070-agents-save-report-drafts.md). `save_report` takes the
report as the editor would save it. Its schema has no field for a value, and an unknown field is
refused with a sentence that says where figures come from. It waits up to 20 seconds for the
calculation so that one call usually answers with the figures; after that the agent reads the
report again.

The notice of FR-028 is true for the tools of today, so it is a pull request of its own that can
go first.

**Alternative considered.** *A review by a person before an agent's draft exists*, as profiles
have. A report draft is already something a person must review and issue, so this would ask
twice.

## R12. The portal's assistant (FR-015 to FR-021)

**Decision.** One tool, `draft_report`, in the general subject, with the draft kept in
`assistant_proposals` as a dashboard draft is ([ADR-069](../../docs/adr/ADR-069-assistant-drafts-dashboards.md)).
The portal shows the draft's pages beside the conversation. Their figures come from a
calculation the portal asks for as the person, so they are shown even when the assistant may not
read them.

With reading data off, the tool's answer has no figure, state, alert or note about coverage, and
earlier editions' texts are left out. A recorded provider request proves it (SC-005).

The Laravel AI SDK is not needed. The tool is described the way today's tools are, so a later
move carries it along.

## R13. Schedule and sending (FR-040, FR-041, FR-043, SC-009)

**Finding.** A scheduled task killed while it held its lock once stopped every run for a day
([gotchas](../../docs/dev/gotchas.md)), so locks end inside the task's own interval. The
scheduler has little memory.

**Decision.** `reports:prepare` runs every minute and only finds what is due, creates the
draft and queues its calculation. What keeps it to once is the database, not the lock: a draft
is unique for its report, period and version. After an interruption every missed period is
prepared, oldest first, at most 12.

A sending is a row for each person and version, unique, written before the email is queued. The
`reports-worker` sends. An email that failed is tried again three times. One that may have been
sent is not repeated, and is shown as uncertain.

**Automatic sending** ([ADR-082](../../docs/adr/ADR-082-reports-may-send-themselves.md)) is decided
when the calculation of a scheduled draft ends, in the `reports-worker`, not in the scheduler. It
calls the same function that issues for a person, with no warning accepted, so a new block or
warning stops it without more code. Three checks are its own: coverage of the period below 90%, a
change by an agent or the assistant since a person last issued, and a draft that was already
there. The answer is written to the draft, so a job that runs twice neither sends nor tells twice.

**A daily report** covers one day in the report's zone, 23 or 25 hours long when the clock changes,
and is prepared the next morning. Monday to Friday is a choice of the days reported on, so Friday's
is ready on Saturday. A day is compared with the same weekday a week earlier unless the author
chooses otherwise, because a Monday beside a Sunday mostly shows the weekend. `per_day` is left out,
and use is drawn per hour. The reminder names all of a report's waiting drafts in one message.
Many reports are likely to be due at the same minute. The worker takes them one after another, so
the chosen time is when preparing starts; PR 12 measures 50 due together.

*Considered:* trying again when late readings arrive. A report that appears at an unexpected hour,
with figures that may still change, is worse than a notice; the author issues it with one click.

"First working day" means Monday to Friday. The platform knows no public holidays, and the
control says so.

## R14. PowerPoint (FR-033, FR-034)

**Decision.** PowerPoint with editable charts, from the content of an edition, one slide for each
page. The pull request starts with a trial, limited to two days: one file each for the chart kinds,
opened in PowerPoint and LibreOffice without a repair message. It compares writing the few XML
parts with `archive/zip` against the libraries found (licence, upkeep, size). A chart kind that
cannot be made editable becomes a picture. The outcome is recorded here.

**Outcome (2026-12-30).** We write the parts ourselves, in `apps/api-go/support/pptx`, with
`archive/zip` and no new dependency. Every chart kind is editable: bars, columns with a target or
limit line, lines over time, doughnut and pie, each with its workbook. Times in a state are
shapes, as PowerPoint has no such chart. The libraries, as found on that day:

| Library | Why not |
| --- | --- |
| unidoc/unioffice | A commercial licence, and a repository of 202 MB |
| djinn-soul/gopptx | Apache-2.0, public since February 2026, no one else uses it yet, seven direct dependencies |
| casibase/goppt | Apache-2.0, all of its history is of one day in April 2026 |
| mmonterroca/pptxgo | Calls itself early development |
| hurtener/pptx-go | Apache-2.0, public since May 2026, one star |

**Checked.** The seven example files and their 18 workbooks pass the ISO 29500 schemas and checks
of relationships, content types and charts. macOS Quick Look opens all of them. It draws a
doughnut as one part and runs horizontal bars from the bottom, though the files hold each part's
value and colour and the order from the top. **Open**: whether PowerPoint and LibreOffice draw
both as written (T106).

## R15. Limits (FR-042)

| What | Limit | Why |
| --- | --- | --- |
| Pages in a report | 20 | A review for a meeting has about five |
| Key figures on a page | 4 | They are read from the back of a room |
| Columns of a comparison | 4 | |
| Lines of a trend | 4 | |
| Devices | 30 | As a usage panel adds up today ([R16](#r16-several-devices-in-one-report-fr-008-fr-044-fr-045)) |
| Measures; readings in all | 6; 60 | What the runtime is asked for is each reading, for two periods |
| Groups; targets | 10; 40 | |
| Actions on a page | 10 | |
| Points in a chart | 400 for each reading and period | The comparison's limit |
| Reports in an organization | 200 | |
| Issued editions of a report | 260; a daily report 800 | Five years of weeks, or two years of days. Then a person deletes one |
| Open drafts of a report | 12 | The schedule pauses when it is reached, and the author is told |
| Versions of a report | 50 | As dashboards |
| Text on a page | 1,200 characters, a message 160 | It has to fit |
| Recipients of a report | 50 | |

They are constants in one file and stated in the feature guide. The refusal names the limit.
None is a plan limit.

## R16. Several devices in one report (FR-008, FR-044, FR-045)

**Finding.** The owner asked on 2026-12-30 to compare and combine devices in one report, and then
said that managers present it. Their question is about a plant, a line or an area, not a device.
The comparison takes at most four readings and adds nothing up. A usage panel and the assistant's
`total_usage` add up to 30 counters
([`totalusage.go`](../../apps/api-go/domain/devices/totalusage.go)).

**Decision.** Up to 30 devices the author names, in the first release.

- **Measures, groups and targets are named once** in the report, and pages point to them. A figure
  on the first page and the same one in the comparison cannot differ, a device is replaced in one
  place, and an AI has less to get wrong.
- **One question stays one reading over two periods**
  ([R1](#r1-where-a-figure-is-calculated-fr-007-to-fr-011)). Combining and ordering happen in
  `domain/devices/combined.go` on the answers, so a device's own figure is the same in its row, in its group, in
  the total and on its own page.
- **How devices combine follows from the figure**, and is not a setting
  ([data model](data-model.md#figures)). Times are added, not averaged: "4 h 10 min above the limit"
  over five stores is the sum, and the label names the five. Nothing is weighted by how many
  readings a device sent.
- **Use is added bucket by bucket**, which is right because every day of a report starts at
  midnight in the report's zone.
- **The meters are named one by one**, because the platform does not know that one of them
  measures the others too. A device in two groups would be counted twice, so it can be in one. The
  editor can add all devices of a place in one go; what is saved is the devices.
- **A device without readings** keeps its row. The combined figure then covers the others and
  carries the mark of low coverage.

**Cost.** 60 readings over two periods are at most 120 questions, two at a time. A job starts
nothing new after 90 seconds, and what it finished is kept, so a longer calculation goes on in a new job, behind
those already waiting, until it is done or was replaced. A report
of 30 devices and 60 readings took 5.5 seconds at a reading every five minutes ([R2](#r2-when-it-is-calculated-fr-006-fr-042-sc-007)).
SC-007 is for 10 devices.

**Alternatives considered.**
- *Ask the runtime for a total in one query.* Faster, but a second way to work out a figure. It
  can come later behind the same function if the measurement asks for it.
- *A group that follows a place of the hierarchy.* A device added to the place would change the next
  edition's total without anybody choosing it.

## R17. Pages and full screen (FR-002, FR-006, FR-048)

**Decision.** A page is 16 to 9, 13.33 by 7.5 inches, the size of a PowerPoint slide, so PR 14
writes the same page. The PDF has pages of that size; a printer fits them to A4 or Letter. Type in
the PDF is at least 11 points, which stays readable when A4 shrinks it by about an eighth.

Presenting is the reader's pages with the portal's frame taken away, through the browser's full
screen. Arrow keys, Page Up and Page Down (what a remote sends), Space, Home, End and Escape work.
The document is complete before it starts, so it needs no connection afterwards. A phone that has
no full screen for a page gets the stacked view.

**Alternatives considered.**
- *A4 pages, and slides made from them.* Two layouts for each component ([ADR-083](../../docs/adr/ADR-083-reports-are-pages-of-components.md)).
- *Several components on a page.* A page designer, with sizes to choose and test, and a heading that
  can no longer say one thing.

## R18. Targets, prices and actions (FR-046, FR-047)

**Decision.** They are typed into the report. A target belongs to a measure, a figure and a group, so
that the first page and the comparison use the same one, and to one length of period. A price is one
amount for each unit. Both stay for the next period; an issued edition keeps what it was issued
with.

Actions belong to a period's texts, not to the report, because they change each time. Open ones are
copied when the next period is prepared. Who is a name, not a member: many have no account, and
nothing is sent to them.

**Alternatives considered.** *A module for budgets, tariffs or tasks.* Each is a product of its own.
If one comes, a target or an action can point to it.

## R19. Shares as a doughnut or pie (FR-049)

**Decision.** Another way to draw a comparison, not a component of its own: the rows are the same
and only the drawing changes. The percentage stands on every slice of 8% or more, and outside the
ring beside a smaller one. The largest is first, clockwise from the top. The rows beside the chart
repeat each percentage with its value, so nothing depends on matching colours, also in black and
white. Percentages have one decimal, the same in both places, and are rounded so that they add up to
100 (the largest remainders are rounded up). A doughnut has the total in its middle.

It is offered only where the parts make a whole: figures that are added, none below zero, 2 to 12
rows. The smallest beyond eight are drawn as one slice, "Others", and stay in the rows. One without
readings is no slice: it is named, and the chart says "of the devices with readings".

**Alternative considered.** *A second chart kind for the dashboards at the same time.* Useful, but a
widget with its own editor and rules. It is not needed here.

## R20. Questions about places (FR-050 to FR-056)

**Finding.** "@" already offers devices and places, up to 10 in a message, and the server checks each
again ([`context.go`](../../apps/api-go/domain/assistant/context.go)). A place arrives as a name and a
UUID, without its type or path. With it the assistant can list devices and alerts, and nothing else.
`total_usage` takes 30 counters and `compare` four readings, and the instructions say that nothing else
can be ranked or averaged. No tool shows the hierarchy but `list_sites`, which has its top level.

**Decision.** Three tools for the assistant and own agents, and one function behind them that reports
use too ([contract](contracts/agent-tools.md#places-and-grouped-figures)):

- `list_places` shows the hierarchy, `find_readings` says which readings the devices of a place have,
  and `group_figures` answers finished figures for groups.
- **Three tools, because each answers what the next one needs.** One tool that takes a sentence would
  hide which reading and level were chosen, and the person could not correct it.
- **The combining moves from `domain/reports` to `domain/devices`** (`combined.go` of PR 2 is written
  there at once), so that a line has one total in a conversation, a report and an agent's answer.
- **A reading's own place counts before its device's**, which is how one channel of a meter belongs to a
  feeder. A place's coverage includes the members of a group, as for the device list. A device that
  comes in twice is counted once.
- **Main meters.** A counter at a place, with counters of the same unit at places below it, is set
  apart as `above_others`, with the difference, when it measured at least 90% of what they did in one
  of the periods. The 10% is for what meters are off by. The first run over the simulated plant showed
  why the place alone is not enough: a saw at a line, beside cells with meters of their own, went
  missing from its line's sum. One that measured less is in the sum, and a note names it. It is still a
  sign and not proof: an office meter hung at the plant that uses more than the lines looks the same.
  So nothing is dropped silently, and `count_together` adds it when the person says so.
- **The present place decides.** Placements have a history, and a period could be cut where a device
  moved. That is more reads and an answer that is harder to follow. The answer names what moved. It
  can be added later without changing the tools.
- **"Why" is two or three calls**, not a tool: compare the groups with the period before, then the
  same inside the group with the largest `part_of_change`. The instructions stop after three levels.

**Limits.** 10 places, devices or both; 30 groups in an answer, the rest together in one; 100 readings
over one period, or 50 when compared with another; 500 devices for the latest values and states, which
need no history. 45 seconds, as `total_usage` has.

**Measured** in PR 10 on the local stack, one counter for each device at a reading a minute, five times
each, through an agent's connection (`node tooling/verify-places.mjs --measure`, 6.5 million readings):

| Readings | November | November against October |
| --- | --- | --- |
| 30 | 2.0 to 2.5 s | 3.8 to 3.9 s |
| 50 | 3.3 to 3.5 s | 6.3 to 6.5 s |
| 100 | 6.1 to 7.0 s | refused |

SC-015 asks for 30 devices within 20 seconds, so the limits stay as they are. The model's own time comes
on top of these. The laptop's disk and four reads at a time set the pace; a busy server is slower.

**Alternatives considered.**
- *Raise the limit of `total_usage` and let the model group.* It would add up groups itself, or call the
  tool for each line and rank by eye.
- *Let the model write queries.* The strongest and the hardest to keep right: rules for gaps,
  counters that start again, units and permissions would all depend on the text it writes.
- *Keep totals for every place in the background.* Fast, but recalculated at each move, and it needs
  storage and rules for late readings. It becomes worthwhile when the limit is reached often.
- *A specification of its own.* The combining, the doughnut and the question set are this feature's. The
  step is released by itself all the same.
