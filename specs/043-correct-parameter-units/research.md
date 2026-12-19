# Research: Profile Migration (Spec 042) and Unit Correction (Spec 043)

Decisions for the joint [plan](plan.md). Paths are relative to the repository root.
Spec 042's open questions follow its recommendations (R2, R6, R12); spec 043's follow
its stated defaults (R5, R11).

## R1. A migration run is a table-backed job, like bulk onboarding

**Decision**: a run and its items are rows (`device_profile_migrations`,
`device_profile_migration_items`, PHP migrations). A Go job, `MigrateProfileDevices`, on
the `default` queue, works through 50 pending items at a time and dispatches itself
again until none are left, as `OnboardDiscoveredSources` does
(`apps/api-go/domain/devices/bulk.go:630-716`). Starting is idempotent on
`operation_uuid` plus a request hash (`bulk.go:235-255`). Retry requeues failed items.

**Rationale**: bulk onboarding is the proven Go pattern, with per-item results and
retry. The adapter activation batch keeps state in the cache
(`domain/adapters/activation.go:36-46`), which is what failed on the pilot before
PR #549; real rows survive restarts and are readable.

**Alternatives**: reuse the bulk-onboarding tables (different item shape and reasons);
cache-held batches (rejected above).

## R2. Each device moves by an ordinary activation, retargeted

**Decision**: add an exported helper in `domain/devices` that, under the device's row
lock, rewrites the draft to the target artifact while keeping `candidate_uuid`,
`birth_revision` and `mappings`, then calls `activate`, returning a refusal as a
reason (as `ActivateForMove` does, `movewrites.go:31-49`). Every gate stays: draft
revision, archived, move in progress, pending deployment, outstanding command, birth
revision, mapping checks and runtime validation (`configwrites.go:370-466`,
`configure.go:202-352`). A device whose saved draft differs from its applied
configuration is skipped (042 question 4).

**Rationale**: FR-002 of spec 042: nothing new about activation. Parameter UUIDs are
stable across revisions, so mappings carry over unchanged.

## R3. An item settles when the runtime answers, not when it is queued

**Decision**: an item is `requested` after activation is accepted and becomes
`applied` or `failed` when `deploymentAnswer` matches its operation
(`runtimeevents.go:1089-1210`), through a hook like `moveAnswered`
(`movewrites.go:213-248`). The run finishes when no item is pending or requested. At
most 50 items are `requested` at once; the job waits (re-dispatches with a delay)
rather than queue more.

**Rationale**: bulk onboarding stops at "activation requested"; a migration's result
must say whether each device really moved (042 User Story 1, scenario 3). The cap keeps
the runtime→API event backlog small (the 500-device lesson of spec 026); the runtime
already throttles rebirths per edge node (`application.go:55-61, 311-338`), and an
online device needs none.

## R4. Automations and geofences are rebound in place, after their devices apply

**Decision**: when every device bound by a running automation has applied its new
configuration, the run rewrites that automation's bindings (configuration, generation,
and for a correction the unit and the `from` of conversion nodes it feeds), stores a
new `automation_workflow_revisions` row, and redeploys it with `DeployForMove`
(`movewrites.go:162-176`) extended to carry the previous deployment's command grants.
Geofences: update `device_location_bindings` to the new configuration and generation,
then redeploy each assignment through `RequestGeofenceDeployment`
(`workflowdeploy.go:778-803`). The binding-rewrite code is lifted out of
`devicemoves/apply.go:471-510` into a shared function.

**Rationale**: the runtime checks configuration, generation, data type and unit at
deploy and on every evaluation (`services/runtime/internal/storage/dag.go:47-90,
217-237`); deploying only after apply avoids `binding_changed`, as device moves do.
Unlike moves, the automation keeps its identity, history and alerts.

**Who**: automations arrive running only if the confirming person holds
`Workflow.activate` (as moves require, `devicemoves/apply.go:790-824`); otherwise the
preview lists them as "will stop until edited".

## R5. A correction builds its revision from the active one, not from the draft

**Decision**: the correction copies the active artifact's canonical definition, changes
the one parameter's `unit`, rehashes it (`publish.go:242`), retires the active artifact
and inserts the new one, and sets the draft parameter's unit to match. The profile's
`status` is preserved: a profile with unpublished changes stays a draft, and its
`draft_revision` advances so an open editor reloads. Calculations whose output unit the
person also corrects are out of scope for a single correction.

**Rationale**: `publishLocked` compiles the whole draft (`publish.go:175-245, 382-417`),
so it would publish a person's unfinished edits. The published-unit guard reads the
newest artifact (`parameters.go:316-409`), so after the correction it enforces the
corrected unit with no further change.

## R6. Command grants carry over when unchanged

**Decision**: a carried automation keeps the command grants of its last deployment
when each granted parameter and value is unchanged in the new configuration and still
fits (`grantFits`, `workflowdeploy.go:536-650`); the carry-over is audited. Otherwise
the automation is listed as "will stop until edited". Recorded as
[ADR-062](../../docs/adr/ADR-062-carry-command-grants-across-a-profile-migration.md).

