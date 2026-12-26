import { describe, expect, it } from "vitest"
import units from "../../../../contracts/units/v1/units.json"
import type { DeviceProfileParameter, HistorySeries, Measurement } from "@iot-os/api-client"
import { findingWords, groupState, lastedSince } from "./compare"
import { decimalsFor, presetCard, stateNow, type CardInput } from "./presetCard"
import { findReadings, listed, PRESETS, QUANTITIES, type PresetDefinition } from "./presets"
import type { ConsumptionData } from "./panelData"

const NOW = Date.parse("2026-12-14T03:40:00Z")
const DAY = 86_400_000
const MINUTE = 60_000
const preset = PRESETS.energy_meter
const rule = preset.comparison!
const state = (values: number[], limit: number) => groupState(values, limit, rule)
const find = (list: DeviceProfileParameter[]) => findReadings(preset, list)
// Names that say nothing: the card must find its readings by their marks.
let next = 0
const parameter = (uuid: string, unit: string, display: object | null, kind = "measurement") =>
  ({ uuid, key: `register_${++next}`, label: `Register ${next}`, kind, data_type: "number", unit, display }) as unknown as DeviceProfileParameter
const parameters = [
  parameter("energy_total", "kWh", { role: "total" }, "counter"),
  ...[1, 2, 3].map((n) => parameter(`current_l${n}`, "A", { group: `L${n}` })),
  ...[1, 2, 3].map((n) => parameter(`voltage_l${n}`, "V", { group: `L${n}` })),
]
const reading = (uuid: string, value: number, more: Partial<Measurement> = {}) =>
  ({ parameter_uuid: uuid, value, unit: parameters.find((one) => one.uuid === uuid)?.unit ?? null, quality: "good", received_at: new Date(NOW - 5000).toISOString(), ...more }) as Measurement
const readingsOf = (amps: number[], volts = [230, 230, 230], more: Partial<Measurement> = {}) => [
  reading("energy_total", 20_000_000, more),
  ...amps.map((value, index) => reading(`current_l${index + 1}`, value, more)),
  ...volts.map((value, index) => reading(`voltage_l${index + 1}`, value, more)),
]
const usage = (...increase: number[]) =>
  ({ increase: { unit: "kWh", timezone: "UTC", points: increase.map((one) => ({ at: "2026-12-14T00:00:00Z", increase: one, samples: 1, resets: 0, partial: false })) } }) as unknown as ConsumptionData
/** Currents every `step` minutes over the last day; `at` gives them by how many minutes ago. */
function history(at: (ago: number) => number[], step = 3, until = DAY / MINUTE) {
  const series = [0, 1, 2].map((phase) => [
    { unit: "A", points: Array.from({ length: Math.floor(until / step) + 1 }, (_, index) => until - index * step).map((ago) => ({ at: new Date(NOW - ago * MINUTE).toISOString(), value: at(ago)[phase], count: 1 })) },
  ]) as unknown as HistorySeries[][]
  return { from: new Date(NOW - DAY).toISOString(), series }
}
const card = (more: Partial<CardInput> = {}) =>
  presetCard({ preset, found: find(parameters)!, readings: readingsOf([2000, 2040, 1960]), presence: "online", today: usage(50_000, 10_000), month: usage(900_000), now: NOW, timezone: "utc", ...more })
const row = (one: ReturnType<typeof card>, label: string) => one.rows.find((row) => row.label === label)!.cells
const values = (one: ReturnType<typeof card>, label: string) => row(one, label).map((cell) => cell.value)
const marked = (one: ReturnType<typeof card>) => one.columns!.map((column) => column.marked)

