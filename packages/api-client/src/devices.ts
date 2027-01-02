import type {
  CompiledDeviceProfileDefinition,
  DeviceProfileArtifact,
} from "./index"

export type DeviceCapabilities = {
  view: boolean
  manage: boolean
  connections: boolean
  activate: boolean
  command: boolean
  /** Move devices to another organization of the billing account (spec 031); needed in both. */
  move: boolean
  /** Give a connection its write sign-in and switch its writing (`Adapter.write-access`, spec 040). Older payloads omit it. */
  write_access?: boolean
  /** Release an override somebody else made (`Device.release-override`, spec 040). Older payloads omit it. */
  release_override?: boolean
}
export type DevicePresence = "unseen" | "online" | "offline" | "unknown"
export type SparkplugMetric = {
  name: string
  datatype: string
  value: unknown
  alias?: number
  timestamp?: string
  historical?: boolean
  is_null?: boolean
  diagnostic?: string
}
export type SparkplugConnection = {
  uuid: string
  name: string
  group_id: string
  host_id: string
  status: "provisioning" | "ready" | "failed"
  diagnostic: string | null
}
export type Gateway = {
  uuid: string
  name: string
  edge_node_id: string
  connection_uuid: string
  group_id: string
  presence: DevicePresence
  last_seen_at: string | null
  sources_count: number
  /** Devices configured from one of its sources, in every lifecycle; only in the gateways list. */
  devices_count?: number
  /**
   * The device adapter this gateway publishes for, which people see in its place; null for
   * a gateway people run. It has no firmware, setups or credentials of its own.
   */
  adapter: { uuid: string; name: string } | null
  /** The choices saved by the last firmware download for this gateway (spec 027); only in the gateways list. */
  firmware_selection?: import("./firmware").FirmwareSelection | null
  /** The open Gateway offline alert for this gateway (spec 018). */
  offline_alert?: import("./connectivity").OfflineAlert | null
}
export type DiscoveryCandidate = {
  assigned_device_uuid: string | null
  /** Device whose guided setup targets this source before it is reserved; null once assigned. */
  setup_device_uuid?: string | null
  uuid: string
  source_device_id: string
  status: "pending" | "approved" | "rejected"
  presence: DevicePresence
  session_id: string | null
  birth_revision: number
  metrics: SparkplugMetric[]
  last_seen_at: string | null
  gateway: Gateway
  /**
   * For the pipe owner: the organization of the billing account where the source's device is,
   * when it is not this one. Nothing else of that device is shown (spec 031).
   */
  in_use_in?: { organization_name: string } | null
  /** Set when a device adapter's gateway reported the source: activate it there by its serial. An OPC UA source also has its equipment's name. */
  adapter?: { uuid: string; name: string; candidate_uuid: string | null; serial: string | null; source_name?: string | null } | null
}
/**
 * A device's own source. On a hosted device, whose pipe belongs to another organization of
 * the billing account, `gateway` and `adapter` are null: the device's `pipe` names it (spec 031).
 */
