import { describe, expect, it } from "vitest"
import type { AssistantNamedThing } from "@iot-os/api-client"
import { inWords, keptInWords, pageStore, toPageContext, visible, type PageView } from "./pageContext"

const device = (n: number): AssistantNamedThing => ({ kind: "device", uuid: `d-${n}`, name: `Pump ${n}` })
const view: PageView = {
  selected: [device(1), device(2), { kind: "alert", uuid: "a-1", name: "Too warm" }],
  range: { preset: "24h", label: "Last 24 hours" },
  filters: { Status: "Offline", Place: "Plant A" },
}
const all = { dropped: [], readings: true }

describe("what the assistant sees of a page", () => {
  it("says it in words, naming two things and counting more", () => {
    expect(inWords({})).toBe("")
    expect(inWords({ item: device(1), range: view.range })).toBe("Pump 1 · Last 24 hours")
    expect(inWords({ selected: [device(1), device(2)] })).toBe("Pump 1 and Pump 2 (ticked)")
    expect(inWords({ selected: [1, 2, 3].map(device), filters: view.filters })).toBe("3 devices (ticked) · filtered by status and place")
    expect(inWords(view)).toContain("3 items (ticked)")
  })

  it("leaves out what the person removed", () => {
    expect(visible(view, { dropped: ["device:d-1", "range", "filter:Status"], readings: true })).toEqual({
      selected: [device(2), view.selected![2]],
      filters: { Place: "Plant A" },
    })
    expect(visible({ item: device(1) }, { dropped: ["device:d-1"], readings: true })).toEqual({})
  })

  it("does not claim to see alerts and filters while readings may not go to the provider", () => {
    expect(visible(view, { dropped: [], readings: false })).toEqual({ selected: [device(1), device(2)], range: view.range })
  })

  it("sends UUIDs within the server's limits, never a name", () => {
    const many = { selected: Array.from({ length: 35 }, (_, n) => device(n)), filters: { Search: "x".repeat(300) } }
    const sent = toPageContext("devices", visible(many, all), [device(1)])
    expect(sent.selected).toHaveLength(20)
    expect(sent.selected_total).toBe(35)
    expect(sent.filters!.Search).toHaveLength(120)
    expect(sent.mentions).toEqual([{ kind: "device", uuid: "d-1" }])
    expect(JSON.stringify(sent)).not.toContain("Pump")
    expect(toPageContext("devices", {}, [])).toEqual({ page: "devices" })
  })

  it("adds up the parts of a page and forgets one that closes", () => {
    const store = pageStore()
    let told = 0
    store.subscribe(() => told++)
    store.set("page", { item: device(1) })
    store.set("tab", { range: view.range })
    store.set("tab", { range: { ...view.range! } })
    expect(store.get()).toEqual({ item: device(1), range: view.range })
    expect(told).toBe(2)
    store.set("tab", null)
    expect(store.get()).toEqual({ item: device(1) })
  })

  it("names what a sent message had with it", () => {
    expect(keptInWords(undefined)).toBe("")
    expect(keptInWords({ page: { key: "devices", title: "Devices" }, item: device(1), mentions: [device(2)] })).toBe("Pump 1 and Pump 2")
    expect(keptInWords({ page: { key: "devices", title: "Devices" }, selected: [device(1)], selected_total: 35 })).toBe("35 devices")
  })
})
