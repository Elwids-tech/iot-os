import type { DashboardSource, DashboardView, HistorySeries, StateHistory, StatusWidgetConfig } from "@iot-os/api-client"
import type { StatStrip } from "@iot-os/ui/components/stat-tile"
import { STAT_SIZES, type TrendPoint } from "@iot-os/ui/lib/stat"
import { booleanValue, stateColor } from "../history/model"
import { stateFor, TONE_COLOR, type StateLabel } from "./profileDisplay"
import { TONE_BANDS } from "./model"

/** A Stat panel's display settings, each with the default first; the default is never saved. */
export const STAT_OPTIONS = {
  align: ["left", "center", "right"],
  value_size: ["auto", "sm", "md", "lg", "xl"],
  unit_style: ["small", "full", "raised", "name", "hidden"],
  detail: ["range", "change", "average", "none"],
  color_mode: ["value", "background", "none"],
  value_layout: ["stacked", "side"],
} as const
export type StatSetting = keyof typeof STAT_OPTIONS
export const STAT_KEYS = Object.keys(STAT_OPTIONS) as StatSetting[]

/** The panel's choice, or the default when it has none. */
export function statOf<K extends StatSetting>(config: StatusWidgetConfig, key: K) {
  return (config[key] ?? STAT_OPTIONS[key][0]) as (typeof STAT_OPTIONS)[K][number]
}

/** The config with one setting chosen. Choosing the default leaves no key behind. */
export function withStat(config: StatusWidgetConfig, key: StatSetting, value: string): StatusWidgetConfig {
  const { [key]: _was, ...rest } = config
  return value === STAT_OPTIONS[key][0] ? rest : { ...rest, [key]: value }
}

/** The config with every display setting back at its default. */
export function withoutStat(config: StatusWidgetConfig): StatusWidgetConfig {
  const { trend: _trend, ...rest } = config
  for (const key of STAT_KEYS) delete rest[key]
  return rest
}
export const hasStat = (config: StatusWidgetConfig) =>
  config.trend === false || STAT_KEYS.some((key) => config[key] !== undefined)

export const statSize = (config: StatusWidgetConfig) => {
  const size = statOf(config, "value_size")
  return size === "auto" ? undefined : STAT_SIZES[(["sm", "md", "lg", "xl"] as const).indexOf(size)]
}

const SIZE_NAMES: Record<number, string> = { 20: "Small", 28: "Medium", 36: "Large", 56: "Extra large", 80: "a wall-screen size", 112: "the largest wall-screen size" }
/** The size a Stat's values settled on; `long` is the value too wide for the chosen one. */
export type StatSizeNote = { size: number; chosen?: number; long?: string }
/** What the editor says under Text size, about its preview. */
export function sizeWords({ size, chosen, long }: StatSizeNote) {
  if (!chosen) return `Automatic: ${SIZE_NAMES[size]} in this preview, the largest size that fits every value.`
  if (size >= chosen) return "Every value uses this size, or the largest one below it that fits them all."
  return long
    ? `“${long}” is too long at this size, so all values here use ${SIZE_NAMES[size]}.`
    : `This preview is too short for this size, so all values here use ${SIZE_NAMES[size]}.`
}

// Units that take a metric prefix; the others get K, M or B on the number.
const METRIC = /^([kMG]?)(Wh|W|VAh|VA|varh|var|J|V|A|Hz|Pa|N|B|bit\/s|B\/s)$/
const PREFIXES = ["", "k", "M", "G", "T"]
const LETTERS = ["", "K", "M", "B"]

/**
 * How a large number is written short: divided by `factor`, with a prefix on its unit
 * (12,480 Wh is 12.5 kWh) or a letter after it (12,480 L is 12.5K L). Null under 1,000.
 */
export function shortScale(value: number, unit: string | null) {
  const size = Math.abs(value)
  if (!(size >= 1000)) return null
  const metric = unit?.match(METRIC)
  const from = metric ? PREFIXES.indexOf(metric[1]) : 0
  const most = metric ? PREFIXES.length - 1 - from : LETTERS.length - 1
  const step = Math.min(most, Math.floor(Math.log10(size) / 3))
  if (step < 1) return null
  return metric
    ? { factor: 1000 ** step, unit: PREFIXES[from + step] + metric[2], letter: "" }
    : { factor: 1000 ** step, unit: unit ?? "", letter: LETTERS[step] }
}

const SPANS: Record<string, string> = { "15m": "15 min", "1h": "1 h", "6h": "6 h", "24h": "24 h", "7d": "7 days", "30d": "30 days" }
/** "in 24 h", or "in this period" for a fixed range. */
export const spanWords = (view: Pick<DashboardView, "range">) =>
  view.range.mode === "relative" ? `in ${SPANS[view.range.preset]}` : "in this period"

