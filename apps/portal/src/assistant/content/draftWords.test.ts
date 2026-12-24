import { describe, expect, it } from "vitest"
import type { AssistantDashboardChange } from "@iot-os/api-client"
import { audienceInWords, changeInWords, partsInWords } from "./draftWords"

const change = (over: Partial<AssistantDashboardChange>): AssistantDashboardChange => ({ dashboard: { uuid: "d-1", name: "Cold rooms" }, renamed: false, panels: [], left_out: [], ...over })
const words = (over: Partial<AssistantDashboardChange>, tense?: "will" | "did") => changeInWords(change(over), tense).map((line) => line.text)

describe("what a draft does, in words", () => {
  it("names the panels and what of them changes", () => {
    const panels: AssistantDashboardChange["panels"] = [
      { change: "changed", id: "1", type: "gauge", title: "Humidity", what: ["ranges", "scale"] },
      { change: "added", id: "2", type: "status", title: "Door" },
      { change: "removed", id: "3", type: "timeseries", title: "Old trend" },
    ]
    expect(words({ panels })).toEqual(["Change Humidity: colour ranges and scale", "Add Door", "Remove Old trend"])
    expect(words({ panels }, "did")).toEqual(["Changed Humidity: colour ranges and scale", "Added Door", "Removed Old trend"])
    // An older proposal does not say what, and one part has no word of its own.
    expect(partsInWords(undefined)).toBe("")
    expect(partsInWords(["align", "value_size"])).toBe("look")
  })

  it("says what else changes", () => {
    const document = { name: "Cold rooms", widgets: [], layouts: {}, defaults: { range: { mode: "relative", preset: "24h" }, timezone: "utc", refresh: 30 }, folder: "Site A", tags: [] } as AssistantDashboardChange["document"]
    expect(words({ renamed: true, other: ["name", "period", "refresh", "timezone", "folder", "tags", "places"], document })).toEqual([
      "Rename to Cold rooms",
      "Open with the last 24 hours",
      "Refresh every 30 seconds",
      "Show times in UTC",
      "Put in Site A",
      "Change its tags",
      "Move or resize panels",
    ])
    // Once decided, the document is not kept.
    expect(words({ other: ["period", "folder"] }, "did")).toEqual(["Opens with another period", "Put in another folder"])
  })

  it("says who sees it once it is saved", () => {
    expect(audienceInWords(change({ dashboard: { uuid: null, name: "New" } }), "Acme")).toMatch(/^Once saved, only you/)
    expect(audienceInWords(change({}), "Acme")).toMatch(/^Only you/)
    expect(audienceInWords({ ...change({}), audience: { everyone: true, people: [], roles: [] } }, "Acme")).toBe("Everyone in Acme can open this dashboard and will see the change.")
    expect(audienceInWords({ ...change({}), audience: { everyone: false, people: ["Vik Rao"], roles: ["Viewer"] } }, "Acme")).toMatch(/^Vik Rao and everyone with the Viewer role/)
  })
})
