# Contract: Reports for a Person's Own Agent

In `contracts/agents/go-tools.json`, in the pull request that builds them. The tools for
[places](#places-and-grouped-figures) come first and need no report. The rules of
[agents](../../../docs/features/agents.md) hold: the person's permissions on every call, the
organization's switch, 120 calls a minute, at most 60,000 characters in an answer, activity
recorded without values.

| Tool | Level | Takes | Answers |
| --- | --- | --- | --- |
| `list_reports` | Read | `search?`, `cursor?`, `limit?` | Each report the person may open: title, author, `may_edit`, its editions with period, state and version (the 12 newest, and `editions_total`), `portal_url` |
| `get_report` | Read | `report_uuid`, `edition_uuid?`, `page_id?` | `revision`, the definition, and one edition's [content](report-content.md): the newest draft the person may edit, else the newest issued edition. `portal_url`, `pdf_url` |
| `save_report` | Read and drafts | [Below](#save_report) | The content as `get_report` gives it, without the definition the agent just sent, with `to_do` and `replaced` |
| `list_alerts`, extended | Read | `raised_from?`, `raised_to?` beside what it takes today | As today |

- **Chart values.** Without `page_id`, a chart has at most 60 points for each series and says
  so. With it, that page comes with all its points. An answer that would still be too long
  leaves out points first, then when it was, the rows of devices, and last all but the words; the
  page says so in `left_out`.
- **Links** open the portal. Neither works without signing in.
- **A reader** (shared to view) gets issued editions only.

The portal's assistant reads with the first two as well and drafts with `draft_report`, which takes
what `save_report` takes, with `reasons` for the pages and `left_out`, and saves nothing
([step 3](api.md#step-3)). An agent does not have it.

## `save_report`

| Argument | Notes |
| --- | --- |
| `report_uuid`, `revision` | Both for a change. Neither for a new report |
| `edition_uuid` | Which draft. Not needed when there is one |
| `period` | `{starts_on, ends_on}`. For a new report. For one that is there, dates without an edition prepare that period: `definition` and `texts` are saved with it. `get_report` names the next one as `next_period` |
| `definition` | [As the portal saves it](../data-model.md#the-definition). For a change it may be left out |
| `texts` | By page id: `message`, `body`, `actions`, `decision`, `marked_day`, `listed`. A page or a field not named keeps what it has, and null clears it |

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
| A period that has an edition already | `period_exists`: change its draft, or ask the person to correct it |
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
- A person's own text is replaced only when the agent sends that text, or takes its page away. The
  answer names each under `replaced`, with the words.
- A title and a subtitle an agent sets have no figure: they stay for every period.
- No tool issues, sends, shares, schedules or deletes.

**What the tool's description says**, since it is all an agent reads: ask who the report is for if
the person did not say, one message for each page with the conclusion in it, at most
five sentences in the summary, no action, target or decision that the person did not give, no figure that is not in `content`, a doughnut or pie only for parts of one whole, no cause that nobody gave,
and to show the person the link.

## Places and grouped figures

For own agents and the portal's assistant alike, level Read, with `Device.view`. Places also need
`Entity.view`: without it, grouping by place answers `permission`, and the other ways work.

| Tool | Takes | Answers |
| --- | --- | --- |
| `list_places` | `entity_uuid?` (null: the top), `search?`, `levels?` 1 to 3, `cursor?`, `limit?` | Each place: `uuid`, name, `type`, `path`, how many places are directly below and how many devices in all; and how many devices have no place |
| `find_readings` | `within`, `search?` | Each reading the devices there have: name, unit, kind, its states, how many devices have it and the `parameter_uuid` for each profile; and the devices without any that fits `search` |
| `group_figures` | [Below](#group_figures) | Finished figures for each group |
| `find_devices`, extended | As today | Each device also with its `place`: `uuid`, name, `path` |

`within` is up to 10 places and devices together: `[{"entity_uuid": "…"}, {"device_uuid": "…"}]`. Empty
means every device of the organization. A place means everything in it and below it, and the
places that are members of it.

### `group_figures`

| Argument | Notes |
| --- | --- |
| `within` | As above |
| `by` | `places`, `profiles`, `tags`, `devices` or `named` (each thing in `within` is one group) |
| `level` | For `places`: an entity type's UUID. Left out: the places directly below each one in `within` |
| `readings` | 1 to 10 `parameter_uuid`, one for each profile, as `find_readings` gives them. Left out for `devices_now` and `alerts` |
| `figure` | One [of the figures of a report](../data-model.md#figures) that several devices can have; or `latest_average`, `latest_lowest`, `latest_highest`, `devices_now` (online, offline, unknown), `alerts`. `average_above` and `average_below` are of one device each, so only with `by: devices` |
| `from`, `to` | For figures over a period |
| `compared_from`, `compared_to` | Another period to measure against |
| `limit` | For times above or below one, and the averages on either side of it |
| `price` | `{amount, currency}`, with the figure `cost` and only there |
| `count_together` | Devices the person said belong in the sum, although they stand above others |
| `title`, `draw` | In the portal's assistant only: the one call that carries the answer has a title, and its groups then stand below the text as `bars`, `doughnut` or `table`. The answer to it has `shown_below_your_answer` |

```json
{
  "figure": "total", "unit": "kWh", "from": "…", "to": "…", "compared_from": "…", "compared_to": "…",
  "groups": [
    { "place": { "uuid": "…", "name": "Line 2", "path": "RiversidePlant/Line2" }, "devices": 8,
      "value": 42300, "share_percent": 34.1, "compared": 36900, "difference": 5400, "difference_percent": 14.6,
      "difference_in_words": "Line 2 used 5,400 kWh (14.6%) more than in the period before",
      "part_of_change_percent": 71.0, "covered_percent": 98.2 }
  ],
  "together": { "devices": 24, "value": 124100, "compared": 116500 },
  "directly_here": { "devices": 1, "value": 2100 },
  "above_others": [
    { "devices": [{ "uuid": "…", "name": "Main incomer" }], "place": "RiversidePlant", "value": 131000,
      "measured_below": 124100, "meters_below": 24, "difference": 6900 }
  ],
  "not_in_it": [
    { "why": "no_readings", "devices": 1, "names": ["Oven 3"] }
  ],
  "moved": [
    { "device": { "uuid": "…", "name": "Compressor 4" }, "from": "RiversidePlant/Line1", "at": "2026-11-17T09:20:00Z" }
  ],
  "notes": [{ "code": "low_coverage", "message": "…" }]
}
```

- Groups are ordered by the figure, the largest first. Beyond 30, the rest is one group with `others`,
  how many it holds. A figure that is a time also has `value_text`, such as "3 h 20 min".
- `directly_here` is what stands at the place itself and in none of the groups. `together` has it, and
  does not have `above_others`.
- `above_others` holds a counter that has others at places below it and measured at least 90% of what
  they did. Several at one place are one entry. One that measured less contains none of them: it is in
  the sum, and the note `not_a_main_meter` names it.
- `together` of an average is the average of the devices. `share_percent` is only for figures that add
  up. Both are left out when a device is in two groups, which `in_two_groups` names.
- `groups_without_a_figure` names places that have no device with this reading.
- `not_in_it.why` is `no_readings`, `other_unit`, `no_fitting_reading`, `no_place`, or the code of what
  kept a reading from being read, such as `not_kept` or `took_too_long`. The unit most devices have is
  used. Those with another one can be asked for on their own.
- Two readings of one device are accepted only where each has a place of its own.
- `devices_now` gives each group `online`, `offline`, `unknown` and `never_seen`, and names the offline
  ones. `alerts` gives how many were raised, and of those `still_open`, `critical` and `muted`.
- `limit_chosen_by` is in the assistant's answer only: the person, or the assistant itself.

**It refuses**: `too_many`, with how many readings it would be and the size of each place below;
`invalid_input` for a reading that is of another kind, or a figure that does not fit it; `too_slow`;
and in the portal's assistant `readings_off`. `list_places` and `find_readings` hold names only, so
they work while reading data is off.

**What the assistant is told**, beside the tools:

- A tagged place is used as it is. A place named in words is looked up. When two have the name, ask,
  with their paths.
- Start with `find_readings`. When one reading fits the question, use it and name it. When two fit,
  such as energy in and energy out, ask once.
- Take the level that the person names. Otherwise take the places directly below.
- For "why" or "what changed", compare with the period before, go into the group with the largest
  `part_of_change_percent`, and stop after three levels or when one device stands out. Say what the
  readings show. Offer a cause only as something to check.
- Give the one call that carries the answer a title. The steps before it have none.
- Say how many devices the answer covers. When a note says `low_coverage`, say so before calling a
  figure better or worse. Name what is in `not_in_it`, `above_others` and `moved` when
  it matters for the answer.
- When something was asked that these tools cannot answer, say what is missing, such as a meter on a
  line or devices without a place.
