# Data Model: One Assistant for the Whole Portal (Spec 045)

Migrations go in `apps/api-go/database/platform`. No telemetry table changes. Each delivery
step adds only its own tables.

## Step 1: conversations and subjects

### `assistant_subjects` (new)

| Column | Type | Notes |
| --- | --- | --- |
| `id` | uuid | Primary key. The first subject of a conversation takes the conversation's id, so making it twice makes it once |
| `conversation_id` | uuid | FK, delete with the conversation |
| `kind` | varchar(16) | `general`, `profile`, `onboarding`, `automation`, `dashboard` |
| `device_profile_id`, `device_adapter_id`, `automation_workflow_id`, `dashboard_id` | bigint, null | FK, set null on delete. `onboarding` may hold a profile and an adapter; the others at most their own |
| `had_target` | boolean | True once a target was set, so a deleted target differs from none yet |
| `state` | json, null | Today's `onboarding_state`. Not jsonb: the automation editor compares its draft byte for byte |
| `sdk_conversation_id` | uuid, null | Remembered messages, as today |
| `last_used_at` | timestamp(6) | Which subject the conversation last worked on |
| timestamps | | |

Rules:
- One `general` subject per conversation (unique index where `kind = 'general'`).
- At most one subject per target in a conversation.
- A target is set at creation or once later, when the thing is made. It never changes after:
  choosing another data source begins another subject, which goes on from the state and
  remembered messages of the one before.
- Permissions are the ones each scope has today, checked for the subject on every reply,
  decision and tool call. `dashboard` needs the view ability, and edit to save.
- A subject the person may no longer use keeps its text. Its proposals cannot be applied.

### `assistant_conversations` (changed)

| Column | Change |
| --- | --- |
| `share_page` | new boolean, default true (FR-010) |
| `titled_by_person` | new boolean, default false; a renamed conversation keeps its title |
| `scope`, `device_profile_id`, `device_adapter_id`, `automation_workflow_id`, `onboarding_state`, `sdk_conversation_id`, `sdk_pending_approvals` | decide nothing after PR 2. Each write to a subject is copied here, so an older release reads the subject last worked on; a conversation it makes gets its subject when next listed or opened. Dropped one release after PR 5 |

A conversation is open to its creator in its organization. Nothing else is asked for.

### `assistant_runs`, `assistant_proposals` (changed)

| Table | Column | Notes |
| --- | --- | --- |
| both | `subject_id` uuid | FK, delete with the subject; backfilled. Nullable until PR 5, so an older release can still write if a deployment goes back |
| `assistant_runs` | `page_context` jsonb, null | What the message was sent with, resolved ([below](#page-context)) |
| `assistant_runs` | `evidence` jsonb, null | A captured sample, as `{kind, capture_uuid, message_id, sample}` without its raw bytes. An automation run stays in `execution_context`, which the portal reads |

Adapter proposals (`domain/assistant/adapterproposals.go`) gain `subject_id` the same
way, but set null on delete: a proposal outlives its conversation on the data source's page.

### `assistant_activity` (new)

One row per tool call (FR-040), shaped like `agent_activity`: `run_id`, `organization_id`,
`user_id`, `tool`, `targets` (at most 20 UUIDs), `outcome` (`answered`, `refused`, `failed`),
`reason`, `duration_ms`, `created_at`. No arguments and no results. Pruned with
`agent_activity`, after the same number of days. Kept when a conversation is deleted
(`run_id` set null).

### Migration

1. Create the table and the nullable columns.
2. Insert one subject per conversation: `help` becomes `general`; other scopes keep their
   kind, target, state and memory.
3. Set `subject_id` on every reply and proposal.
4. In PR 5, backfill rows an older release wrote meanwhile, then add the not-null constraints.

A `general` subject for other old conversations is made when first needed. The migration's
test counts conversations, replies, files and pending proposals before and after (SC-008).

## Step 2: readings and page context

### `organizations` (changed)

`assistant_readings_enabled` boolean, default false; `assistant_readings_changed_at`
timestamp, null. A change writes `assistant.readings_enabled` or
`assistant.readings_disabled` to the audit log.

### Page context

Stored on the reply, not in a table of its own:

```text
page        key and title from the help contexts
item        {kind, uuid, name} or null      the item open on the page
selected    [{kind, uuid, name}], at most 20; selected_total
range       {from, to, preset} or null
filters     {name: value}, at most 10, values at most 120 characters
mentions    [{kind, uuid, name}], at most 10  added by the person
editing     true when the open dashboard has unsaved edits
```

`kind` is `device`, `gateway`, `profile`, `adapter`, `automation`, `alert`, `dashboard` or
`entity`. The browser sends UUIDs. The server looks each up with the person's permissions,
adds its name, and drops the ones they cannot open. Names are data, never instructions.

While readings are off, alerts and `filters` are kept with the reply but not sent to the
provider: a filter such as "offline" beside a list of devices says which are.

### What a reply used

`assistant_runs.used` jsonb, null: one entry per look-up, at most 30, for FR-015.

```text
tool                       the tool that looked
devices, devices_total     [{uuid, name}], at most 20, and how many there were
reading                    {uuid, name, unit}          get_measurements and compare only, as are those below
from, to                   the period read, which may start later than was asked
kind, bucket, points       history, increase or state, and for compare number, counter or state; the step; how many values
```

## Step 3: charts and tables

### `assistant_views` (new)

| Column | Type | Notes |
| --- | --- | --- |
| `id` | uuid | Primary key |
| `conversation_id`, `run_id` | uuid | FK, delete with them |
| `position` | smallint | Order below the reply |
| `kind` | varchar(16) | `panel` or `comparison` |
| `title` | varchar(120) | |
| `definition` | jsonb | `panel`: one checked panel document. `comparison`: `series` (`device_uuid`, `device_name`, `parameter_uuid`, `label`), `limit`, `limit_assumed`, `bucket` |
| `period` | jsonb | `{from, to}` with `previous: true` when the period just before is drawn too, or `{preset}` for one that ends now |
| `created_at` | timestamp | |

At most 6 per reply. A definition names devices, readings and settings, and never holds a
reading. A changed period on screen is not stored.

When one reading's periods are compared, each series has its own `from` and `to`, and
`period` spans them all. The person's access is checked each time the conversation is
opened: a view that names a device they may not open is answered with `definition: null`.

### `assistant_runs.unconfirmed` (new)

jsonb, null: the figures of the answer that match nothing the platform returned and nothing
the person wrote, as they stand in the text.

## Step 4: dashboards

- `dashboard_revisions.origin` takes `assistant` (the column exists).
- `assistant_proposals.section` takes `dashboard_change` (saved on confirmation) and
  `dashboard_panels` (given to the editor). `changes.document` holds the draft until it is
  decided. Both go `pending` → `applied`, `dismissed` or
  `superseded`, and `draft_revision` holds the dashboard's revision.
- `assistant_runs.feature_request` (new, jsonb): `category`, `title` and `body` of the request a
  reply offers its person to edit and send. Deleted with the conversation.
- `assistant_unmet_requests` (new): `day`, `category`, `count`, unique on the first two,
  pruned after 400 days. Categories: `cross_device_total`, `grouping`, `ranking`, `formula`,
  `custom_visualization`, `sharing_or_kiosk`, `other`.

## Step 5: guidance

`help_news_seen` (new): `user_id`, `news_id` varchar(80), `seen_at`; primary key on the first
two. News and tours themselves are in the guides.
