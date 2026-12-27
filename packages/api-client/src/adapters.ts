import type { CompiledDeviceProfileDefinition, Device } from "./index";
export type AdapterSourceType = "platform" | "vendor" | "webhook" | "poll" | "opcua";
/** How a webhook delivery proves it comes from the customer's vendor account. */
export type WebhookAuth =
  | {
      mode: "hmac";
      signature_header: string;
      encoding: "hex" | "base64";
      prefix?: string | null;
      /** When set, the signed string is `<timestamp>.<body>` and the timestamp must be within 5 minutes. */
      timestamp_header?: string | null;
    }
  | { mode: "header"; header: string; scheme: "Bearer" | "" }
  | { mode: "url" };
export type PollParam = { name: string; value: string };
export type PollPlaceholder = "cursor" | "window_start" | "window_end" | "now" | "page_size";
export type PollCredentials =
  | { placement: "none" | "bearer" | "basic" }
  | { placement: "header" | "query"; name: string };
export type PollCursorSettings =
  | { kind: "timestamp" | "token"; pointer: string }
  | { kind: "window"; lag_seconds?: number | null };
export type PollSettings = {
  request: {
    method: "GET" | "POST";
    url: string;
    query: PollParam[];
    headers: PollParam[];
    /** POST only: a JSON template with the same placeholders, at most 16 KiB. */
    body?: string | null;
  };
  credentials: PollCredentials;
  time_format: "iso" | "epoch_s" | "epoch_ms";
  interval_seconds: number;
  page: {
    size?: number | null;
    size_param?: string | null;
    more: "full_page" | "token" | "none";
    max_pages: number;
  };
  /** JSON Pointer to the records array; empty for a top-level array. */
  records: string;
  cursor: PollCursorSettings;
  initial_lookback_seconds: number;
};
export type AdapterSource =
  | { type: "platform"; topics: string[] }
  | { type: "vendor"; url?: string | null; topics: string[] }
  | { type: "webhook"; auth: WebhookAuth }
  | ({ type: "poll" } & PollSettings)
  /** OPC UA (spec 038): read through a saved connection with a point map. */
  | { type: "opcua"; connection_uuid: string | null; point_map: PointMap | null };
export type AdapterFixture = {
  /** Optional for sources without topics (webhooks without a path, polled records). */
  topic?: string;
  payload?: unknown;
  payload_base64?: string;
  expect_error?: boolean;
  expected?: { name: string; value: unknown }[];
  source?: "mqtt" | "webhook" | "poll";
  received_at?: string;
  http?: {
    method: string;
    path: string;
    query: Record<string, string | string[]>;
    content_type: string | null;
    headers: Record<string, string>;
  };
  poll?: { page: number; index: number; count: number; cursor?: string | null };
  /** The body was cut to the capture limit. */
  truncated?: boolean;
};
export type AdapterTest = {
  valid: boolean;
  results: {
    passed: boolean;
    output?: {
      sourceDeviceId: string;
      metrics: {
        name: string;
        value: unknown;
        datatype: string;
        unit: string | null;
      }[];
    };
    error?: string;
  }[];
};
export type AdapterRevision = {
  uuid: string;
  revision: number;
  content_hash: string;
  tested_at: string | null;
  test_result: AdapterTest | null;
};
export type AdapterDraft = {
  name: string;
  artifact_uuid: string;
  code: string;
  fixtures: AdapterFixture[];
  source: AdapterSource;
  secrets?: AdapterSecrets;
};
/** Write-only: blank values keep the saved ones. */
export type AdapterSecrets = {
  username?: string;
  password?: string;
  ca_certificate?: string;
  api_key?: string;
  token?: string;
};
export type AdapterSourceStateValue =
  | "connected"
  | "disconnected"
  | "receiving"
  | "no_deliveries"
  | "rejecting"
  | "idle"
  | "polling"
  | "retrying"
  | "stopped"
  | "not_deployed";
