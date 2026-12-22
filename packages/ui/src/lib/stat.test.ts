import { describe, expect, it } from "vitest"
import { statColumns, statEms, statFit, trendPaths } from "./stat"

const reading = statEms("−19.3", false, "°C")
const want = { ems: reading, detail: true, trend: true }

describe("statFit", () => {
  it("draws the name, value, line and trend when there is room", () => {
    expect(statFit({ width: 260, height: 150 }, want)).toMatchObject({ size: 36, detail: true, trend: { place: "below" } })
    expect(statFit({ width: 620, height: 200 }, want).size).toBe(56)
  })

  it("drops the trend first, then the line, and keeps the value readable", () => {
    expect(statFit({ width: 200, height: 96 }, want)).toMatchObject({ size: 36, detail: true, trend: null })
    // Two readings of devices with their names, on a panel of the usual height.
    expect(statFit({ width: 157, height: 128 }, { ...want, ems: statEms("13.2", false, "L/min"), device: true })).toMatchObject({ size: 28, trend: { height: 27 } })
    expect(statFit({ width: 190, height: 68 }, want)).toEqual({ size: 28, detail: false, trend: null })
    expect(statFit({ width: 60, height: 30 }, want)).toEqual({ size: 20, detail: false, trend: null })
  })

  it("grows further on a large panel only when it chooses the size itself", () => {
    expect(statFit({ width: 900, height: 420 }, want).size).toBe(112)
    expect(statFit({ width: 900, height: 420 }, { ...want, size: 56 }).size).toBe(56)
  })

  it("keeps a chosen size over the parts, and steps down when the widest value is too long", () => {
    expect(statFit({ width: 260, height: 110 }, { ...want, size: 56 })).toMatchObject({ size: 56, trend: null })
    expect(statFit({ width: 260, height: 200 }, { ...want, size: 56, ems: statEms("Power on", true, "") }).size).toBe(36)
  })

  it("puts the trend beside the value in a wide, short tile, and never when the value is at the side", () => {
    const wide = { width: 300, height: 88 }
    expect(statFit(wide, { ...want, beside: { nameLength: 14 } }).trend).toMatchObject({ place: "beside" })
    expect(statFit(wide, { ...want, beside: { nameLength: 14 }, side: true }).trend?.place).not.toBe("beside")
  })

  it("never lets the parts it keeps grow past the tile", () => {
    for (let height = 40; height <= 400; height += 7)
      for (const side of [false, true]) {
        const fit = statFit({ width: 300, height }, { ...want, side })
        const trend = fit.trend?.place === "below" ? fit.trend.height : 0
        const text = 14 + (side ? Math.max(16 + (fit.detail ? 18 : 0), fit.size * 1.15) : 18 + (fit.detail ? 18 : 0) + fit.size * 1.15)
        if (height >= 56) expect(text + trend).toBeLessThanOrEqual(height + 1)
      }
  })
})

describe("statColumns", () => {
  it("fills its rows evenly and never adds one", () => {
    expect(statColumns(4, 470)).toBe(2)
    expect(statColumns(4, 700)).toBe(4)
    expect(statColumns(5, 620)).toBe(3)
    expect(statColumns(6, 620)).toBe(3)
    expect(statColumns(1, 900)).toBe(1)
    expect(statColumns(3, 100)).toBe(1)
  })
})

describe("statEms", () => {
  it("counts a unit only where it is drawn beside the value", () => {
    expect(statEms("12.1", false, "V", "hidden")).toBe(statEms("12.1", false, ""))
    expect(statEms("12.1", false, "V", "name")).toBe(statEms("12.1", false, ""))
    expect(statEms("12.1", false, "kWh", "full")).toBeGreaterThan(statEms("12.1", false, "kWh", "small"))
  })
})

describe("trendPaths", () => {
  const line = (values: (number | null)[]) => values.map((y, index) => ({ x: index / (values.length - 1), y }))
  const heights = (path: string) => [...path.matchAll(/[ML]\S+ (\S+?)(?=[LMZ]|$)/g)].map((match) => Number(match[1]))

  it("draws a value that barely moves nearly flat", () => {
    const flat = heights(trendPaths(line([12.1, 12.12, 12.09]))!.line)
    expect(Math.max(...flat) - Math.min(...flat)).toBeLessThan(15)
    const moving = heights(trendPaths(line([20, 25, 21]))!.line)
    expect(Math.max(...moving) - Math.min(...moving)).toBeGreaterThan(80)
  })

  it("breaks the line where nothing was reported", () => {
    const paths = trendPaths(line([1, 2, null, 3, 4]))!
    expect(paths.line.match(/M/g)).toHaveLength(2)
    expect(paths.area.match(/Z/g)).toHaveLength(2)
  })

  it("draws a limit that is near the readings and leaves out one that is far", () => {
    expect(trendPaths(line([-21, -18]), -15)!.limit).not.toBeNull()
    expect(trendPaths(line([-21, -18]), 40)!.limit).toBeNull()
  })

  it("needs two readings", () => {
    expect(trendPaths(line([1, null]))).toBeNull()
    expect(trendPaths([])).toBeNull()
  })
})
