import { describe, expect, it } from "vitest"
import type { BoardStates, BoardStateSeries, DashboardSource } from "@iot-os/api-client"
import { BOARD_TEXT, shareText, spanParts, spanText, WALL_TEXT, wallFit } from "@iot-os/ui/lib/state-board"
import { newPanelSize, responsiveLayouts } from "./model"
import { boardContent, boardTicks, runningError } from "./stateBoard"
import { runningValues, sourceStates, withStateLayout } from "./stateWords"

const HOUR = 3_600_000
const start = Date.parse("2030-03-04T00:00:00Z")
const at = (hour: number) => new Date(start + hour * HOUR).toISOString()
const source = (index: number, more: Partial<DashboardSource> = {}): DashboardSource => ({ device_uuid: `d${index}`, parameter_uuid: "p", device_name: `Pump ${index}`, label: "On", unit: null, data_type: "boolean", precision: null, color: "#000000", base: { label: "Normal", color: "#000000" }, thresholds: [], ...more })
const series = (index: number, more: Partial<BoardStateSeries> = {}): BoardStateSeries => ({
  device: { uuid: `d${index}`, name: `Pump ${index}` },
  parameter: { uuid: "p", name: "On", data_type: "boolean", states: [] },
  available: true,
  presence: "online",
  state: "running",
  value: true,
  since: at(1),
  since_exact: true,
  last_reading_at: at(10),
  running_ms: 9 * HOUR,
  stopped_ms: HOUR,
  unknown_ms: 0,
  running_percent: 90,
  timeline: [{ from: at(0), to: at(1), state: "stopped", value: false }, { from: at(1), to: at(10), state: "running", value: true }],
  sampled: false,
  ...more,
})
const answer = (list: BoardStateSeries[], more: Partial<BoardStates> = {}): BoardStates => ({
  from: at(0),
  to: at(20),
  until: at(10),
  live: true,
  timezone: "UTC",
  running: list.filter((one) => one.state === "running").length,
  reporting: list.filter((one) => one.state !== "unknown").length,
  not_reporting: list.filter((one) => one.state === "unknown").length,
  series: list,
  ...more,
})
const stopped = (since: number) => ({ state: "stopped" as const, value: false, since: at(since) })
const silent = { state: "unknown" as const, value: null, since: null, last_reading_at: at(-60), running_ms: 0, stopped_ms: 0, unknown_ms: 10 * HOUR, running_percent: null, timeline: [{ from: at(0), to: at(10), state: "unknown" as const, value: null }] }
const show = (list: BoardStateSeries[], config: { order?: "fixed"; sources?: DashboardSource[] } = {}, elapsed = 0) =>
  boardContent({ sources: list.map((_, index) => source(index + 1)), ...config }, answer(list), { elapsed, timezone: "UTC" })
const order = (content: ReturnType<typeof show>) => content.groups.map((group) => [group.label, ...group.items.map((item) => item.name)])

