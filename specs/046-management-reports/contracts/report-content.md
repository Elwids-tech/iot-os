# Contract: The Content of an Edition

One JSON document. The API writes it. The portal's pages, on screen and full screen, the PDF, the agent tools
and the PowerPoint file read it, and none of them reads anything else. Its schema and fixtures go in
`contracts/reports/v1/`: `report-content.schema.json` and `fixtures/*.json`.

Issued editions are kept for years, so **a version of this document is never changed after it is
released**. A new field is optional. Anything else is `schema_version: 2`, and version 1 stays
readable for as long as an edition has it.

```json
{
  "schema_version": 1,
  "calculation_version": 1,
  "title": "Operations review", "subtitle": null,
  "organization": "Example Foods", "logo": true,
  "timezone": "Europe/London",
  "period": { "starts_on": "2026-11-01", "ends_on": "2026-11-30", "label": "November 2026", "days": 30, "counted_until": null },
  "compared": { "starts_on": "2026-10-01", "ends_on": "2026-10-31", "label": "October 2026", "days": 31, "counted_until": null },
  "pages": [
    {
      "id": "p1", "component": "figures",
      "message": { "text": "Energy fell 6%, and compressed air is the problem", "by": "person" },
      "body": { "text": "Three of five areas used less energy than their target.", "by": "platform" },
      "figures": [
        {
          "id": "f1", "label": "Energy", "of": { "name": "All 24 meters", "devices": 24 },
          "figure": "total", "unit": "kWh", "text": "138,800 kWh", "value": 138800,
          "compared_text": "148,000 kWh in October", "compared_value": 148000,
          "difference_text": "6.2% less than October", "difference_percent": -6.2,
          "per_day": { "text": "4,627 kWh a day", "compared_text": "4,774 kWh a day in October", "difference_text": "3.1% less a day" },
          "target": { "value": 137500, "text": "137,500 kWh", "difference_text": "1,300 kWh over target", "met": false },
          "verdict": "better", "limit": null, "price": null,
          "covered_percent": 99.2, "compared_covered_percent": 98.7,
          "marks": [], "from_edition": null, "problem": null
        }
      ]
    },
    {
      "id": "p2", "component": "comparison",
      "message": { "text": "Compressed air is the one area far over its target", "by": "person" }, "body": null,
      "comparison": {
        "columns": [{ "label": "Energy", "unit": "kWh", "figure": "total", "limit": null }],
        "draw": "bars", "bars": { "column": 0, "lowest": 0, "highest": 50000 }, "shares": null,
        "rows": [
          {
            "name": "Compressed air", "group": "g4",
            "cells": [{ "text": "18,900", "value": 18900, "compared_value": 16700, "difference_text": "+13.2%", "target": { "value": 16000, "difference_text": "2,900 over", "met": false }, "verdict": "worse", "marks": [], "problem": null }],
            "devices": [
              { "name": "Compressor 2", "device_uuid": "…", "reading": "Energy", "cells": [{ "text": "9,900", "value": 9900, "compared_value": 7500, "difference_text": "+32.0%", "target": null, "verdict": "worse", "marks": [], "problem": null }] }
            ]
          }
        ],
        "combined": { "name": "All areas", "cells": [{ "text": "138,800", "value": 138800, "compared_value": 148000, "difference_text": "−6.2%", "marks": [] }] },
        "described": "Compressed air used 18,900 kWh, 2,900 over its target. Three of five areas were under theirs."
      }
    },
    {
      "id": "p3", "component": "trend",
      "message": { "text": "Compressor 2 has run every night since 12 November", "by": "person" },
      "body": { "text": "A survey on 24 November found two leaks.", "by": "person" },
      "trend": {
        "kind": "use", "label": "Energy", "unit": "kWh", "bucket": "1d", "marked_from": "2026-11-12",
        "axis": { "lowest": 0, "highest": 800, "steps": [0, 200, 400, 600, 800] },
        "lines": [{ "kind": "target", "value": 533.3, "label": "Target, 533.3 kWh a day" }],
        "series": [{ "name": "Compressed air", "period": "current", "points": [["2026-11-01T00:00:00Z", 541.2, false]] }],
        "marks": [],
        "described": "Energy a day: between 324 kWh on 1 November and 680 kWh on 12 November. Target, 533.3 kWh a day.",
        "problem": null
      }
    },
    {
      "id": "p4", "component": "times",
      "message": { "text": "Store 1 was above −18 °C for 2 h 10 min", "by": "platform" }, "body": null,
      "times": {
        "figure": "time_above", "label": "Temperature above −18 °C", "limit": { "value": -18, "text": "−18 °C", "set_by": "person" },
        "highest": 21600, "steps": [0, 7200, 14400, 21600],
        "rows": [{ "name": "Store 1", "device_uuid": "…", "text": "2 h 10 min", "value": 7800, "compared_text": "5 h 30 min", "compared_value": 19800, "target": null, "spans": null, "marks": [], "problem": null }],
        "combined": { "text": "4 h 10 min", "value": 15000, "compared_text": "9 h 40 min", "compared_value": 34800, "target": { "value": 14400, "text": "4 h", "difference_text": "10 min over target", "met": false } },
        "described": "Store 1 was above the limit for longest."
      }
    },
    {
      "id": "p5", "component": "alerts",
      "message": { "text": "14 alerts, 8 fewer than in October", "by": "platform" }, "body": null,
      "alerts": { "count": 14, "compared_count": 22, "muted": 1, "shown_all": false, "problem": null,
        "groups": [{ "name": "Cold storage", "count": 8, "compared_count": 15, "longest": "Store 3 offline, 14 November, 16 h" }],
        "listed": [{ "uuid": "…", "name": "Store 1 too warm", "severity": "critical", "started_at": "2026-11-12T08:04:00Z", "lasted_text": "1 h 20 min", "active_at_end": false }] }
    },
    {
      "id": "p6", "component": "actions",
      "message": { "text": "Two repairs are under way, and we need one decision", "by": "person" }, "body": null,
      "actions": [{ "what": "Repair two air leaks on line 1", "who": "A. Example", "by_date": "2026-12-09", "state": "open", "note": "Booked" }],
      "decision": "Approve a second air dryer."
    },
    {
      "id": "p9", "component": "about",
      "message": { "text": "26 devices stand behind these pages", "by": "platform" }, "body": null,
      "coverage": [{ "name": "Cold storage", "devices": 5, "lowest_covered_percent": 97.8, "lowest_device": "Store 3" }],
      "devices": [{ "device": "Store 3", "reading": "Temperature", "group": "Cold storage", "measures": ["cold"], "covered_percent": 97.8, "compared_covered_percent": 98.7 }],
      "notes": [{ "code": "low_coverage", "message": "Store 3's Temperature has readings for 83.3% of November.",
                  "measures": ["temperature"], "devices": ["Store 3"] }]
    }
  ]
}
```

