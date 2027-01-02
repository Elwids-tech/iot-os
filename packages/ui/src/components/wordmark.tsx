import * as React from "react"

import { cn } from "@iot-os/ui/lib/utils"

import elwidsWordmark from "../assets/elwids-wordmark.webp"

// Michroma has one weight; the scale's semibold would be drawn as a fake bold.
const sizes = { sm: "text-heading", md: "text-title", lg: "text-display" }
const logoHeights = { sm: "h-5", md: "h-7", lg: "h-10" }

/** Deployments named Elwids draw the company's own logo, the one on its website. */
const hasLogo = (name: string) => name.trim().toLowerCase() === "elwids"

/**
 * The platform's own wordmark: its name in the logo's extended face, shaded from deep
 * blue to cyan, or the company's logo image where the name is Elwids. It stands where no billing account's brand is in effect, as on the
 * platform's sign-in page; an account's logo is a `BrandMark`. The name is real text,
 * so it is read out and never translated.
 */
export function Wordmark({
  name,
  size = "md",
  className,
  ...props
}: Omit<React.ComponentProps<"span">, "children"> & { name: string; size?: keyof typeof sizes }) {
  if (hasLogo(name)) {
    return (
      <span data-slot="wordmark" data-kind="logo" className={cn("inline-flex w-fit", className)} {...props}>
        <img src={elwidsWordmark} alt={name} className={cn(logoHeights[size], "w-auto object-contain")} />
      </span>
    )
  }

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
