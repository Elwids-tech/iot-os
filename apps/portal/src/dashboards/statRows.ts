import type { DashboardSource, StatRow, StatusWidgetConfig } from "@iot-os/api-client"

/** Rows a Stat panel can have, and readings a row holds; the API accepts the same. */
export const MAX_STAT_ROWS = 8
export const MAX_IN_ROW = 8

type Row = StatRow & { sources: DashboardSource[] }

/** The readings in their rows, in order, each row with what the panel says of it. One without a row stands beside the one before it, as the API reads it. */
export function statRows({ sources, rows: said = [] }: Pick<StatusWidgetConfig, "sources" | "rows">): Row[] {
  const rows = new Map<number, DashboardSource[]>()
  let row = 1
  for (const source of sources) {
    row = source.row ?? row
    rows.set(row, [...(rows.get(row) ?? []), source])
  }
  return [...rows].sort(([a], [b]) => a - b).map(([number, list]) => ({ ...said[number - 1], sources: list }))
}

/** The config with these rows, numbered from 1. A row that says nothing is not stored at the end, and before it as `bar: false`. */
function arranged(config: StatusWidgetConfig, given: Row[]): StatusWidgetConfig {
  const { rows: _rows, ...rest } = config
  const rows = given.filter((row) => row.sources.length)
  const said = rows.map(({ label, bar }): StatRow => (label ? { label, ...(bar ? { bar } : {}) } : { bar: bar === true }))
  while (said.length && !said.at(-1)!.label && !said.at(-1)!.bar) said.pop()
  return {
    ...rest,
    ...(said.length ? { rows: said } : {}),
    sources: rows.flatMap((row, index) => row.sources.map((source) => ({ ...source, row: index + 1 }))),
  }
}

/** Changes what a row says, by its place among the rows. */
export const sayOfRow = (config: StatusWidgetConfig, at: number, patch: StatRow) =>
  arranged(config, statRows(config).map((row, index) => (index === at ? { ...row, ...patch } : row)))

/** Puts a reading at the start of a row of its own, with those after it, or joins that row to the one above. */
export function breakRow(config: StatusWidgetConfig, index: number): StatusWidgetConfig {
  const rows = statRows(config)
  let first = 0
  for (const [at, row] of rows.entries()) {
    const inside = index - first
    if (inside < row.sources.length) {
      if (inside > 0) rows.splice(at, 1, { ...row, sources: row.sources.slice(0, inside) }, { sources: row.sources.slice(inside) })
      else if (at > 0) rows.splice(at - 1, 2, { ...rows[at - 1], sources: [...rows[at - 1].sources, ...row.sources] })
      break
    }
    first += row.sources.length
  }
  return arranged(config, rows)
}

/** Whether this reading, by its place in the list, starts its row. */
export const startsRow = (sources: DashboardSource[], index: number) => index === 0 || (sources[index].row ?? 0) !== (sources[index - 1].row ?? 0)

/** Moves a reading one place: past its neighbour, whose place and row it takes. */
export function moveInRows(sources: DashboardSource[], index: number, direction: number): DashboardSource[] {
  const next = [...sources]
  const other = index + direction
  next[index] = { ...sources[other], row: sources[index].row }
  next[other] = { ...sources[index], row: sources[other].row }
  return next
}
export function removeFromRows(config: StatusWidgetConfig, index: number): StatusWidgetConfig {
  const gone = config.sources[index]
  return arranged(config, statRows(config).map((row) => ({ ...row, sources: row.sources.filter((source) => source !== gone) })))
}

/** The config with another layout. Rows start with up to four readings each; tiles forget the rows. */
export function withLayout(config: StatusWidgetConfig, layout: "cells" | "rows"): StatusWidgetConfig {
  const { layout: _layout, preset: _preset, rows: _rows, compare_limit: _limit, ...rest } = config
  if (layout === "cells") return { ...rest, sources: rest.sources.map(({ row: _row, ...source }) => source) }
  const each = Math.min(MAX_IN_ROW, Math.max(4, Math.ceil(rest.sources.length / MAX_STAT_ROWS)))
  return { ...rest, layout, sources: rest.sources.map((source, index) => ({ ...source, row: source.row ?? Math.floor(index / each) + 1 })) }
}

export function rowsError(config: StatusWidgetConfig): string | null {
  if (config.layout !== "rows") return null
  const rows = statRows(config)
  if (rows.length > MAX_STAT_ROWS) return `A panel holds up to ${MAX_STAT_ROWS} rows.`
  return rows.some((row) => row.sources.length > MAX_IN_ROW) ? `A row holds up to ${MAX_IN_ROW} readings. Start a new row.` : null
}
