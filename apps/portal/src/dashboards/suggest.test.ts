import { describe, expect, it } from "vitest"
import type { DashboardLayout, DashboardSource, DashboardWidget, DeviceProfileParameter } from "@iot-os/api-client"
import fixture from "../../../../contracts/dashboards/v1/panel-suggestions.fixture.json"
import { appendLayout, COLORS, NEUTRAL } from "./model"
import {
  incompatibility,
  OTHER_PANELS,
  PARAMETER_PANELS,
  panelFor,
  sourceFor,
  suggestPanels,
  type Candidate,
  type PanelType,
  type Suggestion,
} from "./suggest"
import { displayRange, displayStates, stateFor, stateLabel } from "./profileDisplay"

type SuggestionCase = {
  id: string
  candidates: Candidate[]
  expected: Suggestion[]
  incompatible: Record<PanelType, string | null>
  sources: DashboardSource[]
}
type LayoutCase = {
  id: string
  existing: DashboardLayout
  /** A panel by its id, or with the preset that gives it a size of its own. */
  add: (string | Pick<DashboardWidget, "id" | "config">)[]
  placement: "available" | "bottom"
  expected: DashboardLayout
}
const suggestions = fixture.suggestions as unknown as SuggestionCase[]
const layouts = fixture.layouts as unknown as LayoutCase[]

const device = { uuid: "d1", name: "Line 2 meter" }
let next = 0
function parameter(values: Partial<DeviceProfileParameter>): DeviceProfileParameter {
  next += 1
  return {
    uuid: `p${next}`,
    key: `key${next}`,
    label: `Parameter ${next}`,
    kind: "measurement",
    data_type: "number",
    unit: null,
    format: null,
    reports_state: true,
    accepts_command: false,
    validation: null,
    display: null,
    reporting: null,
    counter: null,
    ...values,
  } as DeviceProfileParameter
}
const candidate = (values: Partial<DeviceProfileParameter>, writable = false): Candidate => ({
  device,
  parameter: parameter(values),
  writable,
})

describe("panel suggestions", () => {
  // The server's PanelSuggestions and DashboardLayout read the same cases.
  it.each(suggestions.map((entry) => [entry.id, entry] as const))("%s", (_, entry) => {
    expect(suggestPanels(entry.candidates)).toEqual(entry.expected)
    const types = [...PARAMETER_PANELS, ...OTHER_PANELS]
    expect(Object.fromEntries(types.map((type) => [type, incompatibility(type, entry.candidates)]))).toEqual(entry.incompatible)
    expect(entry.candidates.map((c, index) => sourceFor(c.device, c.parameter, index))).toEqual(entry.sources)
  })

  it.each(layouts.map((entry) => [entry.id, entry] as const))("places panels: %s", (_, entry) => {
    expect(entry.add.reduce((result, panel) => appendLayout(result, typeof panel === "string" ? { id: panel } : panel, entry.placement), entry.existing)).toEqual(entry.expected)
  })

  it("shares the palette and neutral band with the server", () => {
    expect(COLORS).toEqual(fixture.palette)
    expect(NEUTRAL).toEqual(fixture.neutral)
  })
})

describe("panels from suggestions", () => {
  it("applies the profile range and names single-parameter panels after the parameter", () => {
    const power = candidate({ label: "Active power", unit: "kW", display: { min: 0, max: 80 } })
    const panel = panelFor("gauge", [power])
    expect(panel.title).toBe("Active power")
    expect(panel.config.min).toBe(0)
    expect(panel.config.max).toBe(80)
    expect(panel.config.sources[0]).toMatchObject({ device_uuid: "d1", parameter_uuid: power.parameter.uuid, unit: "kW" })
  })

  it("names multi-parameter panels after their device", () => {
    expect(panelFor("timeseries", [candidate({ unit: "V" }), candidate({ unit: "V" })]).title).toBe("Line 2 meter · Time series")
  })

  it("adds up the usage of many meters, and keeps a few or one device's counters apart", () => {
    const energy = { label: "Energy", unit: "kWh", kind: "counter" } as const
    const meters = (count: number) => Array.from({ length: count }, (_, n): Candidate => ({ ...candidate(energy), device: { uuid: `d${n}`, name: `Meter ${n}` } }))
    expect(panelFor("consumption", meters(5)).config.stacked).toBe(true)
    expect(panelFor("consumption", meters(5)).config.sources).toHaveLength(5)
    expect("stacked" in panelFor("consumption", meters(4)).config).toBe(false)
    expect("stacked" in panelFor("consumption", Array.from({ length: 6 }, () => candidate(energy))).config).toBe(false)
    expect(incompatibility("consumption", meters(30))).toBeNull()
    expect(incompatibility("consumption", meters(31))).toBe("Shows up to 30 counters.")
  })
})

describe("profile display hints", () => {
  it("reads state labels and matches booleans loosely", () => {
    const states = displayStates({ display: { states: [{ value: true, label: "Running", tone: "good" }, { value: "x", label: "" }] } })
    expect(states).toEqual([{ value: true, label: "Running", tone: "good" }])
    expect(stateFor(states, 1)?.label).toBe("Running")
    expect(stateFor(states, false)).toBeUndefined()
  })

  it("labels a numbered state and falls back to the value", () => {
    // A building's mode: 0 is Auto, 1 Manual; 2 has no label.
    const mode: Pick<DeviceProfileParameter, "display"> = { display: { options: [0, 1, 2], states: [{ value: 0, label: "Auto", tone: "good" }, { value: 1, label: "Manual" }] } }
    expect(displayStates(mode)).toEqual([{ value: 0, label: "Auto", tone: "good" }, { value: 1, label: "Manual", tone: undefined }])
    expect(stateLabel(mode, 0)).toBe("Auto")
    expect(stateLabel(mode, "1")).toBe("Manual")
    expect(stateLabel(mode, 2)).toBe("2")
    expect(stateLabel(mode, 2, (value) => `#${String(value)}`)).toBe("#2")
    expect(stateFor(displayStates(mode), "")).toBeUndefined()
    // A device type without labels shows the number, as before.
    expect(stateLabel({ display: { options: [0, 1] } }, 1)).toBe("1")
    expect(stateLabel({ display: null }, true)).toBe("true")
  })

  it("prefers the display range over validation limits", () => {
    expect(displayRange(parameter({ display: { min: 10, max: 20 }, unit: "%" }))).toEqual({ min: 10, max: 20 })
    expect(displayRange(parameter({ unit: "V" }))).toBeNull()
  })
})
