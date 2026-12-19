# Data Model: Profile Migration and Unit Correction

New records only; existing tables keep their shape unless stated. Public tables are PHP
migrations (ADR-060); the runtime table is in the runtime's own schema.

## device_profile_migrations (public)

One confirmed request to move a profile's devices to a revision.

| Field | Type | Notes |
| --- | --- | --- |
| id, uuid | bigint, uuid | |
| organization_id | fk | tenant scope |
| device_profile_id | fk | |
| kind | `migration` \| `correction` | a correction run carries `parameter_unit_correction_id` |
| parameter_unit_correction_id | fk, nullable | |
| target_revision | int | the profile revision devices move to |
| from_revisions | int[] | the older revisions chosen in the confirmation |
| operation_uuid, request_hash | uuid, text | idempotent start (R1) |
| status | `queued` → `running` → `succeeded` \| `partial_failure` \| `failed` | |
| counts | jsonb | moved, skipped, failed, requested, by reason |
| actor_id | fk users | the confirming person; runs act with their access |
| started_at, finished_at | timestamps | |

**Rules**: one `queued` or `running` run per profile (a second start is refused, 409).
A run never changes its target revision.

## device_profile_migration_items (public)

| Field | Type | Notes |
| --- | --- | --- |
| id | bigint | |
| migration_id | fk | |
| device_id | fk | unique per migration |
| from_configuration_uuid | uuid | applied configuration at the start |
| to_configuration_uuid | uuid, nullable | set when activation is accepted |
| operation_uuid | uuid, nullable | the device operation, matched by the settle hook |
| status | `pending` → `requested` → `applied` \| `failed`; or `skipped` | |
| reason | text, nullable | a reason a person can act on (offline, pending deployment, draft differs, needs review, limit) |
| attempts | int | retries |

**Transitions**: `pending` → `skipped` (gate refused before activation) or `requested`
(activation accepted) → `applied` or `failed` (runtime answer). Retry moves `failed`
back to `pending`.

## Carried rule records (per item, in `details` of the activity log and in the run's result)

Automations and geofences rebound by a run are reported per run with outcome
`continues` | `stops` and reason (missing parameter, changed data type, missing
`Workflow.activate`, command grant no longer fits). Each rebinding writes a new
`automation_workflow_revisions` row with `origin` `migration` or `correction`.

## parameter_unit_corrections (public)

The audited correction record.

| Field | Type | Notes |
| --- | --- | --- |
| id, uuid | | |
| organization_id | fk | |
| device_profile_id | fk | |
| parameter_uuid | uuid | stable across revisions |
| from_unit, to_unit | text | canonical catalogue symbols, or custom units |
| from_revision, to_revision | int | the active revision before, and the one the correction published |
| sequence | bigint | ordering across corrections of one parameter |
| actor_id | fk users | |
| created_at | timestamp | |

**Validation**: same quantity, or both custom; not used by a location binding (R13);
the parameter is published, numeric, and present in the active revision.

## device_runtime.unit_corrections (runtime)

The overlay the runtime applies in reads and binding checks.

| Field | Type | Notes |
| --- | --- | --- |
| parameter_uuid | uuid | primary key with configuration_uuid |
| configuration_uuid | uuid | a configuration compiled on an older revision |
| unit | text | the corrected unit |
| correction_uuid | uuid | |
| sequence | bigint | an upsert keeps the highest |

**Coverage**: at correction, every configuration of the organization's devices (and
moved successors in the account) whose profile revision is below `to_revision`. Later,
any configuration compiled on such a revision is added by the activation path.

## Dashboard sources (inside `dashboards.widgets` and `dashboard_revisions.widgets`)

| Field | Change |
| --- | --- |
| `sources[].unit` | refreshed through the correction overlay on save (R9) |
| `sources[].display_unit` | new, optional; a catalogue unit of the same quantity as `unit` |
| `dashboard_revisions.origin` | gains `correction` |

Limits, bands and gauge ranges stay stored in the parameter's unit.

## organizations.preferred_units (public)

`jsonb`, quantity → unit symbol (`{"temperature": "°F"}`). Validated against the
catalogue's quantities and units. Null means none.
