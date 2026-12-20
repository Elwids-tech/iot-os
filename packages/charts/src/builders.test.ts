import { describe, expect, it } from "vitest"
import { init } from "./core"
import { GAUGE_ASPECT, gaugeAspect, gaugeCentre, gaugeEndInset, gaugeLimitAnchor, gaugeOption, gaugeThickness, type GaugeInput } from "./gauge"
import type { ChartTheme } from "./theme"
import { timelineOption } from "./timeline"
import { mergeAreas, timeSeriesOption, type TimeLine } from "./timeSeries"

// Colours resolve to themselves so assertions read the tokens back.
const theme: ChartTheme = {
  foreground: "rgb(0, 0, 0)",
  muted: "rgb(100, 100, 100)",
  border: "rgb(200, 200, 200)",
  surface: "rgb(255, 255, 255)",
  popover: "rgb(255, 255, 255)",
  popoverForeground: "rgb(0, 0, 0)",
  fontFamily: "sans-serif",
  monoFamily: "monospace",
  radius: 4,
  widget: { glow: 6, area: 0.3, bar: 0.5 },
  reducedMotion: false,
  color: (value) => value,
}
const line = (key: string, extra: Partial<TimeLine> = {}): TimeLine => ({
  key,
  name: key,
  color: "rgb(1, 2, 3)",
  points: [
    { time: 1000, value: 1 },
    { time: 2000, value: null },
    { time: 3000, value: 3 },
  ],
  ...extra,
})
const format = { formatTick: String, formatTime: (t: number) => `t${t}`, formatValue: (v: number) => `${v} V` }

describe("timeSeriesOption", () => {
  it("keeps gaps, fades comparison lines and puts overlays on the first line only", () => {
    const option = timeSeriesOption(theme, {
      ...format,
      lines: [line("now"), line("previous", { ghost: true })],
      from: 0,
      to: 4000,
      thresholds: [{ value: 2, color: "rgb(9, 9, 9)", label: "High 2 V" }],
      bands: [{ from: 2, to: null, color: "rgb(9, 9, 9)" }],
      areas: [{ from: 1500, to: 2500, color: "rgb(8, 8, 8)" }],
      markers: [{ at: 2200, color: "rgb(7, 7, 7)" }],
    }) as any
    expect(option.xAxis).toMatchObject({ type: "time", min: 0, max: 4000 })
    expect(option.series[0].data).toEqual([[1000, 1], [2000, null], [3000, 3]])
    expect(option.series[0].connectNulls).toBe(false)
    expect(option.series[1].lineStyle).toMatchObject({ type: [4, 3], opacity: 0.55 })
    expect(option.series[1].markArea).toBeUndefined()
    const areas = option.series[0].markArea.data
    expect(areas[0]).toEqual([{ yAxis: 2, itemStyle: { color: "rgba(9, 9, 9, 0.08)" } }, { yAxis: Infinity }])
    expect(areas[1][0]).toMatchObject({ xAxis: 1500 })
    const lines = option.series[0].markLine.data
    expect(lines[0]).toMatchObject({ yAxis: 2, label: { show: true, formatter: "High 2 V" } })
    expect(lines[1]).toMatchObject({ xAxis: 2200 })
  })

  it("draws alert limits apart from thresholds and leaves the other overlays as they were", () => {
    const overlays = {
      thresholds: [{ value: 2, color: "rgb(9, 9, 9)", label: "High 2 V" }],
      bands: [{ from: 2, to: null, color: "rgb(9, 9, 9)" }],
      areas: [{ from: 1500, to: 2500, color: "rgb(8, 8, 8)" }],
      markers: [{ at: 2200, color: "rgb(7, 7, 7)" }],
    }
    const base = { ...format, lines: [line("now")], from: 0, to: 4000, ...overlays }
    const without = timeSeriesOption(theme, base) as any
    const option = timeSeriesOption(theme, {
      ...base,
      limits: [{ value: 2, label: "Pump safety > 2 V" }, { value: 1.5, label: "Pump safety clears < 1.5 V", clears: true }],
    }) as any
    const [threshold, raises, clears, marker] = option.series[0].markLine.data
    expect(threshold).toEqual(without.series[0].markLine.data[0])
    expect(marker).toEqual(without.series[0].markLine.data[1])
    expect(option.series[0].markArea).toEqual(without.series[0].markArea)
    expect(raises).toMatchObject({ yAxis: 2, label: { show: true, formatter: "Pump safety > 2 V", position: "insideStartTop" } })
    expect(clears).toMatchObject({ yAxis: 1.5, label: { formatter: "Pump safety clears < 1.5 V" } })
    // Told apart without colour: dash pattern and weight differ from a threshold and from each other, and the labels sit at opposite ends.
    expect(new Set([threshold, raises, clears].map((mark) => JSON.stringify(mark.lineStyle.type))).size).toBe(3)
    expect(raises.lineStyle.width).toBeGreaterThan(threshold.lineStyle.width)
    expect(threshold.label.position).not.toBe(raises.label.position)
    // The value axis follows the readings, never an overlay.
    expect(JSON.stringify(option.yAxis)).toBe(JSON.stringify(without.yAxis))
    expect(option.yAxis.min).toBeUndefined()
    expect(option.yAxis.max).toBeUndefined()
  })

  it("leaves a limit outside the readings off the plot without widening the axis", () => {
    const chart = init(null, undefined, { renderer: "svg", ssr: true, width: 400, height: 200 })
    try {
      const draw = (limits: { value: number; label: string }[]) => {
        chart.setOption(timeSeriesOption(theme, { ...format, lines: [line("now", { points: [{ time: 1000, value: 1 }, { time: 2000, value: 2 }, { time: 3000, value: 3 }] })], from: 0, to: 4000, limits }), { notMerge: true })
        const range = (chart as any).getModel().getComponent("yAxis", 0).axis.scale.getExtent()
        return { range, svg: chart.renderToSVGString() }
      }
      const inside = draw([{ value: 2, label: "Inside limit" }])
      const outside = draw([{ value: 500, label: "Far limit" }])
      expect(outside.range).toEqual(inside.range)
      expect(inside.svg).toContain("Inside limit")
      expect(outside.svg).not.toContain("Far limit")
    } finally {
      chart.dispose()
    }
  })

  it("lists every line in the tooltip and says when one has no sample", () => {
    const option = timeSeriesOption(theme, { ...format, lines: [line("L1"), line("L2")] }) as any
    const html: string = option.tooltip.formatter([
      { seriesIndex: 0, axisValue: 2000, value: [2000, 230.5] },
      { seriesIndex: 1, axisValue: 2000, value: [2000, null] },
    ])
    expect(html).toContain("t2000")
    expect(html).toContain("230.5 V")
    expect(html).toContain("No sample")
  })

  it("escapes names that come from user data", () => {
    const option = timeSeriesOption(theme, { ...format, lines: [line("<b>x</b>")] }) as any
    expect(option.tooltip.formatter([{ seriesIndex: 0, axisValue: 1, value: [1, 1] }])).toContain("&lt;b&gt;x&lt;/b&gt;")
  })

  it("draws a brush only when the chart is selectable", () => {
    expect((timeSeriesOption(theme, { ...format, lines: [line("a")] }) as any).brush).toBeUndefined()
    expect((timeSeriesOption(theme, { ...format, lines: [line("a")], selectable: true }) as any).brush).toMatchObject({
      xAxisIndex: 0,
      brushType: "lineX",
    })
  })
})

