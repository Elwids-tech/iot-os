import { describe, expect, it } from "vitest"
import type { HistorySeries, StateHistory, StatusWidgetConfig } from "@iot-os/api-client"
import { TONE_BANDS } from "./model"
import {
  hasStat,
  numberDetail,
  numberSummary,
  shortScale,
  sizeWords,
  spanWords,
  stateDetail,
  stateStrip,
  statOf,
  trendLimit,
  trendPoints,
  withoutStat,
  withStat,
} from "./stat"

const at = (hour: number) => `2026-12-22T${String(hour).padStart(2, "0")}:00:00Z`
const series = (points: { at: string; value: number | null; min?: number; max?: number; count: number }[]) =>
  [{ points }] as unknown as HistorySeries[]
const states = (values: [unknown, number, number][], sampled = false) =>
  ({
    from: at(0),
    to: at(10),
    durations: [],
    sampled,
    timeline: values.map(([value, from, to]) => ({ from: at(from), to: at(to), value, known: value !== null, data_type: "boolean" })),
  }) as unknown as StateHistory

describe("settings", () => {
  it("keeps a default as the absent key", () => {
    const config = { sources: [] } as StatusWidgetConfig
    expect(statOf(config, "align")).toBe("left")
    const right = withStat(config, "align", "right")
    expect(right.align).toBe("right")
    expect("align" in withStat(right, "align", "left")).toBe(false)
    expect(hasStat({ ...config, trend: false })).toBe(true)
    expect(withoutStat({ ...right, trend: false })).toEqual(config)
    expect(right.align).toBe("right")
  })

  it("says why a chosen size is not used", () => {
    expect(sizeWords({ size: 36, chosen: 56, long: "Power on" })).toBe("“Power on” is too long at this size, so all values here use Large.")
    expect(sizeWords({ size: 28, chosen: 56 })).toContain("too short")
    expect(sizeWords({ size: 56 })).toContain("Automatic: Extra large")
  })
})

describe("shortScale", () => {
  it("moves a metric unit up and letters any other", () => {
    expect(shortScale(12480, "Wh")).toEqual({ factor: 1000, unit: "kWh", letter: "" })
    expect(shortScale(-2500, "kW")).toEqual({ factor: 1000, unit: "MW", letter: "" })
    expect(shortScale(12480, "L")).toEqual({ factor: 1000, unit: "L", letter: "K" })
    expect(shortScale(3_200_000, null)).toEqual({ factor: 1_000_000, unit: "", letter: "M" })
  })
  it("leaves small numbers alone", () => {
    expect(shortScale(999, "W")).toBeNull()
    expect(shortScale(Number.NaN, "W")).toBeNull()
  })
})

describe("the line under a number", () => {
  const summary = numberSummary(
    series([
      { at: at(1), value: 10, min: 8, max: 12, count: 1 },
      { at: at(2), value: null, count: 0 },
      { at: at(3), value: 20, min: 18, max: 25, count: 3 },
    ]),
  )
  const format = (value: number) => value.toFixed(1)
  it("weighs buckets by their readings and keeps their extremes", () => {
    expect(summary).toEqual({ low: 8, high: 25, average: 17.5, first: 10 })
    expect(numberSummary(series([{ at: at(1), value: null, count: 0 }]))).toBeNull()
  })
  it("says the range, change or average", () => {
    expect(numberDetail("range", summary, 20, "in 24 h", format)).toBe("Low 8.0 · high 25.0")
    expect(numberDetail("average", summary, 20, "in 24 h", format)).toBe("Average 17.5")
    expect(numberDetail("change", summary, 9.4, "in 24 h", format)).toBe("▼ 0.6 in 24 h")
    expect(numberDetail("change", summary, 10.04, "in 24 h", format)).toBe("No change in 24 h")
    expect(numberDetail("none", summary, 20, "in 24 h", format)).toBeNull()
    expect(numberDetail("range", null, 20, "in 24 h", format)).toBeNull()
  })
  it("names the time range", () => {
    expect(spanWords({ range: { mode: "relative", preset: "24h" } })).toBe("in 24 h")
    expect(spanWords({ range: { mode: "absolute", from: at(0), to: at(1) } })).toBe("in this period")
  })
})

describe("the line and strip of a state", () => {
  it("counts changes, and says when some may be missing", () => {
    expect(stateDetail("range", states([[true, 0, 4], [false, 4, 5], [true, 5, 10]]), true, "in 24 h")).toBe("Changed 2 times in 24 h")
    expect(stateDetail("range", states([[true, 0, 4], [false, 4, 10]]), false, "in 24 h")).toBe("Changed 1 time in 24 h")
    expect(stateDetail("change", states([[true, 0, 4], [false, 4, 10]], true), false, "in 24 h")).toBe("Changed 1+ times in 24 h")
    // The API writes booleans as 0/1 in places; an unknown gap is not a change.
    expect(stateDetail("range", states([[true, 0, 4], [null, 4, 5], [1, 5, 10]]), true, "in 24 h")).toBe("No change in 24 h")
  })
  it("gives the share of the known time", () => {
    expect(stateDetail("average", states([[true, 0, 6], [null, 6, 8], [false, 8, 10]]), true, "in 24 h")).toBe("75% of the time in 24 h")
  })
  it("draws on, and leaves off and unknown empty", () => {
    expect(stateStrip(states([[true, 0, 5], [null, 5, 6], [false, 6, 10]]), [])).toEqual([{ from: 0, to: 0.5, color: "var(--widget-series-1)" }])
  })
})

describe("the trend", () => {
  it("places readings by time and breaks at empty buckets", () => {
    expect(trendPoints({ from: at(0), to: at(10), series: series([{ at: at(5), value: 3, count: 1 }, { at: at(10), value: 9, count: 0 }]) })).toEqual([
      { x: 0.5, y: 3 },
      { x: 1, y: null },
    ])
  })
  it("draws the nearest boundary of an alarming band, whichever side alarms", () => {
    const source = {
      base: { color: TONE_BANDS.critical, label: "Critical" },
      thresholds: [{ value: 0, color: TONE_BANDS.good, label: "Normal" }, { value: 30, color: TONE_BANDS.critical, label: "Critical" }],
    }
    expect(trendLimit(source, 4)).toBe(0)
    expect(trendLimit(source, 28)).toBe(30)
    expect(trendLimit({ base: { color: TONE_BANDS.good, label: "Normal" }, thresholds: [] }, 4)).toBeNull()
  })
})