export type DeviceCandidate = Omit<DiscoveryCandidate, "gateway"> & { gateway: Gateway | null }
export type DeviceMapping = {
  conversion_mode?: "profile" | "custom" | "none"
  ingress_conversion?: import("./index").IngressConversion | null
  parameter_uuid: string
  metric: string
  command_metric: string | null
  datatype?: string
  command_datatype?: string | null
}
export type DeviceDraft = {
  artifact_uuid: string
  candidate_uuid: string | null
  birth_revision: number | null
  mappings: DeviceMapping[]
}
export type DeviceDefinition = {
  schema_version: "device-configuration.v1" | "device-configuration.v2"
  configuration_uuid: string
  device_uuid: string
  organization_uuid: string
  profile_artifact_uuid: string
  profile_hash: string
  profile_canonical_json: string
  birth_revision: number
  source: {
    connection_uuid: string
    candidate_uuid: string
    group_id: string
    edge_node_id: string
    device_id: string
  }
  mappings: DeviceMapping[]
}
export type DeviceConfiguration = {
  uuid: string
  revision: number
  definition_hash: string
  definition: DeviceDefinition
  profile_artifact_uuid: string | null
  profile_uuid: string | null
  profile_name: string | null
  profile_revision: number | null
  created_at: string
}
export type DeviceOperation = {
  uuid: string
  target_state: "active" | "inactive"
  kind: "resume" | "deactivate" | "configure" | "rollback" | "legacy"
  generation: number
  configuration_uuid: string | null
  status: "pending" | "succeeded" | "failed"
  diagnostic: string | null
  created_at: string
  completed_at: string | null
}
export type DeviceLifecycleRequest = {
  operation_uuid: string
  target_state: "active" | "inactive"
  expected_generation: number
}
export type DeviceOperationResponse = {
  data: DeviceDetail
  operation: DeviceOperation
}
export type Device = {
  state_revision: number
  last_applied_configuration_uuid: string | null
  operation: DeviceOperation | null
  uuid: string
  code: string
  name: string
  serial_number: string | null
  description: string | null
  lifecycle: "registered" | "active" | "deactivated" | "archived"
  presence: DevicePresence
  deployment_status: "idle" | "pending" | "applied" | "failed" | "inactive"
  draft_revision: number
  deployment_generation: number
  desired_configuration_uuid: string | null
  applied_configuration_uuid: string | null
  diagnostic: string | null
  last_seen_at: string | null
  candidate: DeviceCandidate | null
  /** Profile of the applied configuration, else of the last one the runtime confirmed. */
  profile: { uuid: string; name: string; revision: number } | null
  /** The nearest site at or above where the device is placed (spec 009). Calendar periods use `reporting_timezone`. */
  site?: { uuid: string; name: string; timezone: string } | null
  /** Where the device is in the hierarchy, or where it was last when archived (spec 009). */
  entity?: { uuid: string; name: string; path: string } | null
  /** Detail only: parameters placed apart from the device, with their paths (spec 009). */
  parameter_placements?: { parameter_uuid: string; key: string; leaf_name: string; path: string }[]
  tags?: string[]
  attributes?: Record<string, DeviceAttributeValue>
  /** The open connectivity alert listing this device: its own, or its gateway's (spec 018). Presence reads offline while it is open. */
  offline_alert?: import("./connectivity").OfflineAlert | null
  /** What brings its messages in; null without a source or for a directly connected device (spec 031). */
  pipe?: import("./deviceMoves").DevicePipe | null
  /** Where it moved to or from; null unless it moved (spec 031). */
  link?: import("./deviceMoves").DeviceLink | null
}
export type DeviceAttributeValue = string | number | boolean | null
/** A physical location whose IANA time zone cuts days, months and shifts. */
export type Site = {
  uuid: string
  name: string
  timezone: string
  address: string | null
  latitude: number | null
  longitude: number | null
  devices_count?: number | null
}
export type SiteInput = {
  name: string
  timezone: string
  address?: string | null
  latitude?: number | null
  longitude?: number | null
}
export type DeviceDetail = Device & {
  /** IANA zone that cuts days and months: the site's, else the organization's, else UTC. */
  reporting_timezone?: string
  /** A hosted device's installations are on another organization's adapter, so their revision is null (spec 031). */
  installations?: {uuid: string; manufacturer_serial: string; adapter_revision_uuid: string | null; started_at: string; ended_at: string | null}[]
  /**
   * For a device collected from a building's server (spec 040): whether a control can send
   * now, and why not. Null for any other device; `connection` is null outside its own organization.
   */
  building_writes?: {
    connection: {uuid: string; name: string} | null
    /** How old a reading may be and still count as the point's current state: two rhythms of its data source and a little. */
    state_within_seconds: number
    allowed: boolean
    reason: import("./adapters").BuildingWriteReason | "not_a_command_point" | null
    message: string | null
  } | null
  /** Its command points that take equipment out of automatic, with the value that puts it back (spec 040 FR-004). */
  override_points?: Array<{parameter_key: string; automatic: number | boolean}>
  /** The duration an override is offered first in the device's organization. */
  override_default_duration?: OverrideDuration
  retention: RetentionSetting
  draft: DeviceDraft | null
  draft_artifact: DeviceProfileArtifact | null
  configurations: DeviceConfiguration[]
}
/** How long an override lasts before the platform releases it (spec 040 FR-019). */
export type OverrideDuration = "one_hour" | "four_hours" | "next_morning" | "until_released"
/** A person as an override names them: the integer `user_id` (ADR-013). */
export type OverridePerson = {user_id: number; name: string}
/**
 * One point of one device that is out of automatic (spec 040 FR-018). An override
 * `made` at the `building` has no uuid, no person and no start: only when it was last read.
 */
