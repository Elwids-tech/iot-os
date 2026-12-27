export interface TelemetryRecord {
  event_uuid: string; configuration_uuid: string; parameter_uuid: string;
  received_at: string; observed_at: string; data_type: string; unit: string | null;
  value: unknown; quality: string; timestamp_source: string; historical: boolean;
  /** `source` for a moved device's readings from before its move, read where they were recorded. */
  recorded_in?: "self" | "source";
}
export interface RecordOptions extends Omit<HistoryOptions, "maxPoints"> {
  limit?: number; pageSize?: number; cursor?: string;
}
export interface TelemetryRecords {
  schema_version: "telemetry-records.v1"; device_uuid: string; parameter_uuid: string; data: TelemetryRecord[];
  meta: { from: string; to: string; limit: number; page_size: number; returned: number;
    consumed: number; next_cursor: string | null; has_more: boolean; limit_reached: boolean };
}
export interface LocationBinding {
  version_uuid: string;
  binding: { schema_version: "location-binding.v1"; uuid: string; revision: number;
    organization_uuid: string; device_uuid: string; configuration_uuid: string; generation: number;
    latitude_parameter_uuid: string; longitude_parameter_uuid: string; accuracy_parameter_uuid: string | null;
    pairing: "same_event"; max_age_seconds: number; max_future_skew_seconds: number; allow_unknown_accuracy: boolean };
}
export interface LocationFix {
  schema_version: "location-fix.v1"; binding_uuid: string; binding_revision: number;
  event_id: string; organization_uuid: string; device_uuid: string; configuration_uuid: string;
  generation: number; evaluated_at: string; observed_at: string | null; received_at: string | null;
  timestamp_source: string; historical: boolean; status: "unknown" | "valid"; reason: string;
  live_eligible: boolean; point: { latitude: number; longitude: number; accuracy_metres: number | null } | null;
}
export interface TelemetryReading {
  parameter_uuid: string; key: string; label: string; data_type: string; unit: string | null;
  value: unknown; quality: string; observed_at: string; received_at: string;
  historical: boolean; timestamp_source?: string; last_valid_received_at?: string;
}
export interface LatestTelemetry {
  schema_version: "telemetry-latest.v1"; device_uuid: string; configuration_uuid: string | null;
  presence: string; data: TelemetryReading[];
}
/** One device of a batch latest read: its readings as `latestTelemetry()` returns them, with the device read's presence and last-seen time. */
export interface LatestBatchEntry {
  device_uuid: string; configuration_uuid: string | null; presence: string; last_seen_at: string | null;
  readings: TelemetryReading[];
}
export interface LatestBatch { schema_version: "telemetry-latest-batch.v1"; data: LatestBatchEntry[] }
export interface HistoryPoint { at: string; value: unknown; count: number; min?: number; max?: number; recorded_in?: "self" | "source" }
export interface TelemetryHistory {
  schema_version: "telemetry-history.v1"; device_uuid: string; parameter_uuid: string;
  retention_days: number; from: string | null; to: string | null;
  data: { configuration_uuid: string; unit: string | null; data_type: string; points: HistoryPoint[] }[];
}
export interface HistoryOptions {
  parameterUuid: string; from: string; to: string; maxPoints?: number; signal?: AbortSignal;
}
/** One parameter of a device's profile (0.6.0): `name` is the profile's label, `decimals` its display precision. */
export interface DeviceParameter {
  uuid: string; key: string; name: string; unit: string | null; data_type: string; decimals: number | null;
  accepts_command: boolean; reports_state: boolean;
}
export interface DeviceProfileSummary { uuid: string; name: string; revision: number }
export interface DeviceSite { uuid: string; name: string; timezone: string }
/** A device parameter as it appears in the hierarchy (0.7.0): its name there and its full path. */
export interface DevicePoint { parameter_uuid: string; leaf_name: string; path: string }
export interface Device {
  uuid: string; code: string; name: string; lifecycle: string; presence: string;
  last_seen_at: string | null;
  /** The device read carries these (0.6.0); the list does not. `parameters` is empty without a profile revision. */
  profile?: DeviceProfileSummary | null; site?: DeviceSite | null; parameters?: DeviceParameter[];
  /** With `entities:read` as well (0.7.0): where the device is placed, or was last placed when archived, and its points. */
  entity?: { uuid: string; path: string } | null; points?: DevicePoint[];
  /** Read with a person's token only (0.8.0): the parameters that person could command now. */
  commandable_parameters?: CommandableParameter[];
}
/**
 * An entity of the hierarchy the application may see (0.7.0, `entities:read`).
 * `in_scope` is false for an ancestor shown only to complete a path; its devices are not granted.
 */
export interface Entity {
  uuid: string; name: string; path: string; type_key: string; parent_uuid: string | null; in_scope: boolean;
}
export interface EntityPage { schema_version: "integration-entities.v1"; data: Entity[]; next_cursor: string | null }
/** A site of the organization with the number of granted devices at it (0.6.0, `entities:read`). */
export interface Site {
  uuid: string; name: string; timezone: string; address: string | null;
  latitude: number | null; longitude: number | null; granted_devices_count: number;
}
export interface Alert {
  uuid: string; episode: number; condition: "active" | "cleared";
  activated_at: string | null; cleared_at: string | null; acknowledged_at: string | null;
  workflow_uuid: string; workflow_name: string; device_uuid: string;
  execution_stopped_reason: string | null;
}
export type TrailWindow = "1h" | "6h" | "24h" | "7d";
export interface GeofencePolicy { outside_for_seconds: number; max_gap_seconds: number; minimum_samples: number; uncertainty_metres: number }
export interface GeofenceEvent { uuid: string; geofence_uuid: string; geofence_name: string; assignment_uuid: string; device_uuid: string;
  type: "entered" | "exited" | "wandering_started" | "wandering_resolved"; source_event_uuid: string | null; occurred_at: string }
export interface GeofenceAssignment { uuid: string; device: { uuid: string; name: string; code: string }; workflow_uuid: string; policy: GeofencePolicy;
  desired_geofence_revision: number; applied_geofence_revision: number | null; status: string;
  /** What was last asked of the rule: `inactive` with the status `failed` could not be taken off. */
  target?: "active" | "inactive"; diagnostic: string | null; deployment_status: string }
export interface Geofence { uuid: string; name: string; geometry: { type: "Polygon"; coordinates: number[][][] }; revision: number;
  assignments: GeofenceAssignment[]; created_at: string; updated_at: string }
export interface GeofenceInput { operation_uuid: string; expected_revision: number; name: string; geometry: Geofence["geometry"];
  assignments: Array<{ device_uuid: string; policy: GeofencePolicy }> }
export interface GeofenceActivationBatch { uuid: string; geofence_revision: number; status: "pending" | "partial_failure" | "succeeded";
  items: Array<{ id: number; assignment_uuid: string; device_uuid: string; operation_uuid: string; target: string; status: string; diagnostic: string | null }> }
