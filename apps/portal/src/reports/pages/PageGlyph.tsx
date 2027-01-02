import type { ReactNode } from "react"
import type { ReportComponent } from "@iot-os/api-client"
import { cn } from "@iot-os/ui/lib/utils"

const INK = "fill-muted-foreground/35"
const MARK = "fill-series-1"

const line = (x: number, y: number, width: number, className = INK, height = 2) => <rect key={`${x} ${y}`} x={x} y={y} width={width} height={height} rx={height / 2} className={className} />

/** What stands under the message of a page, on a sheet of 64 by 36. */
const DRAWN: Record<ReportComponent["component"], ReactNode> = {
  figures: [0, 1].flatMap((row) =>
    [0, 1].map((column) => (
      <g key={`${row} ${column}`} transform={`translate(${6 + column * 27} ${12 + row * 10})`}>
        <rect width="25" height="8.5" rx="1.2" className="fill-muted-foreground/15" />
        {line(2, 2, 9 + ((row + column) % 2) * 4, row + column === 0 ? MARK : "fill-muted-foreground/70", 2.6)}
        {line(2, 5.8, 15, INK, 1.2)}
      </g>
    )),
  ),
  comparison: [34, 26, 19, 11].map((width, i) => (
    <g key={i}>
      {line(6, 12.5 + i * 5, 9)}
      <rect x="18" y={11.8 + i * 5} width={width} height="3.2" rx="0.8" className={i === 0 ? MARK : "fill-series-1/60"} />
    </g>
  )),
  trend: [7, 9, 8, 11, 10, 13, 16, 15, 18, 17].map((height, i) => <rect key={i} x={6 + i * 5.3} y={31 - height} width="3.6" height={height} rx="0.6" className={i < 6 ? "fill-series-1/50" : MARK} />),
  times: [
    [0, 14, 20, 9, 34, 18],
    [4, 22, 30, 16],
    [0, 8, 12, 25, 42, 10],
  ].map((spans, row) => (
    <g key={row} transform={`translate(6 ${12 + row * 6.5})`}>
      <rect width="52" height="4" rx="0.8" className="fill-muted-foreground/15" />
      {spans.flatMap((start, i) => (i % 2 === 0 ? [<rect key={i} x={start} width={spans[i + 1]} height="4" rx="0.4" className={MARK} />] : []))}
    </g>
  )),
  alerts: [0, 1, 2, 3].map((i) => (
    <g key={i}>
      <rect x="6" y={12 + i * 5} width="3" height="3" rx="0.6" className={i < 2 ? "fill-destructive" : "fill-warning"} />
      {line(12, 12.5 + i * 5, [30, 24, 34, 20][i])}
      {line(50, 12.5 + i * 5, 8)}
    </g>
  )),
  text: [50, 46, 52, 30].map((width, i) => line(6, 12.5 + i * 4.6, width)),
  actions: [0, 1, 2].map((i) => (
    <g key={i}>
      <rect x="6.4" y={12.4 + i * 6} width="3.4" height="3.4" rx="0.8" className={cn("stroke-series-1", i === 0 ? "fill-series-1" : "fill-none")} strokeWidth="0.8" />
      {line(13, 13.1 + i * 6, [28, 22, 32][i])}
      {line(49, 13.1 + i * 6, 9)}
    </g>
  )),
  about: [0, 1, 2, 3].map((i) => (
    <g key={i}>
      {line(6, 12.5 + i * 5, [16, 12, 18, 14][i])}
      {line(28, 12.5 + i * 5, 24, "fill-muted-foreground/15")}
      {line(28, 12.5 + i * 5, [24, 24, 20, 24][i], "fill-success/70")}
    </g>
  )),
}

/** A small drawing of a page of one component, where the page itself is not there yet: what a report will have, and what can be added. */
export const PageGlyph = ({ component, className }: { component: ReportComponent["component"]; className?: string }) => (
  <svg aria-hidden viewBox="0 0 64 36" data-slot="page-glyph" className={cn("block rounded-xs bg-card ring-1 ring-border", className)}>
    {line(6, 5, 26, "fill-foreground/70", 2.6)}
    {DRAWN[component]}
  </svg>
)
