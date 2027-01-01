import { describe, expect, it } from "vitest"
import { afterUnits, draftErrors, draftOf, durationDraft, graceUnits, inheritedSettings, muteWhy, settingsOf } from "./model"

const nothing = { enabled: null, style: null, offline_after_seconds: null, grace_seconds: null, severity: null } as const

describe("offline settings", () => {
  it("shows a length in the largest unit that fits it", () => {
    expect(durationDraft(259200, afterUnits)).toEqual({ own: true, amount: "3", unit: "d" })
    expect(durationDraft(5400, afterUnits)).toEqual({ own: true, amount: "90", unit: "min" })
    expect(durationDraft(90, afterUnits)).toEqual({ own: true, amount: "1.5", unit: "min" })
    expect(durationDraft(0, graceUnits)).toEqual({ own: true, amount: "0", unit: "s" })
  })

  it("keeps what is inherited apart from what is set, and gives back what it got", () => {
    expect(settingsOf(draftOf(nothing))).toEqual(nothing)
    const set = { enabled: false, style: "connects_to_report", offline_after_seconds: 5400, grace_seconds: 0, severity: "critical" } as const
    expect(settingsOf(draftOf(set))).toEqual(set)
  })

  it("holds lengths to the limits, an empty one included", () => {
    const draft = draftOf(nothing)
    expect(draftErrors(draft)).toEqual({})
    expect(draftErrors({ ...draft, after: { own: true, amount: "", unit: "h" } }).after).toBeTruthy()
    expect(draftErrors({ ...draft, after: { own: true, amount: "8", unit: "d" } }).after).toBeTruthy()
    expect(draftErrors({ ...draft, grace: { own: true, amount: "0", unit: "s" } })).toEqual({})
    expect(draftErrors({ ...draft, grace: { own: true, amount: "61", unit: "min" } }).grace).toBeTruthy()
  })

  it("takes the profile's value before the default", () => {
    const defaults = { enabled: true, style: "stays_connected", offline_after_seconds: null, grace_seconds: 120, severity: "warning" } as const
    expect(inheritedSettings({ ...nothing, enabled: false, grace_seconds: 0 }, defaults)).toEqual({ ...defaults, enabled: false, grace_seconds: 0 })
  })
})

it("says who muted and why, whichever is known", () => {
  expect(muteWhy({ created_by: { user_id: 1, name: "Asha" }, reason: "New seals" })).toBe("Asha: New seals")
  expect(muteWhy({ created_by: { user_id: 1, name: null }, reason: null })).toBe("A former member")
  expect(muteWhy({ created_by: null, reason: null })).toBe("")
})