export interface LocationMapSnapshot { schema_version: "location-map.v1"; trail_window: TrailWindow; geofence: Geofence | null;
  devices: Array<{ device_uuid: string; device_name: string; binding_uuid: string; latest: LocationFix | null; condition: "inside" | "outside" | "unknown";
    active: boolean; trail: { sampled: boolean; segments: Array<Array<{ event_id: string; observed_at: string | null; received_at: string | null; historical: boolean;
      point: { latitude: number; longitude: number; accuracy_metres: number | null } }>> } }> }
export interface Page<T> {
  data: T[];
  meta: { current_page: number; last_page: number; total: number };
}
/** A workflow's `action.event.v1` node fired. `action_id` is stable across retries. */
export interface AutomationTriggered { workflow_uuid: string; action_id: string; name: string; node_id: string }
/**
 * A command to a granted device reached a status after it was confirmed (ADR-033).
 * `application_uuid` names the application a person sent it through, or is null.
 */
export interface CommandStatus { command_uuid: string; device_uuid: string; parameter_uuid: string; value: number | boolean | string;
  status: "sent" | "observed" | "already_at_target" | "failed" | "timed_out" | "uncertain" | "cancelled"; diagnostic: string | null; reason: string | null; application_uuid: string | null }
export interface IntegrationEvent {
  id: string;
  schema_version: "integration-event.v1";
  type: "alert.activated.v1" | "alert.cleared.v1" | "alert.acknowledged.v1" | "geofence.entered.v1" | "geofence.exited.v1" | "geofence.wandering_started.v1" | "geofence.wandering_resolved.v1" | "automation.triggered.v1" | "command.status.v1";
  occurred_at: string;
  recorded_at: string;
  data: Alert | GeofenceEvent | AutomationTriggered | CommandStatus;
}
export interface EventPage { data: IntegrationEvent[]; next_cursor: string; has_more: boolean }
export interface EventOptions { cursor?: string; limit?: number; signal?: AbortSignal }
export interface PageOptions { page?: number; perPage?: number; signal?: AbortSignal }
export interface AlertOptions extends PageOptions { condition?: "active" | "cleared" }
/**
 * A command's parameter the person could command now (0.8.0), on a device read with a
 * person's token: `limits` is the lowest and highest value a building point accepts,
 * `states` the states it may be set to; both are null where the point sets none.
 */
export interface CommandableParameter { uuid: string; key: string; limits: [number, number] | null; states: number[] | null }
export type CommandOverride = { duration: "one_hour" | "four_hours" | "next_morning" | "until_released" } | { releaseAt: string };
/**
 * A command to a granted device as an application sees it (0.8.0): no names of people.
 * `status` moves from `pending` to `sent` and then to one of the final statuses; each
 * change after `pending` is also a `command.status.v1` event.
 */
export interface Command {
  uuid: string; device_uuid: string; parameter_uuid: string; value: number | boolean | string;
  previous_value: number | boolean | string | null;
  status: "prepared" | "pending" | "sent" | CommandStatus["status"];
  diagnostic: string | null; reason: string | null;
  override: { duration: string | null; release_at: string | null } | null;
  created_at: string | null; confirmed_at: string | null; sent_at: string | null; completed_at: string | null; expires_at: string | null;
}
export interface SendCommandInput {
  parameterUuid: string; value: number | boolean | string;
  /** A retry with the same key returns the same command instead of sending it twice. */
  idempotencyKey?: string;
  /** Defaults to the device's applied configuration. */
  configurationUuid?: string;
  /** For a command that takes equipment out of automatic: how long for. */
  override?: CommandOverride;
  signal?: AbortSignal;
}
/** Statuses a command does not leave. */
export const FINAL_COMMAND_STATUSES: readonly Command["status"][] = ["observed", "already_at_target", "failed", "timed_out", "uncertain", "cancelled"];
/**
 * What the platform said about a refused write (0.8.0), read only from a 403, 404, 409 or
 * 422 answer to a write: `message` is the platform's sentence, `errors` the field errors
 * of a 422. Neither is part of the error's own `message`.
 */
