# Events and messaging

Every asynchronous hand-off in the platform: NATS JetStream inside the runtime,
control messages from the API to the runtime, runtime events from the runtime to the API, the
committed telemetry feed, and public integration events. How the pieces connect is
in [ADR-014](../adr/ADR-014-control-plane-data-plane-http-integration.md).

All of these are **at least once**. Every consumer deduplicates by a stable ID and
fences by generation where applicable.

## NATS JetStream

Only the runtime connects to NATS; the API has no NATS client. Streams are
created at runtime startup ([`internal/app/control.go`](../../services/runtime/internal/app/control.go),
[`internal/app/committed.go`](../../services/runtime/internal/app/committed.go),
[`internal/app/streams.go`](../../services/runtime/internal/app/streams.go)). All use
file storage, limits retention, a **seven-day maximum age** and **discard-new**.
Streams are created with S2 compression; streams created before it keep their
encoding ([why](../dev/gotchas.md#nats-jetstream)). Each stream carries a random ID
in its `iot.stream_id` metadata, added at startup to streams created without one.
Checkpoints bind to it rather than the stream's `created` time, which NATS can
rewrite.

| Stream | Subjects | Carries | Byte limit (code default → Compose/release default) | Env var |
| --- | --- | --- | --- | --- |
| `IOT_DEVICE_CONTROL` | `iot.control.<type>` | Nothing new: control rows are applied from the claim ([ADR-043](../adr/ADR-043-runtime-applies-control-messages-from-the-claim.md)). Kept for one release so an earlier runtime can be started again | 64 MiB → 64 MiB | `IOT_NATS_CONTROL_MAX_BYTES` |
| `IOT_DEVICE_EVENTS` | `iot.runtime.<type>` | Runtime events on their way to the API | 256 MiB → 4 GiB | `IOT_NATS_EVENTS_MAX_BYTES` |
| `IOT_DEVICE_TELEMETRY` | `iot.telemetry.>` (published as `iot.telemetry.device`) | Mapped readings before storage ([schema](../../contracts/devices/v1/telemetry.schema.json)) | 768 MiB → 12 GiB | `IOT_NATS_TELEMETRY_MAX_BYTES` |
| `IOT_COMMITTED_TELEMETRY` | `iot.committed.telemetry.v1` | Readings after they are stored | 768 MiB → 4 GiB | `IOT_NATS_COMMITTED_MAX_BYTES` |
| `IOT_DEAD_LETTERS` | `iot.deadletter.<consumer>` | Messages a consumer could not process | | |

Limits accept 1 MiB to 1 TiB and count uncompressed bytes; compressed telemetry takes
an eighth or less of its limit on disk. Startup may grow an existing stream's limit
but never shrinks it, changes retention or purges messages. The NATS server store
budget is `IOT_NATS_STORE_MAX_BYTES` (24 GiB in the Devices overlay and release).
When a stream is full, new work stays in the database outboxes; expired history
needs reconciliation ([incident runbook](../ops/incident-runbook.md)).

| Consumer | Stream | Does |
| --- | --- | --- |
| `devices-control` | `IOT_DEVICE_CONTROL` | At startup, applies what an earlier runtime left in the stream, before the first claim |
| `devices-control-inbox` | `IOT_DEVICE_EVENTS` | POSTs runtime events to the API in ordered batches |
| `devices-storage` | `IOT_DEVICE_TELEMETRY` | Writes observations, latest values, diagnostics and the committed outbox in one transaction |
| `workflow-evaluator-v1` | `IOT_COMMITTED_TELEMETRY` | Evaluates geofence rules and DAGs; state, timers, transitions, intents and checkpoint commit together |
| `threshold-evaluator-v1` | `IOT_COMMITTED_TELEMETRY` | Judges readings against [parameter thresholds](../../specs/048-parameter-thresholds/contracts/evaluation.md) (spec 048); state and transitions commit together. A device with none costs no query. No checkpoint: a missed reading only leaves its timers as they were. A message the database refuses for its data (SQLSTATE class 22) is dead-lettered; any other failure is retried until it passes |
| `committed-demo` (example) | `IOT_COMMITTED_TELEMETRY` | [`cmd/committed-consumer`](../../services/runtime/cmd/committed-consumer), a reference consumer with a file checkpoint |

The first three are push consumers with explicit acknowledgement. `devices-control`
and `devices-storage` have one message in flight; `devices-control-inbox` has up to
200 and posts them in batches, in stream order ([ADR-031](../adr/ADR-031-batched-runtime-events.md)). `GET /internal/status` on the runtime reports consumer health and the
`dead_letters` count.

A message that can never succeed (undecodable, refused as invalid, or holding data
PostgreSQL rejects with a class 22 error) is moved to `IOT_DEAD_LETTERS`, so it does
not hold the messages behind it. Other failures are retried.

## Control messages (API → runtime)

Written to `device_outbox` in the same transaction as the change and claimed by the
runtime over `POST /api/internal/devices/outbox/claim` (100 rows, every second, at
once after a full claim). The runtime applies a claim's rows one at a time in `id`
order and then acknowledges them in one request,
`POST /api/internal/devices/outbox/ack`
([ADR-043](../adr/ADR-043-runtime-applies-control-messages-from-the-claim.md),
[`claim.go`](../../services/runtime/internal/app/claim.go)). So `published_at` means
applied, or set aside as a dead letter.

- A row that fails for now (database or broker unavailable) is retried in place, 3 s
  doubling to 1 minute, and the rows behind it wait. `GET /internal/status` reports
  the attempt count as `control.retrying_attempts`, and the API exports the age of
  the oldest unacknowledged row as `iot_device_outbox_oldest_seconds`.
- A row that can never apply goes to `IOT_DEAD_LETTERS` under
  `iot.deadletter.devices-control` and is acknowledged.
- The 30-second lease is not a deadline for applying. A row is acknowledged by its
  current lease token whatever its `leased_until`; the lease only hands a stopped
  runtime's rows to the next one. A row applied but not acknowledged is claimed again
  and handled as a repeat: generations, the command ledger and deployment generations
  make every handler idempotent.

| Type | Written by | Runtime action |
| --- | --- | --- |
| `device.activate.v1` | Device activation, rollback, resume ([`configwrites.go`](../../apps/api-go/domain/devices/configwrites.go), [`lifecycle.go`](../../apps/api-go/domain/devices/lifecycle.go)) | Apply the inline configuration for that generation. An adapter-fed configuration also carries `birth_metrics`, its source's stored birth, which the runtime checks when the source has no live birth ([ADR-027](../adr/ADR-027-adapter-fed-activation-and-applied-generation.md)) |
| `device.deactivate.v1` | Deactivation | Close ingestion and dispatch, cancel unsent commands |
| `device.command.v1` | Command confirmation ([`commands.go`](../../apps/api-go/domain/devices/commands.go)) | Dispatch over Sparkplug (NCMD/DCMD) |
| `workflow.deploy.v1` | Geofence rule deployment ([`workflowdeploy.go`](../../apps/api-go/domain/devices/workflowdeploy.go)) | Activate or disable a rule execution |
| `workflow.deploy.v2` | DAG deployment ([`workflowdeploy.go`](../../apps/api-go/domain/devices/workflowdeploy.go)) | Activate or disable a DAG execution |
| `connection.changed.v1` | Broker provisioning | Re-read `GET /api/internal/devices/state` |
| `device.connectivity-settings.v1` | A device starting a configuration, a change of its or its profile's [offline settings](../features/devices.md#offline-settings), a data source deployed with another poll interval | Apply a device's offline-alert settings, ignoring a lower `generation` |
| `device.thresholds.v1` | Not written yet; threshold changes will write it (spec 048) | Take the device's thresholds, ignoring a revision not higher than the one held, judge open alerts again and answer `device.thresholds.applied.v1` |
| `settings.retention.changed.v1` | Retention change | No-op; retention is read from state |

Contracts, each with a fixture and cases:

- `device.activate.v1`, the whole message with its optional `lease_token`:
  [`devices/v1/activation.schema.json`](../../contracts/devices/v1/activation.schema.json).
- The `device.command.v1` payload, with `generation` and a `session_id` that is
  null when the command check reported no session:
  [`devices/v1/command.schema.json`](../../contracts/devices/v1/command.schema.json).
- Inline definitions: [`device-configuration.v1`](../../contracts/devices/v1/configuration.schema.json)
  and [`device-configuration.v2`](../../contracts/devices/v2/configuration.schema.json),
  with an `adapter` binding for adapter-backed devices.
- Deployments and workflows: [`contracts/rules`](../../contracts/rules).
- `device.thresholds.v1`, a device's alerting thresholds:
  [`internal/control/device.thresholds.v1.schema.json`](../../contracts/internal/control/device.thresholds.v1.schema.json).
- `device.connectivity-settings.v1`, a device's effective offline-alert settings:
  [`internal/control/device.connectivity-settings.v1.schema.json`](../../contracts/internal/control/device.connectivity-settings.v1.schema.json).
- The control state, `GET /api/internal/devices/state`. With `?after=<number>`, as the
  runtime asks, it is one page of devices with the `next` number to ask with, null on the
  last (`internal.control-state-page.v1`,
  [`internal/state/internal.control-state-page.v1.schema.json`](../../contracts/internal/state/internal.control-state-page.v1.schema.json));
  the first page carries the connections and the retention, and only pending devices carry
  a definition ([ADR-086](../adr/ADR-086-control-state-in-pages.md)). Without `after` it is
  everything at once, for a runtime from before the pages (`internal.control-state.v1`,
  [`internal/state/internal.control-state.v1.schema.json`](../../contracts/internal/state/internal.control-state.v1.schema.json)).
  Each device entry carries `connectivity`, the settings message's fields without the
  identities (`generation`, `enabled`, `style`, `offline_after_seconds` (null is
  automatic), `poll_interval_seconds`, `grace_seconds`). Until settings can be changed,
  every device gets the defaults: enabled, stays connected (connects to report for an
  adapter device, with its adapter's poll interval), automatic, 120 s, generation 0.
  The runtime applies an equal generation, so a changed snapshot takes effect.
  The snapshot's optional `thresholds` are `device.thresholds.v1` payloads; the runtime
  takes those newer than it holds. The API does not send them yet.

The other control messages have no contract yet. The API's producer test
([`kept_device_contracts_test.go`](../../apps/api-go/tests/feature/kept_device_contracts_test.go))
asserts claimed rows against these schemas, and the runtime's
[`contracts_drift_test.go`](../../services/runtime/internal/app/contracts_drift_test.go)
feeds every example through its decoders.

<a id="runtime-events-go--laravel"></a>

## Runtime events (runtime → API)

Written to `device_runtime.outbox` with the runtime's own state change, relayed to
`IOT_DEVICE_EVENTS`, and POSTed in batches of up to 100 to
`/api/internal/devices/events/batch`
([`runtimeevents.go`](../../apps/api-go/domain/devices/runtimeevents.go),
[`inbox.go`](../../services/runtime/internal/app/inbox.go)). The API applies a batch in
one transaction, each event in its own savepoint, and answers each event with the
status the single-event endpoint (`/api/internal/devices/events`) would return. An
event answered with a 4xx other than 401, 403, 404, 408, 425 or 429 (such as 409
or 422) is dead-lettered on its own; any other failure rolls the batch back and the runtime sends it again, so events keep their stream order
([ADR-031](../adr/ADR-031-batched-runtime-events.md)). The API inserts the event UUID
into `device_inbox` (primary key) and ignores duplicates, then drops events from older
generations, operations or sessions.

| Type | Meaning |
| --- | --- |
| `device.applied.v1`, `device.failed.v1`, `device.deactivated.v1` | Outcome of an activation or deactivation for a generation and operation |
| `device.presence.v1`, `gateway.presence.v1`, `connection.presence.v1` | Online/offline/unknown from births, deaths and broker state. An adapter's node death reports its devices `unknown` ("Adapter restarting; waiting for it to reconnect."), not offline. `connection.presence.v1` (every gateway and candidate on the connection) is sent only when the broker connection is lost; a rejected packet sends `gateway.presence.v1` and `device.presence.v1` for its own edge node or device. `device.presence.v1` carries `last_seen_at` only when a packet arrived from the device; presence derived from the broker connection omits it, and Laravel keeps the stored value |
| `discovery.birth.v1`, `discovery.presence.v1` | A source announced metrics (new `birth_revision`) or changed presence |
| `command.status.v1` | Command sent, observed, failed, timed out or uncertain. A failure because a building's server or its adapter refused the write carries `reason`, one of the eight of `contracts/adapters/v1/command-result.v1`, beside `diagnostic` in words |
| `runtime.heartbeat.v1` | Every 10 seconds; presence becomes unknown after 20 seconds without one. Carries `epoch`, which rises each time the runtime lock changes hands |
| `retention.cleanup.v1` | Result of a per-organization cleanup pass |
| `workflow.deployment.v1`, `workflow.suspended.v1` | A deployment applied or failed; an execution was suspended (`reason`, for example `binding_changed: <role>` or `device_review_required: <role>`) |
| `workflow.transition.v1` | Geofence rule `activated` / `cleared` (becomes an alert episode) |
| `workflow.membership.v1` | Geofence `entered` / `exited` |
| `automation.intent.v1` | A DAG action request, re-authorized by `automation-worker` |
| `device.connectivity.v1` | An offline episode of a device, gateway or adapter source `opened`, `cleared` or `stopped` ([below](#offline-episodes)) |
| `device.thresholds.applied.v1` | A device's thresholds are in force, or were refused (`error`), at a `revision`. The API does not take it yet (spec 048) |
| `threshold.transition.v1` | A threshold alert was `raised`, `worsened`, `eased`, `cleared` or `ended`, per device, reading, `condition` and `episode`, in `sequence` order. The API does not take it yet (spec 048) |
| `usage.data_points.v1` | Every minute: cumulative counts of stored readings per organization and UTC hour, for billing ([below](#data-point-usage)) |

### Offline episodes

`device.connectivity.v1`
([schema](../../contracts/internal/events/device.connectivity.v1.schema.json)) is the
runtime's connectivity tracker reporting an episode transition
([offline alerts](../features/alerts.md#offline-alerts)).

- **Subject.** `subject.kind` is `device` (with `device_uuid`), `gateway` (with
  `connection_uuid` and `edge_node_id`) or `source` (with `adapter_uuid`, for vendor
  connections; not produced yet). Its key is `device:<device uuid>`,
  `gateway:<connection uuid>/<edge node id>` or `source:<adapter uuid>`.
- **Gateway ownership.** A gateway episode belongs to the organization of the gateway's
  connection and lists only its devices. Devices of other organizations behind the same
  gateway ([hosted devices](../features/alerts.md#gateways), spec 031) get an episode per
  organization, keyed `gateway:<connection uuid>/<edge node id>@<organization uuid>`,
  whose event is that organization's and carries `subject.pipe_organization_uuid`, the
  gateway's organization. The field is null or absent on every other episode.
- **Episodes.** `episode` counts from 1 per subject. `transition` is `opened` (with a
  `cause`: `death_certificate`, `missed_check_in`, `gateway_offline` or
  `source_disconnected`), `cleared` or `stopped` (with a `stop_reason`:
  `device_deactivated`, `monitoring_disabled` or `definition_removed`).
- **Times.** `at` (the end of the grace period, the time the subject came back, or the
  stop), `offline_since`, `last_heard_at` are receipt times in RFC 3339 UTC;
  `last_observed_at` is the newest reading's observed time as reported (null for
  gateways and sources).
- **Threshold.** `offline_after_seconds` (null while an automatic value is still
  learning), `offline_after_automatic`, and the `reporting_interval_seconds` and
  `poll_interval_seconds` it came from; `grace_seconds`; `settings_generation`.
- `affected_device_uuids` lists 1–10,000 devices; a device subject lists only itself.
- **Idempotent.** The runtime writes the transition with its
  `device_runtime.connectivity` row in one transaction. The envelope `uuid` is a UUID v5 of
  `<subject key>#<episode>#<transition>`, so a re-emitted transition deduplicates in
  `device_inbox`; the API keys the alert by `episode_key` (`<subject key>#<episode>`)
  and ignores an `opened` it already has.

The runtime also answers `GET /internal/connectivity?organization=<uuid>&devices=<uuid,…>`
(at most 500 devices, runtime bearer token) with each monitored device's state
(`waiting`, `learning`, `monitored`, `pending`, `offline`, `recovering`, `interrupted`,
`disabled`), `interruption` (`connection`, `adapter` or null), monitoring start, last
heard, last observed, anchor, reporting interval, readings counted, poll interval, the
*Offline after* in effect and whether a gateway episode covers it. The API reads it for
`GET devices/{device}/connectivity`; devices the runtime does not monitor are omitted.

### Data point usage

`usage.data_points.v1`
([schema](../../contracts/internal/events/usage.data_points.v1.schema.json),
[ADR-036](../adr/ADR-036-runtime-counts-data-points.md)) reports the readings the runtime
stored, for the billing account's data point allowance
([billing](../features/billing.md#data-points)).

- **Counting.** `Store.PersistResultCounted` adds the observation and diagnostic rows
  each message inserted to `device_runtime.usage_data_points` (organization, UTC hour)
  in the same transaction. A duplicate message stops at the ledger and a re-sent sample
  at the content match, so neither counts; calculated and invalid readings do.
- **Reporting.** Every 60 seconds, on its own ticker, `Store.ReportUsage` sends each
  bucket whose count grew or whose hour closed since it was last reported, at most 500
  per event, in one transaction with the outbox rows. It records what it reported in
  one statement just before the commit, and commits without waiting for the WAL flush,
  so storing waits on those rows only briefly (a crash loses the pass whole, and the
  next one sends the same cumulative counts). `count` is cumulative, not an increment.
  A bucket is `final` once its hour ended more than a minute ago, and `final_through`
  (that hour boundary) says every earlier hour is final across all organizations. Only
  a pass's last event advances it; each event gets its own `created_at`, so the relay
  sends that one last. With nothing to send, an empty event
  still moves `final_through` when an hour closes. Otherwise a heartbeat with no buckets
  goes out every two minutes, so the control plane's `generated_at` stays current on a
  quiet deployment.
- **Idempotent.** The envelope `uuid` is a UUID v5 of
  `usage.data_points#<final_through>#<sha256 of the buckets JSON>`, so an identical
  replay deduplicates in `device_inbox`. A heartbeat's is
  `usage.data_points#heartbeat#<generated_at>`, so each one is new and a replay changes
  nothing. The API keeps the highest count per bucket and
  counts only increases, so reordering is harmless too. `schema_version` other than 1
  is answered 422 and dead-lettered.
- **Pruning.** Runtime buckets go after 40 days; the API's after 13 months.

Adapter runtimes report separately to `POST /api/internal/adapters/events` with a
per-tenant token ([adapters](../features/adapters.md)).

## Committed telemetry

`telemetry.committed.v1` ([schema](../../contracts/events/v1/telemetry-committed.schema.json),
[fixture](../../contracts/events/v1/telemetry-committed.fixture.json)) is published
on `iot.committed.telemetry.v1` after readings are stored. It is an internal feed
for trusted services (it mixes organizations), not a tenant API.

- Fields: `schema_version`, `event_id` (equals `telemetry_id`), `sequence`
  (decimal string; gaps allowed; not a global order), `organization_uuid`,
  `device_uuid`, `configuration_uuid`, `generation` (the device's applied generation,
  which a refused activation does not change), and 1–2000 `readings`. A
  reading has `parameter_uuid`, `key`, `data_type`, `unit`, `value`, `quality`
  (`good` = observation, otherwise a stored diagnostic), optional `diagnostic`,
  `observed_at`, `received_at`, `historical` and optional `timestamp_source`.
  Readings of adapter devices also carry `installation_uuid`,
  `adapter_revision_uuid` and `manufacturer_serial`.
- Written to `device_runtime.telemetry_outbox` in the same transaction as the
  readings; rejected configurations, empty packets and rolled-back writes publish
  nothing. The outbox row is the publish queue and the deduplication ledger and is
  deleted eight days after it is published. The same transaction writes a slim row
  to `device_runtime.telemetry_events`, kept for the measurement retention: location
  reads rebuild an event from it and the stored readings
  ([ADR-042](../adr/ADR-042-store-telemetry-once.md)). A relay publishes up to 100 rows at a time with the event ID as
  `Nats-Msg-Id`, retrying with backoff up to 30 s.
- Per-device order follows acceptance order (single runtime, per-device lock).
  Deduplicate by `event_id`; a crash between broker acceptance and marking the row
  published can redeliver.
- Historical readings carry `historical: true` and must not count as live evidence.
- The application telemetry stream ([integrations](../features/integrations.md#the-telemetry-stream),
  spec 030) is a projection of this feed: `telemetry-stream.v1` drops `telemetry_id`,
  `organization_uuid`, the adapter provenance, `timestamp_source` and `diagnostic`
  and carries the outbox `sequence` as its position. The runtime publishes each event
  to its in-process broadcaster after the relay has published and acknowledged it, and
  a resumed stream is caught up from `telemetry_outbox` by organization, device and
  sequence (index `telemetry_outbox_org_sequence`), so the outbox's retention, eight days, is the
  stream's resume window. No JetStream consumer is created per stream.
- Backlog: `GET /internal/telemetry/committed-status` (runtime bearer token)
  returns `pending`, `oldest_age_seconds` and `publication_failures_since_start`.
- Example consumer: `go run ./cmd/committed-consumer -durable <name> -state
  <absolute path>/checkpoint.json` from `services/runtime` (also `/committed-consumer`
  in the runtime image). It refuses a changed stream ID, a broker checkpoint
  ahead of its file, missing history and unknown versions rather than resetting. A
  checkpoint file saved before stream IDs adopts the ID while the stream's `created`
  time still matches.

## Integration events

`integration-event.v1` envelopes in the per-organization journal
(`integration_events`), read through `GET /api/integration/v1/.../events` and
delivered by webhooks ([integrations](../features/integrations.md#event-feed)). The
[public API contract](../../contracts/openapi/openapi.json) describes the envelope,
each type's `data` (`IntegrationEvent`) and the signed delivery
(`webhooks.integrationEvent`).

```ts
{
  id: string;                  // stable UUID across retries and redelivery
  schema_version: "integration-event.v1";
  type: string;                // see below
  occurred_at: string;         // source transition time
  recorded_at: string;         // journal write time, not commit time
  data: object;                // snapshot at the time of the event
}
```

| Type | Written by | `data` |
| --- | --- | --- |
| `alert.activated.v1`, `alert.cleared.v1`, `alert.acknowledged.v1` | `projectAlert` ([`runtimeworkflows.go`](../../apps/api-go/domain/devices/runtimeworkflows.go)), acknowledgement | Alert snapshot: `uuid`, `episode`, `condition`, `activated_at`, `cleared_at`, `acknowledged_at`, `workflow_uuid`, `workflow_name`, `device_uuid` (the rule's device, or the first device an automation reads), `execution_stopped_reason`. Delivered only when every device the alert lists is granted ([integrations](../features/integrations.md#which-alerts-an-application-sees)) |
| `geofence.entered.v1`, `geofence.exited.v1` | Geofence membership transitions ([`runtimeworkflows.go`](../../apps/api-go/domain/devices/runtimeworkflows.go)) | `uuid`, `geofence_uuid`, `geofence_name`, `assignment_uuid`, `device_uuid`, `type`, `source_event_uuid`, `occurred_at` |
| `geofence.wandering_started.v1`, `geofence.wandering_resolved.v1` | Geofence rule activated / cleared | Same as above |
| `automation.triggered.v1` | DAG `action.event.v1` ([`automationworker.go`](../../apps/api-go/domain/devices/automationworker.go)) | `workflow_uuid`, `action_id`, `name`, `node_id` |
| `command.status.v1` | A command's status after confirmation ([`runtimeevents.go`](../../apps/api-go/domain/devices/runtimeevents.go), ADR-033) | `command_uuid`, `device_uuid`, `parameter_uuid`, `value`, `status`, `diagnostic`, `reason`, `application_uuid` |

Journal order is commit order, not event time: apply `data` as the authoritative
snapshot. Comments, people, email deliveries and private configuration are never
included.
