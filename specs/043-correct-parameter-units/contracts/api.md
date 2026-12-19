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

Built in PR 3; the schemas are in `contracts/openapi/supplements/device-profiles.yaml`
(`ProfileMigrationPreview`, `ProfileMigrationRun`).

| Operation | Method and path | Permission |
| --- | --- | --- |
| Preview a migration | `POST /device-profiles/{profile}/migrations/preview` | `DeviceProfile.view`, `Device.activate` |
| Start a migration | `POST /device-profiles/{profile}/migrations` | same |
| Read a migration and a page of its devices | `GET /device-profiles/{profile}/migrations/{migration}?status=&cursor=` | `DeviceProfile.view` |
| Retry failed devices | `POST /device-profiles/{profile}/migrations/{migration}/retry` | `DeviceProfile.view`, `Device.activate` |

**Scope** (preview and start): `{ "target_revision": 3, "from_revisions": [1, 2] }`, both
optional. The target is always the profile's latest revision; `from_revisions` defaults
to every older revision in use.

**Preview** (`data`): `preview_hash`, `can_confirm`, `target_revision`, `versions`
(each older revision in use with its device count and its parameter changes: `added`,
`changed` with the fields, `removed`), `ready`, `this_run` (at most 500), `skipped` (by
reason: `moving`, `pending_deployment`, `outstanding_command`, `needs_review`,
`draft_differs`, `does_not_fit`, with the words shown; a device does not fit when its
draft for the target, compiled as an activation would compile it, is refused), `devices` (every device in scope with its
revision and skip reason), `automations` and `geofences` (`continue` and `stop` with
reasons).

The preview lists the devices itself. The profile read and the Devices list are
operations ported from PHP and replayed against its answers, so neither gains fields
here; the portal shows the preview's list instead of linking to a filtered Devices list.

**Run** (`data` of start, read and retry): `uuid`, `kind`, `status`, `profile_uuid`,
`target_revision`, `from_revisions`, `counts` (`pending`, `requested`, `applied`,
`failed`, `skipped`), `created_by`, `created_at`, `started_at`, `finished_at`, `items`
(100 a page: device, the revision it was on, status, reason, attempts), `next_cursor`.
Devices skipped for a reason the preview showed are reported, not failures: a run with
no failed device is `succeeded`.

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
