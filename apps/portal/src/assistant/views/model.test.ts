import { describe, expect, it } from "vitest"
import type { AssistantComparisonDefinition, AssistantView, MeasurementComparison } from "@iot-os/api-client"
import { cardsOf, columnsOf, comparisonCsvRows, ofPeriods, queryOf, rowsOf } from "./model"

const week = { from: "2026-12-14T00:00:00Z", to: "2026-12-21T00:00:00Z" }
const series = [
  { device_uuid: "a", device_name: "Pump A", parameter_uuid: "p", label: "Power" },
  { device_uuid: "b", device_name: "Pump B", parameter_uuid: "q", label: "Power" },
]
const definition: AssistantComparisonDefinition = { series, limit: 8, limit_assumed: true, bucket: null }
const view = (id: string, more: object) =>
  ({ id, run_id: "r", title: "Power", created_at: week.to, period: week, kind: "panel", definition: null, ...more }) as AssistantView

const comparison = {
  kind: "number",
  unit: "kW",
  limit: 8,
  bucket: null,
  series: series.map((one, index) => ({
    device: { uuid: one.device_uuid, name: one.device_name },
    parameter: { uuid: one.parameter_uuid, name: one.label },
    ...week,
    timezone: "UTC",
    covered_percent: [100, 91.44][index],
    last_reading_at: null,
  })),
  figures: [
    { key: "average", unit: "kW", values: [6.2, 8.3], difference: 2.1, difference_percent: 33.9 },
    { key: "lowest", unit: "kW", values: [0.3, null], difference: null, difference_percent: null },
    { key: "time_above", unit: "s", values: [363600, 360000], texts: ["4 d 5 h", "4 d 4 h"], difference: -3600, difference_text: "-1 h", difference_percent: -1 },
    { key: "times_above", unit: null, values: [12, 12], difference: 0, difference_percent: 0 },
  ],
  notes: [],
} as MeasurementComparison

describe("the cards of a reply", () => {
  it("puts a comparison's table under its chart, and leaves the rest apart", () => {
    const table = view("2", { kind: "comparison" })
    expect(cardsOf([view("1", {}), table]).map((card) => [card.id, card.comparison?.id])).toEqual([["1", "2"]])
    // Charts for each period do not cover what the table does.
    const other = { from: "2026-12-07T00:00:00Z", to: week.from }
    expect(cardsOf([view("1", { period: other }), table])).toHaveLength(2)
    expect(cardsOf([view("1", { title: "Pressure" }), table])).toHaveLength(2)
    expect(cardsOf([view("1", {}), table, view("3", { kind: "comparison" })])).toHaveLength(2)
  })
})

describe("a comparison", () => {
  it("asks for the card's period, or each reading's own", () => {
    expect(queryOf(definition, week, { limit: 5, bucket: null })).toEqual({
      series: [
        { device_uuid: "a", parameter_uuid: "p", ...week },
        { device_uuid: "b", parameter_uuid: "q", ...week },
      ],
      limit: 5,
    })
    const before = { from: "2026-12-07T00:00:00Z", to: week.from }
    const periods = { ...definition, limit: null, series: [{ ...series[0], ...before }, { ...series[0], ...week }] }
    expect(ofPeriods(definition)).toBe(false)
    expect(ofPeriods(periods)).toBe(true)
    expect(queryOf(periods, week, { limit: null, bucket: "1d" })).toEqual({
      series: [
        { device_uuid: "a", parameter_uuid: "p", ...before },
        { device_uuid: "a", parameter_uuid: "p", ...week },
      ],
      bucket: "1d",
    })
  })

  it("names its columns by what differs", () => {
    expect(columnsOf(definition, ["red"]).map((one) => [one.name, one.detail, one.color])).toEqual([
      ["Pump A", undefined, "red"],
      ["Pump B", undefined, undefined],
    ])
    const readings = [series[0], { ...series[0], parameter_uuid: "x", label: "Standby power" }]
    expect(columnsOf({ ...definition, series: readings }).map((one) => one.name)).toEqual(["Power", "Standby power"])
    expect(columnsOf({ ...definition, series: [series[0], readings[1], series[1]] })[1]).toMatchObject({ name: "Pump A", detail: "Standby power" })
  })

  it("writes the figures it was given, with the limit they were split at", () => {
    const rows = rowsOf(comparison)
    expect(rows.map((row) => [row.label, ...row.values, row.difference, row.share])).toEqual([
      ["Average of readings", "6.2 kW", "8.3 kW", "+2.1 kW", "+34%"],
      ["Lowest", "0.3 kW", null, null, null],
      ["Time at or above 8 kW", "4 d 5 h", "4 d 4 h", "-1 h", "-1.0%"],
      ["Times it rose to 8 kW", "12", "12", "0", "0.0%"],
      ["Period with readings", "100%", "91.4%", undefined, undefined],
    ])
  })

  it("downloads plain numbers", () => {
    const rows = comparisonCsvRows(comparison, columnsOf(definition))
    expect(rows[0]).toEqual(["figure", "unit", "Pump A", "Pump B", "difference", "difference_percent"])
    expect(rows[3]).toEqual(["Time at or above 8 kW", "s", 363600, 360000, -3600, -1])
    expect(rows.at(-1)).toEqual(["Period with readings", "%", 100, 91.44, null, null])
  })
})
