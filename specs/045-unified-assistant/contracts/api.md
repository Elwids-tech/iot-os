# Contract: Assistant API

Under `/v1/organizations/{organization}/assistant`. Each is described in
`contracts/openapi/openapi.json` in the pull request that builds it, with
`packages/api-client`. Permissions of a subject are those of today's scope.

## Conversations (step 1)

| Operation | Change |
| --- | --- |
| `GET conversations?scope=all` | One list of all. `query` searches titles and messages; `subject_kind` with `subject_uuid` finds the ones about an item; `cursor`, 50 a page, the next one in `meta.next_cursor`. Without `scope=all` it answers as today until PR 5: no `scope` is what today's portal sends for profiles |
| `POST conversations` | `starts_with: {kind, uuid?}`, not together with the old fields; `dashboard` is refused until step 4. `scope`, `profile_uuid`, `workflow_uuid` and `adapter_uuid` are accepted until PR 5 |
| `PATCH conversations/{c}` | New. `title` (1 to 120 characters), `share_page` |
| `GET conversations/{c}` | Adds `subjects`, `share_page`, and in step 3 `views` (`id`, `run_id`, `kind`, `title`, `definition` or null, `period`, `created_at`) and each reply's `unconfirmed` |
| `DELETE conversations/{c}` | Every conversation, automation ones included. 409 while a reply runs |

A subject: `{id, kind, target: {uuid, name} | null, removed, allowed, state, last_used_at}`.
`state` holds `questions`, `next_step` and the like, as today. When `allowed` is false,
`state` and `target` are null, and the subject's proposals keep their summary and status
without what they would change.

## Messages (step 1, context in step 2)

`POST conversations/{c}/messages`: `request_id`, `text`, `source_ids` and `answers` as today,
and:

| Field | Notes |
| --- | --- |
| `work` | `{kind, uuid?}`: the task the person chose |
| `subject_id` | the subject `answers` belong to |
| `draft` | the editor's automation; today's `target` |
| `evidence` | `{kind: "execution", id}` or `{kind: "capture", capture_uuid, message_id}`; the server fetches it, and text the browser sends is not trusted. One that is not kept, or is another organization's, is refused in the runtime's words: 422 for a capture, 503 for an execution |
| `page_context` | `page` (required), and in step 2 the [other fields](../data-model.md#page-context) with UUIDs only |

A message with `page_context` as text is one of today's portal, until PR 5: it stays on what
the conversation last worked on, and gets neither `switch_work` nor the new events.

`page_context` is ignored except for `page` and `mentions` when `share_page` is false: a
mention is something the person adds to the message, not something the page shows. 422 for a list over
its limit. An item the person cannot open is dropped without a word in the response.

## Events (steps 1 and 3)

The stream gains `subject` `{id, kind}` when the work is chosen or switched; `tool`
`{name, label}` when a tool starts, with a label such as "Comparing 2 devices"; `view`
`{id}` as soon as a chart is stored; and `dashboard` `{uuid, revision, created}`.

## Settings (step 2)

- `GET settings` adds `readings: {enabled, may_change}`.
- `PUT readings` `{enabled}`, by those who may update the organization. Idempotent, audited.

A reply gains `page_context` as it was kept, with names, and `used`: what its tools looked up
([data model](../data-model.md#what-a-reply-used)), never a value.

## Decisions (step 4)

`POST conversations/{c}/proposals/{p}/decision` as today, with two sections:

- `dashboard_change`: `approve` checks the person, the document and the revision again, then
  saves. The proposal shows `audience: {everyone, people, roles}`. 409 when the dashboard
  moved on; the proposal is then `superseded`.
- `dashboard_panels`: `approve` returns the panels with new ids for the editor. Nothing is
  saved.

Undo is the existing `dashboards/{d}/revisions/{number}/restore`.

## Guides (step 5)

- `GET /help/page` adds `news` not yet seen; `POST /help/news/{id}/seen`.
- `GET /help/articles/{slug}` adds `tours`.

## Removed in PR 5

`telemetry-captures/{capture}/diagnose`, and the `scope` fields above.
