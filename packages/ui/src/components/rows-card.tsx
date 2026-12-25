import * as React from "react"

import { ColorMark } from "@iot-os/ui/components/color-mark"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark, type StatusTone } from "@iot-os/ui/components/status-mark"
import { WidgetFooter } from "@iot-os/ui/components/widget-card"
import { COLUMN_GAP, NAME_COLUMN, rowsFit, ROWS_TEXT, type CardBox } from "@iot-os/ui/lib/rows-card"
import { cn } from "@iot-os/ui/lib/utils"

/** A figure as it is written. No value is a dash, never a 0. */
export type CardFigure = { value: string | null; unit?: string }

export type CardCell = CardFigure & {
  /** Stands over the value when the columns have no names. */
  name?: string
  /** A second line of the name, such as the device. */
  detail?: string
  /** A bar under the value: the value against the largest of its row, 0 to 1. */
  share?: number
  /** The last value of a reading that no longer reports. */
  old?: boolean
  /** The value's own colour, and a coloured mark before it. */
  color?: string
  mark?: string
  /** A word under the value, such as the name of its range. */
  note?: string
  /** The value is a word, not a number. */
  word?: boolean
  loading?: boolean
}
export type CardRow = { label?: string; cells: CardCell[] }
export type CardColumn = { name: string; /** What the finding is about. */ marked?: boolean }

/** What the readings say, in words. `short` is the same where there is little room. */
export type CardFinding = { head: string; sub?: string; short?: string; warning?: boolean }

export type RowsCardProps = Omit<React.ComponentProps<"div">, "children"> & {
  rows: CardRow[]
  /** Names over the columns, which line the rows up. Without them each value has its own name. */
  columns?: CardColumn[]
  /** The figure the card is about, over the rows. */
  headline?: CardFigure & { label: string }
  finding?: CardFinding | null
  /** When the readings are old: "Last readings, 11 Dec, 09:00". */
  age?: string | null
  /** Lines under the rows. */
  figures?: (CardFigure & { label: string })[]
  state?: { tone: StatusTone; label: string }
  /** Small print beside the state. */
  total?: string | null
  /** A last line of its own instead of the state. */
  footer?: React.ReactNode
  /** The room the card has. Without it the card takes its full layout. */
  box?: CardBox | null
}

/**
 * Readings in rows: with names over the columns or over each value, a name at the start of a
 * row, and a bar under each value of a row if it has them. A headline, a sentence about the
 * readings, lines under them and a last line make it a card for one device. It draws what it
 * is given and knows no kind of device; the panel decides what the readings mean.
 */
