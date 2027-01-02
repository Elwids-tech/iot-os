import { describe, expect, it } from "vitest"
import type { DeviceProfileParameter, ReportDefinition, ReportMeasure } from "@iot-os/api-client"
import { comparisons, covered, datesProblem, daysIn, forAnother, forPeriods, lengthOf, figuresFor, fitted, freshId, kindOf, moved, newPage, notesOn, pagesLost, periodLabel, periodOf, periodsUntil, questionsIn, statesOf, textsToSend, today, unconfirmed, type MeasureFacts, momentIn, scheduleDays, shortMomentIn } from "./model"

const reading = (device: string) => ({ device_uuid: device, parameter_uuid: "p" })
const energy: ReportMeasure = { id: "m1", name: "Energy", readings: [reading("a"), reading("b")], limit: null, price: null }
const cold: ReportMeasure = { id: "m2", name: "Temperature", readings: [reading("c")], limit: { value: 5, set_by: "person" }, price: null }
const definition = (more: Partial<ReportDefinition> = {}): ReportDefinition => ({
  title: "Report", subtitle: null, audience: null, timezone: null, period: { unit: "month", comparison: "previous" },
  measures: [energy, cold], groups: [{ id: "g1", name: "North", device_uuids: ["a", "b"] }, { id: "g2", name: "South", device_uuids: ["c"] }],
  targets: [], pages: [{ id: "z", component: "about" }], ...more,
})
const counter: MeasureFacts = { kind: "counter", unit: "kWh", states: [] }
const number: MeasureFacts = { kind: "number", unit: "°C", states: [] }
const factsOf = (measure: ReportMeasure) => (measure.id === "m1" ? counter : number)

describe("longer periods", () => {
  it("finds quarters, years and chosen dates", () => {
    expect(periodOf("quarter", "2026-08-15")).toEqual({ starts_on: "2026-07-01", ends_on: "2026-09-30" })
    expect(periodOf("year", "2024-02-29")).toEqual({ starts_on: "2024-01-01", ends_on: "2024-12-31" })
    expect(periodOf("dates", "2026-12-29")).toEqual({ starts_on: "2026-12-16", ends_on: "2026-12-29" })
    expect(periodsUntil("quarter", "2027-01-05", 3).map(periodLabel)).toEqual(["January to March 2027", "October to December 2026", "July to September 2026"])
    expect(periodsUntil("year", "2027-01-05", 2).map(periodLabel)).toEqual(["2027", "2026"])
  })

  it("says what is wrong with chosen dates", () => {
    const wrong = (starts_on: string, ends_on: string) => datesProblem({ starts_on, ends_on }, "2026-12-30")
    expect(wrong("2026-11-03", "2026-11-16")).toBeNull()
    expect(wrong("2026-11-03", "")).toMatch(/both days/)
    expect(wrong("2026-11-16", "2026-11-03")).toMatch(/not before/)
    expect(wrong("2027-01-01", "2027-01-03")).toMatch(/not begun/)
    expect(wrong("2024-01-01", "2024-12-31")).toBeNull()
  })

  it("asks a target again only for another length", () => {
    const dates = { starts_on: "2026-11-03", ends_on: "2026-11-16" }
    const target = { measure: "energy", figure: "total", group: null, value: 1, better: "lower" as const, for: "dates" as const, for_days: 14 }
    expect(daysIn(dates)).toBe(14)
    expect(forAnother(target, "dates", dates)).toBe(false)
    expect(forAnother(target, "dates", { ...dates, ends_on: "2026-11-17" })).toBe(true)
    expect(forAnother({ ...target, for: "month" }, "quarter", dates)).toBe(true)
    expect([lengthOf("quarter", undefined), lengthOf("dates", 14), lengthOf("dates", 1)]).toEqual(["a quarter", "14 days", "1 day"])
  })

  it("keeps a step that can be read, and a year has no other year before", () => {
    const report = { period: { unit: "month", comparison: "year_before" }, targets: [], pages: [{ id: "p1", component: "trend", bucket: "1d" }, { id: "about", component: "about" }] } as unknown as ReportDefinition
    expect(forPeriods(report, "year")).toMatchObject({ period: { unit: "year", comparison: "previous" }, pages: [{ bucket: "1w" }, { id: "about" }] })
    expect(forPeriods(report, "quarter")).toMatchObject({ period: { comparison: "year_before" }, pages: [{ bucket: "1d" }, {}] })
    expect(comparisons("year").map((one) => one.value)).toEqual(["previous", "none"])
  })
})

