import { describe, expect, it } from "vitest"
import type { AssistantSubject } from "@iot-os/api-client"
import { blankWorkflow, dayGroup, draftMoved, followsPage, latestSubject, pageWork } from "./work"

const org = "/organizations/o-1"
const subject = (kind: AssistantSubject["kind"], uuid?: string, last = "2026-12-01T10:00:00Z"): AssistantSubject => ({
  id: `${kind}-${uuid ?? "new"}`,
  kind,
  target: uuid ? { uuid, name: uuid } : null,
  removed: false,
  allowed: true,
  state: null,
  last_used_at: last,
})

describe("what a message is about", () => {
  it("comes from the page's own item", () => {
    expect(pageWork(`${org}/device-adapters/a-1`)).toEqual({ kind: "onboarding", uuid: "a-1" })
    expect(pageWork(`${org}/device-adapters/new`)).toEqual({ kind: "onboarding", uuid: undefined })
    expect(pageWork(`${org}/devices/onboard`)).toEqual({ kind: "onboarding" })
    expect(pageWork(`${org}/device-profiles/p-1/review`)).toEqual({ kind: "profile", uuid: "p-1" })
    expect(pageWork(`${org}/device-profiles`)).toBeNull()
    expect(pageWork(`${org}/devices/d-1/overview`)).toBeNull()
    expect(pageWork("/billing/b-1/device-adapters/a-1")).toBeNull()
  })

  it("keeps a setup going on the pages it leads through", () => {
    const setup = subject("onboarding", "a-1")
    expect(followsPage({ kind: "profile", uuid: "p-1" }, setup)).toBe(false)
    expect(followsPage({ kind: "onboarding", uuid: "a-1" }, setup)).toBe(false)
    expect(followsPage({ kind: "onboarding" }, setup)).toBe(false)
    // One with no adapter yet is what the page's adapter may have come from.
    expect(followsPage({ kind: "onboarding", uuid: "a-2" }, subject("onboarding"))).toBe(false)
    expect(followsPage({ kind: "onboarding", uuid: "a-2" }, setup)).toBe(true)
  })

  it("turns to the page's item from other work, or from work that is gone", () => {
    expect(followsPage({ kind: "profile", uuid: "p-1" }, undefined)).toBe(true)
    expect(followsPage({ kind: "profile", uuid: "p-1" }, subject("general"))).toBe(true)
    expect(followsPage({ kind: "profile", uuid: "p-1" }, subject("profile", "p-1"))).toBe(false)
    expect(followsPage({ kind: "profile", uuid: "p-2" }, subject("profile", "p-1"))).toBe(true)
    expect(followsPage({ kind: "profile", uuid: "p-1" }, { ...subject("onboarding"), removed: true })).toBe(true)
  })

  it("is what the last reply worked on, before the list of subjects says so", () => {
    const old = subject("onboarding", "a-1", "2026-12-01T10:00:00Z")
    const recent = subject("general", undefined, "2026-12-02T10:00:00Z")
    expect(latestSubject({ subjects: [recent, old], runs: [] })).toBe(recent)
    expect(latestSubject({ subjects: [recent, old], runs: [{ subject_id: old.id }] as never })).toBe(old)
  })

  it("knows when the draft on the canvas moved on from a proposal", () => {
    const node = { id: "n", type: "source.parameter.v1", config: {} }
    const graph = { ...blankWorkflow, nodes: [node] }
    expect(draftMoved({ name: "Pump", workflow: graph }, { name: "Pump ", graph })).toBe(false)
    expect(draftMoved({ name: "Pump", workflow: graph }, { name: "Pump", graph: blankWorkflow })).toBe(true)
    // A proposal made without an editor starts from nothing.
    expect(draftMoved(null, { name: "New automation", graph: blankWorkflow })).toBe(false)
    expect(draftMoved(null, { name: "New automation", graph })).toBe(true)
  })
})

describe("the list of conversations", () => {
  it("groups by calendar day, not by hours ago", () => {
    const now = new Date(2026, 11, 23, 9, 0)
    const at = (day: number, hour: number) => new Date(2026, 11, day, hour).toISOString()
    expect(dayGroup(at(23, 0), now)).toBe("Today")
    expect(dayGroup(at(22, 23), now)).toBe("Yesterday")
    expect(dayGroup(at(22, 0), now)).toBe("Yesterday")
    expect(dayGroup(at(21, 23), now)).toBe("Earlier this week")
    expect(dayGroup(at(17, 9), now)).toBe("Earlier this week")
    expect(dayGroup(at(16, 9), now)).toBe("Older")
  })
})
