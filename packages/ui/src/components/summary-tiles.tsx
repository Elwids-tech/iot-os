import * as React from "react"
import { Link, type To } from "react-router-dom"

import { cn } from "@iot-os/ui/lib/utils"

export type SummaryTile = {
  label: string
  /** What the figure counts, in a few words. Phones leave it out. */
  hint: string
  /** Undefined while it loads. */
  value: number | undefined
  /** Colours the figure while it is above zero. */
  tone?: "warning" | "critical"
  /** The list this figure counts. */
  to: To
  /** The list shows exactly these rows now. */
  current?: boolean
}

const tones = { warning: "text-warning", critical: "text-destructive" }

/**
 * The few figures over a list that say what needs attention; each opens the rows it counts.
 * They are links, so a figure can open in a new tab. For the views of one list, use tabs.
 */
export function SummaryTiles({ label, tiles, className }: { label: string; tiles: SummaryTile[]; className?: string }) {
  return (
    <nav
      aria-label={label}
      data-slot="summary-tiles"
      className={cn(// Phones start another line when the labels do not fit beside each other.
        "grid auto-cols-fr grid-flow-col gap-(--panel-gap) max-md:flex max-md:flex-wrap", className)}
    >
      {tiles.map((tile) => (
        <Link
          key={tile.label}
          to={tile.to}
          aria-current={tile.current ? "true" : undefined}
          aria-label={`${tile.label}: ${tile.value === undefined ? "loading" : tile.value.toLocaleString()}`}
          className={cn(
            "flex items-center gap-3 rounded-panel bg-card px-3 py-2 text-card-foreground shadow-panel outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring",
            "max-md:flex-1 max-md:basis-20 max-md:flex-col-reverse max-md:items-start max-md:justify-end max-md:gap-0.5 md:min-w-0",
            tile.current && "ring-1 ring-primary ring-inset",
          )}
        >
          <span className="flex min-w-0 flex-1 flex-col max-md:flex-none">
            <span className="text-body font-medium max-md:text-meta">{tile.label}</span>
            <span className="truncate text-meta text-muted-foreground max-md:hidden">{tile.hint}</span>
          </span>
          <span className={cn("text-title tabular-nums", tile.value ? tile.tone && tones[tile.tone] : "text-muted-foreground")}>
            {tile.value === undefined ? "—" : tile.value.toLocaleString()}
          </span>
        </Link>
      ))}
    </nav>
  )
}
