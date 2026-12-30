# Glossary

Terms as the code uses them. An entry ends with the table that holds it, in the `public`
schema ([`baseline.sql`](../../apps/api-go/database/platform/baseline.sql) plus the migrations in
[`platform.go`](../../apps/api-go/database/platform/platform.go)).

## Tenancy and access

**Organization.** The tenant. Every tenant resource belongs to one. Has a time
zone (used when a site has none) and an optional **permission ceiling**
(`permissions_restricted` plus `organization_permission`): roles in the
organization can hold only permissions inside it. `organizations`

**User.** A person's account, identified by **integer id** (there is no user
UUID, [ADR-013](../adr/ADR-013-integer-user-ids.md)). Belongs to many
organizations. `is_super_admin` bypasses authorization checks; super administrators
grant and remove it in admin.
`users`

**Role.** An organization-scoped bundle of permissions. Built-in roles are
Organization Admin (always equals the ceiling), Moderator and Member; custom roles
can be added. `roles`; built-in ones in
[`defaultroles.go`](../../apps/api-go/domain/administration/defaultroles.go)

**Platform role.** A role outside any tenant. Only `platform-administrator`
exists; it grants the `PlatformAdministration.*` permissions used by the admin
app, and super administrators grant and remove it on the admin Users page.
`platform_roles`

**Permission.** Named `Resource.action`, for example `Device.view`,
`Device.command`, `DeviceProfile.publish`, `Workflow.activate`,
`Dashboard.create`, `Role.update`. Listed in
[`permissions.go`](../../apps/api-go/domain/authorization/permissions.go) ([access](../features/access.md)).

**Invitation.** An emailed, expiring invite to join an organization with given
roles. `organization_invitations`

## Devices and sources

**Site.** A physical location with an IANA time zone, optional address and
coordinates. A device belongs to at most one site. Sites decide where daily and
monthly totals start; they are not an access boundary. `entities`

**Broker connection** (API `sparkplug-connections`). One
Sparkplug group (`group_id`, globally unique) with a Primary Host ID and host
credentials on the broker. Broker ACLs scope it to `spBv1.0/<group_id>/…`.
`sparkplug_connections`

**Gateway** (API `gateways`). One Sparkplug **Edge Node**
inside a connection, with its own scoped MQTT credentials. "Edge Node" is the
protocol term; the UI uses it only for the identifier field. A directly onboarded
device is its own edge node. `sparkplug_gateways`

**Discovered source** (API `discovery-candidates`). A source seen in a birth
certificate: a gateway plus a `source_device_id` (empty means the edge node's own
NBIRTH metrics, otherwise a DBIRTH device id). Carries the announced metrics and a
`birth_revision` that changes when metric names or types change. A source can be
reserved by at most one non-archived device. `device_discovery_candidates`

**Device.** The platform's (virtual) device record, identified by UUID and an
organization-unique `code`. It is bound to a source and a profile revision by its
configuration, so history, dashboards and automations survive changes to the
physical source.
- `lifecycle`: `registered` → `active` ⇄ `deactivated` → `archived`.
- `presence`: `unseen`, `online`, `offline`, or `unknown` (computed when the
  runtime heartbeat is older than 20 s).
- `deployment_status`: `idle`, `pending`, `applied`, `failed`, `inactive`.
- Tags (up to 20) and attributes (up to 30).
`devices`

**Device profile.** The editable description of a device type: parameters,
groups and calculations. `status`: `draft`, `published`,
`archived`. Editing a published profile creates pending changes, never a change
to a published revision. `device_profiles`

**Profile revision** (artifact). An immutable, compiled
publication of a profile (`device-profile.v2`, hashed). Devices pin an exact
revision. `device_profile_artifacts`

**Parameter.** One data point of a profile, with a stable
UUID and a `key` that is fixed (and never reused) once published.
- `kind`: `state`, `measurement`, `counter`, `event`, `derived`.
- `data_type`: `boolean`, `integer`, `number`, `enum`, `string`, `timestamp`, `bytes`.
- `reports_state`: the device reports it, so it must be mapped.
- `accepts_command`: it is writable.
- Optional validation, staleness hint, counter settings, incoming conversion and
  display hints.
`profile_parameters`

**Calculation.** A restricted arithmetic expression that produces a `derived`
parameter from other parameters, evaluated by the runtime after conversion.
`profile_calculations`

**Transport binding.** A profile-level protocol mapping record. It is stored and validated but
not compiled into artifacts and not used by the runtime; mappings live in device
configurations. `transport_bindings`