export interface IotApiErrorDetail { message: string | null; errors: Record<string, string[]> | null }
export class IotApiError extends Error {
  constructor(public readonly status: number, public readonly retryAfterSeconds: number | null, public readonly detail: IotApiErrorDetail | null = null) {
    super(`IoT API request failed (${status}).`);
    this.name = "IotApiError";
  }
}
export class IotTransportError extends Error {
  constructor() { super("IoT API request could not be completed; it was not retried."); this.name = "IotTransportError"; }
}
export class IotContractError extends Error {
  constructor() { super("IoT API returned an unsupported response."); this.name = "IotContractError"; }
}
const uuid = (value: string): string => {
  if (!/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value)) throw new TypeError("A UUID is required.");
  return value;
};
const record = (value: unknown): Record<string, unknown> => {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new IotContractError();
  return value as Record<string, unknown>;
};
function fields(value: unknown, strings: string[], nullable: string[]): Record<string, unknown> {
  const result = record(value);
  if (strings.some(key => typeof result[key] !== "string") || nullable.some(key => result[key] !== null && typeof result[key] !== "string")) throw new IotContractError();
  return result;
}
function parameter(item: unknown): DeviceParameter {
  const result = fields(item, ["uuid", "key", "name", "data_type"], ["unit"]);
  if ((result.decimals !== null && (!Number.isSafeInteger(result.decimals) || Number(result.decimals) < 0)) || typeof result.accepts_command !== "boolean" || typeof result.reports_state !== "boolean") throw new IotContractError();
  return result as unknown as DeviceParameter;
}
// The 0.6.0 fields are validated when present, so a 0.5 platform's device still parses.
function device(value: unknown): Device {
  const result = fields(value, ["uuid", "code", "name", "lifecycle", "presence"], ["last_seen_at"]);
  if (result.profile !== undefined && result.profile !== null) {
    const profile = fields(result.profile, ["uuid", "name"], []);
    if (!Number.isSafeInteger(profile.revision) || Number(profile.revision) < 1) throw new IotContractError();
  }
  if (result.site !== undefined && result.site !== null) fields(result.site, ["uuid", "name", "timezone"], []);
  if (result.parameters !== undefined) {
    if (!Array.isArray(result.parameters)) throw new IotContractError();
    result.parameters.forEach(parameter);
  }
  if (result.entity !== undefined && result.entity !== null) fields(result.entity, ["uuid", "path"], []);
  if (result.points !== undefined) {
    if (!Array.isArray(result.points)) throw new IotContractError();
    result.points.forEach(point => fields(point, ["parameter_uuid", "leaf_name", "path"], []));
  }
  if (result.commandable_parameters !== undefined) {
    if (!Array.isArray(result.commandable_parameters)) throw new IotContractError();
    result.commandable_parameters.forEach(commandable);
  }
  return result as unknown as Device;
}
const finite = (value: unknown): boolean => typeof value === "number" && Number.isFinite(value);
function commandable(item: unknown): CommandableParameter {
  const result = fields(item, ["uuid", "key"], []);
  const limits = result.limits, states = result.states;
  if ((limits !== null && (!Array.isArray(limits) || limits.length !== 2 || !limits.every(finite) || Number(limits[0]) > Number(limits[1])))
    || (states !== null && (!Array.isArray(states) || !states.every(Number.isSafeInteger)))) throw new IotContractError();
  return result as unknown as CommandableParameter;
}
const SCALAR = ["number", "boolean", "string"];
function command(value: unknown): Command {
  const result = fields(value, ["uuid", "device_uuid", "parameter_uuid", "status"], ["diagnostic", "reason", "created_at", "confirmed_at", "sent_at", "completed_at", "expires_at"]);
  const statuses = ["prepared", "pending", "sent", ...FINAL_COMMAND_STATUSES];
  if (!SCALAR.includes(typeof result.value) || (result.previous_value !== null && !SCALAR.includes(typeof result.previous_value)) || !statuses.includes(String(result.status))) throw new IotContractError();
  if (result.override !== null) fields(result.override, [], ["duration", "release_at"]);
  return result as unknown as Command;
}
function entity(item: unknown): Entity {
  const result = fields(item, ["uuid", "name", "path", "type_key"], ["parent_uuid"]);
  if (typeof result.in_scope !== "boolean") throw new IotContractError();
  return result as unknown as Entity;
}
function site(item: unknown): Site {
  const result = fields(item, ["uuid", "name", "timezone"], ["address"]);
  if (["latitude", "longitude"].some(key => result[key] !== null && (typeof result[key] !== "number" || !Number.isFinite(result[key]))) || !Number.isSafeInteger(result.granted_devices_count) || Number(result.granted_devices_count) < 0) throw new IotContractError();
  return result as unknown as Site;
}
function alert(value: unknown): Alert {
  const result = fields(value, ["uuid", "workflow_uuid", "workflow_name", "device_uuid"], ["activated_at", "cleared_at", "acknowledged_at", "execution_stopped_reason"]);
  if (!Number.isSafeInteger(result.episode) || Number(result.episode) < 1 || !["active", "cleared"].includes(String(result.condition))) throw new IotContractError();
  return result as unknown as Alert;
}
function telemetryReading(item: unknown): TelemetryReading {
  const reading = fields(item, ["parameter_uuid", "key", "label", "data_type", "quality", "observed_at", "received_at"], ["unit"]);
  if (!("value" in reading) || typeof reading.historical !== "boolean" || ["timestamp_source", "last_valid_received_at"].some(key => reading[key] !== undefined && typeof reading[key] !== "string")) throw new IotContractError();
  return reading as unknown as TelemetryReading;
}
function page<T>(value: unknown, parse: (item: unknown) => T): Page<T> {
  const result = record(value); const meta = record(result.meta);
  if (!Array.isArray(result.data) || result.data.length > 100 || !["current_page", "last_page", "total"].every(key => Number.isSafeInteger(meta[key])) || Number(meta.current_page) < 1 || Number(meta.last_page) < 1 || Number(meta.total) < 0) throw new IotContractError();
  return { data: result.data.map(parse), meta: meta as unknown as Page<T>["meta"] };
}

function historyWindow(options: Pick<HistoryOptions, "from" | "to">): void {
    const format = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(Z|[+-]\d{2}:\d{2})$/;
    const span = Date.parse(options.to) - Date.parse(options.from);
    if (!format.test(options.from) || !format.test(options.to) || !Number.isFinite(span) || span <= 0 || span > 31 * 86400000) throw new TypeError("Use RFC3339 timestamps and a history window of at most 31 days.");
}

function integrationEvent(item: unknown): IntegrationEvent {
  const value = fields(item, ["id", "schema_version", "type", "occurred_at", "recorded_at"], []);
  const types = ["alert.activated.v1", "alert.cleared.v1", "alert.acknowledged.v1", "geofence.entered.v1", "geofence.exited.v1", "geofence.wandering_started.v1", "geofence.wandering_resolved.v1", "automation.triggered.v1", "command.status.v1"];
  const type = String(value.type);
  if (value.schema_version !== "integration-event.v1" || !types.includes(type)) throw new IotContractError();
  const data = type.startsWith("alert.") ? alert(value.data)
    : type.startsWith("geofence.") ? fields(value.data, ["uuid", "geofence_uuid", "geofence_name", "assignment_uuid", "device_uuid", "type", "occurred_at"], ["source_event_uuid"])
    : type === "command.status.v1" ? commandStatus(value.data)
    : fields(value.data, ["workflow_uuid", "action_id", "name", "node_id"], []);
  return { ...value, data } as unknown as IntegrationEvent;
}

function commandStatus(value: unknown): CommandStatus {
  const result = fields(value, ["command_uuid", "device_uuid", "parameter_uuid", "status"], ["diagnostic", "reason", "application_uuid"]);
  if (!["number", "boolean", "string"].includes(typeof result.value)) throw new IotContractError();
  return result as unknown as CommandStatus;
}

/** Verify raw request bytes before parsing. Receivers must also deduplicate IDs. */
export async function verifyWebhook(options: {
  body: string | Uint8Array; secret: string; signature: string; timestamp: string;
  deliveryId: string; nowSeconds?: number; toleranceSeconds?: number;
}): Promise<IntegrationEvent> {
  const fail = () => { throw new Error("Invalid webhook signature or timestamp."); };
  const now = options.nowSeconds ?? Math.floor(Date.now() / 1000);
  const tolerance = options.toleranceSeconds ?? 300;
  if (!Number.isSafeInteger(now) || !Number.isSafeInteger(tolerance) || tolerance < 0 || tolerance > 300 || !/^\d{1,12}$/.test(options.timestamp) || Math.abs(now - Number(options.timestamp)) > tolerance || !/^v1=[a-f0-9]{64}$/.test(options.signature) || !/^[a-f0-9-]{36}$/i.test(options.deliveryId) || options.secret.length < 16) return fail();
  const encoder = new TextEncoder();
  const body = typeof options.body === "string" ? encoder.encode(options.body) : options.body;
  if (body.length > 1048576) return fail();
  const prefix = encoder.encode(`${options.timestamp}.${options.deliveryId}.`);
  const message = new Uint8Array(prefix.length + body.length);
  message.set(prefix); message.set(body, prefix.length);
  const signature = new Uint8Array(options.signature.slice(3).match(/../g)!.map(byte => parseInt(byte,16)));
  const key = await crypto.subtle.importKey("raw", encoder.encode(options.secret), {name:"HMAC",hash:"SHA-256"}, false, ["verify"]);
  if (!await crypto.subtle.verify("HMAC",key,signature,message)) return fail();
  try { return integrationEvent(JSON.parse(new TextDecoder("utf-8",{fatal:true}).decode(body))); }
  catch { throw new IotContractError(); }
}