describe("timelineOption", () => {
  it("describes a segment with its span and duration", () => {
    const option = timelineOption(theme, {
      segments: [{ from: 0, to: 60000, color: "rgb(0, 128, 0)", label: "On", detail: "Revision 2" }],
      from: 0,
      to: 120000,
      formatTick: String,
      formatTime: (t) => `t${t}`,
      formatDuration: (ms) => `${ms / 1000} s`,
    }) as any
    const html: string = option.tooltip.formatter({ dataIndex: 0 })
    expect(html).toContain("On")
    expect(html).toContain("t0 to t60000")
    expect(html).toContain("60 s · Revision 2")
  })
})

describe("gaugeOption", () => {
  it("tints the track by band, clamps the value and hides the arc without a reading", () => {
    const option = gaugeOption(theme, {
      min: 0,
      max: 80,
      value: 95,
      color: "rgb(1, 1, 1)",
      bands: [
        { to: 0.8, color: "x", neutral: true },
        { to: 1, color: "rgb(200, 0, 0)" },
      ],
    }) as any
    expect(option.series[0].axisLine.lineStyle.color).toEqual([
      [0.8, "rgba(100, 100, 100, 0.18)"],
      [1, "rgba(200, 0, 0, 0.45)"],
    ])
    expect(option.series[0].data[0].value).toBe(80)
    const empty = (gaugeOption(theme, { min: 0, max: 1, value: null, color: "x", bands: [] }) as any).series[0]
    expect(empty.progress).toMatchObject({ show: true, itemStyle: { opacity: 0 } })
  })

  it("renders a reading that arrives after the gauge was drawn without one", () => {
    const chart = init(null, undefined, { renderer: "svg", ssr: true, width: 200, height: 120 })
    const input = (value: number | null): GaugeInput => ({ min: 0, max: 100, value, color: "rgb(1, 1, 1)", bands: [] })
    try {
      // The same sequence as a dashboard loading: no reading yet, then one.
      for (const value of [null, 42, null, 64]) {
        chart.setOption(gaugeOption(theme, input(value)), { notMerge: true })
        const arc = chart.renderToSVGString().split("\n").find((tag) => tag.includes('fill="rgb(1, 1, 1)"'))
        expect(arc).toBeDefined()
        expect(arc?.includes('fill-opacity="0"')).toBe(value === null)
      }
    } finally {
      chart.dispose()
    }
  })

  it("fills a box of GAUGE_ASPECT, so the arc scales with its panel", () => {
    const series = (gaugeOption(theme, { min: 0, max: 1, value: 0.5, color: "x", bands: [], thickness: 20 }) as any).series[0]
    const height = 200
    const width = GAUGE_ASPECT * height
    // ECharts reads the radius against half the shorter side.
    const radius = (Number.parseFloat(series.radius) / 100) * (height / 2)
    const centre = (Number.parseFloat(series.center[1]) / 100) * height
    expect(centre - radius).toBeGreaterThanOrEqual(0)
    expect(centre + radius * Math.sin((25 * Math.PI) / 180)).toBeLessThanOrEqual(height)
    expect(2 * radius).toBeLessThanOrEqual(width)
    expect(2 * radius).toBeGreaterThan(0.95 * width)
    expect(series.axisLine.lineStyle.width).toBe(20)
    expect(series.progress.width).toBe(20)
  })

  it("draws the widget look: bands as a ring, a round-capped arc, thin limit ticks and a glow", () => {
    const option = gaugeOption(theme, {
      look: "widget",
      min: 0,
      max: 100,
      value: 50,
      color: "rgb(1, 1, 1)",
      thickness: 10,
      bands: [
        { to: 0.8, color: "rgb(0, 200, 0)" },
        { to: 1, color: "rgb(200, 0, 0)" },
      ],
      limits: [0.8],
    }) as any
    const [ring, arc, tick] = option.series
    // One thin tick at the limit, from just outside the ring down to the track.
    expect(option.series).toHaveLength(3)
    expect(tick.startAngle).toBeCloseTo(225 - 270 * 0.8)
    expect(tick.splitLine).toMatchObject({ show: true, distance: 0, lineStyle: { width: 1 } })
    expect(Number.parseFloat(tick.radius)).toBeGreaterThan(Number.parseFloat(ring.radius))
    expect(Number.parseFloat(tick.radius) * (1 - Number.parseFloat(tick.splitLine.length) / 100)).toBeGreaterThan(Number.parseFloat(arc.radius))
    expect(ring.axisLine.lineStyle.color).toEqual([
      [0.8, "rgba(0, 200, 0, 0.85)"],
      [1, "rgba(200, 0, 0, 0.85)"],
    ])
    expect(ring.progress.show).toBe(false)
    expect(arc.progress).toMatchObject({ show: true, roundCap: true, width: 10 })
    expect(arc.progress.itemStyle).toMatchObject({ color: "rgb(1, 1, 1)", opacity: 1, shadowBlur: 9 })
    expect(Number.parseFloat(arc.radius)).toBeLessThan(Number.parseFloat(ring.radius))
    // Light themes draw no glow.
    const flat = gaugeOption({ ...theme, widget: { ...theme.widget, glow: 0 } }, { look: "widget", min: 0, max: 1, value: 1, color: "x", bands: [] }) as any
    expect(flat.series[1].progress.itemStyle.shadowBlur).toBeUndefined()
    // A stale reading keeps its range's colour, faded and without a glow.
    const stale = (gaugeOption(theme, { look: "widget", min: 0, max: 1, value: 1, color: "rgb(250, 180, 0)", bands: [], faded: true }) as any).series[1].progress.itemStyle
    expect(stale).toMatchObject({ color: "rgb(250, 180, 0)", opacity: 0.45 })
    expect(stale.shadowBlur).toBeUndefined()
    // Limits at the scale's ends get no tick.
    expect((gaugeOption(theme, { look: "widget", min: 0, max: 20, value: 9, color: "x", bands: [], limits: [0, 0.7, 0.85, 1] }) as any).series).toHaveLength(4)
  })

  it("puts the scale's end values under the widget arc's ends", () => {
    // The track's ends, as a share of the box's width from each side.
    const series = (gaugeOption(theme, { look: "widget", min: 0, max: 1, value: 0.5, color: "x", bands: [] }) as any).series[1]
    const track = (Number.parseFloat(series.radius) / 100 / gaugeAspect("widget")) / 2
    expect(gaugeEndInset()).toBeCloseTo(0.5 - track * Math.SQRT1_2)
    expect(gaugeEndInset()).toBeGreaterThan(0.15)
    expect(gaugeEndInset()).toBeLessThan(0.3)
  })

  it("places a limit's value outside the widget ring, away from the centre", () => {
    const ring = (gaugeOption(theme, { look: "widget", min: 0, max: 1, value: 0.5, color: "x", bands: [] }) as any).series[0]
    const radius = Number.parseFloat(ring.radius) / 100 / gaugeAspect("widget") / 2
    const aspect = gaugeAspect("widget")
    for (const at of [0.1, 0.5, 0.7, 0.9]) {
      const anchor = gaugeLimitAnchor(at)
      // In units of the box's width: further from the centre than the ring, and inside the box.
      const x = anchor.left - 0.5
      const y = (anchor.top - gaugeCentre("widget")) / aspect
      expect(Math.hypot(x, y)).toBeGreaterThan(radius)
      expect(Math.hypot(anchor.dx, anchor.dy)).toBeCloseTo(1)
      expect(anchor.top).toBeGreaterThan(0)
      expect(anchor.left).toBeGreaterThan(0)
      expect(anchor.left).toBeLessThan(1)
    }
    // Halfway up the scale is the top of the arc: straight above the centre.
    expect(gaugeLimitAnchor(0.5).left).toBeCloseTo(0.5)
    expect(gaugeLimitAnchor(0.5).dy).toBeCloseTo(-1)
  })

  it("fills a box of gaugeAspect('widget') with the widget look", () => {
    const series = (gaugeOption(theme, { look: "widget", min: 0, max: 1, value: 0.5, color: "x", bands: [] }) as any).series[0]
    const height = 200
    const width = gaugeAspect("widget") * height
    const radius = (Number.parseFloat(series.radius) / 100) * (height / 2)
    const centre = (Number.parseFloat(series.center[1]) / 100) * height
    expect(centre / height).toBeCloseTo(gaugeCentre("widget"))
    expect(centre - radius).toBeGreaterThanOrEqual(0)
    expect(centre + radius * Math.sin((45 * Math.PI) / 180)).toBeLessThanOrEqual(height)
    expect(2 * radius).toBeLessThanOrEqual(width)
  })

  it("thickens the arc in steps with the gauge's width", () => {
    expect(gaugeThickness(60)).toBe(8)
    expect(gaugeThickness(180)).toBe(10)
    expect(gaugeThickness(185)).toBe(10)
    expect(gaugeThickness(450)).toBe(25)
    expect(gaugeThickness(2000)).toBe(32)
  })
})