export type AdapterSourceState = {
  state: AdapterSourceStateValue;
  label: string;
  detail: string | null;
};
export type ChecklistStep = "type" | "connect" | "samples" | "decoder" | "deploy" | "activate";
export type ChecklistItem = {
  step: ChecklistStep;
  state: "done" | "waiting" | "attention" | "todo";
  detail: string | null;
};
/** Present for every adapter; the fields after `available` are null unless the source is a webhook. */
export type AdapterWebhook = {
  available: boolean;
  /** In URL token mode this ends at the identifier; the token is shown only when a secret is created. */
  ingest_url: string | null;
  state: "no_deliveries" | "receiving" | "rejecting" | "idle" | null;
  last_delivery_at: string | null;
  active_secrets: number | null;
};
export type AdapterPolling = {
  state: "not_deployed" | "polling" | "retrying" | "stopped";
  reason: string | null;
  next_run_at: string | null;
  last_run_at: string | null;
  cursor: {
    value: string | null;
    kind: string;
    committed_at: string | null;
    run_id?: string | null;
  } | null;
};
export type DeviceAdapter = AdapterDraft & {
  uuid: string;
  draft_revision: number;
  profile_name: string;
  profile: CompiledDeviceProfileDefinition;
  status: string;
  diagnostic: string | null;
  credentials_configured: boolean;
  saved_secrets: Record<"api_key" | "token" | "username" | "password" | "ca_certificate", boolean>;
  webhook: AdapterWebhook;
  /** Null unless the source is polling. */
  polling: AdapterPolling | null;
  source_state: AdapterSourceState;
  checklist: ChecklistItem[];
  applied_revision_uuid: string | null;
  desired_revision_uuid: string | null;
  revision: AdapterRevision;
  revisions: AdapterRevision[];
  health: {
    source_connected?: boolean;
    upstream_connected?: boolean;
    last_message_at?: string;
    checked_at?: string;
  } | null;
  operations: {
    uuid: string;
    action: string;
    status: string;
    diagnostic: string | null;
    revision_uuid: string;
  }[];
  /** An adapter can be deleted while nothing uses it; `reason` says what does. */
  deletion: { allowed: boolean; reason: string | null };
  /** An OPC UA data source's connection and this source's part of it; null for other sources. */
  opcua?: AdapterOpcuaStatus | null;
};
export type AdapterOpcuaStatus = {
  connection: Pick<
    AdapterConnection,
    | "uuid"
    | "name"
    | "endpoint_url"
    | "security_label"
    | "state"
    | "status"
    | "server_certificate"
    | "pending_server_certificate"
    | "client_certificate"
    | "certificate_notices"
  > & { data_sources: number };
  source: {
    /** Null when this data source has not reported for 15 minutes. */
    points_read: number | null;
    points_bad: number | null;
    values_last_hour: number | null;
    checked_at: string | null;
    refused_points: OpcuaRefusedPoint[];
  };
};
export type AdapterDirectory = {
  data: (Pick<
    DeviceAdapter,
    | "uuid"
    | "name"
    | "status"
    | "profile_name"
    | "source"
    | "health"
    | "diagnostic"
    | "source_state"
  > & { deletable: boolean })[];
  tenant: {
    uuid: string;
    status: string;
    broker_url: string | null;
    diagnostic: string | null;
  } | null;
  capabilities: {
    view: boolean;
    manage: boolean;
    connections: boolean;
    activate: boolean;
  };
};
export type AdapterProfile = {
  uuid: string;
  name: string;
  revision: number;
  definition: CompiledDeviceProfileDefinition;
};
export type AdapterCandidate = {
  uuid: string;
  source_device_id: string;
  /** What people call the source: for OPC UA its equipment's name, with parents added until unique (spec 038). */
  name?: string;
  status: string;
  last_seen_at: string;
  preview: {
    sourceDeviceId: string;
    /** A connector source (OPC UA) says how far the server vouches for each value; a bad value is null. */
    metrics: { name: string; value: unknown; unit: string | null; quality?: "good" | "uncertain" | "bad"; reason?: string | null }[];
    observedAt?: string;
    timestampSource?: "source" | "server" | "receipt";
    retained?: boolean;
  };
  installation_uuid: string | null;
  device: Device | null;
  /** The organization of the billing account where the source's device is, when not this one (spec 031); `device` is null then. */
  in_use_in?: { organization_name: string } | null;
  /** The latest decoder input for this source, when kept, so it can become a fixture. */
  input?: AdapterFixture | null;
};
/** What a source last reported that its activation can keep, each reading with the time the source observed it. */
export type AdapterLastReport = {
  observed_at: string | null;
  readings: { key: string; label: string; unit: string | null; value: number | boolean | string; observed_at: string }[];
};
export type AdapterCredential = {
  uuid: string;
  name: string;
  username: string;
  revoked_at: string | null;
};
export type AdapterKit = {
  filename?: string;
  archive_base64?: string;
  broker_url: string;
  ca_certificate: string;
  credential_uuid: string;
  username: string;
  password: string;
  publish_topics: string[];
  instructions: string;
};
export type AdapterProposal = {
  uuid: string;
  code: string;
  summary: string;
  evidence: {
    origin: string;
    note?: string;
    source_id?: string;
    location?: string;
  }[];
  content_hash: string;
  draft_revision: number;
  status: string;
};
export type WebhookSecret = {
  uuid: string;
  label: string;
  origin: "generated" | "vendor";
  created_at: string;
  created_by: { user_id: number; name: string } | null;
  last_used_at: string | null;
  /** Set on the previous secret by a rotation: it keeps working until then. */
  expires_at: string | null;
  revoked_at: string | null;
  active: boolean;
};
export type AdapterOutcome =
  | "accepted"
  | "unauthenticated"
  | "stale_signature"
  | "too_large"
  | "rate_limited"
  | "paused"
  | "broker_unavailable"
  | "bad_request"
  | "decoded"
  | "decode_failed"
  | "validation_failed"
  | "duplicate"
  | "historical";
