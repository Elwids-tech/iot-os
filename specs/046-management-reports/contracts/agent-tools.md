# Contract: Reports for a Person's Own Agent

In `contracts/agents/go-tools.json`, in the pull request that builds them. The rules of
[agents](../../../docs/features/agents.md) hold: the person's permissions on every call, the
organization's switch, 120 calls a minute, at most 60,000 characters in an answer, activity
recorded without values.

| Tool | Level | Takes | Answers |
| --- | --- | --- | --- |
| `list_reports` | Read | `search?`, `cursor?`, `limit?` | Each report the person may open: title, author, `may_edit`, its editions with period, state and version, `portal_url` |
| `get_report` | Read | `report_uuid`, `edition_uuid?`, `page_id?` | `revision`, the definition, and one edition's [content](report-content.md): the newest draft the person may edit, else the newest issued edition. `portal_url`, `pdf_url` |
| `save_report` | Read and drafts | [Below](#save_report) | The same as `get_report`, with `to_do` |
| `list_alerts`, extended | Read | `raised_from?`, `raised_to?` beside what it takes today | As today |

- **Chart values.** Without `page_id`, a chart has at most 60 points for each series and says
  so. With it, that page comes with all its points. An answer that would still be too long
  leaves out points before anything else.
- **Links** open the portal. Neither works without signing in.
- **A reader** (shared to view) gets issued editions only.

## `save_report`

| Argument | Notes |
| --- | --- |
| `report_uuid`, `revision` | Both for a change. Neither for a new report |
| `edition_uuid` | Which draft. Not needed when there is one |
| `period` | `{starts_on, ends_on}`. For a new report; with step 4 also to prepare the next period |
| `definition` | [As the portal saves it](../data-model.md#the-definition). For a change it may be left out |
| `texts` | By page id: `message`, `body`, `actions`, `decision`, `marked_day`. A page not named keeps what it has |

**It answers** after saving, waiting up to 20 seconds for the figures:

```json
{
  "report": { "uuid": "…", "title": "Cold storage", "revision": 3, "private": true },
  "edition": { "uuid": "…", "state": "draft", "starts_on": "2026-11-01", "ends_on": "2026-11-30" },
  "calculating": false,
  "content": { "schema_version": 1 },
  "to_do": [
    { "code": "unconfirmed_number", "page_id": "s1", "message": "“35 kWh” matches no figure of this report. The person confirms it in the portal, or correct it." },
    { "code": "limit_not_confirmed", "page_id": "s2", "message": "The person has not confirmed the limit of −18 °C." }
  ],
  "portal_url": "…", "pdf_url": "…"
}
```

**It refuses**, and saves nothing:

| When | `code` |
| --- | --- |
| A field for a value, a point or a difference, or any other unknown field | `values_not_accepted`: "Figures are calculated from the readings you name. Remove `value`." |
| A reading the device does not have, a figure that does not fit it, two units in a chart | `invalid`, with the field and what is possible |
| The report changed since it was read | `outdated`: read it again |
| An issued edition | `issued`: it does not change. The person can correct it in the portal |
| More than one draft and none named | `choose_edition`, with the drafts |

**Rules the server keeps**

- A new report is private to the person. A change keeps who can open it, and the answer says
  how many others can.
- Every save is a version with `origin: agent`, which the person can undo.
- A limit an agent sets or changes is stored with `set_by: agent`, whatever it sends. One it
  leaves alone keeps what it had.
- Targets, prices, actions and the decision are kept as `set by agent` and marked until the person
  confirms them, because the platform cannot see whether the person gave them.
- `[[a question]]` in a text asks the person, and the edition cannot be issued while it is there.
  The tool's description tells agents to use it for a cause they were not told.
- A person's own text is replaced only when the agent sends that text. The answer names each
  one it replaced.
- No tool issues, sends, shares, schedules or deletes.

**What the tool's description says**, since it is all an agent reads: ask who the report is for if
the person did not say, one message for each page with the conclusion in it, at most
five sentences in the summary, no action, target or decision that the person did not give, no figure that is not in `content`, a doughnut or pie only for parts of one whole, no cause that nobody gave,
and to show the person the link.
