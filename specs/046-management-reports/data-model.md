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
| `starts_on`, `ends_on` | date | First and last day of the period, both included |
| `timezone` | varchar(64) | Set for the draft, fixed when issued |
| `version` | smallint, default 1 | A correction adds one |
| `state` | varchar(8) | `draft` or `issued`. An edition with a later issued version is shown as replaced |
| `texts` | jsonb object | [Below](#the-texts) |
| `calculation_id` | uuid, null | The figures a draft shows. Null once issued |
| `content` | jsonb, null | Set when issued ([contract](contracts/report-content.md)) |
| `pdf_path`, `pdf_sha256`, `pdf_bytes` | varchar, char(64), integer | Set when issued |
| `issued_by`, `issued_at` | bigint, timestamptz(0) | For an automatic edition, the owner of the schedule |
| `created_by`, `created_at`, `updated_at` | | |

- Unique on `(report_id, starts_on, ends_on, version)`.
- Check: `issued` has `content`, `pdf_path`, `issued_at` and no `calculation_id`; `draft` has
  none of the first three.
- A trigger refuses an update of `content`, `texts`, `timezone`, the period or the PDF columns
  of an issued edition (FR-004). Deleting it is allowed.

Files: `reports/<edition uuid>/report.pdf` and `logo.png` on the private disk. They are removed
after the row's deletion is committed; a daily task removes folders without a row.

### `report_revisions`

The last 50 saves of a report.

| Column | Type | Notes |
| --- | --- | --- |
| `report_id`, `revision` | bigint, integer | Unique together |
| `definition` | jsonb | |
| `edition_id`, `texts` | bigint null, jsonb null | The draft saved with it |
| `origin` | varchar(16) null | Null for a person, else `agent` or `assistant` |
| `created_by`, `created_at` | | |

A person's save within ten minutes of their own last one replaces that row, with the new
revision number, unless an issue or another origin came between.

### `report_calculations`

| Column | Type | Notes |
| --- | --- | --- |
| `id` | uuid | |
| `organization_id`, `user_id` | bigint | Calculated as this person |
| `definition`, `starts_on`, `ends_on`, `timezone` | | What was asked |
| `status` | varchar(8) | `queued`, `running`, `ready`, `failed` |
| `blocks` | jsonb object | Finished parts by their key: a hash of the device, reading, limit, detail, period and zone |
| `error` | varchar(255) null | For a person to read |
| `created_at`, `finished_at` | timestamptz(0) | |

Rows that no draft points to are deleted after a day. This is working data: it follows
retention because it is short-lived.

### `automation_alerts`

A new index on `(organization_id, activated_at)` (research R9).

### Permissions

`Report.view`, `Report.create`, `Report.manage` in group `Report`, given to the built-in roles
by the migration (research R10).

## The definition

What lasts from period to period. Checked by one function for the portal, agents and the
assistant (FR-023).

| Field | Rule |
| --- | --- |
| `title` | 1 to 120 characters |
| `subtitle` | Up to 160, or null |
| `paper` | `a4` or `letter` |
| `timezone` | A zone, or null for the rule of FR-012 |
| `period.unit` | `week`, `month`; from step 4 also `quarter`, `year`, `dates`; from step 6 also `day` |
| `period.comparison` | `previous`, `none`; from step 4 also `year_before`; for a day also `week_before`, its default |
| `sections` | 1 to 20, in order. Exactly one `about`, added at the end when it is missing |

A section has `id` (short, unique in the report), `kind`, `title` (up to 80) and what it shows:

| Kind | Shows |
| --- | --- |
| `summary` | Nothing of its own; its text is in the draft |
| `figures` | `items`, 1 to 8: `device_uuid`, `parameter_uuid`, `figure`, `limit`, `better` (`lower`, `higher` or null), `label` |
| `chart` | `chart` (`line`, `use`, `states`), `readings` (1 to 4), `limit` for a line, `bucket` for use |
| `alerts` | `device_uuids` (empty: those of the report), `most` (1 to 20, default 5) |
| `text` | Nothing of its own |
| `about` | Always the platform's |

- `figure` is a key of the comparison (`average`, `lowest`, `highest`, `total`,
  `highest_bucket`, `lowest_bucket`, `time_above`, `time_below`, `average_above`, `average_below`,
  `times_above`, `time_in:<state>`, `changes`), or `per_day` and `share:<key of a time>`
  (research R1). It must fit the kind of reading.
- `limit` is a value with `set_by` (`person`, `agent`, `assistant`). Only a person's request
  makes it `person`, and the pages mark the others until then (US2 scenario 6).
- One chart has one unit. A `states` chart has state readings only.
- Every device belongs to the organization, and the reading is in its configuration.

## The texts

What belongs to one period, by section id: `headline` (up to 160) and `body` (up to 4,000: the
summary, the text or the commentary), each with

| Field | Notes |
| --- | --- |
| `text` | May hold `[[a question]]` for the author |
| `by` | `person`, `platform`, `assistant`, `agent` |
| `based_on` | The keys and values it was written from; null for a person. Decides "outdated" |
| `unmatched` | Numbers of an agent's text that match no figure, each with `confirmed_by` |

Also `alerts`: the alerts the author chose to list, by section id.

The texts of an earlier edition are shown beside an empty field when the next period is
prepared, and are never copied.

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

Issuing is refused, with the reason and the section, when: figures are still being calculated or
belong to an older revision (`calculating`, `figures_changed`); an item cannot be calculated
(`figure_problem`); a device is gone (`device_gone`); a question is open (`open_question`); a
number is not confirmed (`unconfirmed_number`); a character cannot be printed
(`not_printable`); a limit of R15 is reached (`too_many_editions`).

The person is told, and may go on, when: the period has not ended (`period_open`); figures are
older than a day (`old_figures`); drafted text is older than its figures (`outdated_text`); a
limit is still an AI's choice (`limit_not_confirmed`).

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

**`report_schedules`**: `report_id` (unique), `day` (`first_day`, `first_working_day`; for a daily
report `every_day`, `monday_to_friday`: the days reported on),
`at_time`, `owner_id` (as whom it prepares), `next_run_at` (indexed), `last_period_start`,
`paused_reason`, `remind_after_days` (3), `automatic` (default false). `automatic` is refused while
no edition of the report was issued by a person.

`report_editions` gains `prepared_by_schedule`, `reminded_at`, `issued_automatically` (default
false) and `held_reason`: why an automatic edition waits for a person. Its codes are those that
refuse or warn when a person issues, and `low_coverage`, `changed_by_ai`, `draft_existed` and
`earlier_period`. An edition with one is a draft; issuing clears it.

**`report_recipients`**: `report_id`, `user_id` or `email` (exactly one), `added_by`,
`stopped_at`. Unique for each target.

**`report_deliveries`**: `edition_id`, `user_id` or `email`, `status` (`queued`, `sent`,
`failed`, `uncertain`), `attempts`, `error`, `sent_by`, `sent_at`. Unique for each edition and
target. An edition row is one version, so this is once for each person and version.

**`organizations`** gains `report_email_outside` (default false) and
`report_email_outside_changed_at`.

## Deleting

- A report takes its editions, versions, shares, schedule, recipients, deliveries and files with
  it. The dialog says how many issued editions that is.
- An organization takes all of it. The tables are added to
  [`platformdeletion.go`](../../apps/api-go/domain/administration/platformdeletion.go), its
  counts and its test.
- A person's account: their reports stay with the organization, without an author, open to
  people who manage reports.
- Retention of readings changes nothing in an issued edition
  ([ADR-071](../../docs/adr/ADR-071-issued-reports-outlive-readings.md)). An organization that
  must remove figures as well deletes the edition.
