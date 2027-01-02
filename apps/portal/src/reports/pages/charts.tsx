import { useMemo } from "react"
import type { ReportContent, ReportShownComparison, ReportShownTrend, ReportTrendPoint } from "@iot-os/api-client"
import { EChart, OTHERS_COLOR, SHARE_COLORS, reportBarsOption, reportLinesOption, reportSharesOption, useChartTheme, type ReportLinePoint } from "@iot-os/charts"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import { cn } from "@iot-os/ui/lib/utils"
import { dayStart } from "../../dashboards/calendar"
import { shortDay } from "../model"

const DAY = 86_400_000
const MOST_TICKS = 11
const SERIES = ["var(--series-1)", "var(--series-2)", "var(--series-3)", "var(--series-4)"]

/** How many places there are from one label to the next, as the PDF has them. */
export const everyth = (places: number) => [1, 2, 3, 4, 6, 7, 12, 14, 24, 28].find((every) => places <= every * MOST_TICKS) ?? Math.floor(places / MOST_TICKS) + 1

const steps = (values: number[]) => {
  const decimals = Math.max(0, ...values.map((value) => (String(value).split(".")[1] ?? "").length))
  const format = new Intl.NumberFormat("en-GB", { minimumFractionDigits: Math.min(decimals, 6), maximumFractionDigits: Math.min(decimals, 6) })
  return (value: number) => format.format(value).replace("-", "−")
}
const number = new Intl.NumberFormat("en-GB", { maximumFractionDigits: 2 })
const valueIn = (unit: string | null) => (value: number) => `${number.format(value).replace("-", "−")}${unit ? ` ${unit}` : ""}`

/** The first day of the month of a day, and of the twelve after it. */
const monthsFrom = (day: string) => Array.from({ length: 13 }, (_, i) => new Date(Date.UTC(Number(day.slice(0, 4)), Number(day.slice(5, 7)) - 1 + i, 1)).toISOString().slice(0, 10))

type Slot = { key: string; order: number; day: number; hour: number; at: number | null }

