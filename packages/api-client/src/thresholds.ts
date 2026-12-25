/**
 * Thresholds of a profile parameter, and a device's override of them (spec 048,
 * ADR-074). Which lists a definition has follows the reading: `ranges` for a number,
 * `values` for a boolean or enum, `limits` for a counter.
 */
export type ThresholdKind = "numeric" | "values" | "counter"

export type ThresholdLevel = "normal" | "warning" | "critical"

/** From `from`, which belongs to it, up to the next range. The lowest has `null`. */
export type ThresholdRange = {
  /** Optional when saving; always present in answers. */
  key?: string
  from: number | null
  label: string
  level: ThresholdLevel
  /** The range's own colour, `#rrggbb`; absent, it has its level's. */
  color?: string
  alert: boolean
}

export type ThresholdValue = { value: string; label: string; level: ThresholdLevel; color?: string; alert: boolean }

export type ThresholdPeriod = {
  unit: "hour" | "day" | "week" | "month"
  every: number
  /** A local date and time, such as `2026-01-05T06:00`, in each device's time zone. */
  anchor: string
}

export type ThresholdLimit = {
  /** Optional when saving; always present in answers. */
  key?: string
  label: string
  level: "warning" | "critical"
  color?: string
  amount: number
  alert: boolean
  period: ThresholdPeriod
}

export type ThresholdDefinition = {
  ranges?: ThresholdRange[]
  values?: ThresholdValue[]
  limits?: ThresholdLimit[]
  /** How long a level must last before it counts, 300 when not given. */
  hold_seconds?: number
  /** How far back across a boundary a reading must come to leave a level. */
  margin?: number
}

export type ThresholdPerson = { user_id: number; name: string }

export type ThresholdSet = {
  uuid: string
  profile_uuid: string
  parameter_uuid: string
  /** `null` when the profile no longer has the reading. */
  parameter_key: string | null
  parameter_label: string | null
  /** The device an override is for; `null` for the profile's set. */
  device_uuid: string | null
  kind: ThresholdKind
  unit: string | null
  unit_changed: boolean
  parameter_removed: boolean
  definition: ThresholdDefinition
  recipients: ThresholdPerson[]
  notify_on_clear: boolean
  revision: number
  updated_at: string
  updated_by: ThresholdPerson | null
}

export type ThresholdSetInput = {
  profile: string
  parameter: string
  /** Given to override the profile's set for one device. */
  device?: string | null
  /** 0 for a new set, else the revision that was read; another one is refused with 409. */
  revision: number
  definition: ThresholdDefinition
  /** User IDs, at most 20. */
  recipients: number[]
  notify_on_clear?: boolean
}

/** What applies to one reading of a device: its override, else the profile's set. */
export type EffectiveThreshold = {
  parameter_uuid: string
  parameter_key: string
  parameter_label: string
  set_uuid: string
  source: "profile" | "device"
  kind: ThresholdKind
  unit: string | null
  unit_changed: boolean
  definition: ThresholdDefinition
}

export type DeviceThresholds = { device_uuid: string; thresholds: EffectiveThreshold[] }