export type DeviceOverride = {
  uuid: string | null
  made: "platform" | "building"
  device: {uuid: string; name: string}
  parameter_uuid: string
  parameter_key: string
  parameter_name: string
  value: number | boolean
  automatic: number | boolean
  /** The parameter's labels for these values (Manual, Auto); null when it has none. */
  value_label: string | null
  automatic_label: string | null
  made_by: OverridePerson | null
  /** The automation that made it; `made_by` is then the person who approved its commands (FR-034). */
  automation: {uuid: string; name: string} | null
  command_uuid: string | null
  started_at: string | null
  seen_at: string | null
  /** When the platform releases it; null for until somebody does. */
  release_at: string | null
  /** The platform's release is on its way. */
  releasing: boolean
  /** The platform's release did not arrive; nothing tries again until a person releases it. */
  release_failed_at: string | null
  release_failure: string | null
  released_at: string | null
  ended: "released" | "duration" | "building" | null
  released_by: OverridePerson | null
  /** Whether the caller may release it: their own with `Device.command`, another's with `Device.release-override`. */
  can_release: boolean
}
export type DeviceInput = {
  name: string
  code: string
  serial_number?: string | null
  description?: string | null
  /** Deprecated: places the device at a site. Use `entity_uuid`, never both. */
  site_uuid?: string | null
  /** Places the device at any entity that accepts devices (needs `Entity.manage`). */
  entity_uuid?: string | null
  tags?: string[]
  attributes?: Record<string, DeviceAttributeValue>
}
export type Measurement = {
  installation_uuid?: string
  adapter_revision_uuid?: string
  manufacturer_serial?: string
  parameter_uuid: string
  key: string
  label: string
  data_type: string
  unit: string | null
  value: unknown
  quality: "good" | "stale" | "invalid" | "inactive"
  diagnostic?: string
  observed_at: string
  received_at: string
  last_valid_received_at?: string
  historical: boolean
}
export type HistorySeries = {
  /** The newest configuration in the series. */
  configuration_uuid: string
  unit: string | null
  data_type: string
  /** Configuration revisions joined into this series, oldest first, with where each starts. */
  configurations?: Array<{ configuration_uuid: string; from: string; recorded_in?: import("./deviceMoves").RecordedIn }>
  points: Array<{
    at: string
    value: unknown
    min?: number
    max?: number
    /** Readings in the bucket. 0 marks where the series stopped reporting, to break the line. */
    count: number
    recorded_in?: import("./deviceMoves").RecordedIn
  }>
}
export type HistoryRecord = {
  installation_uuid?: string
  adapter_revision_uuid?: string
  manufacturer_serial?: string
  event_uuid: string
  configuration_uuid: string
  parameter_uuid: string
  received_at: string
  observed_at: string
  data_type: string
  unit: string | null
  value: unknown
  quality: "good" | "stale" | "invalid" | "inactive" | string
  diagnostic?: string
  /** `source` for a moved device's predecessor's records, which keep its `configuration_uuid`. */
  recorded_in?: import("./deviceMoves").RecordedIn
}
export type HistoryRecordsMeta = {
  from: string
  to: string
  limit: number
  page_size: number
  returned: number
  consumed: number
  next_cursor: string | null
  has_more: boolean
  limit_reached: boolean
}
export type HistoryRecordsPage = {
  data: HistoryRecord[]
  meta: HistoryRecordsMeta
}
export type StateHistorySegment = {
  from: string
  to: string
  value: unknown
  known: boolean
  data_type?: string
  configuration_uuid?: string
  recorded_in?: import("./deviceMoves").RecordedIn
}
export type StateHistoryDuration = {
  value: unknown
  known: boolean
  data_type?: string
  duration_ms: number
  percentage: number
}
export type StateHistory = {
  from: string
  to: string
  durations: StateHistoryDuration[]
  timeline: StateHistorySegment[]
  sampled: boolean
}
export type UnitDefinition = {
  symbol: string
  name: string
  quantity: string
  /** value_in_base = value * factor + offset */
  factor: number
  offset: number
  aliases: string[]
}
export type UnitCatalogue = {
  quantities: Record<string, { label: string; base: string }>
  units: UnitDefinition[]
}
export type CounterBucket = "15m" | "1h" | "1d" | "1w" | "1mo" | "1y"
/** What to compare, the baseline first: readings over one period, or one reading over several. */
export type ComparisonQuery = {
  series: Array<{ device_uuid: string; parameter_uuid: string; from: string; to: string }>
  /** For numbers: split each series at this value. A value equal to it counts as above. */
  limit?: number | null
  /** For counters: a day when left out. */
  bucket?: Exclude<CounterBucket, "15m"> | null
}
export type ComparisonFigure = {
  /** `average`, `time_above`, `total`, `time_in:<value>` and so on. */
  key: string
  /** The name the device's profile gives a state. */
  label?: string
  /** The reading's unit, `s` for a duration, null for a count. */
  unit: string | null
  /** One for each series, null where it has none. */
  values: Array<number | null>
  /** For durations: each value in words, such as `4 d 5 h`. */
  texts?: Array<string | null>
  /** With two series: the second minus the first. */
  difference?: number | null
  difference_text?: string | null
  /** Of the first value: null when that is zero or missing. */
  difference_percent?: number | null
}
export type ComparisonNote = {
  code: "time_zones_differ" | "range_shortened" | "low_coverage" | "averages_differ" | "partial_bucket" | "changes_not_counted"
  /** The place of the series it is about, or null for all of them. */
  series: number | null
  message: string
}
/** Finished figures for one to four readings (spec 045). */
export type MeasurementComparison = {
  kind: "number" | "counter" | "state"
  unit: string | null
  limit: number | null
  bucket: string | null
  series: Array<{
    device: { uuid: string; name: string }
    parameter: { uuid: string; name: string }
    from: string
    to: string
    timezone: string
    covered_percent: number
    last_reading_at: string | null
    /** For counters. */
    buckets?: Array<{ at: string; value: number; partial: boolean }>
  }>
  figures: ComparisonFigure[]
  /** What to know before trusting the figures. */
  notes: ComparisonNote[]
}
/** Up to 30 on/off or named readings over one period, for a board of machines (spec 051). */
export type BoardStatesQuery = {
  series: Array<{
    device_uuid: string
    parameter_uuid: string
    /** Which values count as running. Without it: on, or the states the device profile calls good. */
    running?: Array<string | boolean>
  }>
} & ({ period: "today" | "7d" | "month" } | { from: string; to: string })
export type BoardStateKind = "running" | "stopped" | "unknown"
export type BoardStateSeries = {
  device: { uuid: string; name: string | null }
  parameter: {
    uuid: string
    name: string | null
    data_type: string | null
    states: Array<{ value: string | number | boolean | null; label: string | null; tone: string | null }>
  }
  /** False when the reading is gone, or the device is not in the organization. */
  available: boolean
  presence: string
  /** `unknown` when it does not report, or its value is too old by the platform's rule. */
  state: BoardStateKind
  value: unknown
  /** Since when it has been in this state; `since_exact` is false when it has been longer than that. */
  since: string | null
  since_exact: boolean
  last_reading_at: string | null
  running_ms: number
  stopped_ms: number
  unknown_ms: number
  /** Of the time with data: the unknown time is in neither part. */
  running_percent: number | null
  timeline: Array<{ from: string; to: string; state: BoardStateKind; value: unknown }>
  /** The timeline is drawn coarser than the readings; the times are exact. */
  sampled: boolean
}
export type BoardStates = {
  from: string
  to: string
  /** What the answer is true at: now, or the end of a period that is over. */
  until: string
  live: boolean
  timezone: string
  running: number
  reporting: number
  not_reporting: number
  series: BoardStateSeries[]
}
/** Counter consumption per calendar bucket. Days and months start in `timezone`. */
export type CounterIncrease = {
  from: string
  to: string
  bucket: CounterBucket
  timezone: string
  unit: string | null
  points: Array<{
    at: string
    increase: number
    samples: number
    /** Decreases treated as a reset or rollover within this bucket. */
    resets: number
    /** The bucket extends outside the requested range or into the future. */
    partial: boolean
    recorded_in?: import("./deviceMoves").RecordedIn
  }>
}
export type DeviceCommand = {
  actor_name: string
  /** The application the person sent it through (ADR-033), or null. Older payloads omit it. */
  application?: { uuid: string; name: string } | null
  uuid: string
  configuration_uuid: string
  parameter_uuid: string
  value: unknown
  status:
    | "prepared"
    | "pending"
    | "sent"
    | "observed"
    | "failed"
    | "timed_out"
    | "uncertain"
    | "already_at_target"
    | "cancelled"
  confirmed_at: string | null
  expires_at: string
  sent_at: string | null
  completed_at: string | null
  diagnostic: string | null
  /** Why a building's server or its adapter refused the command (spec 040); null otherwise. */
  reason: CommandRefusalReason | null
  /** What the parameter read before the command, where it was known. */
  previous_value: unknown
  /** How long the override this command makes lasts; null for a command that overrides nothing. */
  override_duration: OverrideDuration | "custom" | null
  override_release_at: string | null
  /** `override_release` on the command the platform sends when an override's duration ends. */
  origin: "override_release" | null
  created_at: string
}
/** What a command that takes an override point out of automatic may say about how long. */
export type CommandOverride = {duration: OverrideDuration} | {release_at: string}
export type CommandRefusalReason =
  | "not_allowed"
  | "out_of_range"
  | "wrong_type"
  | "not_writable"
  | "not_found"
  | "rate_limited"
  | "no_connection"
  | "refused"
