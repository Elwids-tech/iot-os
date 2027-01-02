import { describe, expect, it } from "vitest"
import { init, type ChartOption } from "./core"
import { inkOn, reportBarsOption, reportLinesOption, reportSharesOption, SHARE_COLORS } from "./report"
import type { ChartTheme } from "./theme"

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
  widget: { glow: 0, area: 0.2, bar: 0.7 },
  reducedMotion: false,
  color: (value) => value,
}
/** What a person sees: the drawing as SVG. */
function drawn(option: ChartOption) {
  const chart = init(null as never, undefined, { renderer: "svg", ssr: true, width: 700, height: 320 })
  chart.setOption(option)
  const svg = chart.renderToSVGString()
  chart.dispose()
  return svg
}
const texts = (svg: string) => [...svg.matchAll(/<text[^>]*>([^<]*)<\/text>/g)].map((match) => match[1])

describe("the charts of a report", () => {
  it("writes every percentage of a doughnut, however small the part", () => {
    const shares = [40, 24, 13, 8.5, 5, 4, 3, 1.5, 1]
    const svg = drawn(
      reportSharesOption(theme, {
        ring: true,
        parts: shares.map((share, i) => ({ name: `Machine ${i}`, text: `${share.toFixed(1)}%`, share: share / 100, color: SHARE_COLORS[i % 8] })),
      }),
    )
    for (const share of shares) expect(texts(svg)).toContain(`${share.toFixed(1)}%`)
  })

  it("uses the axis of the document and leaves a gap where there are no readings", () => {
    const option = reportBarsOption(theme, {
      axis: { lowest: 0, highest: 800, steps: [0, 200, 400, 600, 800] },
      slots: ["1", "2", "3"].map((day) => ({ label: `${day} Nov`, name: `${day} November` })),
      every: 1,
      series: [
        { name: "Line 1", color: "rgb(1, 2, 3)", compared: false, bars: [{ value: 0, cut: false }, null, { value: 640, cut: true }] },
        { name: "Line 1, October", color: "rgb(1, 2, 3)", compared: true, bars: [{ value: 500, cut: false }, null, null] },
      ],
      rules: [{ value: 533, label: "Target", limit: false }],
      since: { slot: 2, label: "From 3 November" },
      formatStep: String,
      formatValue: (value) => `${value} kWh`,
    }) as any
    expect(option.yAxis).toMatchObject({ min: 0, max: 800, interval: 200 })
    // A gap is no zero.
    expect(option.series[0].data[0].value).toBe(0)
    expect(option.series[0].data[1].value).toBe("-")
    expect(option.series[0].data[2].itemStyle.borderType).toBe("dashed")
    expect(option.series[1].data[0].itemStyle.borderWidth).toBe(1)
    expect(option.tooltip.formatter([{ dataIndex: 1 }])).toContain("No readings")
    expect(texts(drawn(option))).toEqual(expect.arrayContaining(["1 Nov", "800", "From 3 November"]))
  })

  it("draws lines over their period, broken where readings are missing", () => {
    const option = reportLinesOption(theme, {
      axis: { lowest: -30, highest: -10, steps: [-30, -20, -10] },
      length: 4000,
      ticks: [{ at: 0, label: "1 Nov" }, { at: 2000, label: "3 Nov" }],
      lines: [{ name: "Store 1", color: "rgb(1, 2, 3)", look: 0, compared: false, range: true, points: [[0, -20, -22, -18], [1000, null, null, null], [2000, -19, -20, -18]] }],
      rules: [{ value: -18, label: "Limit, −18 °C", limit: true }],
      since: null,
      formatStep: String,
      formatValue: (value) => `${value} °C`,
      formatTime: String,
    }) as any
    const line = option.series.find((series: { name: string }) => series.name === "Store 1")
    expect(line.connectNulls).toBe(false)
    expect(line.data[1]).toEqual([1000, null])
    expect(line.data).toHaveLength(3)
    expect(texts(drawn(option))).toEqual(expect.arrayContaining(["1 Nov", "3 Nov", "Limit, −18 °C", "-30"]))
  })

  it("chooses the ink that reads on a part", () => {
    expect(inkOn("#ffffff")).toBe("#14181f")
    expect(inkOn("#008a17")).toBe("#ffffff")
  })
})
