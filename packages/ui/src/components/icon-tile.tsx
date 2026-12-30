import * as React from "react"

import { cn } from "@iot-os/ui/lib/utils"

/**
 * An icon on a soft tile of its own colour, which marks a record a person gave an icon and a
 * colour, such as a place in the hierarchy. Without a colour it is quiet. It always sits
 * next to the record's name, never alone.
 */
export function IconTile({
  color,
  size = "default",
  className,
  style,
  ...props
}: Omit<React.ComponentProps<"span">, "color"> & {
  /** `#rrggbb`, as saved. The icon is mixed towards the text colour, so it reads on light and dark. */
  color?: string | null
  size?: "default" | "lg"
}) {
  return (
    <span
      aria-hidden="true"
      data-slot="icon-tile"
      className={cn(
        "inline-flex shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground",
        size === "lg" ? "size-7 [&_svg]:size-4.5" : "size-6 [&_svg]:size-4",
        className,
      )}
      style={
        color
          ? {
              backgroundColor: `color-mix(in oklab, ${color} 16%, transparent)`,
              color: `color-mix(in oklab, ${color} 75%, var(--foreground))`,
              ...style,
            }
          : style
      }
      {...props}
    />
  )
}