describe("timeSeriesOption widget look", () => {
  it("draws 2 px lines, a gradient under the first line only and mono axis labels", () => {
    const option = timeSeriesOption(theme, {
      ...format,
      look: "widget",
      lines: [line("first"), line("second"), line("previous", { ghost: true })],
    }) as any
    const [first, second, ghost] = option.series
    expect(first.lineStyle).toMatchObject({ width: 2, shadowBlur: 6 })
    expect(first.areaStyle.color.colorStops).toEqual([
      { offset: 0, color: "rgba(1, 2, 3, 0.3)" },
      { offset: 1, color: "rgba(1, 2, 3, 0)" },
    ])
    expect(second.areaStyle).toBeUndefined()
    expect(ghost.lineStyle).toMatchObject({ width: 1.25 })
    expect(ghost.lineStyle.shadowBlur).toBeUndefined()
    expect(option.yAxis.axisLabel.fontFamily).toBe("monospace")
  })

  it("leaves the plain look as it was", () => {
    const option = timeSeriesOption(theme, { ...format, lines: [line("first")] }) as any
    expect(option.series[0].lineStyle.width).toBe(1.75)
    expect(option.series[0].areaStyle).toBeUndefined()
    expect(option.yAxis.axisLabel.fontFamily).toBe("sans-serif")
  })
})

describe("mergeAreas", () => {
  it("joins overlapping ranges of one colour and keeps other colours apart", () => {
    expect(
      mergeAreas([
        { from: 30, to: 50, color: "a" },
        { from: 0, to: 10, color: "a" },
        { from: 5, to: 20, color: "a" },
        { from: 8, to: 12, color: "b" },
        { from: 20, to: 25, color: "a" },
      ]),
    ).toEqual([
      { from: 0, to: 25, color: "a" },
      { from: 8, to: 12, color: "b" },
      { from: 30, to: 50, color: "a" },
    ])
  })
})
