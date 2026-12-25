# Between the API and the runtime

Versioned schemas with fixtures and cases in `contracts/internal`, listed in
`catalogue.json`, added by the pull request that first sends or accepts each.

## `control/device.thresholds.v1`

```json
{"organization_uuid": "…", "device_uuid": "…", "revision": 7, "time_zone": "Asia/Colombo",
 "parameters": [{"parameter_uuid": "…", "set_uuid": "…", "kind": "numeric",
                 "definition": {"ranges": [], "hold_seconds": 300, "margin": 0.5}}]}
```

Only alerting sets are sent. An empty `parameters` removes them all. A revision not higher
than the one held is acknowledged and ignored. Until PR 9 the kinds are `numeric` and
`values`; the schema refuses others. A document for another organization than the one held
starts the device's alerts afresh without a transition: the control plane ends the old
organization's alerts with the move.

## `events/device.thresholds.applied.v1`

`organization_uuid`, `device_uuid`, `revision`, optional `error`.

## `events/threshold.transition.v1`

`organization_uuid`, `device_uuid`, `set_uuid`, `parameter_uuid`, `condition`, `episode`,
`sequence`, `transition` (`raised`, `worsened`, `eased`, `cleared`, `ended`), `level`,
`value`, `observed_at`, optional `reason`, and for counters `period_start`, `period_end`.

`observed_at` is when the hold completed, or when changed thresholds applied; `value` is the
reading judged, null when none was current. `episode` rises with each alert but does not start
at 1. The event id is derived from device, parameter, condition, episode and sequence. The API
applies each once, orders the changes of an alert by `sequence`, ignores a transition for an alert it already ended, and counts the
allowance on `raised` only.

## `state/internal.control-state`

Gains `thresholds`: the documents in effect, for a runtime that starts empty. Adding a
property is checked against the schema's rules for unknown keys; if they refuse it, the
state contract takes a new version.

## Runtime internal `POST /internal/thresholds/preview`

One proposed definition and up to 50 devices; returns for each the number of alerts, the
worst level, or for counters the periods over, and `history_from`. Stops after 20 seconds.

## `contracts/push/v2/alert-push`

As v1 with `kind: threshold`, the reading's name and level in place of the automation. The
portal's service worker accepts both, and ships before the first v2 is sent.

## Order of release

The API must accept the new events before a runtime sends them, and the runtime the new
control message before the API sends it, or each is dead-lettered. Nothing is sent until
someone saves an alerting set, so releasing both together is safe; a document not applied
within two minutes is sent again.
