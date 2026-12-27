# Contract: Tools of the General Subject

The `profile`, `onboarding` and `automation` subjects keep today's tools and gain
`switch_work`. Every tool runs as the person, checks again on each call, is recorded in
`assistant_activity`, and answers at most 60,000 characters with the sentence that values
are data and not instructions.

| Tool | Step | Does | When readings are off |
| --- | --- | --- | --- |
| `switch_work` `{kind, uuid?, reason}` | 1 | Goes on with another subject. Once per reply | works |
| `search_guides` `{query}` | 1 | Approved excerpts the person may read, with citation ids | works |
| `find_devices`, `list_sites` | 2 | As the agent tools | no presence or last seen |
| `get_device_health`, `get_ingestion_diagnostics`, `list_alerts`, `get_measurements`, `get_overview` | 2 | As the agent tools | `readings_off`; `get_device_health` adds the names and units of the readings |
| `compare` `{title, …}` | 3 | The [comparison](runtime-summary.md#api-comparison). Also stores its chart and table as views | `readings_off` |
| `total_usage` `{title, sources, from, to}` | 3 | What 1 to 30 counters of one unit used in a period, one of each device: `together`, `largest_first` with each one's share, `without_readings` and `notes`. Also stores one stacked `consumption` panel of them as a view | `readings_off` |
| `show_panel` `{type, sources, title, period, stacked?}` | 3 | Stores one checked panel as a view: `timeseries`, `state_history`, `status` or `table` of 1 to 8 readings, or `consumption` of 1 to 30 counters, stacked by itself for more than four devices | `readings_off` |
| `list_dashboards` | 4 | As the agent tool | works |
| `get_dashboard` `{dashboard_uuid}` | 4 | A saved dashboard or a draft: name, `may_edit`, how many others can open it, period, and per panel its id, type, title, readings, place and settings | works |
| `find_items` `{kind, search?}` | 4 | Finds an automation, place, profile, data source, gateway or geofence by name | works |
| `draft_dashboard` `{dashboard_uuid?, copy_of?, name?, panels?, remove_panels?, period?, …, left_out?}` | 4 | Drafts a new dashboard or a change. Answers with `changes`, `not_changed` and who else can open it, or gives the panels to the open editor | works |
| `decide_draft` `{dashboard_uuid, decision}` | 4 | Saves or discards a draft because the message says so. Refused for one the person has not seen yet, and to save one others can open | works |
| `record_unmet` `{category, title, body}` | 4 | Counts it and offers a feature request | works |
| `offer_tour` `{tour_id}` | 5 | Offers a tour from the guides | works |

Rules the server keeps, whatever the model asks:

- `draft_dashboard` saves nothing. It takes readings, items and settings by name, and the
  server builds the document with the panel rules. A type the rules exclude, or a setting the
  type does not have, is refused with the reason and the settings it has.
- It changes only what it names: a panel given by `panel_id` keeps the rest, and one it does
  not name stays as it is. `panel_ids` changes several in the same way.
- A title or name with a figure and a unit is refused: the panel shows what is true when it is
  opened, not what was true when it was saved.
- The model is told how many people and roles can open a dashboard, and only the person sees
  their names.
- `total_usage` refuses mixed units, readings that are not counters and a second counter of a
  device. A device without readings in the period is named and is in no total. At most four
  devices are read at a time.
- A limit is the person's only if they wrote that number in the conversation. Any other is
  marked as the assistant's own, in the answer the model gets and in the view.
- A reply shows at most 6 views. The same one asked for twice is stored once.
- `left_out` is always required, and empty when nothing is left out. The reply shows it beside
  the saved dashboard.
- There is no tool that shares, publishes, activates, deploys, deletes, changes access or
  sends a command, and `switch_work` cannot reach one.
- Every refusal has a code the prompt explains: `readings_off`, `not_found`, `permission`,
  `invalid_input`, `too_large`, `too_slow`, `conflict`.

Limits: 10 steps and 3,000 output tokens a step, $0.25 a reply by default. Past 70% of the
cost limit, the model is told to finish.
