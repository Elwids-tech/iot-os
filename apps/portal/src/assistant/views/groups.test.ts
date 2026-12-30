import { describe, expect, it } from "vitest"
import type { AssistantGroupsDefinition, GroupFigures, GroupRow } from "@iot-os/api-client"
import { changeText, daysLabel, figureLabel, groupRows, groupsCsv, groupsQuery, partsOf, remarksOf, scaleOf, valueText } from "./groups"

const november = { from: "2026-11-01T00:00:00Z", to: "2026-12-01T00:00:00Z" }
const october = { from: "2026-10-01T00:00:00Z", to: "2026-11-01T00:00:00Z" }
const definition: AssistantGroupsDefinition = {
  within: [{ entity_uuid: "plant" }], by: "places", level: null, figure: "total", readings: ["energy"], limit: null, limit_assumed: false,
  count_together: [], compared: null, timed: true, draw: "bars",
}
const line = (n: number, value: number | null, more: Partial<GroupRow> = {}): GroupRow => ({
  place: { uuid: `line-${n}`, name: `Line ${n}`, path: `Plant/Line${n}` }, devices: value === null ? 0 : 2, value, ...(value !== null && { share_percent: 1 }), covered_percent: 100, ...more,
})
const answer = (groups: GroupRow[], more: Partial<GroupFigures> = {}): GroupFigures => ({
  figure: "total", unit: "kWh", ...november, groups, together: { devices: 6, value: groups.reduce((sum, one) => sum + (one.value ?? 0), 0) }, notes: [], ...more,
})

