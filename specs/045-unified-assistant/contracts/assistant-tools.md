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
| `get_device_health`, `get_ingestion_diagnostics`, `list_alerts`, `get_measurements`, `get_overview` | 2 | As the agent tools | `readings_off` |
| `compare` `{title, …}` | 3 | The [comparison](runtime-summary.md#api-comparison). Also stores its chart and table as views | `readings_off` |
| `show_panel` `{type, sources, title, period}` | 3 | Stores one checked panel as a view: `timeseries`, `consumption`, `state_history`, `status` or `table`, of 1 to 8 readings | `readings_off` |
| `list_dashboards`, `get_dashboard` | 4 | As the agent tools | works |
| `save_dashboard` `{dashboard_uuid?, revision?, name, panels, left_out}` | 4 | Saves, or answers `needs_confirmation` with a proposal, or gives the panels to the open editor | works |
| `record_unmet` `{category, title, body, alternative}` | 4 | Counts it and offers a feature request | works |
| `offer_tour` `{tour_id}` | 5 | Offers a tour from the guides | works |

Rules the server keeps, whatever the model asks:

- `save_dashboard` takes devices, readings, a panel type and a title. The document is built by
  the server with the panel rules, so the model cannot write settings that mislead. A type
  the rules exclude is refused with the reason.
- A limit is the person's only if they wrote that number in the conversation. Any other is
  marked as the assistant's own, in the answer the model gets and in the view.
- A reply shows at most 6 views. The same one asked for twice is stored once.
- `left_out` is required when the conversation showed something no panel can. The reply
  shows it beside the saved dashboard.
- There is no tool that shares, publishes, activates, deploys, deletes, changes access or
  sends a command, and `switch_work` cannot reach one.
- Every refusal has a code the prompt explains: `readings_off`, `not_found`, `permission`,
  `invalid_input`, `too_large`, `too_slow`, `conflict`.

Limits: 10 steps and 3,000 output tokens a step, $0.25 a reply by default. Past 70% of the
cost limit, the model is told to finish.
