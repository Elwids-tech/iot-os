import * as React from "react"

import { ColorMark } from "@iot-os/ui/components/color-mark"
import { TREND_BOX, trendPaths, type StatFit, type StatUnitStyle, type TrendPoint } from "@iot-os/ui/lib/stat"
import { cn } from "@iot-os/ui/lib/utils"

export type StatLook = {
  align?: "left" | "center" | "right"
  /** `side` puts the value beside its name, for long names and narrow panels. */
  layout?: "stacked" | "side"
  unitStyle?: StatUnitStyle
}
export type StatStrip = { from: number; to: number; color: string }[]

/**
 * One reading of a Stat widget: its name, the value, a line about the time range, and a
 * trend (numbers) or a strip of states (on and off) along the bottom edge. `fit` comes from
 * `statFit`, once for the whole panel, so neighbouring values share one size.
 */
export function StatTile({
  name,
  device,
  mark,
  value,
  word = false,
  unit = "",
  valueColor,
  tint,
  muted = false,
  detail,
  trend,
  strip,
  fit,
  look = {},
  framed = true,
  children,
  className,
  style,
  ...props
}: Omit<React.ComponentProps<"div">, "children"> & {
  name: string
  device?: string | null
  /** The state in colour, with its words where there is room. */
  mark?: { color: string; label?: string } | null
  value: React.ReactNode
  /** The value is a word (Power on), drawn in the text face; numbers use the figure face. */
  word?: boolean
  unit?: string
  valueColor?: string
  /** Colours the whole tile, for screens read from across a room. */
  tint?: string
  /** A stale reading or none: the value goes quiet. */
  muted?: boolean
  detail?: React.ReactNode
  trend?: { points: TrendPoint[]; limit?: number | null; color: string } | null
  strip?: StatStrip | null
  fit: StatFit
  look?: StatLook
  /** One reading fills its card; several each get a tile. */
  framed?: boolean
  /** Shown under the text, such as an error with its retry. */
  children?: React.ReactNode
}) {
  const { align = "left", layout = "stacked", unitStyle = "small" } = look
  const side = layout === "side"
  const quiet = tint ? "text-foreground" : "text-muted-foreground"
  // Currency symbols go before the number, whatever the unit style.
  const before = /^\p{Sc}$/u.test(unit)
  const written = unit && unitStyle !== "name" && unitStyle !== "hidden"
  const unitSize = unitStyle === "full" ? "1em" : "max(0.75rem, 0.42em)"
  const unitMark = written ? (
    <span
      data-slot="stat-unit"
      className={cn(
        "font-sans tracking-normal",
        unitStyle === "full" ? "font-medium" : cn("font-normal", quiet),
        before ? "mr-[0.12em]" : "ml-[0.12em]",
        unitStyle === "raised" && "relative -top-[0.95em]",
      )}
      style={{ fontSize: unitSize }}
    >
      {unit}
    </span>
  ) : null
  const place = fit.trend?.place
  const graph: React.CSSProperties | undefined =
    fit.trend?.place === "below" ? { height: fit.trend.height } : fit.trend ? { left: fit.trend.left } : undefined
  const graphClass = cn(
    "block w-full shrink-0",
    // While the panel is fitted to its content, the trend asks for its smallest height.
    place === "below" ? "mt-auto in-data-fitting:h-8!" : "absolute inset-y-0 right-0 h-full w-auto",
  )
  return (
    <div
      data-slot="stat-tile"
      data-align={side ? undefined : align}
      data-layout={layout}
      className={cn(
        "relative flex min-w-0 flex-1 flex-col overflow-hidden",
        framed && "rounded-[calc(var(--widget-radius)*0.6)] border border-border/70 bg-sunken",
        className,
      )}
      style={
        tint
          ? {
              backgroundColor: `color-mix(in srgb, ${tint} 20%, var(--sunken))`,
              borderColor: `color-mix(in srgb, ${tint} 45%, transparent)`,
              ...(framed ? {} : { borderRadius: "calc(var(--widget-radius) * 0.6)" }),
              ...style,
            }
          : style
      }
      {...props}
    >
      <div
        className={cn(
          "relative min-w-0 pt-2 pb-1.5",
          framed || tint ? "px-2.5" : "px-0.5",
          side ? "grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2.5" : "flex flex-col gap-0.5",
          !side && align === "center" && "items-center text-center",
          !side && align === "right" && "items-end text-right",
        )}
      >
        <div className={cn("min-w-0", !side && "w-full")}>
          <div
            className={cn(
              "flex items-center gap-2 text-meta",
              quiet,
              side ? "" : align === "center" ? "justify-center" : align === "right" ? "justify-end" : "justify-between",
            )}
          >
            <span className="min-w-0 truncate" title={name}>
              {name}
              {unitStyle === "name" && unit ? ` (${unit})` : ""}
            </span>
            {mark && (
              <span className="inline-flex min-w-0 shrink-0 items-center gap-1.5">
                <ColorMark className="size-2" color={mark.color} />
                {mark.label}
              </span>
            )}
          </div>
          {device && <p className={cn("truncate text-meta", quiet)}>{device}</p>}
          {side && fit.detail && detail && <p className={cn("mt-0.5 truncate text-meta", quiet)}>{detail}</p>}
        </div>
        <p
          data-slot="widget-value"
          title={typeof value === "string" ? value : undefined}
          className={cn(
            "max-w-full truncate leading-[1.15] font-medium text-foreground tabular-nums",
            word ? "font-sans tracking-tight" : "font-mono tracking-normal",
            muted && "text-muted-foreground",
          )}
          style={{ fontSize: `${fit.size / 16}rem`, color: valueColor }}
        >
          {before && unitMark}
          {value}
          {!before && unitMark}
        </p>
        {!side && fit.detail && detail && <p className={cn("max-w-full truncate text-meta", quiet)}>{detail}</p>}
        {children}
      </div>
      {fit.trend && trend && <StatTrend {...trend} className={graphClass} style={graph} />}
      {fit.trend && !trend && strip && (
        <div
          aria-hidden
          data-slot="stat-strip"
          className={cn(
            "overflow-hidden bg-widget-track",
            place === "below" ? "relative mt-auto w-full shrink-0" : "absolute right-0 bottom-0",
          )}
          style={{ height: Math.min(20, fit.trend.place === "below" ? fit.trend.height : 20), ...(fit.trend.place === "beside" ? { left: fit.trend.left } : {}) }}
        >
          {strip.map((part) => (
            <span
              key={part.from}
              className="absolute inset-y-0 opacity-85"
              style={{ left: `${part.from * 100}%`, width: `${(part.to - part.from) * 100}%`, backgroundColor: part.color }}
            />
          ))}
        </div>
      )}
    </div>
  )
}

