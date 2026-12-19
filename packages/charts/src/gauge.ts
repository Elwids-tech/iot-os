import type { ChartOption } from "./core"
import { withAlpha, type ChartTheme } from "./theme"

export type GaugeInput = {
  min: number
  max: number
  value: number | null
  /** Colour of the filled arc; any CSS colour. */
  color: string
  /** Bands along the scale as [end fraction 0..1, CSS colour], in order, ending at 1. */
  bands: { to: number; color: string; neutral?: boolean }[]
  /** Width of the arc in pixels; see gaugeThickness. */
  thickness?: number
  /**
   * "widget": the dashboard look. A thick round-capped arc on a plain track, the bands
   * as a thin ring outside it, a tick at each limit and a glow in dark themes. It
   * sweeps further, so draw it in a box of gaugeAspect("widget").
   */
  look?: "plain" | "widget"
  /** Widget look: where the limits sit, as fractions 0..1 of the scale. */
  limits?: number[]
  /** Widget look: colour of the limit ticks; any CSS colour. */
  limitColor?: string
  /** Widget look: a stale or invalid reading. The arc keeps its colour but fades, without a glow. */
  faded?: boolean
  /** Widget look: a label for each of `limits`, in the same order, drawn inside the track at its tick. */
  limitLabels?: string[]
}

/** Each look's arc: it runs from `start` to `end` degrees, so its ends dip below the centre by `dip` of the radius. */
const SWEEP = {
  plain: { start: 205, end: -25, dip: Math.sin((25 * Math.PI) / 180) },
  widget: { start: 225, end: -45, dip: Math.sin((45 * Math.PI) / 180) },
}
/** The arc keeps this share of its box, so antialiased edges aren't clipped. */
const FILL = 0.98

/**
 * Width over height of the arc's bounding box. Draw the gauge in a box of this
 * shape and the arc fills it, so the gauge scales with its panel.
 */
export const gaugeAspect = (look: "plain" | "widget" = "plain") => 2 / (1 + SWEEP[look].dip)
export const GAUGE_ASPECT = gaugeAspect()

/** How far down its box the arc's centre sits (0..1), for text placed at the centre. */
export const gaugeCentre = (look: "plain" | "widget" = "plain") =>
  (1 - FILL) / 2 + (FILL * gaugeAspect(look)) / 2

/** Arc width for a gauge box this many pixels wide, in steps, so resizing redraws rarely. */
export const gaugeThickness = (width: number) =>
  Math.min(32, Math.max(8, Math.round(width / 18)))

/**
 * A radial gauge without text: the page draws the value and range in HTML so
 * they stay readable, selectable and sized by the skin. Bands tint the track;
 * the filled arc shows the value in the colour of its band. The arc fills a
 * box of GAUGE_ASPECT.
 */
export function gaugeOption(theme: ChartTheme, input: GaugeInput): ChartOption {
  if (input.look === "widget") return widgetGauge(theme, input)
  const thickness = input.thickness ?? 10
  const track = withAlpha(theme.muted, 0.18)
  const stops: [number, string][] = input.bands.length
    ? input.bands.map((band) => [
        Math.min(1, Math.max(0, band.to)),
        band.neutral ? track : withAlpha(theme.color(band.color), 0.45),
      ])
    : [[1, track]]
  if (stops[stops.length - 1][0] < 1) stops.push([1, track])
  return {
    animation: !theme.reducedMotion,
    animationDurationUpdate: theme.reducedMotion ? 0 : 300,
    series: [
      {
        type: "gauge" as const,
        min: input.min,
        max: input.max,
        startAngle: 205,
        endAngle: -25,
        // ECharts takes the radius as a share of half the box's shorter side,
        // its height here; the arc's top sits at the top of the box.
        radius: `${FILL * GAUGE_ASPECT * 100}%`,
        center: ["50%", `${((1 - FILL) / 2 + (FILL * GAUGE_ASPECT) / 2) * 100}%`],
        axisLine: { lineStyle: { width: thickness, color: stops } },
        // Always shown: ECharts only keeps the arc while progress is on, and a
        // gauge that starts without a reading would throw when one arrives.
        // Without a reading the arc is transparent instead.
        progress: {
          show: true,
          width: thickness,
          itemStyle: { color: theme.color(input.color), opacity: input.value === null ? 0 : 1 },
        },
        pointer: { show: false },
        anchor: { show: false },
        axisTick: { show: false },
        splitLine: { show: false },
        axisLabel: { show: false },
        title: { show: false },
        detail: { show: false },
        data: [{ value: input.value === null ? input.min : Math.min(input.max, Math.max(input.min, input.value)) }],
      },
    ],
  } as ChartOption
}

