import { describe, expect, it } from "vitest"
import { LEVEL_COLORS } from "../dashboards/model"
import { alerting, keepKeys, panelRows, rangeText, sameAs, stateRows } from "./convert"
import { definitionOf } from "./model"

const panel = {
  base: { label: "Current", color: "#64748b" },
  thresholds: [
    { value: 8, label: "Too warm", color: LEVEL_COLORS.critical.toUpperCase() },
    { value: 5, label: "Warm", color: "#FF00FF" },
  ],
}

describe("a panel's own ranges as a reading's", () => {
  it("keeps names, colours and starting values, and alerts nobody", () => {
    expect(definitionOf("numeric", panelRows(panel))).toEqual({
      ranges: [
        { from: null, label: "Current", level: "normal", color: "#64748b", alert: false },
        { from: 5, label: "Warm", level: "normal", color: "#ff00ff", alert: false },
        // A preset's colour is its level, so the row has no colour of its own.
        { from: 8, label: "Too warm", level: "critical", alert: false },
      ],
    })
  })

  it("gives each state the level of its colour", () => {
    const rows = stateRows([
      { value: "true", label: "Open", color: LEVEL_COLORS.warning },
      { value: "false", label: "Shut", color: "#64748b" },
    ])
    expect(definitionOf("values", rows)).toEqual({
      values: [
        { value: "true", label: "Open", level: "warning", alert: false },
        { value: "false", label: "Shut", level: "normal", color: "#64748b", alert: false },
      ],
    })
  })

  it("keeps the keys, hold and margin of the set it replaces, and says what stops alerting", () => {
    const stored = {
      ranges: [
        { key: "r1", from: null, label: "Fine", level: "normal" as const, alert: false },
        { key: "r7", from: 8, label: "Hot", level: "critical" as const, alert: true },
      ],
      hold_seconds: 120,
      margin: 0.5,
    }
    const saved = definitionOf("numeric", keepKeys("numeric", panelRows(panel), stored), stored)
    expect(saved.ranges?.map((range) => [range.key, range.alert])).toEqual([
      ["r1", false],
      [undefined, false],
      ["r7", false],
    ])
    expect(saved).toMatchObject({ hold_seconds: 120, margin: 0.5 })
    expect(alerting(stored)).toEqual(["Hot"])
    expect(alerting(undefined)).toEqual([])
  })

  it("tells a panel that draws the reading's ranges from one that differs", () => {
    const set = definitionOf("numeric", panelRows(panel))
    expect(sameAs("numeric", panelRows(panel), set)).toBe(true)
    expect(sameAs("numeric", panelRows({ ...panel, thresholds: panel.thresholds.slice(1) }), set)).toBe(false)
    expect(sameAs("numeric", panelRows({ ...panel, base: { label: "Idle", color: panel.base.color } }), set)).toBe(false)
  })

  it("says where each row applies", () => {
    const rows = panelRows(panel)
    expect(rows.map((_, index) => rangeText(rows, index, "°C"))).toEqual(["below 5 °C", "5 to 8 °C", "8 °C and above"])
    expect(rangeText(rows.slice(0, 1), 0, null)).toBe("every value")
  })
})