export function RowsCard({ rows, columns, headline, finding, age, figures = [], state, total, footer, box = null, className, ...props }: RowsCardProps) {
  const lead = rows[0]?.cells ?? []
  const longest = lead.reduce((most, cell) => ((cell.value ?? "").length > most.length ? cell.value! : most), "")
  const fit = rowsFit(box, longest, lead[0]?.unit, columns?.length)
  // Only a card with a headline has something to keep when there is no room for the rest.
  const small = fit.layout === "small" && Boolean(headline)
  const text = ROWS_TEXT[small ? "small" : "full"]
  return (
    <div
      data-slot="rows-card"
      data-layout={small ? "small" : "full"}
      className={cn("flex min-h-full flex-col", small || fit.tightest ? "gap-1" : fit.tight ? "gap-1.5" : "gap-2.5", className)}
      {...props}
    >
      {headline && (
        <div>
          <p className="text-meta text-muted-foreground">{headline.label}</p>
          <Figure {...headline} size={text.headline} className="block leading-[1.15]" />
        </div>
      )}
      <div
        className={cn(
          "flex flex-col",
          fit.tightest ? "gap-1" : small || fit.tight ? "gap-1.5" : "gap-2",
          headline && !small && "border-t border-border/70",
          headline && !small && (fit.tightest ? "pt-1" : fit.tight ? "pt-1.5" : "pt-2"),
        )}
      >
        {age && <p className="text-meta font-semibold text-warning">{age}</p>}
        {columns ? (
          <Columns columns={columns} rows={small ? rows.slice(0, 1) : rows} names={fit.names && !small && rows.some((row) => row.label)} sizes={[fit.lead, text.row]} thin={small} tight={fit.tight} warning={finding?.warning} />
        ) : (
          <Lists rows={rows} />
        )}
        {finding &&
          (small
            ? finding.warning && <SmallFinding {...finding} />
            : <Finding {...finding} head={fit.names ? finding.head : (finding.short ?? finding.head)} tight={fit.tight} />)}
      </div>
      {!small && figures.length > 0 && (
        <dl className={cn("flex flex-col border-t border-border/70", fit.tightest ? "pt-1" : fit.tight ? "pt-1.5" : "pt-2")}>
          {figures.map((figure) => (
            <div key={figure.label} className="flex items-baseline justify-between gap-2.5">
              <dt className="min-w-0 truncate text-meta text-muted-foreground" title={figure.label}>{figure.label}</dt>
              <dd className="shrink-0"><Figure {...figure} size={text.figure} /></dd>
            </div>
          ))}
        </dl>
      )}
      {!small && (footer ?? (state && (
        <WidgetFooter>
          <StatusMark tone={state.tone}>{state.label}</StatusMark>
          {total && <span>{total}</span>}
        </WidgetFooter>
      )))}
      {/* The small card has no last line, so what is not normal takes the place of the finding. */}
      {small && !age && state && state.tone !== "good" && !finding?.warning && <StatusMark tone={state.tone} className="text-meta">{state.label}</StatusMark>}
    </div>
  )
}

