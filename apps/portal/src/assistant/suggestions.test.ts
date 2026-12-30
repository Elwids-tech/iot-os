import { describe, expect, it } from "vitest"
import { assistantSuggestions, startTasks } from "./suggestions"

const org = "/organizations/0f8b6c1e-0000-4000-8000-000000000001"
const all = { general: true, profile: true, automation: true, onboarding: true }
const ids = (input: Parameters<typeof assistantSuggestions>[0]) => {
  const { here, more } = assistantSuggestions(input)
  return { here: here.map((item) => item.id), more: more.map((item) => item.id) }
}
const here = (input: Parameters<typeof assistantSuggestions>[0]) => assistantSuggestions(input).here

describe("assistant suggestions", () => {
  it("offer every kind of work from any page, usage help last", () => {
    expect(ids({ pathname: `${org}/telemetry`, kinds: all })).toEqual({
      here: [],
      more: ["onboarding", "profile", "automation", "help"],
    })
  })

  it("draft a report where reports are, for who may make them", () => {
    expect(ids({ pathname: `${org}/reports`, kinds: all, reports: true })).toEqual({ here: ["report"], more: ["onboarding", "profile", "automation", "help"] })
    const [change] = here({ pathname: `${org}/reports/r-1`, kinds: all, reports: true })
    // The page itself says which report it is.
    expect(change).toMatchObject({ id: "report.change", task: { text: "In this report, " } })
    expect(change.task.work).toBeUndefined()
    expect(ids({ pathname: `${org}/reports`, kinds: all }).here).toEqual([])
    expect(startTasks(all, true).map((item) => item.id)).toContain("report")
    expect(startTasks(all).map((item) => item.id)).not.toContain("report")
  })

  it("improve the viewed profile, or create one from the profile list", () => {
    const viewed = assistantSuggestions({ pathname: `${org}/device-profiles/p-1/parameters`, profile: "p-1", kinds: all })
    expect(viewed.here.map((item) => item.task.work)).toEqual([{ kind: "profile", uuid: "p-1", label: "This profile" }])
    expect(viewed.more.map((item) => item.id)).toEqual(["onboarding", "automation", "help"])
    expect(ids({ pathname: `${org}/device-profiles`, kinds: all }).here).toEqual(["profile"])
  })

  it("suggest device work on device pages and an example alert to edit", () => {
    const devices = assistantSuggestions({ pathname: `${org}/devices/d-1/overview`, kinds: all })
    expect(devices.here.map((item) => item.id)).toEqual(["profile.device", "automation.threshold"])
    expect(devices.here[1].task).toMatchObject({ work: { kind: "automation" }, text: expect.stringContaining("above 60 °C") })
    expect(devices.more.map((item) => item.id)).toEqual(["onboarding", "help"])
  })

  it("on a device's page, improve the profile it uses", () => {
    const [device] = here({
      pathname: `${org}/devices/d-1/overview`,
      deviceProfile: { uuid: "p-9", name: "Fire-watch box" },
      kinds: all,
    })
    expect(device).toMatchObject({ title: "Improve the Fire-watch box profile", task: { work: { kind: "profile", uuid: "p-9" } } })
    expect(here({ pathname: `${org}/devices`, deviceProfile: { uuid: "p-9", name: "Box" }, kinds: all })[0].title).toBe("Describe a new kind of device")
    expect(here({ pathname: `${org}/devices`, kinds: all })[0].title).toBe("Describe a new kind of device")
  })

  it("leave out work the person may not do", () => {
    const some = { ...all, profile: false, onboarding: false }
    expect(ids({ pathname: `${org}/devices`, kinds: some })).toEqual({ here: ["automation.threshold"], more: ["help"] })
    expect(ids({ pathname: `${org}/device-profiles/p-1`, profile: "p-1", kinds: some }).here).toEqual([])
    expect(ids({ pathname: `${org}/device-adapters/a-1`, kinds: some }).here).toEqual([])
    expect(ids({ pathname: `${org}/automation`, kinds: { ...all, automation: false } })).toEqual({ here: [], more: ["onboarding", "profile", "help"] })
    expect(ids({ pathname: `${org}/home`, kinds: { ...all, general: false } }).more).not.toContain("help")
    expect(startTasks(some).map((item) => item.id)).toEqual(["automation", "automation.threshold", "help"])
  })

  it("continue a saved adapter's onboarding conversation, and start a new one for new devices", () => {
    expect(here({ pathname: `${org}/device-adapters/a-1`, kinds: all })).toMatchObject([
      { id: "adapter", resume: true, task: { work: { kind: "onboarding", uuid: "a-1" } } },
    ])
    for (const page of ["device-adapters/new", "device-adapters", "devices/onboard"]) {
      const [first] = here({ pathname: `${org}/${page}`, kinds: all })
      expect(first.id).toBe("onboarding")
      expect(first.resume).toBeUndefined()
      expect(first.task.work?.uuid).toBeUndefined()
    }
  })

  it("match alerts, locations and dashboards to the automations people build there", () => {
    expect(ids({ pathname: `${org}/alerts/x`, kinds: all }).here).toEqual(["automation.threshold"])
    expect(here({ pathname: `${org}/alerts`, kinds: all })[0].title).toBe("Set up a new alert")
    expect(ids({ pathname: `${org}/geofences/g-1`, kinds: all }).here).toEqual(["automation.geofence"])
    expect(ids({ pathname: `${org}/hierarchy/e-1`, kinds: all }).here).toEqual(["automation.threshold"])
    expect(ids({ pathname: `${org}/dashboards/d-1`, kinds: all }).here).toEqual(["automation.threshold"])
    expect(ids({ pathname: `${org}/settings/notifications`, kinds: all }).here).toEqual(["automation.threshold"])
    expect(ids({ pathname: `${org}/settings/members`, kinds: all }).here).toEqual([])
  })
})
