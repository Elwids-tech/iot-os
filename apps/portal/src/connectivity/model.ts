import type { ConnectionStyle, ConnectivityMute, ConnectivitySettings, MuteTargetType, OfflineSettings } from "@iot-os/api-client"
import { formatDuration } from "../devices/model"

/** Offline settings and mutes (spec 018, US5): what the forms hold, and what they say. */

export const connectionStyles: Record<ConnectionStyle, string> = {
  stays_connected: "Stays connected",
  connects_to_report: "Connects to report",
}

export type DurationUnit = "s" | "min" | "h" | "d"
const unitSeconds: Record<DurationUnit, number> = { s: 1, min: 60, h: 3600, d: 86400 }
export const unitLabels: Record<DurationUnit, string> = { s: "seconds", min: "minutes", h: "hours", d: "days" }

/** A length of time as somebody types it; not `own` follows the profile or the default. */
export type DurationDraft = { own: boolean; amount: string; unit: DurationUnit }

/** A form's values; an empty choice is inherited. */
export type OfflineDraft = {
  enabled: "" | "on" | "off"
  style: "" | ConnectionStyle
  after: DurationDraft
  grace: DurationDraft
  severity: "" | ConnectivitySettings["severity"]
}

/** In the largest unit that says it in whole numbers: 7200 is 2 h, 90 min stays 90 min. */
export function durationDraft(seconds: number | null, units: DurationUnit[]): DurationDraft {
  if (seconds === null) return { own: false, amount: "", unit: units[0] }
  const unit = [...units].reverse().find((candidate) => seconds > 0 && seconds % unitSeconds[candidate] === 0) ?? units[0]
  return { own: true, amount: String(seconds / unitSeconds[unit]), unit }
}

export const afterUnits: DurationUnit[] = ["min", "h", "d"]
export const graceUnits: DurationUnit[] = ["s", "min"]

export const draftOf = (settings: OfflineSettings): OfflineDraft => ({
  enabled: settings.enabled === null ? "" : settings.enabled ? "on" : "off",
  style: settings.style ?? "",
  after: durationDraft(settings.offline_after_seconds, afterUnits),
  grace: durationDraft(settings.grace_seconds, graceUnits),
  severity: settings.severity ?? "",
})

const secondsOf = (draft: DurationDraft) =>
  !draft.own ? null : draft.amount.trim() === "" ? NaN : Math.round(Number(draft.amount) * unitSeconds[draft.unit])

export const settingsOf = (draft: OfflineDraft): OfflineSettings => ({
  enabled: draft.enabled === "" ? null : draft.enabled === "on",
  style: draft.style || null,
  offline_after_seconds: secondsOf(draft.after),
  grace_seconds: secondsOf(draft.grace),
  severity: draft.severity || null,
})

/** What is wrong with a draft, by field, in the API's limits. */
export function draftErrors(draft: OfflineDraft): { after?: string; grace?: string } {
  const after = secondsOf(draft.after)
  const grace = secondsOf(draft.grace)
  return {
    ...(after !== null && !(after >= 60 && after <= 604800) && { after: "Enter 1 minute to 7 days." }),
    ...(grace !== null && !(grace >= 0 && grace <= 3600) && { grace: "Enter up to 1 hour." }),
  }
}

/** "On", "3 d", "Automatic": one setting's value in words. */
export const settingText = {
  enabled: (value: boolean) => (value ? "On" : "Off"),
  style: (value: ConnectionStyle) => connectionStyles[value],
  after: (value: number | null) => (value === null ? "Automatic" : formatDuration(value)),
  grace: (value: number) => formatDuration(value),
}

/** What a device inherits: its profile's settings over the defaults. */
export const inheritedSettings = (
  profile: OfflineSettings,
  defaults: Omit<ConnectivitySettings, "poll_interval_seconds">,
): Omit<ConnectivitySettings, "poll_interval_seconds"> => ({
  enabled: profile.enabled ?? defaults.enabled,
  style: profile.style ?? defaults.style,
  offline_after_seconds: profile.offline_after_seconds ?? defaults.offline_after_seconds,
  grace_seconds: profile.grace_seconds ?? defaults.grace_seconds,
  severity: profile.severity ?? defaults.severity,
})

/** What a mute of each thing keeps quiet. */
export const muteCovers: Record<MuteTargetType, string> = {
  device: "this device",
  gateway: "this gateway and every device behind it",
  place: "every device in this place and everything below it",
  profile: "every device of this profile",
}

/** How long a mute lasts, as the dialog offers it. */
export const muteLengths = [
  { value: "3600", label: "1 hour", seconds: 3600 },
  { value: "14400", label: "4 hours", seconds: 14400 },
  { value: "28800", label: "8 hours", seconds: 28800 },
  { value: "86400", label: "1 day", seconds: 86400 },
  { value: "604800", label: "7 days", seconds: 604800 },
]
/** The API's longest. */
export const longestMute = 30 * 86400_000

/** "today at 14:05", or with the day: when a mute ends. */
export function untilText(until: string, now = new Date()): string {
  const at = new Date(until)
  const time = at.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
  return at.toDateString() === now.toDateString()
    ? time
    : `${at.toLocaleDateString(undefined, { weekday: "short", day: "numeric", month: "short" })}, ${time}`
}

/** "Asha: Replacing the seals", "Asha" or "Replacing the seals". */
export const muteWhy = (mute: Pick<ConnectivityMute, "created_by" | "reason">) =>
  [mute.created_by && (mute.created_by.name ?? "A former member"), mute.reason].filter(Boolean).join(": ")