export type WebhookDetail = {
  ingest_url: string | null;
  auth: WebhookAuth | null;
  state: AdapterWebhook["state"];
  secrets: WebhookSecret[];
  counts: {
    "24h": Partial<Record<AdapterOutcome, number>>;
    "7d": Partial<Record<AdapterOutcome, number>>;
  };
};
export type CreatedWebhookSecret = {
  secret: WebhookSecret;
  /** The generated secret, shown once; null when the person pasted a vendor secret. */
  value: string | null;
  /** Includes the token in URL token mode. */
  ingest_url: string | null;
};
export type AdapterDelivery = {
  uuid: string;
  kind: "sample" | "rejected" | "failed";
  reason: string | null;
  source: "webhook" | "poll" | "mqtt";
  received_at: string;
  source_address: string | null;
  path: string | null;
  content_type: string | null;
  size: number | null;
  delivery_id: string | null;
  error: string | null;
  /** A fixture; rejected deliveries never keep a body. */
  input: AdapterFixture | null;
};
export type FetchResult = {
  /** Null when nothing answered. */
  status: number | null;
  duration_ms: number | null;
  headers: Record<string, string>;
  excerpt: string;
  truncated: boolean;
  record_count: number;
  records: unknown[];
  next_cursor: string | null;
  more: boolean;
  error: string | null;
};
export type PollRun = {
  uuid: string;
  run_id: string;
  started_at: string;
  finished_at: string | null;
  outcome: "ok" | "empty" | "partial" | "retrying" | "stopped";
  http_status: number | null;
  pages: number;
  records: number;
  published: number;
  failed: number;
  duplicates: number;
  cursor_before: string | null;
  cursor_after: string | null;
  error: string | null;
  next_attempt_at: string | null;
};
export type AdapterOperation = {
  uuid: string;
  status: string;
  action?: string;
  diagnostic?: string | null;
  revision_uuid?: string;
};

// OPC UA connections (spec 038, contracts/api.md) -------------------------------------

export type OpcuaFailureReason =
  | "unreachable"
  | "address_not_allowed"
  | "no_shared_security"
  | "server_certificate_changed"
  | "client_certificate_untrusted"
  | "sign_in_refused"
  | "server_busy"
  | "clock_difference"
  | "timeout";
export type OpcuaSecurityPolicy = "None" | "Basic256Sha256" | "Aes128_Sha256_RsaOaep" | "Aes256_Sha256_RsaPss";
export type OpcuaSecurityMode = "None" | "Sign" | "SignAndEncrypt";
export type OpcuaIdentity = "anonymous" | "username" | "certificate";
export type OpcuaCertificate = {
  subject: string;
  /** SHA-256 of the DER, lower-case hex. */
  fingerprint: string;
  valid_from: string | null;
  valid_to: string | null;
  application_uri: string | null;
  accepted_by?: number;
  accepted_at?: string;
};
/** A point the server refused, by data source, equipment and reading, with the server's reason. */
export type OpcuaRefusedPoint = {
  adapter_uuid: string;
  source_id: string;
  key: string;
  reason: string;
  /** Read on the rhythm instead of subscribed, because the server would not subscribe it. */
  polled: boolean;
  first_seen: string;
  last_seen: string;
};
export type OpcuaCertificateNotice = {
  certificate: "server" | "platform";
  fingerprint: string;
  expires_at: string;
  notified_at: string | null;
};
/**
 * Writing to the building's server through a connection (spec 040, ADR-056). Writing is
 * off three times: for the deployment, the organization and the connection.
 */
