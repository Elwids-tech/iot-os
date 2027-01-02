import type { ChartOption } from "./core"
import { axisStyle, tooltipStyle } from "./styles"
import { escapeHtml, withAlpha, type ChartTheme } from "./theme"

export type TimePoint = { time: number; value: number | null }

export type TimeLine = {
  key: string
  name: string
  /** Any CSS colour, including var(--series-1). */
  color: string
  points: TimePoint[]
  /** A comparison line, such as the previous period: dashed and faded. */
  ghost?: boolean
  /** Bridge missing samples instead of breaking the line. */
  connectNulls?: boolean
}

/** A shaded time range, such as an alert episode. */
export type TimeArea = { from: number; to: number; color: string }
/**
 * Joins overlapping ranges of one colour, so that many overlapping alert episodes shade
 * the plot once instead of stacking their transparency into a solid block.
 */
export function mergeAreas(areas: TimeArea[]): TimeArea[] {
  const merged: TimeArea[] = []
  const latest = new Map<string, TimeArea>()
  for (const area of [...areas].sort((a, b) => a.from - b.from)) {
    const last = latest.get(area.color)
    if (last && area.from <= last.to) last.to = Math.max(last.to, area.to)
    else {
      const next = { ...area }
      merged.push(next)
      latest.set(area.color, next)
    }
  }
  return merged
}
/** A vertical mark at one moment, such as a command. */
export type TimeMarker = { at: number; color: string }
/** A dashed horizontal line, such as a threshold. */
export type ValueLine = { value: number; color: string; label?: string }
/**
 * The value at which an alert is raised, or cleared when `clears`: drawn heavier than a
 * threshold and with its own dash pattern, labelled at the start of the line, so it
 * reads apart from a threshold without relying on colour.
 */
export type LimitLine = { value: number; label: string; clears?: boolean }
/** A shaded value range between thresholds; null means open-ended. */
export type ValueBand = { from: number | null; to: number | null; color: string }

export type TimeSeriesInput = {
  lines: TimeLine[]
  /** Axis bounds in epoch milliseconds; omitted bounds follow the data. */
  from?: number
  to?: number
  formatTick: (time: number) => string
  formatTime: (time: number) => string
  formatValue: (value: number, line: TimeLine) => string
  areas?: TimeArea[]
  markers?: TimeMarker[]
  thresholds?: ValueLine[]
  /** Alert limits, in the foreground colour. Like every overlay they never stretch the value axis. */
  limits?: LimitLine[]
  bands?: ValueBand[]
  /** Draws the brush used to drag-select a time range (see EChart onSelectRange). */
  selectable?: boolean
  /**
   * "widget": the dashboard look. 2 px lines with a glow in dark themes, a gradient
   * under the first line, quieter grid lines and mono axis labels.
   */
  look?: "plain" | "widget"
  /** About how many steps the value axis has; fewer for a plot a few lines high. */
  steps?: number
}

const compact = new Intl.NumberFormat(undefined, { notation: "compact", maximumFractionDigits: 2 })

type AxisParam = { seriesIndex: number; axisValue?: number; value?: [number, number | null] }

/**
 * Lines over a time axis, drawn with the app's tokens: recessive axes, a
 * crosshair tooltip listing every line, threshold bands and lines, shaded
 * episodes and command marks. Overlays never stretch the value axis.
 */