export type RetentionSetting = {
  cleanup?: {
    at: string
    status: string
    deleted_rows: number
    diagnostic: string
  } | null
  cleanup_failures?: number
  days: number
  /** `billing_account`: the organization's billing account sets it through its plan or an override. */
  source: "default" | "platform" | "billing_account" | "organization"
  override_days: number | null
  revision: number
  platform_days: number
  /** What the platform falls back to without a default of its own. Older payloads omit it. */
  default_days?: number
  /** What cleanup uses now: the previous, longer period while a billing change's grace runs. Older payloads omit it. */
  cleanup_days?: number
  /** The billing account's retention for an organization, or null when it sets none. */
  billing_days?: number | null
  /** A billing change shortened retention (spec 029 US4). Null when nothing is pending. */
  pending_reduction?: RetentionReduction | null
  cutoff: string
}
/**
 * Retention a billing change shortened: `days` from `from`, when the last grace ends, and
 * `steps`, each date cleanup shortens and the period it keeps from then (spec 029
 * FR-020, FR-022). Older payloads omit `steps`.
 */
export type RetentionReduction = { days: number; from: string; steps?: { days: number; from: string }[] }
/** An organization in admin Settings → Retention's picker; `manage-retention` sees no more. */
export type RetentionOrganization = { uuid: string; name: string }
export type DeviceValidation = {
  draft_revision: number
  definition: DeviceDefinition
  preview: { valid: boolean; readings: Measurement[] }
}
export function configurationProfile(
  configuration: DeviceConfiguration,
): CompiledDeviceProfileDefinition {
  return JSON.parse(
    configuration.definition.profile_canonical_json,
  ) as CompiledDeviceProfileDefinition
}

