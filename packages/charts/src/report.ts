import type { ChartOption } from "./core"
import { axisStyle, tooltipStyle } from "./styles"
import { escapeHtml, parseRgb, withAlpha, type ChartTheme } from "./theme"

/**
 * The charts of a management report (spec 046). Their values, axes and texts are finished: the
 * report's document has them, so the portal and the PDF draw the same thing. Nothing here
 * chooses a scale, rounds a number or joins a gap.
 */
export type ReportAxis = { lowest: number; highest: number; steps: number[] }

/** A line across the chart: a target, or a limit, which is dashed. */
export type ReportRule = { value: number; label: string; limit: boolean }

/** The colours of the parts of a whole, in the order the PDF uses them. */
export const SHARE_COLORS = ["#257de0", "#f47230", "#00b894", "#f2a600", "#ee7fac", "#008a17", "#6a4ce2", "#ec4647"]
/** The smallest parts, drawn as one. */
export const OTHERS_COLOR = "#b4bac4"

const LINE_DASHES = ["solid", [7, 3], [2, 3], [9, 3, 2, 3]] as const

function valueAxis(theme: ChartTheme, axis: ReportAxis, format: (value: number) => string) {
  const style = axisStyle(theme)
  return {
    type: "value" as const,
    min: axis.lowest,
    max: axis.highest,
    interval: axis.steps.length > 1 ? axis.steps[1] - axis.steps[0] : undefined,
    ...style,
    axisLine: { show: false },
    axisLabel: { ...style.axisLabel, fontSize: 12, formatter: format },
  }
}

function ruleLines(theme: ChartTheme, rules: ReportRule[], since: { at: string | number; label: string } | null, named: boolean) {
  return {
    silent: true,
    animation: false,
    symbol: "none",
    data: [
      ...rules.map((rule) => ({
        yAxis: rule.value,
        lineStyle: { color: theme.foreground, type: rule.limit ? [6, 4] : ("solid" as const), width: 1.5 },
        label: {
          show: named,
          formatter: rule.label,
          position: "insideStartTop" as const,
          color: theme.foreground,
          fontFamily: theme.fontFamily,
          fontSize: 12,
          backgroundColor: theme.surface,
          padding: [1, 3],
        },
      })),
      ...(since
        ? [
            {
              xAxis: since.at,
              lineStyle: { color: theme.muted, type: [2, 3], width: 1 },
              label: { show: true, formatter: since.label, position: "end" as const, color: theme.muted, fontFamily: theme.fontFamily, fontSize: 12 },
            },
          ]
        : []),
    ],
  }
}

const tooltipRow = (color: string, name: string, value: string) =>
  `<div style="display:flex;justify-content:space-between;gap:16px"><span><span style="display:inline-block;width:8px;height:8px;border-radius:2px;margin-right:6px;background:${color}"></span>${escapeHtml(name)}</span><span style="font-variant-numeric:tabular-nums">${escapeHtml(value)}</span></div>`

export type ReportBarsInput = {
  axis: ReportAxis
  /** The days, hours or weeks, in order. `label` is under the axis, `name` in the tooltip. */
  slots: { label: string; name: string }[]
  /** One label is drawn for this many places. */
  every: number
  series: {
    name: string
    /** Any CSS colour. */
    color: string
    /** The period before: an outline, so that it differs without colour. */
    compared: boolean
    /** One for each slot: `null` is a gap, and `cut` one whose readings stop early. */
    bars: ({ value: number; cut: boolean } | null)[]
  }[]
  rules: ReportRule[]
  /** From this slot the bars are drawn stronger. */
  since: { slot: number; label: string } | null
  formatStep: (value: number) => string
  formatValue: (value: number) => string
}

