import { describe, expect, it } from "vitest"
import type { CounterIncrease } from "@iot-os/api-client"
import { consumptionModel, largestFirst, togetherModel, zoneNote } from "./consumption"
import type { ConsumptionData } from "./panelData"

const data = (
  timezone: string,
  from: string,
  to: string,
  bucket: ConsumptionData["bucket"],
  points: Partial<CounterIncrease["points"][number]>[],
): ConsumptionData => ({
  from: Date.parse(from),
  to: Date.parse(to),
  bucket,
  coarsened: false,
  increase: {
    from,
    to,
    bucket,
    timezone,
    unit: "kWh",
    points: points.map((p) => ({ at: "", increase: 0, samples: 1, resets: 0, partial: false, ...p })),
  },
})

describe("consumption model", () => {
  it("keeps days without readings empty and counts totals and resets", () => {
    const model = consumptionModel(
      [
        data("UTC", "2026-10-07T00:00:00Z", "2026-10-10T00:00:00Z", "1d", [
          { at: "2026-10-07T00:00:00Z", increase: 12 },
          { at: "2026-10-09T00:00:00Z", increase: 5, resets: 1, partial: true },
        ]),
      ],
      { period: "dashboard", viewerZone: "UTC" },
    )!
    expect(model.categories.map((c) => c.key)).toEqual(["2026-10-07", "2026-10-08", "2026-10-09"])
    expect(model.series[0]!.values.map((v) => v?.value ?? null)).toEqual([12, null, 5])
    expect(model.series[0]!.total).toBe(17)
    expect(model.series[0]!.resets).toBe(1)
    expect(model.series[0]!.values[2]!.partial).toBe(true)
  })

  it("aligns days by each site's calendar date", () => {
    // Vancouver's Oct 9 starts at 07:00 UTC, Toronto's at 04:00 UTC: one bar group.
    const model = consumptionModel(
      [
        data("America/Vancouver", "2026-10-09T07:00:00Z", "2026-10-10T07:00:00Z", "1d", [{ at: "2026-10-09T07:00:00Z", increase: 3 }]),
        data("America/Toronto", "2026-10-09T04:00:00Z", "2026-10-10T04:00:00Z", "1d", [{ at: "2026-10-09T04:00:00Z", increase: 4 }]),
      ],
      { period: "today", viewerZone: "UTC" },
    )!
    expect(model.categories.map((c) => c.key)).toEqual(["2026-10-09"])
    expect(model.series.map((s) => s!.values[0]!.value)).toEqual([3, 4])
    expect(zoneNote(model, "today", "UTC")).toBe("Days start at midnight in each device's site time zone.")
  })

  it("explains the zone for days, and for hours only when a calendar period uses another zone", () => {
    const daily = consumptionModel([data("America/St_Johns", "2026-10-09T02:30:00Z", "2026-10-10T02:30:00Z", "1d", [])], { period: "dashboard", viewerZone: "UTC" })!
    expect(zoneNote(daily, "dashboard", "UTC")).toBe("Days start at midnight, America/St Johns time.")
    expect(daily.hasData).toBe(false)
    const hourly = consumptionModel([data("America/Regina", "2026-10-10T06:00:00Z", "2026-10-11T06:00:00Z", "1h", [])], { period: "today", viewerZone: "UTC" })!
    expect(hourly.categories).toHaveLength(24)
    expect(zoneNote(hourly, "today", "UTC")).toBe("Hours in America/Regina time.")
    expect(zoneNote(hourly, "dashboard", "UTC")).toBeNull()
  })
})

describe("counters added up", () => {
  const day = (at: string, increase: number) => ({ at, increase })
  const model = consumptionModel(
    [
      data("UTC", "2026-10-07T00:00:00Z", "2026-10-10T00:00:00Z", "1d", [day("2026-10-07T00:00:00Z", 12), day("2026-10-09T00:00:00Z", 5)]),
      data("UTC", "2026-10-07T00:00:00Z", "2026-10-10T00:00:00Z", "1d", [day("2026-10-07T00:00:00Z", 3), day("2026-10-09T00:00:00Z", 0)]),
      data("UTC", "2026-10-07T00:00:00Z", "2026-10-10T00:00:00Z", "1d", []),
      undefined,
    ],
    { period: "dashboard", viewerZone: "UTC" },
  )!

  it("totals each bar and the whole range, and says which counters are in it", () => {
    const together = togetherModel(model)
    expect(together.total).toBe(20)
    // A day without any reading has no total: it is not zero.
    expect(together.bars.map((bar) => bar.total)).toEqual([15, null, 5])
    expect(together.counted).toEqual([true, true, false, false])
  })

  it("rounds the part that is drawn on top, past a counter that used nothing", () => {
    expect(togetherModel(model).bars.map((bar) => bar.top)).toEqual([1, -1, 0])
  })

  it("lists the largest first and those without a figure last", () => {
    expect(largestFirst([3, null, 12, 3, undefined, 0])).toEqual([2, 0, 3, 5, 1, 4])
  })
})
