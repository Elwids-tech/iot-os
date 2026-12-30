# Reports

A management report shows one week or one month of an organization's devices as finished
pages, for people who decide: figures against the period before and the targets, groups side
by side, alerts, actions and the decision that is asked for
([spec 046](../../specs/046-management-reports/spec.md),
[ADR-083](../adr/ADR-083-reports-are-pages-of-components.md)).

Code: API [`domain/reports`](../../apps/api-go/domain/reports) (definition:
[`definition.go`](../../apps/api-go/domain/reports/definition.go), figures:
[`figure.go`](../../apps/api-go/domain/reports/figure.go), pages:
[`compose.go`](../../apps/api-go/domain/reports/compose.go), PDF:
[`print.go`](../../apps/api-go/domain/reports/print.go)); portal
[`src/reports`](../../apps/portal/src/reports); charts
[`report.ts`](../../packages/charts/src/report.ts); contract
[`contracts/reports/v1`](../../contracts/reports/v1). Help:
[`resources/help/reports.md`](../../apps/api-go/resources/help/reports.md).

## Parts

- A **report** keeps what lasts from one period to the next: its measures (one reading of
  each of up to 30 devices, of one kind and unit), groups, targets and pages.
- An **edition** is one period of it, with its words, actions and chosen alerts. A **draft**
  follows the readings; an **issued** edition never changes.
- A **page** is one component: key figures, comparison (bars, doughnut or pie), trend, time in
  a state, alerts, text, actions and decision. The last page always says how complete the
  readings are.

## Making and editing

**Monitor → Reports → New report** asks for a purpose, a period and devices, and opens a draft
whose pages are filled in. Devices of one place start as one group. The menu item is shown to
people who may create or manage reports.

The editor saves by itself, 0.9 seconds after the last change
([`useDraft.ts`](../../apps/portal/src/reports/useDraft.ts)). A save names the revision it
started from: when someone else saved in between, nothing is overwritten and the editor offers
their version. A refused field is named with its page. A message left empty is written by the
platform from the figures, and is written again when they change.

**Devices and targets** holds what the pages are made from. Taking a device away takes its
target, its group when that is empty and, after asking, the pages that have nothing left to
show.

A doughnut or a pie needs one figure that adds up and 2 to 12 parts. Each part has its
percentage; small ones are drawn together as "Others" and keep their rows beside the chart.

## Figures

The `reports-worker` asks the runtime for each reading and period, two at a time; the draft
shows how far it is. The rules for coverage, gaps and use after an outage are those of the
devices' own pages. A star marks a figure that has a note on the last page. Days begin at
midnight in the report's time zone: its own, else the one its devices share, else the
organization's.

## Issuing, presenting and the PDF

**Issue…** first saves the draft, then lists what is in the way, each with a link to its page,
and what to know, which the person confirms having read. The API issues exactly the revision
and the figures that were on the screen, or refuses.

An issued edition keeps its figures, words and logo, whatever the retention of the readings
([ADR-071](../adr/ADR-071-issued-reports-outlive-readings.md)). It goes only when a person
deletes it or its report.

Screen, full screen and PDF draw the same content document, in which every text is ready to
print. **Present** loads everything before it starts, so it needs no connection; it answers to
the arrow keys, space, and Page Up and Page Down, which presenters' remotes send. A phone
stacks each page. The API draws the PDF itself
([ADR-072](../adr/ADR-072-report-charts-drawn-in-the-api.md)), A4 landscape. A browser that
shows no PDF inside a page gets a link to open it in its own tab.

## Access

| Permission | Allows |
| --- | --- |
| `Report.create` | make reports, and edit, issue and delete one's own |
| `Report.manage` | the same for every report of the organization |

Figures come from devices, so a person who may not see devices reads no draft. An issued
edition shows its figures to everyone who may open it.

## Later

Sharing a report with people, the next edition, schedules and email, drafts by the assistant
and by agents: the [tasks](../../specs/046-management-reports/tasks.md) have the order.
