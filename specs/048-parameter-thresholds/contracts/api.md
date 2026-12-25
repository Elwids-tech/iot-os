# Public API

Under `/api/v1/organizations/{organization}`. Each enters
`contracts/openapi/openapi.json` with `packages/api-client` in its pull request. Writes need
`Threshold.manage`; reads need `Device.view`. Another organization answers 404.

| Operation | Does |
| --- | --- |
| `GET thresholds?profile=&device=` | sets with recipients, mute and how many devices have each in force |
| `GET thresholds/effective?devices=a,b` | what applies to up to 100 devices: parameter, set, ranges, values or limits, source (`profile` or `device`), current period and use |
| `PUT thresholds` | save one set: `profile`, `parameter`, optional `device`, `revision`, `definition`, `recipients`, `notify_on_clear`. 409 on a stale revision, 422 on a rule of [the data model](../data-model.md) |
| `DELETE thresholds/{set}` | remove a set; an override's device follows the profile again |
| `PUT thresholds/mute` | `muted`, `set` or `device` or both, optional `minutes` (1 to 43,200) |
| `POST thresholds/preview` | `profile`, `parameter`, `definition`, optional `device`: counts per device over 7 days, `truncated`, `history_from` |
| `GET thresholds/offers?profile=` or `?device=` | whether to offer, and the parameters |
| `POST thresholds/offers/dismiss` | `profile` |

Changed operations:

- Alerts list and detail accept and return `kind: threshold`, with `severity`, and in the
  detail a `threshold` block (parameter, condition, unit, boundary) and `history`.
- Device list, detail and health count and name threshold alerts.
- The agents' `list_alerts` kinds gain `threshold` (`contracts/agents/tools.json`).
- The move review lists thresholds that will stop watching the devices.
- Notification preferences gain a `thresholds` email choice.

Integration reads and webhooks are unchanged: they stay about automations.
