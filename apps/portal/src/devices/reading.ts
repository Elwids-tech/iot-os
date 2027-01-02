import type { AlertSeverity, Device, DeviceReading } from "@iot-os/api-client"
import type { StatusTone } from "@iot-os/ui/components/status-mark"
import { formatNumber } from "@iot-os/ui/lib/format"
import type { KnownReadings } from "../lib/readings"
import { deviceHealth } from "./model"

/** What a device's row says at its right, before it is drawn. */
export type RowReading =
  /** Asked for, not answered yet: the row keeps its place free. */
  | { kind: "asking" }
  /** Readings cannot be read now, which the list says once. */
  | { kind: "none" }
  /** There is no value to show, and why; `at` is since when. */
  | { kind: "words"; words: string; tone: StatusTone; at: string | null }
  | {
      kind: "value"
      /** The reading's own name. */
      label: string
      value: string
      unit: string | null
      /** The severity of the active alert that watches it. */
      severity: AlertSeverity | null
      stale: boolean
      uncertain: boolean
      at: string | null
    }

/**
 * The main reading of a device in words, in the order of precedence of spec 056's data model:
 * not set up, offline, then what the reading itself says.
 */
export function rowReading(device: Device, known: KnownReadings<DeviceReading>): RowReading {
  const health = deviceHealth(device, { recentMs: Number.POSITIVE_INFINITY })
  if (device.lifecycle === "registered")
    return health.key === "unconfigured"
      ? { kind: "words", words: "Not set up", tone: health.tone, at: null }
      : { kind: "words", words: health.label, tone: health.tone, at: null }
  // The runtime reports a deactivated device offline; that is not a fault.
  if (device.lifecycle === "active" && (device.presence === "offline" || device.offline_alert))
    return { kind: "words", words: "Offline", tone: "critical", at: device.offline_alert?.since ?? device.last_seen_at }
  if (known.state === "asking" && !known.of.has(device.uuid)) return { kind: "asking" }
  if (known.state === "unavailable") return { kind: "none" }
  const answer = known.of.get(device.uuid)
  const reading = answer?.reading
  if (!reading) return { kind: "words", words: "No readings yet", tone: "muted", at: null }
  const at = reading.observed_at ?? reading.received_at
  if (reading.source_bad || reading.quality === "invalid" || reading.value === null)
    return { kind: "words", words: "No valid reading", tone: "muted", at }
  return {
    kind: "value",
    label: reading.label,
    value:
      typeof reading.value === "boolean"
        ? reading.value ? "On" : "Off"
        : typeof reading.value === "number"
          ? formatNumber(reading.value, reading.precision ?? undefined)
          : reading.value,
    unit: reading.unit,
    severity: answer?.alert?.severity ?? null,
    stale: reading.quality === "stale" || reading.quality === "inactive",
    uncertain: reading.uncertain || reading.quality === "uncertain",
    at,
  }
}