/** The dashboard widget's gauge (see GaugeInput.look). */
function widgetGauge(theme: ChartTheme, input: GaugeInput): ChartOption {
  const thickness = input.thickness ?? 10
  const { start, end } = SWEEP.widget
  const aspect = gaugeAspect("widget")
  const radius = FILL * aspect * 100
  const center = ["50%", `${gaugeCentre("widget") * 100}%`]
  const value = input.value === null ? input.min : Math.min(input.max, Math.max(input.min, input.value))
  const color = theme.color(input.color)
  const transparent = "rgba(0, 0, 0, 0)"
  const ring: [number, string][] = input.bands.length
    ? input.bands.map((band) => [
        Math.min(1, Math.max(0, band.to)),
        band.neutral ? transparent : withAlpha(theme.color(band.color), 0.85),
      ])
    : [[1, transparent]]
  if (ring[ring.length - 1][0] < 1) ring.push([1, transparent])
  // A short wedge of colour at each limit across the ring and the track reads as a tick.
  const half = 0.006
  const limitColor = theme.color(input.limitColor ?? "var(--widget-limit)")
  const ticks: [number, string][] = []
  for (const at of [...(input.limits ?? [])].filter((f) => f > half && f < 1 - half).sort((a, b) => a - b)) {
    ticks.push([at - half, transparent], [at + half, limitColor])
  }
  ticks.push([1, transparent])
  const glow = theme.widget.glow
  const bare = {
    type: "gauge" as const,
    min: input.min,
    max: input.max,
    startAngle: start,
    endAngle: end,
    center,
    pointer: { show: false },
    anchor: { show: false },
    axisTick: { show: false },
    splitLine: { show: false },
    axisLabel: { show: false },
    title: { show: false },
    detail: { show: false },
    silent: true,
  }
  return {
    animation: !theme.reducedMotion,
    animationDurationUpdate: theme.reducedMotion ? 0 : 300,
    series: [
      // The bands, as a thin ring outside the track.
      {
        ...bare,
        radius: `${radius}%`,
        axisLine: { lineStyle: { width: 2, color: ring } },
        progress: { show: false },
        data: [{ value: input.min }],
      },
      // The track and the reading. Progress stays on (see gaugeOption); no reading hides the arc.
      {
        ...bare,
        radius: `${radius * 0.9}%`,
        axisLine: { roundCap: true, lineStyle: { width: thickness, color: [[1, theme.color("var(--widget-track)")]] } },
        progress: {
          show: true,
          roundCap: true,
          width: thickness,
          itemStyle: {
            color,
            opacity: input.value === null ? 0 : input.faded ? 0.45 : 1,
            ...(glow > 0 && !input.faded ? { shadowBlur: glow * 1.5, shadowColor: withAlpha(color, 0.55) } : {}),
          },
        },
        data: [{ value }],
      },
      // Limit ticks over the ring and the track.
      {
        ...bare,
        radius: `${radius + 1}%`,
        axisLine: { lineStyle: { width: Math.round(thickness * 1.9 + 4), color: ticks } },
        progress: { show: false },
        data: [{ value: input.min }],
      },
      // Each limit's value, just inside the track at its tick, so the ranges can be read.
      // A gauge of zero sweep starting at the tick puts its one label exactly there.
      ...(input.limits ?? []).flatMap((at, index) => {
        const label = input.limitLabels?.[index]
        if (!label || at <= 0 || at >= 1) return []
        const angle = start + (end - start) * at
        return [
          {
            ...bare,
            min: 0,
            max: 1,
            splitNumber: 1,
            startAngle: angle,
            endAngle: angle - 0.01,
            radius: `${radius * 0.9}%`,
            axisLine: { show: true, lineStyle: { width: thickness, opacity: 0 } },
            progress: { show: false },
            axisLabel: {
              show: true,
              distance: 4,
              color: theme.muted,
              fontFamily: theme.monoFamily,
              fontSize: Math.max(10, Math.min(14, Math.round(thickness * 0.75))),
              formatter: (value: number) => (value === 0 ? label : ""),
            },
            data: [{ value: 0 }],
          },
        ]
      }),
    ],
  } as ChartOption
}