describe("a board of states", () => {
  const five = [series(1, { since: at(5) }), series(2, stopped(8)), series(3, silent), series(4, stopped(2)), series(5)]

  it("puts what is not running first, the longest at the top, and silent ones last", () => {
    expect(order(show(five))).toEqual([
      ["Idle, longest first", "Pump 4", "Pump 2"],
      ["Running, longest first", "Pump 5", "Pump 1"],
      ["Not reporting", "Pump 3"],
    ])
    expect(order(show(five, { order: "fixed" }))).toEqual([[undefined, "Pump 1", "Pump 2", "Pump 3", "Pump 4", "Pump 5"]])
    // A wall keeps its places whatever the order.
    expect(show(five).items.map((item) => item.name)).toEqual(["Pump 1", "Pump 2", "Pump 3", "Pump 4", "Pump 5"])
  })

  it("leaves a silent one out of the count, and says when it was last heard", () => {
    const content = show(five)
    expect(content.count).toEqual({ running: 2, reporting: 4, silent: 1, word: "running" })
    const row = content.groups[2].items[0]
    expect(row).toMatchObject({ word: "No data", state: "unknown", span: expect.stringMatching(/1/), share: null, shareTitle: "No data in this period" })
    expect(row.color).toBeUndefined()
    // One heard today says the time.
    expect(show([series(1, { ...silent, last_reading_at: at(3) })]).items[0].span).toBe("03:00")
    expect(show([series(1, { ...silent, last_reading_at: null })]).items[0].span).toBe("never")
  })

  it("counts on between answers, and says when a state is older than it looked", () => {
    expect(show(five, {}, HOUR / 2).items[0].span).toEqual([{ value: "5", unit: "h" }, { value: "30" }])
    expect(show([series(1, { since_exact: false })]).items[0]).toMatchObject({ over: true, title: expect.stringContaining("since before") })
  })

  it("shares only the time with data, and says so", () => {
    const partly = show([series(1, { running_ms: 3 * HOUR, stopped_ms: HOUR, unknown_ms: 6 * HOUR, running_percent: 75 })])
    expect(partly.groups[0].items[0].share).toBe("75%")
    expect(partly.groups[0].items[0].shareTitle).toBe("Running 3 h 00, idle 1 h 00, no data 6 h 00")
    expect(partly.explanation).toContain("left out")
    expect(show([series(1)]).explanation).toBeUndefined()
  })

  it("draws the strip in parts of the period, up to now", () => {
    const content = show([series(1)])
    expect(content.until).toBe(50)
    expect(content.groups[0].items[0].strip.map(({ from, to, state }) => [from, to, state])).toEqual([[0, 5, "stopped"], [5, 50, "running"]])
    // Neighbours that look the same are one.
    const repeated = series(1, { timeline: [0, 1, 2].map((hour) => ({ from: at(hour), to: at(hour + 1), state: "running" as const, value: true })) })
    expect(show([repeated]).groups[0].items[0].strip).toHaveLength(1)
  })

  it("uses the words given for the states, and the header the one they share", () => {
    const open = { state_labels: [{ value: false, label: "Open" }, { value: true, label: "Shut" }], running_values: [false] }
    const doors = show([series(1, { value: false }), series(2, { state: "stopped", value: true })], { sources: [source(1, open), source(2, open)] })
    expect(doors.count.word).toBe("open")
    expect(doors.shareLabel).toBe("Open")
    expect(doors.items.map((item) => item.word)).toEqual(["Open", "Shut"])
    // Different words are not one word.
    expect(show([series(1, { value: false }), series(2)], { sources: [source(1, open), source(2)] }).count.word).toBe("running")
    // The profile's name stands before the panel's.
    const named = series(1, { parameter: { uuid: "p", name: "Phase", data_type: "enum", states: [{ value: "bake", label: "Baking", tone: "good" }] }, value: "bake" })
    expect(show([named], { sources: [source(1, { data_type: "enum", state_labels: [{ value: "bake", label: "Hot" }] })] }).items[0].word).toBe("Baking")
    // An enum's value that nobody named is itself.
    expect(show([{ ...named, value: "rest", state: "stopped" }], { sources: [source(1, { data_type: "enum" })] }).items[0].word).toBe("rest")
  })

  describe("names", () => {
    /** Readings of these devices, each with its label in the profile and on the panel. */
    const names = (...of: [device: number, profile: string | null, label: string][]) =>
      show(
        of.map(([device, name]) => series(device, { parameter: { uuid: "p", name, data_type: "boolean", states: [] } })),
        { sources: of.map(([device, , label], index) => source(device, { label, parameter_uuid: `p${index}` })) },
      ).items.map((item) => item.name)

    it("are the devices' while nobody changed a label", () => {
      expect(names([1, "On", "On"], [2, "On", "On"])).toEqual(["Pump 1", "Pump 2"])
      expect(names([1, "On", "On"])).toEqual(["Pump 1"])
      expect(names([1, "Left", "Left"], [1, "Right", "Right"])).toEqual(["Left", "Right"])
      expect(names([1, "Left", "Left"], [1, "Right", "Right"], [2, "On", "On"])).toEqual(["Pump 1 · Left", "Pump 1 · Right", "Pump 2 · On"])
      // Empty, or its profile is not known.
      expect(names([1, "On", " "], [2, null, "Mill"])).toEqual(["Pump 1", "Pump 2"])
    })
    it("are the labels a person wrote", () => {
      expect(names([1, "On", "Mill"], [2, "On", "On"])).toEqual(["Mill", "Pump 2"])
      expect(names([1, "On", "Mill"])).toEqual(["Mill"])
      expect(names([1, "Left", "Mill"], [1, "Right", "Right"])).toEqual(["Mill", "Right"])
      expect(names([1, "Left", "Mill"], [1, "Right", "Right"], [2, "On", "On"])).toEqual(["Mill", "Pump 1 · Right", "Pump 2 · On"])
    })
    it("are never alike because of a label", () => {
      expect(names([1, "On", "Mill"], [2, "On", "mill "], [3, "On", "Saw"])).toEqual(["Pump 1", "Pump 2", "Saw"])
      // A label that is another device's name, and one that becomes so when that one gives way.
      expect(names([1, "On", "Pump 2"], [2, "On", "On"])).toEqual(["Pump 1", "Pump 2"])
      expect(names([1, "On", "Mill"], [2, "On", "Mill"], [3, "On", "Pump 1"])).toEqual(["Pump 1", "Pump 2", "Pump 3"])
      expect(names([1, "Left", "Mill"], [1, "Right", "Mill"])).toEqual(["Left", "Right"])
    })
    it("still say their device", () => {
      const [named, plain] = show([series(1), series(2)], { sources: [source(1, { label: "Mill" }), source(2)] }).items
      expect(named).toMatchObject({ name: "Mill", about: "Pump 1 · On" })
      expect(plain.about).toBeUndefined()
    })
  })

  it("says when the period is over", () => {
    const past = boardContent({ sources: [source(1)] }, answer([series(1)], { live: false, until: at(20) }), { elapsed: 0, timezone: "UTC" })
    expect(past.endedAt).toContain("20:00")
    expect(past.until).toBe(100)
  })

  it("takes only a panel's own colour over the usual one", () => {
    expect(show([series(1)], { sources: [source(1, { state_colors: [{ value: true, color: "#123456" }] })] }).items[0].color).toBe("#123456")
    expect(show([series(1)]).items[0].color).toBeUndefined()
  })
})