/** Rows lined up under the names of their columns. */
function Columns({ columns, rows, names, sizes, thin, tight, warning }: { columns: CardColumn[]; rows: CardRow[]; names: boolean; sizes: [number, number]; thin: boolean; tight: boolean; warning?: boolean }) {
  const named = columns.some((column) => column.name)
  return (
    // Without row names every column still has its gap before it, so the first one's stands outside.
    <table
      className="table-fixed border-collapse"
      style={names ? { width: "100%" } : { width: `calc(100% + ${COLUMN_GAP}px)`, marginLeft: -COLUMN_GAP }}
    >
      <caption className="sr-only">Readings</caption>
      <colgroup>
        {names && <col style={{ width: NAME_COLUMN }} />}
        {columns.map((column) => <col key={column.name} />)}
      </colgroup>
      {named && (
        <thead>
          <tr>
            {names && <td />}
            {columns.map((column) => (
              <th
                key={column.name}
                scope="col"
                className={cn("truncate pb-0 text-left text-meta", column.marked ? "font-semibold text-foreground" : "font-normal text-muted-foreground")}
                style={{ paddingLeft: COLUMN_GAP }}
                title={column.name}
              >
                {column.name}
              </th>
            ))}
          </tr>
        </thead>
      )}
      <tbody>
        {rows.map((row, index) => (
          <tr key={index}>
            {names && <th scope="row" className="truncate p-0 text-left align-baseline text-meta font-normal text-muted-foreground" title={row.label}>{row.label}</th>}
            {row.cells.map((cell, at) => (
              <td key={at} className={cn("p-0 align-baseline", index > 0 && (tight ? "pt-0.5" : "pt-1"))} style={{ paddingLeft: COLUMN_GAP }}>
                {!names && row.label && <span className="sr-only">{row.label} </span>}
                <Figure {...cell} size={sizes[index ? 1 : 0]} className="block truncate leading-[1.2]" />
                {cell.share !== undefined && <Bar share={cell.share} old={cell.old} thin={thin} color={warning && columns[at]?.marked ? "var(--warning)" : undefined} />}
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  )
}

/** Rows whose values have names of their own, in equal columns that wrap where there is no room. */
function Lists({ rows }: { rows: CardRow[] }) {
  const named = rows.some((row) => row.label)
  return (
    <div className="@container flex flex-col divide-y divide-border/70">
      {rows.map((row, index) => (
        <div key={index} className={cn("flex flex-col gap-x-2.5 py-2 first:pt-0", named && "@[16rem]:flex-row")}>
          {named && <p className="shrink-0 text-meta font-medium @[16rem]:w-20 @[16rem]:pt-px">{row.label}</p>}
          <ul
            aria-label={row.label || `Row ${index + 1}`}
            className="grid min-w-0 flex-1 gap-x-2.5 gap-y-2"
            style={{ gridTemplateColumns: `repeat(auto-fit, minmax(max(4.5rem, calc((100% - ${row.cells.length - 1} * 0.625rem) / ${row.cells.length})), 1fr))` }}
          >
            {row.cells.map((cell, at) => (
              <li key={at} className="min-w-0">
                {cell.name && <p className="truncate text-meta text-muted-foreground" title={cell.name}>{cell.name}</p>}
                {cell.detail && <p className="truncate text-meta text-muted-foreground" title={cell.detail}>{cell.detail}</p>}
                {cell.loading ? <Skeleton className="h-6 w-16" /> : <Figure {...cell} size={ROWS_TEXT.full.plain} className="block truncate leading-[1.35]" />}
                {cell.share !== undefined && !cell.loading && <Bar share={cell.share} old={cell.old} color={cell.color} />}
                {cell.note && <p className="truncate text-meta">{cell.note}</p>}
              </li>
            ))}
          </ul>
        </div>
      ))}
    </div>
  )
}

function Bar({ share, old, thin, color }: { share: number; old?: boolean; thin?: boolean; color?: string }) {
  return (
    <span aria-hidden data-slot="rows-bar" className={cn("mt-0.5 block overflow-hidden rounded-xs bg-widget-track", thin ? "h-1" : "h-[5px]")}>
      <span
        className={cn("block h-full rounded-xs", old ? "bg-muted-foreground/50" : "bg-(--widget-series-1)")}
        style={{ width: `${(Math.max(0, Math.min(1, share)) * 100).toFixed(1)}%`, ...(color && !old ? { background: color } : {}) }}
      />
    </span>
  )
}

function Figure({ value, unit, size, old, word, color, mark, className }: Pick<CardCell, "value" | "unit" | "old" | "word" | "color" | "mark"> & { size: number; className?: string }) {
  return (
    <span
      data-slot="widget-value"
      className={cn("font-medium tabular-nums", word && value !== null ? "font-sans" : "font-mono tracking-normal", old ? "text-muted-foreground" : "text-foreground", className)}
      style={{ fontSize: `${size}rem`, ...(color && !old ? { color } : {}) }}
    >
      {mark && <ColorMark className="mr-1.5 size-2 align-middle" color={mark} />}
      {value ?? <><span aria-hidden>–</span><span className="sr-only">No value</span></>}
      {value !== null && unit && <span className="ml-1 font-sans text-meta font-normal text-muted-foreground">{unit}</span>}
    </span>
  )
}

function Finding({ head, sub, warning, tight }: CardFinding & { tight: boolean }) {
  if (!warning) return <p className="text-meta text-muted-foreground">{head}</p>
  return (
    <div data-slot="rows-finding" className={cn("flex items-start gap-2 rounded-[calc(var(--widget-radius)*0.6)] border border-warning bg-sunken px-2", tight ? "py-0.5" : "py-1")}>
      <ColorMark className="mt-1 bg-warning" />
      <div className="min-w-0">
        <p className="text-meta font-semibold">{head}</p>
        {sub && <p className="text-meta text-muted-foreground">{sub}</p>}
      </div>
    </div>
  )
}

function SmallFinding({ head, short }: CardFinding) {
  return (
    <p data-slot="rows-finding" className="flex items-center gap-1.5 text-meta font-semibold">
      <ColorMark className="bg-warning" />
      <span className="truncate">{short ?? head}</span>
    </p>
  )
}
