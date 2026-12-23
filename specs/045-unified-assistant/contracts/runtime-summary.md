# Contract: Reading Summaries

## Runtime: `GET /internal/measurements/summary`

Internal, called by the API only. One numeric reading of one device.

| Query | Notes |
| --- | --- |
| `organization_uuid`, `device_uuid`, `parameter_uuid` | required |
| `from`, `to`, `retention_days` | as `/internal/measurements/history` |
| `limit` | optional number |

```json
{"data": {
  "from": "2026-12-16T00:00:00Z", "to": "2026-12-23T00:00:00Z",
  "unit": "kW", "data_type": "number",
  "count": 10080, "first_at": "…", "last_at": "…",
  "sum": 143136.0, "min": 0.2, "max": 31.4,
  "held_ms": 604200000, "held_sum": 8579340.0,
  "limit": {"value": 8,
    "above": {"count": 6100, "sum": 131000.0, "held_ms": 366000000, "held_sum": 7860000.0},
    "below": {"count": 3980, "sum": 12136.0, "held_ms": 238200000, "held_sum": 719340.0},
    "crossed_up": 42, "crossed_down": 41}}}
```

Rules:
- Readings are taken by observed time, with quality `good` or unset.
- A reading holds until the next one, or for the pause limit when the next is later than
  that. The limit is three times the median spacing. The last reading holds no longer than
  `to` or the pause limit.
- `held_sum` is value times seconds held, so an average over time is
  `held_sum / (held_ms / 1000)`.
- A value equal to the limit counts as above. A crossing is counted between two readings
  with no pause between them.
- Sums and counts, not averages, so the API can join the parts of a moved device.
- No readings: `count` 0 and the figures null, with status 200.
- Mixed units in the range: 422 with the message history gives for a changed unit.
- 422 for a bad range, 504 when it takes longer than 25 seconds.

## API: comparison

`POST /v1/organizations/{organization}/measurements/comparison`, permission `Device.view`,
30 a minute on a counter of its own: the plain limits share one per person, so charts would
otherwise use up the message limit. POST because the request is a document; it changes nothing.

```json
{"series": [
   {"device_uuid": "…", "parameter_uuid": "…", "from": "…", "to": "…"},
   {"device_uuid": "…", "parameter_uuid": "…", "from": "…", "to": "…"}],
 "limit": 8, "bucket": "1d"}
```

- 2 to 4 series: readings over one period, or one reading of one device over several. The same
  reading and period twice is refused.
- All of one unit and one kind (number, counter or state), or 422 naming the ones that
  differ. `limit` is for numbers, `bucket` (`1h`, `1d`, `1w`, `1mo`, `1y`; a day when left
  out) for counters. More than 400 buckets in a series is refused.
- Buckets start where the device's day starts, in its own time zone.
- A device the person may not see gives the answer of one that does not exist: 404.

```json
{"data": {
  "kind": "number", "unit": "kW", "limit": 8, "bucket": null,
  "series": [{"device": {"uuid": "…", "name": "…"}, "parameter": {"uuid": "…", "name": "Active power"},
     "from": "…", "to": "…", "timezone": "Europe/London", "covered_percent": 99.9,
     "last_reading_at": "…"}],
  "figures": [
    {"key": "average", "unit": "kW", "values": [14.2, 11.6], "difference": -2.6, "difference_percent": -18.3},
    {"key": "time_above", "unit": "s", "values": [50400, 30000], "texts": ["14 h", "8 h 20 min"],
     "difference": -20400, "difference_text": "-5 h 40 min", "difference_percent": -40.5}],
  "notes": [{"code": "low_coverage", "series": 1, "message": "…"}]}}
```

Figure keys:

| Kind | Keys |
| --- | --- |
| number | `average`, `average_over_time`, `lowest`, `highest`; with a limit `time_above`, `time_below`, `average_above`, `average_below`, `times_above` (how often it rose above) |
| counter | `total`, `average_per_bucket`, `highest_bucket`, `lowest_bucket`; the buckets themselves are in each series, as `buckets` |
| state | `time_in:<value>` for each value, with its `label`; `changes` |

- `difference` is given for two series, second minus first, and is null when either value is
  missing. Percent is null when the first value is zero.
- Durations are in seconds with `texts` in words, so nobody has to convert them.
- Values from 100 up have two decimals, smaller ones four significant digits, percentages one
  decimal. Differences are taken before rounding.
- A bucket cut by the period counts in the total only, unless every bucket is cut.
- `last_reading_at` is null for a state, whose history gives times in each state, not readings.
- Notes, each with the place of the series it is about or null for all: `time_zones_differ`,
  `low_coverage` (readings for less than 90% of the period so far), `averages_differ` (the two
  by more than 5%), `range_shortened` (older than the readings kept), `partial_bucket`,
  `changes_not_counted` (a state that changed too often for its timeline to be complete).