/** What a counter used in each day, hour or week of a period. */
export function reportBarsOption(theme: ChartTheme, input: ReportBarsInput): ChartOption {
  const style = axisStyle(theme)
  const colors = input.series.map((series) => theme.color(series.color))
  return {
    animation: false,
    grid: { left: 4, right: 8, top: input.since ? 24 : 10, bottom: 4, containLabel: true },
    xAxis: {
      type: "category",
      data: input.slots.map((_, index) => String(index)),
      ...style,
      axisLabel: {
        ...style.axisLabel,
        fontSize: 12,
        interval: (index: number) => index % input.every === 0,
        formatter: (value: string) => input.slots[Number(value)]?.label ?? "",
      },
      splitLine: { show: false },
    },
    yAxis: valueAxis(theme, input.axis, input.formatStep),
    tooltip: {
      trigger: "axis",
      axisPointer: { type: "shadow", shadowStyle: { color: withAlpha(theme.foreground, 0.05) } },
      ...tooltipStyle(theme),
      formatter: (raw: unknown) => {
        const index = (Array.isArray(raw) ? raw[0] : raw)?.dataIndex as number
        const rows = input.series.map((series, i) => {
          const bar = series.bars[index]
          return tooltipRow(colors[i], series.name, bar ? input.formatValue(bar.value) + (bar.cut ? ", not to its end" : "") : "No readings")
        })
        return `<div style="font-weight:600">${escapeHtml(input.slots[index]?.name ?? "")}</div>${rows.join("")}`
      },
    },
    series: input.series.map((series, i) => ({
      type: "bar" as const,
      name: series.name,
      barMaxWidth: 28,
      barCategoryGap: "24%",
      barGap: "12%",
      data: series.bars.map((bar, slot) =>
        bar === null
          ? { value: "-" as const }
          : {
              value: bar.value,
              itemStyle: {
                color: series.compared ? withAlpha(theme.muted, 0.12) : withAlpha(colors[i], bar.cut ? 0.3 : input.since && slot < input.since.slot ? 0.45 : 1),
                borderColor: series.compared ? theme.muted : colors[i],
                borderWidth: series.compared || bar.cut ? 1 : 0,
                borderType: bar.cut ? ("dashed" as const) : ("solid" as const),
              },
            },
      ),
      ...(i === 0 ? { markLine: ruleLines(theme, input.rules, input.since ? { at: input.since.slot, label: input.since.label } : null, false) } : {}),
    })),
  }
}

/** A moment, its value, and the lowest and highest around it. */
export type ReportLinePoint = [at: number, value: number | null, lowest: number | null, highest: number | null]

export type ReportLinesInput = {
  axis: ReportAxis
  /** From the first moment of the period, in milliseconds. */
  length: number
  ticks: { at: number; label: string }[]
  lines: {
    name: string
    color: string
    /** Of the lines of this period, for its dashes. */
    look: number
    compared: boolean
    /** Shades from the lowest to the highest. */
    range: boolean
    points: ReportLinePoint[]
  }[]
  rules: ReportRule[]
  since: { at: number; label: string } | null
  formatStep: (value: number) => string
  formatValue: (value: number) => string
  /** The moment `at` of a line, in words. */
  formatTime: (at: number) => string
}