**Mapping.** In a device configuration, the link from a source metric to a
profile parameter (inbound), and optionally from a writable parameter to an
outbound command metric. Each inbound mapping has a `conversion_mode`:
`profile`, `custom` or `none`.

**Configuration draft.** The device's editable mapping document (`devices.draft`,
versioned by `draft_revision`). Saving a draft changes nothing on the runtime.

**Configuration.** An immutable snapshot created on
activation or rollback (`device-configuration.v2`): pinned profile revision and
hash, source, birth revision and mappings.
`device_configurations`

**Desired / applied configuration.** Pointers on the device:
`desired_configuration_uuid` is what the API asked for;
`applied_configuration_uuid` is set only when the runtime confirms
`device.applied.v1` for the current generation; `last_applied_configuration_uuid`
survives deactivation and is used to resume. Workflows (`desired_deployment_uuid`
/ `applied_deployment_uuid`), adapters (`desired_revision_uuid` /
`applied_revision_uuid`) and geofence assignments follow the same pattern.

**Generation.** A counter bumped by every lifecycle request
(`devices.deployment_generation`, `automation_workflows.deployment_generation`).
Outbox messages, acknowledgements, commands and telemetry carry it; a message
from an older generation is ignored on both sides.

**Operation.** One activation, rollback, resume or
deactivation request, keyed by a client-supplied `operation_uuid` so retries are
idempotent. A device has at most one pending operation.
`device_operations`

**Command.** An audited request to set one writable parameter.
Statuses: `prepared` → `pending` (confirmed, 30 s deadline) or
`already_at_target` → `sent` → `observed` | `failed` | `timed_out` | `uncertain`
| `cancelled`. Only a fresh matching reading makes it `observed`.
`device_commands`

**Onboarding.** The guided "Add device" setup: `direct`
(the device gets its own connection and gateway) or `gateway` (downstream of an
existing gateway). `device_onboardings`

**Reading quality.** Stored as `good` (an observation) or `invalid` (a
diagnostic). `stale` and `inactive` are derived when latest values are read.

**Timestamp source.** Provenance of a reading's observed time: `source`,
`receipt`, `corrected_future` (source clock more than five minutes ahead) or
`derived`. Missing means legacy, unknown provenance.

**Committed telemetry event.** `telemetry.committed.v1`, written in the same
transaction as the stored readings and relayed to `iot.committed.telemetry.v1`.
Automations evaluate it ([events](../reference/events.md)).

**Retention.** How long telemetry history is kept: organization override, else
platform default, else 400 days. `telemetry_retention_settings`

## Sparkplug

**Birth / death.** NBIRTH and DBIRTH announce an edge node's or device's metrics,
types and aliases and start a session; NDEATH and DDEATH end it. Data
(NDATA/DDATA) is accepted only within a session with the expected sequence.
See [Sparkplug reference](../reference/sparkplug.md).

**Rebirth.** A runtime request (NCMD `Node Control/Rebirth`) for fresh births when
the session is unknown or inconsistent.

**Primary Host / STATE.** The runtime publishes its online state on
`spBv1.0/STATE/<host_id>` so edge nodes know when to send births.

## Adapters

**Device adapter.** A tenant-authored, versioned decoder that turns a vendor
device's MQTT payloads into profile metrics, published as Sparkplug B by a managed
publisher. `device_adapters`

**Adapter revision.** An immutable saved version of the decoder, source and
fixtures. Only a revision that passed its fixture test can be deployed.
`device_adapter_revisions`

**Adapter tenant.** An organization's adapter runtime: its ingress broker port,
CA and runtime token. `device_adapter_tenants`

**Adapter candidate / installation.** A candidate is a physical vendor device
seen by an adapter (by manufacturer serial). An installation links a virtual
device to a candidate for a period, keeping provenance when hardware changes.
`device_adapter_candidates`, `device_installations`

## Automation and alerts

**Workflow.** An automation definition (`automation_workflows`), in one
of two schemas:
- **Workflow v1** (`automation-workflow.v1`): the fixed four-node geofence chain,
  compiled to `geofence-rule.v1`. Created by geofences. Legacy.
- **Workflow v2 / DAG** (`automation-workflow.v2`): a typed graph of versioned
  nodes (sources, logic, windows, joins, actions), authored in the visual editor.
  Opt-in per organization.

**Deployment.** An immutable activation (or disable) snapshot of a workflow
revision, with its generation and, for DAGs, exact-value **command grants**
approved by a user with `Device.command`. `stopped_reason`: `superseded`,
`disabled`, `binding_changed`, `device_review_required`, `evaluation_failed`,
`device_moved`. `automation_deployments`

