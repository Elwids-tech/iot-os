import type { DeviceOverride, OverrideDuration } from "@iot-os/api-client"
import { durationEnd, type DurationOption } from "@iot-os/ui/components/duration-picker"
import { formatDateTime } from "@iot-os/ui/lib/format"

/** The durations an override is offered (spec 040 FR-019), in the order the picker lists them. */
export const overrideDurations: Array<DurationOption & { value: OverrideDuration }> = [
  { value: "one_hour", label: "1 hour", seconds: 3600 },
  { value: "four_hours", label: "4 hours", seconds: 4 * 3600 },
  { value: "next_morning", label: "Until the next morning", note: "06:00 at the device" },
  { value: "until_released", label: "Until released" },
]

export const durationLabel = (duration: OverrideDuration) =>
  overrideDurations.find((option) => option.value === duration)?.label ?? duration

/** Where an override stands, as a value of the kit's `override` status domain. */
export function overrideState(override: DeviceOverride) {
  if (override.released_at) return override.ended ?? "released"
  if (override.release_failed_at) return "not_released"
  if (override.releasing) return "releasing"
  return override.made === "building" ? "at_building" : "overridden"
}

/** Who took it out of automatic: a person, an automation and who approved it, or nobody the platform knows. */
export function overrideBy(override: DeviceOverride) {
  if (override.made === "building") return "At the building"
  const person = override.made_by?.name ?? "Former user"
  return override.automation ? `${override.automation.name}, approved by ${person}` : person
}

/** When it goes back by itself: "Until released", "Was due 1 Dec 2026, 10:10:00", or the time. */
export function overrideUntil(override: DeviceOverride) {
  if (override.made === "building") return "Until somebody puts it back"
  if (!override.release_at) return "Until released"
  return override.release_failed_at ? `Was due ${formatDateTime(override.release_at)}` : formatDateTime(override.release_at)
}

/** The same in a control's small line: "until 14:05", "until Tue 06:00", "was due 10:10". */
export function overrideEnds(override: DeviceOverride, now = Date.now()) {
  if (!override.release_at) return "until released"
  const away = Date.parse(override.release_at) - now
  // A weekday says which day only within the week.
  const when = Math.abs(away) < 6 * 86_400_000 ? durationEnd(away / 1000, now) : formatDateTime(override.release_at)
  return `${override.release_failed_at ? "was due" : "until"} ${when}`
}