/** A number over a period, with a line for each device. A gap stays a gap. */
export function reportLinesOption(theme: ChartTheme, input: ReportLinesInput): ChartOption {
  const style = axisStyle(theme)
  const colors = input.lines.map((line) => (line.compared ? theme.muted : theme.color(line.color)))
  const labels = new Map(input.ticks.map((tick) => [tick.at, tick.label]))
  const series: object[] = []
  input.lines.forEach((line, i) => {
    if (line.range)
      // The range is a transparent line to the lowest with the rest stacked on it.
      for (const [name, value] of [["low", (p: ReportLinePoint) => p[2]], ["high", (p: ReportLinePoint) => (p[2] === null || p[3] === null ? null : p[3] - p[2])]] as const)
        series.push({
          type: "line",
          name: `${line.name} ${name}`,
          stack: `range-${i}`,
          stackStrategy: "all",
          silent: true,
          symbol: "none",
          lineStyle: { opacity: 0 },
          tooltip: { show: false },
          areaStyle: name === "high" ? { color: withAlpha(colors[i], 0.14) } : undefined,
          data: line.points.map((point) => [point[0], value(point)]),
        })
    series.push({
      type: "line",
      name: line.name,
      symbol: "none",
      // One reading between two gaps has no line to be part of.
      showSymbol: false,
      connectNulls: false,
      z: line.compared ? 2 : 3,
      lineStyle: { color: colors[i], width: line.compared ? 1.5 : 2, type: line.compared ? [4, 3] : (LINE_DASHES[line.look % LINE_DASHES.length] as "solid") },
      itemStyle: { color: colors[i] },
      data: line.points.map((point) => [point[0], point[1]]),
      ...(i === 0 ? { markLine: ruleLines(theme, input.rules, input.since, true) } : {}),
    })
  })
  return {
    animation: false,
    grid: { left: 4, right: 14, top: input.since ? 24 : 10, bottom: 4, containLabel: true },
    xAxis: {
      type: "value",
      min: 0,
      max: input.length,
      ...style,
      axisLabel: {
        ...style.axisLabel,
        fontSize: 12,
        customValues: input.ticks.map((tick) => tick.at),
        formatter: (value: number) => labels.get(value) ?? "",
      },
      splitLine: { show: false },
    },
    yAxis: valueAxis(theme, input.axis, input.formatStep),
    tooltip: {
      trigger: "axis",
      axisPointer: { type: "line", lineStyle: { color: theme.muted, width: 1 }, label: { show: false } },
      ...tooltipStyle(theme),
      formatter: (raw: unknown) => {
        const params = (Array.isArray(raw) ? raw : [raw]) as { seriesName: string; value: [number, number | null] }[]
        const rows = params.flatMap((param) => {
          const i = input.lines.findIndex((line) => line.name === param.seriesName)
          if (i < 0) return []
          const value = param.value?.[1]
          return [tooltipRow(colors[i], param.seriesName, value === null || value === undefined ? "No readings" : input.formatValue(value))]
        })
        return `<div style="font-weight:600">${escapeHtml(input.formatTime(params[0]?.value?.[0] ?? 0))}</div>${rows.join("")}`
      },
    },
    series: series as ChartOption["series"],
  }
}

export type ReportSharesInput = {
  /** A doughnut, or a pie. */
  ring: boolean
  /** Clockwise from the top. `text` is the percentage, which always stands on or beside the part. */
  parts: { name: string; text: string; share: number; color: string }[]
}

/** Black or white, whichever reads better on a colour. */
export function inkOn(color: string): string {
  const hex = color.match(/^#(..)(..)(..)$/)
  const [r, g, b] = hex ? hex.slice(1).map((part) => parseInt(part, 16)) : (parseRgb(color) ?? [0, 0, 0])
  const linear = [r, g, b].map((channel) => (channel / 255 <= 0.04045 ? channel / 255 / 12.92 : ((channel / 255 + 0.055) / 1.055) ** 2.4))
  const luminance = 0.2126 * linear[0] + 0.7152 * linear[1] + 0.0722 * linear[2]
  // The dark ink has a luminance of 0.009.
  return (luminance + 0.05) / 0.059 > 1.05 / (luminance + 0.05) ? "#14181f" : "#ffffff"
}

/** The parts of a whole. A part under 8% has its percentage outside, with a line to it. */
export function reportSharesOption(theme: ChartTheme, input: ReportSharesInput): ChartOption {
  return {
    animation: false,
    tooltip: {
      trigger: "item",
      ...tooltipStyle(theme),
      formatter: (raw: unknown) => {
        const part = input.parts[(raw as { dataIndex: number }).dataIndex]
        return part ? tooltipRow(part.color, part.name, part.text) : ""
      },
    },
    series: [
      {
        type: "pie",
        radius: input.ring ? ["43%", "84%"] : ["0%", "82%"],
        center: ["50%", "50%"],
        startAngle: 90,
        clockwise: true,
        avoidLabelOverlap: true,
        // The percentage is part of the figure: it never waits for the pointer.
        minShowLabelAngle: 0,
        emphasis: { scale: false },
        labelLayout: { hideOverlap: false },
        data: input.parts.map((part) => {
          const inside = part.share >= 0.08
          return {
            name: part.name,
            value: part.share,
            itemStyle: { color: part.color, borderColor: theme.surface, borderWidth: 2 },
            label: {
              show: true,
              position: inside ? ("inside" as const) : ("outside" as const),
              formatter: part.text,
              color: inside ? inkOn(part.color) : theme.foreground,
              fontFamily: theme.fontFamily,
              fontSize: 13,
              fontWeight: 600 as const,
            },
            labelLine: { show: !inside, length: 8, length2: 6, lineStyle: { color: theme.muted } },
          }
        }),
      },
    ],
  }
}