describe("a report of one day", () => {
  const month = {
    period: { unit: "month", comparison: "previous" },
    targets: [
      { measure: "energy", figure: "total", group: null, value: 45000, better: "lower", for: "month" },
      { measure: "energy", figure: "per_day", group: null, value: 1500, better: "lower", for: "month" },
      { measure: "energy", figure: "highest_bucket", group: null, value: 2000, better: "lower", for: "month" },
    ],
    pages: [
      { id: "p1", component: "figures", items: ["total", "per_day", "cost"].map((figure) => ({ measure: "energy", figure, of: null, label: null })) },
      { id: "p2", component: "comparison", order_by: 0, columns: [{ measure: "energy", figure: "highest_bucket", label: null }] },
      { id: "p3", component: "trend", bucket: "1d" },
    ],
  } as unknown as ReportDefinition
  it("has no figure for each day, and is drawn by the hour", () => {
    expect(forPeriods(month, "day")).toMatchObject({
      period: { unit: "day", comparison: "week_before" },
      targets: [{ figure: "total", value: 1500, for: "day" }],
      pages: [{ items: [{ figure: "total" }, { figure: "cost" }] }, { order_by: null, columns: [{ figure: "total" }] }, { bucket: "1h" }],
    })
    expect(figuresFor(energy, counter, false, "day").map((one) => one.value)).toEqual(["total", "cost"])
  })
  it("stands beside the same weekday, and a month beside the month before", () => {
    expect(comparisons("day").map((one) => one.label)).toEqual(["The same weekday a week earlier", "The day before", "The same weekday a year earlier", "Nothing"])
    expect(forPeriods({ ...month, period: { unit: "day", comparison: "week_before" } }, "month").period).toEqual({ unit: "month", comparison: "previous" })
    expect(periodOf("day", "2026-11-30")).toEqual({ starts_on: "2026-11-30", ends_on: "2026-11-30" })
  })
})

describe("periods", () => {
  it("are whole months and weeks from Monday", () => {
    expect(periodOf("month", "2028-02-10")).toEqual({ starts_on: "2028-02-01", ends_on: "2028-02-29" })
    expect(periodOf("week", "2026-11-29")).toEqual({ starts_on: "2026-11-23", ends_on: "2026-11-29" })
    expect(periodOf("week", "2026-11-30")).toEqual({ starts_on: "2026-11-30", ends_on: "2026-12-06" })
    expect(periodsUntil("month", "2027-01-31", 3).map((one) => one.starts_on)).toEqual(["2027-01-01", "2026-12-01", "2026-11-01"])
  })
  it("have the names the pages use", () => {
    expect(periodLabel({ starts_on: "2026-11-01", ends_on: "2026-11-30" })).toBe("November 2026")
    expect(periodLabel({ starts_on: "2026-11-23", ends_on: "2026-11-29" })).toBe("23 to 29 November 2026")
    expect(periodLabel({ starts_on: "2026-11-30", ends_on: "2026-12-06" })).toBe("30 November to 6 December 2026")
    expect(periodLabel({ starts_on: "2026-12-28", ends_on: "2027-01-03" })).toBe("28 December 2026 to 3 January 2027")
    expect(periodLabel({ starts_on: "2026-11-05", ends_on: "2026-11-05" })).toBe("5 November 2026")
    expect(periodLabel({ starts_on: "2026-07-01", ends_on: "2026-09-30" })).toBe("July to September 2026")
    expect(periodLabel({ starts_on: "2026-01-01", ends_on: "2026-12-31" })).toBe("2026")
    expect(periodLabel({ starts_on: "2025-11-01", ends_on: "2026-10-31" })).toBe("1 November 2025 to 31 October 2026")
  })
  it("begin with today in the report's zone", () => {
    expect(today("Asia/Colombo", new Date("2026-11-30T19:00:00Z"))).toBe("2026-12-01")
  })
})

