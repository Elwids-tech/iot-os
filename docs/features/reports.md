# Reports

A management report shows a period of an organization's devices as finished
pages, for people who decide: figures against an earlier period and the targets, groups side
by side, alerts, actions and the decision that is asked for
([spec 046](../../specs/046-management-reports/spec.md),
[ADR-083](../adr/ADR-083-reports-are-pages-of-components.md)).

Code: API [`domain/reports`](../../apps/api-go/domain/reports) (definition:
[`definition.go`](../../apps/api-go/domain/reports/definition.go), figures:
[`figure.go`](../../apps/api-go/domain/reports/figure.go), pages:
[`compose.go`](../../apps/api-go/domain/reports/compose.go), PDF:
[`print.go`](../../apps/api-go/domain/reports/print.go), PowerPoint:
[`presentation.go`](../../apps/api-go/domain/reports/presentation.go) and
[`support/pptx`](../../apps/api-go/support/pptx)); portal
[`src/reports`](../../apps/portal/src/reports); charts
[`report.ts`](../../packages/charts/src/report.ts); contract
[`contracts/reports/v1`](../../contracts/reports/v1). Help:
[`resources/help/reports.md`](../../apps/api-go/resources/help/reports.md).

## Parts

- A **report** keeps what lasts from one period to the next: its measures (one reading of
  each of up to 30 devices, of one kind and unit), groups, targets and pages.
- An **edition** is one period of it, a day, week, month, quarter, year or chosen dates of up to 366
  days, with its words, actions and chosen alerts. A **draft**
  follows the readings; an **issued** edition never changes.
- A **page** is one component: key figures, comparison (bars, doughnut or pie), trend, time in
  a state, alerts, text, actions and decision. The last page always says how complete the
  readings are.

## Making and editing

**Monitor → Reports → New report** asks for a purpose, a period and devices, and opens a draft
whose pages are filled in. Devices of one place start as one group. The menu item is shown to
everyone who may see reports.

**Show first pages** in the list shows each report by its first page: the draft for a person who
may change it, else the latest issued edition. The browser remembers the choice. Each page is
loaded when its card comes near the screen, which is why the list is the default.

The editor saves by itself, 0.9 seconds after the last change
([`useDraft.ts`](../../apps/portal/src/reports/useDraft.ts)). A save names the revision it
started from: when someone else saved in between, nothing is overwritten and the editor offers
their version. A refused field is named with its page. A message left empty is written by the
platform from the figures, and is written again when they change.

The editor has three parts
([`ReportEditor.tsx`](../../apps/portal/src/reports/ReportEditor.tsx)). On the left are the pages,
small, to open one or drag it to another place; the page about the data stays last. In the middle
is the page as it will be, with its message and explanation under it: pressing the words on the
page goes to their field. On the right are the settings of the page and of the report. Narrower
screens put the settings under the page, and a phone has a list of the pages in place of the
pictures. The pictures are the real pages made small
([`PageThumb.tsx`](../../apps/portal/src/reports/pages/PageThumb.tsx)), drawn once they come near
the screen.

**Devices and targets** holds what the pages are made from. Taking a device away takes its
target, its group when that is empty and, after asking, the pages that have nothing left to
show.

A doughnut or a pie needs one figure that adds up and 2 to 12 parts. Each part has its
percentage; small ones are drawn together as "Others" and keep their rows beside the chart.

The time several devices spent above a limit or in a state is added up, and can be longer than
the period. The figure's name and the platform's sentences say so: "for 30 d 10 h added up over
2 devices".

## The next period

**Prepare November 2026** stands on a report whose latest edition is issued and whose next period
is over; the menu prepares any other period, once
([`preparing.go`](../../apps/api-go/domain/reports/preparing.go),
[`NextEdition.tsx`](../../apps/portal/src/reports/NextEdition.tsx)). The new draft has the report's
pages, groups and targets, and the actions that are not done. Other words are never copied: what was
written for the period before stands beside each empty field. The assistant and agents prepare a
period too, by saving the report with its dates.

## A schedule

**Schedule…** has the draft of each period prepared by itself. A person reviews and issues it, or has
it [sent without review](#sent-without-review) ([`schedule.go`](../../apps/api-go/domain/reports/schedule.go),
[`ScheduleDialog.tsx`](../../apps/portal/src/reports/ScheduleDialog.tsx)).