export type NumberSummary = { low: number; high: number; average: number; first: number }
/** Low, high, average and first of a parameter's readings in the range; buckets count by their readings. */
export function numberSummary(series: HistorySeries[] | undefined): NumberSummary | null {
  let low = Infinity, high = -Infinity, sum = 0, count = 0
  let first: number | null = null
  for (const point of (series ?? []).flatMap((one) => one.points)) {
    if (typeof point.value !== "number" || !Number.isFinite(point.value) || point.count < 1) continue
    low = Math.min(low, point.min ?? point.value)
    high = Math.max(high, point.max ?? point.value)
    sum += point.value * point.count
    count += point.count
    first ??= point.value
  }
  return first === null ? null : { low, high, average: sum / count, first }
}

/** The line under a number, about the dashboard's time range. */
export function numberDetail(
  detail: ReturnType<typeof statOf<"detail">>,
  summary: NumberSummary | null,
  value: number,
  words: string,
  format: (value: number) => string,
): string | null {
  if (!summary || detail === "none") return null
  if (detail === "range") return `Low ${format(summary.low)} · high ${format(summary.high)}`
  if (detail === "average") return `Average ${format(summary.average)}`
  const change = value - summary.first
  // A change too small to show at these decimals is no change.
  if (format(Math.abs(change)) === format(0)) return `No change ${words}`
  return `${change > 0 ? "▲" : "▼"} ${format(Math.abs(change))} ${words}`
}

/** The line under a state: how often it changed, or how much of the time it was in this state. */
export function stateDetail(
  detail: ReturnType<typeof statOf<"detail">>,
  history: StateHistory | undefined,
  value: unknown,
  words: string,
): string | null {
  const known = history?.timeline.filter((segment) => segment.known) ?? []
  if (!history || !known.length || detail === "none") return null
  if (detail === "average") {
    const span = (segment: { from: string; to: string }) => Date.parse(segment.to) - Date.parse(segment.from)
    const total = known.reduce((sum, segment) => sum + span(segment), 0)
    const same = known.filter((segment) => sameState(segment.value, value)).reduce((sum, segment) => sum + span(segment), 0)
    return total > 0 ? `${Math.round((same / total) * 100)}% of the time ${words}` : null
  }
  const changes = known.filter((segment, index) => index > 0 && !sameState(segment.value, known[index - 1].value)).length
  if (!changes) return `No change ${words}`
  // A sampled history leaves out short states, so its count is the least there were.
  return `Changed ${changes}${history.sampled ? "+" : ""} ${changes === 1 && !history.sampled ? "time" : "times"} ${words}`
}
function sameState(a: unknown, b: unknown) {
  const one = booleanValue(a), other = booleanValue(b)
  return one !== null && other !== null ? one === other : String(a) === String(b)
}

/** A parameter's readings as trend points, placed by time in the range they were read for. */
export function trendPoints(data: { from: string; to: string; series: HistorySeries[] } | undefined): TrendPoint[] {
  if (!data) return []
  const from = Date.parse(data.from), span = Date.parse(data.to) - from
  if (!(span > 0)) return []
  return data.series.flatMap((series) =>
    series.points.map((point) => ({
      x: (Date.parse(point.at) - from) / span,
      y: point.count > 0 && typeof point.value === "number" ? point.value : null,
    })),
  )
}

/** A state's history as a strip: its profile tone, else on in the series colour and off left empty. */
export function stateStrip(history: StateHistory | undefined, states: StateLabel[]): StatStrip {
  if (!history) return []
  const from = Date.parse(history.from), span = Date.parse(history.to) - from
  if (!(span > 0)) return []
  return history.timeline.flatMap((segment) => {
    if (!segment.known) return []
    const tone = stateFor(states, segment.value)?.tone
    const on = booleanValue(segment.value)
    const color =
      tone === "muted" ? null
        : tone ? TONE_COLOR[tone]
          : segment.data_type === "boolean" || typeof segment.value === "boolean" ? (on ? "var(--widget-series-1)" : null)
            : stateColor(segment.value, true, segment.data_type)
    if (!color) return []
    const place = (at: string) => Math.min(1, Math.max(0, (Date.parse(at) - from) / span))
    return [{ from: place(segment.from), to: place(segment.to), color }]
  })
}

/** The boundary nearest the reading that enters or leaves a warning or critical band, to draw on its trend. */
export function trendLimit(source: Pick<DashboardSource, "base" | "thresholds">, value: number): number | null {
  const bands = [{ value: -Infinity, ...source.base }, ...[...source.thresholds].sort((a, b) => a.value - b.value)]
  const alarming = (color: string) => [TONE_BANDS.warning, TONE_BANDS.critical].includes(color.toLowerCase() as never)
  const limits = bands
    .slice(1)
    .filter((band, index) => band.color.toLowerCase() !== bands[index].color.toLowerCase() && (alarming(band.color) || alarming(bands[index].color)))
    .map((band) => band.value)
  return limits.sort((a, b) => Math.abs(a - value) - Math.abs(b - value))[0] ?? null
}