export type BuildingWriteReason = "deployment_off" | "organization_off" | "no_write_sign_in" | "connection_off";
export type AdapterConnectionWrite = {
  /** The kind of write sign-in; null when the connection has none. Never anonymous. */
  identity: "username" | "certificate" | null;
  username: string | null;
  has_password: boolean;
  has_user_certificate: boolean;
  /** The connection's own switch. */
  enabled: boolean;
  /** Commands a second the connection writes, and how many at once; over it a command is refused. */
  rate: { per_second: number; burst: number };
  switches: { deployment: boolean; organization: boolean; connection: boolean; sign_in: boolean };
  /** True only when a command through this connection can be sent now. */
  allowed: boolean;
  reason: BuildingWriteReason | null;
  message: string | null;
};
/** Secrets are write-only: one left out is kept while the kind stays the same. */
export type AdapterConnectionWriteSignIn = {
  identity: "username" | "certificate";
  username?: string;
  password?: string;
  user_certificate?: string;
  user_private_key?: string;
};
/** What a connection test says about the write sign-in. Nothing is written. */
export type OpcuaWriteCheck =
  | { signed_in: true; point: { source_id: string; key: string } | null; writable: boolean | null; checked_at?: string }
  | { signed_in: false; reason: OpcuaFailureReason; message: string; fix: string | null; checked_at?: string };
export type AdapterConnectionState = "draft" | "awaiting_trust" | "connected" | "unreachable" | "stopped" | "paused";
export type AdapterConnection = {
  uuid: string;
  name: string;
  protocol: "opcua";
  endpoint_url: string;
  runs_at: "platform" | "agent";
  security_policy: OpcuaSecurityPolicy;
  security_mode: OpcuaSecurityMode;
  security_label: string;
  unencrypted_confirmed_by: number | null;
  identity: OpcuaIdentity;
  username: string | null;
  has_password: boolean;
  has_user_certificate: boolean;
  client_certificate: { fingerprint: string | null; expires_at: string | null };
  server_certificate: OpcuaCertificate | null;
  pending_server_certificate: OpcuaCertificate | null;
  write: AdapterConnectionWrite;
  state: AdapterConnectionState;
  status: {
    since?: string;
    reason?: OpcuaFailureReason | null;
    message?: string | null;
    fix?: string | null;
    checked_at?: string;
    limits?: Record<string, number> | null;
    clock_difference_ms?: number | null;
    security?: { policy: string; mode: string; label: string; warning: string | null } | null;
    problems?: { at: string; reason: OpcuaFailureReason }[];
    /** For a connection with a write sign-in: what the last test found it may do. */
    write?: OpcuaWriteCheck | null;
    /** Summed over the data sources collecting through it (spec 038 US5). */
    points_read?: number;
    points_bad?: number;
    values_last_minute?: number;
    values_last_hour?: number;
  } | null;
  refused_points: OpcuaRefusedPoint[];
  /** Certificates expiring within 30 days; people with Device.manage are told once. */
  certificate_notices: OpcuaCertificateNotice[];
  created_at: string | null;
  updated_at: string | null;
};
/** Secrets are write-only: leave one out to keep the stored value. */
export type AdapterConnectionInput = {
  name?: string;
  endpoint_url?: string;
  security_policy?: OpcuaSecurityPolicy;
  security_mode?: OpcuaSecurityMode;
  unencrypted_confirmed?: boolean;
  identity?: OpcuaIdentity;
  username?: string;
  password?: string;
  user_certificate?: string;
  user_private_key?: string;
};
export type OpcuaEndpoint = {
  policy: OpcuaSecurityPolicy | string;
  mode: OpcuaSecurityMode | string;
  label: string;
  strength?: number;
  /** Why the platform will not use this endpoint, when it will not. */
  refused?: string | null;
  warning?: string | null;
  endpoint_url?: string;
  sign_in?: OpcuaIdentity[];
  server_fingerprint?: string | null;
  server_certificate: OpcuaCertificate | null;
};
export type OpcuaTestResult = {
  connected: boolean;
  reason?: OpcuaFailureReason;
  message?: string;
  fix?: string | null;
  limits?: Record<string, number> | null;
  clock_difference_ms?: number | null;
  security?: { policy: string; mode: string; label: string; warning: string | null } | null;
  /** The test failed while the data sources' own session keeps collecting; the connection's state is unchanged. */
  collecting?: boolean;
  write?: OpcuaWriteCheck;
  connection: AdapterConnection;
};
export type OpcuaNode = {
  node_id: string;
  namespace_uri: string;
  name: string;
  display_name: string;
  kind: "folder" | "object" | "point";
  type?: string | null;
  has_children: boolean;
  data_type?: string | null;
  unit?: string | null;
  writable?: boolean;
};
export type OpcuaPoint = {
  node_id: string;
  namespace_uri: string;
  value: number | boolean | string | null | (number | boolean | string | null)[];
  data_type?: string | null;
  unit?: string | null;
  range?: [number, number] | null;
  /** The names of its states, each at its number; null where the server gives none. */
  states?: (string | null)[] | null;
  /** The names in the order the server lists them, only where that is not by number. */
  listed_states?: string[];
  status: string;
  quality: "good" | "uncertain" | "bad";
  reason?: string | null;
  source_time?: string | null;
  /** Whether the server lets the point be written at all (spec 040). */
  writable?: boolean;
  storable?: boolean;
  not_storable?: string | null;
};
export type OpcuaSearchMatch = OpcuaNode & { path: { namespace_uri: string; name: string }[] };
export type OpcuaSearchResult = { matches: OpcuaSearchMatch[]; visited: number; truncated: boolean };
/** The body of a 422 when the server could not be reached. */
export type OpcuaFailure = { message: string; reason: OpcuaFailureReason; fix: string | null };