/** Server-only. Store the application token in your backend secret store. */
/** One reading of a stream event (`telemetry-stream.v1`): the committed reading without the platform's internal fields. */
export interface StreamReadingItem {
  parameter_uuid: string; key: string; data_type: string; unit: string | null; value: unknown;
  quality: string; observed_at: string; received_at: string; historical: boolean;
}
/** The first event of a stream: where it starts and how many devices it carries. */
export interface StreamOpenEvent { type: "open"; position: string; devices: number; openedAt: string }
/** One committed telemetry event of one granted device; `position` is the SSE id to resume from. */
export interface StreamReadingEvent {
  type: "reading"; position: string; eventId: string; deviceUuid: string; configurationUuid: string;
  generation: number; readings: StreamReadingItem[];
}
/** The position the iterator resumed from is no longer retained: take a new snapshot; the iterator continues from `position`. */
export interface StreamResetEvent { type: "reset"; position: string }
export type StreamEvent = StreamOpenEvent | StreamReadingEvent | StreamResetEvent;
export interface StreamOptions {
  /** Granted devices to narrow the stream to (1 to 1000); absent means the whole grant. */
  devices?: string[];
  /** The position of the last reading already processed; the stream resumes after it. */
  after?: string;
  /** Ends the iteration quietly when aborted. */
  signal?: AbortSignal;
  /** Milliseconds of consecutive failed reconnects before the iterator throws; 0 retries for ever. Default 300000. */
  maxRetryMs?: number;
}
const POSITION = /^(0|[1-9][0-9]{0,19})$/;
const UUID_SHAPE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const CLOSE_NOW = ["lifetime", "grant_changed", "credentials_changed"];
/** The platform writes a keepalive after 60 s of silence; a connection quiet for this long is dead. */
const STREAM_IDLE_MS = 150000;
interface SseFrame { event: string; id: string | null; data: string }
/** Parses server-sent event frames; a frame cut off by the end of the body is never yielded. */
async function* sseFrames(body: ReadableStream<Uint8Array>): AsyncGenerator<SseFrame> {
  const reader = body.getReader(); const decoder = new TextDecoder();
  let buffer = ""; let event = ""; let id: string | null = null; let data: string[] = [];
  try {
    while (true) {
      // Timed only while waiting for bytes, never while the consumer works. Cancelling
      // ends the read, so a half-open connection is left and resumed like a dropped one.
      const idle = setTimeout(() => void reader.cancel().catch(() => undefined), STREAM_IDLE_MS);
      const { value, done } = await reader.read().finally(() => clearTimeout(idle));
      buffer += done ? decoder.decode() : decoder.decode(value, { stream: true });
      let index: number;
      while ((index = buffer.indexOf("\n")) !== -1) {
        let line = buffer.slice(0, index); buffer = buffer.slice(index + 1);
        if (line.endsWith("\r")) line = line.slice(0, -1);
        if (line === "") {
          if (event || data.length) yield { event, id, data: data.join("\n") };
          event = ""; id = null; data = [];
          continue;
        }
        if (line.startsWith(":")) continue;
        const colon = line.indexOf(":");
        const field = colon === -1 ? line : line.slice(0, colon);
        let content = colon === -1 ? "" : line.slice(colon + 1);
        if (content.startsWith(" ")) content = content.slice(1);
        if (field === "event") event = content; else if (field === "id") id = content; else if (field === "data") data.push(content);
      }
      if (done) return;
    }
  } finally { await reader.cancel().catch(() => undefined); }
}
function streamData(frame: SseFrame, version: string): Record<string, unknown> {
  let parsed: unknown;
  try { parsed = JSON.parse(frame.data); } catch { throw new IotContractError(); }
  const result = record(parsed);
  if (result.schema_version !== version || typeof result.position !== "string" || !POSITION.test(result.position)) throw new IotContractError();
  return result;
}
function streamOpen(frame: SseFrame): StreamOpenEvent {
  const data = streamData(frame, "telemetry-stream-open.v1");
  if (!Number.isSafeInteger(data.devices) || Number(data.devices) < 0 || typeof data.opened_at !== "string") throw new IotContractError();
  return { type: "open", position: data.position as string, devices: data.devices as number, openedAt: data.opened_at };
}
function streamReading(frame: SseFrame): StreamReadingEvent {
  const data = streamData(frame, "telemetry-stream.v1");
  if (frame.id !== data.position || !["event_id", "device_uuid", "configuration_uuid"].every(key => typeof data[key] === "string" && UUID_SHAPE.test(String(data[key]))) || !Number.isSafeInteger(data.generation) || Number(data.generation) < 1 || !Array.isArray(data.readings) || !data.readings.length || data.readings.length > 2000) throw new IotContractError();
  const readings = data.readings.map(item => {
    const reading = fields(item, ["parameter_uuid", "key", "data_type", "quality", "observed_at", "received_at"], ["unit"]);
    if (!("value" in reading) || typeof reading.historical !== "boolean") throw new IotContractError();
    return reading as unknown as StreamReadingItem;
  });
  return { type: "reading", position: data.position as string, eventId: data.event_id as string, deviceUuid: data.device_uuid as string, configurationUuid: data.configuration_uuid as string, generation: data.generation as number, readings };
}
function streamReset(frame: SseFrame): StreamResetEvent {
  return { type: "reset", position: streamData(frame, "telemetry-stream-reset.v1").position as string };
}
function streamClosed(frame: SseFrame): { reason: string; position: string } {
  const data = streamData(frame, "telemetry-stream-closed.v1");
  if (typeof data.reason !== "string") throw new IotContractError();
  return { reason: data.reason, position: data.position as string };
}
/** The platform's sentence and field errors of a refused write; null for other statuses or another body. */
async function refusal(response: Response): Promise<IotApiErrorDetail | null> {
  if (![403, 404, 409, 422].includes(response.status)) return null;
  try {
    const text = await response.text();
    if (text.length > 16384) return null;
    const body = record(JSON.parse(text));
    const message = typeof body.message === "string" ? body.message.slice(0, 500) : null;
    let errors: Record<string, string[]> | null = null;
    if (body.errors && typeof body.errors === "object" && !Array.isArray(body.errors)) {
      errors = {};
      for (const [field, list] of Object.entries(body.errors).slice(0, 50)) if (Array.isArray(list)) errors[field] = list.filter(item => typeof item === "string").slice(0, 10).map(item => item.slice(0, 500));
    }
    return { message, errors };
  } catch { return null; }
}
function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise(resolve => {
    const done = () => { clearTimeout(timer); signal?.removeEventListener("abort", done); resolve(); };
    const timer = setTimeout(done, ms);
    signal?.addEventListener("abort", done, { once: true });
  });
}
/** A person's access token, or a function that returns a current one (called before every request). */
export type PersonToken = string | (() => string | Promise<string>);
interface ClientOptions { baseUrl: string; organization: string; timeoutMs?: number; fetch?: typeof fetch; allowInsecureLocalhost?: boolean }
const UUID_PART = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}";
const PERSON_PATHS = [`devices/${UUID_PART}`, `devices/${UUID_PART}/commands/send`, `commands/${UUID_PART}`, `alerts/${UUID_PART}/acknowledge`].map(path => new RegExp(`^${path}$`, "i"));
const validToken = (token: unknown): token is string => typeof token === "string" && token.length > 0 && !/[\r\n]/.test(token);
export class IotClient {
  #base: string; #token: PersonToken; #fetch: typeof fetch; #timeout: number;
  /**
   * `application` with the application's own token, which reads; `person` with the
   * access token of a person who connected the application at `operate` (ADR-033,
   * 0.8.0), which sends and reads commands, acknowledges alerts and reads a device.
   */
  readonly mode: "application" | "person";
  constructor(options: ClientOptions & ({ token: string; personToken?: never } | { personToken: PersonToken; token?: never })) {
    const url = new URL(options.baseUrl);
    const local = ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname);
    if (url.username || url.password || url.search || url.hash || (url.protocol !== "https:" && !(url.protocol === "http:" && local && options.allowInsecureLocalhost))) throw new TypeError("Use HTTPS, or explicitly allow HTTP on loopback for local development.");
    if (url.pathname !== "/") throw new TypeError("baseUrl must be an API origin without a path.");
    if ((options.token !== undefined) === (options.personToken !== undefined)) throw new TypeError("Pass either an application token or a person's token.");
    if (options.token !== undefined && !validToken(options.token)) throw new TypeError("A valid application token is required.");
    if (options.personToken !== undefined && typeof options.personToken !== "function" && !validToken(options.personToken)) throw new TypeError("A valid person's token is required.");
    const timeout = options.timeoutMs ?? 15000;
    if (!Number.isSafeInteger(timeout) || timeout < 1 || timeout > 120000) throw new TypeError("timeoutMs must be between 1 and 120000.");
    this.#base = `${url.origin}/api/integration/v1/organizations/${uuid(options.organization)}`;
    this.mode = options.token !== undefined ? "application" : "person";
    this.#token = (options.token ?? options.personToken)!; this.#fetch = options.fetch ?? globalThis.fetch; this.#timeout = timeout;
  }
  /**
   * Sends a command to one parameter of a granted device for the person (0.8.0, person
   * mode). The device must be in the application's grant (else 404) and the person must
   * be allowed to command it (else 403). A value outside the point's limits or states is
   * a 422 with `detail.errors`. Resolves when the platform accepted the command, with
   * status `pending`; follow it with `command()` or the `command.status.v1` events.
   */
  async sendCommand(device: string, input: SendCommandInput): Promise<Command> {
    this.#need("person", "sendCommand");
    if (!SCALAR.includes(typeof input.value) || (typeof input.value === "number" && !Number.isFinite(input.value))) throw new TypeError("A number, boolean or string value is required.");
    const body: Record<string, unknown> = { parameter_uuid: uuid(input.parameterUuid), value: input.value };
    if (input.idempotencyKey !== undefined) body.idempotency_key = uuid(input.idempotencyKey);
    if (input.configurationUuid !== undefined) body.configuration_uuid = uuid(input.configurationUuid);
    if (input.override !== undefined) {
      const override = input.override as Record<string, unknown>;
      if ("duration" in override && !("releaseAt" in override) && ["one_hour", "four_hours", "next_morning", "until_released"].includes(String(override.duration))) body.override = { duration: override.duration };
      else if ("releaseAt" in override && !("duration" in override) && typeof override.releaseAt === "string" && Number.isFinite(Date.parse(override.releaseAt))) body.override = { release_at: override.releaseAt };
      else throw new TypeError("An override is a duration or a release time.");
    }
    const response = record(await this.#write(`devices/${uuid(device)}/commands/send`, "POST", body, input.signal));
    const result = command(response.data);
    if (result.device_uuid !== device || result.parameter_uuid !== input.parameterUuid) throw new IotContractError();
    return result;
  }
  /** One command to a granted device, sent by anybody, as it stands now (0.8.0, person mode). */
  async command(id: string, signal?: AbortSignal): Promise<Command> {
    this.#need("person", "command");
    const result = command(record(await this.#request(`commands/${uuid(id)}`, signal)).data);
    if (result.uuid !== id) throw new IotContractError();
    return result;
  }
  /**
   * Acknowledges a workflow alert for the person (0.8.0, person mode). Every device the
   * alert lists must be in the grant (else 404), and the person must be allowed to
   * manage devices (else 403). Acknowledging again is harmless.
   */
  async acknowledgeAlert(id: string, signal?: AbortSignal): Promise<Alert> {
    this.#need("person", "acknowledgeAlert");
    const result = alert(record(await this.#write(`alerts/${uuid(id)}/acknowledge`, "POST", {}, signal)).data);
    if (result.uuid !== id) throw new IotContractError();
    return result;
  }
  /** An application token never commands (ADR-033). */
  #need(mode: "person", method: string): void {
    if (this.mode !== mode) throw new TypeError(`${method}() needs a person's token: an application token never commands.`);
  }
  async #bearer(): Promise<string> {
    let token: unknown;
    try { token = typeof this.#token === "function" ? await this.#token() : this.#token; } catch { throw new TypeError("The person's token could not be obtained."); }
    if (!validToken(token)) throw new TypeError("A valid person's token is required.");
    return token;
  }
  /** What a person's token may reach; anything else is refused before a request. */
  #allowed(path: string): void {
    if (this.mode === "person" && !PERSON_PATHS.some(pattern => pattern.test(path))) throw new TypeError("A person's token reads only device(); use the application's token for the other reads.");
  }
  async eventCheckpoint(signal?: AbortSignal): Promise<string> {
    const response = record(await this.#request("events/checkpoint", signal));
    if (typeof response.cursor !== "string" || !response.cursor || response.cursor.length > 4096) throw new IotContractError();
    return response.cursor;
  }
  async events(options: EventOptions = {}): Promise<EventPage> {
    const query = new URLSearchParams();
    if (options.cursor !== undefined) {
      if (!options.cursor || options.cursor.length > 4096) throw new TypeError("Invalid event cursor.");
      query.set("cursor", options.cursor);
    }
    if (options.limit !== undefined) {
      if (!Number.isInteger(options.limit) || options.limit < 1 || options.limit > 100) throw new TypeError("Invalid event limit.");
      query.set("limit", String(options.limit));
    }
    const response = record(await this.#request("events" + (query.size ? "?" + query : ""), options.signal));
    if (!Array.isArray(response.data) || response.data.length > (options.limit ?? 100) || typeof response.next_cursor !== "string" || !response.next_cursor || response.next_cursor.length > 4096 || typeof response.has_more !== "boolean" || (response.has_more && !response.data.length)) throw new IotContractError();
    const data = response.data.map(integrationEvent);
    return { data, next_cursor: response.next_cursor, has_more: response.has_more };
  }
  async telemetryRecords(id: string, options: RecordOptions): Promise<TelemetryRecords> {
    historyWindow(options);
    const limit = options.limit ?? 500, size = options.pageSize ?? 50;
    if (!Number.isInteger(limit) || limit < 1 || limit > 5000 || !Number.isInteger(size) || size < 1 || size > 100) throw new TypeError("Invalid record limits.");
    if (options.cursor !== undefined && (!options.cursor || options.cursor.length > 512)) throw new TypeError("Invalid record cursor.");
    const query = new URLSearchParams({ parameter_uuid: uuid(options.parameterUuid), from: options.from, to: options.to, limit: String(limit), page_size: String(size) });
    if (options.cursor !== undefined) query.set("cursor", options.cursor);
    const response = record(await this.#request(`devices/${uuid(id)}/telemetry/records?${query}`, options.signal));
    const meta = fields(response.meta, ["from", "to"], ["next_cursor"]);
    if (response.schema_version !== "telemetry-records.v1" || response.device_uuid !== id || response.parameter_uuid !== options.parameterUuid || !Array.isArray(response.data) || response.data.length > size || meta.limit !== limit || meta.page_size !== size || meta.returned !== response.data.length || !Number.isInteger(meta.consumed) || Number(meta.consumed) < response.data.length || Number(meta.consumed) > limit || typeof meta.has_more !== "boolean" || typeof meta.limit_reached !== "boolean" || meta.has_more !== (meta.next_cursor !== null) || (meta.has_more && (!response.data.length || Number(meta.consumed) >= limit || meta.limit_reached)) || (meta.limit_reached && Number(meta.consumed) !== limit) || (typeof meta.next_cursor === "string" && (!meta.next_cursor || meta.next_cursor.length > 512 || meta.next_cursor === options.cursor))) throw new IotContractError();
    const data = response.data.map(item => {
      const row = fields(item, ["event_uuid", "configuration_uuid", "parameter_uuid", "received_at", "observed_at", "data_type", "quality", "timestamp_source"], ["unit"]);
      if (row.parameter_uuid !== options.parameterUuid || !("value" in row) || typeof row.historical !== "boolean") throw new IotContractError();
      return row as unknown as TelemetryRecord;
    });
    return { ...response, data, meta } as unknown as TelemetryRecords;
  }
  async locationBindings(id: string, options: PageOptions = {}): Promise<Page<LocationBinding>> {
    return page(await this.#request(`devices/${uuid(id)}/location-bindings` + this.#query(options), options.signal), item => {
      const version = fields(item, ["version_uuid"], []);
      const binding = fields(version.binding, ["uuid", "organization_uuid", "device_uuid", "configuration_uuid", "latitude_parameter_uuid", "longitude_parameter_uuid"], ["accuracy_parameter_uuid"]);
      if (binding.schema_version !== "location-binding.v1" || binding.pairing !== "same_event" || binding.device_uuid !== id || !["revision", "generation", "max_age_seconds"].every(key => Number.isInteger(binding[key]) && Number(binding[key]) > 0) || !Number.isInteger(binding.max_future_skew_seconds) || Number(binding.max_future_skew_seconds) < 0 || typeof binding.allow_unknown_accuracy !== "boolean") throw new IotContractError();
      return { version_uuid: version.version_uuid, binding } as unknown as LocationBinding;
    });
  }
  async locationFix(id: string, eventId: string, versionUuid: string, signal?: AbortSignal): Promise<LocationFix> {
    const response = record(await this.#request(`devices/${uuid(id)}/locations/${uuid(eventId)}?version_uuid=${uuid(versionUuid)}`, signal));
    const fix = fields(response.data, ["binding_uuid", "event_id", "organization_uuid", "device_uuid", "configuration_uuid", "evaluated_at", "timestamp_source", "reason"], ["observed_at", "received_at"]);
    if (response.version_uuid !== versionUuid || fix.schema_version !== "location-fix.v1" || fix.event_id !== eventId || fix.device_uuid !== id || !["binding_revision", "generation"].every(key => Number.isInteger(fix[key]) && Number(fix[key]) > 0) || !["valid", "unknown"].includes(String(fix.status)) || typeof fix.historical !== "boolean" || typeof fix.live_eligible !== "boolean") throw new IotContractError();
    if (fix.status === "unknown") {
      if (fix.point !== null || fix.live_eligible) throw new IotContractError();
    } else {
      const point = record(fix.point);
      if (typeof point.latitude !== "number" || !Number.isFinite(point.latitude) || Math.abs(point.latitude) > 90 || typeof point.longitude !== "number" || !Number.isFinite(point.longitude) || Math.abs(point.longitude) > 180 || (point.accuracy_metres !== null && (typeof point.accuracy_metres !== "number" || !Number.isFinite(point.accuracy_metres) || point.accuracy_metres < 0)) || (fix.historical && fix.live_eligible)) throw new IotContractError();
    }
    return fix as unknown as LocationFix;
  }
  async latestTelemetry(id: string, signal?: AbortSignal): Promise<LatestTelemetry> {
    const response = fields(await this.#request(`devices/${uuid(id)}/telemetry/latest`, signal), ["device_uuid", "presence"], ["configuration_uuid"]);
    if (response.schema_version !== "telemetry-latest.v1" || response.device_uuid !== id || !Array.isArray(response.data)) throw new IotContractError();
    const data = response.data.map(telemetryReading);
    return { ...response, data } as unknown as LatestTelemetry;
  }
  /** The latest values of 1 to 100 granted devices in one request (`telemetry-latest-batch.v1`); entries follow the request order. */
  async latestQuery(deviceUuids: string[], signal?: AbortSignal): Promise<LatestBatch> {
    if (!Array.isArray(deviceUuids) || !deviceUuids.length || deviceUuids.length > 100 || new Set(deviceUuids).size !== deviceUuids.length) throw new TypeError("Choose between 1 and 100 distinct devices.");
    const response = record(await this.#write("telemetry/latest/query", "POST", { device_uuids: deviceUuids.map(uuid) }, signal));
    if (response.schema_version !== "telemetry-latest-batch.v1" || !Array.isArray(response.data) || response.data.length !== deviceUuids.length) throw new IotContractError();
    const data = response.data.map((item, index) => {
      const entry = fields(item, ["device_uuid", "presence"], ["configuration_uuid", "last_seen_at"]);
      if (entry.device_uuid !== deviceUuids[index] || !Array.isArray(entry.readings)) throw new IotContractError();
      return { ...entry, readings: entry.readings.map(telemetryReading) } as unknown as LatestBatchEntry;
    });
    return { schema_version: "telemetry-latest-batch.v1", data };
  }
  async telemetryHistory(id: string, options: HistoryOptions): Promise<TelemetryHistory> {
    historyWindow(options);
    const max = options.maxPoints ?? 500;
    if (!Number.isInteger(max) || max < 10 || max > 1000) throw new TypeError("maxPoints must be between 10 and 1000.");
    const query = new URLSearchParams({ parameter_uuid: uuid(options.parameterUuid), from: options.from, to: options.to, max_points: String(max) });
    const response = fields(await this.#request(`devices/${uuid(id)}/telemetry/history?${query}`, options.signal), ["device_uuid", "parameter_uuid"], ["from", "to"]);
    if (response.schema_version !== "telemetry-history.v1" || response.device_uuid !== id || response.parameter_uuid !== options.parameterUuid || !Number.isInteger(response.retention_days) || Number(response.retention_days) < 1 || !Array.isArray(response.data)) throw new IotContractError();
    let total = 0;
    const data = response.data.map(item => {
      const series = fields(item, ["configuration_uuid", "data_type"], ["unit"]);
      if (!Array.isArray(series.points)) throw new IotContractError();
      total += series.points.length;
      if (total > 2000) throw new IotContractError();
      const points = series.points.map(item => {
        const point = fields(item, ["at"], []);
        if (!("value" in point) || !Number.isSafeInteger(point.count) || Number(point.count) < 0 || ["min", "max"].some(key => point[key] !== undefined && (typeof point[key] !== "number" || !Number.isFinite(point[key])))) throw new IotContractError();
        return point as unknown as HistoryPoint;
      });
      return { ...series, points };
    });
    return { ...response, data } as unknown as TelemetryHistory;
  }
  async locationMap(input: { deviceUuids: string[]; trailWindow?: TrailWindow; includeTrails?: boolean; geofenceUuid?: string; signal?: AbortSignal }): Promise<LocationMapSnapshot> {
    if (!input.deviceUuids.length || input.deviceUuids.length > 100) throw new TypeError("Choose between 1 and 100 devices.");
    const response = record(await this.#write("location-map/query", "POST", { device_uuids: input.deviceUuids.map(uuid), trail_window: input.trailWindow ?? "24h", include_trails: input.includeTrails ?? true, geofence_uuid: input.geofenceUuid }, input.signal));
    return record(response.data) as unknown as LocationMapSnapshot;
  }
  async geofences(signal?: AbortSignal): Promise<Geofence[]> {
    const response = record(await this.#request("geofences", signal));
    if (!Array.isArray(response.data) || response.data.length > 100) throw new IotContractError();
    return response.data.map(item => record(item) as unknown as Geofence);
  }
  async geofence(id: string, signal?: AbortSignal): Promise<Geofence> {
    return record(record(await this.#request(`geofences/${uuid(id)}`, signal)).data) as unknown as Geofence;
  }
  async createGeofence(input: GeofenceInput, signal?: AbortSignal): Promise<{ data: Geofence; activation: GeofenceActivationBatch }> {
    return await this.#write("geofences", "POST", input, signal) as { data: Geofence; activation: GeofenceActivationBatch };
  }
  async updateGeofence(id: string, input: GeofenceInput, signal?: AbortSignal): Promise<{ data: Geofence; activation: GeofenceActivationBatch }> {
    return await this.#write(`geofences/${uuid(id)}`, "PUT", input, signal) as { data: Geofence; activation: GeofenceActivationBatch };
  }
  async geofenceActivation(id: string, batch: string, signal?: AbortSignal): Promise<GeofenceActivationBatch> {
    return record(record(await this.#request(`geofences/${uuid(id)}/activations/${uuid(batch)}`, signal)).data) as unknown as GeofenceActivationBatch;
  }
  async retryGeofenceActivation(id: string, batch: string, item: number, signal?: AbortSignal): Promise<GeofenceActivationBatch> {
    if (!Number.isSafeInteger(item) || item < 1) throw new TypeError("A valid activation item is required.");
    return record(record(await this.#write(`geofences/${uuid(id)}/activations/${uuid(batch)}/items/${item}/retry`, "POST", {}, signal)).data) as unknown as GeofenceActivationBatch;
  }
  async devices(options: PageOptions = {}): Promise<Page<Device>> {
    return page(await this.#request("devices" + this.#query(options), options.signal), device);
  }
  async device(id: string, signal?: AbortSignal): Promise<Device> {
    return device(record(await this.#request(`devices/${uuid(id)}`, signal)).data);
  }
  /** Every site of the organization, ordered by name, with the granted devices at each; needs `entities:read`. */
  async sites(signal?: AbortSignal): Promise<Site[]> {
    const response = record(await this.#request("sites", signal));
    if (!Array.isArray(response.data)) throw new IotContractError();
    return response.data.map(site);
  }
  /**
   * One page of the entities the application may see, ordered by path (0.7.0); needs
   * `entities:read`. Pass `next_cursor` back as `cursor`; it is null on the last page.
   */
  async entities(options: { cursor?: string; signal?: AbortSignal } = {}): Promise<EntityPage> {
    const query = options.cursor ? "?" + new URLSearchParams({ cursor: options.cursor }) : "";
    const response = record(await this.#request("entities" + query, options.signal));
    if (response.schema_version !== "integration-entities.v1" || !Array.isArray(response.data) || response.data.length > 100
      || (response.next_cursor !== null && typeof response.next_cursor !== "string")) throw new IotContractError();
    return { schema_version: "integration-entities.v1", data: response.data.map(entity), next_cursor: response.next_cursor as string | null };
  }
  /** Every entity the application may see, page by page (0.7.0). */
  async *allEntities(options: { signal?: AbortSignal } = {}): AsyncGenerator<Entity> {
    let cursor: string | undefined;
    for (let pages = 0; pages < 100000; pages++) {
      const response = await this.entities({ cursor, signal: options.signal });
      yield* response.data;
      if (response.next_cursor === null) return;
      if (response.next_cursor === cursor) throw new IotContractError();
      cursor = response.next_cursor;
    }
  }
  async alerts(options: AlertOptions = {}): Promise<Page<Alert>> {
    return page(await this.#request("alerts" + this.#query(options), options.signal), alert);
  }
  async alert(id: string, signal?: AbortSignal): Promise<Alert> {
    return alert(record(await this.#request(`alerts/${uuid(id)}`, signal)).data);
  }
  async *allDevices(options: Omit<PageOptions, "page"> = {}): AsyncGenerator<Device> {
    for (let current = 1; current <= 100000; current++) {
      const response = await this.devices({ ...options, page: current });
      if (response.meta.current_page !== current) throw new IotContractError();
      yield* response.data;
      if (current >= response.meta.last_page) return;
    }
    throw new IotContractError();
  }
  async *allAlerts(options: Omit<AlertOptions, "page"> = {}): AsyncGenerator<Alert> {
    for (let current = 1; current <= 100000; current++) {
      const response = await this.alerts({ ...options, page: current });
      if (response.meta.current_page !== current) throw new IotContractError();
      yield* response.data;
      if (current >= response.meta.last_page) return;
    }
    throw new IotContractError();
  }
  #query(options: AlertOptions): string {
    const result = new URLSearchParams();
    for (const [name, value, max] of [["page", options.page, 100000], ["per_page", options.perPage, 100]] as const) {
      if (value !== undefined) {
        if (!Number.isSafeInteger(value) || value < 1 || value > max) throw new TypeError(`Invalid ${name}.`);
        result.set(name, String(value));
      }
    }
    if (options.condition !== undefined) {
      if (!["active", "cleared"].includes(options.condition)) throw new TypeError("Invalid condition.");
      result.set("condition", options.condition);
    }
    return result.size ? "?" + result.toString() : "";
  }
  /**
   * Follows the granted devices' readings as they are committed (spec 030; needs
   * `telemetry:stream` with `telemetry:read`): an async iterator over the server-sent
   * event stream that yields `open`, `reading` and `reset`. It remembers the last
   * position and reconnects with it after a `closed` event (at once for `lifetime`,
   * `grant_changed` and `credentials_changed`, with backoff otherwise), a dropped
   * connection or a 503, backing off from 1 s to 30 s, for up to `maxRetryMs` of
   * consecutive failed reconnects. 401, 403, 404, 422 and 429 are thrown as
   * `IotApiError`; aborting `signal` ends the iteration. Take a snapshot after each
   * `open` or `reset` position, then apply the readings.
   */
  async *telemetryStream(options: StreamOptions = {}): AsyncGenerator<StreamEvent, void, undefined> {
    const devices = options.devices;
    if (devices !== undefined && (!Array.isArray(devices) || !devices.length || devices.length > 1000 || new Set(devices).size !== devices.length)) throw new TypeError("Choose between 1 and 1000 distinct devices.");
    if (options.after !== undefined && (typeof options.after !== "string" || !POSITION.test(options.after))) throw new TypeError("Invalid stream position.");
    const maxRetry = options.maxRetryMs ?? 300000;
    if (!Number.isSafeInteger(maxRetry) || maxRetry < 0) throw new TypeError("maxRetryMs must be a non-negative integer.");
    const query = new URLSearchParams();
    for (const device of devices ?? []) query.append("devices[]", uuid(device));
    const path = "telemetry/stream" + (query.size ? "?" + query : "");
    const signal = options.signal;
    let position = options.after; let backoff = 1000; let waited = 0;
    const wait = async (ms: number) => {
      if (maxRetry && waited >= maxRetry) throw new IotTransportError();
      await sleep(ms, signal); waited += ms; backoff = Math.min(backoff * 2, 30000);
    };
    while (!signal?.aborted) {
      let connection: { body: ReadableStream<Uint8Array>; release: () => void };
      try {
        connection = await this.#openStream(path, position, signal);
      } catch (error) {
        if (signal?.aborted) return;
        const retryable = error instanceof IotTransportError || (error instanceof IotApiError && [502, 503, 504].includes(error.status));
        if (!retryable || (maxRetry && waited >= maxRetry)) throw error;
        await wait(error instanceof IotApiError && error.retryAfterSeconds ? Math.min(error.retryAfterSeconds * 1000, 30000) : backoff);
        continue;
      }
      let delay = backoff;
      try {
        for await (const frame of sseFrames(connection.body)) {
          if (signal?.aborted) return;
          if (frame.event === "open") { const open = streamOpen(frame); position = open.position; backoff = 1000; waited = 0; yield open; }
          else if (frame.event === "reading") { const reading = streamReading(frame); position = reading.position; yield reading; }
          else if (frame.event === "reset") { const reset = streamReset(frame); position = reset.position; yield reset; }
          else if (frame.event === "closed") { const closed = streamClosed(frame); position = closed.position; delay = CLOSE_NOW.includes(closed.reason) ? 0 : backoff; break; }
        }
      } catch (error) {
        if (signal?.aborted) return;
        if (error instanceof IotContractError) throw error;
        // The connection dropped: reconnect from the last position, with backoff.
      } finally { connection.release(); }
      if (signal?.aborted) return;
      if (delay) await wait(delay);
    }
  }
  async #openStream(path: string, position: string | undefined, signal?: AbortSignal): Promise<{ body: ReadableStream<Uint8Array>; release: () => void }> {
    this.#allowed(path);
    const bearer = await this.#bearer();
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), this.#timeout); // the handshake only; the body follows the caller's signal
    const abort = () => controller.abort();
    signal?.addEventListener("abort", abort, { once: true });
    if (signal?.aborted) controller.abort();
    const release = () => { signal?.removeEventListener("abort", abort); controller.abort(); };
    const headers: Record<string, string> = { Accept: "text/event-stream", Authorization: `Bearer ${bearer}` };
    if (position !== undefined) headers["Last-Event-ID"] = position;
    try {
      const response = await this.#fetch(`${this.#base}/${path}`, { method: "GET", headers, credentials: "omit", redirect: "error", signal: controller.signal });
      if (!response.ok) {
        const raw = response.headers.get("Retry-After");
        throw new IotApiError(response.status, raw !== null && /^\d+$/.test(raw) ? Number(raw) : null);
      }
      if (!response.body || !(response.headers.get("Content-Type") ?? "").toLowerCase().startsWith("text/event-stream")) throw new IotContractError();
      return { body: response.body, release };
    } catch (error) {
      release();
      if (error instanceof IotApiError || error instanceof IotContractError) throw error;
      throw new IotTransportError();
    } finally { clearTimeout(timer); }
  }
  async #request(path: string, signal?: AbortSignal): Promise<unknown> {
    this.#allowed(path.split("?")[0]);
    const bearer = await this.#bearer();
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), this.#timeout);
    const abort = () => controller.abort();
    signal?.addEventListener("abort", abort, { once: true });
    if (signal?.aborted) controller.abort();
    try {
      const response = await this.#fetch(`${this.#base}/${path}`, {
        method: "GET", headers: { Accept: "application/json", Authorization: `Bearer ${bearer}` },
        credentials: "omit", redirect: "error", signal: controller.signal,
      });
      if (!response.ok) {
        const raw = response.headers.get("Retry-After");
        const retry = raw !== null && /^\d+$/.test(raw) ? Number(raw) : null;
        throw new IotApiError(response.status, retry);
      }
      try { return await response.json(); } catch { throw new IotContractError(); }
    } catch (error) {
      if (error instanceof IotApiError || error instanceof IotContractError) throw error;
      // Do not expose fetch errors that can contain authorization headers.
      throw new IotTransportError();
    } finally { clearTimeout(timer); signal?.removeEventListener("abort", abort); }
  }
  async #write(path: string, method: "POST" | "PUT", body: unknown, signal?: AbortSignal): Promise<unknown> {
    this.#allowed(path);
    const bearer = await this.#bearer();
    const controller = new AbortController(); const timer = setTimeout(() => controller.abort(), this.#timeout); const abort = () => controller.abort();
    signal?.addEventListener("abort", abort, { once: true }); if (signal?.aborted) controller.abort();
    try {
      const response = await this.#fetch(`${this.#base}/${path}`, { method, headers: { Accept: "application/json", "Content-Type": "application/json", Authorization: `Bearer ${bearer}` },
        credentials: "omit", redirect: "error", body: JSON.stringify(body), signal: controller.signal });
      if (!response.ok) { const raw = response.headers.get("Retry-After"); throw new IotApiError(response.status, raw !== null && /^\d+$/.test(raw) ? Number(raw) : null, await refusal(response)); }
      try { return await response.json(); } catch { throw new IotContractError(); }
    } catch (error) {
      if (error instanceof IotApiError || error instanceof IotContractError) throw error;
      throw new IotTransportError();
    } finally { clearTimeout(timer); signal?.removeEventListener("abort", abort); }
  }
}
