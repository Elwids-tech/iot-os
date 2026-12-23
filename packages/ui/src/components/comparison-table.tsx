import * as React from "react"

import { ColorMark } from "@iot-os/ui/components/color-mark"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@iot-os/ui/components/table"
import { cn } from "@iot-os/ui/lib/utils"

/** One side of a comparison: a device, a reading or a period. The first one is the baseline. */
export type ComparisonColumn = {
  key: string
  name: string
  /** A second line, such as the reading or the dates. */
  detail?: string
  /** Its colour in the chart beside the table. */
  color?: string
}

export type ComparisonRow = {
  key: string
  label: string
  /** One for each column, written with its unit; null where there is none. */
  values: (string | null)[]
  /** With two columns: the second minus the first, such as `+2.1 kW`. */
  difference?: string | null
  /** The same as a share of the first, such as `+34%`. */
  share?: string | null
}

const None = () => (
  <>
    <span aria-hidden>—</span>
    <span className="sr-only">None</span>
  </>
)

/**
 * Finished figures side by side: a row for each figure, a column for each thing compared
 * and, with two of them, one for the difference. It calculates nothing. The figure's name
 * stays in view while a wide table scrolls sideways.
 */
export function ComparisonTable({
  caption,
  columns,
  rows,
  className,
  ...props
}: Omit<React.ComponentProps<"table">, "children"> & {
  /** What is compared, for screen readers. */
  caption: string
  columns: ComparisonColumn[]
  rows: ComparisonRow[]
}) {
  const differs = columns.length === 2 && rows.some((row) => row.difference)
  const named = "sticky left-0 bg-card pl-3 text-left font-normal whitespace-normal text-muted-foreground"
  return (
    <Table data-slot="comparison-table" className={cn("text-meta", className)} {...props}>
      <caption className="sr-only">{caption}</caption>
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          <TableHead scope="col" className={cn(named, "min-w-20")}>
            <span className="sr-only">Figure</span>
          </TableHead>
          {columns.map((column) => (
            <TableHead key={column.key} scope="col" className="h-auto min-w-16 py-1.5 text-right align-bottom whitespace-normal">
              <span className="inline-flex items-baseline justify-end gap-1.5">
                {column.color && <ColorMark color={column.color} />}
                <span className="line-clamp-2 [overflow-wrap:anywhere]">{column.name}</span>
              </span>
              {column.detail && <span className="block font-normal text-muted-foreground">{column.detail}</span>}
            </TableHead>
          ))}
          {differs && (
            <TableHead scope="col" className="h-auto py-1.5 pr-3 text-right align-bottom">
              Difference
            </TableHead>
          )}
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row) => (
          <TableRow key={row.key} className="hover:bg-transparent">
            <th scope="row" className={cn(named, "py-1.5 pr-2 align-middle")}>
              {row.label}
            </th>
            {columns.map((column, index) => (
              <TableCell key={column.key} className="text-right font-mono tabular-nums last:pr-3">
                {row.values[index] ?? <None />}
              </TableCell>
            ))}
            {differs && (
              <TableCell className="pr-3 text-right font-mono tabular-nums">
                {row.difference ?? <None />}
                {row.share && <span className="block text-muted-foreground">{row.share}</span>}
              </TableCell>
            )}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