export type DeviceDirectoryMeta = {
  current_page: number
  last_page: number
  total: number
}
export type DeviceDirectoryQuery = {
  search?: string
  page?: number
  per_page?: number
  gateway_uuid?: string
  /** Discovery only: pending sources that no device has reserved or claimed in setup. */
  available?: 1
  /** Discovery candidates only. */
  status?: DiscoveryCandidate["status"]
  /** Discovery candidates only: sources no device has reserved yet. */
  unassigned?: boolean
  /** Gateways only: `gateway` leaves out device adapters' publishers, `adapter` lists only them. */
  kind?: "gateway" | "adapter"
}

/** The organization's gateway health profile, created and published once (spec 026). */
export type GatewayHealthProfile = {
  profile_uuid: string
  /** The latest published revision; null when a profile with the code was never published. */
  artifact_uuid: string | null
  created: boolean
}

/** Moving a profile's active devices on older versions to its latest (spec 042). */
export type ProfileMigrationScope = {
  /** The profile's latest revision; devices move only to it. */
  target_revision?: number
  /** Older revisions whose devices move; all older revisions in use when left out. */
  from_revisions?: number[]
}
export type ProfileMigrationSkip =
  | "moving"
  | "pending_deployment"
  | "outstanding_command"
  | "needs_review"
  | "draft_differs"
  | "does_not_fit"