describe("groups below an answer", () => {
  it("asks again for what the answer was of, and nothing that was not said", () => {
    expect(groupsQuery(definition, november)).toEqual({ within: [{ entity_uuid: "plant" }], by: "places", figure: "total", readings: ["energy"], ...november })
    expect(groupsQuery({ ...definition, compared: october, limit: 5, level: "line" }, november, { entity_uuid: "line-1" })).toMatchObject({
      compared_from: october.from, compared_to: october.to, limit: 5, level: "line", opened: { entity_uuid: "line-1" },
    })
    // A figure of now is asked without a period.
    expect(groupsQuery({ ...definition, figure: "devices_now", readings: [], timed: false }, november)).toEqual({ within: [{ entity_uuid: "plant" }], by: "places", figure: "devices_now" })
  })

  it("shows where two of one name are, and what is in no group", () => {
    const rows = groupRows(answer([line(1, 5), line(2, 3), { ...line(1, 2), place: { uuid: "other", name: "Line 1", path: "Second/Line1" } }], { directly_here: { devices: 1, value: 1 } }))
    expect(rows.map(({ name, path }) => [name, path])).toEqual([["Line 1", "Plant/Line1"], ["Line 2", undefined], ["Line 1", "Second/Line1"], ["Directly at the place", undefined]])
    expect(rows.at(-1)).toMatchObject({ apart: true })
    expect(rows.at(-1)!.opens).toBeUndefined()
  })

  it("gives parts that add up to 100", () => {
    const three = answer([line(1, 1), line(2, 1), line(3, 1), line(4, null)])
    const { parts, texts } = partsOf(three, groupRows(three))!
    expect(parts.map(({ text }) => text)).toEqual(["33.4%", "33.3%", "33.3%"])
    expect(texts.has("line-4")).toBe(false)
    const many = answer(Array.from({ length: 11 }, (_, n) => line(n, 11 - n)))
    const drawn = partsOf(many, groupRows(many))!.parts
    expect(drawn).toHaveLength(9)
    expect(drawn.at(-1)).toMatchObject({ name: "Others" })
    expect(drawn.reduce((sum, { share }) => sum + share, 0)).toBeCloseTo(1)
  })

  it("has no doughnut of what is not one whole", () => {
    const average = answer([line(1, 5, { share_percent: undefined }), line(2, 3, { share_percent: undefined })])
    expect(partsOf(average, groupRows(average))).toBeNull()
    const twice = answer([line(1, 5), line(2, 3)], { together: undefined })
    expect(partsOf(twice, groupRows(twice))).toBeNull()
    const one = answer([line(1, 5), line(2, 0)])
    expect(partsOf(answer([line(1, 5)]), groupRows(answer([line(1, 5)])))).toBeNull()
    expect(partsOf(one, groupRows(one))!.parts.map(({ text }) => text)).toEqual(["100%", "0%"])
  })

  it("writes figures and changes in words", () => {
    expect(valueText({ devices: 2, value: 1200 }, "kWh")).toBe("1,200 kWh")
    expect(valueText({ devices: 2, value: 7200, value_text: "2 h" }, "s")).toBe("2 h")
    expect(valueText({ devices: 0, value: null }, "kWh")).toBe("No readings")
    expect(valueText({ devices: 5, online: 3, offline: 2 }, undefined)).toBe("2 of 5 offline")
    expect(changeText({ devices: 2, value: 5, difference: 1, difference_percent: 25 }, "kWh")).toBe("+1 kWh (+25%)")
    expect(changeText({ devices: 2, value: 5, difference: -2.5 }, "%")).toBe("-2.5 points")
    expect(changeText({ devices: 2, value: 5 }, "kWh")).toBeNull()
    expect(figureLabel("share:time_above", 40)).toBe("Share of time at or above 40")
    expect(figureLabel("time_in:true", null)).toBe("Time on")
  })

  it("writes whole days as days", () => {
    expect(daysLabel(november.from, november.to)).toBe("1 to 30 Nov 2026")
    expect(daysLabel("2026-10-31T18:30:00Z", "2026-11-30T18:30:00Z", "Asia/Colombo")).toBe("1 to 30 Nov 2026")
    expect(daysLabel("2026-11-03T00:00:00Z", "2026-11-04T00:00:00Z")).toBe("3 Nov 2026")
    expect(daysLabel("2026-10-05T00:00:00Z", "2026-11-04T00:00:00Z")).toBe("5 Oct to 3 Nov 2026")
    expect(daysLabel("2025-12-29T00:00:00Z", "2026-01-05T00:00:00Z")).toBe("29 Dec 2025 to 4 Jan 2026")
    expect(daysLabel("2026-11-03T06:00:00Z", "2026-11-03T14:00:00Z")).toContain("06:00")
  })

  it("draws bars from zero, for both periods", () => {
    expect(scaleOf(groupRows(answer([line(1, 5, { compared: 9 }), line(2, 3)])))).toEqual({ lowest: 0, highest: 9 })
    expect(scaleOf(groupRows(answer([line(1, -4), line(2, 3)])))).toEqual({ lowest: -4, highest: 3 })
  })

  it("says what is not in the figures", () => {
    const remarks = remarksOf(
      answer([line(1, 5)], {
        above_others: [{ devices: [{ uuid: "m", name: "Main" }], place: "Plant", value: 9, measured_below: 8, meters_below: 4 }],
        not_in_it: [{ why: "no_readings", devices: 3, names: ["A", "B"] }],
        groups_without_a_figure: { groups: 1, names: ["Line 9"] },
        notes: [{ code: "x", message: "A note." }],
      }),
    )
    expect(remarks).toEqual([
      "Not added: Main, 9 kWh. It measures what 4 others below it do, 8 kWh together.",
      "No readings in the period: A, B and 1 more.",
      "Nothing to show for Line 9.",
      "A note.",
    ])
  })

  it("is a file with plain numbers", () => {
    const one = answer([line(1, 5, { share_percent: 100 })])
    expect(groupsCsv(one, groupRows(one))).toEqual([
      ["group", "path", "devices", "value", "unit", "share_percent", "compared", "difference", "difference_percent", "covered_percent"],
      ["Line 1", "Plant/Line1", 2, 5, "kWh", 100, undefined, undefined, undefined, 100],
      ["Together", undefined, 6, 5, "kWh", undefined, undefined, undefined, undefined, undefined],
    ])
  })
})
