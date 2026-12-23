import * as React from "react"
import { NavLink, type To } from "react-router-dom"

import { boxedTab, boxedTabs } from "@iot-os/ui/lib/boxed-tabs"
import { cn } from "@iot-os/ui/lib/utils"

/**
 * Tabs that are separate pages, such as Sites and Geofences under Locations.
 * They look like boxed tabs but are links, so each page keeps its own URL.
 */
export function PageTabs({
  label,
  items,
  className,
}: {
  label: string
  items: { to: To; label: string; end?: boolean }[]
  className?: string
}) {
  return (
    <nav aria-label={label} className={cn(boxedTabs, className)}>
      {items.map((item) => (
        <NavLink
          key={String(item.to)}
          to={item.to}
          end={item.end}
          className={boxedTab}
        >
          {item.label}
        </NavLink>
      ))}
    </nav>
  )
}