## Rules

- **Texts are ready to print.** Every figure has its value and its text. The text is written once,
  by the API, so that the page, the PDF, the slide and the agent say the same.
- **`verdict`** is `better`, `worse` or null. It is null unless the author said which way is better
  and both periods have readings for at least 90%. For several devices that is the average of their
  coverage; one device below 90% gives the mark `low_coverage` and its name in the notes.
- **`target.met`** is null while the target's own period has readings for less than 90%, and the text
  then gives the difference without a word for good or bad. What it is compared with does not matter.
- **While the period lasts** (`counted_until`) there is no verdict and no `met`, and a figure that adds
  up is not compared: three weeks are always less than a month. `counted_until` is null once it is over.
- **`per_day`** is there for a figure that adds up when the two periods have different numbers of days.
- **A difference** is a percentage for an amount, points for a share, and in its unit for a level: 2 °C is
  not a percentage of 20 °C.
- **A message** nobody wrote is the platform's, `by: platform`.
- **`marks`** are codes that point to a note: `low_coverage`, `use_after_gap`, `range_shortened`,
  `averages_differ`, `other_day_start`, `limit_not_confirmed` (drafts only). The notes of the last page have
  the same codes, and three of their own: `alerts_muted`, `period_open` and `compared_missing`.
- **An automatic edition** has the note `issued_automatically` in **Behind the figures**.
- **`of`** names what a figure covers. For one device it also has `device_uuid` and `reading`.
- **`devices`** of a row are what opening a group shows. They are always in the document, so that
  opening one in a meeting asks nothing of the platform. The PDF prints them when `print_devices`
  is set.
- **`bars.highest`** and `times.highest` are the length of the scale. The API works them out, as it
  does axes. A cell of a device that is not in the column is null.
- **`shares`** is there instead of `bars` for a `doughnut` or `pie`: `{ "whole_text": "138,800 kWh",
  "parts": [{ "row": 0, "percent": 13.6, "text": "13.6%", "from": 0.0, "to": 0.136 }],
  "others": null, "left_out": [] }`. `from` and `to` are parts of the circle, clockwise from the top.
  `others` is one part with its rows; `left_out` names rows without readings. `text` adds up to 100
  over the parts. In `others` each row has its own percentage.
- **`cost`** has `price` with its text, "At 0.20 EUR for each kWh", for both periods.
- **`problem`** has a code and a sentence: `no_readings`, `unit_changed`, `took_too_long`,
  `not_kept` (retention), `device_gone`, and in a draft also `calculating` and `unavailable`. The
  figure's value is then null. `no_readings` can be issued; the others cannot.
- **`from_edition`** names the edition a compared figure was taken from when its readings are no
  longer kept (step 4). Only one with the same reading, limit, period, zone and
  `calculation_version` is used.
- **A gap** is a point with nulls. No drawing joins over it.
- **Points** are time, value, lowest and highest. For `use` they are the bucket's start, the
  use and whether the bucket is cut. **`spans`** of a time are from, to and whether it was so, null
  for unknown.
- **`axis`** is worked out by the API. Neither drawing chooses its own.
- **`by`** never appears on a page or in the PDF of an issued edition. It is there for the history
  and for agents.
- A document is at most 2 MB.

## Fixtures

Each is a content document with what the drawings must agree on.

| Fixture | Shows |
| --- | --- |
| `management-month` | Every component. 24 meters in five groups against targets, cost, months of 30 and 31 days, a trend with a marked day, actions and a decision |
| `cold-chain-month` | Five stores of two makes above a limit, one without readings, when it was, a line with its limit and a gap, a figure without a verdict for low coverage |
| `maintenance-week` | Alerts by group, states with an unknown span, a week with a clock change, a meter that was offline for two days |
| `shares-month` | Production of eleven machines as a doughnut: a slice under 8%, two in "Others", one machine without readings |
| `day` | One day of 23 hours, use per hour, beside the same weekday a week earlier |
| `quarter` | A quarter beside the same quarter a year earlier, use per week with the target for a week, a part of a week at each end |
| `no-readings` | Every figure without readings, no logo, no target |
| `long` | 20 pages, long names, 30 rows that go on over pages |

The API's tests hold the PDF's text and the places of points, bars and gaps to each fixture. The
portal's tests hold the page to the same ones.

The API writes them from simulated machines: `UPDATE_CONTRACTS=1 go test ./domain/reports` in
`apps/api-go`. Without it, the same test fails when a fixture is not what the API would write now.