**Rationale**: spec 042 question 2's recommendation. A person with `Device.command`
approved exactly that command for that device; the migration changes neither.

## R7. The correction record lives in two places: an audited row and a runtime overlay

**Decision**:
- `public.parameter_unit_corrections` (PHP migration) is the audited record: profile,
  parameter, old and new unit, the revision it produced, who and when.
- `device_runtime.unit_corrections(parameter_uuid, configuration_uuid, unit,
  correction_uuid, sequence)` is the runtime's overlay, filled by a new control message
  `parameter.unit-corrected.v1` through the device outbox (ADR-043). It names every
  configuration the correction covers: all configurations of devices on that profile
  whose profile revision is older than the correction's revision.
- A configuration compiled later on an older revision (a rollback to a new
  configuration, or a first activation on an old revision) is covered by the same
  message, sent from the activation path.
- A later correction of the same parameter supersedes an earlier one (higher
  `sequence` wins).

**Rationale**: every reading read passes through the runtime's HTTP API
(`apps/api-go/support/runtime/runtime.go:45-160`); the API never reads
`device_runtime` tables. History groups series by `reading->>'unit'` and counter
increases refuse a unit change (`services/runtime/internal/storage/store.go:482,
508-556, 1343-1373`), so the overlay must be inside the runtime's SQL
(`COALESCE(c.unit, reading->>'unit')`) for one series and one counter range. The
runtime owns its schema (`store.go:22`).

**Alternatives**: rewrite rows (compressed after 2 days, `schema.sql:64-76`; costly and
irreversible); apply in the API after the response (cannot merge split series).

## R8. The runtime's binding checks apply the overlay too

**Decision**: `checkDAGBindings` and the per-evaluation check compare a binding's unit
with the applied profile's unit after the overlay, so an automation whose binding
already says °F stays valid on a device not yet moved. The same for the carried latest
reading (`app/http.go:342, 602-604`) and the committed stream projection
(`devices/committed.go`, `devices/stream.go`).

## R9. Dashboards get a new revision with the corrected unit

**Decision**: after a correction is confirmed, each dashboard with a source on the
parameter is saved once through `UpdateFor` (`dashboards/agents.go:161-180`) with
origin `correction` and the confirming person as author. `checkSource`
(`definition.go:455-520`) learns the overlay: a source whose device's applied
configuration is covered takes the corrected unit, so panels that mix moved and
unmoved devices stay valid. Limits, bands, gauge ranges are not touched.

**Rationale**: `checkSource` refreshes `source.unit` only on save (`definition.go:473`),
and a time-series panel drops series whose unit differs from its source's
(`TimeSeriesPanel.tsx:73-77`). A revision keeps the change visible and reversible in
the dashboard's history.

## R10. Display units are a panel setting converted with one shared catalogue

**Decision**:
- A panel source gains optional `display_unit`; the Go dashboard check accepts it only
  for a catalogue unit of the same quantity as the source's unit.
- The portal converts with a new `packages/ui/lib/units.ts` that imports
  `contracts/units/v1/units.json` (value_in_base = value × factor + offset), used for
  values, axes, tooltips, limits, bands and gauge ranges. Limits typed in a display
  unit are converted back before they are stored.
- The runtime's `convert.v1` table and the API's alert-limit table stay, with tests that
  compare them with the catalogue for every unit they know.
- The profile editor's "Charts can convert" hint becomes true; it links to display units.

**Rationale**: the catalogue already has factors and offsets; nothing uses them yet.
Keeping the eight-unit tables avoids changing the runtime's evaluation in this spec;
the tests keep them honest.

## R11. Preferred units belong to the organization

**Decision**: `organizations.preferred_units` (jsonb, quantity → unit symbol, PHP
migration), edited by people with `Organization.update`; new panels and agent dashboard
drafts start with them. Default per spec 043's open question 3.

## R12. Gates and wording follow spec 042

**Decision**: starting or retrying a migration needs `Device.activate` and
`DeviceProfile.view`. A correction needs `DeviceProfile.publish` and
`Device.activate`. The assistant and agents may not start either. Wording: **Move
devices to version *N*** and "Move *n* devices to version *N*?"; for a correction,
**Correct the label** and **Convert new readings**. All older versions in use are
offered, each with a count and a tick box.

## R13. Corrections are refused where a rule needs a fixed unit

**Decision**: refuse a correction of a parameter used by a location binding (the
runtime requires `deg` and `m`, `rules/deployment.go:36-60`). List, but do not block:
devices with an incoming conversion on the parameter, adapters whose decoder writes a
unit (the adapter runtime refuses a unit that is not the profile's,
`services/adapters/lib/decoder.cjs:182-194`; they are redeployed with the corrected
profile), firmware kits (their metric history shows the change as a correction).

## R14. Integrations learn about a correction from an event

**Decision**: a new integration event `parameter.unit_corrected.v1` (profile, parameter,
old and new unit, revision, the devices covered), added to the integration-event
envelope and delivered like other events. Reads after the correction return the
corrected unit through the overlay; deliveries already made are not changed.