describe("readings", () => {
  const parameter = (more: object) => ({ kind: "telemetry", data_type: "number", format: null, counter: null, validation: null, display: null, ...more }) as unknown as DeviceProfileParameter
  it("are a number, a counter or a state", () => {
    expect(kindOf(parameter({}))).toBe("number")
    expect(kindOf(parameter({ kind: "counter" }))).toBe("counter")
    expect(kindOf(parameter({ data_type: "boolean" }))).toBe("state")
    expect(kindOf(parameter({ data_type: "string" }))).toBeNull()
  })
  it("have the states that are allowed or named", () => {
    expect(statesOf(parameter({ data_type: "enum", validation: { in: [{ var: "value" }, ["run", "stop"]] }, display: { states: [{ value: "run", label: "Running" }] } }))).toEqual([
      { value: "run", label: "Running" },
      { value: "stop", label: "stop" },
    ])
    expect(statesOf(parameter({ data_type: "boolean" })).map((state) => state.label)).toEqual(["On", "Off"])
  })
  it("offer what needs a limit or a price, and say so", () => {
    const of = (measure: ReportMeasure, facts: MeasureFacts, value: string) => figuresFor(measure, facts, false).find((one) => one.value === value)
    expect(of(energy, counter, "cost")).toMatchObject({ disabled: true, label: "Cost (set a price first)" })
    expect(of(cold, number, "time_above")).toMatchObject({ disabled: false, label: "Time above the limit" })
    expect(of({ ...cold, limit: null }, number, "time_above")?.disabled).toBe(true)
    expect(figuresFor(cold, number, true).some((one) => one.value === "average_above")).toBe(false)
  })
})

describe("a definition", () => {
  it("covers all devices, a group or one", () => {
    expect(covered(definition(), energy, null)).toEqual(["a", "b"])
    expect(covered(definition(), energy, { group: "g2" })).toEqual([])
    expect(covered(definition(), energy, { device: "b" })).toEqual(["b"])
  })
  it("gives new pages ids of their own, in the shape the API takes", () => {
    const pages = [newPage("figures", definition(), factsOf), newPage("trend", definition(), factsOf)]
    expect(pages[0]).toMatchObject({ component: "figures", items: [{ measure: "m1", figure: "total", of: null }] })
    expect(pages[0]!.id).not.toBe(pages[1]!.id)
    expect(freshId("p", [])).toMatch(/^[a-z0-9][a-z0-9_-]{0,31}$/)
  })
  it("adds no page that no measure fits", () => {
    expect(newPage("comparison", definition({ measures: [] }), factsOf)).toBeNull()
    expect(newPage("times", definition({ measures: [energy] }), factsOf)).toBeNull()
    expect(newPage("text", definition({ measures: [] }), factsOf)).toMatchObject({ component: "text" })
  })
  it("loses what points to a measure or group that is gone, and says which pages", () => {
    const before = definition({
      targets: [{ measure: "m2", figure: "average", group: null, value: 4, better: "lower", for: "month" }, { measure: "m1", figure: "total", group: "g1", value: 9, better: "lower", for: "month" }],
      pages: [
        { id: "p1", component: "trend", measure: "m2", series: [null], bucket: "1d", compared: false },
        { id: "p2", component: "figures", items: [{ measure: "m1", figure: "total", of: { group: "g1" }, label: null }, { measure: "m2", figure: "average", of: null, label: null }] },
        { id: "z", component: "about" },
      ],
    })
    const after = fitted({ ...before, measures: [energy] })
    expect(after.groups.map((group) => group.id)).toEqual(["g1"])
    expect(after.targets).toHaveLength(1)
    expect(after.pages[0]).toMatchObject({ id: "p2", items: [{ measure: "m1" }] })
    expect(pagesLost(before, after).map((page) => page.id)).toEqual(["p1"])
  })
  it("moves a page to its new place", () => {
    expect(moved(["a", "b", "c"], 0, 2)).toEqual(["b", "c", "a"])
  })
  it("sends words, and none for the last page or a page that is gone", () => {
    const text = (words: string) => ({ text: words, by: "platform" as const, based_on: null, unmatched: [] })
    const sent = textsToSend(
      { p1: { message: text("Less"), body: text("  ") }, z: { message: text("x"), body: null }, gone: { message: text("x"), body: null } },
      definition({ pages: [{ id: "p1", component: "text" }, { id: "z", component: "about" }] }),
    )
    expect(sent).toEqual({ p1: { message: { text: "Less" }, body: null } })
  })
})

