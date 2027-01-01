import type { AlertSubject, ConnectivityCause, ConnectivityKind } from "./alerts"

/** Stays connected: a death certificate or silence counts. Connects to report: only silence counts. */
export type ConnectionStyle = "stays_connected" | "connects_to_report"

/**
 * Where the runtime's connectivity tracker has a device (spec 018): `waiting` for its first
 * report, `learning` its reporting interval, `monitored`, `pending` (offline within the grace
 * period), `offline`, `recovering` (back within the grace period), `interrupted` by the
 * platform, or `disabled`. `inactive` when the device has no applied configuration, `unknown`
 * when the runtime could not be asked.
 */
export type ConnectivityState =
  | "waiting"
  | "learning"
  | "monitored"
  | "pending"
  | "offline"
  | "recovering"
  | "interrupted"
  | "disabled"
  | "inactive"
  | "unknown"

/** A device's offline-alert settings as they apply now. */
export type ConnectivitySettings = {
  enabled: boolean
  style: ConnectionStyle
  /** Null: automatic, from the reporting and poll intervals. */
  offline_after_seconds: number | null
  grace_seconds: number
  severity: "critical" | "warning" | "info"
  /** The adapter's poll interval; null when the device is not polled. */
  poll_interval_seconds: number | null
}

/** The settings as somebody set them: null is inherited, a device's from its profile and a profile's from the defaults. */
export type OfflineSettings = {
  enabled: boolean | null
  style: ConnectionStyle | null
  /** 60 seconds to 7 days. */
  offline_after_seconds: number | null
  /** Up to one hour. */
  grace_seconds: number | null
  severity: ConnectivitySettings["severity"] | null
}

/** A device that goes longer without reporting than its Offline after allows. */
export type ReportingCheckEntry = {
  device_uuid: string
  name: string
  reporting_interval_seconds: number
  poll_interval_seconds: number | null
  offline_after_seconds: number
  /** What automatic would give it. */
  suggested_offline_after_seconds: number
}

/** GET and PUT device-profiles/{profile}/connectivity. Saving applies at once and leaves the draft alone. */
export type ProfileConnectivity = {
  revision: number
  settings: OfflineSettings
  defaults: Omit<ConnectivitySettings, "poll_interval_seconds">
  devices_total: number
  /** How many of them have settings of their own. */
  devices_overriding: number
  /** Not available while the runtime cannot be asked; the longest 20 are listed. */
  reporting_check: { available: boolean; total: number; devices: ReportingCheckEntry[] }
}

/** What a mute covers: a place with everything below it, and a gateway with the devices behind it. */
export type MuteTargetType = "device" | "gateway" | "place" | "profile"

/** Offline alerts kept quiet until a time. */
export type ConnectivityMute = {
  uuid: string
  /** Without a name when what it covered is gone. */
  target: { type: MuteTargetType; uuid: string | null; name: string | null }
  until: string
  reason: string | null
  created_by: { user_id: number; name: string | null } | null
  created_at: string
  /** When somebody ended it early. */
  ended_at: string | null
}

export type ConnectivityMuteInput = {
  /** Chosen by the client, so a retry makes no second mute. */
  uuid: string
  target_type: MuteTargetType
  target_uuid: string
  /** At most 30 days ahead. */
  until: string
  reason?: string | null
}

/** Where each setting comes from: the platform default, automatic, the device adapter (style), the profile, or the device. */
export type ConnectivitySource = "default" | "automatic" | "adapter" | "profile" | "device"

/** The open connectivity alert concerning a device or gateway. */
export type OfflineAlert = {
  uuid: string
  kind: ConnectivityKind
  cause: ConnectivityCause | null
  /** When the offline condition began. */
  since: string | null
  /** A gateway alert names the gateway the device is offline behind; null if its record is gone. */
  subject: AlertSubject | null
}

/** What the runtime reports about one device's connectivity; times are receipt times. */
export type ConnectivityRuntimeState = {
  state: ConnectivityState
  monitoring_since: string | null
  last_heard_at: string | null
  last_observed_at: string | null
  /** Silence is counted from this time when it is later than the last report. */
  anchor_at: string | null
  /** Median gap between observed times; null until two gaps are known. */
  reporting_interval_seconds: number | null
  readings_counted: number | null
  poll_interval_seconds: number | null
  offline_after_seconds: number | null
  offline_after_automatic: boolean | null
  /** Its gateway's open alert covers it. */
  suppressed_by_gateway: boolean | null
  /** Why monitoring is interrupted: the platform's broker connection, or the adapter restarting. */
  interruption: "connection" | "adapter" | null
  /** Waiting, and last seen before monitoring started. */
  before_monitoring: boolean | null
}

/** GET and PUT devices/{device}/connectivity. */
export type DeviceConnectivity = {
  revision: number
  /** The device's own settings. */
  overrides: OfflineSettings
  effective: ConnectivitySettings
  inherited_from: {
    enabled: ConnectivitySource
    style: ConnectivitySource
    offline_after_seconds: ConnectivitySource
    grace_seconds: ConnectivitySource
    severity: ConnectivitySource
  }
  /** Devices fed by a device adapter always connect to report. */
  style_locked: { reason: "adapter" } | null
  state: ConnectivityRuntimeState
  /** Its Offline after is shorter than the time between its reports. */
  warning: ReportingCheckEntry | null
  alert: OfflineAlert | null
  /** The mute that covers it longest: its own, or one of its gateway, place or profile. */
  mute: ConnectivityMute | null
}
