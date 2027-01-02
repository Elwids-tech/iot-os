# Public API

Under `/api/v1/organizations/{organization}`, for a signed-in person with `Device.view` there. Each enters
`contracts/openapi/openapi.json` with `packages/api-client` in its pull request. All are reads.

## Alerts: additions (PR 1)

| Operation | Change |
| --- | --- |
| `GET alerts?for=me` | only the person's own ([data model](../data-model.md#for-you)); any other value is 422. Combines with every filter and with `group=source`, whose counts then cover only these |
| `GET alerts?sort=-severity` | critical, warning, info, and newest first within each. 422 with `group` |
| `GET alert-notifications/summary` | gains `waiting`, a whole number. 0 for someone who is not a member, as `for=me` is then empty |

Without the new parameters every answer stays as it is.

## `GET alert-readings?alerts[]=…` (PR 1)

1 to 100 distinct alert UUIDs; 422 otherwise. An alert that is not this organization's is left out of the
answer, as one that does not exist.

```json
{"data": [{
   "alert_uuid": "…",
   "watched": {
     "device_uuid": "…", "parameter_uuid": "…", "name": "Temperature", "unit": "°C",
     "precision": 1,
     "limit": {"kind": "compare", "operator": "gt", "value": 5},
     "sustained_seconds": 600},
   "reading": {"value": 8.4, "quality": "good", "uncertain": false, "source_bad": false,
     "observed_at": "…", "received_at": "…"}}],
 "meta": {"readings_available": true}}
```

- `limit` is the `condition` of an alert's `trigger` today, and is null by the same rule or when the
  comparison is over a window. Then `reading` is null too.
- `watched` is the nearest reading when several feed the alert, as the first in the alert page's `trigger`.
- `watched` is null for offline alerts, places and stopped definitions that no longer name a reading.
- `readings_available` is false when the runtime did not answer. Every `reading` is then null, and the
  rest is still sent, with 200.

## `GET device-readings?devices[]=…` (PR 2)

1 to 100 distinct device UUIDs; 422 otherwise. A device that is not this organization's is left out.

```json
{"data": [{
   "device_uuid": "…",
   "reading": {
     "parameter_uuid": "…", "key": "temperature", "label": "Temperature", "unit": "°C",
     "data_type": "number", "precision": 1,
     "value": 8.4, "quality": "good", "uncertain": false, "source_bad": false,
     "observed_at": "…", "received_at": "…"},
   "alert": {"uuid": "…", "severity": "warning"}}],
 "meta": {"readings_available": true}}
```

- `reading` is the main one ([R7](../research.md#r7-the-main-reading)), null when the device never
  reported. When its profile names none of the readings it has, it is the first the runtime holds.
- `alert` is set when an active alert made it the main one. An alert of an automation that is muted now,
  or of an execution that has stopped, does not.
- A hosted device (spec 031) answers as any other. Nothing about the adapter or gateway behind it is sent.

## Tests each operation needs

Every documented status; another organization's UUIDs absent; a member without `Device.view` gets 403; a
runtime that fails or answers late; and for `for=me`: told only, assigned only, both (once), told to
somebody else, no longer a member, muted, older than the bell keeps.