export type ProfileMigrationRule = { uuid: string; name: string; reason: string }
export type ProfileMigrationRules = { continue: number; stop: ProfileMigrationRule[] }
export type ProfileMigrationPreview = {
  /** Send back with the start request; a changed situation answers 409 with a fresh preview. */
  preview_hash: string
  can_confirm: boolean
  target_revision: number
  versions: {
    revision: number
    devices: number
    changes: { parameter_uuid: string; key: string; change: "added" | "changed" | "removed"; fields: string[] }[]
  }[]
  ready: number
  /** At most 500 devices move in one run. */
  this_run: number
  skipped: { reason: ProfileMigrationSkip; message: string; devices: number }[]
  devices: { uuid: string; name: string; revision: number; reason: ProfileMigrationSkip | null }[]
  automations: ProfileMigrationRules
  geofences: ProfileMigrationRules
}
export type ProfileMigrationInput = ProfileMigrationScope & {
  /** Client-generated; keep it across retries of the same confirm. */
  operation_uuid: string
  preview_hash: string
}
export type ProfileMigrationItemStatus = "pending" | "requested" | "applied" | "failed" | "skipped"
export type ProfileMigrationRun = {
  uuid: string
  kind: "migration" | "correction"
  status: "queued" | "running" | "succeeded" | "partial_failure" | "failed"
  profile_uuid: string
  target_revision: number
  from_revisions: number[]
  counts: Record<ProfileMigrationItemStatus, number>
  created_by: number
  created_at: string
  started_at: string | null
  finished_at: string | null
  /** 100 per page; pass `next_cursor` for the next page. */
  items: {
    device_uuid: string
    device_name: string
    from_revision: number | null
    status: ProfileMigrationItemStatus
    reason: string | null
    attempts: number
  }[]
  next_cursor: string | null
}

/** Bulk onboarding of a gateway's discovered sources with one published profile (spec 026). */
export type BulkOnboardingInput = {
  /** Client-generated; keep it across retries of the same submit. */
  operation_uuid: string
  artifact_uuid: string
  /** Must contain {device_id}; may also use {gateway} and {n}. */
  name_pattern: string
  source_device_ids: string[]
}
export type BulkOnboardingItemStatus =
  | "pending"
  | "activation_requested"
  | "active"
  | "skipped"
  | "failed"