/** Each use at its place in its period: the day or week, counted from the first, and the hour. */
function slotted(content: ReportContent, trend: ReportShownTrend) {
  const clock = new Intl.DateTimeFormat("en-CA", { timeZone: content.timezone, hourCycle: "h23", year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit" })
  const slots = new Map<string, Slot>()
  const placed = trend.series.map((series) => {
    const first = Date.parse(`${(series.period === "compared" ? content.compared : content.period)?.starts_on ?? content.period.starts_on}T00:00:00Z`)
    // Weeks begin on Monday, whatever day the period begins on.
    const weekday = (new Date(first).getUTCDay() + 6) % 7
    const seen = new Map<string, number>()
    const bars = new Map<string, { value: number; cut: boolean }>()
    for (const [time, value, cut] of series.points as [string, number | null, boolean][]) {
      const parts = Object.fromEntries(clock.formatToParts(new Date(time)).map((part) => [part.type, part.value]))
      const days = Math.round((Date.parse(`${parts.year}-${parts.month}-${parts.day}T00:00:00Z`) - first) / DAY)
      const day = trend.bucket === "1w" ? Math.floor((days + weekday) / 7) : days
      const hour = Number(parts.hour)
      // The hour that a clock change repeats has a place of its own.
      const again = (seen.get(`${day} ${hour}`) ?? 0) + 1
      seen.set(`${day} ${hour}`, again)
      const key = `${day} ${hour} ${again}`
      const slot = slots.get(key) ?? { key, order: day * 100 + hour + again / 10, day, hour, at: null }
      if (series.period === "current") slot.at = Date.parse(time)
      slots.set(key, slot)
      if (value !== null) bars.set(key, { value, cut })
    }
    return bars
  })
  const ordered = [...slots.values()].sort((a, b) => a.order - b.order)
  return { slots: ordered, bars: placed.map((bars) => ordered.map((slot) => bars.get(slot.key) ?? null)) }
}

export function TrendChart({ content, trend, className }: { content: ReportContent; trend: ReportShownTrend; className?: string }) {
  const theme = useChartTheme()
  const option = useMemo(() => {
    if (!trend.axis) return null
    const zone = content.timezone
    const start = dayStart(content.period.starts_on, zone)
    const rules = trend.lines.map((line) => ({ value: line.value, label: line.label, limit: line.kind === "limit" }))
    const moment = (hourly: boolean) => {
      const format = new Intl.DateTimeFormat("en-GB", { timeZone: zone, day: "numeric", month: "long", ...(hourly ? { hour: "2-digit", minute: "2-digit" } : {}) })
      return (at: number) => format.format(at)
    }
    const common = { axis: trend.axis, rules, formatStep: steps(trend.axis.steps), formatValue: valueIn(trend.unit) }
    const since = trend.marked_from ? { at: dayStart(trend.marked_from, zone), label: `From ${shortDay(trend.marked_from)}` } : null
    const nameOf = (name: string, period: "current" | "compared") => (period === "compared" ? `${name}, ${content.compared?.label ?? "before"}` : name)
    if (trend.kind === "use") {
      const { slots, bars } = slotted(content, trend)
      const hourly = trend.bucket === "1h"
      const oneDay = hourly && content.period.days === 1
      const label = new Intl.DateTimeFormat("en-GB", { timeZone: zone, ...(oneDay ? { hour: "2-digit", minute: "2-digit" } : { day: "numeric", month: "short" }) })
      const from = since ? slots.findIndex((slot) => slot.at !== null && slot.at >= since.at) : -1
      return reportBarsOption(theme, {
        ...common,
        slots: slots.map((slot) => ({ label: slot.at === null ? "" : label.format(slot.at), name: slot.at === null ? `${trend.bucket === "1w" ? "Week" : "Day"} ${slot.day + 1}` : moment(hourly)(slot.at) })),
        every: everyth(slots.length),
        series: trend.series.map((series, i) => ({ name: nameOf(series.name, series.period), color: SERIES[i % SERIES.length], compared: series.period === "compared", bars: bars[i] })),
        since: since && from >= 0 ? { slot: from, label: since.label } : null,
      })
    }
    const compared = content.compared && trend.series.some((series) => series.period === "compared") ? content.compared : null
    const before = compared ? dayStart(compared.starts_on, zone) : start
    const length = Math.max(dayStart(content.period.ends_on, zone, 1) - start, compared ? dayStart(compared.ends_on, zone, 1) - before : 0)
    const days = Math.round(length / DAY)
    const short = new Intl.DateTimeFormat("en-GB", { timeZone: zone, ...(days <= 1 ? { hour: "2-digit", minute: "2-digit" } : days > 200 ? { month: "short" } : { day: "numeric", month: "short" }) })
    const ticks = days > 200 ? monthsFrom(content.period.starts_on).map((day) => dayStart(day, zone) - start) : days <= 1 ? Array.from({ length: 8 }, (_, i) => i * 3 * 3_600_000) : Array.from({ length: Math.ceil(days / everyth(days)) }, (_, i) => dayStart(content.period.starts_on, zone, i * everyth(days)) - start)
    const current = trend.series.filter((series) => series.period === "current").length
    let look = -1
    const lines = trend.series.map((series) => {
      const isCompared = series.period === "compared"
      if (!isCompared) look += 1
      return {
        name: nameOf(series.name, series.period),
        color: SERIES[look % SERIES.length] ?? SERIES[0],
        look,
        compared: isCompared,
        range: !isCompared && current === 1,
        points: (series.points as Exclude<ReportTrendPoint, [string, number | null, boolean]>[]).map(([time, value, lowest, highest]): ReportLinePoint => [Date.parse(time) - (isCompared ? before : start), value, lowest, highest]),
      }
    })
    return reportLinesOption(theme, {
      ...common,
      length,
      ticks: ticks.filter((at) => at >= 0 && at < length).map((at) => ({ at, label: short.format(start + at) })),
      // The period before is drawn first, under this one.
      lines: lines.sort((a, b) => Number(b.compared) - Number(a.compared)),
      since: since ? { at: since.at - start, label: since.label } : null,
      formatTime: (at) => moment(true)(start + at),
    })
  }, [theme, content, trend])
  return option && <EChart option={option} label={trend.described} className={className} />
}

/** What the colours and lines of a trend stand for. */
export function TrendKeys({ content, trend }: { content: ReportContent; trend: ReportShownTrend }) {
  const compares = trend.series.some((series) => series.period === "compared")
  const cut = trend.kind === "use" && trend.series.some((series) => (series.points as [string, number | null, boolean][]).some(([, value, isCut]) => isCut && value !== null))
  return (
    <ul className="flex flex-wrap gap-x-5 gap-y-1 text-meta text-muted-foreground">
      {trend.series.map((series, i) => (
        <li key={`${series.name} ${series.period}`} className="flex items-center gap-1.5">
          <ColorMark
            color={series.period === "compared" ? undefined : SERIES[i % SERIES.length]}
            className={series.period === "compared" ? "border border-muted-foreground bg-muted" : undefined}
          />
          {series.name}
          {compares && `, ${series.period === "compared" ? (content.compared?.label ?? "before") : content.period.label}`}
        </li>
      ))}
      {trend.kind === "use" &&
        trend.lines.map((line) => (
          <li key={line.label} className="flex items-center gap-1.5">
            <span aria-hidden className={cn("w-4 border-t-2 border-foreground", line.kind === "limit" && "border-dashed")} />
            {line.label}
          </li>
        ))}
      {cut && (
        <li className="flex items-center gap-1.5">
          <ColorMark className="border border-dashed border-series-1 bg-series-1/30" />
          Not covered to its end
        </li>
      )}
    </ul>
  )
}

/** The parts of a whole in the order drawn, each row with its percentage and colour. */
export function sharesOf(comparison: ReportShownComparison) {
  const shares = comparison.shares!
  const rows = new Map<number, { text: string; color: string }>()
  shares.parts.forEach((part, i) => rows.set(part.row, { text: part.text, color: SHARE_COLORS[i % SHARE_COLORS.length] }))
  shares.others?.rows.forEach((row) => rows.set(row.row, { text: row.text, color: OTHERS_COLOR }))
  const order = [...rows.keys()]
  comparison.rows.forEach((_, i) => !rows.has(i) && order.push(i))
  return { rows, order }
}

/** A doughnut has the total in its middle. The rows beside it say the same in words. */
export function SharesChart({ comparison, className }: { comparison: ReportShownComparison; className?: string }) {
  const shares = comparison.shares!
  const parts = useMemo(
    () => [
      ...shares.parts.map((part, i) => ({ name: comparison.rows[part.row]?.name ?? "", text: part.text, share: part.to - part.from, color: SHARE_COLORS[i % SHARE_COLORS.length] })),
      ...(shares.others ? [{ name: "Others", text: shares.others.text, share: shares.others.to - shares.others.from, color: OTHERS_COLOR }] : []),
    ],
    [shares, comparison],
  )
  return <PartsChart parts={parts} ring={comparison.draw === "doughnut"} whole={shares.whole_text} of={comparison.columns[0]?.label} described={comparison.described} className={className} />
}

/** Parts of a whole as a doughnut, with the whole in its middle, or as a pie. */
export function PartsChart({ parts, ring, whole, of, described, className }: { parts: { name: string; text: string; share: number; color: string }[]; ring: boolean; whole: string; of?: string; described: string; className?: string }) {
  const theme = useChartTheme()
  const option = useMemo(() => reportSharesOption(theme, { ring, parts }), [theme, ring, parts])
  return (
    <div className={cn("relative", className)}>
      <EChart option={option} label={described} className="size-full" />
      {ring && (
        <p aria-hidden className="pointer-events-none absolute inset-0 m-auto flex h-fit w-2/5 flex-col items-center text-center">
          <span className="text-title">{whole}</span>
          <span className="text-meta text-muted-foreground">{of}</span>
        </p>
      )}
    </div>
  )
}

/** A value's place on the scale, in percent. */
export const part = (value: number, lowest: number, highest: number) => (highest === lowest ? 0 : Math.min(100, Math.max(0, ((value - lowest) / (highest - lowest)) * 100)))

/** A value as a bar from zero, the one of the period before under it, and its target. */
export function Bar({ value, compared, target, lowest, highest }: { value: number | null; compared: number | null; target?: number | null; lowest: number; highest: number }) {
  const span = (to: number) => {
    const [zero, end] = [part(0, lowest, highest), part(to, lowest, highest)]
    return { left: `${Math.min(zero, end)}%`, width: `${Math.abs(end - zero)}%` }
  }
  return (
    <span aria-hidden className="relative block h-5 min-w-24">
      {value !== null && <span className="absolute top-0.5 h-2.5 min-w-px rounded-xs bg-series-1" style={span(value)} />}
      {compared !== null && <span className="absolute bottom-0.5 h-1.5 min-w-px rounded-xs border border-muted-foreground bg-muted" style={span(compared)} />}
      {target !== null && target !== undefined && <span className="absolute inset-y-0 w-0.5 bg-foreground" style={{ left: `${part(target, lowest, highest)}%` }} />}
    </span>
  )
}