describe("the readings a preset finds", () => {
  const uuids = (list: DeviceProfileParameter[]) => { const found = find(list); return found && listed(found).map((one) => one.uuid) }
  it("are found by the profile's marks and units, whatever they are called", () => {
    expect(uuids(parameters)).toEqual(parameters.map((one) => one.uuid))
    expect(uuids([...parameters.slice(4), ...parameters.slice(0, 4)])).toEqual(parameters.map((one) => one.uuid))
  })
  it("are never guessed: not from names, nor between two marked as the same one", () => {
    expect(find(parameters.map((one, index) => ({ ...one, display: null, label: `Current L${index}` })))).toBeNull()
    expect(find([...parameters, parameter("other", "A", { group: "L2" })])).toBeNull()
    expect(find([...parameters, parameter("other", "kWh", { role: "total" }, "counter")])).toBeNull()
    // A phase with a voltage and no current was forgotten; two phases would be a wrong answer.
    expect(find(parameters.filter((one) => one.uuid !== "current_l2"))).toBeNull()
    // Another unit or kind is another reading, so it does no harm.
    expect(uuids([...parameters, parameter("power", "kW", { role: "total" }), parameter("temperature", "°C", { group: "L1" })])).toHaveLength(7)
  })
  it("name their groups themselves", () => {
    const two = [parameter("a", "A", { group: "Phase R" }), parameter("b", "A", { group: "Phase S" })]
    const card = presetCard({ preset, found: find(two)!, readings: [reading("a", 10, { unit: "A" }), reading("b", 6, { unit: "A" })], now: NOW, timezone: "utc" })
    expect(card.columns!.map((one) => one.name)).toEqual(["Phase R", "Phase S"])
  })
  it("measure what the unit catalogue says they do", () => {
    for (const [quantity, factors] of Object.entries(QUANTITIES))
      expect(Object.entries(factors).map(([symbol, factor]) => [symbol, expect.closeTo(factor, 5)]), quantity).toEqual(
        units.units.filter((one) => one.quantity === quantity).map((one) => [one.symbol, one.factor]),
      )
  })
})

describe("a smaller meter", () => {
  it("without voltages has no voltage row and no apparent power, instead of dashes", () => {
    const only = card({ found: find(parameters.filter((one) => one.uuid.startsWith("current")))! })
    expect(only.rows.map((one) => one.label)).toEqual(["Current"])
    expect(only.finding?.head).toBe("Phases are even, within 2%")
    expect(only.figures).toEqual([])
    expect(only.headline?.value).toBeNull()
    expect(only.total).toBe("No energy total marked")
  })
  it("of one phase has one column and compares nothing", () => {
    for (const mark of [{ role: "total" }, { group: "L1" }]) {
      const single = [parameters[0], parameter("current_l1", "A", mark), parameter("voltage_l1", "V", mark)]
      const one = card({ found: find(single)!, readings: readingsOf([15], [230]) })
      expect(one.columns).toEqual([{ name: "group" in mark ? "L1" : "", marked: false }])
      expect(one.rows).toEqual([
        { label: "Current", cells: [{ value: "15.0", unit: "A", old: false }] },
        { label: "Voltage", cells: [{ value: "230", unit: "V", old: false }] },
      ])
      expect(one.finding).toBeNull()
      expect(one.figures![0]).toEqual({ label: "Apparent power now", value: "3.45", unit: "kVA" })
      expect(card({ found: find(single)!, readings: readingsOf([0], [230]) }).finding?.head).toBe("No load. The meter is reporting.")
    }
  })
  it("compares two phases", () => {
    const two = parameters.filter((one) => !one.uuid.endsWith("l3"))
    expect(card({ found: find(two)!, readings: readingsOf([40, 0], [230, 230]) }).finding).toMatchObject({ head: "L2 has no current", sub: "While L1 carries load" })
  })
})

it("another preset is only another definition", () => {
  // Pumps with a flow in amps' place: no counter, no figures, words of its own.
  const pumps: PresetDefinition = {
    ...preset,
    use: undefined,
    figures: [],
    rows: [{ label: "Motor", quantity: "current", bar: true }],
    comparison: { ...rule, words: { ...rule.words, missing: "{name} is not running", whileOthers: "{others} run", whileOne: "{others} runs" } },
  }
  const list = ["Pump 1", "Pump 2", "Pump 3"].map((group, index) => parameter(`current_l${index + 1}`, "A", { group }))
  const drawn = presetCard({ preset: pumps, found: findReadings(pumps, list)!, readings: readingsOf([20, 0, 20], []), presence: "online", now: NOW, timezone: "utc" })
  expect(drawn).toMatchObject({ headline: undefined, total: null, figures: [], finding: { head: "Pump 2 is not running", sub: "While Pump 1 and Pump 3 run" } })
})