- **The day** is the first day or the first working day after the period, or up to ten working days
  before a meeting such as the second Thursday, and never before the period is over. A daily report
  covers every day or Monday to Friday, each prepared on the day after. Working days are Monday to
  Friday: the platform knows no public holidays, and the dialog says so. The time is that of the
  report's zone, and the dialog lists the next three before anything is saved.
- **`reports:prepare`** runs every minute ([`due.go`](../../apps/api-go/domain/reports/due.go)). It
  makes the draft and queues its figures, which the `reports-worker` reads. Making the draft and
  moving the schedule on are one transaction that holds the report, so a second scheduler or a
  restart neither repeats a period nor leaves one out. What was missed is prepared oldest first. A
  draft somebody began while the period was under way is kept, and its figures are read again.
- **As whom:** it is prepared as whoever saved the schedule last. When they left, or may no longer see
  devices or change the report, it pauses. It also pauses when 12 drafts of the report wait. Saving
  it again starts it with the next day that comes.
- **Email** ([`notices.go`](../../apps/api-go/domain/reports/notices.go)): that a draft is ready, once
  its figures are there; one reminder after three days, which names all that wait; and that a
  schedule paused, to its owner, or to people who manage reports when the owner is gone. No email
  has a figure in it. **Settings → My notifications** switches them off.

The assistant and agents see when the next draft comes and cannot change it.

## Sent by email

**Who gets it by email…** holds up to 50 people of a report, chosen by its author and people who manage
reports ([`recipients.go`](../../apps/api-go/domain/reports/recipients.go),
[`RecipientsDialog.tsx`](../../apps/portal/src/reports/RecipientsDialog.tsx)). **Issue** offers to send
the edition, and **Send by email…** on an issued one sends it and shows each result
([`sending.go`](../../apps/api-go/domain/reports/sending.go),
[`SendDialog.tsx`](../../apps/portal/src/reports/SendDialog.tsx)).

- A **member** gets a link, and nothing of what the report says. They must be able to open the report
  at that moment; report emails follow **Settings → My notifications**, and **Stop emails** in the
  report's menu stops one report.
- **Somebody without an account** gets the PDF, and only while the organization allows it under
  **Settings → General** (off by default, for people who may update the organization). A link in the
  email opens a page that stops the emails after a click: mail programs open links by themselves.
- **Once for each person and version.** A row for each is written before its email is queued. The job
  notes that it begins before it sends. When a worker stops in between, or the mail server does not
  answer in time, the result is "May have been sent" and the email is not repeated. An email that was
  refused is tried three times, and again when somebody sends the edition again. One that waits while a
  correction is issued, or its reader is taken off the list, does not go out.

## Sent without review

**Send it without review** in the schedule issues and sends an edition when its figures are read
([`automatic.go`](../../apps/api-go/domain/reports/automatic.go),
[ADR-082](../adr/ADR-082-reports-may-send-themselves.md)). It can be chosen once a person has issued an
edition. The edition has the platform's figures and sentences, no explanations, no actions, and pages
without content are left out. It is issued in the name of the schedule's owner, and its last page,
its line in the portal and the activity log say that nobody reviewed it.

It goes through the same function as a person's, which accepts no warning here. It waits as a draft,
with the reason on it and in the list and one email to the owner, when:

- anything would stop or warn a person who issues it;
- a reading covers less than 90% of the period;
- an AI changed the report after a person last issued it;
- somebody had begun the draft, or written in it;
- no edition is left that a person issued;
- it is about an earlier period than the latest after an interruption.

No agent and no assistant can choose who gets a report, send it or turn this on.

## What it is compared with

A report is compared with the period before, the same period a year earlier, or nothing. A report of
a day is compared with the same weekday a week earlier, unless its author chooses otherwise. Totals of
periods of different lengths also show their use a day, and the summary says which is longer. A
target holds for the length it was typed for and is asked again for another. Times above, below or
in a state have targets too. Lines of use by the
week stand side by side by their week in the period, since weeks begin on Monday.

Readings of the period before may no longer be kept. Each issued edition keeps the answers its own
figures were made from, so the next one compares with those, marked, as long as the reading, limit,
period, zone and way of calculating are the same
([`earlier.go`](../../apps/api-go/domain/reports/earlier.go)). Otherwise the comparison is left out
and the last page says why.

## Corrections

