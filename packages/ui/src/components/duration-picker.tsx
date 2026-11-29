import * as React from "react"

import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@iot-os/ui/components/select"
import { useNow } from "@iot-os/ui/hooks/use-now"
import { cn } from "@iot-os/ui/lib/utils"

export type DurationOption = {
  value: string
  /** "1 hour", "Until released". */
  label: string
  /** How long it lasts, when that is a fixed length; the picker then says when it ends. */
  seconds?: number
  /** Said after the label instead of an end time: "06:00 at the device". */
  note?: string
}

/** "14:05" today, "Tue 06:00" on another day, in the viewer's zone. */
export function durationEnd(seconds: number, now: number = Date.now()): string {
  const end = new Date(now + seconds * 1000)
  const time = end.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
  return end.toDateString() === new Date(now).toDateString()
    ? time
    : `${end.toLocaleDateString(undefined, { weekday: "short" })} ${time}`
}

/**
 * How long something lasts, out of a few named choices: an override, a mute, a hold. A
 * choice with a fixed length says when it ends ("4 hours · until 14:05"), and keeps
 * saying the right time while the page stays open. The choices and what they mean are
 * the caller's; the picker only shows them.
 */
function DurationPicker({
  id,
  value,
  onValueChange,
  options,
  disabled,
  now,
  size = "default",
  className,
  "aria-label": label,
}: {
  id?: string
  value: string
  onValueChange: (value: string) => void
  options: DurationOption[]
  disabled?: boolean
  /** A fixed clock for stories and tests; the shared 15 s clock otherwise. */
  now?: number
  size?: "sm" | "default"
  className?: string
  "aria-label"?: string
}) {
  const clock = useNow()
  const at = now ?? clock
  const hint = (option: DurationOption) =>
    option.seconds !== undefined ? `until ${durationEnd(option.seconds, at)}` : option.note
  return (
    <Select value={value} onValueChange={onValueChange} disabled={disabled}>
      <SelectTrigger id={id} size={size} aria-label={label} data-slot="duration-picker" className={cn("min-w-44", className)}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {options.map((option) => (
          <SelectItem key={option.value} value={option.value}>
            <span>{option.label}</span>
            {hint(option) && <span className="text-meta text-muted-foreground">{hint(option)}</span>}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

export { DurationPicker }
