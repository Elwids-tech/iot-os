import { describe, expect, it } from "vitest"
import type { Dashboard } from "@iot-os/api-client"
import {
  definition,
  exported as exportFile,
  FILE_TOO_LARGE,
  fieldLabel,
  MAX_IMPORT_BYTES,
  parseDefinitions,
} from "./importExport"

const device = "11111111-1111-4111-8111-111111111111"
const parameter = "22222222-2222-4222-8222-222222222222"
const source = {
  device_uuid: device,
  parameter_uuid: parameter,
  device_name: "Boiler room",
  label: "Temperature",
  unit: "C",
  data_type: "number",
  format: null,
  display_widget: null,
  precision: 1,
  color: "#2563eb",
  base: { label: "Normal", color: "#64748b" },
  thresholds: [{ value: 30, label: "Hot", color: "#dc2626" }],
}
const exported = {
  name: "Plant",
  widgets: [
    { id: "w1", schema_version: 2, type: "status", title: "Temp", description: "", config: { sources: [source] } },
    { id: "w2", schema_version: 2, type: "gauge", title: "Gauge", description: "", config: { sources: [source], min: 0, max: 100 } },
    { id: "w3", schema_version: 2, type: "text", title: "Notes", description: "", config: { sources: [], text: "Check valves" } },
    { id: "w4", schema_version: 2, type: "device_health", title: "Health", description: "", config: { sources: [], devices: [{ device_uuid: device, device_name: "Boiler room" }] } },
  ],
  layouts: { lg: [{ i: "w1", x: 0, y: 0, w: 6, h: 6 }] },
  defaults: { range: { mode: "relative", preset: "6h" }, timezone: "browser", refresh: 5 },
  tags: ["energy"],
  folder: "Plant floor",
}
const parse = (value: unknown) => parseDefinitions(JSON.stringify(value))
const withWidget = (widget: unknown) => ({ ...exported, widgets: [widget] })

describe("export", () => {
  it("keeps only the portable fields", () => {
    const dashboard = { ...exported, uuid: "x", revision: 3, starred: true } as unknown as Dashboard
    expect(definition(dashboard)).toEqual(exported)
  })
})

