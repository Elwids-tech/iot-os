import { ToggleGroup as ToggleGroupPrimitive } from "radix-ui"

import { boxedTab, boxedTabs } from "@iot-os/ui/lib/boxed-tabs"
import { cn } from "@iot-os/ui/lib/utils"

export type ViewTab = {
  value: string
  label: string
  /** How many rows the view holds. */
  count?: number
  /** Colours the count when rows in this view need attention; a count of zero stays quiet. */
  tone?: "warning" | "critical"
}

/**
 * The saved views of one list, boxed above its card: All, Online, Offline. They change
 * which rows show, not the page's content, so they are one choice out of a few (radio
 * buttons) rather than tabs. DataTable draws them from its `views`.
 */
export function ViewTabs({
  label,
  value,
  options,
  onChange,
  className,
}: {
  /** Accessible name of the choice, e.g. "Status". */
  label: string
  value: string
  options: ViewTab[]
  onChange: (value: string) => void
  className?: string
}) {
  return (
    <ToggleGroupPrimitive.Root
      type="single"
      data-slot="view-tabs"
      aria-label={label}
      value={value}
      // Pressing the open view keeps it open.
      onValueChange={(next) => next && onChange(next)}
      className={cn(boxedTabs, className)}
    >
      {options.map((option) => (
        <ToggleGroupPrimitive.Item key={option.value} value={option.value} data-slot="view-tab" className={boxedTab}>
          {option.label}
          {option.count !== undefined && (
            <span
              className={cn(
                "rounded-sm bg-foreground/10 px-1.5 text-micro leading-4.5 font-semibold text-foreground tabular-nums",
                option.count > 0 && option.tone === "warning" && "bg-warning/15 text-warning",
                option.count > 0 && option.tone === "critical" && "bg-destructive/15 text-destructive",
              )}
            >
              {option.count.toLocaleString()}
            </span>
          )}
        </ToggleGroupPrimitive.Item>
      ))}
    </ToggleGroupPrimitive.Root>
  )
}