describe("groups compared", () => {
  it("are uneven by the one furthest from the average, against the average", () => {
    expect(state([300, 300, 210], 10)).toMatchObject({ kind: "uneven", group: 2, percent: expect.closeTo(-22.22, 1) })
    expect(state([2000, 2040, 1960], 10)).toMatchObject({ kind: "even", percent: expect.closeTo(2, 1) })
    expect(state([10, 10, 10, 10, 20], 10)).toMatchObject({ kind: "uneven", group: 4 })
  })
  it("are never uneven with the limit off, nor when there is little to compare", () => {
    expect(state([300, 300, 210], 0).kind).toBe("even")
    expect(state([0.3, 0.6, 2], 10).kind).toBe("light")
  })
  it("miss one only while the others carry load", () => {
    expect(state([250, 0, 250], 10)).toEqual({ kind: "missing", group: 1 })
    expect(state([250, 0, 250], 0)).toEqual({ kind: "missing", group: 1 })
    // One load on one phase is not a lost phase.
    expect(state([12, 0, 0], 10).kind).toBe("uneven")
    expect(state([0.4, 0, 0.4], 10).kind).toBe("light")
    expect(state([0, 0, 0], 10)).toEqual({ kind: "idle" })
  })
})

describe("since when", () => {
  const uneven = state([300, 300, 210], 10)
  const since = (one: ReturnType<typeof history>, now: ReturnType<typeof state> = uneven) => lastedSince(now, one.series, Date.parse(one.from), NOW, (values) => state(values, 10), Math.abs)
  const minutes = (one: ReturnType<typeof since>) => one && Math.round((NOW - one.since) / MINUTE)

  it("goes back to the first reading of this state", () => {
    expect(minutes(since(history((ago) => (ago <= 45 ? [300, 300, 210] : [300, 300, 290]))))).toBe(45)
  })
  it("is not started again by one reading of another state", () => {
    expect(minutes(since(history((ago) => (ago === 12 || ago > 45 ? [300, 300, 300] : [300, 300, 210]))))).toBe(45)
  })
  it("is another state when another phase, or the other side, is furthest away", () => {
    expect(minutes(since(history((ago) => (ago <= 21 ? [300, 300, 210] : [210, 300, 300]))))).toBe(21)
    expect(minutes(since(history((ago) => (ago <= 21 ? [300, 300, 210] : [300, 300, 450]))))).toBe(21)
  })
  it("stops at a gap in the readings", () => {
    const gap = history(() => [0, 0, 0])
    for (const [one] of gap.series) one.points = one.points.filter((point) => { const ago = (NOW - Date.parse(point.at)) / MINUTE; return ago <= 60 || ago > 180 })
    expect(minutes(since(gap, { kind: "idle" }))).toBe(60)
  })
  it("says when it may be longer than the readings go back", () => {
    expect(since(history(() => [0, 0, 0]), { kind: "idle" })).toMatchObject({ whole: true })
    expect(since(history(() => [0, 0, 0], 3, 120), { kind: "idle" })).toMatchObject({ whole: false })
  })
  it("holds each group's last reading for a meter that reports them one by one", () => {
    const apart = history((ago) => (ago <= 45 ? [250, 0, 250] : [250, 250, 250]))
    apart.series[1][0].points.forEach((point) => (point.at = new Date(Date.parse(point.at) + 40_000).toISOString()))
    expect(minutes(since(apart, { kind: "missing", group: 1 }))).toBe(44)
  })
  it("follows a meter that reports every half hour", () => {
    expect(minutes(since(history((ago) => (ago <= 180 ? [0, 0, 0] : [9, 9, 9]), 30), { kind: "idle" }))).toBe(180)
  })
  it("is unknown without readings", () => {
    expect(since({ from: new Date(NOW - DAY).toISOString(), series: [[], [], []] })).toBeNull()
  })
})