**Correct this edition…** opens a draft of the same period as version 2, with the same words. Its
figures are read again. The earlier version keeps its figures and its PDF, and says that it was
replaced once version 2 is issued. An edition whose own readings are no longer kept cannot be
corrected: its new figures would have nothing to be read from.

## Drafted by the assistant

In a conversation the assistant drafts a report, or a change to one its person may edit
([`reporttools.go`](../../apps/api-go/domain/assistant/reporttools.go),
[assistant](assistant.md#reports-from-the-conversation)). The draft has its figures before anything
is saved: a **preview** is a calculation that belongs to no edition and that only the person who
asked can read. It is kept for a day
([`preview.go`](../../apps/api-go/domain/reports/preview.go), `/report-previews`), and the portal
asks for it again when the draft waited longer. The editor loads a report the assistant saved while
it is open, unless something typed there is not saved yet.

## Written by an AI agent

A person's own agent, connected with **Read and drafts**, saves reports with `save_report`
([agents](agents.md#reports), [`tools.go`](../../apps/api-go/domain/reports/tools.go)). It names
readings and writes words; a value anywhere is refused, so every figure is the platform's. The
editor marks what the platform cannot know until a person confirms or changes it
([`origins.go`](../../apps/api-go/domain/reports/origins.go),
[`Drafted.tsx`](../../apps/portal/src/reports/Drafted.tsx)):

| What | Until then |
| --- | --- |
| A number of an agent's text that matches no figure of the pages | the draft cannot be issued |
| `[[A question]]` an agent left in a text | the draft cannot be issued until the text is without it |
| A limit, price, target, action or decision an agent set | issuing says so, and the author accepts it |

A number matches when it is a figure of the pages as it is written, or rounded to the places it is
written with ([`support/figures`](../../apps/api-go/support/figures), which the assistant uses
too). It is looked at again whenever the figures or the words change. Only a confirmed number is
stored.

## Versions

**Versions…** in the editor's menu lists what each save left, with an AI's marked, and goes back to
one ([`versions.go`](../../apps/api-go/domain/reports/versions.go)). A person's saves within ten
minutes are one version, an agent's save and going back are each their own, and the last 50 are
kept. Going back saves the old version as the newest. Its words return where its draft still is
one; an issued edition never changes.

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
the arrow keys, space, and Page Up and Page Down, which presenters' remotes send. **All pages**,
or the key G, shows them together to go to the one somebody asks about. A phone
stacks each page. The API draws the PDF itself
([ADR-072](../adr/ADR-072-report-charts-drawn-in-the-api.md)), on wide pages, 16 to 9. A
browser that shows no PDF inside a page gets a link to open it in its own tab.

**Download for PowerPoint**, in the menu of an issued edition, gives the same pages as slides.
The API writes the file from the edition's content at each request and keeps none: the edition
and its PDF stay the record. Titles, text and tables are ordinary objects, each chart carries
its values in a small workbook, and every colour and font is the theme's, so another template
restyles them. The devices of a group, and what a star means, are in the notes. Each slide names
the report, organization, period, version and day of issue. What has no room goes on to another
slide under the same title.

## Access

| Permission | Allows | Default roles |
| --- | --- | --- |
| `Report.view` | open reports open to the organization or shared with one | Admin, Moderator, Member |
| `Report.create` | make reports, and edit, issue, share and delete one's own | Admin, Moderator |
| `Report.manage` | the same for every report of the organization | Admin |

A new report is private to its author and to people who manage reports. **Share…** opens it to the
organization, or to members and roles, each to view or to edit
([`sharing.go`](../../apps/api-go/domain/reports/sharing.go)). The rules for members and roles are
those of dashboards ([`domain/sharing`](../../apps/api-go/domain/sharing)); what a share lets a
person do is each feature's own:

- **View** shows issued editions, their PDF and their slides. A draft is 404, and the report comes
  without its definition and next period, which may be ahead of what was issued.
- **Edit** adds drafts, versions, corrections and issuing. Each edition names who issued it.
  Sharing and deleting stay with the author and people who manage reports.

Figures come from devices, so a person who may not see devices reads no draft. An issued
edition shows its figures to everyone who may open it, also those of devices they cannot open: the
dialog says so before anything is shared. The assistant and agents never share. For a person who
may only read reports, the assistant finds and reads them and drafts none.