export type BulkOnboardingItem = {
  source_device_id: string
  /** `active` once the runtime has acknowledged the device; never stored. */
  status: BulkOnboardingItemStatus
  reason: string | null
  device_uuid: string | null
  attempts: number
}
export type BulkOnboardingRun = {
  uuid: string
  status: "queued" | "running" | "succeeded" | "partial_failure" | "failed"
  gateway_uuid: string
  artifact_uuid: string
  profile: { uuid: string | null; name: string | null; revision: number }
  name_pattern: string
  created_by: number
  created_at: string
  started_at: string | null
  finished_at: string | null
  /** `active` is the part of `activation_requested` the runtime has acknowledged. */
  counts: Record<BulkOnboardingItemStatus, number>
  /** 100 per page; pass `next_cursor` for the next page. */
  items: BulkOnboardingItem[]
  next_cursor: string | null
}

/** One group of a question: a place, a profile or a tag. */
export type OpenedGroup = { entity_uuid: string } | { profile_uuid: string } | { tag: string }
export type GroupFiguresQuery = {
  /** What one unit costs, for the figure `cost`. */
  price?: { amount: number; currency: string } | null
  /** Places, with everything below them, and devices. All devices when left out. */
  within?: ({ entity_uuid: string } | { device_uuid: string })[]
  by: "places" | "profiles" | "tags" | "devices" | "named"
  /** For places: the uuid of an entity type. */
  level?: string | null
  readings?: string[]
  figure: string
  from?: string | null
  to?: string | null
  compared_from?: string | null
  compared_to?: string | null
  limit?: number | null
  count_together?: string[]
  /** Answers the devices of this one group instead. */
  opened?: OpenedGroup
}
export type GroupFigure = {
  /** How many devices have readings. */
  devices: number
  /** In the answer's `unit`, a time in seconds with its words in `value_text`. */
  value?: number | null
  value_text?: string
  /** Of the whole, for a figure that adds up. */
  share_percent?: number
  compared?: number | null
  compared_text?: string
  difference?: number | null
  difference_text?: string
  difference_percent?: number
  part_of_change_percent?: number
  covered_percent?: number
  names?: string[]
  /** For `devices_now`. */
  online?: number
  offline?: number
  unknown?: number
  never_seen?: number
  offline_names?: string[]
  /** For `alerts`. */
  still_open?: number
  critical?: number
  muted?: number
}
/** One of these says which group it is; `others` is how many the last row holds together. */
export type GroupRow = GroupFigure & {
  place?: { uuid: string; name: string; path: string }
  profile?: { uuid: string; name: string }
  device?: { uuid: string; name: string }
  tag?: string
  others?: number
}
export type GroupFigures = {
  figure: string
  readings?: string[]
  unit?: string | null
  from?: string
  to?: string
  compared_from?: string
  compared_to?: string
  /** The time zone that days are counted in. */
  timezone?: string
  /** The largest first. */
  groups: GroupRow[]
  /** Left out when the groups do not make one whole. */
  together?: GroupFigure
  directly_here?: GroupFigure
  without_a_tag?: GroupFigure
  /** Counters that measured what others below them did. They are in no sum. */
  above_others?: { devices: { uuid: string; name: string }[]; place: string; value: number | null; measured_below: number | null; meters_below: number; difference?: number }[]
  groups_without_a_figure?: { groups: number; names: string[] }
  not_in_it?: { why: string; devices: number; names: string[]; first?: string }[]
  notes: { code: string; message: string }[]
}

/** The one reading that stands for a device in a list, asked for after the list (spec 056). */
export type DeviceReading = {
  device_uuid: string
  /**
   * What the device's most severe active automation alert watches, or else the first reading in its profile's order
   * that it has reported. Null when it never reported, and when `readings_available` is false.
   */
  reading:
    | (import("./readings").ReadingNow & {
        parameter_uuid: string
        key: string
        label: string
        unit: string | null
        data_type: string
        /** The decimals its profile shows it with. */
        precision: number | null
      })
    | null
  /** The alert that made this the main reading, if one did. */
  alert: { uuid: string; severity: import("./alerts").AlertSeverity } | null
}
