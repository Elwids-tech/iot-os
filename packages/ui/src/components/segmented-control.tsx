import * as React from "react"
import { ToggleGroup as ToggleGroupPrimitive } from "radix-ui"

import { ToggleGroup, ToggleGroupItem } from "@iot-os/ui/components/toggle-group"
import { cn } from "@iot-os/ui/lib/utils"

/**
 * One choice out of a few, shown side by side: a time range, an option in a form, a filter in a
 * toolbar of its own. The selected segment carries the primary colour. Use `Tabs` when the choice
 * swaps the content of a page or panel, and a DataTable's `views` for the saved views of a list.
 *
 * With its track the control is as tall as an input, so it lines up in toolbars and forms.
 * Pressing the selected segment keeps it selected.
 */
function SegmentedControl({
  className,
  wrap = false,
  onValueChange,
  ...props
}: Omit<ToggleGroupPrimitive.ToggleGroupSingleProps, "type" | "onValueChange"> & {
  /** Let many options run onto more lines instead of widening the row. */
  wrap?: boolean
  onValueChange?: (value: string) => void
}) {
  return (
    <ToggleGroup
      type="single"
      size="sm"
      spacing={0}
      data-slot="segmented-control"
      onValueChange={(value: string) => {
        if (value) onValueChange?.(value)
      }}
      className={cn(
        "max-w-full gap-0 rounded-box bg-sunken p-0.5 shadow-[inset_0_0_0_1px_var(--border)]",
        // Wrapped lines sit apart on phones, so their targets do not cover each other.
        wrap && "flex-wrap max-md:gap-y-2",
        className,
      )}
      {...props}
    />
  )
}

function SegmentedControlItem({
  className,
  count,
  children,
  ...props
}: React.ComponentProps<typeof ToggleGroupItem> & {
  /** How many rows the choice holds, shown after the label. */
  count?: number
}) {
  return (
    <ToggleGroupItem
      data-slot="segmented-control-item"
      className={cn("gap-1.5 rounded-md! max-md:min-h-8 px-2.5 text-muted-foreground hover:bg-transparent", className)}
      {...props}
    >
      {children}
      {count !== undefined && (
        <span className="font-normal tabular-nums opacity-80">{count.toLocaleString()}</span>
      )}
    </ToggleGroupItem>
  )
}

export { SegmentedControl, SegmentedControlItem }
