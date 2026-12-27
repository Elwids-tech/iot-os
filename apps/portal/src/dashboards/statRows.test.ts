import { describe, expect, it } from "vitest"
import type { DashboardSource, StatRow, StatusWidgetConfig } from "@iot-os/api-client"
import { newWidget, widgetError } from "./model"
import { breakRow, moveInRows, removeFromRows, sayOfRow, startsRow, statRows, withLayout } from "./statRows"

const source = (label: string, row?: number) => ({ device_uuid: "d", parameter_uuid: label, label, precision: null, base: { label: "Current", color: "#64748b" }, thresholds: [], ...(row ? { row } : {}) }) as unknown as DashboardSource
const inRows = (sources: DashboardSource[], rows?: StatRow[]): StatusWidgetConfig => ({ layout: "rows", sources, ...(rows ? { rows } : {}) })
const shape = (config: StatusWidgetConfig) => statRows(config).map((row) => row.sources.map((one) => one.label).join(""))

describe("readings in rows", () => {
  const two = [source("a", 1), source("b", 1), source("c", 2), source("d", 2)]

  it("puts a reading without a row beside the one before it", () => {
    expect(shape(inRows([source("a"), source("b", 3), source("c")]))).toEqual(["a", "bc"])
  })
  it("starts a new row at a reading, and joins it to the row above again", () => {
    const split = breakRow(inRows(two), 1)
    expect(shape(split)).toEqual(["a", "b", "cd"])
    expect(split.sources.map((one) => one.row)).toEqual([1, 2, 3, 3])
    expect(startsRow(split.sources, 1)).toBe(true)
    expect(shape(breakRow(split, 1))).toEqual(["ab", "cd"])
  })
  it("moves a reading across rows without changing the rows", () => {
    expect(shape(inRows(moveInRows(two, 1, 1)))).toEqual(["ac", "bd"])
  })
  it("closes the gap an emptied row leaves", () => {
    expect(removeFromRows(inRows([source("a", 1), source("b", 2), source("c", 3)]), 1).sources.map((one) => one.row)).toEqual([1, 2])
  })
  it("keeps a row's name and bars with its readings", () => {
    const named = sayOfRow(sayOfRow(inRows(two), 1, { label: "Return" }), 1, { bar: true })
    expect(named.rows).toEqual([{ bar: false }, { label: "Return", bar: true }])
    expect(breakRow(named, 1).rows).toEqual([{ bar: false }, { bar: false }, { label: "Return", bar: true }])
    expect(removeFromRows(removeFromRows(named, 0), 0).rows).toEqual([{ label: "Return", bar: true }])
    expect(sayOfRow(sayOfRow(named, 1, { label: "" }), 1, { bar: false })).not.toHaveProperty("rows")
    expect(withLayout(named, "cells")).not.toHaveProperty("rows")
  })
  it("fills rows of four and forgets them again as tiles", () => {
    const rows = withLayout({ sources: ["a", "b", "c", "d", "e"].map((label) => source(label)), preset: "energy_meter", compare_limit: 5 }, "rows")
    expect(rows).toMatchObject({ layout: "rows" })
    expect(rows).not.toHaveProperty("preset")
    expect(shape(rows)).toEqual(["abcd", "e"])
    expect(withLayout(rows, "cells")).toEqual({ sources: ["a", "b", "c", "d", "e"].map((label) => source(label)) })
  })
  it("says when a row is full", () => {
    const widget = newWidget("status")
    const full = Array.from({ length: 9 }, (_, index) => source(String(index), 1))
    expect(widgetError({ ...widget, config: { layout: "rows", sources: full } })).toBe("A row holds up to 8 readings. Start a new row.")
    expect(widgetError({ ...widget, config: breakRow(inRows(full), 4) })).toBeNull()
    expect(widgetError({ ...widget, config: { layout: "rows", sources: full.map((one, index) => ({ ...one, row: index + 1 })) } })).toBe("A panel holds up to 8 rows.")
    expect(widgetError({ ...widget, config: { preset: "energy_meter", sources: [] } })).toBe("Choose the device this card shows.")
    expect(widgetError({ ...widget, config: { preset: "energy_meter", compare_limit: NaN, sources: [source("a")] } })).toBe("The limit must be more than 0 and at most 100 percent.")
  })
})