/** A node in expanded notation, as the API names nodes: nsu=<namespace URI>;<node id>. */
export function opcuaAddress(node: { node_id: string; namespace_uri: string }): string {
  return `nsu=${node.namespace_uri};${node.node_id}`;
}

// Point maps (spec 038, contracts/pointmaps/v1) -------------------------------------------

export type PointMapSegment = { namespace_uri: string; name: string };
export type PointMapDeadband = { kind: "none" | "absolute" | "percent"; value: number };
/**
 * Marks a reading's point as one the platform may write (spec 040). Limits for a number,
 * states for a state, neither for a true or false; `override` when writing it takes the
 * equipment out of automatic.
 */
export type PointMapCommand = {
  state_key: string;
  limits?: [number, number];
  states?: number[];
  override?: { automatic: number | boolean };
};
/** What the server allows of a reading's point: only a writable point may be a command. */
export type OpcuaCommandPoint = { writable: boolean; limits: [number, number] | null; states: (string | null)[] | null };
export type PointMapReading = {
  key: string;
  name: string;
  data_type: "number" | "boolean" | "state" | "text";
  unit?: string | null;
  scale?: number;
  offset?: number;
  range?: [number, number];
  report: { sample_ms: number; deadband: PointMapDeadband };
  command?: PointMapCommand;
  /** Relative to the equipment: a path of names, or a tag pattern for a flat list. */
  address: { relative_path: (PointMapSegment | { namespace_uri?: string; pattern: string })[] };
};
export type PointMapEquipment = {
  source_id: string;
  display_name: string;
  address: { node_id?: string; namespace_uri: string; path: PointMapSegment[] };
  missing?: string[];
  overrides?: Record<string, { node_id: string; namespace_uri: string; path?: PointMapSegment[] }>;
};
export type PointMap = {
  version: 1;
  protocol: "opcua";
  rhythm_seconds: number;
  readings: PointMapReading[];
  equipment: PointMapEquipment[];
};
export type SuggestedReading = Omit<PointMapReading, "address">;
export type SimilarEquipment = {
  source_id: string;
  display_name: string;
  address: { node_id: string | null; namespace_uri: string | null; path: { namespace_uri: string | null; name: string }[] };
  missing: string[];
};
export type PointMapCheckRow = {
  key: string;
  value: OpcuaPoint["value"];
  unit: string | null;
  data_type: string | null;
  quality: OpcuaPoint["quality"] | null;
  status: string | null;
  reason: string | null;
  source_time: string | null;
  /** Whether the server lets the point be written (spec 040); null when it was not found. */
  writable?: boolean | null;
  range?: [number, number] | null;
  states?: OpcuaPoint["states"];
  problem: string | null;
};
/** The review check stored as a revision's test_result for an OPC UA source. */
export type PointMapCheck = {
  valid: boolean;
  equipment: { source_id: string; display_name: string; readings: PointMapCheckRow[] }[];
  problems: { source_id: string | null; key: string | null; at?: string; problem: string }[];
  totals: { devices: number; readings: number; points: number; rows_per_day: number };
  limit: { max: number; used: number; adding: number; over: number };
};

/** A batch of source activations (spec 038 T070): a result for each source done so far. */
export type AdapterActivationBatch = {
  uuid: string;
  status: "queued" | "running" | "done" | "failed";
  total: number;
  results: {
    candidate_uuid: string;
    outcome: "activated" | "already_active" | "failed";
    message: string | null;
    device: { uuid: string; name: string } | null;
  }[];
};
