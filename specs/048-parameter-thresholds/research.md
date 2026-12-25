# Research: Parameter Thresholds and Threshold Alerts

Choices made for [plan.md](plan.md), with what else was considered. File references are to
the code on 2026-12-24.

## R1. Where thresholds live

**Decision**: API tables of their own, keyed by organization, profile, the parameter's UUID
and optionally a device. Not part of a profile version.

**Rationale**: a published version cannot change, and FR-003 wants no publish. A parameter's
UUID, key, data type and unit stay the same across versions
(`domain/profiles/parameters.go`, `publish.go`), so one row follows the parameter.

**Alternatives**: in `display_config` (needs a publish to change, and mixes alerting into the
definition); on the dashboard source (the problem being solved).

## R2. How the runtime learns them

**Decision**: the API resolves, per device, the thresholds in effect (the device's own, else
the profile's) with the device's reporting time zone, and sends that document through
`device_outbox` as `device.thresholds.v1`. It carries a revision that only rises. The runtime
answers `device.thresholds.applied.v1`, and `GET /state` carries the documents too. One
function reconciles documents; a five minute sweep runs it again for anything missed.

**Rationale**: the same fence as automation deployments, and "in force" (FR-010) is
`applied_revision = revision`. The time zone is only known to the API
(`domain/devices/detail.go`). The sweep catches a changed time zone.

**Alternatives**: the runtime reads `public` tables (breaks principle I); one message per
threshold set (each save then has to know every device it reaches, and overrides race).

## R3. Where they are evaluated

**Decision**: a new evaluator in the runtime with its own durable reader of committed
telemetry, `threshold-evaluator-v1`.

**Rationale**: the committed stream keeps messages for seven days for any number of readers
(`services/runtime/internal/app/committed.go`). The workflow reader is one serial queue with a
global checkpoint that pauses on a gap (`rule_consumer.go`); sharing it would let a slow
threshold delay automations, and the reverse. Thresholds need only a sequence per state row,
and a gap merely restarts timers.

**Alternatives**: evaluate inside `ConsumeRuleTelemetry`; compile thresholds into hidden
automations (ADR-058's idea: one workflow per device and reading, one `warning` per workflow,
no change of level, and it needs automations turned on).

**Measured (PR 4)**: `BenchmarkPipeline` with 50 simulated devices and ten readings a
message, each stage draining 3,000 messages alone, on a laptop (Apple M2 Max) with
TimescaleDB and NATS in Docker. Thresholds are on two readings of every device and are not
crossed.

| Messages a second | Database 0.23 ms away | 1.7 ms away (2,000 messages) |
| --- | --- | --- |
| Threshold reader, no thresholds (skips without a query) | 19,000–20,000 | 19,000 |
| Threshold reader, thresholds on every device | 630–645 | 126 |
| Storage consumer, same runs | 260–300 | 73 |

So the reader is faster than the storage step that feeds it, and a device with no
thresholds costs a decode. It writes one transaction a watched message; batching them is
the first thing to try if it ever trails. 10,000 devices reporting once a minute are 167
messages a second: within the first column, and beyond what storage itself carries in the
second.

On the local stack with a simulated water meter, a warning with a 30 second hold, sent by
hand over the control queue, was raised 31 seconds after it applied; moving the boundary
above the reading ended it with `thresholds_changed`.

## R4. Holding, clearing and silence

**Decision**: per level, a timer for "at this level or worse" and one for "past the clearing
margin below it". Silence beyond the device's offline-after time pauses both.
Exact rules in [contracts/evaluation.md](contracts/evaluation.md).

**Rationale**: it gives one alert that changes level (FR-022) without a timer per range. The
runtime already holds each device's offline-after time for connectivity.

**Alternatives**: reuse the automation `sustained` node (its clock runs through gaps, so the
first reading after silence can complete the hold); profile `stale_after_seconds` (set on few
parameters).

## R5. Counter use

**Decision**: the runtime keeps a total per open period: what is settled up to ten minutes
ago, plus the increase since then, read from stored observations each minute with the delta
rule of `CounterIncrease`. A late reading older than the settled point marks the period, which
is then worked out again from its start.

**Rationale**: a check reads minutes of data, not a month. Stored observations are already
deduplicated; committed events are not (`storage/store.go`), so adding up events would count
re-sent samples twice. It survives a restart (FR-025, SC-007).

**Alternatives**: recalculate the whole period each minute (a month of one-minute readings is
43,000 rows per meter); add deltas from events (wrong on re-sends and after restarts);
TimescaleDB continuous aggregates (no custom period starts, and resets are not a sum).

## R6. Periods

**Decision**: one form, `{unit, every, anchor}`, where the anchor is a local date and time.
Hourly, daily, weekly and monthly are presets of it. Boundaries are counted on the local wall
clock; a month that lacks the anchor day starts on its last day.

**Rationale**: a shift that starts at 06:00 keeps starting at 06:00 across clock changes, and
one function covers every choice in FR-006.

## R7. One alerts table

**Decision**: `automation_alerts` with `kind = 'threshold'`, plus a history table for changes
of level.

**Rationale**: it already holds every kind, and the inbox, overview, agent list and assistant
read from it. Severity has no constraint.

**Alternatives**: a table of its own (every alert read would need a union).

## R8. Delivery

**Decision**: split the sending code into a core (access check, preferences, send, retry) and
a part per kind (who, what it says, muted or not). Delivery rows for a worse level use the type
`escalation:<sequence>`. Summaries are per threshold set, recipient and channel over five
minutes. Threshold pushes use a new `alert-push.v2`; automation pushes stay on v1.

**Rationale**: delivery is written around workflows (`domain/devices/alertdelivery.go`). The
unique key `(alert, recipient, type, channel)` would silently drop a second escalation. v1
requires an automation name.

## R9. Permission

**Decision**: `Threshold.manage`, granted by migration to every role and person that has
`Device.manage`, within organization ceilings. Reading needs `Device.view`.

**Rationale**: default roles apply only to roles made later, so the migration must grant it.

## R10. Dashboards

**Decision**: a source gains `follow_thresholds` and `range_colors`. One portal function turns
thresholds into the `base` and `thresholds` shapes the panels already draw. The portal reads
thresholds for a dashboard in one batched request and asks again every 45 seconds, as alert
limits do (spec 037).

**Rationale**: a missing flag means "not following", so stored dashboards do not change
(SC-005). The profile hints panels read today are not refreshed on an open dashboard, so
thresholds cannot travel with them.

## R11. The seven day preview

**Decision**: the runtime replays stored readings through the same evaluator and returns
counts per device; the API passes them to the portal, only when a person asks. At most 50
devices a request.

**Rationale**: the preview then cannot disagree with what will happen. The existing summary
call counts upward crossings of one limit with no hold or margin. Figures never enter a model
message (FR-040).

## R12. The assistant

**Decision**: one pair of tools (read thresholds, propose thresholds) added to the general,
onboarding and profile subjects; a proposal section `thresholds`; the person chooses the scope
when saving. Saving calls the same function as the editor.

**Rationale**: FR-035 wants it in whatever the conversation is doing, and FR-036 is met by the
proposal rules that exist.

## R13. Offers

**Decision**: nothing stored but dismissals. Whether to offer is worked out when a page asks:
the person may manage thresholds, the profile has a reading that can have them, has none, and
nobody dismissed it.

**Rationale**: no background job, no state to go stale, and no call to the assistant
(FR-045).
