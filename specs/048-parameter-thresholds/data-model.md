# Data Model: Parameter Thresholds

Names are those planned; [plan.md](plan.md) says which pull request adds each. API tables go
in new files under `apps/api-go/database/platform`, runtime tables in
`services/runtime/internal/storage/schema.sql`.

## API (`public`)

### `threshold_sets`

One organization's thresholds for one parameter, or the override for one device.

| Field | Meaning |
| --- | --- |
| `uuid` | public identity |
| `organization_id`, `device_profile_id`, `parameter_uuid` | what it applies to |
| `device_id` | null for the profile; set for an override |
| `kind` | `numeric`, `values` or `counter`, from the parameter's data type and kind |
| `unit` | the parameter's unit when written; a different one now stops alerting |
| `definition` | see below |
| `recipients` | user ids, at most 20 |
| `notify_on_clear` | default true |
| `revision` | rises with every save; a stale save answers 409 |
| `created_by`, `updated_by`, timestamps | |

Unique: (organization, parameter) without a device, and (organization, parameter, device).

`definition`, by kind:

```json
{"ranges": [{"key": "r1", "from": null, "label": "Normal", "level": "normal", "alert": false},
            {"key": "r2", "from": 5, "label": "Warm", "level": "warning", "color": "#2e90fa", "alert": true},
            {"key": "r3", "from": 8, "label": "Too warm", "level": "critical", "alert": true}],
 "hold_seconds": 300, "margin": 0.5}
```

```json
{"values": [{"value": "true", "label": "Open", "level": "critical", "alert": true}],
 "hold_seconds": 300}
```

```json
{"limits": [{"key": "l1", "label": "High use", "level": "warning", "amount": 40, "alert": true,
             "period": {"unit": "day", "every": 1, "anchor": "2026-01-05T00:00"}}]}
```

Rules (FR-004 to FR-009):

- Ranges: exactly one with `from: null`; the others finite, different and ascending. With any
  alert there is a `normal` range; normal ranges are next to each other; levels never fall
  moving away from them.
- Only `warning` and `critical` may alert. At most 10 ranges, 50 values, 10 limits.
- `hold_seconds` 0 to 86,400, default 300. `margin` 0 or more, default 0.
- `period.unit` is `hour`, `day`, `week` or `month`; `every` 1 to 366; `anchor` a local date
  and time. Hourly is `{hour, 1}`; weekly takes its start day from the anchor's date; monthly
  its billing day. A period longer than the organization keeps readings is refused.

### `threshold_mutes`

`organization_id`, `threshold_set_id`, `device_id`, `until` (null until unmuted),
`muted_by`, `created_at`. A set alone mutes it everywhere; a device alone mutes all of that
device's thresholds; both mute one set on one device. One row per pair.

### `device_thresholds`

What each device should be watching, and what the runtime has taken.

| Field | Meaning |
| --- | --- |
| `device_id`, `organization_id` | |
| `revision`, `document`, `document_hash` | desired; the revision only rises |
| `applied_revision`, `applied_at`, `error` | from `device.thresholds.applied.v1` |

A set is **in force** on a device when `applied_revision = revision`.

### `automation_alerts`, new columns

`threshold_set_id` (null once the set is deleted), `parameter_uuid`, `condition`
(`above`, `below`, `value`, or `period:<unit>:<every>:<anchor>`). Threshold rows have
`kind = 'threshold'`, `severity` `warning` or `critical`, `subject_device_id`, and
`episode_key = threshold:<device>:<parameter>:<condition>:<episode>`. `stopped_reason` holds
`thresholds_changed`, `period_ended`, `device_deactivated` or `device_moved`. The column
`threshold_seconds` belongs to offline alerts and is not used.

### `alert_history`

`alert_id`, `sequence`, `transition` (`raised`, `worsened`, `eased`, `cleared`, `ended`),
`level`, `value`, `observed_at`, `acknowledged_by` and `acknowledged_at` (the
acknowledgement a worse level removed), `created_at`. Unique (`alert_id`, `sequence`).

### `threshold_offer_dismissals`

`organization_id`, `device_profile_id`, `dismissed_by`, `created_at`. One per pair.

All new tables are removed with their organization (`administration/platformdeletion.go`).

## Runtime (`device_runtime`)

### `device_thresholds`

`device_uuid`, `organization_uuid`, `revision`, `document`.

### `threshold_states`

One row per device, parameter and condition, kept when the condition goes.

| Field | Meaning |
| --- | --- |
| `level` | 0 none, 1 warning, 2 critical: the open alert's |
| `organization_uuid`, `set_uuid` | whose alert it is and which set it came from, for events |
| `episode`, `sequence` | numbering for events; `episode` starts from the Unix time the condition was first watched, so a runtime that lost its state does not repeat one |
| `up_since`, `down_since` | per level, null when not running |
| `last_observed_at`, `last_value` | ordering and redelivery |
| `due_at` | earliest time a timer can complete |
| `period_start`, `period_end`, `settled`, `settled_through`, `dirty` | counters only |

## Alert states

```text
            held at warning+            held at critical
  normal ─────────────────▶ warning ─────────────────────▶ critical
    ▲                        │   ▲                             │
    │   held past warning    │   └──── held below critical ────┘
    └────────── margin ──────┘
  normal ◀──────────────── held past the warning margin ─────── critical
  normal ──────────────────── held at critical ───────────────▶ critical
```

Counter alerts only rise, and end with their period.

## Dashboard source, new keys

`follow_thresholds` (bool) and `range_colors` (a list of `{"key", "color"}`, up to 50: a
range's key or a state's value, and a six digit colour). Each range, value and limit may
carry its own `color`; without one it has its level's. With `follow_thresholds` the stored `thresholds` are empty. Both keys join
the server's allowlist, the importer's and `packages/api-client`.