**Scenario.** A saved, timed test case for a v2 workflow, run in simulation with
expected outputs and actions. `automation_scenarios`

**Evaluation / intent.** An evaluation is one runtime step of a DAG on a committed
event or timer, recorded in the execution timeline. An intent is an action an
evaluation requests (`action.command.v1`, `action.alert.v1`, `action.event.v1`),
sent to the API as `automation.intent.v1` and re-authorized by
`automation-worker` before it runs.

**Transition.** A geofence rule's `activated` / `cleared` change (sustained
outside / back inside), or a membership `entered` / `exited` change. IDs are
deterministic, so replays do not duplicate.

**Alert / episode.** One `automation_alerts` row per deployment episode: active
from activation until cleared. Device connectivity alerts (spec 018) share the table
with `kind` set and no workflow. Acknowledgement and assignment are separate from
the condition; acknowledging never clears it.

**Offline alert.** A `device_offline` or `gateway_offline` alert the runtime raises
when a device or gateway goes offline, with no automation involved; it opens after a
grace period and clears by itself ([alerts](../features/alerts.md#offline-alerts)).
Raised in
[`connectivity.go`](../../services/runtime/internal/app/connectivity.go), recorded in
[`runtimeconnectivity.go`](../../apps/api-go/domain/devices/runtimeconnectivity.go)

**Heard.** The runtime received a packet for a source, before validation. On an
adapter's edge, only a new non-historical reading counts.

**Offline after.** How long a device may be silent, counted from receipt, before it
is offline. Automatic unless set: three times the device's reporting interval (the
median gap between its check-ins by observed time, readings sent within a few
seconds counting once) plus its poll interval, at least 15
minutes and at most 7 days. Distinct from a binding's freshness.

**Alert delivery.** One message per alert, recipient, type (activated or cleared)
and `channel` (`email`), with retry history. `automation_alert_deliveries`

**Notification event.** An entry in the event log: workflow and offline alert
transitions, service monitoring alerts and watchdog failures. `notification_events`

## Location

**Location binding.** Which applied configuration parameters are a device's
latitude, longitude and optional accuracy, with freshness and clock-skew limits
(`location-binding.v1`). `device_location_bindings`

**Location fix.** One committed event resolved through a binding into a valid or
unknown point (`location-fix.v1`). Coordinates from different events are never
combined.

**Geofence / assignment.** A geofence is a named polygon. An assignment links a
geofence to a device's location binding and is executed as its own v1 workflow.
`geofences`, `geofence_assignments`

## Dashboards

**Dashboard.** An organization's named board of panels with layout, viewing
defaults, tags, folder and revision history. Access is `organization` or
`restricted`. `dashboards`

**Panel** (widget). One visualization on a dashboard (`schema_version: 2`), with a
type such as `timeseries`, `status`, `gauge`, `consumption`, `controls` or
`location`, and its sources ([dashboards](../features/dashboards.md)).

**Share.** Grants a role or a user `view` or `edit` on a restricted dashboard.
`dashboard_shares`


## Reports

**Report.** What management is shown each period, as pages of one component each: a table of
groups or devices, a trend, alerts, actions. Its definition holds what lasts: measures, groups,
targets and pages ([spec 046](../../specs/046-management-reports/spec.md)).

**Edition.** One period of a report, with its texts. A draft follows its report; an issued
edition keeps a copy of everything it shows and never changes. A correction is its next version.

**Measure (report).** One kind of reading, with one unit, from one or more devices.

## Integrations

**Application.** A machine client owned by an organization, with explicit
abilities (`devices:read`, `alerts:read`, `events:read`, `telemetry:read`,
`locations:read`, `geofences:read`, `geofences:manage`, `geofences:activate`) and
1–100 granted devices. It has one active token at a time and cannot sign in to the
portal. `integration_applications`

**Grant revision.** Bumped when an application's grants change; invalidates event
cursors and disables its webhook.

**Integration event.** An `integration-event.v1` envelope in the organization's
ordered journal (alert and geofence lifecycle, automation triggers), read through
the pull feed or delivered by webhook ([events](../reference/events.md#integration-events)).

**Webhook.** One signed HTTPS receiver per application for integration events.
`integration_webhooks`

## Assistant

**Conversation.** A private assistant thread with one fixed target and a `scope`:
`profile`, `automation`, `onboarding` or `help`. `assistant_conversations`

**Run.** One assistant request, with reserved and recorded cost, or one call of a person's
own agent that proposed something (`agent` is then its name).
`assistant_runs`

**Proposal.** A change set the assistant prepared, held with its base revision and
content hash until a person reviews and applies it.
`assistant_proposals`