describe("import", () => {
  it("takes a Stat panel's rows and ready-made card, and refuses what is neither", () => {
    const stat = (config: object) => parse(withWidget({ ...exported.widgets[0], config }))
    const { device_name: _name, ...reading } = source
    const rows = { sources: [{ ...reading, row: 2 }], layout: "rows", rows: [{ bar: false }, { label: "Supply", bar: true }] }
    expect(stat(rows).definitions[0].widgets[0].config).toEqual(rows)
    const card = { sources: [reading], preset: "energy_meter", compare_limit: 0 }
    expect(stat(card).definitions[0].widgets[0].config).toEqual(card)
    for (const wrong of [{ rows: [{ colour: "red" }] }, { preset: "steam_meter" }, { compare_limit: 101 }]) expect(stat({ ...rows, ...wrong }).errors).toHaveLength(1)
  })
  it("doubles rows from files exported before rows were halved, and keeps newer ones", () => {
    const old = { ...exported, layouts: { lg: [{ i: "w1", x: 0, y: 3, w: 6, h: 6 }] } }
    expect(parse(old).definitions[0].layouts.lg).toEqual([{ i: "w1", x: 0, y: 6, w: 6, h: 12 }])
    const current = exportFile({ ...old, uuid: "x" } as unknown as Dashboard)
    expect(current.row_height).toBe(24)
    expect(parse(current).definitions[0].layouts.lg).toEqual(old.layouts.lg)
    expect(parse({ ...current, row_height: 48 }).errors[0]).toContain("row_height must be one of 24.")
    expect(parse({ ...old, layouts: { lg: [{ i: "w1", x: 0, y: 0, w: 6, h: 101 }] } }).errors[0]).toContain("must be a whole number from 1 to 100.")
  })

  it("round trips State history colours and rejects bad ones", () => {
    const state = { ...source, data_type: "enum", unit: null, precision: null, thresholds: [], state_colors: [{ value: "running", color: "#16a34a" }, { value: true, color: "#dc2626" }] }
    const panel = { id: "s", schema_version: 2, type: "state_history", title: "State", description: "", config: { sources: [state] } }
    const result = parse(withWidget(panel))
    expect(result.errors).toEqual([])
    expect(result.definitions[0].widgets[0].config.sources[0].state_colors).toEqual(state.state_colors)
    expect(parse(withWidget({ ...panel, config: { sources: [{ ...state, state_colors: [{ value: "x", color: "green" }] }] } })).errors[0]).toContain("state_colors.0.color must be a colour")
    expect(parse(withWidget({ ...panel, config: { sources: [{ ...state, state_colors: [{ value: 1, color: "#000000" }] }] } })).errors[0]).toContain("state_colors.0.value must be text")
  })

  it("round trips a board of states, without the usual choices", () => {
    const door = { ...source, data_type: "boolean", unit: null, precision: null, thresholds: [], running_values: [false], state_labels: [{ value: false, label: "Open" }] }
    const panel = (config: object) => ({ id: "s", schema_version: 2, type: "state_history", title: "Doors", description: "", config: { sources: [door], ...config } })
    const board = { layout: "board", order: "fixed", text_size: "large", period: "today" }
    const file = exportFile({ ...withWidget(panel(board)), uuid: "x" } as unknown as Dashboard)
    const back = parse(file)
    expect(back.errors).toEqual([])
    expect(back.definitions[0].widgets[0].config).toMatchObject(board)
    expect(back.definitions[0].widgets[0].config.sources[0]).toMatchObject({ running_values: [false], state_labels: [{ value: false, label: "Open" }] })
    // A wall has no order or period, and timelines none of it.
    const only = (config: object) => Object.keys(parse(withWidget(panel(config))).definitions[0].widgets[0].config).sort()
    expect(only({ ...board, layout: "wall" })).toEqual(["layout", "sources", "text_size"])
    expect(only({ ...board, layout: "timeline" })).toEqual(["sources"])
    expect(parse(withWidget(panel({ layout: "cells" }))).errors[0]).toContain("layout must be one of")
    expect(parse(withWidget(panel({ layout: "board", period: "12mo" }))).errors[0]).toContain("period must be one of")
    expect(parse(withWidget({ ...panel({ layout: "board" }), type: "color_history" })).errors).not.toEqual([])
  })

  it("carries a time series panel's alert limits switch, and never a limit", () => {
    const chart = { id: "chart", schema_version: 2, type: "timeseries", title: "History", description: "", config: { sources: [source] } }
    const off = { ...chart, config: { sources: [source], alert_limits: false } }
    // Off survives export and import; shown is the absent key.
    const file = exportFile({ ...withWidget(off), uuid: "x" } as unknown as Dashboard)
    expect(JSON.stringify(file)).toContain('"alert_limits":false')
    expect(parse(file).errors).toEqual([])
    expect(parse(file).definitions[0].widgets[0].config.alert_limits).toBe(false)
    expect("alert_limits" in parse(withWidget({ ...chart, config: { sources: [source], alert_limits: true } })).definitions[0].widgets[0].config).toBe(false)
    expect("alert_limits" in parse(withWidget(chart)).definitions[0].widgets[0].config).toBe(false)
    expect(parse(withWidget({ ...chart, config: { sources: [source], alert_limits: "no" } })).errors[0]).toContain("alert_limits must be a boolean.")
    // No other panel takes it, and a limit itself is not part of a dashboard.
    expect(parse(withWidget({ id: "g", schema_version: 2, type: "gauge", title: "Gauge", description: "", config: { sources: [source], min: 0, max: 100, alert_limits: false } })).errors).not.toEqual([])
    expect(parse(withWidget({ ...chart, config: { sources: [source], limits: [{ value: 25 }] } })).errors).not.toEqual([])
  })

  it("carries a consumption panel's stacking only when it is on", () => {
    const usage = { id: "u", schema_version: 2, type: "consumption", title: "Energy use", description: "", config: { sources: [source], bucket: "auto", period: "7d" } }
    const file = exportFile({ ...withWidget({ ...usage, config: { ...usage.config, stacked: true } }), uuid: "x" } as unknown as Dashboard)
    expect(parse(file).errors).toEqual([])
    expect(parse(file).definitions[0].widgets[0].config.stacked).toBe(true)
    expect("stacked" in parse(withWidget({ ...usage, config: { ...usage.config, stacked: false } })).definitions[0].widgets[0].config).toBe(false)
    expect("stacked" in parse(withWidget(usage)).definitions[0].widgets[0].config).toBe(false)
    expect(parse(withWidget({ ...usage, config: { ...usage.config, stacked: "yes" } })).errors[0]).toContain("stacked must be a boolean.")
    // No other panel takes it.
    expect(parse(withWidget({ id: "s", schema_version: 2, type: "status", title: "Stat", description: "", config: { sources: [source], stacked: true } })).errors).not.toEqual([])
  })

  it("carries a gauge's range values switch only when it is off", () => {
    const gauge = { id: "g", schema_version: 2, type: "gauge", title: "Gauge", description: "", config: { sources: [source], min: 0, max: 100 } }
    const off = { ...gauge, config: { ...gauge.config, range_labels: false } }
    const file = exportFile({ ...withWidget(off), uuid: "x" } as unknown as Dashboard)
    expect(JSON.stringify(file)).toContain('"range_labels":false')
    expect(parse(file).errors).toEqual([])
    expect(parse(file).definitions[0].widgets[0].config.range_labels).toBe(false)
    expect("range_labels" in parse(withWidget({ ...gauge, config: { ...gauge.config, range_labels: true } })).definitions[0].widgets[0].config).toBe(false)
    expect("range_labels" in parse(withWidget(gauge)).definitions[0].widgets[0].config).toBe(false)
    expect(parse(withWidget({ ...gauge, config: { ...gauge.config, range_labels: "no" } })).errors[0]).toContain("range_labels must be a boolean.")
    // No other panel takes it.
    expect(parse(withWidget({ id: "s", schema_version: 2, type: "status", title: "Stat", description: "", config: { sources: [source], range_labels: false } })).errors).not.toEqual([])
  })

  it("carries a panel's links to other dashboards, whatever its kind", () => {
    const text = { id: "t", schema_version: 2, type: "text", title: "Note", description: "", config: { sources: [], text: "Hello", dashboard_links: [device] } }
    const file = exportFile({ ...withWidget(text), uuid: "x" } as unknown as Dashboard)
    expect(parse(file).errors).toEqual([])
    expect(parse(file).definitions[0].widgets[0].config.dashboard_links).toEqual([device])
    expect("dashboard_links" in parse(withWidget({ ...text, config: { ...text.config, dashboard_links: [] } })).definitions[0].widgets[0].config).toBe(false)
    expect(parse(withWidget({ ...text, config: { ...text.config, dashboard_links: ["energy"] } })).errors[0]).toContain("dashboard_links.0")
    expect(parse(withWidget({ ...text, config: { ...text.config, dashboard_links: Array(11).fill(device) } })).errors).not.toEqual([])
  })

  it("carries a Stat's display settings, and no default", () => {
    const stat = { id: "s", schema_version: 2, type: "status", title: "Stat", description: "", config: { sources: [source] } }
    const chosen = { align: "right", value_size: "xl", unit_style: "raised", detail: "change", color_mode: "background", value_layout: "side", trend: false }
    const file = exportFile({ ...withWidget({ ...stat, config: { sources: [{ ...source, shorten: true }], ...chosen } }), uuid: "x" } as unknown as Dashboard)
    expect(parse(file).errors).toEqual([])
    const back = parse(file).definitions[0].widgets[0].config
    expect(back).toMatchObject(chosen)
    expect(back.sources[0].shorten).toBe(true)
    const usual = { align: "left", value_size: "auto", unit_style: "small", detail: "range", color_mode: "value", value_layout: "stacked", trend: true }
    const plain = parse(withWidget({ ...stat, config: { sources: [{ ...source, shorten: false }], ...usual } }))
    expect(plain.errors).toEqual([])
    for (const key of Object.keys(usual)) expect(key in plain.definitions[0].widgets[0].config).toBe(false)
    expect("shorten" in plain.definitions[0].widgets[0].config.sources[0]).toBe(false)
    expect(parse(withWidget({ ...stat, config: { sources: [source], align: "middle" } })).errors).not.toEqual([])
    expect(parse(withWidget({ ...stat, config: { sources: [source], trend: "no" } })).errors[0]).toContain("trend must be a boolean.")
    // No other panel takes them.
    expect(parse(withWidget({ ...stat, type: "timeseries", config: { sources: [source], align: "right" } })).errors).not.toEqual([])
  })

  it("round trips GPS configuration and rejects malformed map settings", () => {
    const config = { sources: [], location_device_uuids: [device], geofence_uuid: parameter, show_trails: false, show_labels: true, trail_window: "7d" }
    const gps = { id: "gps", schema_version: 2, type: "location", title: "GPS", description: "", config }
    const result = parse(withWidget(gps))
    expect(result.errors).toEqual([])
    expect(result.definitions[0].widgets[0].config).toEqual(config)
    for (const patch of [{ show_trails: "false" }, { trail_window: "30d" }, { location_device_uuids: [device, device] }, { geofence_uuid: "bad" }]) {
      expect(parse(withWidget({ ...gps, config: { ...config, ...patch } })).errors).not.toEqual([])
    }
    expect(parse(withWidget({ ...gps, config: { sources: [], workflow_uuid: device } })).errors).toEqual([])
  })
  it("accepts an exported dashboard, a list, and a raw API response", () => {
    const { definitions, errors } = parse(exported)
    expect(errors).toEqual([])
    expect(definitions[0].widgets[0].config.sources[0]).toEqual({ ...source, device_name: undefined })
    // Server-set names are not sent; the server fills them from the device.
    expect(definitions[0].widgets[3].config.devices).toEqual([{ device_uuid: device }])
    expect(parse([exported, exported]).definitions).toHaveLength(2)
    expect(parse({ ...exported, uuid: "x", revision: 4, starred: false }).errors).toEqual([])
  })

  it("rebuilds the payload instead of forwarding parsed objects", () => {
    const [result] = parse(exported).definitions
    const raw = JSON.parse(JSON.stringify(exported))
    expect(result.widgets[0]).not.toBe(raw.widgets[0])
    expect(Object.keys(result.widgets[0].config)).toEqual(["sources"])
  })

  it("rejects dangerous and unknown keys at any depth", () => {
    const text = JSON.stringify(exported)
    for (const [needle, key] of [
      ['"sources":[{', '"sources":[{"__proto__":{"polluted":true},'],
      ['"base":{', '"base":{"constructor":{"prototype":{}},'],
      ['"lg":[{', '"lg":[{"prototype":1,'],
      ['"name":"Plant"', '"__proto__":{"x":1},"name":"Plant"'],
    ]) {
      const result = parseDefinitions(text.replace(needle, key))
      expect(result.definitions).toEqual([])
      expect(result.errors[0]).toMatch(/has an unknown key "(__proto__|constructor|prototype)"/)
    }
    expect(({} as Record<string, unknown>).polluted).toBeUndefined()
  })

  it("checks nested panel, layout and default shapes", () => {
    const cases: [unknown, string][] = [
      [withWidget({ ...exported.widgets[2], config: { sources: [], text: { html: "<b>" } } }), "Panel 1 (Notes) · config.text must be text of 1 to 4000 characters."],
      [withWidget({ ...exported.widgets[0], config: { sources: [], text: "x" } }), 'Panel 1 (Temp) · config has an unknown key "text".'],
      [withWidget({ ...exported.widgets[1], config: { sources: [], min: 5, max: 5 } }), "Panel 1 (Gauge) · config.max must be greater than min."],
      [withWidget({ ...exported.widgets[0], type: "iframe" }), "Panel 1 (Temp) · type must be one of"],
      [withWidget({ ...exported.widgets[0], config: { sources: [{ ...source, color: "red" }] } }), "Panel 1 (Temp) · config.sources.0.color must be a colour like #2563eb."],
      [withWidget({ ...exported.widgets[0], config: { sources: [{ ...source, device_uuid: "abc" }] } }), "Panel 1 (Temp) · config.sources.0.device_uuid must be a UUID."],
      [withWidget({ ...exported.widgets[0], config: { sources: [{ ...source, thresholds: [{ value: "hot", label: "x", color: "#000000" }] }] } }), "config.sources.0.thresholds.0.value must be a number."],
      [{ ...exported, layouts: { lg: [{ i: "w1", x: 11, y: 0, w: 13, h: 6 }] } }, "layouts.lg.0.w must be a whole number from 1 to 12."],
      [{ ...exported, layouts: { huge: [] } }, 'layouts has an unknown key "huge".'],
      [{ ...exported, defaults: { ...exported.defaults, refresh: 7 } }, "defaults.refresh must be one of 0, 5, 10, 30, 60."],
      [{ ...exported, tags: ["x".repeat(33)] }, "tags.0 must be text of 1 to 32 characters."],
      [{ ...exported, name: "" }, "name must be text of 1 to 120 characters."],
    ]
    for (const [value, message] of cases) expect(parse(value).errors[0]).toContain(message)
  })

  it("bounds file size, dashboard count and panels per dashboard", () => {
    expect(parseDefinitions(" ".repeat(MAX_IMPORT_BYTES + 1)).errors).toEqual([FILE_TOO_LARGE])
    expect(parse(Array.from({ length: 101 }, () => exported)).errors).toEqual([
      "The file has more than 100 dashboards.",
    ])
    const panels = Array.from({ length: 101 }, (_, i) => ({ ...exported.widgets[2], id: `w${i}` }))
    expect(parse({ ...exported, widgets: panels }).errors).toEqual([
      "widgets must be a list of up to 100 items.",
    ])
    expect(parseDefinitions("{").errors).toEqual(["The file is not valid JSON."])
    expect(parseDefinitions("[]").errors).toEqual(["The file has no dashboards."])
    expect(parse([exported, 1]).errors).toEqual(["Dashboard 2: dashboard must be an object."])
  })

  it("labels server field errors by panel", () => {
    expect(fieldLabel("widgets.0.config.sources.0.device_uuid", exported.widgets)).toBe(
      "Panel 1 (Temp) · config.sources.0.device_uuid",
    )
    expect(fieldLabel("name")).toBe("name")
  })
})
