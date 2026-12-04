import * as React from "react"

import { cn } from "@iot-os/ui/lib/utils"

// Michroma has one weight; the scale's semibold would be drawn as a fake bold.
const sizes = { sm: "text-heading", md: "text-title", lg: "text-display" }

/**
 * The platform's own wordmark: its name in the logo's extended face, shaded from deep
 * blue to cyan. It stands where no billing account's brand is in effect, as on the
 * platform's sign-in page; an account's logo is a `BrandMark`. The name is real text,
 * so it is read out and never translated.
 */
export function Wordmark({
  name,
  size = "md",
  className,
  ...props
}: Omit<React.ComponentProps<"span">, "children"> & { name: string; size?: keyof typeof sizes }) {
  return (
    <span
      data-slot="wordmark"
      translate="no"
      className={cn(
        sizes[size],
        "inline-block w-fit font-normal tracking-[0.04em] whitespace-nowrap [font-family:var(--font-wordmark)]",
        "bg-linear-to-r from-(--wordmark-from) via-(--wordmark-mid) via-55% to-(--wordmark-to) bg-clip-text text-transparent",
        // Forced colours drop the gradient, and text clipped to it would vanish.
        "forced-colors:bg-none forced-colors:text-[CanvasText]",
        className,
      )}
      {...props}
    >
      {name}
    </span>
  )
}
