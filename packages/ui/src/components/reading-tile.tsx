import * as React from "react"

import { TREND_BOX, trendPaths, type TrendPoint } from "@iot-os/ui/lib/stat"
import { cn } from "@iot-os/ui/lib/utils"

/**
 * One reading of a device on a phone (spec 056): its name, its newest value and, for a number,
 * its trend. The whole tile is a button that opens the reading. `note` says what would make
 * the value mislead: its age when it is old, or its quality when that is not good.
 */
export function ReadingTile({
  name,
  value,
  unit,
  word = false,
  quiet = false,
  color,
  note,
  points,
  className,
  ...props
}: Omit<React.ComponentProps<"button">, "children" | "value"> & {
  name: string
  value: React.ReactNode
  unit?: string | null
  /** The value is a word ("On"), in the text face; numbers use the figure face. */
  word?: boolean
  /** There is no value, or it is an old one. */
  quiet?: boolean
  /** The color of the range the value is in, when that range is not the normal one. */
  color?: string
  note?: React.ReactNode
  /** Undefined for a reading without a trend, empty while nothing is stored. */
  points?: TrendPoint[]
}) {
  const paths = React.useMemo(() => points && trendPaths(points), [points])
  return (
    <button
      type="button"
      data-slot="reading-tile"
      className={cn(
        "flex h-full min-h-18 w-full min-w-0 flex-col gap-0.5 rounded-panel bg-card px-3 py-2.5 text-left shadow-panel outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring",
        className,
      )}
      {...props}
    >
      <span className="line-clamp-2 text-meta break-words text-muted-foreground">{name}</span>
      <span className="max-w-full break-words">
        <span
          className={cn("text-title leading-tight tabular-nums", word ? "font-medium" : "font-mono font-medium", quiet && "text-muted-foreground")}
          style={{ color: quiet ? undefined : color }}
        >
          {value}
        </span>
        {unit && <span className="text-meta text-muted-foreground"> {unit}</span>}
      </span>
      {note && <span className="text-meta text-muted-foreground">{note}</span>}
      {points && (
        // Keeps its height without a line, so nothing moves when the trend arrives.
        <svg
          aria-hidden="true"
          viewBox={`0 0 ${TREND_BOX.width} ${TREND_BOX.height}`}
          preserveAspectRatio="none"
          className="mt-auto h-7 w-full shrink-0 pt-1 text-series-1"
        >
          {paths && <path d={paths.line} fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />}
        </svg>
      )}
    </button>
  )
}