describe("the notes behind a figure", () => {
  const notes = [
    { code: "low_coverage", message: "energy, 1", measures: ["energy"], devices: ["Meter 1"] },
    { code: "low_coverage", message: "energy, 2", measures: ["energy"], devices: ["Meter 2"] },
    { code: "low_coverage", message: "heat, 1", measures: ["heat"], devices: ["Meter 1"] },
    { code: "use_after_gap", message: "gap", measures: ["energy"], devices: ["Meter 1"] },
    { code: "alerts_muted", message: "of everything" },
  ]
  const of = (...given: [string[], string[], string[]]) => notesOn(notes, ...given).map((note) => note.message)

  it("are those of its reading, its devices and its marks", () => {
    expect(of(["low_coverage"], ["energy"], [])).toEqual(["energy, 1", "energy, 2"])
    expect(of(["low_coverage"], ["energy"], ["Meter 2"])).toEqual(["energy, 2"])
    expect(of(["low_coverage", "use_after_gap"], ["energy", "heat"], ["Meter 1"])).toEqual(["energy, 1", "heat, 1", "gap"])
    expect(of(["alerts_muted"], ["energy"], ["Meter 2"])).toEqual(["of everything"])
  })
})

describe("what an AI prepared", () => {
  it("counts what nobody has confirmed", () => {
    expect(unconfirmed(definition())).toBe(0)
    const measures: ReportMeasure[] = [{ ...energy, price: { amount: 0.2, currency: "EUR", set_by: "agent" } }, { ...cold, limit: { value: 5, set_by: "assistant" } }]
    const target = { measure: "m1", figure: "total", group: null, value: 5, better: "lower" as const, for: "month" as const }
    expect(unconfirmed(definition({ measures, targets: [target, { ...target, group: "g1", set_by: "agent" }] }))).toBe(3)
  })

  it("finds the questions of a text once each", () => {
    expect(questionsIn("It fell. [[Why?]] And [[ who\nknows? ]] [[Why?]]")).toEqual(["Why?", "who\nknows?"])
    expect(questionsIn("a [note] of 5")).toEqual([])
  })

  it("keeps the mark of a decision with the decision", () => {
    const pages: ReportDefinition["pages"] = [{ id: "p", component: "actions" }, { id: "z", component: "about" }]
    const texts = { p: { message: null, body: null, actions: [], decision: "Buy it", decision_by: "agent" as const } }
    expect(textsToSend(texts, definition({ pages })).p).toMatchObject({ decision: "Buy it", decision_by: "agent" })
    expect(textsToSend({ p: { ...texts.p, decision: " " } }, definition({ pages })).p).toEqual({ message: null, body: null, actions: [] })
  })
})

describe("when a report is prepared", () => {
  it("offers the days that fit its periods", () => {
    expect(scheduleDays("week").map((one) => one.value)).toEqual(["first_day"])
    expect(scheduleDays("quarter").map((one) => one.label)).toEqual(["On the first working day after the quarter", "On the first day after the quarter", "Before a meeting"])
    expect(scheduleDays("dates").map((one) => one.value)).toEqual(["first_working_day", "first_day"])
    expect(scheduleDays("day").map((one) => one.value)).toEqual(["every_day", "monday_to_friday"])
  })
  it("says a moment on the clock of the report", () => {
    expect(momentIn("2027-01-11T22:30:00+00:00", "Asia/Colombo")).toBe("Tuesday 12 January 2027 at 04:00")
    expect(shortMomentIn("2027-01-12T00:00:00+00:00", "Europe/London")).toBe("Tue 12 Jan, 00:00")
  })
})
