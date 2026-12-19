# API Contract: Profile Migration, Unit Correction and Display Units

All operations are Go-only (ADR-060): declared under `go_operations` in the named
supplement, exported with `x-build: go`, listed in `apps/api-go/conformance/ported.json`,
and added to `packages/api-client` in the same pull request. Paths are under
`/api/v1/organizations/{organization}`. Errors use the platform's usual shapes: 403
without permission, 404 outside the organization, 409 for a conflict, 422 for invalid
input.

Confirmations follow device moves (spec 031): a preview changes nothing and returns a
`preview_hash`; the confirming request repeats the body with that hash and an
`operation_uuid`. A changed situation since the preview gives 409 with a fresh preview.
Repeating a confirmation with the same `operation_uuid` returns the same run with 200.

## Migrations (`device-profiles.yaml`)

| Operation | Method and path | Permission |
| --- | --- | --- |
| Preview a migration | `POST /device-profiles/{profile}/migrations/preview` | `DeviceProfile.view`, `Device.activate` |
| Start a migration | `POST /device-profiles/{profile}/migrations` | same |
| Read a migration | `GET /device-profiles/{profile}/migrations/{migration}` | `DeviceProfile.view` |
| List a migration's devices | `GET /device-profiles/{profile}/migrations/{migration}/items?status=&cursor=` | `DeviceProfile.view` |
| Retry failed devices | `POST /device-profiles/{profile}/migrations/{migration}/retry` | `DeviceProfile.view`, `Device.activate` |

**Preview request**: `{ "target_revision": 3, "from_revisions": [1, 2] }`
(`from_revisions` optional: all older revisions in use).

**Preview response** (`data`):

```json
{
  "preview_hash": "…",
  "target_revision": 3,
  "versions": [{ "revision": 1, "devices": 40, "changes": [{ "parameter": "temperature", "field": "display_config", "from": null, "to": {"min": -30, "max": 10} }] }],
  "ready": 70,
  "skipped": [{ "reason": "offline", "devices": 3 }],
  "devices_url": "/devices?profile=<uuid>&revision=1&revision=2",
  "automations": { "continue": 12, "stop": [{ "uuid": "…", "name": "…", "reason": "parameter_removed" }] },
  "geofences": { "continue": 2, "stop": [] },
  "incoming_conversions": 0
}
```

**Run** (`data` of start, read and retry): `uuid`, `kind`, `status`, `target_revision`,
`from_revisions`, `counts` (`moved`, `requested`, `skipped`, `failed`, by reason),
`automations` and `geofences` outcomes, `started_at`, `finished_at`, `actor`.

A profile resource gains `devices_on_older_revisions` (count) and
`active_migration` (`uuid` and `status`, or null).

## Devices list (`devices.yaml`)

`GET /devices` gains `profile_revision` (repeatable, with `profile_uuid`). Unchanged
otherwise.

## Corrections (`device-profiles.yaml`)

| Operation | Method and path | Permission |
| --- | --- | --- |
| Preview a correction | `POST /device-profiles/{profile}/parameters/{parameter}/unit-corrections/preview` | `DeviceProfile.publish`, `Device.activate` |
| Correct a unit | `POST /device-profiles/{profile}/parameters/{parameter}/unit-corrections` | same |
| List a parameter's corrections | `GET /device-profiles/{profile}/parameters/{parameter}/unit-corrections` | `DeviceProfile.view` |

**Preview request**: `{ "unit": "°F" }`

**Preview response** (`data`): everything a migration preview returns for the new
revision, plus

```json
{
  "from_unit": "°C",
  "to_unit": "°F",
  "example": { "before": "21.5 °C", "after": "21.5 °F" },
  "readings_relabelled": true,
  "dashboards": { "count": 2, "panels": 4, "items": [{ "uuid": "…", "name": "…" }] },
  "automations_to_review": [{ "uuid": "…", "name": "…", "reason": "converts_this_parameter" }],
  "calculations": [{ "key": "temperature_avg", "output_unit": "°C" }],
  "adapters_to_review": [],
  "blocked_by": []
}
```

`blocked_by` lists what refuses the correction (a location binding, a run in progress,
a different quantity); with any entry, confirming gives 422.

**Correction** (`data` of start and list items): `uuid`, `from_unit`, `to_unit`,
`from_revision`, `to_revision`, `actor`, `created_at`, `migration` (the run).

The parameter update operation's 422 for a changed unit names both choices: correct
the label, or convert new readings.

## Dashboards (`dashboards.yaml`)

A panel source accepts `display_unit` (a catalogue unit of the same quantity as
`unit`; 422 otherwise). `origin` on a dashboard revision gains `correction`.

## Preferred units (the supplement that holds organization settings)

| Operation | Method and path | Permission |
| --- | --- | --- |
| Read preferred units | `GET /preferred-units` | member of the organization |
| Set preferred units | `PUT /preferred-units` | `Organization.update` |

Body and response: `{ "units": { "temperature": "°F" } }`, validated against the
catalogue.
