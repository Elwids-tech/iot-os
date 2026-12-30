# Contract: The Content of an Edition

One JSON document. The API writes it. The portal's page, the PDF, the agent tools and the
presentation read it, and none of them reads anything else. Its schema and fixtures go in
`contracts/reports/v1/`: `report-content.schema.json` and `fixtures/*.json`.

Issued editions are kept for years, so **a version of this document is never changed after it is
released**. A new field is optional. Anything else is `schema_version: 2`, and version 1 stays
readable for as long as an edition has it.

```json
{
  "schema_version": 1,
  "calculation_version": 1,
  "title": "Cold storage", "subtitle": "Stores 1 and 2",
  "organization": "Example Foods", "logo": true,
  "paper": "a4", "timezone": "Europe/London",
  "period": { "starts_on": "2026-11-01", "ends_on": "2026-11-30", "label": "November 2026", "days": 30, "counted_until": null },
  "compared": { "starts_on": "2026-10-01", "ends_on": "2026-10-31", "label": "October 2026", "days": 31 },
  "sections": [
    {
      "id": "s2", "kind": "figures", "title": "Key figures",
      "headline": { "text": "Both stores stayed colder than in October", "by": "person" },
      "commentary": { "text": "Door seal replaced on the 12th.", "by": "person" },
      "figures": [
        {
          "id": "f1", "label": "Time above −18 °C", "device": "Cold store 1", "reading": "Temperature",
          "device_uuid": "…", "parameter_uuid": "…",
          "figure": "time_above", "unit": "s", "text": "2 h 10 min", "value": 7800,
          "compared_text": "5 h 40 min", "compared_value": 20400,
          "difference_text": "3 h 30 min less", "difference_percent": -61.8,
          "verdict": "better", "limit": { "value": -18, "set_by": "person" },
          "covered_percent": 99.2, "compared_covered_percent": 98.7,
          "marks": [], "from_edition": null, "problem": null
        }
      ]
    },
    {
      "id": "s3", "kind": "chart", "title": "Temperature",
      "headline": null, "commentary": null,
      "chart": {
        "kind": "line", "unit": "°C",
        "axis": { "lowest": -26, "highest": -14, "steps": [-26, -22, -18, -14] },
        "limit": { "value": -18, "label": "Limit −18 °C" },
        "series": [
          { "name": "Cold store 1", "period": "current",
            "points": [["2026-11-01T00:00:00Z", -21.4, -22.0, -20.1], ["2026-11-01T02:00:00Z", null, null, null]] }
        ],
        "described": "Cold store 1 stayed between −24.0 °C and −16.2 °C. There are no readings from 14 to 16 November.",
        "problem": null
      }
    },
    {
      "id": "s4", "kind": "alerts", "title": "Alerts",
      "alerts": { "count": 4, "compared_count": 9, "muted": 1, "shown_all": true,
        "listed": [{ "uuid": "…", "name": "Cold store 1 too warm", "severity": "critical", "started_at": "2026-11-12T08:04:00Z", "lasted_text": "1 h 20 min", "active_at_end": false }] }
    },
    {
      "id": "s9", "kind": "about", "title": "About the data",
      "coverage": [{ "device": "Cold store 1", "reading": "Temperature", "covered_percent": 99.2, "compared_covered_percent": 98.7 }],
      "notes": [{ "code": "gap", "message": "Cold store 1 sent nothing from 14 to 16 November." }]
    }
  ]
}
```

## Rules

- **Texts are ready to print.** Every figure has its value and its text. The text is written once,
  by the API, so that the page, the PDF, the slide and the agent say the same.
- **`verdict`** is `better`, `worse` or null. It is null unless the author said which way is better
  and both periods have readings for at least 90%.
- **`marks`** are codes that point to a note: `low_coverage`, `use_after_gap`, `range_shortened`,
  `averages_differ`, `other_day_start`, `limit_not_confirmed` (drafts only).
- **An automatic edition** has the note `issued_automatically` in **About the data**.
- **`problem`** has a code and a sentence: `no_readings`, `unit_changed`, `took_too_long`,
  `not_kept` (retention), `device_gone`. The figure's value is then null. `no_readings` can be
  issued; the others cannot.
- **`from_edition`** names the edition a compared figure was taken from when its readings are no
  longer kept (step 4). Only one with the same reading, limit, period, zone and
  `calculation_version` is used.
- **A gap** is a point with nulls. No drawing joins over it.
- **Points** are time, value, lowest and highest. For `use` they are the bucket's start, the
  use and whether the bucket is cut. A `states` series has `spans`: from, to, state and
  label, null for unknown.
- **`axis`** is worked out by the API. Neither drawing chooses its own.
- **`by`** never appears on a page or in the PDF of an issued edition. It is there for the history
  and for agents.
- A document is at most 2 MB.

## Fixtures

Each is a content document with what the drawings must agree on.

| Fixture | Shows |
| --- | --- |
| `energy-month` | Months of 30 and 31 days, use per day beside the month before, a meter that was offline for two days |
| `limits-month` | A line with its limit and a gap, alerts, a figure without a verdict for low coverage |
| `day` | One day of 23 hours, use per hour, beside the same weekday a week earlier |
| `running-week` | States with an unknown span, a week with a clock change |
| `no-readings` | Every figure without readings, no logo |
| `long` | 20 sections, long names, page breaks |

The API's tests hold the PDF's text and the places of points, bars and gaps to each fixture. The
portal's tests hold the page to the same ones.