/** The trend of one reading, edge to edge; decorative, the value and the line under it say it in words. */
function StatTrend({
  points,
  limit,
  color,
  className,
  style,
}: {
  points: TrendPoint[]
  limit?: number | null
  color: string
  className?: string
  style?: React.CSSProperties
}) {
  const gradient = React.useId()
  const paths = React.useMemo(() => trendPaths(points, limit), [points, limit])
  if (!paths) return null
  return (
    <svg
      aria-hidden
      data-slot="stat-trend"
      viewBox={`0 0 ${TREND_BOX.width} ${TREND_BOX.height}`}
      preserveAspectRatio="none"
      className={className}
      style={{ color, ...style }}
    >
      <defs>
        <linearGradient id={gradient} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="currentColor" stopOpacity="var(--widget-area)" />
          <stop offset="1" stopColor="currentColor" stopOpacity="0" />
        </linearGradient>
      </defs>
      <path d={paths.area} fill={`url(#${gradient})`} />
      {paths.limit && (
        <path
          data-slot="stat-limit"
          d={paths.limit}
          fill="none"
          stroke="var(--widget-limit)"
          strokeWidth="1"
          strokeDasharray="5 4"
          vectorEffect="non-scaling-stroke"
        />
      )}
      <path d={paths.line} fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
    </svg>
  )
}