export function timeSeriesOption(theme: ChartTheme, input: TimeSeriesInput): ChartOption {
  const widget = input.look === "widget"
  const plainAxis = axisStyle(theme)
  const axis = widget
    ? {
        ...plainAxis,
        axisLine: { lineStyle: { color: withAlpha(theme.foreground, 0.12) } },
        axisLabel: { ...plainAxis.axisLabel, fontFamily: theme.monoFamily },
        splitLine: { lineStyle: { color: withAlpha(theme.foreground, 0.07), width: 1 } },
      }
    : plainAxis
  const colors = input.lines.map((line) => theme.color(line.color))
  const primary = theme.color("var(--primary)")

  const markArea = {
    silent: true,
    animation: false,
    data: [
      // Infinity reaches the edge of the plot, whatever the value axis shows.
      ...(input.bands ?? []).map((band) => [
        { yAxis: band.from ?? -Infinity, itemStyle: { color: withAlpha(theme.color(band.color), 0.08) } },
        { yAxis: band.to ?? Infinity },
      ]),
      ...mergeAreas(input.areas ?? []).map((area) => [
        { xAxis: area.from, itemStyle: { color: withAlpha(theme.color(area.color), 0.12) } },
        { xAxis: area.to },
      ]),
    ],
  }
  const markLine = {
    silent: true,
    animation: false,
    symbol: "none",
    data: [
      ...(input.thresholds ?? []).map((line) => {
        const color = theme.color(line.color)
        return {
          yAxis: line.value,
          lineStyle: { color, type: [4, 4], width: 1, opacity: 0.75 },
          label: {
            show: Boolean(line.label),
            formatter: line.label ?? "",
            position: "insideEndTop",
            color,
            fontFamily: theme.monoFamily,
            fontSize: 10,
          },
        }
      }),
      ...(input.limits ?? []).map((line) => {
        // The foreground colour, not the warning colour: an alert period shades the plot in
        // the warning colour exactly when the limit matters, and the line must stay legible on it.
        const color = theme.foreground
        return {
          yAxis: line.value,
          // Raises: long dash and dot, heavier than a threshold. Clears: dots, lighter.
          lineStyle: line.clears
            ? { color, type: [1, 4], width: 1.5, opacity: 0.7 }
            : { color, type: [9, 3, 2, 3], width: 1.75, opacity: 0.9 },
          label: {
            show: true,
            formatter: line.label,
            // Thresholds label the end of their line; limits the start, so the two never overlap at one value.
            position: "insideStartTop",
            color: theme.foreground,
            fontFamily: theme.monoFamily,
            fontSize: 10,
            fontWeight: 600,
          },
        }
      }),
      ...(input.markers ?? []).map((marker) => ({
        xAxis: marker.at,
        lineStyle: { color: theme.color(marker.color), type: [2, 3], width: 1 },
        label: { show: false },
      })),
    ],
  }

  const row = (color: string, name: string, value: string, ghost: boolean) =>
    `<div style="display:flex;justify-content:space-between;gap:16px;align-items:center">
      <span style="display:flex;align-items:center;gap:6px;min-width:0"><span style="width:12px;height:0;flex:none;border-top:2px ${ghost ? "dashed" : "solid"} ${color}"></span><span style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap;max-width:16rem">${escapeHtml(name)}</span></span>
      <span style="font-family:${escapeHtml(theme.monoFamily)};font-variant-numeric:tabular-nums">${escapeHtml(value)}</span>
    </div>`

  return {
    animation: false,
    grid: { left: 4, right: 12, top: 12, bottom: 4, containLabel: true },
    xAxis: {
      type: "time",
      min: input.from,
      max: input.to,
      ...axis,
      axisLabel: { ...axis.axisLabel, formatter: (value: number) => input.formatTick(value) },
      splitLine: { show: false },
    },
    yAxis: {
      type: "value",
      scale: true,
      ...(input.steps && { splitNumber: input.steps }),
      ...axis,
      axisLine: { show: false },
      axisLabel: { ...axis.axisLabel, formatter: (value: number) => compact.format(value) },
    },
    tooltip: {
      trigger: "axis",
      axisPointer: { type: "line", lineStyle: { color: theme.muted, width: 1 }, label: { show: false } },
      ...tooltipStyle(theme),
      formatter: (raw: unknown) => {
        const params = (Array.isArray(raw) ? raw : [raw]) as AxisParam[]
        const time = params[0]?.axisValue ?? params[0]?.value?.[0]
        const rows = params
          .filter((param) => input.lines[param.seriesIndex])
          .map((param) => {
            const line = input.lines[param.seriesIndex]
            const value = param.value?.[1]
            return row(
              colors[param.seriesIndex],
              line.name,
              typeof value === "number" ? input.formatValue(value, line) : "No sample",
              Boolean(line.ghost),
            )
          })
          .join("")
        return `${time === undefined ? "" : `<div style="font-weight:600;margin-bottom:4px">${escapeHtml(input.formatTime(Number(time)))}</div>`}${rows}`
      },
    },
    ...(input.selectable
      ? {
          brush: {
            xAxisIndex: 0,
            brushType: "lineX",
            brushMode: "single",
            transformable: false,
            outOfBrush: { colorAlpha: 1 },
            brushStyle: { color: withAlpha(primary, 0.12), borderColor: withAlpha(primary, 0.4), borderWidth: 1 },
          },
        }
      : {}),
    series: input.lines.map((line, index) => ({
      type: "line" as const,
      name: line.name,
      data: line.points.map((point) => [point.time, point.value]),
      // A lone sample or two would be invisible as a line.
      showSymbol: line.points.filter((point) => point.value !== null).length < 3,
      symbolSize: 6,
      connectNulls: line.connectNulls ?? false,
      lineStyle: {
        color: colors[index],
        width: line.ghost ? 1.25 : widget ? 2 : 1.75,
        type: line.ghost ? [4, 3] : "solid",
        opacity: line.ghost ? 0.55 : 1,
        ...(widget && !line.ghost && theme.widget.glow > 0
          ? { shadowBlur: theme.widget.glow, shadowColor: withAlpha(colors[index], 0.5) }
          : {}),
      },
      itemStyle: { color: colors[index], opacity: line.ghost ? 0.55 : 1 },
      // Widgets fill under the first line, fading to nothing at the foot of the plot.
      ...(widget && index === 0 && !line.ghost && theme.widget.area > 0
        ? {
            areaStyle: {
              origin: "start",
              color: {
                type: "linear",
                x: 0,
                y: 0,
                x2: 0,
                y2: 1,
                colorStops: [
                  { offset: 0, color: withAlpha(colors[index], theme.widget.area) },
                  { offset: 1, color: withAlpha(colors[index], 0) },
                ],
              },
            },
          }
        : {}),
      emphasis: { disabled: true },
      ...(index === 0 ? { markArea, markLine } : {}),
    })),
  } as ChartOption
}
