import { describe, expect, it } from "vitest"
import type { DashboardWidget } from "@iot-os/api-client"
import { giveBackPanels, takePanels } from "./model"

const panel = (id: string, title: string, config: object = {}, type = "gauge") => ({ id, title, type, description: "", schema_version: 2, config }) as unknown as DashboardWidget
const place = (i: string, x = 0, y = 0) => ({ i, x, y, w: 6, h: 6 })

const board = {
  widgets: [panel("a", "Humidity", { decimals: 1, scale: [0, 100] }), panel("b", "Door")],
  layouts: { lg: [place("a"), place("b", 6)] },
}

describe("the assistant's panels in the person's own draft", () => {
  it("change only what the assistant changed", () => {
    // The person renamed the panel and set its decimals since.
    const mine = { ...board, widgets: [panel("a", "Humidity in the hall", { decimals: 2, scale: [0, 100] }), board.widgets[1]] }
    const changes = { widgets: [panel("a", "Humidity", { decimals: 1, scale: [20, 80], ranges: ["ok"] })], before: [board.widgets[0]], removed: [] }
    const taken = takePanels(mine, changes)
    expect(taken.widgets[0]).toMatchObject({ title: "Humidity in the hall", config: { decimals: 2, scale: [20, 80], ranges: ["ok"] } })
    expect(taken.layouts).toEqual(board.layouts)
    expect(giveBackPanels(taken, mine, changes)).toEqual(mine)
  })

  it("take a setting away, and take the new settings whole with another kind of panel", () => {
    const less = takePanels(board, { widgets: [panel("a", "Humidity", { decimals: 1 })], before: [board.widgets[0]], removed: null })
    expect(less.widgets[0].config).toEqual({ decimals: 1 })
    const other = panel("a", "Humidity", { bucket: "1d" }, "consumption")
    expect(takePanels(board, { widgets: [other], before: [board.widgets[0]] }).widgets[0]).toEqual(other)
  })

  it("are added and removed, and all of it can be taken back", () => {
    const changes = { widgets: [panel("c", "Fan")], before: null, removed: ["b"] }
    const taken = takePanels(board, changes)
    expect(taken.widgets.map((one) => one.id)).toEqual(["a", "c"])
    expect(taken.layouts.lg!.map((one) => one.i)).toEqual(["a", "c"])
    // What the person did after stays.
    const later = { ...taken, widgets: taken.widgets.map((one) => (one.id === "a" ? { ...one, title: "Mine" } : one)) }
    const back = giveBackPanels(later, board, changes)
    expect(back.widgets.map((one) => one.title)).toEqual(["Mine", "Door"])
    expect(back.layouts.lg!.map((one) => one.i).sort()).toEqual(["a", "b"])
  })
})
