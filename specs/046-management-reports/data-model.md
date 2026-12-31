# Data Model: Management Reports (Spec 046)

All tables are in schema `public`, added by SQL files in
`apps/api-go/database/platform` and listed in `All` in `platform.go`. Users are referred to by
integer id ([ADR-013](../../docs/adr/ADR-013-integer-user-ids.md)). Nothing in the runtime's
schema changes. Each table arrives with the pull request that uses it.

```mermaid
erDiagram
    reports ||--o{ report_editions : has
    reports ||--o{ report_revisions : keeps
    reports ||--o{ report_shares : "shared by (step 5)"
    reports ||--o| report_schedules : "prepared by (step 6)"
    reports ||--o{ report_recipients : "sent to (step 6)"
    report_editions ||--o{ report_deliveries : "sent as (step 6)"
    report_calculations ||--o{ report_editions : "figures of a draft"
```

## Step 1

### `reports`

| Column | Type | Notes |
| --- | --- | --- |
| `id`, `uuid` | bigint, uuid unique | |
| `organization_id` | bigint, not null | Cascades on delete |
| `title` | varchar(120) | Also in the definition; kept here for the list and search |
| `definition` | jsonb object | [Below](#the-definition) |
| `revision` | integer, default 1 | Goes up with every save of the report or a draft of it |
| `created_by`, `updated_by` | bigint | Author. Null when the person's account is deleted |
| `created_at`, `updated_at` | timestamptz(0) | |

Index on `(organization_id, updated_at)`.

### `report_editions`

| Column | Type | Notes |
| --- | --- | --- |
| `id`, `uuid` | bigint, uuid unique | |
| `report_id`, `organization_id` | bigint, not null | Cascade on delete |
| `starts_on`, `ends_on` | date | First and last day of the period, both included. A week is Monday to Sunday |
| `timezone` | varchar(64) | Set for the draft, fixed when issued |
| `version` | smallint, default 1 | A correction adds one |
| `state` | varchar(8) | `draft` or `issued`. An edition with a later issued version is shown as replaced |
| `texts` | jsonb object | Messages, explanations and actions, [below](#the-texts) |
| `calculation_id` | uuid, null | The figures a draft shows. Null once issued. Arrives with `report_calculations` (PR 2) |
| `content` | jsonb, null | Set when issued ([contract](contracts/report-content.md)) |
| `pdf_path`, `pdf_sha256`, `pdf_bytes` | varchar, char(64), integer | Set when issued |
| `answers` | jsonb object, null | Set when issued (PR 9): the answers its own period's figures were made from, with the calculation version. The next period compares with them when the readings are gone |
| `issued_by`, `issued_at` | bigint, timestamptz(0) | For an automatic edition, the owner of the schedule |
| `created_by`, `created_at`, `updated_at` | | |

- Unique on `(report_id, starts_on, ends_on, version)`.
- Check: `issued` has `content`, `pdf_path`, `issued_at` and no `calculation_id`; `draft` has
  none of the first three.
- A trigger refuses an update of `content`, `texts`, `answers`, `timezone`, the period or the PDF columns
  of an issued edition (FR-004). Deleting it is allowed.

Files: `reports/<edition uuid>/report.pdf` and `logo.png` on the private disk. They are removed
after the row's deletion is committed; a daily task removes folders without a row.

### `report_revisions`

The last 50 saves of a report.

| Column | Type | Notes |
| --- | --- | --- |
| `report_id`, `revision` | bigint, integer | Unique together |
| `definition` | jsonb | |
| `edition_id`, `texts` | bigint null, jsonb null | The draft saved with it. Null for a save that names no draft |
| `origin` | varchar(16) null | Null for a person, else `agent` or `assistant` |
| `created_by`, `created_at` | | When the version began |

A person's save within ten minutes after a version of their own began replaces that row, with the
new revision number, unless another person, an issue, another draft or another origin came
between. The version keeps the time it began, so somebody who types for an hour leaves a version
for every ten minutes.

### `report_calculations`

| Column | Type | Notes |
| --- | --- | --- |
| `id` | uuid | |
| `organization_id`, `user_id` | bigint | Calculated as this person |
| `definition`, `starts_on`, `ends_on`, `timezone`, `counted_until` | | What was asked. An unfinished period is counted until the moment it was asked |
| `status` | varchar(8) | `queued`, `running`, `ready`, `failed` |
| `blocks` | jsonb object | Finished parts by their key: a hash of the device, reading, limit, detail, period and zone |
| `alerts` | jsonb null | The alerts of both periods |
| `texts` | jsonb null | The words of a report that is not saved (step 3). Null for a draft's own calculation, which has its edition's |
| `error` | varchar(255) null | For a person to read |
| `created_at`, `finished_at` | timestamptz(0) | |

Rows that no draft points to are deleted after a day. This is working data: it follows
retention because it is short-lived. An answer is used again by the next calculation of the same draft,
also where a period turns from the compared one into the report's own.

### `assistant_subjects` (step 3)

A new kind, `report`, and `report_id`, set once its draft is saved and null after the report is
deleted. The draft itself is in `assistant_proposals`, section `report_change`.

### `automation_alerts`

A new index on `(organization_id, activated_at)` (research R9).

### Permissions

`Report.view`, `Report.create`, `Report.manage` in group `Report`, given to the built-in roles
by the migration (research R10).

## The definition

What lasts from period to period. Checked by one function for the portal, agents and the
assistant (FR-023). Devices are named in `measures` only; everything else points to them.

| Field | Rule |
| --- | --- |
| `title` | 1 to 120 characters |
| `subtitle` | Up to 160, or null |
| `audience` | Up to 80, or null: who it is for. The assistant reads it; no page shows it |
| `timezone` | A zone, or null for the rule of FR-012 |
| `period.unit` | `week`, `month`; from step 4 also `quarter`, `year`, `dates`; from step 6 also `day` |
| `period.comparison` | `previous`, `none`; from step 4 also `year_before`; for a day also `week_before`, its default |
| `measures` | 1 to 6, [below](#measures-groups-and-targets) |
| `groups` | 0 to 10 |
| `targets` | 0 to 40 |
| `pages` | 1 to 20, in order. Exactly one `about`, always last, added when it is missing |

### Measures, groups and targets

| Part | Has |
| --- | --- |
| A measure | `id`, `name` (up to 80), `readings` (1 to 30: `device_uuid`, `parameter_uuid`, one for each device), `limit` (a value with `set_by`, or null), `price` (`amount`, `currency`, only for a counter, or null; with `set_by` while an AI's is not confirmed) |
| A group | `id`, `name` (up to 80), `device_uuids` (1 to 30). A device is in one group at most |
| A target | `measure`, `figure`, `group` (or null for all devices), `value` (or null), `better` (`lower`, `higher`), `for` (the period unit it was typed for), `for_days` (how many days, with `for` `dates`), `set_by` while an AI's is not confirmed |

- The readings of a measure have one kind (number, counter or state) and one unit. Their
  parameters and profiles may differ. The same device may have a reading in several measures.
- A report has at most 30 devices and 60 readings.
- A target without a value only says which way is better. One for a `total` or `cost` holds for
  `for` alone, and with `dates` for as many days: with another length it is kept, not used, and `target_for_other_period` asks for
  a new one. A daily trend shows it divided by the days of the period.
- `set_by` of a limit is `person`, `agent` or `assistant`. Only a person's request makes it `person`,
  and the pages mark the others until then (US2 scenario 9). A target and a price are what the
  person said, or left out: the platform cannot see which, so an AI's has `set_by` until a person
  saves it without. What an AI's save leaves as it was keeps what it had.

### Figures

`figure` is a key of the comparison (`average`, `lowest`, `highest`, `total`, `highest_bucket`,
`lowest_bucket`, `time_above`, `time_below`, `average_above`, `average_below`, `times_above`,
`time_in:<state>`, `changes`), or `per_day`, `cost` and `share:<key of a time>`
(research R1). It must fit the measure's kind, and those that need a limit need the measure's.

**`of`** says for which devices: null for all of the measure, `{"group": id}` or `{"device": uuid}`.
Several devices are **combined** by the figure's own rule: `total`, `per_day`, `cost`, times,
`times_above` and `changes` are added, and so are the counters behind `highest_bucket` and
`lowest_bucket`; `lowest` and `highest` are taken over all; `average` is the average of the devices,
each counting the same; a `share` is the added time divided by the added time the readings cover.
`average_above` and `average_below` are for one device only. `average` is over the readings, as in
a comparison. The same function answers questions about
places ([`group_figures`](contracts/agent-tools.md#group_figures)). An answer by place is kept in
`assistant_views` with the new kind `groups`: `within`, `by`, `level`, `readings`, `figure`, the limit and
who chose it, the devices to count together, the periods and how it is drawn (`bars`, `doughnut`,
`table`), and never a value, as the other kinds. It is left out for a person who may not see its places
or devices, and once a place it names is gone.

### Pages

A page has `id` (short, unique in the report), `component` and what it shows:

| Component | Shows |
| --- | --- |
| `figures` | `items`, 1 to 4: `measure`, `figure`, `of`, `label` (or null for the platform's) |
| `comparison` | `draw` (`bars`, `doughnut`, `pie`), `rows` (`groups` or `devices`), `columns`, 1 to 4: `measure`, `figure`, `label`. `order_by` (a column from 0, `target` for the furthest from it, or null for the order given), `combined` (a last row), `print_devices` (the devices of each group, on the pages after it) |
| `trend` | `measure`, `series`, 1 to 4 `of`, `bucket` (`1h`, `1d`, `1w`), `compared` (the period before beside it; for one series) |
| `times` | `measure`, `figure` (a time), `rows` (`groups` or `devices`), `of`, `when` (also draw when it was; for up to 4 rows) |
| `alerts` | `of` (null for every device of the report, or a group), `show` (`groups`: counts for each with its longest; `list`), `most` (1 to 20, default 5) |
| `text` | An explanation on a page of its own |
| `actions` | Nothing of its own |
| `about` | Always the platform's |

- With `rows: groups`, a device of the measure that is in no group stands in a last row, "Other
  devices". Without groups, the check asks for `devices`.
- In `comparison`, bars belong to the column that orders the rows, or the first.
- `doughnut` and `pie` take one column, 2 to 12 rows and a figure that is added (`total`, `cost`, a time,
  `times_above`, `changes`). `combined` is then the whole, always shown.
- `trend` of a counter is use, added over the devices of `of`. Of a number, `of` is one device.
- Rows that do not fit go on to another page with the same message (12 rows on a page).
- Every device belongs to the organization, and the reading is in its configuration. One that the
  report already names and that has since gone, or no longer has the reading, does not stop a
  save: the draft names it, and issuing is refused (`device_gone`). Without `Device.view` a
  person can save the rest of the report, and cannot add a reading.
- Something no page uses stays: the editor offers it, and nothing is read for it.

## The texts

What belongs to one period, by page id: `message` (up to 160, the page's heading) and `body` (up to
1,200: the summary on the first page the platform fills, otherwise the explanation), each with

| Field | Notes |
| --- | --- |
| `text` | May hold `[[a question]]` for the author |
| `by` | `person`, `platform`, `assistant`, `agent` |
| `based_on` | Always null. A drafted text is out of date when a number in it is no longer a figure of its period, which `unmatched` says |
| `unmatched` | Numbers of an agent's text that match no figure, each with `confirmed_by`. Found anew with every answer; only the confirmed ones are stored |

A page may also have

| Field | For | Notes |
| --- | --- | --- |
| `actions` | `actions` | Up to 10: `id`, `what` (up to 200), `who` (up to 80), `by_date` (or null), `state` (`open`, `done`), `note` (up to 80), `set_by` while an AI's is not confirmed |
| `decision` | `actions` | Up to 500, with `decision_by` as `set_by` |
| `marked_day` | `trend` | A day of the period from which the bars are drawn stronger |
| `listed` | `alerts` | The alerts the author chose to list |

A page whose message nobody wrote shows the platform's, written again with each calculation.

When the next period is prepared, open actions are copied with their ids. What a person issued
counts as read, so their `set_by` goes. The other texts are shown
beside an empty field and never copied.

## States of an edition

```mermaid
stateDiagram-v2
    [*] --> draft: new report, next period, schedule
    draft --> issued: a person issues
    draft --> issued: its schedule issues (step 6, if chosen)
    issued --> [*]: a person deletes
    draft --> [*]: a person discards
    issued --> draft2: a person corrects
    draft2 --> issued2: a person issues
    state "draft, next version" as draft2
    state "issued, replaces the one before" as issued2
```

Issuing is refused, with the reason and the page, when: figures are still being calculated or
belong to an older revision (`calculating`, `figures_changed`); an item cannot be calculated
(`figure_problem`); a device is gone (`device_gone`); a question is open (`open_question`); a
number of an AI is not confirmed, in a text, an action or a decision (`unconfirmed_number`); a character cannot be printed
(`not_printable`); a limit of R15 is reached (`too_many_editions`).

The person is told, and may go on, when: the period has not ended (`period_open`); figures are
older than a day (`old_figures`); an action or decision is an AI's (`actions_not_confirmed`); a
limit, price or target is still an AI's choice (`limit_not_confirmed`, `price_not_confirmed`,
`target_not_confirmed`); a target was for another length of period
(`target_for_other_period`); a page has nothing on it (`empty_page`), which is then left out.

## Step 5: sharing

`reports.access` (`organization` or `restricted`, default `restricted`) and `report_shares`:
`report_id`, `role_id` or `user_id` (exactly one), `level` (`view`, `edit`), unique for each
target. As `dashboard_shares`.

| May | See issued editions | See drafts, edit, issue | Share, schedule, delete |
| --- | --- | --- | --- |
| Author, with `Report.create` | yes | yes | yes |
| `Report.manage` | yes | yes | yes |
| Shared to edit | yes | yes | no |
| Shared to view, or whole organization, with `Report.view` | yes | no | no |

## Step 6: schedule and sending

**`report_schedules`**: `report_id` (unique), `day` (`first_day`, `first_working_day`,
`before_meeting`; for a daily report `every_day`, `monday_to_friday`: the days reported on),
`meeting` (for `before_meeting`: `week` first to fourth or `last`, `weekday`, and
`working_days_before` 1 to 10), `at_time` and `timezone` (the report's, kept to show the next time),
`owner_id` (as whom it prepares), `next_starts_on`, `next_ends_on` and `next_run_at` (indexed): the
period that comes next, and when, and `paused_reason` (`drafts`, `owner`). A day before a meeting is
never earlier than the first day after the period. PR 13 adds `automatic` (default false), which is
refused while no edition of the report was issued by a person.

`notification_preferences` gains `report_email` (default true).

`report_editions` gains `prepared_by_schedule`, `told_at` and `reminded_at`: when its owner was told
that it is ready, and that it still waits after three days. PR 13 adds `issued_automatically`
(default false) and `held_reason`: why an automatic edition waits for a person. Its codes are those that
refuse or warn when a person issues, and `low_coverage`, `changed_by_ai`, `draft_existed` and
`earlier_period`, `no_person_issued` when the editions a person issued were deleted, `owner` when the
person it is prepared for may no longer have it prepared, and `not_issued` when the job gave up. `held_message` is what its owner reads. An
edition with one is a draft; issuing clears both.

**`report_recipients`**: `report_id`, `user_id` or `email` (exactly one), `added_by`,
`stop_token` (in the link of an email to an address) and `stopped_at`. Unique for each target. Whoever
stopped the emails keeps their row when they are taken off the list, with `removed_at`: it is hidden,
and naming them again does not start the emails again.

**`report_deliveries`**: `edition_id`, `user_id` or `email`, `status` (`queued`, `sent`,
`failed`, `uncertain`), `attempts`, `error`, `started_at` (set before
the email is sent: a row that has it without a result may have gone out), `sent_by`, `sent_at`. Unique for each edition and
target. An edition row is one version, so this is once for each person and version.

**`organizations`** gains `report_email_outside` (default false) and
`report_email_outside_changed_at`.

## Deleting

- A report takes its editions, versions, shares, schedule, recipients, deliveries and files with
  it. The dialog names the report and says that its issued editions go too.
- An organization takes all of it. The tables are added to
  [`platformdeletion.go`](../../apps/api-go/domain/administration/platformdeletion.go), its
  counts ("Reports with their issued editions") and its test.
- A person's account: their reports stay with the organization, without an author, open to
  people who manage reports.
- Retention of readings changes nothing in an issued edition
  ([ADR-071](../../docs/adr/ADR-071-issued-reports-outlive-readings.md)). An organization that
  must remove figures as well deletes the edition.