describe("the card", () => {
  it("shows even phases, use today and apparent power", () => {
    const even = card()
    expect(even.headline).toEqual({ label: "Today, from 00:00", value: "60,000", unit: "kWh" })
    expect(values(even, "Current")).toEqual(["2,000", "2,040", "1,960"])
    expect(values(even, "Voltage")).toEqual(["230", "230", "230"])
    expect(row(even, "Current")[1].share).toBe(1)
    expect(even.finding).toEqual({ head: "Phases are even, within 2%" })
    expect(even.figures).toEqual([
      { label: "Apparent power now", value: "1,380", unit: "kVA" },
      { label: "This month", value: "900,000", unit: "kWh" },
    ])
    expect(even.state).toEqual({ tone: "good", label: "Live" })
    expect(even.total).toBe("Meter total 20,000,000 kWh")
    expect(even.age).toBeNull()
  })

  it("says which phase is uneven, by how much and for how long", () => {
    const uneven = card({ readings: readingsOf([300, 300, 210]), history: history((ago) => (ago <= 45 ? [300, 300, 210] : [300, 300, 290])) })
    expect(uneven.finding).toEqual({ head: "L3 carries 22% less than the average", sub: "For 45 min", short: "L3 22% below average", warning: true })
    expect(marked(uneven)).toEqual([false, false, true])
    const more = card({ readings: readingsOf([400, 300, 300]), history: history(() => [400, 300, 300]) })
    expect(more.finding).toMatchObject({ head: "L1 carries 20% more than the average", sub: "For more than 24 h" })
  })

  it("keeps quiet about unevenness that has not lasted, or when the limit is off", () => {
    const readings = readingsOf([300, 300, 210])
    const brief = card({ readings, history: history((ago) => (ago <= 9 ? [300, 300, 210] : [300, 300, 300])) })
    expect(brief.finding).toBeNull()
    expect(marked(brief).some(Boolean)).toBe(false)
    expect(card({ readings }).finding).toBeNull()
    expect(card({ readings, limit: 0, history: history(() => [300, 300, 210]) }).finding).toBeNull()
    expect(card({ readings, limit: 25 }).finding).toEqual({ head: "Phases are within 22.2% of the average" })
  })

  it("says at once that a phase has no current", () => {
    const readings = readingsOf([250, 0, 250])
    expect(card({ readings }).finding).toEqual({ head: "L2 has no current", sub: "While L1 and L3 carry load", warning: true })
    const lost = card({ readings, limit: 0, history: history((ago) => (ago <= 30 ? [250, 0, 250] : [250, 250, 250]), 1) })
    expect(lost.finding?.sub).toBe("Since 03:10, while L1 and L3 carry load")
    expect(marked(lost)).toEqual([false, true, false])
    expect(row(lost, "Current")[1]).toMatchObject({ share: 0, value: "0", unit: "A" })
    expect(lost.figures![0].value).toBe("115")
  })

  it("tells no load from no data", () => {
    const idle = card({ readings: readingsOf([0, 0, 0]), history: history((ago) => (ago <= 400 ? [0, 0, 0] : [40, 40, 40]), 5) })
    expect(idle.finding?.head).toMatch(/^No load since (13 Dec|Dec 13), 21:00\. The meter is reporting\.$/)
    expect(values(idle, "Current")).toEqual(["0", "0", "0"])
    expect(idle.figures![0]).toMatchObject({ value: "0", unit: "kVA" })
    expect(idle.state?.label).toBe("Live")
  })

  it("fades an offline meter's last readings and never calls today 0", () => {
    const old = { received_at: "2026-12-11T09:00:00Z" }
    for (const [more, presence, label] of [[old, "offline", "Device offline"], [{ ...old, quality: "stale" as const }, "unknown", "No new readings"]] as const) {
      const off = card({ readings: readingsOf([10, 11, 9], [230, 230, 230], more), presence, today: usage(0), month: usage(1500) })
      expect(off.headline?.value).toBeNull()
      expect(off.age).toMatch(/^Last readings, (11 Dec|Dec 11), 09:00$/)
      expect(row(off, "Current").every((cell) => cell.old)).toBe(true)
      expect(values(off, "Current")).toEqual(["10.0", "11.0", "9.0"])
      expect(off.finding).toBeNull()
      expect(off.figures![0].value).toBeNull()
      expect(off.figures![1].label).toMatch(/^This month, only to (11 Dec|Dec 11)$/)
      expect(off.figures![1].value).toBe("1,500")
      expect(off.state).toEqual({ tone: "warning", label })
      expect(off.total).toBe("Meter total 20,000,000 kWh")
    }
  })

  it("compares nothing while one phase does not report", () => {
    const readings = readingsOf([250, 250, 250]).map((one) => (one.parameter_uuid === "current_l2" ? { ...one, quality: "stale" as const, received_at: "2026-12-14T02:00:00Z" } : one))
    const partly = card({ readings })
    expect(row(partly, "Current").map((cell) => cell.old)).toEqual([false, true, false])
    expect(partly.finding).toEqual({ head: "L2: no new reading since 02:00" })
    expect(partly.figures![0].value).toBeNull()
    expect(partly.headline?.value).toBe("60,000")
    expect(partly.state?.label).toBe("Some readings are old")
    const never = card({ readings: readings.filter((one) => one.parameter_uuid !== "current_l2") })
    expect(never.finding).toEqual({ head: "L2: no reading yet" })
    expect(row(never, "Current")[1]).toMatchObject({ old: false, value: null })
  })

  it("waits for a meter that never reported", () => {
    const waiting = card({ readings: [], presence: "unseen", today: usage(), month: usage() })
    expect(waiting.state).toEqual({ tone: "muted", label: "Waiting for first data" })
    expect(waiting.headline?.value).toBeNull()
    expect(values(waiting, "Current")).toEqual([null, null, null])
    expect(waiting.age).toBeNull()
    expect(waiting.total).toBeNull()
  })

  it("does not read as live while the platform cannot be reached", () => {
    expect(card({ disconnected: true }).state).toEqual({ tone: "muted", label: "Not updating" })
  })

  it("uses the profile's own apparent power when it has one, and never calls it kW", () => {
    const found = find([...parameters, parameter("apparent_power", "kVA", { role: "total" }, "derived")])!
    expect(card({ found, readings: [...readingsOf([2000, 2040, 1960]), reading("apparent_power", 1400.4, { unit: "kVA" })] }).figures![0]).toMatchObject({ value: "1,400", unit: "kVA" })
    // Marked but not reported: a dash, not a second way of counting.
    expect(card({ found }).figures![0].value).toBeNull()
  })

  it("converts units before it compares or multiplies", () => {
    const small = parameters.map((one) => (one.uuid === "current_l1" ? { ...one, unit: "kA" } : one))
    const readings = readingsOf([2, 2040, 1960]).map((one) => (one.parameter_uuid === "current_l1" ? { ...one, unit: "kA" } : one))
    const mixed = card({ found: find(small)!, readings })
    expect(mixed.finding?.head).toBe("Phases are even, within 2%")
    expect(mixed.figures![0].value).toBe("1,380")
  })

  it("names the site's midnight when the viewer is elsewhere", () => {
    expect(card({ siteZone: "Asia/Colombo", viewerZone: "UTC" }).headline?.label).toBe("Today, from 00:00 site time")
    expect(card({ siteZone: "UTC", viewerZone: "Etc/UTC" }).headline?.label).toBe("Today, from 00:00")
  })

  it("asks for the past only when its sentence needs it", () => {
    expect(stateNow({ preset, found: find(parameters)!, readings: readingsOf([10, 11, 9]), presence: "offline" })).toBeNull()
    expect(findingWords({ kind: "light" }, rule, { names: [], lasted: null, limit: 10, now: NOW, moment: String })?.head).toBe("Too little current to compare the phases.")
  })

  it("writes decimals that suit the size", () => {
    expect([decimalsFor([1000]), decimalsFor([25.5]), decimalsFor([2.5]), decimalsFor([0])]).toEqual([0, 1, 2, 0])
    expect(decimalsFor([2.5], 1)).toBe(1)
    expect(decimalsFor([1000], 2, 1)).toBe(1)
  })
})