describe("words and settings of states", () => {
  it("counts on, or the states a profile calls good, as running", () => {
    expect(runningValues(source(1))).toEqual([true])
    expect(runningValues(source(1, { running_values: [false] }))).toEqual([false])
    const phases = { data_type: "enum", display: { states: [{ value: "bake", label: "Baking", tone: "good" }, { value: "rest", label: "Resting" }] } } as never
    expect(runningValues(source(1, { data_type: "enum" }), phases)).toEqual(["bake"])
    expect(runningValues(source(1, { data_type: "enum" }))).toEqual([])
    expect(runningError("board", [{ source: source(1, { label: "Phase" }), running: [] }])).toBe("Choose which values of Phase count as running.")
    expect(runningError(undefined, [{ source: source(1), running: [] }])).toBeNull()
  })
  it("fills in the names a profile leaves out", () => {
    const parameter = { display: { states: [{ value: true, label: "Pumping" }] } } as never
    expect(sourceStates({ state_labels: [{ value: true, label: "X" }, { value: false, label: "Resting" }] }, parameter).map((state) => state.label)).toEqual(["Pumping", "Resting"])
  })
  it("keeps only the settings a layout has", () => {
    const config = { sources: [], layout: "board", order: "fixed", period: "today", text_size: "large" } as never
    expect(withStateLayout(config, "wall")).toEqual({ sources: [], layout: "wall", text_size: "large" })
    expect(withStateLayout(config, undefined)).toEqual({ sources: [] })
  })
})

describe("sizes", () => {
  it("fits nine tiles on a TV with no text under 36 pixels", () => {
    for (const size of ["normal", "large"] as const) {
      const fit = wallFit({ width: 1888, height: 1000 }, 9, size)
      expect(fit).toMatchObject({ columns: 3, scrolls: false })
      const { count, note, name, word } = WALL_TEXT[size]
      // A long name is written down to 0.8 of its size before it is cut.
      expect(Math.min(note * fit.header, count * fit.header, name * 0.8 * fit.scale, word * fit.scale, 40 * fit.scale)).toBeGreaterThanOrEqual(36)
    }
  })
  it("scrolls where tiles would be too small to read", () => {
    expect(wallFit({ width: 340, height: 300 }, 9)).toMatchObject({ scrolls: true, columns: 1 })
    expect(wallFit({ width: 600, height: 200 }, 30).scrolls).toBe(true)
  })
  it("makes a new board as tall as its readings, and taller on a phone", () => {
    const board = (count: number) => ({ layout: "board" as const, sources: Array.from({ length: count }, (_, index) => source(index)) })
    expect(newPanelSize({ config: board(9) })).toEqual({ w: 12, h: 20 })
    expect(newPanelSize({ config: board(30) }).h).toBe(45)
    const phone = responsiveLayouts({ lg: [{ i: "b", x: 0, y: 0, w: 12, h: 20 }] }, { widgets: [{ id: "b", type: "state_history", config: board(9) }], columns: 2 })
    expect(phone.xxs![0].h).toBeGreaterThan(20)
  })
  it("writes a length of time and a share in few characters", () => {
    expect([30_000, 12 * 60_000, 7 * HOUR + 300_000, 49 * HOUR, 72 * HOUR].map((time) => spanText(spanParts(time)))).toEqual(["<1 min", "12 min", "7 h 05", "2 d 1 h", "3 d"])
    expect([0, 0.4, 50.4, 99.6, 100, null].map(shareText)).toEqual(["0%", "<1%", "50%", ">99%", "100%", null])
    expect(BOARD_TEXT.large.name).toBeGreaterThan(BOARD_TEXT.normal.name)
  })
  it("puts round times over a period in its zone", () => {
    expect(boardTicks(start, start + 24 * HOUR, "UTC").map((tick) => tick.label)).toEqual(["00:00", "06:00", "12:00", "18:00", "24:00"])
    // Half an hour off the hour: the times are round where the machine is.
    expect(boardTicks(start, start + 6 * HOUR, "Asia/Kolkata").every((tick) => tick.label.endsWith(":00"))).toBe(true)
    expect(boardTicks(start, start + 30 * 24 * HOUR, "UTC").length).toBeLessThanOrEqual(7)
  })
})
