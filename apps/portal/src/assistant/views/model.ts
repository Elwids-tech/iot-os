import type {
  AssistantComparisonDefinition,
  AssistantView,
  AssistantViewPeriod,
  ComparisonFigure,
  ComparisonQuery,
  DashboardRange,
  DashboardView,
  MeasurementComparison,
} from "@iot-os/api-client"
import type { ComparisonColumn, ComparisonRow } from "@iot-os/ui/components/comparison-table"
import { formatNumber } from "@iot-os/ui/lib/format"
import { PRESET_LABELS } from "../../dashboards/model"
import { periodLabel } from "../pageContext"

type PanelView = Extract<AssistantView, { kind: "panel" }>
type ComparisonView = Extract<AssistantView, { kind: "comparison" }>
export type GroupsView = Extract<AssistantView, { kind: "groups" }>

/** What one card shows: a chart, a table, a comparison's chart above its table, or groups. */
export type Card = { id: string; title: string; period: AssistantViewPeriod; panel?: PanelView; comparison?: ComparisonView; groups?: GroupsView }

const samePeriod = (a: AssistantViewPeriod, b: AssistantViewPeriod) => JSON.stringify(a) === JSON.stringify(b)

/** A comparison's table shares the card, and so the period, of its chart when both cover the same one. */
export function cardsOf(views: AssistantView[]): Card[] {
  const cards: Card[] = []
  for (const view of views) {
    const last = cards.at(-1)
    if (view.kind === "comparison" && last?.panel && !last.comparison && last.title === view.title && samePeriod(last.period, view.period))
      last.comparison = view
    else cards.push({ id: view.id, title: view.title, period: view.period, [view.kind]: view })
  }
  return cards
}

export const rangeOf = (period: AssistantViewPeriod): DashboardRange =>
  "preset" in period ? { mode: "relative", preset: period.preset } : { mode: "absolute", from: period.from, to: period.to }

/** "Last 7 days", or both ends. */
export const rangeLabel = (range: DashboardRange, timezone: DashboardView["timezone"] = "browser") =>
  range.mode === "relative" ? PRESET_LABELS[range.preset] : periodLabel(range.from, range.to, timezone === "utc" ? "UTC" : undefined)

/** The detail a counter's chart and table can both be cut in. */
export const BUCKETS = { "1h": "hour", "1d": "day", "1w": "week", "1mo": "month", "1y": "year" } as const
export type Bucket = keyof typeof BUCKETS

/** What the table asks for. Periods of one reading keep their own; else all take the card's. */
export function queryOf(
  definition: AssistantComparisonDefinition,
  window: { from: string; to: string },
  { limit, bucket }: { limit: number | null; bucket: Bucket | null },
): ComparisonQuery {
  return {
    series: definition.series.map((one) => ({
      device_uuid: one.device_uuid,
      parameter_uuid: one.parameter_uuid,
      from: one.from ?? window.from,
      to: one.to ?? window.to,
    })),
    ...(limit !== null && { limit }),
    ...(bucket && { bucket }),
  }
}

/** Whether it compares periods of one reading, rather than readings over one period. */
export const ofPeriods = (definition: AssistantComparisonDefinition) => definition.series.some((one) => one.from)

export function columnsOf(definition: AssistantComparisonDefinition, colors: (string | undefined)[] = []): ComparisonColumn[] {
  const { series } = definition
  const same = (key: "device_uuid" | "label") => series.every((one) => one[key] === series[0][key])
  return series.map((one, index) => {
    const key = `${index}`
    if (one.from && one.to) return { key, name: periodLabel(one.from, one.to) }
    return {
      key,
      name: same("device_uuid") ? one.label : one.device_name,
      detail: same("device_uuid") || same("label") ? undefined : one.label,
      color: colors[index],
    }
  })
}

function named(figure: ComparisonFigure, comparison: MeasurementComparison) {
  const limit = comparison.limit === null ? "the limit" : withUnit(comparison.limit, comparison.unit)
  const step = BUCKETS[comparison.bucket as Bucket] ?? "period"
  if (figure.key.startsWith("time_in:")) return `Time in ${figure.label ?? figure.key.slice("time_in:".length)}`
  return (
    {
      average: "Average of readings",
      average_over_time: "Average over time",
      lowest: "Lowest",
      highest: "Highest",
      time_above: `Time at or above ${limit}`,
      time_below: `Time below ${limit}`,
      average_above: `Average at or above ${limit}`,
      average_below: `Average below ${limit}`,
      times_above: `Times it rose to ${limit}`,
      total: "Total",
      average_per_bucket: `Average per ${step}`,
      highest_bucket: `Highest ${step}`,
      lowest_bucket: `Lowest ${step}`,
      changes: "Changes",
    }[figure.key] ?? figure.key
  )
}

export const withUnit = (value: number, unit: string | null) => `${formatNumber(value)}${unit ? ` ${unit}` : ""}`
export const signed = (value: number, text: string) => (value > 0 ? `+${text}` : text)

/** The figures as the platform calculated them, in words. */
export function rowsOf(comparison: MeasurementComparison): ComparisonRow[] {
  return [
    ...comparison.figures.map((figure) => {
      const { difference, difference_percent: percent } = figure
      return {
        key: figure.key,
        label: named(figure, comparison),
        values: figure.values.map((value, index) =>
          value === null ? null : (figure.texts?.[index] ?? withUnit(value, figure.unit)),
        ),
        difference:
          difference === null || difference === undefined
            ? null
            : figure.difference_text
              ? signed(difference, figure.difference_text)
              : signed(difference, withUnit(difference, figure.unit)),
        share: percent === null || percent === undefined ? null : signed(percent, `${formatNumber(percent, Math.abs(percent) < 10 ? 1 : 0)}%`),
      }
    }),
    {
      key: "covered",
      label: "Period with readings",
      values: comparison.series.map((one) => `${formatNumber(Math.round(one.covered_percent * 10) / 10)}%`),
    },
  ]
}

/** The table as a file: plain numbers, durations in seconds. */
export function comparisonCsvRows(comparison: MeasurementComparison, columns: ComparisonColumn[]): unknown[][] {
  const two = columns.length === 2
  return [
    ["figure", "unit", ...columns.map((one) => [one.name, one.detail].filter(Boolean).join(" · ")), ...(two ? ["difference", "difference_percent"] : [])],
    ...comparison.figures.map((figure) => [
      named(figure, comparison),
      figure.unit,
      ...figure.values,
      ...(two ? [figure.difference, figure.difference_percent] : []),
    ]),
    ["Period with readings", "%", ...comparison.series.map((one) => one.covered_percent), ...(two ? [null, null] : [])],
  ]
}
