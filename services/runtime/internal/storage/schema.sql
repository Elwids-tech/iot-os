-- Index builds on large hypertables exceed the pool's 5 s statement timeout.
SET statement_timeout = 0;
DO $$ BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = 'device_runtime') THEN
  CREATE SCHEMA device_runtime;
 END IF;
END $$;
CREATE TABLE IF NOT EXISTS device_runtime.rule_heads (
 rule_uuid uuid PRIMARY KEY, organization_uuid uuid NOT NULL, generation bigint NOT NULL DEFAULT 0,
 operation_uuid uuid, outcome jsonb
);
CREATE TABLE IF NOT EXISTS device_runtime.rule_executions (
 operation_uuid uuid PRIMARY KEY, rule_uuid uuid NOT NULL, organization_uuid uuid NOT NULL,
 device_uuid uuid NOT NULL, definition jsonb NOT NULL, definition_hash text NOT NULL,
 state jsonb NOT NULL, enabled boolean NOT NULL DEFAULT true, stopped_reason text,
 started_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS rule_execution_enabled ON device_runtime.rule_executions(rule_uuid) WHERE enabled;
CREATE INDEX IF NOT EXISTS rule_execution_device ON device_runtime.rule_executions(device_uuid) WHERE enabled;
CREATE TABLE IF NOT EXISTS device_runtime.rule_checkpoint (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), stream_created timestamptz NOT NULL,
 sequence bigint NOT NULL
);
-- The committed stream's runtime-assigned ID (StreamIdentity). Checkpoints bound
-- before streams carried one keep NULL until the runtime adopts the ID.
ALTER TABLE device_runtime.rule_checkpoint ADD COLUMN IF NOT EXISTS stream_id text;
-- Who holds the runtime lock for a scope and how many times it has changed hands
-- (ADR-046). The scope is 'all' until the runtime is sharded by connection.
CREATE TABLE IF NOT EXISTS device_runtime.runtime_leaders (
 scope text PRIMARY KEY, epoch bigint NOT NULL, instance text NOT NULL,
 acquired_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS device_runtime.rule_inputs (
 event_uuid uuid PRIMARY KEY, consumed_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS device_runtime.rule_transitions (
 id text PRIMARY KEY, operation_uuid uuid NOT NULL, transition jsonb NOT NULL,
 created_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS device_runtime.devices (
 device_uuid uuid PRIMARY KEY, organization_uuid uuid NOT NULL, generation bigint NOT NULL,
 definition jsonb, updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE device_runtime.devices ADD COLUMN IF NOT EXISTS review_required boolean NOT NULL DEFAULT false;
ALTER TABLE device_runtime.devices ADD COLUMN IF NOT EXISTS outcome jsonb;
-- generation fences requests; applied_generation is the one the applied definition
-- came with, which telemetry and automation bindings carry (ADR-027). Older rows get
-- their fence, which every binding that still worked already used.
ALTER TABLE device_runtime.devices ADD COLUMN IF NOT EXISTS applied_generation bigint;
UPDATE device_runtime.devices SET applied_generation=generation WHERE applied_generation IS NULL AND definition IS NOT NULL;
CREATE TABLE IF NOT EXISTS device_runtime.observations (
 event_uuid uuid NOT NULL, organization_uuid uuid NOT NULL, device_uuid uuid NOT NULL,
 configuration_uuid uuid NOT NULL, parameter_uuid uuid NOT NULL,
 received_at timestamptz NOT NULL, observed_at timestamptz NOT NULL, reading jsonb NOT NULL,
 PRIMARY KEY (event_uuid, parameter_uuid, received_at)
);
SELECT create_hypertable('device_runtime.observations', 'received_at', if_not_exists => TRUE, chunk_time_interval => INTERVAL '1 day');
CREATE INDEX IF NOT EXISTS observations_lookup ON device_runtime.observations (organization_uuid,device_uuid,parameter_uuid,received_at DESC);
CREATE INDEX IF NOT EXISTS observations_history_cursor ON device_runtime.observations (organization_uuid,device_uuid,parameter_uuid,received_at DESC,event_uuid DESC);
-- Reporting (charts, state timelines, counter increase) uses observed time; raw records keep receipt order.
CREATE INDEX IF NOT EXISTS observations_observed ON device_runtime.observations (organization_uuid,device_uuid,parameter_uuid,observed_at DESC);
-- Compress chunks after two days so long retention fits small disks: a reading
-- takes about 1 KB until then and about 55 bytes after. Chunks follow receipt
-- time, so only a storage backlog older than two days inserts into compressed
-- chunks, which TimescaleDB accepts more slowly. Segments follow the reporting
-- access path; ordering by observed time lets reports skip compressed batches.
-- Retention cleanup deletes compressed data by predicate.
DO $$ BEGIN
 IF NOT (SELECT compression_enabled FROM timescaledb_information.hypertables WHERE hypertable_schema='device_runtime' AND hypertable_name='observations') THEN
  ALTER TABLE device_runtime.observations SET (timescaledb.compress, timescaledb.compress_segmentby = 'organization_uuid,device_uuid,parameter_uuid', timescaledb.compress_orderby = 'observed_at DESC, received_at DESC, event_uuid');
 END IF;
 -- Older installs have a seven-day policy; replace it once.
 IF NOT EXISTS (SELECT 1 FROM timescaledb_information.jobs WHERE proc_name='policy_compression' AND hypertable_schema='device_runtime' AND hypertable_name='observations' AND (config->>'compress_after')::interval = INTERVAL '2 days') THEN
  PERFORM remove_compression_policy('device_runtime.observations', if_exists => true);
  PERFORM add_compression_policy('device_runtime.observations', compress_after => INTERVAL '2 days');
 END IF;
END $$;
CREATE TABLE IF NOT EXISTS device_runtime.latest (
 organization_uuid uuid NOT NULL, device_uuid uuid NOT NULL, configuration_uuid uuid NOT NULL, parameter_uuid uuid NOT NULL,
 received_at timestamptz NOT NULL, reading jsonb NOT NULL,
 PRIMARY KEY(device_uuid,configuration_uuid,parameter_uuid)
);
CREATE TABLE IF NOT EXISTS device_runtime.diagnostics (
 event_uuid uuid NOT NULL, organization_uuid uuid NOT NULL, device_uuid uuid NOT NULL,
 parameter_uuid uuid NOT NULL, received_at timestamptz NOT NULL, reading jsonb NOT NULL,
 PRIMARY KEY(event_uuid,parameter_uuid)
);
CREATE TABLE IF NOT EXISTS device_runtime.commands (
 command_uuid uuid PRIMARY KEY, organization_uuid uuid NOT NULL, device_uuid uuid NOT NULL,
 parameter_uuid uuid NOT NULL, configuration_uuid uuid NOT NULL, request jsonb NOT NULL,
 status text NOT NULL, sent_at timestamptz, expires_at timestamptz NOT NULL,
 diagnostic text, updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS commands_outstanding ON device_runtime.commands(device_uuid,parameter_uuid) WHERE status IN ('dispatching','sent');
CREATE TABLE IF NOT EXISTS device_runtime.outbox (
 uuid uuid PRIMARY KEY, event jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), published_at timestamptz
);
CREATE INDEX IF NOT EXISTS runtime_outbox_pending ON device_runtime.outbox(created_at) WHERE published_at IS NULL;

-- Separate from lifecycle events: telemetry must never enter the Laravel inbox.
-- Published rows also serve as the durable ingestion deduplication ledger.
CREATE TABLE IF NOT EXISTS device_runtime.telemetry_outbox (
 sequence bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 telemetry_uuid uuid NOT NULL UNIQUE,
 organization_uuid uuid NOT NULL,
 event jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 published_at timestamptz
);
CREATE INDEX IF NOT EXISTS telemetry_outbox_pending ON device_runtime.telemetry_outbox(sequence) WHERE published_at IS NULL;
CREATE INDEX IF NOT EXISTS telemetry_outbox_device_latest ON device_runtime.telemetry_outbox(organization_uuid, (event->>'device_uuid'), sequence DESC);
-- The telemetry stream's head, floor and catch-up read an organization's rows by
-- sequence across devices (spec 030, research R3).
CREATE INDEX IF NOT EXISTS telemetry_outbox_org_sequence ON device_runtime.telemetry_outbox(organization_uuid, sequence);

-- One slim row per stored message, kept for the measurement retention (ADR-042).
-- The outbox above holds a message's full event only for its queue and ledger
-- window; this row keeps the event's identity, order and generation, and readers
-- rebuild its readings from observations and diagnostics. resent lists the readings
-- the storing transaction skipped because an earlier message already stored them:
-- [{"parameter_uuid": …, "observed_at": …, "received_at": …, "historical": …}],
-- NULL when there were none.
CREATE TABLE IF NOT EXISTS device_runtime.telemetry_events (
 sequence bigint PRIMARY KEY,
 telemetry_uuid uuid NOT NULL UNIQUE,
 organization_uuid uuid NOT NULL,
 device_uuid uuid NOT NULL,
 configuration_uuid uuid NOT NULL,
 generation bigint NOT NULL,
 received_at timestamptz NOT NULL,
 resent jsonb
);
CREATE INDEX IF NOT EXISTS telemetry_events_device ON device_runtime.telemetry_events(organization_uuid, device_uuid, received_at DESC, sequence DESC);
-- Events stored before this table existed come from their outbox rows, once: only
-- sequences above the newest event row are copied, so later startups read nothing.
INSERT INTO device_runtime.telemetry_events(sequence,telemetry_uuid,organization_uuid,device_uuid,configuration_uuid,generation,received_at)
 SELECT o.sequence, o.telemetry_uuid, o.organization_uuid, (o.event->>'device_uuid')::uuid, (o.event->>'configuration_uuid')::uuid,
  (o.event->>'generation')::bigint,
  -- Cut, not rounded, to the microsecond, as the readings' received_at column was.
  COALESCE(regexp_replace(o.event->'readings'->0->>'received_at', '(\.\d{6})\d+', '\1')::timestamptz, o.created_at)
 FROM device_runtime.telemetry_outbox o
 WHERE o.sequence > COALESCE((SELECT max(sequence) FROM device_runtime.telemetry_events), 0)
  AND o.event->>'device_uuid' IS NOT NULL AND o.event->>'configuration_uuid' IS NOT NULL AND o.event->>'generation' IS NOT NULL
 ON CONFLICT DO NOTHING;

-- V2 DAG state is isolated from the original geofence evaluator.
CREATE TABLE IF NOT EXISTS device_runtime.dag_executions (
 operation_uuid uuid PRIMARY KEY, workflow_uuid uuid NOT NULL, organization_uuid uuid NOT NULL,
 definition jsonb NOT NULL, definition_hash text NOT NULL, state jsonb NOT NULL,
 enabled boolean NOT NULL DEFAULT true, stopped_reason text, started_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL, next_timer timestamptz, last_trace jsonb NOT NULL DEFAULT '[]'
);
CREATE INDEX IF NOT EXISTS dag_due ON device_runtime.dag_executions(next_timer) WHERE enabled;
CREATE INDEX IF NOT EXISTS dag_org ON device_runtime.dag_executions(organization_uuid) WHERE enabled;
CREATE TABLE IF NOT EXISTS device_runtime.dag_intents (
 id text PRIMARY KEY, operation_uuid uuid NOT NULL REFERENCES device_runtime.dag_executions,
 payload jsonb NOT NULL, created_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS device_runtime.dag_clock (
 singleton boolean PRIMARY KEY CHECK(singleton), cutoff bigint NOT NULL, due_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS device_runtime.dag_evaluations (
 id bigserial PRIMARY KEY,
 operation_uuid uuid NOT NULL REFERENCES device_runtime.dag_executions ON DELETE CASCADE,
 workflow_uuid uuid NOT NULL, organization_uuid uuid NOT NULL,
 received_at timestamptz NOT NULL,
 trigger text NOT NULL, outcome text NOT NULL,
 source jsonb, diagnostic text,
 trace jsonb NOT NULL DEFAULT '[]', intent_ids jsonb NOT NULL DEFAULT '[]',
 trace_truncated boolean NOT NULL DEFAULT false
);
CREATE INDEX IF NOT EXISTS dag_evaluation_workflow ON device_runtime.dag_evaluations(workflow_uuid,id DESC);
CREATE INDEX IF NOT EXISTS dag_evaluation_retention ON device_runtime.dag_evaluations(organization_uuid,received_at);
-- Offline detection (spec 018): one row per monitored device, gateway or adapter
-- source, written when monitoring starts, the subject is first heard, or an episode
-- opens, clears or stops; never per packet. subject_key is device:<device uuid>,
-- gateway:<connection uuid>/<edge node id> or source:<adapter uuid>.
CREATE TABLE IF NOT EXISTS device_runtime.connectivity (
 subject_key text PRIMARY KEY, organization_uuid uuid NOT NULL, kind text NOT NULL,
 monitoring_since timestamptz NOT NULL, heard_since_monitoring boolean NOT NULL DEFAULT false,
 settings_generation bigint NOT NULL DEFAULT 0, episode integer NOT NULL DEFAULT 0,
 open boolean NOT NULL DEFAULT false, offline_since timestamptz, opened_at timestamptz, cause text,
 affected_device_uuids jsonb NOT NULL DEFAULT '[]', updated_at timestamptz NOT NULL DEFAULT now()
);
-- Data point usage (spec 029 US3, ADR-036): readings stored per organization and UTC
-- hour, counted in PersistResult's transaction. The reporter (Store.ReportUsage) sends
-- cumulative counts and records what it sent; rows are pruned after 40 days.
CREATE TABLE IF NOT EXISTS device_runtime.usage_data_points (
 organization_uuid uuid NOT NULL, hour timestamptz NOT NULL,
 count bigint NOT NULL DEFAULT 0, reported_count bigint NOT NULL DEFAULT 0,
 reported_final boolean NOT NULL DEFAULT false,
 PRIMARY KEY (organization_uuid, hour)
);
-- Retention and ledger pruning (Store.cleanup, Store.PruneLedgers).
CREATE INDEX IF NOT EXISTS telemetry_outbox_retention ON device_runtime.telemetry_outbox(organization_uuid,created_at) WHERE published_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS runtime_outbox_published ON device_runtime.outbox(published_at) WHERE published_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS rule_inputs_consumed ON device_runtime.rule_inputs(consumed_at);
-- Without it a large table is scanned past the statement timeout, which ends an
-- organization's cleanup before the tables after it.
CREATE INDEX IF NOT EXISTS diagnostics_retention ON device_runtime.diagnostics(organization_uuid,received_at);
-- Parameter thresholds (spec 048): the document each device is judged against, and what
-- is remembered of each condition. A row is kept when its condition goes, so that the
-- next alert is numbered after the last.
CREATE TABLE IF NOT EXISTS device_runtime.device_thresholds (
 device_uuid uuid PRIMARY KEY, organization_uuid uuid NOT NULL, revision bigint NOT NULL,
 document jsonb NOT NULL, updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS device_runtime.threshold_states (
 device_uuid uuid NOT NULL, parameter_uuid uuid NOT NULL, condition text NOT NULL,
 organization_uuid uuid NOT NULL, set_uuid uuid NOT NULL, level smallint NOT NULL,
 episode bigint NOT NULL, sequence integer NOT NULL,
 up_warning timestamptz, up_critical timestamptz, down_warning timestamptz, down_critical timestamptz,
 last_observed_at timestamptz, last_value jsonb, due_at timestamptz,
 PRIMARY KEY (device_uuid, parameter_uuid, condition)
);
CREATE INDEX IF NOT EXISTS threshold_states_due ON device_runtime.threshold_states(due_at) WHERE due_at IS NOT NULL;
RESET statement_timeout;
