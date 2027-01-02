import type { Organization } from "@iot-os/api-client"
import { describe, expect, it } from "vitest"
import { activeFor, destinations, phoneNavigation, sectionPath } from "./navigation"

const organization = (capabilities?: unknown) => ({ uuid: "one", name: "Acme", slug: "acme", capabilities }) as unknown as Organization
const everything = {
  devices: { view: true, manage: true },
  dashboards: { view: true },
  reports: { view: true },
  entities: { view: true },
  device_profiles: { create: true, update: true },
  features: { device_adapters: true },
}
const people: Record<string, unknown> = {
  "a manager": everything,
  "a viewer": { ...everything, devices: { view: true, manage: false }, device_profiles: { create: false, update: false } },
  "someone without dashboards": { ...everything, dashboards: { view: false } },
  "someone without devices": { ...everything, devices: { view: false, manage: false }, entities: { view: false } },
  "someone with nothing": { devices: { view: false, manage: false }, dashboards: { view: false }, reports: {}, entities: { view: false }, device_profiles: { create: false, update: false }, features: {} },
  "an older payload": undefined,
}
const paths = (items: { path: string }[]) => items.map((item) => item.path)

describe("the phone's navigation", () => {
  for (const [who, capabilities] of Object.entries(people))
    for (const assistant of [true, false])
      it(`has every destination once, as a tab or in the menu: ${who}, assistant ${assistant ? "on" : "off"}`, () => {
        const at = organization(capabilities)
        const { tabs, pages, computer, support } = phoneNavigation(at, { assistant })
        const all = paths([...tabs, ...pages, ...computer, ...support])
        expect([...all].sort()).toEqual(paths(destinations(at)).sort())
        expect(new Set(all).size).toBe(all.length)
      })

  it("orders the five tabs and the menu as they were drawn", () => {
    const { tabs, pages, computer } = phoneNavigation(organization(everything))
    expect(tabs.map((item) => item.label)).toEqual(["Home", "Alerts", "Devices", "Dashboards", "Assistant"])
    expect(pages.map((item) => item.label)).toEqual(["Reports", "Automations", "Hierarchy", "Gateways", "Overrides", "Discovery"])
    expect(computer.map((item) => item.label)).toEqual(["Device profiles", "Device adapters", "Integrations", "Connections", "Telemetry viewer", "Settings"])
  })

  it("leaves out a tab the person may not use, and the bar when one would be left", () => {
    const without = phoneNavigation(organization(people["someone without dashboards"]), { assistant: false })
    expect(paths(without.tabs)).toEqual(["home", "alerts", "devices"])
    expect(paths(without.pages)).toContain("assistant")
    const alone = phoneNavigation(organization(people["someone with nothing"]))
    expect(alone.tabs).toEqual([])
    expect(paths(alone.pages)).toEqual(["assistant", "automation"])
  })

  it("lights an item for its own section and the ones it stands for", () => {
    const hierarchy = destinations(organization(everything)).find((item) => item.path === "hierarchy")!
    expect(activeFor(hierarchy, "one", sectionPath("one", "geofences/three"))).toBe(true)
    expect(activeFor(hierarchy, "one", sectionPath("one", "hierarchy-other"))).toBe(false)
    expect(activeFor(hierarchy, "two", sectionPath("one", "hierarchy"))).toBe(false)
  })
})
