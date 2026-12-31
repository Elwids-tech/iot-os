# Contract: Report Operations

Under `/v1/organizations/{organization}`, for a signed-in member. Each enters
`contracts/openapi/openapi.json` and `packages/api-client` in the pull request that builds it.

- A report the person may not open is **404**, as is one of another organization. One they may
  open but not change is **403**.
- Saving names the `revision` it started from. Another save since then is **409** with the
  current one.
- Refusals are **422** with the field, as in the rest of the API.

## Groups below an answer (step 8)

`POST measurements/groups` asks what [`group_figures`](agent-tools.md#group_figures) asks, with the
same names and the same answer, for the person who looks. The portal sends it for each view of the
kind `groups` below an answer of the assistant. It needs `Device.view`, and `Entity.view` for places,
and is limited to 30 a minute like a comparison.

- `opened`, one of `entity_uuid`, `profile_uuid` or `tag`, asks for the devices of that group. They are
  read with the same settings, so they add up to what the group had. What is not in the groups asked
  for is **422**.
- The answer also has `readings`, the names of what was read, and `timezone`, in which the days of the
  period begin.

## Step 1

| Operation | Does | Who |
| --- | --- | --- |
| `GET reports` | List: `search`, `sort`, `page`, `per_page`. Each with title, author, latest issued period, open drafts who else may open it (`open_to`: `everyone`, and how many `people` and `roles`) and what the person may do (`abilities`: `edit`, `delete`) | who may open it |
| `POST reports/suggestions` `{starter, device_uuids[], groups[]?}` | A definition from a starter (`management`, `maintenance`, `limits`, `empty`) for 1 to 30 devices: the measures it found, the groups given or one for each place, and its pages. `choices` where a make has several readings that fit, one question for each make: `measure`, `profile`, `device_uuids`, the reading taken and the `options`. `left_out` names the devices no measure has. Three measures, or up to six so that no device is left out: what is measured before what a command sets, and for `management` different kinds of reading. A limit comes from the thresholds the organization set. Saves nothing | `Report.create`, `Device.view` |
| `POST reports` `{definition, starts_on, ends_on}` | Creates the report and its first draft, and starts the calculation. Answers with `report` and `draft` | the same |
| `GET reports/{report}` | The definition, `revision`, its editions (without content) and what the person may do | who may open it |
| `PUT reports/{report}` `{revision, definition, edition_uuid?, starts_on?, ends_on?, texts?}` | Saves the report and one draft's period and texts together. Starts a calculation when figures are touched. Answers with `report` and `draft`, which is null when the save names none | who may edit |
| `DELETE reports/{report}` | Deletes it with its editions | author, manage |
| `GET reports/{report}/editions/{edition}` | An issued edition: its content. A draft: its texts, the content as far as calculated, `calculation`, `blocks` and `warnings` | who may open it |
| `POST …/editions/{edition}/calculation` | Reads the figures again. 202 | who may edit |
| `POST …/editions/{edition}/messages` `{page_ids[]}` | Writes the platform's messages and summary again for these pages | who may edit |
| `POST …/editions/{edition}/issue` `{revision, calculation_uuid, accept[]}` | Issues it. `accept` names the warnings the person was shown | who may edit |
| `GET …/editions/{edition}/pdf` | The PDF, `inline` or with `?download=1`. A draft's is drawn now and marked "Draft" on every page | who may open it |
| `GET …/editions/{edition}/logo` | The logo the edition was issued with, for its pages on screen; a draft's is the current one. 404 without one | who may open it |
| `DELETE …/editions/{edition}` | Deletes a draft or an issued edition. 409 for the only one: delete the report instead | author, manage; a draft also who may edit |

**A draft**:

```json
{
  "uuid": "…", "state": "draft", "version": 1, "revision": 7,
  "starts_on": "2026-11-01", "ends_on": "2026-11-30", "timezone": "Europe/London",
  "calculation": { "uuid": "…", "status": "running", "done": 5, "of": 9, "finished_at": null },
  "content": { "schema_version": 1, "pages": [] },
  "blocks": [{ "code": "open_question", "page_id": "s1", "message": "Answer or remove the question on page 3." }],
  "warnings": [{ "code": "period_open", "page_id": null, "message": "November ends in 6 days." }]
}
```

- The portal asks for the draft again every second while `calculation.status` is `queued` or
  `running`, then stops.
- Presenting full screen uses the same answer. It needs no operation of its own.
- Without `Device.view` a draft has its texts, no figures, and `figures_hidden: true`.
- Issuing with a `calculation_uuid` or `revision` that is not the current one is 409. With a
  block it is 422 with `blocks`. With a warning not accepted it is 422 with `warnings`.

**Limits.** 60 saves and suggestions together and 10 calculations a minute for each person, 20 PDFs a minute.

## Step 2

| Operation | Does |
| --- | --- |
| `GET reports/{report}/revisions` | The versions, for those who may edit: when, who, `origin`, title, number of pages and the period of their words |
| `POST reports/{report}/revisions/{number}/restore` `{revision}` | Makes an earlier version the current one, as a new save. `revision` is the one the report was read at; another is refused with 409 |
| `POST …/editions/{edition}/numbers` `{page_id, text}` | Confirms a number of an agent's text, as `unmatched` writes it |

## Step 3

The assistant's draft uses the proposal operations of
[spec 045](../../045-unified-assistant/contracts/api.md), with the section `report_change`:

- `changes`: the `report` (`uuid` null until a new one is saved, `title`), its period, `changes`
  (`change`, `what`, `name`, the `fields` that differ: only what really differs from what is
  saved), `left_out`, `sentences_left_out` (cut because nobody gave their number), and while it
  waits the `document`: `definition`, `texts`, `reasons` by page and `calculation_uuid`.
- Approving saves it: `result` is `report_uuid`, `edition_uuid`, `name`, `revision`, `created`. 409
  when the report changed since the draft was made, which is then superseded.
- An event `report` (`uuid`, `revision`, `created`) follows a save, and a subject may be a `report`.
- The assistant has its report tools only when the message's `page_context.can_show` holds
  `reports`. Who may see reports has the two that read, and who may make them also the one that
  drafts.

| Operation | Does |
| --- | --- |
| `POST report-previews` `{definition, texts?, starts_on, ends_on}` | Reads the figures of a report that is not saved: `calculation`, `content`, `blocks`, `warnings`. 202. The same report asked for again within an hour is the same calculation, and a changed one reads only what is new. Counts as a calculation in the limits |
| `GET report-previews/{calculation}` | The same as far as it is read. 404 for anyone but the person who asked, and after a day |

## Step 4

| Operation | Does |
| --- | --- |
| `POST reports/{report}/editions` `{starts_on, ends_on}` | Prepares a period: by default the one after the latest. 201. 409 when it exists. `for_reference` holds the message, explanation and decision of the edition before. Open actions are already in the draft. A report has at most 12 drafts |
| `POST …/editions/{edition}/correction` | A draft of the next version of an issued edition, with its texts. 201. 409 when the edition was replaced or a correction is open |

A report has `next_period`: `starts_on`, `ends_on` and whether it is `over`, or null
while it has not begun.

## Step 5

`GET` and `PUT reports/{report}/access`, `GET report-share-targets`: as the
[dashboard ones](../../../docs/features/dashboards.md). `PUT` answers with who can open the
report now. `abilities` gains `share`, and a report and its row in the list say whether they are
`shared`. For a reader `editions` has the issued ones only, `definition` and `next_period` are
null, and a draft answers 404.

## Step 6

| Operation | Does | Who |
| --- | --- | --- |
| `GET`, `PUT`, `DELETE reports/{report}/schedule` | When drafts are prepared by themselves: `day`, `meeting`, `at_time`, `timezone`, `owner`, the three `upcoming` periods with their moments, and why it is `paused`. PUT makes the person its owner and starts a paused one again. PR 13 adds `automatic`: turning that on is 422 until a person has issued an edition | author, manage, with `Device.view` |
| `POST reports/{report}/schedule/preview` | The next three runs of a schedule that is not saved | the same |
| `GET`, `PUT reports/{report}/recipients` | Members and, where allowed, email addresses, at most 50, each with whether they `stopped` it and whether it is `reached` | author, manage; read by who may edit |
| `POST …/editions/{edition}/deliveries` | Sends an issued version to those who have not had it. 202 | who may issue |
| `GET …/editions/{edition}/deliveries` | To whom, when and the result | who may edit |
| `GET`, `POST`, `DELETE reports/{report}/unsubscribe` | Whether the member gets it, stops it, gets it again | the member |
| `GET`, `POST /v1/report-emails/{token}` | What the link in an email to an address stops, and stopping it | whoever has the link |
| `GET`, `PUT settings/report-email` `{outside: bool}` | People without an account may get PDFs | `Organization.update` |

A report and its row in the list have `schedule` (`at`, `timezone`, `paused`), null for somebody who
may not change it, and `abilities` gains `schedule`. An edition has `automatic` and `held` (`code`,
`message`); a row in the list has the `held` of its latest waiting draft.

An address outside the organization gets a link with a random token that does one thing: stop these
emails. Opening it shows the title and the organization and stops nothing, since mail programs open
links by themselves; the button on the page stops them. It opens no report.

## Step 7

`GET …/editions/{edition}/presentation`: a `.pptx` of an issued edition, for who may open it. A
draft is refused with 409. It counts with the PDFs, twenty a minute for a person.

## Activity log

`report.created`, `report.updated` (once for each kept version), `report.deleted`,
`report.edition.prepared`, `report.edition.issued`, `report.edition.deleted`, `report.shared`, `report.schedule.updated`,
`report.sent`, `report.recipients.updated`, `organization.report_email.updated`. Each has the
title, period and version, and `origin` for an agent, the assistant or `schedule`. None has a figure.
